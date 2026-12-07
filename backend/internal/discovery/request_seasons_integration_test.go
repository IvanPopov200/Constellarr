package discovery_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const seasonSeries = "tt2234567"

// seasonCatalog serves a three-season synthetic series: TMDB lists every season, and OMDb returns only the seasons it has loaded.
type seasonCatalog struct {
	mu     sync.Mutex
	listed []int
	loaded map[int]bool
}

func (c *seasonCatalog) load(seasons ...int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, season := range seasons {
		c.loaded[season] = true
	}
}

type seasonEnv struct {
	*environment
	catalog *seasonCatalog
	t       *testing.T
}

func newSeasonEnv(t *testing.T) *seasonEnv {
	t.Helper()
	catalog := &seasonCatalog{listed: []int{0, 1, 2, 3}, loaded: map[int]bool{1: true}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		catalog.mu.Lock()
		defer catalog.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch path := strings.TrimPrefix(r.URL.Path, "/tmdb/3/"); {
		case path == "find/"+seasonSeries:
			fmt.Fprint(w, `{"movie_results":[],"tv_results":[{"id":4242,"name":"Synthetic Series","first_air_date":"2020-01-01"}]}`)
		case path == "tv/4242":
			seasons := []map[string]any{}
			for _, number := range catalog.listed {
				seasons = append(seasons, map[string]any{"season_number": number, "name": fmt.Sprintf("Season %d", number)})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 4242, "name": "Synthetic Series", "first_air_date": "2020-01-01",
				"number_of_seasons": len(catalog.listed) - 1, "seasons": seasons, "external_ids": map[string]string{"imdb_id": seasonSeries}})
		case strings.HasPrefix(r.URL.Path, "/tmdb/"):
			http.Error(w, `{"status_message":"Unknown endpoint"}`, http.StatusNotFound)
		case r.URL.Query().Get("i") != seasonSeries:
			fmt.Fprint(w, `{"Response":"False","Error":"Movie not found!"}`)
		case r.URL.Query().Get("Season") == "":
			fmt.Fprintf(w, `{"Title":"Synthetic Series","Year":"2020","Released":"01 Jan 2020","imdbID":%q,"Type":"series","totalSeasons":"%d","Response":"True"}`,
				seasonSeries, len(catalog.listed)-1)
		default:
			season, _ := strconv.Atoi(r.URL.Query().Get("Season"))
			if !catalog.loaded[season] {
				fmt.Fprint(w, `{"Response":"False","Error":"Series or season not found!"}`)
				return
			}
			fmt.Fprintf(w, `{"Season":"%d","Episodes":[{"Title":"Part one","Released":"2020-%02d-01","Episode":"1","imdbID":"tt95%02d001"},`+
				`{"Title":"Part two","Released":"2020-%02d-08","Episode":"2","imdbID":"tt95%02d002"}],"Response":"True"}`, season, season, season, season, season)
		}
	}))
	t.Cleanup(server.Close)
	return &seasonEnv{newEnvironment(t, envOptions{metadata: &omdbFixture{Server: server}, withActor: true}), catalog, t}
}

var seasonApprover = callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryWrite}}

// ask requests the series for user; nil seasons asks for the whole series.
func (e *seasonEnv) ask(user string, seasons []int) (int, discovery.Request) {
	e.t.Helper()
	input := map[string]any{"mediaType": "tv", "providerId": seasonSeries, "title": "Synthetic Series", "year": 2020}
	if seasons != nil {
		input["seasons"] = seasons
	}
	body, _ := json.Marshal(input)
	status, raw := e.call(e.t, http.MethodPost, "/api/v1/requests", string(body), callOptions{user: user})
	if status >= 300 {
		return status, discovery.Request{}
	}
	return status, decode[discovery.Request](e.t, raw)
}

func (e *seasonEnv) approve(id, mode string) discovery.Request {
	e.t.Helper()
	status, raw := e.call(e.t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(id)+"/approve", `{"monitorMode":"`+mode+`","search":"manual"}`, seasonApprover)
	if status != http.StatusOK {
		e.t.Fatalf("approve %s: status %d, body %s", id, status, raw)
	}
	return decode[discovery.Request](e.t, raw)
}

