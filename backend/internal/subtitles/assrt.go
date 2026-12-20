package subtitles

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeAssrt = "assrt"
	assrtEndpoint     = "https://api.assrt.net/v1"
	// Documented Assrt status codes: 1 unknown user, 101 a keyword under three characters, 20001 a bad token,
	// 20900 an unknown subtitle and 30900 the request quota.
	assrtNoUser      = 1
	assrtShortQuery  = 101
	assrtBadToken    = 20001
	assrtNoSubtitle  = 20900
	assrtQuotaFailed = 30900
)

// assrtInterval meets the documented starting quota of 20 requests a minute, which each token and each IP share.
var assrtInterval = 3 * time.Second

// assrtFileID is the subtitle ID, optionally with a digest of one file's name inside it.
var assrtFileID = regexp.MustCompile(`^([1-9][0-9]{0,9})(?:-([0-9a-f]{16}))?$`)

var leadingHan = regexp.MustCompile(`^\p{Han}+[.\s]+`)

var assrtRelease = regexp.MustCompile(`[^\s.]+(?:\.[^\s.]+){3,}`)

var yearToken = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)

// assrtListLanguages maps the documented langlist keys; langdou marks bilingual files, whose languages are not listed.
var assrtListLanguages = map[string]string{"langchs": "zh-Hans", "langcht": "zh-Hant", "langeng": "en", "langjap": "ja", "langjpn": "ja", "langkor": "ko"}

// assrtFileLanguages maps language words in file names, such as Film.chs&eng.ass or Film.繁体.srt.
var assrtFileLanguages = map[string]string{
	"chs": "zh-Hans", "sc": "zh-Hans", "gb": "zh-Hans", "简体": "zh-Hans", "简中": "zh-Hans",
	"cht": "zh-Hant", "tc": "zh-Hant", "big5": "zh-Hant", "繁体": "zh-Hant", "繁體": "zh-Hant", "繁中": "zh-Hant",
	"eng": "en", "英文": "en", "jpn": "ja", "jap": "ja", "日文": "ja", "kor": "ko", "韩文": "ko",
}

func assrtError(code int) error {
	switch code {
	case 0:
		return nil
	case assrtNoUser, assrtBadToken:
		return fmt.Errorf("%w: Assrt rejected the API token", ErrNotConfigured)
	case assrtNoSubtitle:
		return fmt.Errorf("%w: Assrt no longer has this subtitle", ErrNotFound)
	case assrtQuotaFailed:
		return &limitError{kind: ErrRateLimited, message: "Assrt request quota exceeded", wait: time.Minute}
	}
	return fmt.Errorf("Assrt error %d", code)
}

// assrtStatus maps the JSON status Assrt sends with HTTP 4xx and 5xx failures.
func assrtStatus(route string, response *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 32<<10))
	var body struct {
		Status int `json:"status"`
	}
	if json.Unmarshal(raw, &body) == nil && body.Status != 0 {
		if route == "/sub/search" && body.Status == assrtShortQuery {
			return nil
		}
		return assrtError(body.Status)
	}
	return statusOnlyError("Assrt", response)
}

type assrt struct {
	id   string
	name string
	api  *keyedAPI
}

func newAssrt(cfg Provider, client *http.Client) (*assrt, error) {
	api, err := newKeyedAPI("Assrt", cfg, client, assrtEndpoint, "Authorization", "Bearer ", assrtInterval)
	if err != nil {
		return nil, err
	}
	api.status = assrtStatus
	// The quota counts per IP as well as per token, so every Assrt row on this server shares one pace.
	limiter, _ := accountLimiters.LoadOrStore(sha256.Sum256([]byte("Assrt\x00"+api.endpoint)), rate.NewLimiter(rate.Every(assrtInterval), 1))
	api.limiter = limiter.(*rate.Limiter)
	return &assrt{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *assrt) ID() string   { return p.id }
func (p *assrt) Name() string { return p.name }

// Assrt sends native_name and m_langn as strings or lists.
type assrtText []string

func (t *assrtText) UnmarshalJSON(raw []byte) error {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		*t = strings.Split(one, "/")
		return nil
	}
	var many []string
	_ = json.Unmarshal(raw, &many)
	*t = many
	return nil
}

