package subtitles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeJimaku = "jimaku"
	jimakuEndpoint     = "https://jimaku.cc/api"
	// jimakuMinBytes skips listed files too small to hold a usable subtitle.
	jimakuMinBytes = 500
	// jimakuMaxWait is the longest rate limit reset a request waits for; a longer one pauses the provider.
	jimakuMaxWait = 10 * time.Second
	// jimakuDefaultWait applies when an HTTP 429 names no reset.
	jimakuDefaultWait = 5 * time.Second
)

// jimakuInterval paces each API key across its API and file requests.
var jimakuInterval = time.Second

// jimakuHolds keeps each account's requests until the rate limit window that the last response announced resets.
var jimakuHolds sync.Map

var (
	jimakuID     = regexp.MustCompile(`^([1-9][0-9]{0,18})/([0-9a-f]{32})$`)
	jimakuNoise  = regexp.MustCompile(`(?i)(?:aac|dd[p+]?|(?:e-?)?ac-?3|dts|flac|opus|truehd)[ ._-]?[1-7]\.[01]|[1-7]\.[01][ -]?ch\b|\b\d{2}\.\d{2,3}\b|[hx]\.?26[45]|\b\d{3,4}[pi]\b|\d+[ -]?(?:bits?|ch)\b|\b(?:19|20)\d{2}\b`)
	jimakuNumber = regexp.MustCompile(`^(?:e|ep|episode)?0*([1-9][0-9]{0,3})(?:v[0-9])?$|^第0*([1-9][0-9]{0,3})[話回]$`)
	jimakuAI     = regexp.MustCompile(`(?i)whisper|[\[(]\s*ai\s*[\])]|\bai[ ._-]?(?:generated|subs?|transcri\w*)\b`)
	jimakuGroup  = regexp.MustCompile(`[\[(]([^\[\]()]*)[\])]\s*$`)
	jimakuFlags  = regexp.MustCompile(`(?i)(?:[.\[( ]+(?:cc|hi|sdh|forced)[\])]?)+$`)
)

// jimakuLanguages names the language codes a file name's last tag group can hold; any other word means the group
// is not a language list, and the file counts as Japanese.
var jimakuLanguages = map[string]bool{
	"ja": true, "jp": true, "jpn": true, "jap": true, "japanese": true,
	"en": false, "eng": false, "english": false, "zh": false, "chi": false, "zho": false, "chs": false, "cht": false,
	"sc": false, "tc": false, "cn": false, "big5": false, "gb": false, "ko": false, "kor": false,
}

// jimaku reads the Jimaku.cc API, a directory of Japanese subtitle files for anime and live action, one entry per
// movie or season.
type jimaku struct {
	id    string
	name  string
	api   *keyedAPI
	files *keyedAPI
}

type jimakuEntry struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	EnglishName  string `json:"english_name"`
	JapaneseName string `json:"japanese_name"`
	Flags        struct {
		Anime      bool `json:"anime"`
		Movie      bool `json:"movie"`
		Unverified bool `json:"unverified"`
	} `json:"flags"`
}

type jimakuFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}

func newJimaku(cfg Provider, client *http.Client) (*jimaku, error) {
	api, err := newKeyedAPI("Jimaku", cfg, client, jimakuEndpoint, "Authorization", "", jimakuInterval)
	if err != nil {
		return nil, err
	}
	// Files are served below the site, beside its /api routes, and never get the API key.
	base, _ := url.Parse(api.endpoint)
	base.Path = strings.TrimSuffix(base.Path, "/api")
	files, err := newKeyedAPI("Jimaku", Provider{ID: cfg.ID, Name: cfg.Name, Settings: map[string]string{"endpoint": base.String()}}, client, base.String(), "", "", jimakuInterval)
	if err != nil {
		return nil, err
	}
	files.limiter = api.limiter
	for _, side := range []*keyedAPI{api, files} {
		side.client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return fmt.Errorf("%w: refusing a Jimaku redirect", ErrUnsafe)
		}
		side.status = func(route string, response *http.Response) error {
			jimakuNote(side.limiter, response.StatusCode, response.Header)
			switch {
			case response.StatusCode == http.StatusTooManyRequests:
				return &limitError{kind: ErrRateLimited, message: "Jimaku rate limit reached", reset: jimakuReset(response.Header)}
			case response.StatusCode == http.StatusNotFound && route != "/entries/search":
				return fmt.Errorf("%w: Jimaku no longer lists this subtitle", ErrNotFound)
			}
			return statusOnlyError("Jimaku", response)
		}
	}
	return &jimaku{id: cfg.ID, name: cfg.Name, api: api, files: files}, nil
}

func (p *jimaku) ID() string   { return p.id }
func (p *jimaku) Name() string { return p.name }

