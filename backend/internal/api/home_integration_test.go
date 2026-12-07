package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

func TestHomeJellyfinRowsMapToLibraryForTheLinkedAccount(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	key := "jellyfin-fixture-key"
	jellyfin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fixture := map[string]string{"/UserItems/Resume": "resume.json", "/Shows/NextUp": "nextup.json", "/Items": "series.json"}[r.URL.Path]
		if fixture == "" || (r.URL.Path != "/Items" && r.URL.Query().Get("userId") != "jf-linked") || (r.URL.Path == "/Items" && r.URL.Query().Get("Ids") != "series-item") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := os.ReadFile("testdata/jellyfin/" + fixture)
		_, _ = w.Write(body)
	}))
	defer jellyfin.Close()
	tvService, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tvService.Close)
	access, err := auth.New(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	handler := api.New(pool, api.Services{Downloads: manager, Movies: movieService, TV: tvService, Modules: []api.Module{access}, Guard: access.Middleware})
	call := func(cookie, method, path, body string) (int, []byte, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "localhost"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", cookie)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder.Code, recorder.Body.Bytes(), recorder.Header().Get("Set-Cookie")
	}
	_, _, admin := call("", http.MethodPost, "/api/v1/auth/setup", `{"name":"admin","password":"correct horse battery"}`)
	if status, raw, _ := call(admin, http.MethodPost, "/api/v1/users", `{"name":"viewer","password":"correct horse battery","roles":["operator"]}`); status != http.StatusCreated {
		t.Fatalf("create user: %d %s", status, raw)
	}
	_, _, operator := call("", http.MethodPost, "/api/v1/auth/login", `{"name":"viewer","password":"correct horse battery"}`)
	if _, err := pool.Exec(ctx, `UPDATE auth_users SET jellyfin_id = 'jf-linked' WHERE name = 'admin'`); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for path, body := range map[string]string{
		"/api/v1/movies": `{"imdbId":"tt1234560","metadata":{"imdbId":"tt1234560","title":"Fixture Movie","year":2020,"type":"movie","poster":"https://images.example.com/movie.jpg"}}`,
		"/api/v1/tv":     `{"imdbId":"tt1234567","metadata":{"imdbId":"tt1234567","title":"Fixture Series","year":2020,"type":"series"}}`,
	} {
		status, raw, _ := call(admin, http.MethodPost, path, body)
		var created struct{ ID string }
		if status != http.StatusCreated || json.Unmarshal(raw, &created) != nil {
			t.Fatalf("POST %s: %d %s", path, status, raw)
		}
		ids[path] = created.ID
	}
	rows := func(cookie string) (movies.JellyfinRows, string) {
		t.Helper()
		status, raw, _ := call(cookie, http.MethodGet, "/api/v1/home/jellyfin", "")
		var body struct {
			movies.JellyfinRows
			Error string
		}
		if status != http.StatusOK || json.Unmarshal(raw, &body) != nil || strings.Contains(string(raw), key) {
			t.Fatalf("GET /api/v1/home/jellyfin: %d %s", status, raw)
		}
		return body.JellyfinRows, body.Error
	}
	if got, note := rows(admin); len(got.ContinueWatching)+len(got.NextUp) != 0 || note != "" {
		t.Fatalf("an unconnected Jellyfin must show no rows, got %+v %q", got, note)
	}

	cfg, err := movieService.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.JellyfinURL, cfg.JellyfinAPIKey, cfg.JellyfinPublicURL = jellyfin.URL, key, "https://media.example.com/jellyfin/"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	got, note := rows(admin)
	public := "https://media.example.com/jellyfin"
	want := movies.JellyfinRows{
		ContinueWatching: []movies.JellyfinItem{
			{ID: "movie-item", MediaType: "movie", Title: "Fixture Movie", Year: 2020, Progress: 25, MinutesLeft: 90, Image: "/api/v1/movie-poster?imdbId=tt1234560", URL: public + "/web/#/details?id=movie-item", LibraryID: ids["/api/v1/movies"]},
			{ID: "episode-2", MediaType: "tv", Title: "Fixture Series", EpisodeTitle: "Second Step", Season: 1, Episode: 2, Year: 2020, Progress: 50, MinutesLeft: 15, Image: public + "/Items/series-item/Images/Primary?fillWidth=384&quality=90&tag=series-tag", URL: public + "/web/#/details?id=episode-2", LibraryID: ids["/api/v1/tv"]},
			{ID: "other-movie", MediaType: "movie", Title: "Elsewhere", Year: 2019, Progress: 10, MinutesLeft: 90, Image: public + "/Items/other-movie/Images/Primary?fillWidth=384&quality=90&tag=other-tag", URL: public + "/web/#/details?id=other-movie"},
		},
		NextUp: []movies.JellyfinItem{
			{ID: "episode-3", MediaType: "tv", Title: "Fixture Series", EpisodeTitle: "Third Step", Season: 1, Episode: 3, Year: 2020, Image: public + "/Items/series-item/Images/Primary?fillWidth=384&quality=90&tag=series-tag", URL: public + "/web/#/details?id=episode-3", LibraryID: ids["/api/v1/tv"]},
		},
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if note != "" || string(gotJSON) != string(wantJSON) {
		t.Fatalf("rows = %s %q\nwant %s", gotJSON, note, wantJSON)
	}
	if got, note := rows(operator); len(got.ContinueWatching)+len(got.NextUp) != 0 || note != "" {
		t.Fatalf("an account without a linked Jellyfin user must show no rows, got %+v %q", got, note)
	}

	cfg.JellyfinAPIKey = "rejected-fixture-key"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got, note := rows(admin); len(got.ContinueWatching)+len(got.NextUp) != 0 || !strings.Contains(note, "rejected the API key") || strings.Contains(note, cfg.JellyfinAPIKey) {
		t.Fatalf("a Jellyfin failure must leave Home working with a note for administrators, got %+v %q", got, note)
	}
	if _, err := pool.Exec(ctx, `UPDATE auth_users SET jellyfin_id = 'jf-other' WHERE name = 'viewer'`); err != nil {
		t.Fatal(err)
	}
	if _, note := rows(operator); note != "" {
		t.Fatalf("only administrators see the Jellyfin note, got %q", note)
	}
}