func (e *seasonEnv) request(id string) discovery.Request {
	e.t.Helper()
	_, raw := e.call(e.t, http.MethodGet, "/api/v1/requests/"+url.PathEscape(id), "", seasonApprover)
	return decode[discovery.Detail](e.t, raw).Request
}

func (e *seasonEnv) sync() {
	e.t.Helper()
	if _, err := e.service.Sync(e.t.Context()); err != nil {
		e.t.Fatalf("Sync: %v", err)
	}
}

func (e *seasonEnv) series() tv.Series {
	e.t.Helper()
	found, err := e.tv.Store.FindIMDb(e.t.Context(), seasonSeries)
	if err != nil {
		e.t.Fatalf("FindIMDb: %v", err)
	}
	series, err := e.tv.Get(e.t.Context(), found.ID)
	if err != nil {
		e.t.Fatalf("Get: %v", err)
	}
	return series
}

// monitoredSeasons lists the seasons whose loaded episodes are all monitored, and fails when a season is partly monitored.
func (e *seasonEnv) monitoredSeasons() []int {
	e.t.Helper()
	monitored := map[int]bool{}
	for _, episode := range e.series().Episodes {
		if seen, ok := monitored[episode.Season]; ok && seen != episode.Monitored {
			e.t.Fatalf("season %d is partly monitored", episode.Season)
		}
		monitored[episode.Season] = episode.Monitored
	}
	seasons := []int{}
	for season, on := range monitored {
		if on {
			seasons = append(seasons, season)
		}
	}
	slices.Sort(seasons)
	return seasons
}

func (e *seasonEnv) refresh() {
	e.t.Helper()
	if _, err := e.tv.Refresh(e.t.Context(), e.series().ID); err != nil {
		e.t.Fatalf("Refresh: %v", err)
	}
}

// Approving one season fulfils only the requests that season covers, credited to the approver; the sync loop leaves
// requests for unmonitored seasons and the whole series pending, and a whole-series approval clears the season restriction.
func TestSeasonApprovalFulfilsOnlyCoveredRequests(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2, 3)
	_, first := env.ask(testUserA, []int{1})
	_, same := env.ask("user-d", []int{1})
	_, other := env.ask(testUserB, []int{2})
	_, whole := env.ask("user-c", nil)

	if got := env.approve(first.ID, "all"); got.Status != discovery.StatusApproved || got.DecidedBy != testApprover {
		t.Fatalf("approved season request = %+v; want approved by the approver", got)
	}
	env.refresh()
	env.sync()
	if got := env.request(same.ID); got.Status != discovery.StatusApproved || got.DecidedBy != testApprover {
		t.Fatalf("other request for the approved season = %+v; want approved and credited to the approver", got)
	}
	for _, id := range []string{other.ID, whole.ID} {
		if got := env.request(id); got.Status != discovery.StatusPending || got.DecidedBy != "" {
			t.Fatalf("request outside the approved season = %+v; want it still pending", got)
		}
	}
	// Interactive search adds without downloading automatically, so the approver picks season 1's release.
	if series := env.series(); series.MonitorMode != "none" || !series.Monitored || series.SeasonModes[1] != "all" || len(series.SeasonModes) != 1 || *series.AutoDownload {
		t.Fatalf("series after a season approval = mode %q, seasons %v, automatic %v; want only season 1 monitored for a manual pick", series.MonitorMode, series.SeasonModes, *series.AutoDownload)
	}
	if got := env.monitoredSeasons(); !slices.Equal(got, []int{1}) {
		t.Fatalf("monitored seasons = %v; want [1]", got)
	}
	// A later request for the monitored season is served by the library, not credited to anyone.
	_, later := env.ask("user-e", []int{1})
	env.sync()
	if got := env.request(later.ID); got.Status != discovery.StatusApproved || got.DecidedBy != "" {
		t.Fatalf("later request for the monitored season = %+v; want approved by the library", got)
	}

	// The whole-series approval replaces the restriction and serves the season 2 request too.
	env.approve(whole.ID, "all")
	if got := env.request(other.ID); got.Status != discovery.StatusApproved || got.DecidedBy != testApprover {
		t.Fatalf("season 2 request after a whole-series approval = %+v; want approved by the approver", got)
	}
	if series := env.series(); series.MonitorMode != "all" || len(series.SeasonModes) != 0 {
		t.Fatalf("series after a whole-series approval = mode %q, seasons %v; want every season", series.MonitorMode, series.SeasonModes)
	}
	if got := env.monitoredSeasons(); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("monitored seasons = %v; want [1 2 3]", got)
	}
}

