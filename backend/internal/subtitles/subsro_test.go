package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestSubsRo(t *testing.T, handler http.HandlerFunc) *subsRo {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newSubsRo(Provider{ID: "subsro", Name: "Subs.ro", Type: providerTypeSubsRo,
		Settings: map[string]string{"endpoint": server.URL, "apiKey": "ro-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubsRoSearchesMoviesAndEpisodesAndDownloads(t *testing.T) {
	var searches []string
	provider := newTestSubsRo(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Subs-Api-Key") != "ro-"+t.Name() || r.URL.Query().Has("apiKey") {
			t.Errorf("the key must travel only in X-Subs-Api-Key: %q %q", r.Header.Get("X-Subs-Api-Key"), r.URL.RawQuery)
		}
		switch r.URL.Path {
		case "/search/imdbid/tt0133093":
			searches = append(searches, r.URL.RequestURI())
			serveFixture(t, w, "subsro/search_movie.json")
		case "/search/imdbid/tt0903747":
			searches = append(searches, r.URL.RequestURI())
			serveFixture(t, w, "subsro/search_series.json")
		case "/subtitle/202/download":
			w.Header().Set("Content-Disposition", `attachment; filename="Show.S02.zip"`)
			w.Write(zipArchive(t, archiveMember{name: "Show.S02E02.srt", data: []byte(testSRT)}, archiveMember{name: "Show.S02E03.srt", data: []byte(testSRT)}))
		case "/quota":
			serveFixture(t, w, "subsro/quota.json")
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()

	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"ro", "fr-CA", "bg"}})
	if err != nil || len(movie) != 2 || strings.Join(searches, " ") != "/search/imdbid/tt0133093?language=ro /search/imdbid/tt0133093?language=fra" {
		t.Fatalf("movie search = %+v, %v, %v", movie, err, searches)
	}
	if got := movie[0]; got.FileID != "101" || got.Language != "ro" || got.Release != "Film.2020.1080p.WEB-DL.DDP5.1-GRP" || got.MatchedBy != matchID || got.verifiedOnly {
		t.Fatalf("named movie result = %+v", got)
	}
	if got := movie[1]; got.FileID != "102" || got.Release != "Traducere proprie, merge pe BluRay" || got.MatchedBy != matchTitle || !got.verifiedOnly {
		t.Fatalf("unnamed movie result = %+v", got)
	}

	// Only the release named for S02E03 proves the episode; the season pack stays manual; other seasons and episodes are dropped.
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", IMDbID: "tt1234567", Season: 2, Episode: 3, Languages: []string{"ro"}})
	if err != nil || len(episode) != 3 || episode[0].FileID != "201" || episode[0].MatchedBy != matchID || episode[0].verifiedOnly ||
		episode[1].FileID != "202" || episode[1].MatchedBy != matchTitle || !episode[1].verifiedOnly ||
		episode[2].FileID != "207" || episode[2].MatchedBy != matchTitle || !episode[2].verifiedOnly {
		t.Fatalf("episode search = %+v, %v", episode, err)
	}
	if none, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"ro"}}); err != nil || len(none) != 0 {
		t.Fatalf("a search without IMDb ID must find nothing: %+v, %v", none, err)
	}

	downloaded, err := provider.Download(ctx, "202")
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: "Show.S02E03.mkv"}, DownloadRequest{Language: "ro"})
	if err != nil || prepared.FileName != "Show.S02E03.srt" {
		t.Fatalf("season pack member = %q, %v", prepared.FileName, err)
	}
	for _, id := range []string{"0", "-1", "1/2", "https://elsewhere.example/download/101"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q must be refused before any request: %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message != "API key accepted, 285 of 300 requests left today" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestSubsRoMapsKeyAndQuotaErrors(t *testing.T) {
	status, body := http.StatusTooManyRequests, `{"status":429,"message":"Daily quota exceeded"}`
	provider := newTestSubsRo(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"ro"}}
	if _, err := provider.Search(ctx, query); !errors.Is(err, ErrQuota) || !strings.Contains(err.Error(), "Daily quota exceeded") {
		t.Fatalf("quota = %v", err)
	}
	status, body = http.StatusOK, `{"status":200,"quota":{"total":100,"used":0,"remaining":100,"type":"anonymous"}}`
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("an unrecognized key must fail the test: %v", err)
	}
	body = `{"status":401,"message":"Invalid key ro-` + t.Name() + `"}`
	if _, err := provider.Search(ctx, query); err == nil || strings.Contains(err.Error(), "ro-"+t.Name()) {
		t.Fatalf("embedded API error must not echo the key: %v", err)
	}
	status, body = http.StatusUnauthorized, `{"status":401,"message":"Invalid key ro-`+t.Name()+`"}`
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "ro-"+t.Name()) {
		t.Fatalf("rejected key = %v", err)
	}
}

func TestSubsRoKeyNeverFollowsCrossOriginRedirect(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect reached another origin with key %q", r.Header.Get("X-Subs-Api-Key"))
	}))
	defer elsewhere.Close()
	provider := newTestSubsRo(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/file.zip", http.StatusFound)
	})
	if _, err := provider.Download(context.Background(), "101"); err == nil || !strings.Contains(err.Error(), "cross-origin") || strings.Contains(err.Error(), "ro-") {
		t.Fatalf("cross-origin redirect = %v", err)
	}
}
