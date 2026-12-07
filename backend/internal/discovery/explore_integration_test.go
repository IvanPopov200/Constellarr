package discovery_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

// serveTMDB answers like the metadata proxy from sanitized fixtures; only the Netflix discover rows have titles.
func serveTMDB(t *testing.T, fixture *omdbFixture) *atomic.Int64 {
	t.Helper()
	read := func(name string) []byte {
		body, err := os.ReadFile(filepath.Join("testdata", "tmdb", name))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		return body
	}
	trending, movie, series := read("trending.json"), read("movie-603.json"), read("tv-1399.json")
	// Only trending lists name each entry's media type.
	list := bytes.ReplaceAll(bytes.ReplaceAll(trending, []byte(`"media_type":"movie",`), nil), []byte(`"media_type":"tv",`), nil)
	calls := &atomic.Int64{}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	fixture.tmdb = func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		path := strings.TrimPrefix(r.URL.Path, "/tmdb/3/")
		switch {
		case path == "movie/603":
			_, _ = w.Write(movie)
		case path == "tv/1399" && r.URL.Query().Get("append_to_response") == "external_ids":
			_, _ = w.Write(series)
		case strings.HasPrefix(path, "discover/") && r.URL.Query().Get("with_watch_providers") != "8":
			_, _ = w.Write([]byte(`{"page":1,"results":[]}`))
		case strings.HasPrefix(path, "trending/") || path == "search/multi":
			_, _ = w.Write(trending)
		case strings.HasPrefix(path, "discover/") || strings.Contains(path, "/popular") || path == "movie/upcoming" || path == "search/movie":
			_, _ = w.Write(list)
		default:
			http.Error(w, `{"status_message":"Unknown endpoint"}`, http.StatusNotFound)
		}
	}
	return calls
}

func exploreCard(t *testing.T, view discovery.Explore, row string, tmdbID int) discovery.ExploreCard {
	t.Helper()
	for _, candidate := range view.Rows {
		for _, card := range candidate.Cards {
			if candidate.ID == row && card.TMDBID == tmdbID {
				return card
			}
		}
	}
	t.Fatalf("row %s has no card %d: %+v", row, tmdbID, view.Rows)
	return discovery.ExploreCard{}
}

