package discovery_test

import (
	"cmp"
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
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const seasonSeries = "tt2234567"

// seasonCatalog serves a synthetic series whose OMDb seasons load on demand, and records the season of each indexer search.
type seasonCatalog struct {
	mu       sync.Mutex
	listed   []int
	loaded   map[int]bool
	down     map[int]bool
	searched []string
}

func (c *seasonCatalog) searches() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.searched)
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
	catalog := &seasonCatalog{listed: []int{0, 1, 2, 3}, loaded: map[int]bool{1: true}, down: map[int]bool{}}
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
			if catalog.down[season] {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			if !catalog.loaded[season] {
				fmt.Fprint(w, `{"Response":"False","Error":"Series or season not found!"}`)
				return
			}
			fmt.Fprintf(w, `{"Season":"%d","Episodes":[{"Title":"Part one","Released":"2020-%02d-01","Episode":"1","imdbID":"tt95%02d001"},`+
				`{"Title":"Part two","Released":"2020-%02d-08","Episode":"2","imdbID":"tt95%02d002"}],"Response":"True"}`, season, season, season, season, season)
		}
	}))
	t.Cleanup(server.Close)
	indexer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			fmt.Fprint(w, `<caps><searching><search available="yes" supportedParams="q"/><tv-search available="yes" supportedParams="q,season,ep,imdbid"/></searching></caps>`)
			return
		}
		if r.URL.Query().Get("t") == "get" {
			fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"></nzb>`)
			return
		}
		catalog.mu.Lock()
		catalog.searched = append(catalog.searched, r.URL.Query().Get("season"))
		catalog.mu.Unlock()
		// Season 3 has a release for each episode, so automation has something to grab.
		fmt.Fprint(w, `<rss version="2.0"><channel>`)
		for _, episode := range []string{"1", "2"} {
			if r.URL.Query().Get("season") == "3" && cmp.Or(r.URL.Query().Get("ep"), episode) == episode {
				fmt.Fprintf(w, `<item><title>Synthetic.Series.S03E0%[1]s.1080p.WEB-DL.x264-GROUP</title>`+
					`<guid isPermaLink="false">s3e%[1]s</guid><pubDate>Mon, 02 Jan 2006 15:04:05 -0700</pubDate>`+
					`<enclosure url="http://indexer.example/s3e%[1]s.nzb" length="4096" type="application/x-nzb"/></item>`, episode)
			}
		}
		fmt.Fprint(w, `</channel></rss>`)
	}))
	t.Cleanup(indexer.Close)
	return &seasonEnv{newEnvironment(t, envOptions{metadata: &omdbFixture{Server: server}, indexer: indexer, withActor: true}), catalog, t}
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
	return e.approveWith(id, mode, "manual")
}

