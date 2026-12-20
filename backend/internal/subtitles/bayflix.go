package subtitles

import (
	"cmp"
	"context"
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
)

const (
	providerTypeBayflix = "bayflix"
	bayflixEndpoint     = "https://bayflix.sb"
	bayflixDownload     = "/api/subtitles/download/"
)

// bayflixInterval paces the public API per endpoint.
var bayflixInterval = 2 * time.Second

var (
	bayflixID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// bayflixPath bounds a listed same-site file path so it fits a download ID with the pack suffix.
	bayflixPath    = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{1,110}$`)
	bayflixEpisode = regexp.MustCompile(`(?i)\b(?:s\d{1,2}[ .-]*e\d{1,4}(?:[ .-]*e\d{1,4}|[ .]*-[ .]*\d{2,3})*|\d{1,2}x\d{1,3})\b`)
	bayflixYear    = regexp.MustCompile(`\s*[(\[]?(?:19|20)\d\d[)\]]?\s*$`)
	bayflixDate    = regexp.MustCompile(`^(\d{4})-`)
	bayflixFPS     = regexp.MustCompile(`(?i)\bFPS:\s*(\d{1,3}(?:\.\d{1,3})?)`)
	bayflixCDs     = regexp.MustCompile(`(?i)\bCDs?:\s*(\d{1,2})\b`)
)

// bayflix reads the public JSON subtitle search of Bayflix, Bulgarian subtitles for movies and series, by title.
type bayflix struct {
	id   string
	name string
	api  *keyedAPI
}

type bayflixItem struct {
	ID          flexString `json:"_id"`
	Title       string     `json:"title"`
	Releases    nameList   `json:"release_name"`
	ReleaseDate string     `json:"release_date"`
	MediaType   string     `json:"media_type"`
	Description string     `json:"description"`
	Link        string     `json:"subtitle_link"`
}

func newBayflix(cfg Provider, client *http.Client) (*bayflix, error) {
	api, err := newKeyedAPI("Bayflix", cfg, client, bayflixEndpoint, "", "", bayflixInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Accept": {"application/json, text/plain, */*"}, "Referer": {api.endpoint + "/"}}
	return &bayflix{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *bayflix) ID() string   { return p.id }
func (p *bayflix) Name() string { return p.name }

// Search asks for the movie or series title. A movie listing with the exact title and year, or a series listing
// with the exact title naming only the wanted episode, can be downloaded automatically. A listing naming several
// episodes is a pack only its archive can confirm; a movie without a matching year stays manual.
func (p *bayflix) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := strings.TrimSpace(query.Query)
	if title == "" || !wantsBulgarian(query) || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	items, err := p.search(ctx, title)
	if err != nil {
		return nil, err
	}
	results := []Result{}
	for _, item := range items {
		fileID := p.fileID(item)
		if fileID == "" || slices.ContainsFunc(results, func(r Result) bool { return r.SubtitleID == string(item.ID) }) {
			continue
		}
		exact, ok := item.matches(query)
		if !ok {
			continue
		}
		fps, _ := strconv.ParseFloat(firstGroup(bayflixFPS, item.Description), 64)
		result := Result{ProviderID: p.id, ProviderName: p.name, FileID: fileID, SubtitleID: string(item.ID), Language: "bg", FPS: fps, MatchedBy: matchID}
		releases := []string(item.Releases)
		if query.Type == KindEpisode {
			kept, ok := episodeReleases(query, releases)
			if !ok {
				continue
			}
			releases = kept
			if !exact {
				result.FileID += packSuffix
			}
		}
		if !exact {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		result.Release = truncate(cmp.Or(bestRelease(query.Video, releases), item.Title), maxTextRunes)
		results = append(results, result)
	}
	return verifyPacks(ctx, p, query, results)
}

// matches keeps a listing of the same kind with the exact title. A movie must not name an episode, more than one
// disc or another year; it is exact when its year is the wanted one. An episode listing must name the wanted episode
// in its releases or description, and is exact when it names no other.
func (item bayflixItem) matches(query SearchQuery) (exact, ok bool) {
	kind := map[string]string{"movie": KindMovie, "film": KindMovie, "tv": KindEpisode, "series": KindEpisode, "show": KindEpisode, "episode": KindEpisode}[strings.ToLower(strings.TrimSpace(item.MediaType))]
	title := bayflixEpisode.ReplaceAllString(strings.ReplaceAll(item.Title, "_", " "), " ")
	if (kind != "" && kind != query.Type) || (!sameName(title, query.Query) && !sameName(bayflixYear.ReplaceAllString(title, ""), query.Query)) {
		return false, false
	}
	wanted, other := false, false
	text := strings.Join(append([]string{item.Title, item.Description}, item.Releases...), "\n")
	for _, marker := range bayflixEpisode.FindAllString(strings.ReplaceAll(text, "_", " "), -1) {
		identity, ok := library.ParseEpisode(marker)
		found := ok && identity.Season == query.Season && slices.Contains(identity.Numbers, query.Episode)
		wanted = wanted || found
		other = other || !found || len(identity.Numbers) > 1
	}
	if query.Type == KindEpisode {
		return !other, wanted
	}
	year := atoi(firstGroup(bayflixDate, item.ReleaseDate+"-"))
	if wanted || other || atoi(firstGroup(bayflixCDs, item.Description)) > 1 || (year > 0 && query.Year > 0 && (year < query.Year-1 || year > query.Year+1)) {
		return false, false
	}
	return year > 0 && year == query.Year, true
}

// fileID is the listed ID, or a listed file path on the configured site when the listing gives one other than the
// ID's download route. Links to other sites, with a query or outside the endpoint are ignored.
func (p *bayflix) fileID(item bayflixItem) string {
	id := string(item.ID)
	if !bayflixID.MatchString(id) {
		return ""
	}
	base, err := url.Parse(p.api.endpoint)
	link, linkErr := url.Parse(strings.TrimSpace(item.Link))
	if err != nil || linkErr != nil || item.Link == "" {
		return id
	}
	link = base.ResolveReference(link)
	route, inside := strings.CutPrefix(link.Path, base.Path)
	if !sameOrigin(base, link) || !inside || link.User != nil || link.RawQuery != "" || link.Fragment != "" || path.Clean(route) != route || !bayflixPath.MatchString(route) || route == bayflixDownload+id {
		return id
	}
	return route
}

func (p *bayflix) search(ctx context.Context, title string) ([]bayflixItem, error) {
	var items []bayflixItem
	if err := p.api.getJSON(ctx, "/api/subtitles/search", url.Values{"title": {title}}, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// Download fetches the subtitle by its ID, or the listed file path, from the configured site.
func (p *bayflix) Download(ctx context.Context, fileID string) (Downloaded, error) {
	ref, pack := strings.CutSuffix(fileID, packSuffix)
	route := bayflixDownload + ref
	if strings.HasPrefix(ref, "/") {
		route = ref
	}
	if !(bayflixID.MatchString(ref) || (bayflixPath.MatchString(ref) && path.Clean(ref) == ref)) {
		return Downloaded{}, fmt.Errorf("%w: a Bayflix subtitle ID is required", ErrInvalid)
	}
	return siteArchive(ctx, p.api, route, nil, pack)
}

// Test searches a well-known movie and checks the API lists subtitles for it.
func (p *bayflix) Test(ctx context.Context) (string, error) {
	items, err := p.search(ctx, "The Matrix")
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", errors.New("Bayflix returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
