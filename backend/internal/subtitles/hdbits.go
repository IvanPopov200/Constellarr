package subtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const (
	providerTypeHDBits = "hdbits"
	hdbitsEndpoint     = "https://hdbits.org"
	// hdbitsTorrents bounds the subtitle lists read per search so a search fits the provider timeout.
	hdbitsTorrents = 8
)

// hdbitsInterval paces each endpoint; HDBits documents no limit and answers HTTP 403 when queries are throttled.
var hdbitsInterval = time.Second

// hdbitsCountries maps the country codes HDBits uses instead of some language codes.
var hdbitsCountries = map[string]string{"uk": "en", "br": "pt-BR", "gr": "el", "se": "sv"}

var (
	hdbitsExtras = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:extras?|commentary|lyrics)(?:[^\p{L}]|$)`)
	hdbitsForced = regexp.MustCompile(`(?i)(?:^|[^\p{L}])forced(?:[^\p{L}]|$)`)
	hearingTag   = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:sdh|hearing[ ._-]?impaired)(?:[^\p{L}]|$)`)
	// CC in a release name can identify the distributor rather than the subtitle track.
	captionTag = regexp.MustCompile(`(?i)(?:^|[\s(\[])cc(?:$|[\s)\]])`)
)

type hdbits struct {
	id       string
	name     string
	api      *keyedAPI
	username string
	passkey  string
}

func newHDBits(cfg Provider, client *http.Client) (*hdbits, error) {
	api, err := newKeyedAPI("HDBits", cfg, client, hdbitsEndpoint, "", "", hdbitsInterval)
	if err != nil {
		return nil, err
	}
	passkey := strings.TrimSpace(cfg.Settings["passkey"])
	// API bodies carry the passkey, which Go resends on HTTP 307 and 308, and getdox.php takes it in the query.
	api.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("%w: HDBits redirected a signed-in request", ErrUnsafe)
	}
	// The passkey is never sent as a header; keeping it here redacts it from errors.
	api.apiKey = passkey
	api.status = func(_ string, response *http.Response) error {
		if response.StatusCode == http.StatusForbidden {
			return &limitError{kind: ErrRateLimited, message: "HDBits query limit reached"}
		}
		return statusOnlyError("HDBits", response)
	}
	return &hdbits{id: cfg.ID, name: cfg.Name, api: api, username: strings.TrimSpace(cfg.Settings["username"]), passkey: passkey}, nil
}

func (p *hdbits) ID() string   { return p.id }
func (p *hdbits) Name() string { return p.name }

