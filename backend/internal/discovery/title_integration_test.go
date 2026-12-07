package discovery_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
)

func TestTitlePageExtrasStateAndOutages(t *testing.T) {
	fixture := newOMDbFixture(t)
	calls := serveTMDB(t, fixture)
	raw, err := os.ReadFile(filepath.Join("testdata", "tmdb", "title.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var bodies map[string]json.RawMessage
	if err := json.Unmarshal(raw, &bodies); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	fixture.mu.Lock()
	explore := fixture.tmdb
	fixture.tmdb = func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/tmdb/3/")
		// Lookups of the movie read the Explore fixture; the page reads its details.
		if body, ok := bodies[path]; ok && (path != "movie/603" || strings.Contains(r.URL.Query().Get("append_to_response"), "videos")) {
			calls.Add(1)
			_, _ = w.Write(body)
			return
		}
		explore(w, r)
	}
	fixture.mu.Unlock()
	env := newEnvironment(t, envOptions{metadata: fixture, withActor: true})
	admin := callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionLibraryWrite}}
	status, raw := env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"add","monitorMode":"future","search":"manual"}`, admin)
	series, err := env.tv.Get(t.Context(), decode[discovery.ExploreCard](t, raw).LibraryID)
	if status != http.StatusOK || err != nil || !series.Monitored || series.MonitorMode != "future" || *series.AutoDownload {
		t.Fatalf("manual series add: status %d, series %+v, err %v; want future episodes monitored without automatic downloads", status, series, err)
	}

	get := func(path string) []byte {
		t.Helper()
		status, raw := env.call(t, http.MethodGet, path, "", admin)
		if status != http.StatusOK {
			t.Fatalf("GET %s: status %d, body %s", path, status, raw)
		}
		return raw
	}
	// Adders choose a profile and root folder without seeing the settings behind them.
	var options map[string][]map[string]any
	if err := json.Unmarshal(get("/api/v1/explore/add-options"), &options); err != nil || len(options["profiles"]) == 0 || len(options["profiles"][0]) != 2 || len(options["movieRoots"]) == 0 || len(options["movieRoots"][0]) != 2 {
		t.Fatalf("add options = %+v, err %v; want profile ids and names and root ids and paths only", options, err)
	}
	read := func() (discovery.TitleView, []discovery.ExploreRow) {
		view := decode[discovery.TitleView](t, get("/api/v1/explore/title?type=movie&imdb=tt0133093"))
		return view, decode[[]discovery.ExploreRow](t, get("/api/v1/explore/title/rows?type=movie&tmdb=603"))
	}
	before := calls.Load()
	view, rows := read()
	// Find and details, then the collection and two people's credits: cards are matched without a TMDB call each.
	if got := calls.Load() - before; got != 5 {
		t.Fatalf("first title page made %d TMDB calls; want 5", got)
	}
	if view.TMDBID != 603 || view.Tagline != "A synthetic tagline." || view.Logo != "/api/v1/tmdb-image/w500/logo.png" || view.Studio != "Synthetic Studio" || !view.Permissions.LibraryWrite {
		t.Fatalf("title = %+v; want TMDB artwork, tagline, and studio", view)
	}
	if len(view.Trailers) != 2 || view.Trailers[0].Key != "trailer01" {
		t.Fatalf("trailers = %+v; want YouTube trailers before teasers", view.Trailers)
	}
	if len(view.People) != 2 || view.People[0].Role != "Neo" || view.People[1].Role != "director" {
		t.Fatalf("people = %+v; want the cast, then the director, without other crew", view.People)
	}
	cards := map[string][]int{}
	ids := []string{}
	for _, row := range rows {
		ids = append(ids, row.ID)
		for _, card := range row.Cards {
			cards[row.ID] = append(cards[row.ID], card.TMDBID)
			if row.ID == "similar" && card.LibraryID == "" {
				t.Fatalf("similar card %+v; want the series added above marked as in the library", card)
			}
		}
	}
	if strings.Join(ids, ",") != "collection,similar,director,actor" || !slices.Equal(cards["collection"], []int{603, 604}) ||
		!slices.Equal(cards["director"], []int{607, 605}) || !slices.Equal(cards["actor"], []int{604}) {
		t.Fatalf("rows %v cards %v; want the collection in release order, directed films by popularity, and acting roles only", ids, cards)
	}

	// An Explore title page reads the same details by TMDB ID and describes the title itself.
	page := decode[discovery.TitleView](t, get("/api/v1/explore/title?type=movie&tmdb=603"))
	if page.Metadata.Title != "The Matrix" || page.Metadata.Year != 1999 || !slices.Equal(page.Metadata.Directors, []string{"Synthetic Director"}) ||
		page.Card.IMDbID != "tt0133093" || page.Card.LibraryID != "" || page.Tagline != view.Tagline {
		t.Fatalf("title by TMDB ID = %+v; want The Matrix described from TMDB and not in the library", page)
	}
	status, raw = env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"movie","tmdbId":603,"action":"add","search":"manual"}`, admin)
	added := decode[discovery.ExploreCard](t, raw)
	if movie, err := env.movies.Get(t.Context(), added.LibraryID); status != http.StatusOK || err != nil || !movie.Monitored || movie.AutoDownload {
		t.Fatalf("manual add: status %d, card %+v, movie %+v, err %v; want monitored without automatic downloads", status, added, movie, err)
	}
	if page = decode[discovery.TitleView](t, get("/api/v1/explore/title?type=movie&tmdb=603")); page.Card.LibraryID != added.LibraryID {
		t.Fatalf("title card after add = %+v; want library %s", page.Card, added.LibraryID)
	}

	// TMDB goes down: the page is served from SQLite without calling it.
	fixture.setHealthy(false)
	before = calls.Load()
	if again, againRows := read(); len(againRows) != 4 || again.Tagline != view.Tagline {
		t.Fatalf("title during outage = %+v, rows %+v", again, againRows)
	}
	if calls.Load() != before {
		t.Fatalf("cached title reached TMDB %d times", calls.Load()-before)
	}
	for _, path := range []string{"/api/v1/explore/title?type=movie&imdb=nope", "/api/v1/explore/title/rows?type=movie&tmdb=0"} {
		if status, raw := env.call(t, http.MethodGet, path, "", admin); status != http.StatusBadRequest {
			t.Fatalf("GET %s: status %d, body %s; want 400", path, status, raw)
		}
	}
}