// Search finds the one verified entry named for the movie, or for the series and season, and lists its Japanese
// subtitle files that are, or can be, the wanted movie or episode.
func (p *jimaku) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if title == "" || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) ||
		!slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches("ja", want) }) {
		return []Result{}, nil
	}
	entry, ok, err := p.entry(ctx, query)
	if err != nil || !ok {
		return []Result{}, err
	}
	params := url.Values{}
	if episode {
		params.Set("episode", strconv.Itoa(query.Episode))
	}
	files, err := p.list(ctx, entry.ID, params)
	if err != nil {
		return []Result{}, err
	}
	results := []Result{}
	for _, file := range files {
		if result, ok := p.result(query, entry, file); ok && len(results) < maxSearchResults {
			results = append(results, result)
		}
	}
	return results, nil
}

// entry searches anime and live action entries and keeps the one verified entry of the video's kind named for the
// title, or for the series and season. A title found in both, or twice, is ambiguous and finds nothing.
func (p *jimaku) entry(ctx context.Context, query SearchQuery) (jimakuEntry, bool, error) {
	term, movie := strings.TrimSpace(query.Query), query.Type == KindMovie
	if !movie && query.Season > 1 {
		term = fmt.Sprintf("%s %d", term, query.Season)
	}
	var found []jimakuEntry
	for _, anime := range []bool{true, false} {
		var entries []jimakuEntry
		if err := p.getJSON(ctx, "/entries/search", url.Values{"query": {term}, "anime": {strconv.FormatBool(anime)}}, &entries); err != nil {
			return jimakuEntry{}, false, err
		}
		for _, entry := range entries {
			if entry.ID > 0 && !entry.Flags.Unverified && entry.Flags.Anime == anime && entry.Flags.Movie == movie &&
				jimakuNamed(entry, query) && !slices.ContainsFunc(found, func(e jimakuEntry) bool { return e.ID == entry.ID }) {
				found = append(found, entry)
			}
		}
	}
	if len(found) != 1 {
		return jimakuEntry{}, false, nil
	}
	return found[0], true, nil
}

// jimakuNamed matches an entry's romaji, English or Japanese name to the movie title, or to the series title with
// its season. Later seasons have their own entries, so only a name stating the season matches one.
func jimakuNamed(entry jimakuEntry, query SearchQuery) bool {
	title, forms := strings.TrimSpace(query.Query), []string{}
	season := query.Season
	if query.Type == KindMovie || season == 1 {
		forms = append(forms, title)
	}
	if query.Type == KindEpisode {
		ordinal := map[int]string{1: "st", 2: "nd", 3: "rd"}[season%10]
		if ordinal == "" || season%100/10 == 1 {
			ordinal = "th"
		}
		for _, suffix := range []string{"%d", "Season %d", "S%d", "%d" + ordinal + " Season"} {
			forms = append(forms, title+" "+fmt.Sprintf(suffix, season))
		}
	}
	return slices.ContainsFunc([]string{entry.Name, entry.EnglishName, entry.JapaneseName}, func(name string) bool {
		return slices.ContainsFunc(forms, func(form string) bool { return sameName(name, form) })
	})
}

// result describes one listed file. Only a subtitle file, or a ZIP or RAR archive, that is Japanese, not machine
// transcribed, and not another episode, season or year is offered. It may download automatically when its name
// confirms only the episode, or the movie's year, without a conflicting cut.
func (p *jimaku) result(query SearchQuery, entry jimakuEntry, file jimakuFile) (Result, bool) {
	ext := strings.ToLower(path.Ext(file.Name))
	format, subtitle := map[string]string{".srt": "srt", ".ass": "ass", ".ssa": "ssa", ".vtt": "vtt"}[ext]
	archive := ext == ".zip" || ext == ".rar"
	stem := strings.TrimSuffix(file.Name, path.Ext(file.Name))
	if (!subtitle && !archive) || file.Size < jimakuMinBytes || file.Size > downloadBodyLimit || p.fileRoute(entry.ID, file) == "" ||
		jimakuAI.MatchString(stem) || jimakuForeign(stem) {
		return Result{}, false
	}
	exact, ok := jimakuIdentity(query, entry, stem)
	if !ok || (archive && query.Type == KindEpisode && !exact) {
		return Result{}, false
	}
	id := jimakuFileID(entry.ID, file.Name)
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       id,
		SubtitleID:   id,
		Language:     "ja",
		Format:       format,
		HI:           animeToshoHearing.MatchString(stem),
		Forced:       legendasForced.MatchString(stem) || animeToshoSigns.MatchString(stem),
		Release:      truncate(stem, maxTextRunes),
		FileName:     truncate(file.Name, maxTextRunes),
		MatchedBy:    matchID,
	}
	if !exact || conflicts(query, stem, 0) {
		result.MatchedBy, result.verifiedOnly = matchTitle, true
	}
	return result, true
}

