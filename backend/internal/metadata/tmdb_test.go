package metadata_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
)

const tmdbKey = "synthetic-tmdb-key"

type tmdbServer struct {
	*httptest.Server
	mu       sync.Mutex
	status   int
	requests []*http.Request
}

func newTMDBServer(t *testing.T) *tmdbServer {
	t.Helper()
	server := &tmdbServer{status: http.StatusOK}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		server.requests = append(server.requests, r)
		status := server.status
		server.mu.Unlock()
		w.WriteHeader(status)
		switch {
		case status != http.StatusOK:
			fmt.Fprint(w, `{"status_code":7,"status_message":"Invalid API key: You must be granted a valid key."}`)
		case strings.HasSuffix(r.URL.Path, "/tv/1399"):
			fmt.Fprint(w, `{"id":1399,"name":"Synthetic Series","first_air_date":"2011-04-17","external_ids":{"imdb_id":"tt0944947"}}`)
		default:
			fmt.Fprint(w, `{"page":1,"results":[{"id":603,"media_type":"movie","title":"Synthetic Movie","release_date":"1999-03-30","poster_path":"/poster.jpg"}]}`)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func (s *tmdbServer) last() *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[len(s.requests)-1]
}

func (s *tmdbServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *tmdbServer) fail(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

func tmdbPool(t *testing.T) *db.Pool {
	t.Helper()
	pool, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "constellarr.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := downloads.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func TestTMDBSourcePrefersPersonalKeyThenProxy(t *testing.T) {
	t.Setenv("OMDB_PROXY_URL", "")
	cases := []struct{ omdb, key, proxy, want string }{
		{"https://metadata.example.org/", "", "", "https://metadata.example.org/tmdb/3"},
		{"https://metadata.example.org", "personal", "", metadata.TMDBAPIURL},
		{"https://www.omdbapi.com/", "", "https://image-default.example.org/", "https://image-default.example.org/tmdb/3"},
		{"https://www.omdbapi.com/", "", "", ""},
	}
	for _, tc := range cases {
		t.Setenv("OMDB_PROXY_URL", tc.proxy)
		got, ok := metadata.TMDBSource(tc.omdb, tc.key)
		if got != tc.want || ok != (tc.want != "") {
			t.Fatalf("TMDBSource(%q, key %t, proxy %q) = %q, %t; want %q", tc.omdb, tc.key != "", tc.proxy, got, ok, tc.want)
		}
	}
}

func TestTMDBAuthenticatesWithoutLeakingTheKey(t *testing.T) {
	server := newTMDBServer(t)
	pool := tmdbPool(t)

	proxy, err := metadata.NewTMDB(pool, server.URL+"/tmdb/3", "")
	if err != nil {
		t.Fatalf("NewTMDB: %v", err)
	}
	if _, err := proxy.List(t.Context(), "trending/all/week", nil); err != nil {
		t.Fatalf("proxy List: %v", err)
	}
	if request := server.last(); request.URL.Path != "/tmdb/3/trending/all/week" || request.URL.Query().Has("api_key") || request.Header.Get("Authorization") != "" {
		t.Fatalf("proxy request %s carried credentials or the wrong path", request.URL)
	}

	direct, _ := metadata.NewTMDB(pool, server.URL, tmdbKey)
	details, err := direct.Fresh().Lookup(t.Context(), "tv", 1399)
	if err != nil || details.IMDbID != "tt0944947" || details.Name != "Synthetic Series" {
		t.Fatalf("Lookup = %+v, %v; want the series with its IMDb ID", details, err)
	}
	if request := server.last(); request.URL.Query().Get("api_key") != tmdbKey || request.URL.Query().Get("append_to_response") != "external_ids" {
		t.Fatalf("v3 key request query = %v", request.URL.Query())
	}

	token := "header." + tmdbKey + ".signature"
	bearer, _ := metadata.NewTMDB(pool, server.URL, token)
	if err := bearer.Test(t.Context()); err != nil {
		t.Fatalf("Test with a read access token: %v", err)
	}
	if request := server.last(); request.Header.Get("Authorization") != "Bearer "+token || request.URL.Query().Has("api_key") {
		t.Fatalf("read access token sent as %q with query %v", request.Header.Get("Authorization"), request.URL.Query())
	}

	server.fail(http.StatusUnauthorized)
	err = direct.Test(t.Context())
	if err == nil || strings.Contains(err.Error(), tmdbKey) || !strings.Contains(err.Error(), "TMDB rejected the API key") {
		t.Fatalf("rejected key error = %v; want a sanitized TMDB message", err)
	}
}

func TestTMDBServesCachedAnswersDuringOutages(t *testing.T) {
	server := newTMDBServer(t)
	pool := tmdbPool(t)
	client, _ := metadata.NewTMDB(pool, server.URL+"/tmdb/3", "")
	if _, err := client.Offline().List(t.Context(), "movie/popular", nil); err == nil {
		t.Fatal("offline List answered without a cached copy")
	}
	if titles, err := client.List(t.Context(), "movie/popular", nil); err != nil || len(titles) != 1 || titles[0].Title != "Synthetic Movie" {
		t.Fatalf("List = %+v, %v", titles, err)
	}
	calls := server.count()
	if _, err := client.List(t.Context(), "movie/popular", nil); err != nil || server.count() != calls {
		t.Fatalf("a current cached list reached TMDB again (%v)", err)
	}

	server.fail(http.StatusBadGateway)
	titles, err := client.Fresh().List(t.Context(), "movie/popular", nil)
	if err != nil || len(titles) != 1 {
		t.Fatalf("List during an outage = %+v, %v; want the cached copy", titles, err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE tmdb_cache SET fetched_at = '2000-01-01 00:00:00.000000'`); err != nil {
		t.Fatalf("age cache: %v", err)
	}
	if _, err := client.Offline().List(t.Context(), "movie/popular", nil); err == nil {
		t.Fatal("a copy older than six months was served")
	}
	if err := metadata.PruneTMDB(t.Context(), pool, t.TempDir()); err != nil {
		t.Fatalf("PruneTMDB: %v", err)
	}
	var rows int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM tmdb_cache`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("cache rows after pruning = %d, %v; want 0", rows, err)
	}
}

func TestTMDBCachedIMDbSkipsExpiredLookups(t *testing.T) {
	pool := tmdbPool(t)
	client, _ := metadata.NewTMDB(pool, "http://127.0.0.1:1/tmdb/3", "")
	answer := `{"tv_results":[{"id":1399}]}`
	now := time.Now().UTC()
	// Offsets make text order disagree with time order: tt0000002 is newer but sorts lower, tt0000003 has expired but sorts higher.
	seed := map[string]string{
		"find/tt0000001": now.Add(-2 * time.Hour).Format("2006-01-02 15:04:05.000000Z07:00"),
		"find/tt0000002": now.Add(-time.Hour).In(time.FixedZone("west", -4*3600)).Format("2006-01-02 15:04:05.000000-07:00"),
		"find/tt0000003": now.Add(-metadata.TMDBMaxAge - time.Hour).In(time.FixedZone("east", 14*3600)).Format("2006-01-02 15:04:05.000000-07:00"),
	}
	for key, fetched := range seed {
		if _, err := pool.Exec(t.Context(), `INSERT INTO tmdb_cache (key, body, fetched_at) VALUES (?1, ?2, ?3)`, key, answer, fetched); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	if got := client.CachedIMDb(t.Context(), "tv", 1399); got != "tt0000002" {
		t.Fatalf("CachedIMDb = %q; want the newest current lookup", got)
	}
	if got := client.CachedIMDb(t.Context(), "movie", 1399); got != "" {
		t.Fatalf("CachedIMDb for a movie = %q; want none", got)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM tmdb_cache WHERE key IN ('find/tt0000001', 'find/tt0000002')`); err != nil {
		t.Fatalf("drop current lookups: %v", err)
	}
	if got := client.CachedIMDb(t.Context(), "tv", 1399); got != "" {
		t.Fatalf("CachedIMDb with only an expired lookup = %q; want none", got)
	}
}
