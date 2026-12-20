package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// serveLinked serves a fixture whose download links point back at the test server.
func serveLinked(t *testing.T, w http.ResponseWriter, r *http.Request, name string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(strings.ReplaceAll(string(data), "ORIGIN", "http://"+r.Host)))
}

func newTestBetaSeries(t *testing.T, handler http.HandlerFunc) *betaSeries {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newBetaSeries(Provider{ID: "betaseries", Name: "BetaSeries", Type: providerTypeBetaSeries,
		Settings: map[string]string{"endpoint": server.URL, "apiKey": "bs-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestBetaSeriesSearchesEpisodesByIMDbAndDownloadsFreshLinks(t *testing.T) {
	var requests []string
	provider := newTestBetaSeries(t, func(w http.ResponseWriter, r *http.Request) {
		api := !strings.HasPrefix(r.URL.Path, "/srt/") && !strings.HasPrefix(r.URL.Path, "/redirect/")
		if key := r.Header.Get("X-BetaSeries-Key"); (api && key != "bs-"+t.Name()) || (!api && key != "") || r.URL.Query().Has("key") {
			t.Errorf("%s got key %q; the key belongs in the header of API requests only", r.URL.Path, key)
		}
		requests = append(requests, r.URL.RequestURI())
		switch r.URL.Path {
		case "/shows/display":
			serveLinked(t, w, r, "betaseries/show.json")
		case "/shows/episodes":
			serveLinked(t, w, r, "betaseries/episodes.json")
		case "/subtitles/episode":
			serveLinked(t, w, r, "betaseries/subtitles_episode.json")
		case "/srt/71":
			w.Write([]byte(testSRT))
		case "/redirect/76":
			http.Redirect(w, r, "/srt/71", http.StatusFound)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()

	query := SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"en", "fr"}}
	results, err := provider.Search(ctx, query)
	if err != nil || len(results) != 2 || strings.Join(requests, " ") != "/shows/display?imdb_id=tt0903747&v=3.0 /shows/episodes?episode=3&id=481&season=2&subtitles=1&v=3.0" {
		t.Fatalf("search = %+v, %v, %v", results, err, requests)
	}
	// The one-episode release can be matched to the file; the season archive, seriessub, VOVF and the other episodes are not offered as automatic.
	if got := results[0]; got.FileID != "5001-71" || got.Language != "en" || got.Format != "srt" || got.Release != "Show.S02E03.720p.BluRay.x264-GRP" || got.MatchedBy != matchID || got.verifiedOnly {
		t.Fatalf("episode result = %+v", got)
	}
	if got := results[1]; got.FileID != "5001-72" || got.Language != "fr" || got.MatchedBy != matchTitle || !got.verifiedOnly {
		t.Fatalf("season archive result = %+v", got)
	}
	if french, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"fr-CA"}}); err != nil || len(french) != 1 || french[0].FileID != "5001-72" {
		t.Fatalf("French search = %+v, %v", french, err)
	}
	requests = nil
	for _, skipped := range []SearchQuery{
		{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show", Season: 2, Episode: 3, Languages: []string{"en"}},
		{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"de"}},
	} {
		if none, err := provider.Search(ctx, skipped); err != nil || len(none) != 0 {
			t.Fatalf("search %+v = %+v, %v", skipped, none, err)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("movies, series without IMDb IDs and other languages must not call BetaSeries: %v", requests)
	}

	downloaded, err := provider.Download(ctx, "5001-71")
	if err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "Show.S02E03.720p.BluRay.x264-GRP.en.srt" {
		t.Fatalf("download = %q %q, %v", downloaded.Data, downloaded.FileName, err)
	}
	if strings.Join(requests, " ") != "/subtitles/episode?id=5001&v=3.0 /srt/71" {
		t.Fatalf("download requests = %v", requests)
	}
	if _, err := provider.Download(ctx, "5001-76"); err != nil {
		t.Fatalf("a same-site redirect must be followed: %v", err)
	}
	if _, err := provider.Download(ctx, "5001-72"); !errors.Is(err, ErrUnsafe) || strings.Contains(err.Error(), "SECRETSIG") || strings.Contains(err.Error(), "elsewhere") {
		t.Fatalf("a link outside BetaSeries must be refused without echoing it: %v", err)
	}
	if _, err := provider.Download(ctx, "5001-99"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a subtitle BetaSeries no longer lists = %v", err)
	}
	for _, id := range []string{"71", "0-71", "5001-", "5001-71/../1", "https://www.betaseries.com/srt/71"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q must be refused before any request: %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message != "API key accepted" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestBetaSeriesMapsDocumentedErrors(t *testing.T) {
	status, body := http.StatusBadRequest, `{"errors":[{"code":4001,"text":"Show not found."}]}`
	provider := newTestBetaSeries(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"en"}}
	if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
		t.Fatalf("an unknown series is an empty search: %+v, %v", results, err)
	}
	if _, err := provider.Test(ctx); err == nil {
		t.Fatal("the test must confirm the known series before accepting an endpoint")
	}
	body = `{"errors":[{"code":1001,"text":"Mauvaise clé API bs-` + t.Name() + `"}]}`
	for _, call := range []func() error{
		func() error { _, err := provider.Search(ctx, query); return err },
		func() error { _, err := provider.Test(ctx); return err },
	} {
		if err := call(); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "bs-") {
			t.Fatalf("a rejected key = %v", err)
		}
	}
	body = `{"errors":[{"code":2005,"text":"Paramètre manquant bs-` + t.Name() + `"}]}`
	if _, err := provider.Search(ctx, query); err == nil || !strings.Contains(err.Error(), "2005") || strings.Contains(err.Error(), "bs-") {
		t.Fatalf("other errors must be reported: %v", err)
	}
	status, body = http.StatusTooManyRequests, `{"errors":[]}`
	if _, err := provider.Search(ctx, query); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limit = %v", err)
	}
}

func TestBetaSeriesKeyNeverFollowsCrossOriginRedirect(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect reached another origin with key %q", r.Header.Get("X-BetaSeries-Key"))
	}))
	defer elsewhere.Close()
	provider := newTestBetaSeries(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/shows/display", http.StatusFound)
	})
	if _, err := provider.Test(context.Background()); err == nil || !strings.Contains(err.Error(), "cross-origin") || strings.Contains(err.Error(), "bs-") {
		t.Fatalf("cross-origin redirect = %v", err)
	}
}
