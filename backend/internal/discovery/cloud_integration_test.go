package discovery_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/cloud"
	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
)

func TestCloudExploreOnlySharesGenresAfterViewerOptIn(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/installation":
			fmt.Fprint(w, `{"aiAvailable":true}`)
		case "/v1/recommendations":
			calls.Add(1)
			body, _ := io.ReadAll(r.Body)
			if strings.TrimSpace(string(body)) != `{"count":10,"genres":["Drama"],"mediaType":"any"}` {
				t.Error("recommendation request should include only genres, count and media type")
			}
			fmt.Fprint(w, `{"candidates":[{"title":"Test Pick","year":2024,"mediaType":"movie"}]}`)
		case "/v1/metadata/tmdb/3/search/movie":
			fmt.Fprint(w, `{"results":[{"id":42,"title":"Test Pick","release_date":"2024-04-04"}]}`)
		case "/v1/metadata/tmdb/3/movie/42":
			fmt.Fprint(w, `{"id":42,"imdb_id":"tt1234567","title":"Test Pick"}`)
		default:
			t.Error("unexpected hosted request", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("CONSTELLARR_CLOUD_URL", server.URL)
	t.Setenv("TMDB_API_KEY", "")
	env := newEnvironment(t, envOptions{withActor: true})
	jf := newJellyfinTasteServer(t, `{"Items":[{"Name":"Private Title","Type":"Movie","Genres":["Drama"]}]}`, `{"Items":[]}`, `{"Items":[]}`)
	seedJellyfinUser(t, env, testUserA, "viewer", jf.URL)
	hosted, err := cloud.New(t.Context(), env.pool, "dev")
	if err != nil {
		t.Fatal(err)
	}
	env.movies.Store.Cloud = hosted
	if err := hosted.Configure(t.Context(), cloud.Settings{Policy: 1, Enabled: true, AI: true}); err != nil {
		t.Fatal(err)
	}
	a := callOptions{user: testUserA, perms: readRecommendations}
	const pref = "/api/v1/cloud/personalization"
	const refresh = "/api/v1/explore/tailored/refresh"
	if status, _ := env.call(t, "POST", refresh, "{}", a); status != 503 || calls.Load() != 0 {
		t.Fatal("administrator enabled AI for a viewer")
	}
	if status, _ := env.call(t, "PUT", pref, `{"enabled":true}`, a); status != 200 {
		t.Fatalf("enable returned %d", status)
	}
	if status, _ := env.call(t, "POST", refresh, "{}", callOptions{user: testUserB, perms: readRecommendations}); status != 503 || calls.Load() != 0 {
		t.Fatal("one viewer enabled AI for another")
	}
	status, raw := env.call(t, "POST", refresh, "{}", a)
	if status != 200 {
		t.Fatalf("refresh returned %d %s", status, raw)
	}
	view := decode[discovery.TailoredView](t, raw)
	if view.Recommendation == nil || len(view.Recommendation.Candidates) != 1 || !view.Recommendation.Candidates[0].Verified {
		t.Fatal("missing verified Cloud pick")
	}
	if status, _ := env.call(t, "PUT", pref, `{"enabled":false}`, a); status != 200 {
		t.Fatalf("withdraw returned %d", status)
	}
	if status, _ := env.call(t, "POST", refresh, "{}", a); status != 503 || calls.Load() != 1 {
		t.Fatal("AI still active after withdrawal")
	}
}
