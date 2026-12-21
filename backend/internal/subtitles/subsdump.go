package subtitles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/language"
)

const providerTypeSubsDump = "subsdump"

// subsDumpInterval paces a self-hosted server; eight languages with a title fallback still fit the provider timeout.
var subsDumpInterval = 500 * time.Millisecond

var subsDumpID = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// subsDumpCodes are the ISO 639-3 codes SubsDump resolves; Brazilian Portuguese is the only regional code, por-BR.
var subsDumpCodes = strings.Fields(`ara aze bel ben bos bul cat ces dan deu ell eng epo est eus fas fin fra heb hin hrv hun hye ind isl ita
	jpn kal kan kat khm kin kor kur lav lit mal mkd mni mon msa mya nep nld nor pan pol por pus ron rus sin slk slv som spa sqi srp
	sun swa swe tam tel tgl tha tur ukr urd vie yor zho`)

func subsDumpCode(tag string) string {
	parsed, err := language.Parse(tag)
	if err != nil {
		return ""
	}
	base, _ := parsed.Base()
	code := base.ISO3()
	// The language parser canonicalizes Tagalog to Filipino.
	if code == "fil" {
		return "tgl"
	}
	if region, confidence := parsed.Region(); code == "por" && region.String() == "BR" && confidence == language.Exact {
		return "por-BR"
	}
	if !slices.Contains(subsDumpCodes, code) {
		return ""
	}
	return code
}

type subsDump struct {
	id   string
	name string
	// api is nil until a server address is saved, so a draft never sends a request.
	api *keyedAPI
}

func newSubsDump(cfg Provider, client *http.Client) (*subsDump, error) {
	p := &subsDump{id: cfg.ID, name: cfg.Name}
	if strings.TrimSpace(cfg.Settings["endpoint"]) == "" {
		return p, nil
	}
	header := ""
	if strings.TrimSpace(cfg.Settings["apiKey"]) != "" {
		header = "X-API-Key"
	}
	api, err := newKeyedAPI("SubsDump", cfg, client, "", header, "", subsDumpInterval)
	if err != nil {
		return nil, err
	}
	if base, _ := url.Parse(api.endpoint); base.User != nil || strings.ContainsAny(api.endpoint, "?#") || strings.HasSuffix(base.Path, "/api/v1") {
		return nil, fmt.Errorf("%w: the SubsDump server URL must be its base address without credentials, a query or /api/v1", ErrInvalid)
	}
	// The API key may only reach the configured origin.
	api.client.CheckRedirect = sameOriginRedirects
	api.status = func(route string, response *http.Response) error {
		archive := strings.HasSuffix(route, "/archive")
		switch status := response.StatusCode; {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			if header == "" {
				return fmt.Errorf("%w: SubsDump requires an API key", ErrNotConfigured)
			}
			return fmt.Errorf("%w: SubsDump rejected the API key", ErrNotConfigured)
		case status == http.StatusTooManyRequests:
			return statusOnlyError("SubsDump", response)
		case status == http.StatusServiceUnavailable:
			return errors.New("SubsDump is still preparing its archive (HTTP 503)")
		case status == http.StatusNotFound && archive:
			return fmt.Errorf("%w: SubsDump no longer has this subtitle archive", ErrNotFound)
		case status == http.StatusUnprocessableEntity && archive:
			return fmt.Errorf("%w: SubsDump could not use this subtitle archive", ErrInvalid)
		}
		return fmt.Errorf("SubsDump request failed with HTTP %d", response.StatusCode)
	}
	p.api = api
	return p, nil
}

func (p *subsDump) ID() string   { return p.id }
func (p *subsDump) Name() string { return p.name }

func (p *subsDump) ready() error {
	if p.api == nil {
		return fmt.Errorf("%w: add the SubsDump server URL", ErrNotConfigured)
	}
	return nil
}

type subsDumpRecord struct {
	ID    int64 `json:"id"`
	Media struct {
		Title  string `json:"title"`
		IMDbID string `json:"imdb_id"`
	} `json:"media"`
	Language struct {
		Code string `json:"code"`
	} `json:"language"`
	Releases        []string `json:"releases"`
	HearingImpaired bool     `json:"hearing_impaired"`
	Archive         struct {
		Available bool `json:"available"`
	} `json:"archive"`
}