type assrtFile struct {
	Name string `json:"f"`
	URL  string `json:"url"`
}

type assrtSub struct {
	ID         flexInt         `json:"id"`
	NativeName assrtText       `json:"native_name"`
	VideoName  string          `json:"videoname"`
	VoteScore  float64         `json:"vote_score"`
	Machine    json.RawMessage `json:"vote_machine_translate"`
	Lang       json.RawMessage `json:"lang"`
	Languages  assrtText       `json:"m_langn"`
	FileName   string          `json:"filename"`
	URL        string          `json:"url"`
	Files      []assrtFile     `json:"filelist"`
}

type assrtBody struct {
	Status int `json:"status"`
	Sub    struct {
		Subs []assrtSub `json:"subs"`
	} `json:"sub"`
	User struct {
		Quota int `json:"quota"`
	} `json:"user"`
}

// call reads one endpoint; Assrt reports some errors with HTTP 200 and a nonzero status.
func (p *assrt) call(ctx context.Context, route string, params url.Values) (assrtBody, error) {
	var body assrtBody
	if err := p.api.getJSON(ctx, route, params, &body); err != nil || (route == "/sub/search" && body.Status == assrtShortQuery) {
		return assrtBody{}, err
	}
	return body, assrtError(body.Status)
}

// Search asks for "Title Year" or "Series SxxEyy" with each result's file list, then the bare series title for season packs.
// Assrt has no IMDb lookup: only a dotted release name that starts with the title and year, or the exact episode, can download unattended.
func (p *assrt) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := assrtQuery(query.Query)
	wanted := slices.ContainsFunc(query.Languages, func(language string) bool {
		return slices.Contains([]string{"zh", "en", "ja", "ko"}, strings.ToLower(strings.Split(language, "-")[0]))
	})
	if !wanted || title == "" || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	keyword := title
	if query.Type == KindEpisode {
		keyword += fmt.Sprintf(" S%02dE%02d", query.Season, query.Episode)
	} else if query.Year >= 1900 && query.Year <= 2100 {
		keyword += " " + strconv.Itoa(query.Year)
	}
	if utf8.RuneCountInString(keyword) < 3 {
		return []Result{}, nil
	}
	body, err := p.call(ctx, "/sub/search", url.Values{"q": {keyword}, "cnt": {"15"}, "filelist": {"1"}})
	if err == nil && query.Type == KindEpisode && len(body.Sub.Subs) == 0 && utf8.RuneCountInString(title) >= 3 {
		body, err = p.call(ctx, "/sub/search", url.Values{"q": {title}, "cnt": {"15"}, "filelist": {"1"}})
	}
	if err != nil {
		return nil, err
	}
	results := []Result{}
	for _, sub := range body.Sub.Subs {
		results = append(results, p.results(query, sub)...)
	}
	return results, nil
}

