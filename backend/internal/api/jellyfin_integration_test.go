package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

func TestJellyfinLinksMatchProviderIDs(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	key := "jellyfin-fixture-key"
	jellyfin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Items" || r.Header.Get("X-Emby-Token") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// Same-named decoys prove matching uses provider IDs rather than titles.
		items := map[string]string{
			"Movie":  `[{"Name":"Fixture Movie","Id":"decoy-movie","ProviderIds":{"Imdb":"tt7654321"}},{"Name":"Renamed","Id":"movie-item","ProviderIds":{"Tmdb":"42","Imdb":"TT1234560"}}]`,
			"Series": `[{"Name":"Fixture Series","Id":"decoy-series","ProviderIds":{"Tvdb":"73244"}},{"Name":"Other","Id":"series-item","ProviderIds":{"Imdb":"tt1234567"}}]`,
		}[r.URL.Query().Get("IncludeItemTypes")]
		fmt.Fprintf(w, `{"Items":%s,"TotalRecordCount":2}`, items)
	}))
	defer jellyfin.Close()
	service, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	handler := api.New(pool, api.Services{Downloads: manager, Movies: movieService, TV: service})
	add := func(path, body string) string {
		status, raw := request(t, handler, http.MethodPost, path, body, nil)
		var created struct{ ID string }
		if status != http.StatusCreated || json.Unmarshal(raw, &created) != nil {
			t.Fatalf("POST %s: %d %s", path, status, raw)
		}
		return created.ID
	}
	movie := add("/api/v1/movies", `{"imdbId":"tt1234560","metadata":{"imdbId":"tt1234560","title":"Fixture Movie","year":2020,"type":"movie"}}`)
	missing := add("/api/v1/movies", `{"imdbId":"tt1234561","metadata":{"imdbId":"tt1234561","title":"Fixture Movie","year":2021,"type":"movie"}}`)
	series := add("/api/v1/tv", `{"imdbId":"tt1234567","metadata":{"imdbId":"tt1234567","title":"Fixture Series","year":2020,"type":"series"}}`)
	link := func(path string, wantStatus int) string {
		t.Helper()
		status, raw := request(t, handler, http.MethodGet, path+"/jellyfin", "", nil)
		var body struct{ URL, Error string }
		if status != wantStatus || json.Unmarshal(raw, &body) != nil || strings.Contains(string(raw), key) {
			t.Fatalf("GET %s/jellyfin: %d %s", path, status, raw)
		}
		return body.URL + body.Error
	}
	if got := link("/api/v1/movies/"+movie, http.StatusOK); got != "" {
		t.Fatalf("an unconnected Jellyfin must not offer a link, got %q", got)
	}
	cfg, err := movieService.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.JellyfinURL, cfg.JellyfinAPIKey = jellyfin.URL, key
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// Links are for browsers, so the server address is never offered in place of a public one.
	if got := link("/api/v1/movies/"+movie, http.StatusOK); got != "" {
		t.Fatalf("without a public address the movie link must be empty, got %q", got)
	}
	cfg.JellyfinPublicURL = "https://media.example.com/jellyfin/"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got, want := link("/api/v1/movies/"+movie, http.StatusOK), "https://media.example.com/jellyfin/web/#/details?id=movie-item"; got != want {
		t.Fatalf("movie link = %q, want %q", got, want)
	}
	if got, want := link("/api/v1/tv/"+series, http.StatusOK), "https://media.example.com/jellyfin/web/#/details?id=series-item"; got != want {
		t.Fatalf("series link = %q, want %q", got, want)
	}
	if got := link("/api/v1/movies/"+missing, http.StatusOK); got != "" {
		t.Fatalf("a title Jellyfin lacks must not match by name, got %q", got)
	}
	link("/api/v1/movies/unknown", http.StatusNotFound)
	cfg.JellyfinAPIKey = "rejected-fixture-key"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := link("/api/v1/tv/"+series, http.StatusBadGateway); !strings.Contains(got, "rejected the API key") || strings.Contains(got, "rejected-fixture-key") {
		t.Fatalf("a rejected key must explain the failure without leaking it, got %q", got)
	}
}