func (e *seasonEnv) approveWith(id, mode, search string) discovery.Request {
	e.t.Helper()
	status, raw := e.call(e.t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(id)+"/approve", `{"monitorMode":"`+mode+`","search":"`+search+`"}`, seasonApprover)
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

// list makes TMDB list more seasons without OMDb having loaded them.
func (e *seasonEnv) list(seasons ...int) {
	e.catalog.mu.Lock()
	defer e.catalog.mu.Unlock()
	e.catalog.listed = append(e.catalog.listed, seasons...)
}

// files returns a helper that puts an episode's file on disk in a new root folder.
func (e *seasonEnv) files() func(tv.Episode) {
	e.t.Helper()
	ctx := e.t.Context()
	cfg, err := e.tv.Config(ctx)
	if err != nil {
		e.t.Fatalf("Config: %v", err)
	}
	root := e.t.TempDir()
	cfg.RootFolders = append(cfg.RootFolders, movies.RootFolder{ID: "tv-files", Path: root})
	if _, err := e.tv.SetConfig(ctx, cfg); err != nil {
		e.t.Fatalf("SetConfig: %v", err)
	}
	return func(episode tv.Episode) {
		e.t.Helper()
		path := fmt.Sprintf("Synthetic Series - S%02dE%02d.mkv", episode.Season, episode.Number)
		if err := os.WriteFile(filepath.Join(root, path), []byte("synthetic video"), 0o600); err != nil {
			e.t.Fatal(err)
		}
		if _, err := e.tv.Store.PatchEpisode(ctx, episode.ID, map[string]any{"files": []movies.File{{RootID: "tv-files", Path: path, Size: 15}}}); err != nil {
			e.t.Fatalf("PatchEpisode: %v", err)
		}
	}
}

// Approving one season fulfils only the requests it covers, and a whole-series approval later clears the season restriction.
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
	if series := env.series(); series.MonitorMode != "none" || !series.Monitored || !slices.Equal(series.MonitoredSeasons, []int{1}) || *series.AutoDownload {
		t.Fatalf("series after a season approval = mode %q, seasons %v, automatic %v; want only season 1 monitored for a manual pick", series.MonitorMode, series.MonitoredSeasons, *series.AutoDownload)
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
	if series := env.series(); series.MonitorMode != "all" || len(series.MonitoredSeasons) != 0 {
		t.Fatalf("series after a whole-series approval = mode %q, seasons %v; want every season", series.MonitorMode, series.MonitoredSeasons)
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
	status, got := env.ask(testUserA, nil)
	if status != http.StatusOK || got.ID != request.ID || got.Status != discovery.StatusPending || len(got.Seasons) != 0 {
		t.Fatalf("whole-series ask on an approved season request = %d %+v; want the same request back in review for the whole series", status, got)
	}
	if got.DecidedBy != "" || got.DecidedAt != nil || got.LibraryID != "" {
		t.Fatalf("reopened request = %+v; want the earlier decision cleared", got)
	}
	if _, raw := env.call(t, http.MethodGet, "/api/v1/requests/"+url.PathEscape(request.ID), "", seasonApprover); !strings.Contains(string(raw), `"approved"`) {
		t.Fatalf("reopened request history = %s; want the earlier approval kept", raw)
	}
	if status, got := env.ask(testUserA, []int{2}); status != http.StatusOK || len(got.Seasons) != 0 || got.Status != discovery.StatusPending {
		t.Fatalf("season ask on a whole-series request = %d %+v; want it unchanged", status, got)
	}
}

// Seasons that load after the approval stay monitored whatever the series' own mode, until a chosen series-wide mode replaces them.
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
	// A future-only series does not monitor aired season 2, so the library does not fulfil the request.
	env.sync()
	if got := env.request(request.ID); got.Status != discovery.StatusPending {
		t.Fatalf("season 2 request on a future-only series = %+v; want pending", got)
	}
	env.approve(request.ID, "all")
	// Season 2 could not load at approval; it loads once the provider has it and its missed lookup is retried.
	env.catalog.load(2, 3)
	execSQL(t, env.environment, `DELETE FROM tv_automation WHERE name LIKE 'season-miss-%'`)
	env.refresh()
	series := env.series()
	if got := env.monitoredSeasons(); !slices.Equal(got, []int{2}) || series.MonitorMode != "future" || !slices.Equal(series.MonitoredSeasons, []int{2}) {
		t.Fatalf("after season 2 loaded: monitored %v, mode %q, seasons %v; want only season 2 approved", got, series.MonitorMode, series.MonitoredSeasons)
	}
	// Episodes added by hand to an approved season are monitored too, even after a second approval of it with another mode.
	_, again := env.ask(testUserB, []int{2})
	env.approve(again.ID, "future")
	episode, err := env.tv.AddEpisode(ctx, series.ID, tv.Episode{Season: 2, Number: 3, Title: "Part three", AirDate: "2020-02-15"})
	if err != nil || !episode.Monitored {
		t.Fatalf("episode added to season 2 = %+v, %v; want it monitored", episode, err)
	}

	// A whole-series approval that keeps the future mode still replaces the approved season.
	_, whole := env.ask("user-c", nil)
	env.approve(whole.ID, "future")
	if series := env.series(); len(series.MonitoredSeasons) != 0 || len(env.monitoredSeasons()) != 0 {
		t.Fatalf("after a future whole-series approval: seasons %v, monitored %v; want no approved seasons and nothing aired monitored", series.MonitoredSeasons, env.monitoredSeasons())
	}
	// So does a bulk edit that chooses the same mode.
	_, third := env.ask("user-d", []int{3})
	env.approve(third.ID, "all")
	if _, err := env.tv.Bulk(ctx, tv.BulkInput{IDs: []string{series.ID}, MonitorMode: new("future")}); err != nil {
		t.Fatalf("Bulk: %v", err)
	}
	if series := env.series(); len(series.MonitoredSeasons) != 0 || len(env.monitoredSeasons()) != 0 {
		t.Fatalf("after a future bulk edit: seasons %v, monitored %v; want no approved seasons and nothing aired monitored", series.MonitoredSeasons, env.monitoredSeasons())
	}
}

// A season request is available only when each season has loaded and every episode in it, monitored or not, has a file.
func TestSeasonRequestAvailabilityNeedsEveryEpisode(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := context.Background()
	_, request := env.ask(testUserA, []int{1, 2})
	_, single := env.ask(testUserB, []int{1})
	env.approve(request.ID, "all")
	series := env.series()
	file := env.files()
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
	execSQL(t, env.environment, `DELETE FROM tv_automation WHERE name LIKE 'season-miss-%'`)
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

// A completed refresh from before a season was listed does not make that season's partial catalogue complete.
func TestSeasonRequestAvailabilityNeedsTheSeasonCatalogue(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2, 3)
	_, whole := env.ask(testUserA, nil)
	env.approve(whole.ID, "all")
	for range 5 {
		env.refresh()
	}
	series := env.series()
	if series.LastRefreshAt == nil {
		t.Fatal("the three listed seasons never finished loading")
	}
	env.list(4)
	episode, err := env.tv.AddEpisode(t.Context(), series.ID, tv.Episode{Season: 4, Number: 1, Title: "Part one", AirDate: "2020-04-01"})
	if err != nil {
		t.Fatalf("AddEpisode: %v", err)
	}
	env.files()(episode)
	_, request := env.ask(testUserB, []int{4})
	env.sync()
	if got := env.request(request.ID); got.Status != discovery.StatusApproved {
		t.Fatalf("season 4 request with only a hand-added episode on disk = %+v; want approved until season 4 loads", got)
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

// A season approval monitors its whole seasons whatever the mode, and searches only them without turning on automatic downloads.
func TestSeasonApprovalMonitorsAndSearchesOnlyItsSeasons(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2, 3)
	_, first := env.ask(testUserA, []int{1})
	_, same := env.ask(testUserB, []int{1})
	env.approve(first.ID, "future")
	if got := env.monitoredSeasons(); !slices.Equal(got, []int{1}) {
		t.Fatalf("monitored seasons after a future-only approval of aired season 1 = %v; want [1]", got)
	}
	if got := env.request(same.ID); got.Status != discovery.StatusApproved || got.DecidedBy != testApprover {
		t.Fatalf("other season 1 request = %+v; want approved by the approver", got)
	}

	series := env.series()
	off := false
	if _, err := env.tv.Update(t.Context(), series.ID, tv.Series{Monitored: true, MonitorMode: "all", AutoDownload: &off}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	env.refresh()
	_, second := env.ask("user-c", []int{2})
	env.approveWith(second.ID, "latest", "auto")
	for deadline := time.Now().Add(5 * time.Second); len(env.catalog.searches()) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	env.service.Close()
	if got := env.catalog.searches(); len(got) == 0 || slices.ContainsFunc(got, func(season string) bool { return season != "2" }) {
		t.Fatalf("indexer searches by season = %v; want season 2 only", got)
	}
	if series := env.series(); *series.AutoDownload {
		t.Fatal("a season approval turned on automatic downloads for the whole series")
	}
}

// A delivery computed before the request was widened and approved again does not mark the wider request available.
func TestStaleDeliveryKeepsAWidenedRequestOpen(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2)
	_, request := env.ask(testUserA, []int{1})
	env.approve(request.ID, "all")
	file := env.files()
	for _, episode := range env.series().Episodes {
		file(episode)
	}
	save, err := env.service.StaleDelivery(t.Context(), request.ID)
	if err != nil {
		t.Fatalf("StaleDelivery: %v", err)
	}
	env.ask(testUserA, []int{1, 2})
	env.approve(request.ID, "all")
	if _, err := save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := env.request(request.ID); got.Status != discovery.StatusApproved {
		t.Fatalf("seasons 1 and 2 request after a stale season 1 delivery = %+v; want approved", got)
	}
}

// Loaded seasons count as covered only when each episode is monitored or on disk, whatever the series policy says.
func TestSeasonCoverageFollowsEpisodeFlags(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2)
	_, whole := env.ask(testUserA, nil)
	env.approve(whole.ID, "all")
	env.refresh()
	for _, episode := range env.series().Episodes {
		if episode.Season == 2 {
			if _, err := env.tv.Store.PatchEpisode(t.Context(), episode.ID, map[string]any{"monitored": false}); err != nil {
				t.Fatalf("PatchEpisode: %v", err)
			}
		}
	}
	_, first := env.ask(testUserB, []int{1})
	_, second := env.ask("user-c", []int{2})
	env.sync()
	if got := env.request(first.ID); got.Status != discovery.StatusApproved {
		t.Fatalf("season 1 request on an all series = %+v; want approved by the library", got)
	}
	if got := env.request(second.ID); got.Status != discovery.StatusPending {
		t.Fatalf("season 2 request with every episode unmonitored by hand = %+v; want pending", got)
	}
	// A whole-series approval that keeps the all mode keeps the hand-made flags, so this one stays open.
	_, again := env.ask("user-d", nil)
	env.approve(again.ID, "all")
	if got := env.request(second.ID); got.Status != discovery.StatusPending {
		t.Fatalf("season 2 request after a same-mode whole-series approval = %+v; want pending", got)
	}
}

// Monitoring choices sent with a season approval do not apply: the seasons are monitored in full.
func TestSeasonApprovalIgnoresMonitoringChoices(t *testing.T) {
	env := newSeasonEnv(t)
	_, request := env.ask(testUserA, []int{1})
	status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(request.ID)+"/approve", `{"monitored":false,"monitorMode":"none","search":"manual"}`, seasonApprover)
	if status != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", status, raw)
	}
	if series := env.series(); !series.Monitored || !slices.Equal(series.MonitoredSeasons, []int{1}) || !slices.Equal(env.monitoredSeasons(), []int{1}) {
		t.Fatalf("series after a no-episodes season approval = monitored %v, seasons %v, flags %v; want season 1 monitored", series.Monitored, series.MonitoredSeasons, env.monitoredSeasons())
	}
}