// Search asks once per language by IMDb ID, and by title when there is no ID or no usable hit.
func (p *subsDump) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	if err := p.ready(); err != nil {
		return nil, err
	}
	codes := []string{}
	for _, tag := range query.Languages {
		if code := subsDumpCode(tag); code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	episode := query.Type == KindEpisode
	imdb := query.IMDbID
	if episode {
		imdb = query.ParentIMDbID
	}
	// SubsDump stores IMDb numbers and returns them as tt plus at least seven digits.
	if imdb = strings.ToLower(strings.TrimSpace(imdb)); imdbTitleID.MatchString(imdb) {
		number, _ := strconv.ParseInt(imdb[2:], 10, 64)
		imdb = fmt.Sprintf("tt%07d", number)
	} else {
		imdb = ""
	}
	title := truncate(strings.TrimSpace(query.Query), 255)
	if imdb == "" && title == "" {
		return nil, fmt.Errorf("%w: a video title or IMDb ID is needed to search", ErrInvalid)
	}
	if len(codes) == 0 || (episode && (query.Season < 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	results := []Result{}
	for _, code := range codes {
		// release and year only order results on the server; every filter is checked again here.
		params := url.Values{"language": {code}, "per_page": {"100"}}
		if release := truncate(query.VideoName, 512); release != "" {
			params.Set("release", release)
		}
		route := "/api/v1/movies/" + imdb + "/subtitles"
		if episode {
			route = fmt.Sprintf("/api/v1/series/%s/seasons/%d/episodes/%d/subtitles", imdb, query.Season, query.Episode)
		} else if query.Year >= 1870 && query.Year <= 2200 {
			params.Set("year", strconv.Itoa(query.Year))
		}
		var found []Result
		if imdb != "" {
			records, err := p.search(ctx, route, params)
			if err != nil {
				return nil, err
			}
			found = p.results(query, code, imdb, records)
		}
		if len(found) == 0 && title != "" {
			params.Set("title", title)
			params.Set("media_type", "movie")
			if episode {
				params.Set("media_type", "episode")
				params.Set("season", strconv.Itoa(query.Season))
				params.Set("episode", strconv.Itoa(query.Episode))
			}
			records, err := p.search(ctx, "/api/v1/subtitles", params)
			if err != nil {
				return nil, err
			}
			found = p.results(query, code, imdb, records)
		}
		results = append(results, found...)
	}
	return results, nil
}

func (p *subsDump) search(ctx context.Context, route string, params url.Values) ([]subsDumpRecord, error) {
	var body struct {
		Subtitles []subsDumpRecord `json:"subtitles"`
	}
	if err := p.api.getJSON(ctx, route, params, &body); err != nil {
		return nil, err
	}
	return body.Subtitles, nil
}

// The response's media year, season and episode echo the request, so only the title, IMDb ID and releases identify a subtitle.
func (p *subsDump) results(query SearchQuery, code, imdb string, records []subsDumpRecord) []Result {
	titles := map[string]bool{imdb: true}
	for _, record := range records {
		if named, _, _ := subsarrTitle(query, record.Media.Title); named {
			titles[strings.ToLower(record.Media.IMDbID)] = true
		}
	}
	delete(titles, "")
	tag, _ := NormalizeLanguage(code)
	results := []Result{}
	for _, record := range records {
		recordIMDb := strings.ToLower(strings.TrimSpace(record.Media.IMDbID))
		if record.ID <= 0 || !record.Archive.Available || record.Language.Code != code || tag == "" || (imdb != "" && recordIMDb != "" && recordIMDb != imdb) {
			continue
		}
		reliable := imdb != "" && recordIMDb == imdb
		named, season, year := subsarrTitle(query, record.Media.Title)
		if (!reliable && !named) || (season > 0 && (query.Type != KindEpisode || season != query.Season)) ||
			(year > 0 && query.Type == KindMovie && query.Year > 0 && year != query.Year) {
			continue
		}
		release, exact, ok := subsDumpRelease(query, record.Releases, reliable || (year > 0 && year == query.Year))
		if !ok {
			continue
		}
		id := strconv.FormatInt(record.ID, 10)
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       id,
			SubtitleID:   id,
			Language:     tag,
			HI:           record.HearingImpaired || slices.ContainsFunc(record.Releases, hearingTag.MatchString),
			Forced:       slices.ContainsFunc(record.Releases, legendasForced.MatchString),
			Release:      truncate(release, maxTextRunes),
			MatchedBy:    matchID,
		}
		if !exact || (!reliable && len(titles) > 1) || conflicts(query, release, 0) {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	return results
}

// The server's episode filter is a prefix match on release text, so S01E2 also finds S01E20. An archive that also
// covers other episodes stays manual; the download picks this episode's file from it.
func subsDumpRelease(query SearchQuery, releases []string, confirmedMovie bool) (release string, exact, ok bool) {
	releases = slices.DeleteFunc(slices.Clone(releases), func(release string) bool { return strings.TrimSpace(release) == "" })
	if query.Type != KindEpisode {
		return subsarrRelease(query, releases, confirmedMovie)
	}
	matching := slices.DeleteFunc(slices.Clone(releases), func(release string) bool {
		_, exact, ok := subsarrRelease(query, []string{release}, false)
		return !ok || !exact
	})
	if len(matching) == 0 {
		return subsarrRelease(query, releases, false)
	}
	release, exact, _ = subsarrRelease(query, matching, false)
	return release, exact && len(matching) == len(releases), true
}

// Download fetches the subtitle's original ZIP by ID below the configured server; the archive is picked from later
// for the video, because the server's content route returns the largest file even when it is another episode.
func (p *subsDump) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if err := p.ready(); err != nil {
		return Downloaded{}, err
	}
	if !subsDumpID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a SubsDump subtitle ID is required", ErrInvalid)
	}
	downloaded, err := p.api.download(ctx, "/api/v1/subtitles/"+fileID+"/archive", nil)
	if err != nil {
		return Downloaded{}, err
	}
	if archiveKind(downloaded.Data) != "zip" {
		return Downloaded{}, errors.New("SubsDump returned no subtitle archive")
	}
	return downloaded, nil
}

// Test reads the server's info and checks it serves the SubsDump v1 API and has finished importing.
func (p *subsDump) Test(ctx context.Context) (string, error) {
	if err := p.ready(); err != nil {
		return "", err
	}
	var info struct {
		Name       string `json:"name"`
		APIVersion string `json:"api_version"`
		Ready      bool   `json:"ready"`
		Features   struct {
			Authentication bool `json:"api_authentication"`
		} `json:"features"`
	}
	if err := p.api.getJSON(ctx, "/api/v1/info", nil, &info); err != nil {
		return "", err
	}
	if info.Name != "SubsDump" || info.APIVersion != "v1" {
		return "", errors.New("the server URL does not serve the SubsDump v1 API")
	}
	if !info.Ready {
		return "", errors.New("SubsDump is reachable but still preparing its archive")
	}
	if info.Features.Authentication {
		return "SubsDump server reachable, API key accepted", nil
	}
	return "SubsDump server reachable", nil
}
