package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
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
		if r.URL.Path != "/Items" || r.Header.Get("Authorization") != `MediaBrowser Token="`+key+`"` {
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
		if query.Get("IncludeItemTypes") != "Movie,Series,Episode,MusicAlbum" || query.Get("Fields") != "Path,ProviderIds" {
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

type apiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f apiRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestJellyfinClientCallsRefusePublicCleartextHTTP(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	tvService, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tvService.Close)
	access, err := auth.New(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	musicService, err := music.New(ctx, pool, manager)
	if err != nil {
		t.Fatal(err)
	}
	musicService.Shared = movieService.Store
	handler := api.New(pool, api.Services{Downloads: manager, Movies: movieService, TV: tvService, Modules: []api.Module{access, musicService}, Guard: access.Middleware})
	setupReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", strings.NewReader(`{"name":"admin","password":"correct horse battery"}`))
	setupReq.Host = "localhost"
	setupReq.Header.Set("Content-Type", "application/json")
	setupRec := httptest.NewRecorder()
	handler.ServeHTTP(setupRec, setupReq)
	if setupRec.Code != http.StatusCreated {
		t.Fatalf("setup admin: %d %s", setupRec.Code, setupRec.Body.String())
	}
	cookie := setupRec.Header().Get("Set-Cookie")
	if _, err := pool.Exec(ctx, `UPDATE auth_users SET jellyfin_id = 'jf-linked' WHERE name = 'admin'`); err != nil {
		t.Fatal(err)
	}
	authed := map[string]string{"Cookie": cookie}

	add := func(path, body string) string {
		status, raw := request(t, handler, http.MethodPost, path, body, authed)
		var created struct{ ID string }
		if status != http.StatusCreated || json.Unmarshal(raw, &created) != nil {
			t.Fatalf("POST %s: %d %s", path, status, raw)
		}
		return created.ID
	}
	movie := add("/api/v1/movies", `{"imdbId":"tt1234560","metadata":{"imdbId":"tt1234560","title":"Fixture Movie","year":2020,"type":"movie"}}`)
	series := add("/api/v1/tv", `{"imdbId":"tt1234567","metadata":{"imdbId":"tt1234567","title":"Fixture Series","year":2020,"type":"series"}}`)
	episode := add("/api/v1/tv/"+series+"/episodes", `{"season":1,"number":1,"title":"Pilot"}`)
	artist := add("/api/v1/music/artists", `{"name":"Fixture Artist"}`)
	album := add("/api/v1/music/albums", `{"artistId":"`+artist+`","title":"Fixture Album"}`)
	musicPlayback := []string{"/api/v1/music/playback", "/api/v1/music/artists/" + artist + "/playback", "/api/v1/music/albums/" + album + "/playback"}
	_, rawToken := request(t, handler, http.MethodPost, "/api/v1/auth/tokens", `{"name":"queue","permissions":["downloads.read"]}`, authed)
	var queueOnly struct{ Token string }
	if err := json.Unmarshal(rawToken, &queueOnly); err != nil || queueOnly.Token == "" {
		t.Fatalf("create token: %s", rawToken)
	}
	for _, endpoint := range musicPlayback {
		if code, body := request(t, handler, http.MethodGet, endpoint, "", map[string]string{"Authorization": "Bearer " + queueOnly.Token}); code != http.StatusForbidden || !strings.Contains(string(body), "library.read") {
			t.Fatalf("GET %s without library.read = %d %s", endpoint, code, body)
		}
	}

	cfg, err := movieService.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	key := "secret-jellyfin-api-key"
	cfg.JellyfinURL, cfg.JellyfinAPIKey, cfg.JellyfinPublicURL = "http://jellyfin.example.com:8096", key, "https://media.example.com/jellyfin"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	base := http.DefaultTransport
	var outboundCalls atomic.Int32
	http.DefaultTransport = apiRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		outboundCalls.Add(1)
		return base.RoundTrip(r)
	})
	t.Cleanup(func() { http.DefaultTransport = base })

	status, raw := request(t, handler, http.MethodPost, "/api/v1/movie-config/test", "", authed)
	var tests movies.ConnectionTests
	if status != http.StatusOK || json.Unmarshal(raw, &tests) != nil || tests.Jellyfin.OK || tests.Jellyfin.Code != jellyfin.CleartextCode || !strings.Contains(tests.Jellyfin.Error, "unencrypted HTTP") || strings.Contains(tests.Jellyfin.Error, key) || tests.Metadata.Error == "" {
		t.Fatalf("POST /api/v1/movie-config/test = %d %s", status, raw)
	}
	if _, err := movieService.Store.RefreshJellyfin(ctx); !errors.Is(err, jellyfin.ErrCleartext) {
		t.Fatalf("RefreshJellyfin err = %v, want ErrCleartext", err)
	}
	if err := movieService.Store.RefreshJellyfinIndex(ctx); !errors.Is(err, jellyfin.ErrCleartext) {
		t.Fatalf("RefreshJellyfinIndex err = %v, want ErrCleartext", err)
	}
	if rows, err := movieService.Store.JellyfinRows(ctx, "jf-user"); !errors.Is(err, jellyfin.ErrCleartext) || len(rows.ContinueWatching) != 0 || len(rows.NextUp) != 0 {
		t.Fatalf("JellyfinRows = %+v, %v, want ErrCleartext", rows, err)
	}
	for _, endpoint := range append(musicPlayback,
		"/api/v1/home/jellyfin",
		"/api/v1/movies/"+movie+"/playback",
		"/api/v1/movies/"+movie+"/jellyfin",
		"/api/v1/tv/"+series+"/episodes/"+episode+"/playback",
	) {
		code, body := request(t, handler, http.MethodGet, endpoint, "", authed)
		var resp struct{ Code, Error string }
		if code != http.StatusConflict || json.Unmarshal(body, &resp) != nil || resp.Code != jellyfin.CleartextCode {
			t.Fatalf("GET %s = %d %s, want 409 %s", endpoint, code, body, jellyfin.CleartextCode)
		}
	}
	if got := outboundCalls.Load(); got != 0 {
		t.Fatalf("public plain HTTP must make zero outbound requests, made %d", got)
	}

	// Operators with settings.write but without users.manage may edit movie settings, not Jellyfin connection fields.
	cfg.JellyfinURL, cfg.JellyfinAPIKey, cfg.JellyfinPublicURL = "", "", ""
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if code, body := request(t, handler, http.MethodPost, "/api/v1/users",
		`{"name":"op","password":"operator-lantern-42","roles":["operator"]}`, authed); code != http.StatusCreated {
		t.Fatalf("create operator = %d %s", code, body)
	}
	opLogin := httptest.NewRecorder()
	opReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/auth/login", strings.NewReader(`{"name":"op","password":"operator-lantern-42"}`))
	opReq.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(opLogin, opReq)
	if opLogin.Code != http.StatusOK || len(opLogin.Result().Cookies()) == 0 {
		t.Fatalf("operator login = %d %s", opLogin.Code, opLogin.Body.String())
	}
	opCookie := map[string]string{"Cookie": opLogin.Result().Cookies()[0].Name + "=" + opLogin.Result().Cookies()[0].Value}

	_, rawCfg := request(t, handler, http.MethodGet, "/api/v1/movie-config", "", opCookie)
	var opCfg movies.Config
	if err := json.Unmarshal(rawCfg, &opCfg); err != nil {
		t.Fatal(err)
	}
	opCfg.PollMinutes = 25
	encoded, _ := json.Marshal(opCfg)
	if code, body := request(t, handler, http.MethodPut, "/api/v1/movie-config", string(encoded), opCookie); code != http.StatusOK {
		t.Fatalf("operator saving non-Jellyfin movie config = %d %s", code, body)
	}
	opCfg.JellyfinURL = "https://attacker.example"
	opCfg.JellyfinAPIKey = "attacker-key"
	encoded, _ = json.Marshal(opCfg)
	if code, body := request(t, handler, http.MethodPut, "/api/v1/movie-config", string(encoded), opCookie); code != http.StatusForbidden {
		t.Fatalf("operator changing Jellyfin connection = %d %s, want 403", code, body)
	}
}