// Add and search loads its season at approval and searches it at once, though the series does not download automatically.
func TestSeasonSearchLoadsItsCatalogue(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := t.Context()
	off := false
	added, err := env.tv.Add(ctx, tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "all", AutoDownload: &off})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	// The provider lists seasons 2 and 3 only after the series was refreshed, so their earlier lookups missed.
	env.refresh()
	env.catalog.load(2, 3)
	_, request := env.ask(testUserA, []int{2, 3})
	env.approveWith(request.ID, "all", "auto")
	env.service.Close()
	if got := env.catalog.searches(); !slices.Contains(got, "3") || slices.ContainsFunc(got, func(season string) bool { return season != "2" && season != "3" }) {
		t.Fatalf("indexer searches by season = %v; want seasons 2 and 3 only", got)
	}
	if series := env.series(); *series.AutoDownload || series.Error != "" || !slices.Equal(env.monitoredSeasons(), []int{1, 2, 3}) {
		t.Fatalf("after approval: automatic %v, error %q, monitored %v; want manual downloads with every season loaded and monitored", *series.AutoDownload, series.Error, env.monitoredSeasons())
	}
	acquisitions, err := env.tv.Store.Acquisitions(ctx)
	if err != nil || !slices.ContainsFunc(acquisitions, func(acquisition tv.Acquisition) bool { return acquisition.SeriesID == added.ID }) {
		t.Fatalf("acquisitions = %+v, %v; want a season 3 download", acquisitions, err)
	}
}

