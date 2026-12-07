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

	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

// tvmazeFake serves TVmaze's lookup redirect and episode list shapes; a show without episodes is unknown, and "429" answers rate limited.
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
			http.Redirect(w, r, "/shows/"+strings.TrimPrefix(r.URL.Query().Get("imdb"), "tt"), http.StatusMovedPermanently)
		case strings.HasSuffix(r.URL.Path, "/episodes") && r.URL.Query().Get("specials") == "1":
			episodes := fake.episodes["tt"+strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/shows/"), "/episodes")]
			if episodes == "429" {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			fmt.Fprint(w, episodes)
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
	// Each season TVmaze lists has a complete catalogue; one it does not list has none yet.
	for season, want := range map[int]bool{2: true, 3: false} {
		if _, complete, err := env.service.GetSeasons(ctx, series.ID, []int{season}); err != nil || complete != want {
			t.Fatalf("season %d catalogue complete = %v, %v; want %v", season, complete, err, want)
		}
	}
	special := tvEpisodeByNumber(t, series.Episodes, 0, 1)
	if special.Title != "Holiday Special" || special.AirDate != "2020-12-24" || special.Monitored {
		t.Fatalf("special = %+v, want S00E01 kept unmonitored", special)
	}
	if next := tvEpisodeByNumber(t, series.Episodes, 2, 1); next.AirDate != upcoming || !next.Monitored {
		t.Fatalf("upcoming episode = %+v, want its air date and monitoring", next)
	}
	// Episode ratings come from IMDb through OMDb only, never from TVmaze's community score.
	if pilot := tvEpisodeByNumber(t, series.Episodes, 1, 1); pilot.Rating != nil {
		t.Fatalf("pilot rating = %v, want no TVmaze rating", *pilot.Rating)
	}
}

func TestTVmazeMissFallsBackToOMDbSeasonsAndLaterKeepsTheirIDs(t *testing.T) {
	ctx := context.Background()
	fixtures := tvNewOMDbFixtures(map[string]tvOMDbSeries{"tt7000002": {id: "tt7000002", title: "Obscure Show", year: 2021, total: 1,
		seasons: map[int][]tvOMDbEpisode{1: {{number: 1, title: "Pilot", airDate: "2021-02-01", imdb: "tt7100001", rating: "8.1"},
			{number: 3, title: "Unaired", airDate: "2021-02-15", imdb: "tt7100003"}}}}})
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
	if len(refreshed.Episodes) != 3 || fixtures.seasonCallsFor("tt7000002", 1) != 1 {
		t.Fatalf("episodes %d, season calls %d, want TVmaze to replace OMDb seasons", len(refreshed.Episodes), fixtures.seasonCallsFor("tt7000002", 1))
	}
	// An OMDb-only episode TVmaze does not list stays for history but is no longer searched for.
	if unlisted := tvEpisodeByNumber(t, refreshed.Episodes, 1, 3); unlisted.Monitored {
		t.Fatalf("unlisted episode = %+v, want it unmonitored", unlisted)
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

	// The weekly identity lookup is the call that hits the limit; it stays due instead of waiting another week.
	limited.Store(true)
	tvmaze.set("tt7000003", "["+episode(1)+","+episode(2)+"]")
	backdate := func() {
		t.Helper()
		if _, err := env.service.Store.Patch(ctx, series.ID, map[string]any{"lastRefreshAt": time.Now().UTC().Add(-48 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if _, err := env.pool.Exec(ctx, `UPDATE tv_automation SET last_run = ?3 WHERE name IN (?1, ?2)`, "omdb-"+series.ID, "metadata-"+series.ID, time.Now().AddDate(0, 0, -30)); err != nil {
			t.Fatal(err)
		}
	}
	identityClaimed := func() bool {
		t.Helper()
		var claimed bool
		if err := env.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tv_automation WHERE name = ?1 AND last_run > ?2)`, "omdb-"+series.ID, time.Now().AddDate(0, 0, -1)).Scan(&claimed); err != nil {
			t.Fatal(err)
		}
		return claimed
	}
	backdate()
	_, _ = env.service.Sync(ctx, false)
	if got, _ := env.service.Get(ctx, series.ID); len(got.Episodes) != 2 || identityClaimed() {
		t.Fatalf("limited scheduled refresh = %d episodes, identity claimed %v; want TVmaze's new episode and the lookup still due", len(got.Episodes), identityClaimed())
	}
	view, err := env.movie.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tomorrow := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	if view.MetadataPausedUntil == nil || !view.MetadataPausedUntil.Equal(tomorrow) {
		t.Fatalf("metadataPausedUntil = %v, want %v", view.MetadataPausedUntil, tomorrow)
	}

	// While paused, a manual refresh explains the limit and scheduled refreshes keep loading episodes without OMDb calls.
	calls := omdbCalls.Load()
	if _, err := env.service.Refresh(ctx, series.ID); err == nil || !strings.Contains(err.Error(), "daily request limit reached") {
		t.Fatalf("Refresh error = %v, want the OMDb daily limit explained", err)
	}
	tvmaze.set("tt7000003", "["+episode(1)+","+episode(2)+","+episode(3)+"]")
	backdate()
	if _, err := env.service.Sync(ctx, false); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got, _ := env.service.Get(ctx, series.ID); len(got.Episodes) != 3 || omdbCalls.Load() != calls || identityClaimed() {
		t.Fatalf("paused scheduled refresh = %d episodes, %d OMDb calls, identity claimed %v; want 3 episodes, no calls, still due", len(got.Episodes), omdbCalls.Load()-calls, identityClaimed())
	}
}

func TestTVmazeSpecialsKeepTheirNumbersWhenAnotherSpecialAppears(t *testing.T) {
	ctx := context.Background()
	fixtures := tvNewOMDbFixtures(map[string]tvOMDbSeries{"tt7000004": {id: "tt7000004", title: "Special Show", year: 2010, total: 1}})
	env := tvNewTestEnv(t, "", tvOMDbServerWith(t, fixtures).URL)
	tvmaze, server := newTVmazeFake(t)
	env.withTVmaze(t, server.URL)
	pilot := `{"id":1,"name":"Pilot","season":1,"number":1,"airdate":"2010-11-01"}`
	inside := `{"id":11,"name":"Inside","season":1,"number":null,"airdate":"2010-12-05"}`
	watch := `{"id":12,"name":"The Last Watch","season":8,"number":null,"airdate":"2019-05-27"}`
	tvmaze.set("tt7000004", "["+pilot+","+watch+","+inside+"]")
	series, err := env.service.Add(ctx, tv.AddInput{IMDbID: "tt7000004", Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if first, second := tvEpisodeByNumber(t, series.Episodes, 0, 1), tvEpisodeByNumber(t, series.Episodes, 0, 2); first.Title != "Inside" || second.Title != "The Last Watch" {
		t.Fatalf("specials = %q, %q, want air order", first.Title, second.Title)
	}
	special := tvEpisodeByNumber(t, series.Episodes, 0, 1)
	file := movies.File{Path: "Special Show/Specials/S00E01.mkv", Size: 1}
	if _, err := env.service.Store.PatchEpisode(ctx, special.ID, map[string]any{"files": []movies.File{file}, "monitored": true}); err != nil {
		t.Fatal(err)
	}

	// TVmaze lists a new undated special first and drops the one with a file; numbers and files stay put.
	tvmaze.set("tt7000004", `[{"id":13,"name":"Greatest Moments","season":8,"number":null,"airdate":""},`+pilot+","+watch+"]")
	refreshed, err := env.service.Refresh(ctx, series.ID)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	got := []string{}
	for _, episode := range refreshed.Episodes {
		if episode.Season == 0 {
			got = append(got, fmt.Sprintf("S00E%02d %s files=%d monitored=%v", episode.Number, episode.Title, len(episode.Files), episode.Monitored))
		}
	}
	want := []string{"S00E01 Inside files=1 monitored=true", "S00E02 The Last Watch files=0 monitored=false", "S00E03 Greatest Moments files=0 monitored=false"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("specials = %q, want %q", got, want)
	}
}

func TestTVmazeYearSeasonsFallBackToOMDbAndRateLimitsAreExplained(t *testing.T) {
	ctx := context.Background()
	fixtures := tvNewOMDbFixtures(map[string]tvOMDbSeries{
		"tt7000005": {id: "tt7000005", title: "Nightly Show", year: 2014, total: 1,
			seasons: map[int][]tvOMDbEpisode{1: {{number: 1, title: "Premiere", airDate: "2014-02-17", imdb: "tt7100005"}}}},
		"tt7000006": {id: "tt7000006", title: "Busy Show", year: 2020, total: 1,
			seasons: map[int][]tvOMDbEpisode{1: {{number: 1, title: "Pilot", airDate: "2020-01-01", imdb: "tt7100006"}}}},
	})
	env := tvNewTestEnv(t, "", tvOMDbServerWith(t, fixtures).URL)
	tvmaze, server := newTVmazeFake(t)
	env.withTVmaze(t, server.URL)

	tvmaze.set("tt7000005", `[{"id":1,"name":"Monday","season":2024,"number":1,"airdate":"2024-01-08"}]`)
	nightly, err := env.service.Add(ctx, tv.AddInput{IMDbID: "tt7000005", Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if premiere := tvEpisodeByNumber(t, nightly.Episodes, 1, 1); premiere.IMDbID != "tt7100005" || len(nightly.Episodes) != 1 {
		t.Fatalf("year-numbered show = %+v, want OMDb's numbering", nightly.Episodes)
	}

	tvmaze.set("tt7000005", "")
	tvmaze.set("tt7000006", "429")
	busy, err := env.service.Add(ctx, tv.AddInput{IMDbID: "tt7000006", Monitored: true, MonitorMode: "all"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if busy.Error != "Episode metadata is still loading: TVmaze rate limit reached; retry later" || busy.LastRefreshAt != nil || fixtures.seasonCallsFor("tt7000006", 1) != 0 {
		t.Fatalf("rate-limited series = error %q, refreshed %v, season calls %d; want the reason and no OMDb fallback", busy.Error, busy.LastRefreshAt, fixtures.seasonCallsFor("tt7000006", 1))
	}
}
