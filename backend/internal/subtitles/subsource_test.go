package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func newTestSubsource(t *testing.T, handler http.HandlerFunc) *subsource {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newSubsource(Provider{ID: "subsource", Name: "Subsource", Type: providerTypeSubsource,
		Settings: map[string]string{"endpoint": server.URL, "apiKey": "ss-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubsourceSearchesMoviesAndEpisodesAndDownloads(t *testing.T) {
	var queries []string
	provider := newTestSubsource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "ss-"+t.Name() || r.Header.Get("Authorization") != "" {
			t.Errorf("Subsource key must travel only in X-API-Key")
		}
		queries = append(queries, r.URL.Path+"?"+r.URL.Query().Encode())
		query := r.URL.Query()
		switch {
		case r.URL.Path == "/movies/search" && query.Get("type") == "series":
			serveFixture(t, w, "subsource/search_series.json")
		case r.URL.Path == "/movies/search":
			serveFixture(t, w, "subsource/search_movie.json")
		case r.URL.Path == "/subtitles" && query.Get("movieId") == "5002":
			serveFixture(t, w, "subsource/subtitles_episode.json")
		case r.URL.Path == "/subtitles" && query.Get("movieId") == "128763":
			serveFixture(t, w, "subsource/subtitles_movie.json")
		case r.URL.Path == "/subtitles/7203/download":
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="show_pt_7203-[SubSource].zip"`)
			w.Write(zipArchive(t,
				archiveMember{name: "Show.S02E02.WEB-DL-GRP.srt", data: []byte(testSRT)},
				archiveMember{name: "Show.S02E03.WEB-DL-GRP.srt", data: []byte(strings.Replace(testSRT, "Hello", "Olá", 1))}))
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()

	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}, Limit: 40})
	if err != nil || len(movie) != 2 {
		t.Fatalf("movie search = %+v, %v", movie, err)
	}
	if got := movie[0]; got.FileID != "12345" || got.Language != "en" || got.Release != "Film.2020.1080p.WEB-DL-GRP" || got.FPS != 23.976 || got.Downloads != 150 || got.Rating < 8.5 || got.MatchedBy != matchID {
		t.Fatalf("movie result = %+v", got)
	}
	if !movie[1].HI || !movie[1].Forced {
		t.Fatalf("forced and hearing-impaired flags lost: %+v", movie[1])
	}
	if want := []string{"/movies/search?imdb=tt0133093&searchType=imdb&type=movie", "/subtitles?language=english&limit=40&movieId=128763&sort=popular"}; strings.Join(queries, " ") != strings.Join(want, " ") {
		t.Fatalf("movie requests = %v", queries)
	}

	queries = nil
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"pt-BR", "pt-BR"}})
	if err != nil || len(episode) != 2 || episode[0].FileID != "7203" || episode[1].FileID != "7200" || episode[0].Language != "pt-BR" {
		t.Fatalf("episode search kept the wrong episodes: %+v, %v", episode, err)
	}
	if len(queries) != 2 || queries[0] != "/movies/search?imdb=tt0903747&searchType=imdb&season=2&type=series" || !strings.Contains(queries[1], "language=brazilian_portuguese") {
		t.Fatalf("episode requests = %v", queries)
	}

	queries = nil
	title, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}})
	if err != nil || len(title) != 2 || title[0].MatchedBy != matchTitle || queries[0] != "/movies/search?q=Film&searchType=text&type=movie&year=2020" {
		t.Fatalf("title fallback = %+v, %v, %v", title, err, queries)
	}

	downloaded, err := provider.Download(ctx, "7203")
	if err != nil || downloaded.FileName != "show_pt_7203-[SubSource].zip" {
		t.Fatalf("download = %q, %v", downloaded.FileName, err)
	}
	prepared, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: "Show.S02E03.mkv"}, DownloadRequest{Language: "pt-BR"})
	if err != nil || !strings.Contains(string(prepared.Data), "Olá") {
		t.Fatalf("prepared = %q, %v", prepared.Data, err)
	}
	for _, id := range []string{"../1", "0", "-1", "12/download", "https://example.com/1"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q must be refused before any request: %v", id, err)
		}
	}
}

func TestSubsourceMapsKeyAndRateLimitErrors(t *testing.T) {
	status := http.StatusUnauthorized
	provider := newTestSubsource(t, func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "45")
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"success":false,"message":"Invalid API key ss-` + t.Name() + `"}`))
	})
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}}

	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		status = code
		_, err := provider.Search(ctx, query)
		if !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "Subsource rejected the API key") || strings.Contains(err.Error(), "ss-"+t.Name()) {
			t.Fatalf("HTTP %d = %v", code, err)
		}
	}
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("test with a bad key = %v", err)
	}

	status = http.StatusTooManyRequests
	_, err := provider.Download(ctx, "7203")
	var limit *limitError
	if !errors.Is(err, ErrRateLimited) || !errors.As(err, &limit) || limit.wait != 45*time.Second {
		t.Fatalf("rate limit = %v", err)
	}
}

func TestSubsourceTestSpendsOneRequest(t *testing.T) {
	calls := 0
	provider := newTestSubsource(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/subtitles/recent" || r.URL.Query().Get("limit") != "1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		serveFixture(t, w, "subsource/subtitles_movie.json")
	})
	if message, err := provider.Test(context.Background()); err != nil || message != "API key accepted" || calls != 1 {
		t.Fatalf("test = %q, %v after %d calls", message, err, calls)
	}
}

// Opt-in: set TEST_SUBSOURCE_API_KEY to check the live contract; it spends a few requests and one download.
func TestSubsourceRealService(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("TEST_SUBSOURCE_API_KEY"))
	if key == "" {
		t.Skip("set TEST_SUBSOURCE_API_KEY to run this test against Subsource")
	}
	provider, err := newSubsource(Provider{ID: "subsource", Name: "Subsource", Type: providerTypeSubsource, Settings: map[string]string{"apiKey": key}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	realProviderCheck(t, provider)
}
