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
	if status, raw := env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"add"}`, admin); status != http.StatusOK {
		t.Fatalf("add series: status %d, body %s", status, raw)
	}

	read := func() discovery.TitleView {
		t.Helper()
		status, raw := env.call(t, http.MethodGet, "/api/v1/explore/title?type=movie&imdb=tt0133093", "", admin)
		if status != http.StatusOK {
			t.Fatalf("GET title: status %d, body %s", status, raw)
		}
		return decode[discovery.TitleView](t, raw)
	}
	view := read()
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
	for _, row := range view.Rows {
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

	// TMDB goes down: the page is served from SQLite without calling it.
	fixture.setHealthy(false)
	before := calls.Load()
	if again := read(); len(again.Rows) != 4 || again.Tagline != view.Tagline {
		t.Fatalf("title during outage = %+v", again)
	}
	if calls.Load() != before {
		t.Fatalf("cached title reached TMDB %d times", calls.Load()-before)
	}
	if status, raw := env.call(t, http.MethodGet, "/api/v1/explore/title?type=movie&imdb=nope", "", admin); status != http.StatusBadRequest {
		t.Fatalf("invalid IMDb ID: status %d, body %s; want 400", status, raw)
	}
}
