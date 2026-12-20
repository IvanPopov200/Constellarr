package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

func bayflixFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		if r.Header.Get("Referer") != "http://"+r.Host+"/" || !strings.Contains(r.Header.Get("Accept"), "application/json") {
			t.Errorf("headers = %v", r.Header)
		}
		switch r.URL.Path {
		case "/api/subtitles/search":
			switch r.URL.Query().Get("title") {
			case "Film", "The Matrix":
				serveFixture(t, w, "bayflix/movie.json")
			case "1917":
				w.Write([]byte(`[{"_id":"b58","title":"1917","release_date":"2019-12-25","media_type":"movie"}]`))
			case "Show Name":
				serveFixture(t, w, "bayflix/tv.json")
			case "Down":
				// The public API answered this way during development.
				w.WriteHeader(522)
				w.Write([]byte("error code: 522"))
			default:
				w.Write([]byte(`[]`))
			}
		case "/api/subtitles/download/b41":
			w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL.H264-GRP.srt"`)
			w.Write([]byte(cyrillicSRT))
		case "/files/film-b47.zip":
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.BluRay.x264-XYZ.srt", data: []byte(cyrillicSRT)}))
		case "/api/subtitles/download/b52":
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E01.720p.HDTV.x264-OTHER.srt", data: []byte(testSRT)},
				archiveMember{name: "Show.Name.S02E03.720p.HDTV.x264-OTHER.srt", data: []byte(cyrillicSRT)}))
		case "/api/subtitles/download/gone":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html><body>Not found</body></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestBayflix(t *testing.T, requests *[]string) *bayflix {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(bayflixFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newBayflix(Provider{ID: "bayflix", Name: "Bayflix", Type: providerTypeBayflix, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestBayflixFindsMoviesByExactTitleAndYear(t *testing.T) {
	var requests []string
	provider := newTestBayflix(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"bg"}, Video: videoRelease{Details: quality.Parse("Film.2020.1080p.WEB-DL.H264-GRP")}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Another title, year, kind or episode, two discs and an unusable ID are left out. A link to another site or
	// with a query falls back to the ID route, and a plain same-site file path is kept.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"b41", "b45", "/files/film-b47.zip", "b49"}) || requests[0] != "/api/subtitles/search?title=Film" {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if got := results[0]; got.Language != "bg" || got.MatchedBy != matchID || got.FPS != 23.976 || got.Release != "Film.2020.1080p.WEB-DL.H264-GRP" || got.verifiedOnly {
		t.Fatalf("result = %+v", got)
	}
	// Without a listed year the title alone is not enough to download unattended.
	if got := results[1]; got.MatchedBy != matchTitle || !got.verifiedOnly || got.Release != "Film.2020.HDTV.x264-ABC" {
		t.Fatalf("result without year = %+v", got)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"en"}}); err != nil || len(results) != 0 || len(requests) != 1 {
		t.Fatalf("an English search must not reach the site: %v %v %v", results, err, requests)
	}
	query.Query, query.Year = "1917", 2019
	if results, err := provider.Search(ctx, query); err != nil || !slices.Equal(resultIDs(results), []string{"b58"}) {
		t.Fatalf("numeric title = %v, %v", results, err)
	}
	if downloaded, err := provider.Download(ctx, "b41"); err != nil || string(downloaded.Data) != cyrillicSRT || downloaded.FileName != "Film.2020.1080p.WEB-DL.H264-GRP.srt" {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	if downloaded, err := provider.Download(ctx, "/files/film-b47.zip"); err != nil || archiveKind(downloaded.Data) != "zip" || requests[len(requests)-1] != "/files/film-b47.zip" {
		t.Fatalf("listed path download = %v, %v", err, requests)
	}
	if _, err := provider.Download(ctx, "gone"); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("missing file = %v", err)
	}
	for _, id := range []string{"../b41", "/files/../etc/passwd", "//elsewhere.example/a.zip", "/files/a.zip?x=1", "https://elsewhere.example/a.zip", strings.Repeat("a", 65), ""} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestBayflixReportsAnUnavailableAPI(t *testing.T) {
	var requests []string
	provider := newTestBayflix(t, &requests)
	if _, err := provider.Search(context.Background(), SearchQuery{Type: KindMovie, Query: "Down", Year: 2020, Languages: []string{"bg"}}); err == nil || !strings.Contains(err.Error(), "HTTP 522") {
		t.Fatalf("search = %v", err)
	}
	provider.api.endpoint += "/missing"
	if _, err := provider.Test(context.Background()); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("test = %v", err)
	}
}

func TestBayflixMatchesEpisodeMarkersAndVerifiesMultiEpisodeArchives(t *testing.T) {
	var requests []string
	provider := newTestBayflix(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"bg"},
		VideoName: "Show.Name.S02E03.1080p.WEB.H264-GRP", Video: videoRelease{Details: quality.Parse("Show.Name.S02E03.1080p.WEB.H264-GRP")}, Verify: true}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Season-only, other-episode, other-title and movie listings are left out; a description can name the episode.
	// The exact listing fits the release, so no archive is read.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"b51", "b52:pack", "b57", "b59:pack"}) || results[0].MatchedBy != matchID || results[0].FPS != 25 ||
		results[1].MatchedBy != matchTitle || !results[1].verifiedOnly || results[2].MatchedBy != matchID || len(requests) != 1 || requests[0] != "/api/subtitles/search?title=Show+Name" {
		t.Fatalf("results = %+v, requests = %v", results, requests)
	}
	query.VideoName = "Show.Name.S02E03.720p.HDTV.x264-OTHER"
	query.Video = videoRelease{Details: quality.Parse(query.VideoName)}
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	if results[1].member != "Show.Name.S02E03.720p.HDTV.x264-OTHER.srt" || results[1].MatchedBy != matchID || requests[len(requests)-1] != "/api/subtitles/download/b52" {
		t.Fatalf("verified results = %+v, requests = %v", results, requests)
	}
}