func TestTitlePageKeepsLibraryAndRequestStateWhenTMDBOmitsTheIMDbID(t *testing.T) {
	fixture := newOMDbFixture(t)
	serveTMDB(t, fixture)
	fixture.mu.Lock()
	explore := fixture.tmdb
	fixture.tmdb = func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/tmdb/3/")
		switch {
		case path == "find/tt2234567":
			_, _ = w.Write([]byte(`{"tv_results":[{"id":1399,"name":"Synthetic Series","first_air_date":"2026-01-01"}]}`))
		// The full details answer lists no IMDb ID, while the lighter lookup used for adds and requests still has one.
		case path == "tv/1399" && strings.Contains(r.URL.Query().Get("append_to_response"), "videos"):
			_, _ = w.Write([]byte(`{"id":1399,"name":"Synthetic Series","first_air_date":"2026-01-01","external_ids":{"imdb_id":null},"seasons":[{"season_number":0,"name":"Specials"},{"season_number":1,"name":"Season 1"}]}`))
		default:
			explore(w, r)
		}
	}
	fixture.mu.Unlock()
	env := newEnvironment(t, envOptions{metadata: fixture, withActor: true})
	requester := callOptions{user: testUserA, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionRequestsWrite}}
	admin := callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionLibraryWrite}}
	status, raw := env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"request"}`, requester)
	if requested := decode[discovery.ExploreCard](t, raw); status != http.StatusOK || requested.RequestStatus != discovery.StatusPending {
		t.Fatalf("request: status %d, card %+v", status, requested)
	}
	status, raw = env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"add","search":"manual"}`, admin)
	added := decode[discovery.ExploreCard](t, raw)
	if status != http.StatusOK || added.LibraryID == "" {
		t.Fatalf("add: status %d, card %+v", status, added)
	}
	for _, path := range []string{"/api/v1/explore/title?type=tv&tmdb=1399", "/api/v1/explore/title?type=tv&imdb=tt2234567"} {
		for _, caller := range []callOptions{admin, requester} {
			status, raw := env.call(t, http.MethodGet, path, "", caller)
			view := decode[discovery.TitleView](t, raw)
			card := view.Card
			if status != http.StatusOK || card.IMDbID != "tt2234567" || card.LibraryID != added.LibraryID || caller.user == requester.user && card.RequestID == "" {
				t.Fatalf("GET %s as %s: status %d, card %+v; want the library entry and the open request", path, caller.user, status, card)
			}
			if !slices.Equal(view.Seasons, []discovery.TitleSeason{{0, "Specials"}, {1, "Season 1"}}) {
				t.Fatalf("seasons = %+v; want each season's number and name", view.Seasons)
			}
		}
	}
	if status, _ := env.call(t, http.MethodGet, "/api/v1/explore/title?type=movie&imdb=tt2234567", "", admin); status != http.StatusNotFound {
		t.Fatalf("a series IMDb ID opened as a movie: status %d, want 404", status)
	}
}