// A season the provider cannot list at approval is searched later only when the series downloads automatically.
func TestUnloadedSeasonFollowsSeriesAutoDownload(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := t.Context()
	added, err := env.tv.Add(ctx, tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	_, request := env.ask(testUserA, []int{3})
	env.approveWith(request.ID, "all", "auto")
	env.service.Close()
	off := false
	if _, err := env.tv.Update(ctx, added.ID, tv.Series{Monitored: true, AutoDownload: &off}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	env.catalog.load(3)
	execSQL(t, env.environment, `DELETE FROM tv_automation WHERE name LIKE 'season-miss-%'`)
	env.refresh()
	before := len(env.catalog.searches())
	if err := env.tv.SearchNow(ctx, added.ID); err != nil {
		t.Fatalf("SearchNow: %v", err)
	}
	if got := env.catalog.searches()[before:]; len(got) != 0 {
		t.Fatalf("searches with automatic downloads off = %v; want none", got)
	}
}

// Coverage ignores active grabs in an unmonitored season and a lone hand-monitored episode in a season not yet listed.
func TestSeasonCoverageIgnoresGrabsAndPartialCatalogues(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2, 3)
	env.list(4)
	ctx := t.Context()
	added, err := env.tv.Add(ctx, tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	env.refresh()
	if err := env.tv.SearchNow(ctx, added.ID); err != nil {
		t.Fatalf("SearchNow: %v", err)
	}
	if acquisitions, err := env.tv.Store.Acquisitions(ctx); err != nil || len(acquisitions) != 2 {
		t.Fatalf("acquisitions = %+v, %v; want season 3 grabbed", acquisitions, err)
	}
	if _, err := env.tv.Bulk(ctx, tv.BulkInput{IDs: []string{added.ID}, MonitorMode: new("first")}); err != nil {
		t.Fatalf("Bulk: %v", err)
	}
	hand, err := env.tv.AddEpisode(ctx, added.ID, tv.Episode{Season: 4, Number: 1, Title: "Part one", AirDate: "2020-04-01"})
	if err != nil {
		t.Fatalf("AddEpisode: %v", err)
	}
	if _, err := env.tv.Monitor(ctx, added.ID, tv.MonitorInput{EpisodeIDs: []string{hand.ID}, Monitored: true}); err != nil {
		t.Fatalf("Monitor: %v", err)
	}
	_, third := env.ask(testUserB, []int{3})
	_, fourth := env.ask("user-c", []int{4})
	_, second := env.ask(testUserA, []int{2})
	env.approve(second.ID, "all")
	env.sync()
	for season, id := range map[int]string{3: third.ID, 4: fourth.ID} {
		if got := env.request(id); got.Status != discovery.StatusPending {
			t.Fatalf("season %d request = %+v; want pending", season, got)
		}
	}
}

// Requests the library turns down after a closer look do not stop later ones from being judged.
func TestRejectedCandidatesDoNotStarveLaterRequests(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2)
	_, first := env.ask(testUserA, []int{1})
	env.approve(first.ID, "all")
	env.refresh()
	env.files()
	// Season 2 looks covered by files the database lists, but they are gone from disk.
	for _, episode := range env.series().Episodes {
		if episode.Season == 2 {
			if _, err := env.tv.Store.PatchEpisode(t.Context(), episode.ID, map[string]any{"monitored": false,
				"files": []movies.File{{RootID: "tv-files", Path: "gone.mkv", Size: 15}}}); err != nil {
				t.Fatalf("PatchEpisode: %v", err)
			}
		}
	}
	for i := range 100 {
		if status, _ := env.ask(fmt.Sprintf("older-%d", i), []int{2}); status != http.StatusCreated {
			t.Fatalf("ask: status %d", status)
		}
	}
	_, eligible := env.ask(testUserB, []int{1})
	env.sync()
	env.sync()
	if got := env.request(eligible.ID); got.Status != discovery.StatusApproved {
		t.Fatalf("season 1 request behind 100 turned-down ones = %+v; want approved", got)
	}
}

// A delivery computed before the request was linked to a re-added series does not point it back at the removed one.
func TestStaleDeliveryKeepsARelinkedSeries(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := t.Context()
	_, request := env.ask(testUserA, []int{1})
	env.approve(request.ID, "all")
	save, err := env.service.StaleDelivery(ctx, request.ID)
	if err != nil {
		t.Fatalf("StaleDelivery: %v", err)
	}
	if err := env.tv.Remove(ctx, env.request(request.ID).LibraryID, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	added, err := env.tv.Add(ctx, tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	env.sync()
	if _, err := save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := env.request(request.ID); got.LibraryID != added.ID {
		t.Fatalf("library ID = %s; want the re-added series %s", got.LibraryID, added.ID)
	}
}

// A bulk edit that keeps the mode keeps episodes monitored or unmonitored by hand.
func TestSameModeBulkKeepsManualFlags(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := t.Context()
	added, err := env.tv.Add(ctx, tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	episode := env.series().Episodes[0]
	if _, err := env.tv.Store.PatchEpisode(ctx, episode.ID, map[string]any{"monitored": false}); err != nil {
		t.Fatalf("PatchEpisode: %v", err)
	}
	if _, err := env.tv.Bulk(ctx, tv.BulkInput{IDs: []string{added.ID}, MonitorMode: new("all")}); err != nil {
		t.Fatalf("Bulk: %v", err)
	}
	if got := env.series().Episodes[0]; got.ID != episode.ID || got.Monitored {
		t.Fatalf("episode after a same-mode bulk edit = %+v; want it still unmonitored", got)
	}
}

// A whole-series approval with No episodes replaces approved seasons; a season approval accepts monitoring fields it ignores.
func TestWholeSeriesNoEpisodesClearsApprovedSeasons(t *testing.T) {
	env := newSeasonEnv(t)
	_, season := env.ask(testUserA, []int{1})
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(season.ID)+"/approve", `{"monitorMode":"unused-choice","search":"manual"}`, seasonApprover); status != http.StatusOK {
		t.Fatalf("season approval with an inapplicable mode: status %d, body %s", status, raw)
	}
	_, whole := env.ask(testUserB, nil)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(whole.ID)+"/approve", `{"monitored":false,"monitorMode":"none","search":"manual"}`, seasonApprover); status != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", status, raw)
	}
	if series := env.series(); len(series.MonitoredSeasons) != 0 || len(env.monitoredSeasons()) != 0 {
		t.Fatalf("after a No episodes whole-series approval: seasons %v, flags %v; want none", series.MonitoredSeasons, env.monitoredSeasons())
	}
}

// A season whose episodes were all monitored by hand serves its request, though no approval or policy names it.
func TestHandMonitoredSeasonServesItsRequest(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2)
	_, first := env.ask(testUserA, []int{1})
	env.approve(first.ID, "all")
	env.refresh()
	for _, episode := range env.series().Episodes {
		if episode.Season == 2 {
			if _, err := env.tv.Store.PatchEpisode(t.Context(), episode.ID, map[string]any{"monitored": true}); err != nil {
				t.Fatalf("PatchEpisode: %v", err)
			}
		}
	}
	_, second := env.ask(testUserB, []int{2})
	env.sync()
	if got := env.request(second.ID); got.Status != discovery.StatusApproved || got.DecidedBy != "" {
		t.Fatalf("season 2 request with every episode monitored by hand = %+v; want approved by the library", got)
	}
}

