package tv_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

// tvmazeFake serves TVmaze's lookup and episode list shapes; a show without episodes is unknown.
type tvmazeFake struct {
	mu       sync.Mutex
	episodes map[string]string
}

func (f *tvmazeFake) set(imdbID, episodes string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.episodes[imdbID] = episodes
}

func newTVmazeFake(t *testing.T) (*tvmazeFake, *httptest.Server) {
	t.Helper()
	fake := &tvmazeFake{episodes: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		switch {
		case r.URL.Path == "/lookup/shows" && fake.episodes[r.URL.Query().Get("imdb")] != "":
			fmt.Fprintf(w, `{"id":1,"name":"Fixture","externals":{"imdb":%q}}`, r.URL.Query().Get("imdb"))
		case strings.HasPrefix(r.URL.Path, "/shows/") && r.URL.Query().Get("specials") == "1":
			for _, episodes := range fake.episodes {
				fmt.Fprint(w, episodes)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return fake, server
}

// withTVmaze replaces the environment's service with one that reads episodes from the fake.
func (e *tvTestEnv) withTVmaze(t *testing.T, url string) {
	t.Helper()
	t.Setenv("TVMAZE_URL", url)
	service, err := tv.New(context.Background(), e.pool, e.manager, e.movie.Store)
	if err != nil {
		t.Fatalf("tv.New: %v", err)
	}
	e.service = service
}

func TestTVmazeSuppliesSpecialsAndUpcomingEpisodesWithoutOMDbSeasons(t *testing.T) {
	ctx := context.Background()
	fixtures := tvNewOMDbFixtures(map[string]tvOMDbSeries{"tt7000001": {id: "tt7000001", title: "Maze Show", year: 2020, total: 2}})
	env := tvNewTestEnv(t, "", tvOMDbServerWith(t, fixtures).URL)
	tvmaze, server := newTVmazeFake(t)
	env.withTVmaze(t, server.URL)
	upcoming := time.Now().UTC().AddDate(0, 0, 10).Format(time.DateOnly)
	tvmaze.set("tt7000001", `[
		{"name":"Pilot","season":1,"number":1,"airdate":"2020-01-05","rating":{"average":7.9}},
		{"name":"Holiday Special","season":1,"number":null,"type":"significant_special","airdate":"2020-12-24","rating":{"average":null}},
		{"name":"Return","season":2,"number":1,"airdate":"`+upcoming+`","rating":{"average":null}},
		{"name":"TBA","season":2,"number":2,"airdate":"","rating":{"average":null}}]`)

	series, err := env.service.Add(ctx, tv.AddInput{IMDbID: "tt7000001", Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if series.Error != "" || series.LastRefreshAt == nil || len(series.Episodes) != 4 {
		t.Fatalf("added series = error %q refreshed %v episodes %d, want the complete TVmaze list", series.Error, series.LastRefreshAt, len(series.Episodes))
	}
	if calls := fixtures.seasonCallsFor("tt7000001", 1) + fixtures.seasonCallsFor("tt7000001", 2); calls != 0 {
		t.Fatalf("OMDb season calls = %d, want none when TVmaze knows the show", calls)
	}
	special := tvEpisodeByNumber(t, series.Episodes, 0, 1)
	if special.Title != "Holiday Special" || special.AirDate != "2020-12-24" || special.Monitored {
		t.Fatalf("special = %+v, want S00E01 kept unmonitored", special)
	}
	if next := tvEpisodeByNumber(t, series.Episodes, 2, 1); next.AirDate != upcoming || !next.Monitored {
		t.Fatalf("upcoming episode = %+v, want its air date and monitoring", next)
	}
	if pilot := tvEpisodeByNumber(t, series.Episodes, 1, 1); pilot.Rating == nil || *pilot.Rating != 7.9 {
		t.Fatalf("pilot rating = %v, want TVmaze's rating", pilot.Rating)
	}
}

func TestTVmazeMissFallsBackToOMDbSeasonsAndLaterKeepsTheirIDs(t *testing.T) {
	ctx := context.Background()
	fixtures := tvNewOMDbFixtures(map[string]tvOMDbSeries{"tt7000002": {id: "tt7000002", title: "Obscure Show", year: 2021, total: 1,
		seasons: map[int][]tvOMDbEpisode{1: {{number: 1, title: "Pilot", airDate: "2021-02-01", imdb: "tt7100001", rating: "8.1"}}}}})
	env := tvNewTestEnv(t, "", tvOMDbServerWith(t, fixtures).URL)
	tvmaze, server := newTVmazeFake(t)
	env.withTVmaze(t, server.URL)

	series, err := env.service.Add(ctx, tv.AddInput{IMDbID: "tt7000002", Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if pilot := tvEpisodeByNumber(t, series.Episodes, 1, 1); pilot.IMDbID != "tt7100001" || fixtures.seasonCallsFor("tt7000002", 1) != 1 {
		t.Fatalf("fallback pilot = %+v, want the OMDb season", pilot)
	}

	// Once TVmaze lists the show, its titles win while OMDb's episode IDs and ratings stay.
	tvmaze.set("tt7000002", `[{"name":"Pilot (extended)","season":1,"number":1,"airdate":"2021-02-01","rating":{"average":null}},
		{"name":"Second","season":1,"number":2,"airdate":"2021-02-08","rating":{"average":null}}]`)
	refreshed, err := env.service.Refresh(ctx, series.ID)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	pilot := tvEpisodeByNumber(t, refreshed.Episodes, 1, 1)
	if pilot.Title != "Pilot (extended)" || pilot.IMDbID != "tt7100001" || pilot.Rating == nil || *pilot.Rating != 8.1 {
		t.Fatalf("pilot after TVmaze = %+v, want the new title with the OMDb ID and rating", pilot)
	}
	if len(refreshed.Episodes) != 2 || fixtures.seasonCallsFor("tt7000002", 1) != 1 {
		t.Fatalf("episodes %d, season calls %d, want TVmaze to replace OMDb seasons", len(refreshed.Episodes), fixtures.seasonCallsFor("tt7000002", 1))
	}
}

func TestOMDbDailyLimitPausesLookupsWhileTVmazeKeepsEpisodesCurrent(t *testing.T) {
	ctx := context.Background()
	var omdbCalls atomic.Int32
	var limited atomic.Bool
	omdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		omdbCalls.Add(1)
		if limited.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"Response":"False","Error":"Request limit reached!"}`)
			return
		}
		fmt.Fprint(w, `{"Title":"Busy Show","Year":"2022","imdbID":"tt7000003","Type":"series","totalSeasons":"1","Response":"True"}`)
	}))
	t.Cleanup(omdb.Close)
	env := tvNewTestEnv(t, "", omdb.URL)
	tvmaze, server := newTVmazeFake(t)
	env.withTVmaze(t, server.URL)
	episode := func(number int) string {
		return fmt.Sprintf(`{"name":"Part %d","season":1,"number":%d,"airdate":"2022-01-0%d","rating":{"average":null}}`, number, number, number)
	}
	tvmaze.set("tt7000003", "["+episode(1)+"]")
	series, err := env.service.Add(ctx, tv.AddInput{IMDbID: "tt7000003", Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}

	limited.Store(true)
	tvmaze.set("tt7000003", "["+episode(1)+","+episode(2)+"]")
	if _, err := env.service.Refresh(ctx, series.ID); err == nil || !strings.Contains(err.Error(), "daily request limit reached") {
		t.Fatalf("Refresh error = %v, want the OMDb daily limit explained", err)
	}
	if got, _ := env.service.Get(ctx, series.ID); len(got.Episodes) != 2 {
		t.Fatalf("episodes after a limited refresh = %d, want TVmaze's new episode", len(got.Episodes))
	}
	view, err := env.movie.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tomorrow := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	if view.MetadataPausedUntil == nil || !view.MetadataPausedUntil.Equal(tomorrow) {
		t.Fatalf("metadataPausedUntil = %v, want %v", view.MetadataPausedUntil, tomorrow)
	}

	// Scheduled refreshes keep loading episodes without spending requests against the exhausted quota.
	calls := omdbCalls.Load()
	tvmaze.set("tt7000003", "["+episode(1)+","+episode(2)+","+episode(3)+"]")
	if _, err := env.service.Store.Patch(ctx, series.ID, map[string]any{"lastRefreshAt": time.Now().UTC().Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE tv_automation SET last_run = now() - interval '30 days' WHERE name = $1`, "omdb-"+series.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Sync(ctx, false); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got, _ := env.service.Get(ctx, series.ID); len(got.Episodes) != 3 || omdbCalls.Load() != calls {
		t.Fatalf("scheduled refresh = %d episodes and %d OMDb calls, want 3 episodes and no new calls", len(got.Episodes), omdbCalls.Load()-calls)
	}
	// The due identity lookup stays due for the next UTC day instead of waiting another week.
	var stale bool
	if err := env.pool.QueryRow(ctx, `SELECT last_run < now() - interval '1 day' FROM tv_automation WHERE name = $1`, "omdb-"+series.ID).Scan(&stale); err != nil || !stale {
		t.Fatalf("identity task claimed while OMDb is paused: stale=%v err=%v", stale, err)
	}
}
