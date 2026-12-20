package subtitles

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeVladoon = "vladoonmooo"
	vladoonEndpoint     = "https://vladoon.com/subs"
)

// vladoonInterval paces the public API per endpoint.
var vladoonInterval = 2 * time.Second

// vladoon reads the public JSON search of Vladoon Mooo, Bulgarian subtitles for movies and series.
type vladoon struct {
	id   string
	name string
	api  *keyedAPI
}

type vladoonItem struct {
	ID            flexInt  `json:"id"`
	Type          string   `json:"type"`
	IMDbID        string   `json:"imdb_id"`
	Title         string   `json:"title"`
	OriginalTitle string   `json:"original_title"`
	Year          flexInt  `json:"year"`
	Season        flexInt  `json:"season"`
	Episode       flexInt  `json:"episode"`
	EpisodeStart  flexInt  `json:"episode_start"`
	EpisodeEnd    flexInt  `json:"episode_end"`
	Releases      nameList `json:"release_names"`
	Downloads     flexInt  `json:"downloads"`
}

// nameList reads a field that is either one name or a list of names.
type nameList []string

func (n *nameList) UnmarshalJSON(raw []byte) error {
	var one string
	var many []string
	if json.Unmarshal(raw, &one) == nil {
		many = []string{strings.TrimSpace(one)}
	} else if err := json.Unmarshal(raw, &many); err != nil {
		many = nil
	}
	*n = slices.DeleteFunc(many, func(name string) bool { return strings.TrimSpace(name) == "" })
	return nil
}

func newVladoon(cfg Provider, client *http.Client) (*vladoon, error) {
	api, err := newKeyedAPI("Vladoon Mooo", cfg, client, vladoonEndpoint, "", "", vladoonInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Accept": {"application/json, text/plain, */*"}, "Referer": {api.endpoint + "/"}}
	return &vladoon{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *vladoon) ID() string   { return p.id }
func (p *vladoon) Name() string { return p.name }

// Search asks for the movie title, or the series title with SxxEyy, and keeps listings of the same kind that the
// IMDb ID, or the exact title and movie year, identify. Season and multi-episode listings are packs only their
// archive can confirm for the episode.
func (p *vladoon) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	terms := strings.TrimSpace(query.Query)
	if terms == "" || !wantsBulgarian(query) || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	if query.Type == KindEpisode {
		terms += fmt.Sprintf(" S%02dE%02d", query.Season, query.Episode)
	}
	items, err := p.search(ctx, terms)
	if err != nil {
		return nil, err
	}
	results, titles := []Result{}, map[string]bool{}
	for _, item := range items {
		id := item.ID.String()
		if item.ID <= 0 || len(id) > 10 || !item.identified(query) || slices.ContainsFunc(results, func(r Result) bool { return r.SubtitleID == id }) {
			continue
		}
		result := Result{ProviderID: p.id, ProviderName: p.name, FileID: id, SubtitleID: id, Language: "bg", Downloads: int(item.Downloads), MatchedBy: matchID}
		releases := []string(item.Releases)
		if query.Type == KindEpisode {
			exact, covered := item.covers(query)
			kept, ok := episodeReleases(query, releases)
			if !covered || !ok {
				continue
			}
			releases = kept
			if !exact {
				result.FileID += packSuffix
				result.MatchedBy, result.verifiedOnly = matchTitle, true
			}
		}
		result.Release = truncate(cmp.Or(bestRelease(query.Video, releases), item.OriginalTitle, item.Title), maxTextRunes)
		results = append(results, result)
		titles[strings.ToLower(strings.TrimSpace(item.IMDbID))] = true
	}
	// Without the wanted IMDb ID, listings for differently identified titles of the same name stay manual.
	delete(titles, "")
	if wantedIMDb(query) == "" && len(titles) > 1 {
		for i := range results {
			results[i].MatchedBy, results[i].verifiedOnly = matchTitle, true
		}
		return results, nil
	}
	return verifyPacks(ctx, p, query, results)
}

// identified requires the kind to agree and the IMDb ID to match, or, when either side lacks one, the exact
// title and, for a movie, the exact year.
func (item vladoonItem) identified(query SearchQuery) bool {
	kind := map[string]string{"movie": KindMovie, "tv": KindEpisode}[strings.ToLower(item.Type)]
	if kind != query.Type {
		return false
	}
	want := wantedIMDb(query)
	have := strings.ToLower(strings.TrimSpace(item.IMDbID))
	if want != "" && imdbTitleID.MatchString(have) {
		return want == have
	}
	if !sameName(item.OriginalTitle, query.Query) && !sameName(item.Title, query.Query) {
		return false
	}
	return query.Type == KindEpisode || (query.Year > 0 && int(item.Year) == query.Year)
}

// covers reads the listed season and episode or episode range; a listing without episodes is for the whole season.
func (item vladoonItem) covers(query SearchQuery) (exact, ok bool) {
	from := cmp.Or(int(item.EpisodeStart), int(item.Episode))
	to := cmp.Or(int(item.EpisodeEnd), from)
	switch {
	case int(item.Season) != query.Season:
		return false, false
	case from == 0 && to == 0:
		return false, true
	case from > query.Episode || to < query.Episode:
		return false, false
	}
	return from == to, true
}

// episodeReleases keeps the listed releases for the wanted episode or its season; a listing whose releases all
// name other episodes is left out.
func episodeReleases(query SearchQuery, releases []string) ([]string, bool) {
	kept := slices.DeleteFunc(slices.Clone(releases), func(release string) bool {
		identity, ok := library.ParseEpisode(release)
		return ok && (identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode)))
	})
	return kept, len(releases) == 0 || len(kept) > 0
}

func wantsBulgarian(query SearchQuery) bool {
	return slices.ContainsFunc(query.Languages, func(language string) bool { return languageMatches("bg", language) })
}

func (p *vladoon) search(ctx context.Context, terms string) ([]vladoonItem, error) {
	var body struct {
		Results []vladoonItem `json:"results"`
	}
	if err := p.api.getJSON(ctx, "/search-subtitles", url.Values{"q": {terms}}, &body); err != nil {
		return nil, err
	}
	return body.Results, nil
}

// Download fetches the archive by its numeric ID from the configured site.
func (p *vladoon) Download(ctx context.Context, fileID string) (Downloaded, error) {
	id, pack := strings.CutSuffix(fileID, packSuffix)
	if !numericID.MatchString(id) || len(id) > 10 {
		return Downloaded{}, fmt.Errorf("%w: a Vladoon Mooo subtitle ID is required", ErrInvalid)
	}
	return siteArchive(ctx, p.api, "/download/"+id, nil, pack)
}

// Test searches a well-known movie and checks the site lists subtitles for it.
func (p *vladoon) Test(ctx context.Context) (string, error) {
	items, err := p.search(ctx, "The Matrix")
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", errors.New("Vladoon Mooo returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
