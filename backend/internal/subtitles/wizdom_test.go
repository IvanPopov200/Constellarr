package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

const hebrewSRT = "1\n00:00:01,000 --> 00:00:02,000\nשלום\n"

func newTestWizdom(t *testing.T, handler http.HandlerFunc) *wizdom {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newWizdom(Provider{ID: "wizdom", Name: "Wizdom", Type: providerTypeWizdom, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func wizdomFixtures(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/releases/tt0133093":
			serveFixture(t, w, "wizdom/movie.json")
		case "/api/releases/tt0903747":
			serveFixture(t, w, "wizdom/series.json")
		case "/api/releases/tt0000002":
			serveFixture(t, w, "wizdom/series_array.json")
		case "/api/releases/tt0000003":
			w.Write([]byte(`{"imdb":"tt0000004","subs":[{"id":1,"version":"Other"}]}`))
		case "/api/files/sub/201":
			legacy, _ := charmap.Windows1255.NewEncoder().String(hebrewSRT)
			// Wizdom can pack the same subtitle in UTF-8 and Windows-1255.
			w.Write(zipArchive(t, archiveMember{name: "Show.S02E03.720p.HDTV-GRP.srt", data: []byte(legacy)}, archiveMember{name: "Show.S02E03.720p.HDTV-GRP.utf8.srt", data: []byte(hebrewSRT)}))
		case "/api/files/sub/202":
			w.Write([]byte("<html>gone</html>"))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
}

func TestWizdomSearchesByIMDbAndKeepsEpisodesExact(t *testing.T) {
	provider := newTestWizdom(t, wizdomFixtures(t))
	ctx := context.Background()
	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"he"}})
	if err != nil || len(movie) != 2 || movie[0].FileID != "101" || movie[0].MatchedBy != matchID || movie[0].Language != "he" ||
		movie[1].FileID != "103" || movie[1].Release != "720p.BluRay.x264.OTHER" {
		t.Fatalf("movie = %+v, %v", movie, err)
	}
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"he"}})
	if err != nil || len(episode) != 3 || episode[0].FileID != "201" || episode[0].MatchedBy != matchID || episode[0].verifiedOnly {
		t.Fatalf("episode = %+v, %v", episode, err)
	}
	// A season pack and a release without an episode stay manual; the other episode is dropped.
	for _, manual := range episode[1:] {
		if manual.MatchedBy != matchTitle || !manual.verifiedOnly || manual.FileID == "202" {
			t.Fatalf("manual episode result = %+v", manual)
		}
	}
	if indexed, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0000002", Season: 1, Episode: 1, Languages: []string{"he"}}); err != nil || len(indexed) != 1 || indexed[0].FileID != "301" {
		t.Fatalf("indexed seasons = %+v, %v", indexed, err)
	}
	for _, query := range []SearchQuery{
		{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 5, Episode: 1, Languages: []string{"he"}},
		{Type: KindMovie, IMDbID: "tt0000009", Languages: []string{"he"}},
		{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}},
		{Type: KindMovie, Query: "Film", Languages: []string{"he"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("%+v = %+v, %v", query, results, err)
		}
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000003", Languages: []string{"he"}}); err == nil || !strings.Contains(err.Error(), "another title") {
		t.Fatalf("a reply for another title = %v", err)
	}
}

func TestWizdomDownloadsArchivesAndReportsRemovedSubtitles(t *testing.T) {
	provider := newTestWizdom(t, wizdomFixtures(t))
	ctx := context.Background()
	downloaded, err := provider.Download(ctx, "201")
	if err != nil {
		t.Fatal(err)
	}
	video := Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: "Show.S02E03.720p.HDTV-GRP.mkv"}
	prepared, err := prepareDownload(downloaded, video, DownloadRequest{Language: "he"})
	if err != nil || string(prepared.Data) != hebrewSRT {
		t.Fatalf("prepared = %q, %v", prepared.Data, err)
	}
	if _, err := provider.Download(ctx, "202"); err == nil || !strings.Contains(err.Error(), "no subtitle file") {
		t.Fatalf("removed subtitle = %v", err)
	}
	for _, id := range []string{"0", "../x", "1/2"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message != "API reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
	broken := newTestWizdom(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	if _, err := broken.Test(ctx); err == nil {
		t.Fatal("a site without the subtitle list must fail the test")
	}
}