func TestExploreRowsStateAndOutages(t *testing.T) {
	fixture := newOMDbFixture(t)
	calls := serveTMDB(t, fixture)
	env := newEnvironment(t, envOptions{metadata: fixture, withActor: true})
	requester := callOptions{user: testUserA, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionRequestsWrite}}
	admin := callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionLibraryWrite}}

	status, raw := env.call(t, http.MethodGet, "/api/v1/explore?region=gb", "", requester)
	if status != http.StatusOK {
		t.Fatalf("GET explore: status %d, body %s", status, raw)
	}
	view := decode[discovery.Explore](t, raw)
	ids := []string{}
	for _, row := range view.Rows {
		ids = append(ids, row.ID)
	}
	if view.Region != "GB" || strings.Join(ids, ",") != "trending-week,trending-day,popular-movies,popular-tv,netflix,upcoming" {
		t.Fatalf("region %s rows %v; want GB and only rows with titles", view.Region, ids)
	}
	matrix := exploreCard(t, view, "trending-week", 603)
	if matrix.MediaType != "movie" || matrix.Year != 1999 || matrix.Poster != "/api/v1/tmdb-image/w342/matrix.jpg" || len(view.Rows[0].Cards) != 2 {
		t.Fatalf("trending card = %+v; want the movie with a locally cached poster and no person entries", matrix)
	}
	if exploreCard(t, view, "popular-tv", 1399).MediaType != "tv" || exploreCard(t, view, "popular-movies", 1399).MediaType != "movie" {
		t.Fatal("list rows without media_type take their type from the list")
	}

	if status, raw := env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"movie","tmdbId":603,"action":"add"}`, requester); status != http.StatusForbidden {
		t.Fatalf("requester add: status %d, body %s; want 403", status, raw)
	}
	status, raw = env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"movie","tmdbId":603,"action":"request"}`, requester)
	requested := decode[discovery.ExploreCard](t, raw)
	if status != http.StatusOK || requested.IMDbID != "tt0133093" || requested.RequestStatus != discovery.StatusPending {
		t.Fatalf("request: status %d, card %+v", status, requested)
	}
	status, raw = env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"add","monitored":true,"monitorMode":"future"}`, admin)
	added := decode[discovery.ExploreCard](t, raw)
	if status != http.StatusOK || added.IMDbID != "tt2234567" || added.LibraryID == "" || added.LibraryStatus == "" {
		t.Fatalf("add: status %d, card %+v", status, added)
	}
	if series, err := env.tv.Get(t.Context(), added.LibraryID); err != nil || !series.Monitored || series.MonitorMode != "future" {
		t.Fatalf("added series = %+v, err %v; want future episodes monitored", series, err)
	}
	// A second add from a stale page returns the existing series without applying its form.
	status, raw = env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"add","monitored":true,"monitorMode":"all","search":"manual"}`, admin)
	if again := decode[discovery.ExploreCard](t, raw); status != http.StatusOK || again.LibraryID != added.LibraryID {
		t.Fatalf("second add: status %d, card %+v; want library %s", status, again, added.LibraryID)
	}
	if series, err := env.tv.Get(t.Context(), added.LibraryID); err != nil || !series.Monitored || series.MonitorMode != "future" || !*series.AutoDownload {
		t.Fatalf("series after a second add = %+v, err %v; want its settings unchanged", series, err)
	}

	// Search results carry TMDB IDs with the same library and request state, without people.
	status, raw = env.call(t, http.MethodGet, "/api/v1/explore/search?q=matrix", "", requester)
	found := decode[discovery.ExploreSearch](t, raw)
	if status != http.StatusOK || len(found.Cards) != 2 || found.Cards[0].RequestStatus != discovery.StatusPending || found.Cards[1].MediaType != "tv" || found.Cards[1].LibraryID != added.LibraryID {
		t.Fatalf("search: status %d, cards %+v; want the requested movie and the added series", status, found.Cards)
	}
	status, raw = env.call(t, http.MethodGet, "/api/v1/explore/search?type=movie&q=matrix", "", requester)
	if found = decode[discovery.ExploreSearch](t, raw); status != http.StatusOK || len(found.Cards) != 2 || found.Cards[1].MediaType != "movie" || found.Cards[1].LibraryID != "" {
		t.Fatalf("movie search: status %d, cards %+v; want movies only", status, found.Cards)
	}
	for _, path := range []string{"/api/v1/explore/search?q=", "/api/v1/explore/search?type=music&q=matrix"} {
		if status, raw := env.call(t, http.MethodGet, path, "", requester); status != http.StatusBadRequest {
			t.Fatalf("GET %s: status %d, body %s; want 400", path, status, raw)
		}
	}

	// The metadata proxy and TMDB go down: Explore answers from SQLite without calling them.
	fixture.setHealthy(false)
	before := calls.Load()
	status, raw = env.call(t, http.MethodGet, "/api/v1/explore?region=GB", "", requester)
	if status != http.StatusOK {
		t.Fatalf("GET explore during outage: status %d, body %s", status, raw)
	}
	view = decode[discovery.Explore](t, raw)
	if card := exploreCard(t, view, "trending-day", 603); card.RequestStatus != discovery.StatusPending || card.IMDbID != "tt0133093" {
		t.Fatalf("requested card during outage = %+v", card)
	}
	if card := exploreCard(t, view, "trending-day", 1399); card.LibraryID != added.LibraryID {
		t.Fatalf("library card during outage = %+v; want library %s", card, added.LibraryID)
	}
	if calls.Load() != before {
		t.Fatalf("cached Explore reached TMDB %d times", calls.Load()-before)
	}

	// Nothing older than six months survives pruning, so the outage now surfaces.
	if err := metadata.PruneTMDB(t.Context(), env.pool, t.TempDir()); err != nil {
		t.Fatalf("PruneTMDB: %v", err)
	}
	if _, err := env.pool.Exec(t.Context(), `UPDATE tmdb_cache SET fetched_at = '2000-01-01 00:00:00.000000'`); err != nil {
		t.Fatalf("age cache: %v", err)
	}
	if err := metadata.PruneTMDB(t.Context(), env.pool, t.TempDir()); err != nil {
		t.Fatalf("PruneTMDB: %v", err)
	}
	status, raw = env.call(t, http.MethodGet, "/api/v1/explore?region=GB", "", requester)
	if status != http.StatusBadGateway || !strings.Contains(string(raw), "unavailable") {
		t.Fatalf("GET explore without cache during outage: status %d, body %s; want 502 explaining the outage", status, raw)
	}
}

func TestExploreSearchMarksLibraryAndRequestsOnTheFirstRequest(t *testing.T) {
	fixture := newOMDbFixture(t)
	serveTMDB(t, fixture)
	env := newEnvironment(t, envOptions{metadata: fixture, withActor: true})
	requester := callOptions{user: testUserA, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionRequestsWrite}}
	// Neither title has passed through Explore, so TMDB has never been asked about them.
	movie, err := env.movies.Add(t.Context(), movies.AddInput{IMDbID: "tt0133093", Monitored: true})
	if err != nil {
		t.Fatalf("add movie: %v", err)
	}
	status, raw := env.call(t, http.MethodPost, "/api/v1/requests", `{"mediaType":"tv","providerId":"tt2234567","title":"Synthetic Series","year":2026}`, requester)
	request := decode[discovery.Request](t, raw)
	if status != http.StatusCreated {
		t.Fatalf("request series: status %d, body %s", status, raw)
	}
	status, raw = env.call(t, http.MethodGet, "/api/v1/explore/search?q=matrix", "", requester)
	found := decode[discovery.ExploreSearch](t, raw)
	if status != http.StatusOK || len(found.Cards) != 2 || found.Cards[0].LibraryID != movie.ID || found.Cards[1].RequestID != request.ID {
		t.Fatalf("first search: status %d, cards %+v; want the library movie and the requested series marked", status, found.Cards)
	}
}

func TestExploreExplainsMissingTMDBSetup(t *testing.T) {
	t.Setenv("OMDB_PROXY_URL", "")
	env := newEnvironment(t, envOptions{withActor: true})
	status, raw := env.call(t, http.MethodGet, "/api/v1/explore", "", callOptions{user: testUserA, perms: []string{discovery.PermissionLibraryRead}})
	if status != http.StatusServiceUnavailable || !strings.Contains(string(raw), "personal TMDB key") {
		t.Fatalf("GET explore without TMDB: status %d, body %s; want 503 with setup advice", status, raw)
	}
}