// jimakuIdentity reads which movie or episode a file name is for. A movie file naming another year, and an episode
// file naming another season or episode, are refused. It is exact for the movie's year, or for only the wanted
// episode in the entry's season; a name stating neither remains a manual choice.
func jimakuIdentity(query SearchQuery, entry jimakuEntry, stem string) (exact, ok bool) {
	// Remove the title once so a number in it can still appear again as the episode.
	normalize := func(name string) string {
		if query.Type == KindEpisode {
			name = jimakuNoise.ReplaceAllString(name, " ")
		}
		return " " + normalName(name) + " "
	}
	words, title := normalize(stem), " "
	for _, name := range []string{query.Query, entry.Name, entry.EnglishName, entry.JapaneseName} {
		if candidate := normalize(name); len(candidate) > len(title) && strings.Contains(words, candidate) {
			title = candidate
		}
	}
	words = strings.Replace(words, title, " ", 1)
	if query.Type == KindMovie {
		years := yearToken.FindAllString(words, -1)
		want := strconv.Itoa(query.Year)
		if query.Year > 0 && slices.ContainsFunc(years, func(year string) bool { return year != want }) {
			return false, false
		}
		_, episodic := library.ParseEpisode(stem)
		return query.Year > 0 && len(years) > 0 && !episodic, !episodic
	}
	identity, parsed := library.ParseEpisode(stem)
	if parsed && identity.Season != query.Season {
		return false, false
	}
	if parsed && !identity.Pack {
		return slices.Equal(identity.Numbers, []int{query.Episode}), slices.Equal(identity.Numbers, []int{query.Episode})
	}
	numbers := []int{}
	tokens := strings.Fields(words)
	for i, word := range tokens {
		parts := jimakuNumber.FindStringSubmatch(word)
		if parts == nil || (i > 0 && slices.Contains([]string{"season", "s", "part", "cour", "vol", "volume"}, tokens[i-1])) {
			continue
		}
		if number := atoi(parts[1] + parts[2]); !slices.Contains(numbers, number) {
			numbers = append(numbers, number)
		}
	}
	if len(numbers) == 0 {
		return false, true
	}
	return slices.Equal(numbers, []int{query.Episode}), slices.Equal(numbers, []int{query.Episode})
}

// jimakuForeign reports a file whose last tag group, a dotted suffix or bracketed tag, lists only language codes and
// names a language other than Japanese, alone or beside it.
func jimakuForeign(stem string) bool {
	stem = jimakuFlags.ReplaceAllString(stem, "")
	group := ""
	if match := jimakuGroup.FindStringSubmatch(stem); match != nil {
		group = match[1]
	} else if i := strings.LastIndexByte(stem, '.'); i >= 0 {
		group = stem[i+1:]
	}
	// Uppercase broadcast and release tags can also be language codes.
	switch group {
	case "CR", "TS", "SD", "BS", "AV", "FIN":
		return false
	}
	if _, known := jimakuLanguages[strings.ToLower(group)]; !known {
		if tag, ok := NormalizeLanguage(group); ok && len(languageBase(tag)) == 2 {
			return languageBase(tag) != "ja" && tag != "dv"
		}
	}
	codes := []string{}
	for _, word := range strings.FieldsFunc(strings.ToLower(group), func(r rune) bool { return strings.ContainsRune(",-+&_ ", r) }) {
		if _, known := jimakuLanguages[word]; known {
			codes = append(codes, word)
			continue
		}
		// Groups such as JPSC pair two codes.
		if _, first := jimakuLanguages[word[:min(2, len(word))]]; len(word) == 4 && first {
			if _, second := jimakuLanguages[word[2:]]; second {
				codes = append(codes, word[:2], word[2:])
				continue
			}
		}
		return false
	}
	return slices.ContainsFunc(codes, func(code string) bool { return !jimakuLanguages[code] })
}

// fileRoute is a listed file's download route below the site, or empty unless its link is exactly the entry's
// download link for that file name on the configured origin.
func (p *jimaku) fileRoute(entry int64, file jimakuFile) string {
	if file.Name == "" || file.Name == "." || file.Name == ".." || strings.ContainsAny(file.Name, "/\\\x00") {
		return ""
	}
	base, _ := url.Parse(p.files.endpoint)
	link, err := url.Parse(file.URL)
	route := fmt.Sprintf("/entry/%d/download/", entry)
	if err != nil || !sameOrigin(base, link) || link.User != nil || link.RawQuery != "" || link.ForceQuery || link.Fragment != "" ||
		link.Path != base.Path+route+file.Name {
		return ""
	}
	return route + url.PathEscape(file.Name)
}

