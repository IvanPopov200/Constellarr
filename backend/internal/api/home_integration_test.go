package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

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
	var mu sync.Mutex
	failing := map[string]bool{}
	tmdbCalls := 0
	release := make(chan struct{})
	fail := func(paths ...string) {
		mu.Lock()
		defer mu.Unlock()
		failing = map[string]bool{}
		for _, path := range paths {
			failing[path] = true
		}
	}
	jellyfin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A second TMDB address on the same server.
		other := strings.HasPrefix(r.URL.Path, "/other/")
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/other")
		mu.Lock()
		down := failing[r.URL.Path] || failing["/tmdb"] && strings.HasPrefix(r.URL.Path, "/tmdb/")
		many, hang := failing["many"], failing["hang "+r.URL.Path]
		held := failing["hold localhost"] && strings.HasPrefix(r.Host, "localhost") && !other
		mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/tmdb/3/") {
			mu.Lock()
			tmdbCalls++
			mu.Unlock()
			if down {
				<-r.Context().Done()
				return
			}
			if held {
				<-release
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if id, ok := strings.CutPrefix(r.URL.Path, "/tmdb/3/find/200"); ok {
				_, _ = fmt.Fprintf(w, `{"tv_results":[{"id":100%s}]}`, id)
				return
			}
			if id, ok := strings.CutPrefix(r.URL.Path, "/tmdb/3/tv/100"); ok {
				_, _ = fmt.Fprintf(w, `{"id":100%s,"name":"Generated","external_ids":{"imdb_id":"tt900100%s"}}`, id, id)
				return
			}
			// The metadata proxy resolves series that Jellyfin knows only by TMDB or TVDB ID.
			name := strings.ReplaceAll(strings.TrimPrefix(r.URL.Path, "/tmdb/3/"), "/", "-")
			if body, err := os.ReadFile("testdata/tmdb/" + name + ".json"); err == nil {
				_, _ = w.Write(body)
				return
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != `MediaBrowser Token="`+key+`"` {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if hang {
			<-r.Context().Done()
			return
		}
		if many && (r.URL.Path == "/Shows/NextUp" || r.URL.Path == "/Items") {
			// Six series known to Jellyfin only by TMDB ID (1-3) or TVDB ID (4-6), none of them cached yet.
			var items []string
			for i := 1; i <= 6; i++ {
				if r.URL.Path == "/Items" && i > 3 {
					items = append(items, fmt.Sprintf(`{"Id":"many-%d","Type":"Series","ProviderIds":{"Tvdb":"200%d"}}`, i, i))
				} else if r.URL.Path == "/Items" {
					items = append(items, fmt.Sprintf(`{"Id":"many-%d","Type":"Series","ProviderIds":{"Tmdb":"100%d"}}`, i, i))
				} else {
					items = append(items, fmt.Sprintf(`{"Id":"many-episode-%d","Name":"Pilot","Type":"Episode","SeriesName":"Series %d","SeriesId":"many-%d"}`, i, i, i))
				}
			}
			_, _ = fmt.Fprintf(w, `{"Items":[%s]}`, strings.Join(items, ","))
			return
		}
		fixture := map[string]string{"/UserItems/Resume": "resume.json", "/Users/jf-linked/Items/Resume": "resume.json", "/Shows/NextUp": "nextup.json", "/Items": "series.json"}[r.URL.Path]
		if fixture == "" || failing["legacy"] && r.URL.Path == "/UserItems/Resume" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if (strings.HasPrefix(r.URL.Path, "/UserItems") || r.URL.Path == "/Shows/NextUp") && !strings.HasPrefix(r.URL.Query().Get("userId"), "jf-") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := os.ReadFile("testdata/jellyfin/" + fixture)
		_, _ = w.Write(body)
	}))
	defer jellyfin.Close()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	// A failed step must not leave a held request blocking the server's shutdown.
	defer unblock()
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
	names := map[string]string{}
	library := map[string]string{
		"/api/v1/movies":  `{"imdbId":"tt1234560","metadata":{"imdbId":"tt1234560","title":"Fixture Movie","year":2020,"type":"movie","poster":"https://images.example.com/movie.jpg"}}`,
		"/api/v1/tv":      `{"imdbId":"tt1234567","metadata":{"imdbId":"tt1234567","title":"Fixture Series","year":2020,"type":"series"}}`,
		"/api/v1/tv?tmdb": `{"imdbId":"tt2222222","metadata":{"imdbId":"tt2222222","title":"TMDB Series","year":2005,"type":"series"}}`,
		"/api/v1/tv?tvdb": `{"imdbId":"tt3333333","metadata":{"imdbId":"tt3333333","title":"TVDB Series","year":2010,"type":"series"}}`,
	}
	for i := 1; i <= 6; i++ {
		library[fmt.Sprintf("/api/v1/tv?%d", i)] = fmt.Sprintf(`{"imdbId":"tt900100%d","metadata":{"imdbId":"tt900100%d","title":"Series %d","year":2010,"type":"series"}}`, i, i, i)
	}
	for path, body := range library {
		status, raw, _ := call(admin, http.MethodPost, strings.Split(path, "?")[0], body)
		var created struct{ ID string }
		if status != http.StatusCreated || json.Unmarshal(raw, &created) != nil {
			t.Fatalf("POST %s: %d %s", path, status, raw)
		}
		var meta struct{ Metadata struct{ Title string } }
		_ = json.Unmarshal(raw, &meta)
		names[created.ID] = meta.Metadata.Title
	}
	episodes := map[string]string{}
	// Each card is summarised as id, library title, numbering, progress, and the browser-facing links.
	describe := func(item movies.JellyfinItem) string {
		want := ""
		if item.LibraryID != "" {
			want = episodes[item.ID]
		}
		if item.EpisodeID != want {
			t.Fatalf("Jellyfin item %s links to episode %q, want %q", item.ID, item.EpisodeID, want)
		}
		number := func(value *int) string {
			if value == nil {
				return "-"
			}
			return fmt.Sprint(*value)
		}
		return fmt.Sprintf("%s lib=%q S%sE%s %v%% %dm img=%s url=%s", item.ID, names[item.LibraryID], number(item.Season), number(item.Episode), item.Progress, item.MinutesLeft, item.Image, item.URL)
	}
	rows := func(cookie string) ([]string, []string, string) {
		t.Helper()
		status, raw, _ := call(cookie, http.MethodGet, "/api/v1/home/jellyfin", "")
		var body struct {
			movies.JellyfinRows
			Error string
		}
		if status != http.StatusOK || json.Unmarshal(raw, &body) != nil || strings.Contains(string(raw), key) || strings.Contains(string(raw), jellyfin.URL) {
			t.Fatalf("GET /api/v1/home/jellyfin: %d %s", status, raw)
		}
		var resume, next []string
		for _, item := range body.ContinueWatching {
			resume = append(resume, describe(item))
		}
		for _, item := range body.NextUp {
			next = append(next, describe(item))
		}
		return resume, next, body.Error
	}
	expect := func(label string, cookie string, wantResume, wantNext []string, note string) {
		t.Helper()
		resume, next, gotNote := rows(cookie)
		if strings.Join(resume, "\n") != strings.Join(wantResume, "\n") || strings.Join(next, "\n") != strings.Join(wantNext, "\n") || !strings.Contains(gotNote, note) || (note == "" && gotNote != "") || strings.Contains(gotNote, key) {
			t.Fatalf("%s:\ncontinue watching:\n%s\nnext up:\n%s\nnote %q\nwant continue watching:\n%s\nwant next up:\n%s\nwant note %q", label, strings.Join(resume, "\n"), strings.Join(next, "\n"), gotNote, strings.Join(wantResume, "\n"), strings.Join(wantNext, "\n"), note)
		}
	}
	expect("unconnected Jellyfin", admin, nil, nil, "")

	cfg, err := movieService.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A key in the server address must never reach the browser, and without a public address no Jellyfin link or image is built.
	cfg.JellyfinURL, cfg.JellyfinAPIKey, cfg.MetadataURL = jellyfin.URL+"/?api_key="+key, key, jellyfin.URL
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	expect("no public address", admin, []string{
		`movie-item lib="Fixture Movie" S-E- 25% 90m img=/api/v1/movie-poster?imdbId=tt1234560 url=`,
		`episode-2 lib="Fixture Series" S1E2 50% 15m img= url=`,
		`other-movie lib="" S-E- 10% 90m img= url=`,
	}, []string{
		`episode-3 lib="Fixture Series" S1E3 0% 0m img= url=`,
		`special-3 lib="TMDB Series" S0E3 0% 0m img= url=`,
		`episode-tvdb lib="TVDB Series" S-E- 0% 0m img= url=`,
	}, "")

	// The first read had no matching episodes. Add both regular episodes, a special and the same numbers on other series.
	for id, name := range names {
		add := func(season, number int, jellyfinID string) {
			t.Helper()
			episode, err := tvService.Store.UpsertEpisode(ctx, tv.Episode{SeriesID: id, Season: season, Number: number, Title: "Episode"})
			if err != nil {
				t.Fatal(err)
			}
			if jellyfinID != "" {
				episodes[jellyfinID] = episode.ID
			}
		}
		switch name {
		case "Fixture Series":
			add(1, 2, "episode-2")
			add(1, 3, "episode-3")
		case "TMDB Series":
			add(0, 3, "special-3")
			add(1, 2, "")
		case "TVDB Series":
			add(1, 3, "")
		}
	}
	if len(episodes) != 3 {
		t.Fatal("missing Home episode fixtures")
	}
	public := "https://media.example.com/jellyfin"
	cfg.JellyfinPublicURL = "https://media.example.com/jellyfin/"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	seriesImage := public + "/Items/series-item/Images/Primary?fillWidth=384&quality=90&tag=series-tag"
	resume := []string{
		`movie-item lib="Fixture Movie" S-E- 25% 90m img=/api/v1/movie-poster?imdbId=tt1234560 url=` + public + "/web/#/details?id=movie-item",
		`episode-2 lib="Fixture Series" S1E2 50% 15m img=` + seriesImage + " url=" + public + "/web/#/details?id=episode-2",
		`other-movie lib="" S-E- 10% 90m img=` + public + "/Items/other-movie/Images/Primary?fillWidth=384&quality=90&tag=other-tag url=" + public + "/web/#/details?id=other-movie",
	}
	next := []string{
		`episode-3 lib="Fixture Series" S1E3 0% 0m img=` + seriesImage + " url=" + public + "/web/#/details?id=episode-3",
		`special-3 lib="TMDB Series" S0E3 0% 0m img= url=` + public + "/web/#/details?id=special-3",
		`episode-tvdb lib="TVDB Series" S-E- 0% 0m img= url=` + public + "/web/#/details?id=episode-tvdb",
	}
	expect("public address", admin, resume, next, "")
	expect("unlinked account", operator, nil, nil, "")

	fail("legacy")
	expect("Jellyfin 10.8 resume route", admin, resume, next, "")

	// Losing one request keeps every row that still answered.
	fail("/Items")
	unmatched := []string{
		`episode-3 lib="" S1E3 0% 0m img=` + seriesImage + " url=" + public + "/web/#/details?id=episode-3",
		`special-3 lib="" S0E3 0% 0m img= url=` + public + "/web/#/details?id=special-3",
		`episode-tvdb lib="" S-E- 0% 0m img= url=` + public + "/web/#/details?id=episode-tvdb",
	}
	expect("series lookup down", admin, []string{resume[0], `episode-2 lib="" S1E2 50% 15m img=` + seriesImage + " url=" + public + "/web/#/details?id=episode-2", resume[2]}, unmatched, "HTTP status 503")
	fail("/Shows/NextUp")
	expect("next up down", admin, resume, nil, "HTTP status 503")
	fail("/UserItems/Resume")
	expect("resume down", admin, nil, next, "HTTP status 503")
	// A hung row keeps the other one, series matches included.
	fail("hang /UserItems/Resume")
	expect("resume hangs", admin, nil, next, "timed out")

	if _, err := pool.Exec(ctx, `UPDATE auth_users SET jellyfin_id = 'jf-viewer' WHERE name = 'viewer'`); err != nil {
		t.Fatal(err)
	}
	expect("operators get rows without the note", operator, nil, next, "")

	// A cold metadata cache resolves a few series per request within a short budget, and a failing service is left alone for a while.
	lookups := func(label string, want, matched int, modes ...string) {
		t.Helper()
		fail(modes...)
		mu.Lock()
		tmdbCalls = 0
		mu.Unlock()
		started := time.Now()
		_, next, _ := rows(admin)
		mu.Lock()
		got := tmdbCalls
		mu.Unlock()
		linked := len(next) == 6
		for _, card := range next {
			linked = linked && strings.Contains(card, "url="+public)
			if !strings.Contains(card, `lib=""`) {
				matched--
			}
		}
		if got != want || matched != 0 || !linked || time.Since(started) > 3*time.Second {
			t.Fatalf("%s: %d TMDB requests in %s, want %d\n%s", label, got, time.Since(started), want, strings.Join(next, "\n"))
		}
	}
	clearCache := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM tmdb_cache`); err != nil {
			t.Fatal(err)
		}
	}
	// Every uncached request counts: a TVDB-only series needs a find and a lookup.
	lookups("cold cache", 4, 3, "many")
	lookups("rest of the cold cache", 4, 5, "many")
	lookups("last uncached lookup", 1, 6, "many")
	lookups("warm cache", 0, 6, "many")

	clearCache()
	fail("many", "/tmdb")
	cancelled, stop := context.WithCancel(ctx)
	time.AfterFunc(200*time.Millisecond, stop)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/home/jellyfin", nil).WithContext(cancelled)
	req.Host = "localhost"
	req.Header.Set("Cookie", admin)
	handler.ServeHTTP(httptest.NewRecorder(), req)
	lookups("after another caller left mid-lookup", 4, 3, "many")

	clearCache()
	lookups("metadata service hangs", 1, 0, "many", "/tmdb")
	lookups("metadata service paused after a failure", 0, 0, "many")
	// A new TMDB configuration starts without the old failures.
	cfg.MetadataURL = strings.Replace(jellyfin.URL, "127.0.0.1", "localhost", 1)
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	lookups("new metadata address", 4, 3, "many")

	// A failure that arrives late from the old configuration is filed under it and does not hold back the new one.
	clearCache()
	fail("many", "hold localhost")
	mu.Lock()
	tmdbCalls = 0
	mu.Unlock()
	late := make(chan struct{})
	go func() {
		defer close(late)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/home/jellyfin", nil)
		req.Host = "localhost"
		req.Header.Set("Cookie", admin)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}()
	for started := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		calls := tmdbCalls
		mu.Unlock()
		if calls > 0 {
			break
		} else if time.Since(started) > time.Second {
			t.Fatal("the old configuration's lookup never started")
		}
	}
	cfg.MetadataURL = strings.Replace(jellyfin.URL, "127.0.0.1", "localhost", 1) + "/other"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	lookups("new address while the old one is still answering", 4, 3, "many", "hold localhost")
	unblock()
	<-late
	lookups("new address after the old one failed", 4, 5, "many", "hold localhost")

	fail()
	cfg.JellyfinAPIKey = "rejected-fixture-key"
	if _, err := movieService.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	expect("rejected key", admin, nil, nil, "rejected the API key")
}
