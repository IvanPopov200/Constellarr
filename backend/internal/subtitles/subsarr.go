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
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const providerTypeSubsarr = "subsarr"

// subsarrInterval paces a self-hosted server; eight languages with a title fallback still fit the provider timeout.
var subsarrInterval = 500 * time.Millisecond

var (
	subsarrID     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	subsarrYear   = regexp.MustCompile(` (\d{4})$`)
	subsarrSeason = regexp.MustCompile(` (?:([a-z]+) season|season (\d{1,2}))$`)
)

// subsarrLanguages are Subscene language slugs that differ from Subsource's names or are missing there.
var subsarrLanguages = [][2]string{
	{"chinese_bg_code", "zh"}, {"cambodian-khmer", "km"}, {"pashto", "ps"}, {"esperanto", "eo"}, {"ukranian", "uk"},
	{"kinyarwanda", "rw"}, {"punjabi", "pa"}, {"sundanese", "su"}, {"yoruba", "yo"},
}

// subsarrName finds the Subscene slug for a language; Subscene kept regions apart only for Brazilian Portuguese.
func subsarrName(language string) string {
	if strings.EqualFold(language, "pt-BR") {
		return "brazilian_portuguese"
	}
	base := languageBase(language)
	for _, pair := range subsarrLanguages {
		if pair[1] == base {
			return pair[0]
		}
	}
	return subsourceName(base)
}

func subsarrLanguage(name string) string {
	for _, pair := range subsarrLanguages {
		if pair[0] == name {
			return pair[1]
		}
	}
	return subsourceLanguage(name)
}

type subsarr struct {
	id   string
	name string
	// api is nil until a server address is saved, so a draft never sends a request.
	api *keyedAPI
}

func newSubsarr(cfg Provider, client *http.Client) (*subsarr, error) {
	p := &subsarr{id: cfg.ID, name: cfg.Name}
	if strings.TrimSpace(cfg.Settings["endpoint"]) == "" {
		return p, nil
	}
	api, err := newKeyedAPI("Subsarr", cfg, client, "", "", "", subsarrInterval)
	if err != nil {
		return nil, err
	}
	if base, _ := url.Parse(api.endpoint); base.User != nil || strings.ContainsAny(api.endpoint, "?#") || strings.HasSuffix(base.Path, "/api/v1") {
		return nil, fmt.Errorf("%w: the Subsarr server URL must be its base address without credentials, a query or /api/v1", ErrInvalid)
	}
	api.client.CheckRedirect = sameOriginRedirects
	api.status = func(route string, response *http.Response) error {
		switch {
		case response.StatusCode == http.StatusTooManyRequests:
			return statusOnlyError("Subsarr", response)
		case response.StatusCode == http.StatusNotFound && strings.HasSuffix(route, "/download"):
			return fmt.Errorf("%w: Subsarr no longer has this subtitle", ErrNotFound)
		}
		return fmt.Errorf("Subsarr request failed with HTTP %d", response.StatusCode)
	}
	p.api = api
	return p, nil
}

func (p *subsarr) ID() string   { return p.id }
func (p *subsarr) Name() string { return p.name }

func (p *subsarr) ready() error {
	if p.api == nil {
		return fmt.Errorf("%w: add the Subsarr server URL", ErrNotConfigured)
	}
	return nil
}

type subsarrItem struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	IMDbID    string          `json:"imdb_id"`
	Language  string          `json:"language"`
	HI        bool            `json:"hi"`
	Releases  json.RawMessage `json:"releases"`
	Filename  string          `json:"filename"`
	Format    string          `json:"format"`
	Downloads int             `json:"downloads"`
}