// call posts one signed API request. HDBits reports failures in the JSON status, usually with HTTP 200.
func (p *hdbits) call(ctx context.Context, route string, payload map[string]any, out any) (int, error) {
	payload["username"], payload["passkey"] = p.username, p.passkey
	var body struct {
		Status  *int            `json:"status"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := p.api.sendJSON(ctx, http.MethodPost, route, nil, payload, &body); err != nil {
		return 0, err
	}
	switch {
	case body.Status == nil:
		return 0, errors.New("HDBits returned an unreadable response")
	case *body.Status == 4 || *body.Status == 5:
		return *body.Status, fmt.Errorf("%w: HDBits rejected the username or passkey", ErrNotConfigured)
	case *body.Status != 0:
		message := strings.Join(strings.Fields(strings.ReplaceAll(body.Message, p.passkey, "[redacted]")), " ")
		return *body.Status, fmt.Errorf("HDBits refused the request with status %d: %s", *body.Status, truncate(message, 200))
	}
	if out != nil && len(body.Data) > 0 && string(body.Data) != "null" && json.Unmarshal(body.Data, out) != nil {
		return 0, errors.New("HDBits returned an unreadable response")
	}
	return 0, nil
}

type hdbitsTorrent struct {
	ID   flexInt `json:"id"`
	Name string  `json:"name"`
	IMDb *struct {
		ID            flexInt `json:"id"`
		EnglishTitle  string  `json:"englishtitle"`
		OriginalTitle string  `json:"originaltitle"`
		Year          flexInt `json:"year"`
	} `json:"imdb"`
}

// hdbitsCandidate is a torrent of the wanted title; pack marks a season pack, whose subtitles must name the episode to download unattended.
type hdbitsCandidate struct {
	torrent hdbitsTorrent
	pack    bool
	agreed  int
}

// candidates keeps torrents of the wanted movie or episode: same IMDb ID, or else the exact title with the year where it is known.
// A torrent with another IMDb ID never counts.
func hdbitsCandidates(query SearchQuery, imdb int, torrents []hdbitsTorrent) []hdbitsCandidate {
	out := []hdbitsCandidate{}
	for _, torrent := range torrents {
		if torrent.ID <= 0 || strings.TrimSpace(torrent.Name) == "" || slices.ContainsFunc(out, func(c hdbitsCandidate) bool { return c.torrent.ID == torrent.ID }) {
			continue
		}
		known, year, titled := 0, 0, false
		if torrent.IMDb != nil {
			known, year = int(torrent.IMDb.ID), int(torrent.IMDb.Year)
			titled = sameName(torrent.IMDb.EnglishTitle, query.Query) || sameName(torrent.IMDb.OriginalTitle, query.Query)
		}
		candidate := hdbitsCandidate{torrent: torrent}
		if query.Type == KindEpisode {
			identity, ok := library.ParseEpisode(torrent.Name)
			if !ok || identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode)) {
				continue
			}
			candidate.pack = len(identity.Numbers) != 1
			year = max(year, identity.Year)
			titled = (titled || sameName(identity.Title, query.Query)) && (year == 0 || query.Year == 0 || year == query.Year)
		} else {
			wanted := normalName(query.Query) + " " + strconv.Itoa(query.Year) + " "
			titled = query.Year > 0 && ((titled && year == query.Year) || (known == 0 && strings.HasPrefix(normalName(torrent.Name)+" ", wanted)))
		}
		if (imdb > 0 && known > 0 && known != imdb) || !(titled || (imdb > 0 && known == imdb)) {
			continue
		}
		have := quality.Parse(torrent.Name)
		for _, same := range []bool{query.Video.Group != "" && strings.EqualFold(query.Video.Group, have.Group), query.Video.Source != "" && query.Video.Source == have.Source, query.Video.Resolution > 0 && query.Video.Resolution == have.Resolution} {
			if same {
				candidate.agreed++
			}
		}
		out = append(out, candidate)
	}
	// Read the torrents most like the video first: single episodes before packs, then by agreeing release fields.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].pack != out[j].pack {
			return !out[i].pack
		}
		return out[i].agreed > out[j].agreed
	})
	return out[:min(len(out), hdbitsTorrents)]
}

// torrents looks the title up by IMDb ID, then by title (and episode) when HDBits refuses the ID, as it can for TV, or finds no matching torrent.
func (p *hdbits) torrents(ctx context.Context, query SearchQuery) ([]hdbitsCandidate, error) {
	imdb, categories := 0, []int{1, 3}
	text := strings.Join(strings.Fields(nonAlphanumeric.ReplaceAllString(query.Query, " ")), " ")
	if query.Type == KindEpisode {
		imdb, _ = strconv.Atoi(numericIMDb(query.ParentIMDbID))
		categories = []int{2}
		text += fmt.Sprintf(" S%02dE%02d", query.Season, query.Episode)
	} else {
		imdb, _ = strconv.Atoi(numericIMDb(query.IMDbID))
	}
	if imdb > 0 {
		var torrents []hdbitsTorrent
		status, err := p.call(ctx, "/api/torrents", map[string]any{"imdb": map[string]int{"id": imdb}, "category": categories, "limit": 100}, &torrents)
		// Status 8 is an IMDb import failure and 9 an IMDb lookup HDBits does not allow for TV.
		if err != nil && status != 8 && status != 9 {
			return nil, err
		}
		if found := hdbitsCandidates(query, imdb, torrents); len(found) > 0 {
			return found, nil
		}
	}
	var torrents []hdbitsTorrent
	if _, err := p.call(ctx, "/api/torrents", map[string]any{"search": text, "category": categories, "limit": 100}, &torrents); err != nil {
		return nil, err
	}
	return hdbitsCandidates(query, imdb, torrents), nil
}

type hdbitsSubtitle struct {
	ID       flexInt `json:"id"`
	Title    string  `json:"title"`
	Filename string  `json:"filename"`
	Language string  `json:"language"`
}

// Search reads the subtitles attached to at most eight torrents of the verified title. A torrent's name is the release the subtitle was made for.
// Season pack subtitles download unattended only when their own name gives the exact episode.
func (p *hdbits) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	if strings.TrimSpace(query.Query) == "" || len(query.Languages) == 0 || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	candidates, err := p.torrents(ctx, query)
	if err != nil {
		return nil, err
	}
	results := []Result{}
	for _, candidate := range candidates {
		var subtitles []hdbitsSubtitle
		// A refusal for one torrent skips it; transport, credential and limit failures end the search.
		if status, err := p.call(ctx, "/api/subtitles", map[string]any{"torrent_id": int(candidate.torrent.ID)}, &subtitles); err != nil && (status == 0 || status == 4 || status == 5) {
			return results, err
		} else if err != nil {
			continue
		}
		for _, subtitle := range subtitles {
			if result, ok := p.result(query, candidate, subtitle); ok && !slices.ContainsFunc(results, func(r Result) bool { return r.FileID == result.FileID }) {
				results = append(results, result)
			}
		}
	}
	return results, nil
}

func (p *hdbits) result(query SearchQuery, candidate hdbitsCandidate, subtitle hdbitsSubtitle) (Result, bool) {
	ext := strings.ToLower(path.Ext(subtitle.Filename))
	notes := subtitle.Title + " " + strings.TrimSuffix(subtitle.Filename, path.Ext(subtitle.Filename))
	if subtitle.ID <= 0 || !slices.Contains([]string{".srt", ".ass", ".ssa", ".zip", ".rar"}, ext) || hdbitsExtras.MatchString(notes) {
		return Result{}, false
	}
	code := strings.ToLower(strings.TrimSpace(subtitle.Language))
	language, ok := hdbitsCountries[code]
	if !ok {
		language, ok = NormalizeLanguage(code)
	}
	if !ok || !slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(language, want) }) {
		return Result{}, false
	}
	release, strong := candidate.torrent.Name, !candidate.pack
	if query.Type == KindEpisode {
		for _, name := range []string{subtitle.Title, subtitle.Filename} {
			identity, parsed := library.ParseEpisode(name)
			if !parsed {
				continue
			}
			if identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode)) {
				return Result{}, false
			}
			// A numbered file name takes precedence over the uploader's title.
			strong = len(identity.Numbers) == 1
		}
		if candidate.pack && strong && releaseToken.MatchString(subtitle.Title) {
			release = subtitle.Title
		}
	}
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       subtitle.ID.String(),
		SubtitleID:   subtitle.ID.String(),
		Language:     language,
		Forced:       hdbitsForced.MatchString(notes),
		HI:           hearingTag.MatchString(notes) || captionTag.MatchString(subtitle.Title),
		Release:      truncate(release, maxTextRunes),
		FileName:     truncate(subtitle.Filename, maxTextRunes),
		MatchedBy:    matchID,
		verifiedOnly: !strong,
	}
	if ext != ".zip" && ext != ".rar" {
		result.Format = strings.TrimPrefix(ext, ".")
	}
	if !strong {
		result.MatchedBy = matchTitle
	}
	return result, true
}

// Download fetches getdox.php by numeric subtitle ID from the configured site; the passkey never follows a redirect or reaches an error.
func (p *hdbits) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if id, err := strconv.ParseUint(fileID, 10, 63); err != nil || id == 0 {
		return Downloaded{}, fmt.Errorf("%w: an HDBits subtitle ID is required", ErrInvalid)
	}
	downloaded, err := p.api.download(ctx, "/getdox.php", url.Values{"id": {fileID}, "passkey": {p.passkey}})
	if err != nil {
		return Downloaded{}, err
	}
	// A refused passkey or removed subtitle comes back as a page or JSON rather than a file.
	if trimmed := bytes.TrimSpace(downloaded.Data); archiveKind(downloaded.Data) == "" && (len(trimmed) == 0 || trimmed[0] == '<' || trimmed[0] == '{') {
		return Downloaded{}, errors.New("HDBits returned no subtitle file; check the passkey or whether the subtitle still exists")
	}
	return downloaded, nil
}

// Test checks the username and passkey with the API's test call.
func (p *hdbits) Test(ctx context.Context) (string, error) {
	if _, err := p.call(ctx, "/api/test", map[string]any{}, nil); err != nil {
		return "", err
	}
	return "signed in as " + truncate(p.username, 64), nil
}