// Requests that widen the same row at once keep every season; widening an approved request returns it to review.
func TestConcurrentSeasonRequestsKeepEverySeason(t *testing.T) {
	env := newSeasonEnv(t)
	_, request := env.ask(testUserA, []int{1})
	var wg sync.WaitGroup
	for _, seasons := range [][]int{{2}, {3}, {2, 3}, {1}} {
		wg.Go(func() {
			if status, _ := env.ask(testUserA, seasons); status != http.StatusOK {
				t.Errorf("widen with %v: status %d", seasons, status)
			}
		})
	}
	wg.Wait()
	if got := env.request(request.ID); !slices.Equal(got.Seasons, []int{1, 2, 3}) || got.Status != discovery.StatusPending {
		t.Fatalf("request after concurrent widening = %+v; want seasons 1, 2, and 3 pending", got)
	}

	env.approve(request.ID, "all")
	if status, got := env.ask(testUserA, nil); status != http.StatusOK || got.ID != request.ID || got.Status != discovery.StatusPending || len(got.Seasons) != 0 {
		t.Fatalf("whole-series ask on an approved season request = %d %+v; want the same request back in review for the whole series", status, got)
	}
	if status, got := env.ask(testUserA, []int{2}); status != http.StatusOK || len(got.Seasons) != 0 || got.Status != discovery.StatusPending {
		t.Fatalf("season ask on a whole-series request = %d %+v; want it unchanged", status, got)
	}
}