// Search asks once per language by IMDb ID, and by title when there is no ID or no usable hit.
func (p *subsarr) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	if err := p.ready(); err != nil {
		return nil, err
	}
	names := []string{}
	for _, language := range query.Languages {
		if name := subsarrName(language); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	imdb := query.IMDbID
	if query.Type == KindEpisode {
		imdb = query.ParentIMDbID
	}
	if imdb = strings.ToLower(strings.TrimSpace(imdb)); !imdbTitleID.MatchString(imdb) {
		imdb = ""
	}
	title := strings.TrimSpace(query.Query)
	if imdb == "" && title == "" {
		return nil, fmt.Errorf("%w: a video title or IMDb ID is needed to search", ErrInvalid)
	}
	episode := query.Type == KindEpisode
	if len(names) == 0 || (episode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	// The search filter uses the exact spelling from the archive, including capitalization.
	type languageEntry struct {
		Name string `json:"name"`
	}
	var languages struct {
		Items []languageEntry `json:"items"`
	}
	if err := p.api.getJSON(ctx, "/api/v1/languages", nil, &languages); err != nil {
		return nil, err
	}
	results := []Result{}
	for _, name := range names {
		index := slices.IndexFunc(languages.Items, func(item languageEntry) bool { return sameName(item.Name, name) })
		if index < 0 {
			code := subsarrLanguage(name)
			index = slices.IndexFunc(languages.Items, func(item languageEntry) bool { return subsourceLanguage(item.Name) == code })
			if index < 0 {
				continue
			}
			name = strings.ToLower(languages.Items[index].Name)
		}
		params := url.Values{"language": {languages.Items[index].Name}, "per_page": {"100"}}
		if episode {
			params.Set("season", strconv.Itoa(query.Season))
			params.Set("episode", strconv.Itoa(query.Episode))
		}
		var found []Result
		if imdb != "" {
			// Subsarr's dump importer leaves the database year at zero.
			items, err := p.search(ctx, params, url.Values{"imdb_id": {imdb}})
			if err != nil {
				return nil, err
			}
			found = p.results(query, name, imdb, items)
		}
		if len(found) == 0 && title != "" {
			items, err := p.search(ctx, params, url.Values{"query": {title}})
			if err != nil {
				return nil, err
			}
			found = p.results(query, name, imdb, items)
		}
		results = append(results, found...)
	}
	return results, nil
}

func (p *subsarr) search(ctx context.Context, params, extra url.Values) ([]subsarrItem, error) {
	search := url.Values{}
	for _, values := range []url.Values{params, extra} {
		for key, value := range values {
			search[key] = value
		}
	}
	var body struct {
		Items []subsarrItem `json:"items"`
	}
	if err := p.api.getJSON(ctx, "/api/v1/subtitles/search", search, &body); err != nil {
		return nil, err
	}
	return body.Items, nil
}

// A title shared by multiple IMDb IDs is ambiguous without an exact ID match.
func (p *subsarr) results(query SearchQuery, name, imdb string, items []subsarrItem) []Result {
	titles := map[string]bool{imdb: true}
	for _, item := range items {
		if named, _, _ := subsarrTitle(query, item.Title); named {
			titles[strings.ToLower(strings.TrimSpace(item.IMDbID))] = true
		}
	}
	delete(titles, "")
	results := []Result{}
	for _, item := range items {
		itemIMDb := strings.ToLower(strings.TrimSpace(item.IMDbID))
		if !subsarrID.MatchString(item.ID) || !sameName(item.Language, name) || (imdb != "" && itemIMDb != "" && itemIMDb != imdb) {
			continue
		}
		reliable := imdb != "" && itemIMDb == imdb
		named, season, year := subsarrTitle(query, item.Title)
		if (!reliable && !named) || (season > 0 && (query.Type != KindEpisode || season != query.Season)) ||
			(year > 0 && query.Type == KindMovie && query.Year > 0 && year != query.Year) {
			continue
		}
		candidates := subsarrReleases(item.Releases)
		stem := strings.TrimSuffix(item.Filename, path.Ext(item.Filename))
		if strings.TrimSpace(stem) != "" {
			candidates = append(candidates, stem)
		}
		release, exact, ok := subsarrRelease(query, candidates, reliable || (year > 0 && year == query.Year))
		if !ok {
			continue
		}
		language := subsarrLanguage(name)
		if language == "" {
			continue
		}
		format := strings.ToLower(item.Format)
		switch format {
		case "", "srt", "ass", "ssa", "vtt":
		default:
			continue
		}
		id := strings.ToLower(item.ID)
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       id,
			SubtitleID:   id,
			Language:     language,
			Format:       format,
			HI:           item.HI || slices.ContainsFunc(candidates, hearingTag.MatchString),
			Forced:       slices.ContainsFunc(candidates, legendasForced.MatchString),
			Downloads:    max(item.Downloads, 0),
			Release:      truncate(release, maxTextRunes),
			FileName:     truncate(path.Base(strings.ReplaceAll(item.Filename, "\\", "/")), maxTextRunes),
			MatchedBy:    matchID,
		}
		if result.FileName == "." {
			result.FileName = ""
		}
		if !exact || (!reliable && len(titles) > 1) || conflicts(query, release, 0) {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	return results
}

// V2 derives titles from slugs, dropping the punctuation around seasons and years.
func subsarrTitle(query SearchQuery, title string) (named bool, season, year int) {
	title = normalName(title)
	for range 2 {
		if sameName(title, query.Query) {
			return true, season, year
		}
		if match := subsarrYear.FindStringSubmatch(title); match != nil && year == 0 {
			year, title = atoi(match[1]), strings.TrimSuffix(title, match[0])
		} else if match := subsarrSeason.FindStringSubmatch(title); match != nil && season == 0 {
			season = atoi(match[2])
			if match[1] != "" {
				season = 1 + slices.Index(subf2mOrdinals, match[1])
			}
			if season == 0 {
				break
			}
			title = strings.TrimSuffix(title, match[0])
		} else {
			break
		}
	}
	return sameName(title, query.Query), season, year
}

// subsarrReleases reads releases, which the server sends as a list, a single string or null.
func subsarrReleases(raw json.RawMessage) []string {
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		var single string
		if json.Unmarshal(raw, &single) == nil {
			list = []string{single}
		}
	}
	return slices.DeleteFunc(list, func(release string) bool { return strings.TrimSpace(release) == "" })
}

// Subsarr searches episode tags as substrings. Check every release and the filename before choosing the best match.
func subsarrRelease(query SearchQuery, candidates []string, confirmedMovie bool) (release string, exact, ok bool) {
	want, title := strconv.Itoa(query.Year), " "+normalName(query.Query)+" "
	partial := false
	for _, candidate := range candidates {
		if edition := quality.Parse(candidate).Edition; edition != "" && edition != query.Video.Edition {
			release = candidate
		}
		identity, parsed := library.ParseEpisode(candidate)
		if query.Type == KindEpisode {
			if !parsed {
				continue
			}
			if identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode)) {
				return "", false, false
			}
			ok = true
			partial = partial || identity.Pack || len(identity.Numbers) != 1
			continue
		}
		if parsed {
			return "", false, false
		}
		if query.Year > 0 {
			for _, year := range yearToken.FindAllString(strings.Replace(" "+normalName(candidate)+" ", title, " ", 1), -1) {
				if year != want {
					return "", false, false
				}
				exact = true
			}
		}
	}
	if query.Type == KindEpisode {
		exact = ok && !partial
	} else {
		exact = exact || confirmedMovie
		ok = true
	}
	if release != "" {
		return release, false, ok
	}
	return bestRelease(query.Video, candidates), exact, ok
}