// An explicit monitoring choice on the series replaces approved seasons; an edit that sends them back keeps them.
func TestSeriesEditKeepsApprovedSeasonsUnlessMonitoringIsChosen(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := t.Context()
	_, request := env.ask(testUserA, []int{1})
	env.approve(request.ID, "all")
	series := env.series()
	edit := series
	edit.Tags = []string{"kept"}
	if _, err := env.tv.Update(ctx, series.ID, edit); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := env.series(); !slices.Equal(got.MonitoredSeasons, []int{1}) || !slices.Equal(env.monitoredSeasons(), []int{1}) {
		t.Fatalf("after a tag edit: seasons %v, flags %v; want season 1 kept", got.MonitoredSeasons, env.monitoredSeasons())
	}
	if _, err := env.tv.Update(ctx, series.ID, tv.Series{Monitored: true, MonitorMode: "none", MonitoredSeasons: []int{}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := env.series(); len(got.MonitoredSeasons) != 0 || len(env.monitoredSeasons()) != 0 {
		t.Fatalf("after choosing no episodes: seasons %v, flags %v; want none", got.MonitoredSeasons, env.monitoredSeasons())
	}
}

// A known episode unmonitored without a file keeps its season uncovered, even on a series whose policy wants the rest.
func TestKnownUnmonitoredEpisodeKeepsItsSeasonOpen(t *testing.T) {
	env := newSeasonEnv(t)
	ctx := t.Context()
	added, err := env.tv.Add(ctx, tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	hand, err := env.tv.AddEpisode(ctx, added.ID, tv.Episode{Season: 3, Number: 1, Title: "Part one", AirDate: "2020-03-01"})
	if err != nil {
		t.Fatalf("AddEpisode: %v", err)
	}
	if _, err := env.tv.Monitor(ctx, added.ID, tv.MonitorInput{EpisodeIDs: []string{hand.ID}, Monitored: false}); err != nil {
		t.Fatalf("Monitor: %v", err)
	}
	_, third := env.ask(testUserA, []int{3})
	_, both := env.ask(testUserB, []int{2, 3})
	env.sync()
	_, second := env.ask("user-c", []int{2})
	env.approve(second.ID, "all")
	for _, id := range []string{third.ID, both.ID} {
		if got := env.request(id); got.Status != discovery.StatusPending {
			t.Fatalf("request with S03E01 unmonitored by hand = %+v; want pending", got)
		}
	}
}

// A season the provider fails to list is deferred: the others still load and are searched, and the approval names it.
func TestSeasonApprovalDefersSeasonsThatCannotLoad(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2, 3)
	env.catalog.down[2] = true
	_, request := env.ask(testUserA, []int{2, 3})
	approved := env.approveWith(request.ID, "all", "auto")
	env.service.Close()
	if !slices.Equal(approved.DeferredSeasons, []int{2}) {
		t.Fatalf("deferred seasons = %v; want [2]", approved.DeferredSeasons)
	}
	if got := env.catalog.searches(); !slices.Contains(got, "3") || slices.Contains(got, "2") {
		t.Fatalf("indexer searches by season = %v; want season 3 only", got)
	}
	if series := env.series(); !slices.Equal(series.MonitoredSeasons, []int{2, 3}) {
		t.Fatalf("approved seasons = %v; want both kept monitored", series.MonitoredSeasons)
	}
}

// Approving one season credits the approver only for requests sharing a season with it; the library serves the rest.
func TestSeasonApprovalCreditsOnlyRequestsItServes(t *testing.T) {
	env := newSeasonEnv(t)
	env.catalog.load(2)
	if _, err := env.tv.Add(t.Context(), tv.AddInput{IMDbID: seasonSeries, Monitored: true, MonitorMode: "first"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	_, first := env.ask(testUserB, []int{1})
	_, second := env.ask(testUserA, []int{2})
	env.approve(second.ID, "all")
	if got := env.request(first.ID); got.Status != discovery.StatusPending {
		t.Fatalf("season 1 request after a season 2 approval = %+v; want it left for the library", got)
	}
	env.sync()
	if got := env.request(first.ID); got.Status != discovery.StatusApproved || got.DecidedBy != "" {
		t.Fatalf("season 1 request after sync = %+v; want approved by the library", got)
	}
}
