package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

func TestJellyfinLinksMatchProviderIDs(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	key := "jellyfin-fixture-key"
	var listings atomic.Int32
	var held atomic.Pointer[chan struct{}]
	listing := make(chan struct{}, 1)
	jellyfin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != "/Items" || r.Header.Get("X-Emby-Token") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		listings.Add(1)
		if gate := held.Load(); gate != nil {
			listing <- struct{}{}
			<-*gate
		}
		// Same-named decoys prove matching uses provider IDs rather than titles; the second page proves paging.
		items := `[{"Name":"Fixture Movie","Id":"decoy-movie","Type":"Movie","ProviderIds":{"Imdb":"tt7654321"}},
			{"Name":"Renamed","Id":"movie-item","Type":"Movie","ProviderIds":{"Tmdb":"42","Imdb":"TT1234560"}},
			{"Name":"Fixture Series","Id":"decoy-series","Type":"Series","ProviderIds":{"Tvdb":"73244"}},
			{"Name":"Other","Id":"series-item","Type":"Series","ProviderIds":{"Imdb":"tt1234567"}},
			{"Name":"Missing","Id":"virtual-episode","Type":"Episode","SeriesId":"series-item","ParentIndexNumber":1,"IndexNumber":1,"LocationType":"Virtual"},
			{"Name":"Copy in another library","Id":"series-copy","Type":"Series","ProviderIds":{"Imdb":"tt1234567"}}` +
			strings.Repeat(`,{"Id":""}`, 1994) + "]"
		if query.Get("StartIndex") == "2000" {
			items = `[{"Name":"Double","Id":"episode-item","Type":"Episode","SeriesId":"series-item","ParentIndexNumber":1,"IndexNumber":2,"IndexNumberEnd":3}]`
		} else if query.Get("StartIndex") != "0" || query.Get("Limit") != "2000" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if query.Get("IncludeItemTypes") != "Movie,Series,Episode" || query.Get("Fields") != "ProviderIds" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprintf(w, `{"Items":%s,"TotalRecordCount":2001}`, items)
	}))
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
	if status, raw := request(t, handler, http.MethodGet, "/api/v1/movies/"+movie+"/playback", "", nil); status != http.StatusConflict || !strings.Contains(string(raw), "Connect Jellyfin") {
		t.Fatalf("playback without Jellyfin must explain what is missing: %d %s", status, raw)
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
	playback := func(path string, wantStatus int) string {
		t.Helper()
		status, raw := request(t, handler, http.MethodGet, path+"/playback", "", nil)
		var body struct{ ItemID, Error string }
		if status != wantStatus || json.Unmarshal(raw, &body) != nil {
			t.Fatalf("GET %s/playback: %d %s", path, status, raw)
		}
		return body.ItemID + body.Error
	}
	if got := playback("/api/v1/movies/"+movie, http.StatusOK); got != "movie-item" {
		t.Fatalf("movie playback item = %q", got)
	}
	if got := playback("/api/v1/movies/"+missing, http.StatusNotFound); !strings.Contains(got, "Jellyfin does not have this title") {
		t.Fatalf("a title Jellyfin lacks must explain itself, got %q", got)
	}
	episode := func(season, number int) string {
		t.Helper()
		status, raw := request(t, handler, http.MethodPost, "/api/v1/tv/"+series+"/episodes", fmt.Sprintf(`{"season":%d,"number":%d,"title":"Fixture"}`, season, number), nil)
		var created struct{ ID string }
		if status != http.StatusCreated || json.Unmarshal(raw, &created) != nil {
			t.Fatalf("add episode: %d %s", status, raw)
		}
		return "/api/v1/tv/" + series + "/episodes/" + created.ID
	}
	if got := playback(episode(1, 3), http.StatusOK); got != "episode-item" {
		t.Fatalf("the second episode of a double-episode file must play that file, got %q", got)
	}
	playback(episode(1, 1), http.StatusNotFound)
	playback("/api/v1/tv/"+missing+"/episodes/unknown", http.StatusNotFound)
	if got := listings.Load(); got != 2 {
		t.Fatalf("lookups must share one paged index listing, got %d requests", got)
	}
	// A rebuild in progress must not hold up lookups that the current index answers.
	gate := make(chan struct{})
	held.Store(&gate)
	rebuilt := make(chan error, 1)
	go func() { rebuilt <- movieService.Store.RefreshJellyfinIndex(ctx) }()
	<-listing
	answered := make(chan string, 1)
	go func() { answered <- playback("/api/v1/movies/"+movie, http.StatusOK) }()
	select {
	case got := <-answered:
		if got != "movie-item" {
			t.Fatalf("movie playback item during a rebuild = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a lookup waited for the index rebuild")
	}
	held.Store(nil)
	close(gate)
	if err := <-rebuilt; err != nil {
		t.Fatal(err)
	}
	cfg.JellyfinAPIKey = "rejected-fixture-key"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := link("/api/v1/tv/"+series, http.StatusBadGateway); !strings.Contains(got, "rejected the API key") || strings.Contains(got, "rejected-fixture-key") {
		t.Fatalf("a rejected key must explain the failure without leaking it, got %q", got)
	}
}