// Seasons that load after the approval keep the approved policy instead of the series' own mode.
func TestUnloadedSeasonKeepsApprovedPolicy(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := context.Background()
	added, err := env.tv.Add(ctx, tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "future"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got := env.monitoredSeasons(); len(got) != 0 || len(added.Episodes) == 0 {
		t.Fatalf("future-only series monitors %v with %d episodes; want season 1 loaded and nothing aired monitored", got, len(added.Episodes))
	}
	_, request := env.ask(testUserA, []int{2})
	env.approve(request.ID, "all")
	env.catalog.load(2, 3)
	env.refresh()
	series := env.series()
	if got := env.monitoredSeasons(); !slices.Equal(got, []int{2}) || series.MonitorMode != "future" || series.SeasonModes[2] != "all" {
		t.Fatalf("after season 2 loaded: monitored %v, mode %q, seasons %v; want only season 2 with the approved policy", got, series.MonitorMode, series.SeasonModes)
	}
	// Episodes added by hand follow the approved season policy too.
	episode, err := env.tv.AddEpisode(ctx, series.ID, tv.Episode{Season: 2, Number: 3, Title: "Part three", AirDate: "2020-02-15"})
	if err != nil || !episode.Monitored {
		t.Fatalf("episode added to season 2 = %+v, %v; want it monitored", episode, err)
	}
}

// A season request is available only when each requested season has loaded and every episode in it has a file,
// even when the missing episodes are not monitored.
func TestSeasonRequestAvailabilityNeedsEveryEpisode(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := context.Background()
	_, request := env.ask(testUserA, []int{1, 2})
	_, single := env.ask(testUserB, []int{1})
	env.approve(request.ID, "all")
	series := env.series()
	cfg, err := env.tv.Config(ctx)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	root := t.TempDir()
	cfg.RootFolders = append(cfg.RootFolders, movies.RootFolder{ID: "tv-files", Path: root})
	if _, err := env.tv.SetConfig(ctx, cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	file := func(episode tv.Episode) {
		t.Helper()
		path := fmt.Sprintf("Synthetic Series - S%02dE%02d.mkv", episode.Season, episode.Number)
		if err := os.WriteFile(filepath.Join(root, path), []byte("synthetic video"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := env.tv.Store.PatchEpisode(ctx, episode.ID, map[string]any{"files": []movies.File{{RootID: "tv-files", Path: path, Size: 15}}}); err != nil {
			t.Fatalf("PatchEpisode: %v", err)
		}
	}
	// One season 1 file with the other episode unmonitored counts one of two, not done.
	file(series.Episodes[0])
	if _, err := env.tv.Store.PatchEpisode(ctx, series.Episodes[1].ID, map[string]any{"monitored": false}); err != nil {
		t.Fatalf("PatchEpisode: %v", err)
	}
	env.sync()
	if got := env.request(single.ID); got.Status != discovery.StatusApproved || got.Delivery.Done != 1 || got.Delivery.Total != 2 {
		t.Fatalf("season 1 request with an unmonitored episode missing = %+v; want approved with 1 of 2", got)
	}
	file(series.Episodes[1])
	env.sync()
	if got := env.request(single.ID); got.Status != discovery.StatusAvailable {
		t.Fatalf("season 1 request with every episode on disk = %+v; want available", got)
	}
	// Season 2 has not loaded yet, so season 1 alone does not finish the wider request.
	if got := env.request(request.ID); got.Status != discovery.StatusApproved || got.Delivery.Total != 2 {
		t.Fatalf("seasons 1 and 2 request before season 2 loads = %+v; want approved", got)
	}
	env.catalog.load(2)
	env.refresh()
	for _, episode := range env.series().Episodes {
		if episode.Season == 2 {
			file(episode)
		}
	}
	env.sync()
	if got := env.request(request.ID); got.Status != discovery.StatusAvailable || got.Delivery.Total != 4 {
		t.Fatalf("seasons 1 and 2 request with both on disk = %+v; want available with 4 episodes", got)
	}
}

// Seasons must be listed by TMDB; all listed seasons is an explicit list that, unlike the whole series, leaves later seasons alone.
func TestSeasonRequestPickerSemantics(t *testing.T) {
	env := newSeasonEnv(t)
	for _, seasons := range [][]int{{}, {0}, {4}, {-1}} {
		if status, _ := env.ask(testUserA, seasons); status != http.StatusBadRequest {
			t.Fatalf("request for seasons %v: status %d; want 400", seasons, status)
		}
	}
	movie, _ := json.Marshal(map[string]any{"mediaType": "movie", "providerId": "tt0133093", "title": "The Matrix", "seasons": []int{1}})
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests", string(movie), callOptions{user: testUserA}); status != http.StatusBadRequest {
		t.Fatalf("movie request with seasons: status %d, body %s; want 400", status, raw)
	}
	_, listed := env.ask(testUserA, []int{3, 1, 2, 1})
	if !slices.Equal(listed.Seasons, []int{1, 2, 3}) {
		t.Fatalf("seasons = %v; want sorted, distinct 1, 2, 3", listed.Seasons)
	}
	if _, whole := env.ask(testUserB, nil); whole.Seasons == nil || len(whole.Seasons) != 0 {
		t.Fatalf("whole-series request seasons = %#v; want an empty list", whole.Seasons)
	}
	env.catalog.load(2, 3)
	env.approve(listed.ID, "all")
	env.refresh()
	// A fourth season appears after the approval: the listed seasons stay as approved and it is not monitored.
	env.catalog.mu.Lock()
	env.catalog.listed = append(env.catalog.listed, 4)
	env.catalog.mu.Unlock()
	env.catalog.load(4)
	env.refresh()
	if got := env.monitoredSeasons(); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("monitored seasons after season 4 appeared = %v; want 1, 2, and 3", got)
	}
}

// First and latest season modes only make sense for the whole series, so a season approval refuses them.
func TestSeasonApprovalRefusesSeriesWideModes(t *testing.T) {
	env := newSeasonEnv(t)
	_, request := env.ask(testUserA, []int{2})
	status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(request.ID)+"/approve", `{"monitorMode":"latest","search":"manual"}`, seasonApprover)
	if status != http.StatusBadRequest || env.request(request.ID).Status != discovery.StatusPending {
		t.Fatalf("latest-season approval of a season request: status %d, body %s; want 400 and the request still pending", status, raw)
	}
}