// jimakuFileID holds the entry ID and a digest of the file name, which keeps long names inside the ID limit.
func jimakuFileID(entry int64, name string) string {
	sum := sha256.Sum256([]byte(name))
	return strconv.FormatInt(entry, 10) + "/" + hex.EncodeToString(sum[:16])
}

func (p *jimaku) list(ctx context.Context, entry int64, params url.Values) ([]jimakuFile, error) {
	var files []jimakuFile
	err := p.getJSON(ctx, "/entries/"+strconv.FormatInt(entry, 10)+"/files", params, &files)
	return files, err
}

// Download relists the entry's files, which must still hold the same name with an approved link, and fetches it
// from the site without the API key. The ID holds the entry and name digest, so a fresh process can rebuild every
// request.
func (p *jimaku) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := jimakuID.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a Jimaku subtitle ID is required", ErrInvalid)
	}
	entry, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return Downloaded{}, fmt.Errorf("%w: a Jimaku subtitle ID is required", ErrInvalid)
	}
	files, err := p.list(ctx, entry, nil)
	if err != nil {
		return Downloaded{}, err
	}
	index := slices.IndexFunc(files, func(file jimakuFile) bool { return jimakuFileID(entry, file.Name) == fileID })
	if index < 0 {
		return Downloaded{}, fmt.Errorf("%w: Jimaku no longer lists this subtitle", ErrNotFound)
	}
	route := p.fileRoute(entry, files[index])
	if route == "" {
		return Downloaded{}, fmt.Errorf("%w: Jimaku returned a subtitle link outside its own site", ErrUnsafe)
	}
	data, header, err := p.get(ctx, p.files, route, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("Jimaku returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: truncate(files[index].Name, maxTextRunes)}, nil
}

// Test searches the API for a well-known title, which needs an accepted API key.
func (p *jimaku) Test(ctx context.Context) (string, error) {
	var entries []jimakuEntry
	if err := p.getJSON(ctx, "/entries/search", url.Values{"query": {"Naruto"}, "anime": {"true"}}, &entries); err != nil {
		return "", err
	}
	return "API key accepted", nil
}

func (p *jimaku) getJSON(ctx context.Context, route string, params url.Values, out any) error {
	if p.api.apiKey == "" {
		return fmt.Errorf("%w: Jimaku needs an API key", ErrNotConfigured)
	}
	data, _, err := p.get(ctx, p.api, route, params, searchBodyLimit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("Jimaku returned an unreadable response")
	}
	return nil
}

// get waits out any announced rate limit and sends one request, retrying once after an HTTP 429 with a short reset.
func (p *jimaku) get(ctx context.Context, api *keyedAPI, route string, params url.Values, limit int) ([]byte, http.Header, error) {
	for retried := false; ; retried = true {
		if err := jimakuHold(ctx, api.limiter); err != nil {
			return nil, nil, err
		}
		data, header, err := api.get(ctx, route, params, limit)
		if err == nil {
			jimakuNote(api.limiter, http.StatusOK, header)
			return data, header, nil
		}
		if retried || !errors.Is(err, ErrRateLimited) {
			return nil, nil, err
		}
	}
}

// jimakuNote holds an account after an HTTP 429 or when the response says no requests remain.
func jimakuNote(limiter *rate.Limiter, status int, header http.Header) {
	if status == http.StatusTooManyRequests || header.Get("X-Ratelimit-Remaining") == "0" {
		jimakuHolds.Store(limiter, jimakuReset(header))
	}
}

// jimakuHold waits until the account's hold ends, or fails with a rate limit when that is too far away.
func jimakuHold(ctx context.Context, limiter *rate.Limiter) error {
	until, ok := jimakuHolds.Load(limiter)
	if !ok {
		return nil
	}
	wait := time.Until(until.(time.Time))
	if wait <= 0 {
		return nil
	}
	if wait > jimakuMaxWait {
		return &limitError{kind: ErrRateLimited, message: "Jimaku rate limit reached", reset: until.(time.Time)}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("Jimaku request waited for its rate limit: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

// jimakuReset reads when the rate limit window resets, from the seconds left or the UNIX time, bounded to a day.
func jimakuReset(header http.Header) time.Time {
	now := time.Now()
	reset := now.Add(jimakuDefaultWait)
	if seconds, err := strconv.ParseFloat(header.Get("X-Ratelimit-Reset-After"), 64); err == nil && seconds >= 0 {
		reset = now.Add(time.Duration(min(seconds, 86400) * float64(time.Second)))
	} else if at, err := strconv.ParseFloat(header.Get("X-Ratelimit-Reset"), 64); err == nil && at > 0 {
		reset = time.UnixMilli(int64(min(at, float64(now.Unix()+86400)) * 1000))
	}
	return reset
}