// results lists one result per usable file and language; files for other episodes are left out.
func (p *assrt) results(query SearchQuery, sub assrtSub) []Result {
	// Assrt fills an unknown video name with 不知道 ("unknown").
	release := strings.TrimSpace(strings.ReplaceAll(sub.VideoName, "不知道", ""))
	title := normalName(query.Query)
	if !strings.HasPrefix(normalName(release)+" ", title+" ") {
		release = leadingHan.ReplaceAllString(release, "")
	}
	names := append([]string{release}, sub.NativeName...)
	if sub.ID <= 0 || !slices.ContainsFunc(names, func(name string) bool { return strings.Contains(" "+normalName(name)+" ", " "+title+" ") }) {
		return nil
	}
	dotted := assrtRelease.MatchString(release) && strings.HasPrefix(normalName(release)+" ", title+" ")
	identity, parsed := library.ParseEpisode(release)
	single := parsed && !identity.Pack && len(identity.Numbers) == 1
	strong := false
	if query.Type == KindEpisode {
		if parsed && (identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode))) {
			return nil
		}
		if parsed && identity.Title != "" && (!sameName(identity.Title, query.Query) || (identity.Year > 0 && query.Year > 0 && identity.Year != query.Year)) {
			return nil
		}
		strong = dotted && single && identity.Title != ""
	} else {
		if parsed {
			return nil
		}
		year := strconv.Itoa(query.Year)
		if years := yearToken.FindAllString(strings.Join(names, " "), -1); len(years) > 0 && query.Year > 0 && !slices.Contains(years, year) {
			return nil
		}
		strong = dotted && query.Year > 0 && strings.HasPrefix(normalName(release)+" ", title+" "+year+" ")
	}
	machine := len(sub.Machine) > 0 && !slices.Contains([]string{"false", "0", `"0"`, "null", `""`}, string(sub.Machine))
	// Empty legacy language objects can arrive as arrays. Keep the rest of the result usable.
	var legacy struct {
		List map[string]bool `json:"langlist"`
	}
	_ = json.Unmarshal(sub.Lang, &legacy)
	keys := sub.Languages
	for key, present := range legacy.List {
		if present {
			keys = append(keys, key)
		}
	}
	listed, bilingual := []string{}, slices.Contains(keys, "langdou")
	for _, key := range keys {
		if tag, ok := assrtListLanguages[key]; ok && !slices.Contains(listed, tag) {
			listed = append(listed, tag)
		}
	}
	slices.Sort(listed)
	bilingual = bilingual || len(listed) > 1
	type file struct{ id, name string }
	files := []file{}
	if len(sub.Files) == 0 {
		// Without a file list, a season pack cannot be placed on the episode.
		if query.Type == KindEpisode && !single {
			return nil
		}
		files = append(files, file{id: sub.ID.String()})
	}
	for _, item := range sub.Files {
		base := path.Base(strings.ReplaceAll(item.Name, "\\", "/"))
		ext := strings.ToLower(path.Ext(base))
		if _, ok := sidecarFormats[ext]; !ok || strings.HasPrefix(base, ".") {
			continue
		}
		if query.Type == KindEpisode {
			own, ok := library.ParseEpisode(strings.TrimSuffix(base, ext))
			if (ok && (own.Season != query.Season || len(own.Numbers) != 1 || own.Numbers[0] != query.Episode)) || (!ok && !single) {
				continue
			}
		}
		files = append(files, file{id: sub.ID.String() + "-" + assrtFileKey(item.Name), name: base})
	}
	results := []Result{}
	for _, f := range files {
		languages, mixed := fileLanguages(f.name)
		if len(languages) == 0 {
			languages, mixed = listed, bilingual
		}
		stem := strings.TrimSuffix(f.name, path.Ext(f.name))
		for suffix := path.Ext(stem); suffix != "" && assrtFileLanguages[strings.ToLower(suffix[1:])] != ""; suffix = path.Ext(stem) {
			stem = strings.TrimSuffix(stem, suffix)
		}
		shown := release
		if assrtRelease.MatchString(stem) || shown == "" {
			shown = cmp.Or(stem, strings.Join(sub.NativeName, "/"))
		}
		for _, language := range languages {
			if !slices.ContainsFunc(query.Languages, func(want string) bool { return strings.EqualFold(strings.Split(want, "-")[0], language[:2]) }) {
				continue
			}
			result := Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       f.id,
				SubtitleID:   sub.ID.String(),
				Language:     language,
				Rating:       sub.VoteScore,
				Release:      truncate(shown, maxTextRunes),
				FileName:     truncate(f.name, maxTextRunes),
				MatchedBy:    matchTitle,
				verifiedOnly: true,
			}
			if format, ok := sidecarFormats[strings.ToLower(path.Ext(f.name))]; ok {
				result.Format = string(format)
			}
			if strong && !mixed && !machine {
				result.MatchedBy, result.verifiedOnly = matchID, false
			}
			results = append(results, result)
		}
	}
	return results
}