// Download fetches the listed file by its ID below the configured server; the search's download_url is never used.
func (p *subsarr) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if err := p.ready(); err != nil {
		return Downloaded{}, err
	}
	if !subsarrID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a Subsarr subtitle ID is required", ErrInvalid)
	}
	downloaded, err := p.api.download(ctx, "/api/v1/subtitles/"+strings.ToLower(fileID)+"/download", nil)
	if err != nil {
		return Downloaded{}, err
	}
	// A proxy's sign-in page or an error document is not a subtitle.
	if trimmed := bytes.TrimSpace(downloaded.Data); archiveKind(downloaded.Data) == "" && (len(trimmed) == 0 || trimmed[0] == '<' || trimmed[0] == '{') {
		return Downloaded{}, errors.New("Subsarr returned no subtitle file")
	}
	return downloaded, nil
}

// Test reads the server's info and checks it is Subsarr.
func (p *subsarr) Test(ctx context.Context) (string, error) {
	if err := p.ready(); err != nil {
		return "", err
	}
	var info struct {
		Name string `json:"name"`
	}
	if err := p.api.getJSON(ctx, "/api/v1/info", nil, &info); err != nil {
		return "", err
	}
	if info.Name != "subsarr" {
		return "", errors.New("the server URL does not serve the Subsarr API")
	}
	return "Subsarr server reachable", nil
}
