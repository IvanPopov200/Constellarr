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

const cyrillicSRT = "1\n00:00:01,000 --> 00:00:02,000\nЗдравей.\n"

func vladoonFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		if r.Header.Get("Referer") != "http://"+r.Host+"/subs/" || !strings.Contains(r.Header.Get("Accept"), "application/json") {
			t.Errorf("headers = %v", r.Header)
		}
		switch r.URL.Path {
		case "/subs/search-subtitles":
			switch r.URL.Query().Get("q") {
			case "Film", "The Matrix":
				serveFixture(t, w, "vladoonmooo/movie.json")
			case "Show Name S02E03":
				serveFixture(t, w, "vladoonmooo/tv.json")
			case "Down":
				w.WriteHeader(http.StatusBadGateway)
			default:
				w.Write([]byte(`{"results":[],"total_count":0}`))
			}
		case "/subs/download/41":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(cyrillicSRT)}))
		case "/subs/download/51":
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E01.1080p.WEB.H264-GRP.srt", data: []byte(testSRT)},
				archiveMember{name: "Show.Name.S02E03.1080p.WEB.H264-GRP.srt", data: []byte(cyrillicSRT)}))
		case "/subs/download/55":
			w.Write(zipArchive(t, archiveMember{name: "subtitles.srt", data: []byte(testSRT)}))
		case "/subs/download/99":
			http.Redirect(w, r, "https://elsewhere.example/a.zip", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestVladoon(t *testing.T, requests *[]string) *vladoon {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(vladoonFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newVladoon(Provider{ID: "vladoonmooo", Name: "Vladoon Mooo", Type: providerTypeVladoon, Settings: map[string]string{"endpoint": server.URL + "/subs/"}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestVladoonFindsMoviesByIMDbOrExactTitleAndYear(t *testing.T) {
	var requests []string
	provider := newTestVladoon(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"bg"}, Video: videoRelease{Details: quality.Parse("Film.2020.1080p.WEB-DL.H264-GRP")}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Another IMDb ID, a series and a listing without an ID but another year are left out.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"41", "45"}) || requests[0] != "/subs/search-subtitles?q=Film" {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	// The release that fits the video is shown, and the title's rating is not a subtitle rating.
	if got := results[0]; got.Language != "bg" || got.MatchedBy != matchID || got.Downloads != 12 || got.Rating != 0 || got.Release != "Film.2020.1080p.WEB-DL.H264-GRP" {
		t.Fatalf("result = %+v", got)
	}
	if got := results[1]; got.MatchedBy != matchID || got.Downloads != 7 || got.Release != "Film.2020.DVDRip.XviD-OLD" {
		t.Fatalf("single release name = %+v", got)
	}
	// Without the movie's IMDb ID two films of that title and year are listed, so each stays manual.
	titled, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"bg"}})
	if err != nil || !slices.Equal(resultIDs(titled), []string{"41", "44", "45"}) || slices.ContainsFunc(titled, func(r Result) bool { return r.MatchedBy != matchTitle }) {
		t.Fatalf("title results = %+v, %v", titled, err)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"en"}}); err != nil || len(results) != 0 || len(requests) != 2 {
		t.Fatalf("an English search must not reach the site: %v %v %v", results, err, requests)
	}
	if downloaded, err := provider.Download(ctx, results[0].FileID); err != nil || archiveKind(downloaded.Data) != "zip" || requests[len(requests)-1] != "/subs/download/41" {
		t.Fatalf("download = %v %v", err, requests)
	}
	if _, err := provider.Download(ctx, "99"); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("redirect to another site = %v", err)
	}
	for _, id := range []string{"../41", "41/", "https://elsewhere.example/1", "12345678901", ""} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
	query.Query = "Down"
	if _, err := provider.Search(ctx, query); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("search failure = %v", err)
	}
}

func TestVladoonPrefersEpisodeListingsAndVerifiesSeasonArchives(t *testing.T) {
	var requests []string
	provider := newTestVladoon(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, Query: "Show Name", ParentIMDbID: "tt7654321", Season: 2, Episode: 3, Languages: []string{"bg"},
		VideoName: "Show.Name.S02E03.720p.HDTV.x264-OTHER", Video: videoRelease{Details: quality.Parse("Show.Name.S02E03.720p.HDTV.x264-OTHER")}, Verify: true}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Other episodes, seasons, series and kinds, and a listing whose releases name another episode, are left out.
	// The episode listing fits the release, so no archive is read.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"51:pack", "52", "55:pack"}) || results[1].MatchedBy != matchID || results[0].MatchedBy != matchTitle || !results[0].verifiedOnly ||
		len(requests) != 1 || requests[0] != "/subs/search-subtitles?q=Show+Name+S02E03" {
		t.Fatalf("results = %+v, requests = %v", results, requests)
	}
	if results[0].Release != "Show.Name.S02E03.1080p.WEB.H264-GRP" {
		t.Fatalf("season release = %q", results[0].Release)
	}
	query.VideoName = "Show.Name.S02E03.1080p.WEB.H264-GRP"
	query.Video = videoRelease{Details: quality.Parse(query.VideoName)}
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	// The season archive holds a file named for the episode; the range archive's lone unnamed file proves nothing.
	if results[0].member != "Show.Name.S02E03.1080p.WEB.H264-GRP.srt" || results[0].MatchedBy != matchID || results[2].MatchedBy != matchTitle || !results[2].verifiedOnly {
		t.Fatalf("verified results = %+v, requests = %v", results, requests)
	}
	if _, err := provider.Download(ctx, "55:pack"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unnamed season archive = %v", err)
	}
	// Without the series ID the exact title names two series, so every listing stays manual and no archive is read.
	query.ParentIMDbID, requests = "", nil
	results, err = provider.Search(ctx, query)
	if err != nil || !slices.Equal(resultIDs(results), []string{"51:pack", "52", "55:pack", "56"}) || len(requests) != 1 ||
		slices.ContainsFunc(results, func(r Result) bool { return r.MatchedBy != matchTitle || !r.verifiedOnly }) {
		t.Fatalf("title results = %+v, %v, %v", results, err, requests)
	}
}