// assrtFileKey names one file of a subtitle in a download ID that stays short and valid whatever its name.
func assrtFileKey(name string) string {
	digest := sha256.Sum256([]byte(name))
	return hex.EncodeToString(digest[:8])
}

// fileLanguages reads language words from a file name; two different languages make a bilingual file.
func fileLanguages(name string) ([]string, bool) {
	found := []string{}
	for _, word := range strings.Fields(nonAlphanumeric.ReplaceAllString(strings.ToLower(strings.TrimSuffix(name, path.Ext(name))), " ")) {
		if tag, ok := assrtFileLanguages[word]; ok && !slices.Contains(found, tag) {
			found = append(found, tag)
		}
	}
	return found, len(found) > 1
}

// assrtQuery keeps letters and digits: Assrt's search engine fails on some punctuation.
func assrtQuery(text string) string {
	return strings.Join(strings.Fields(nonAlphanumeric.ReplaceAllString(text, " ")), " ")
}

func normalName(text string) string {
	return strings.Join(strings.Fields(nonAlphanumeric.ReplaceAllString(strings.ToLower(text), " ")), " ")
}

// Download asks for a fresh link, as Assrt's signed links expire, and fetches it from Assrt's file hosts without the token.
// When Assrt cannot cut one file from its archive, the archive itself is fetched and that file kept.
func (p *assrt) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := assrtFileID.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: an Assrt subtitle ID is required", ErrInvalid)
	}
	body, err := p.call(ctx, "/sub/detail", url.Values{"id": {parts[1]}})
	if err != nil {
		return Downloaded{}, err
	}
	if len(body.Sub.Subs) == 0 || body.Sub.Subs[0].ID.String() != parts[1] {
		return Downloaded{}, fmt.Errorf("%w: Assrt no longer has this subtitle", ErrNotFound)
	}
	sub := body.Sub.Subs[0]
	link, name := sub.URL, sub.FileName
	if parts[2] != "" {
		link = ""
		for _, item := range sub.Files {
			if assrtFileKey(item.Name) == parts[2] {
				link, name = item.URL, path.Base(strings.ReplaceAll(item.Name, "\\", "/"))
				break
			}
		}
	}
	if link == "" {
		return Downloaded{}, fmt.Errorf("%w: Assrt no longer has this subtitle file", ErrNotFound)
	}
	downloaded, err := p.fetch(ctx, link)
	if errors.Is(err, errAssrtExtraction) && parts[2] != "" && sub.URL != "" {
		downloaded, err = p.fetch(ctx, sub.URL)
		if err == nil {
			downloaded, err = keepMember(downloaded, name)
		}
	}
	if err != nil {
		return Downloaded{}, err
	}
	if name != "" {
		downloaded.FileName = truncate(name, maxTextRunes)
	}
	return downloaded, nil
}

var errAssrtExtraction = errors.New("Assrt could not serve this subtitle file")

// fetch treats Assrt's redirect to its download failure page as an error.
func (p *assrt) fetch(ctx context.Context, link string) (Downloaded, error) {
	downloaded, final, err := p.api.fetchLink(ctx, link)
	if final != nil && (strings.HasPrefix(final.Path, "/download/failed") || strings.HasPrefix(final.Path, "/download/error")) {
		return Downloaded{}, errAssrtExtraction
	}
	return downloaded, err
}

// Test reads the token's request quota.
func (p *assrt) Test(ctx context.Context) (string, error) {
	body, err := p.call(ctx, "/user/quota", nil)
	if err != nil {
		return "", err
	}
	if body.User.Quota <= 0 {
		return "", errors.New("Assrt returned no request quota for the token")
	}
	return fmt.Sprintf("API token accepted, quota %d requests a minute", body.User.Quota), nil
}
