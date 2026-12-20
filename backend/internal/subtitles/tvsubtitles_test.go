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

const englishSRT = "1\n00:00:01,000 --> 00:00:02,000\nHello.\n"

func tvSubtitlesFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	page := func(parts ...string) string {
		return "<script>var timerFIG = 1;\n" + strings.Join(parts, "\n") + "\n</script>"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.Path)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/tvshows.html":
			serveFixture(t, w, "tvsubtitles/tvshows.html")
		case "/tvshow-501-2.html":
			serveFixture(t, w, "tvsubtitles/season.html")
		case "/tvshow-504-2.html":
			w.Write([]byte(`<table><tr><td>2x03</td><td><a href="episode-9103.html">Third</a></td></tr></table>`))
		case "/episode-9003.html":
			serveFixture(t, w, "tvsubtitles/episode.html")
		case "/episode-9103.html":
			// A page for another show must not be trusted, whatever the season list linked.
			w.Write([]byte(`<a href="tvshow-501-2.html">x</a><h2>Show Name 2x03</h2><a href="/subtitle-7101.html"><div class="subtitlen"><h5><img src="images/flags/en.gif">Show Name 2x03</h5></div></a>`))
		case "/download-7001.html":
			serveFixture(t, w, "tvsubtitles/download.html")
		case "/files/Show Name_2x03_en.zip":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E03.srt", data: []byte(englishSRT)}, archiveMember{name: "Show.Name.S02E04.srt", data: []byte(englishSRT)}))
		case "/download-7002.html":
			w.Write([]byte(page("var s1= 'files/../';", "var s2= 'secret.zip';", "document.location = s1+s2;")))
		case "/download-7003.html":
			w.Write([]byte(page("var s1= 'http://elsewhere.example/';", "var s2= 'files/x.zip';", "document.location = s1+s2;")))
		case "/download-7004.html":
			w.Write([]byte(page("var s1= 'files/removed.zip';", "document.location = s1;")))
		case "/files/removed.zip":
			w.Write([]byte("<html><body>Not found</body></html>"))
		case "/download-7005.html":
			w.Write([]byte(page("var s1= 'files/a.zip';", "var s1= 'files/b.zip';", "document.location = s1;")))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestTVSubtitles(t *testing.T, requests *[]string) *tvSubtitles {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(tvSubtitlesFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newTVSubtitles(Provider{ID: "tvsubtitles", Name: "TVsubtitles.net", Type: providerTypeTVSubtitles, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestTVSubtitlesMatchesTheShowAndEpisode(t *testing.T) {
	var requests []string
	provider := newTestTVSubtitles(t, &requests)
	ctx := context.Background()
	video := videoRelease{Details: quality.Parse("Show.Name.S02E03.1080p.WEB.H264-GRP")}
	results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Year: 2010, Season: 2, Episode: 3, Languages: []string{"en", "pt-BR", "el"}, Video: video})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, result := range results {
		ids = append(ids, result.FileID)
	}
	// Duplicates, other episodes, shows, languages and off-site links are dropped.
	if !slices.Equal(ids, []string{"7001", "7002", "7004"}) {
		t.Fatalf("results = %+v", results)
	}
	if en := results[0]; en.Language != "en" || en.Release != "WEB-GRP" || en.Downloads != 120 || en.MatchedBy != matchID || en.verifiedOnly {
		t.Fatalf("english = %+v", en)
	}
	if results[1].Language != "pt-BR" || results[1].Release != "Show Name 2x03" || results[2].Language != "el" || results[2].Release != "HDTV" {
		t.Fatalf("regional results = %+v", results)
	}
	if score, by := scoreResult(LanguagePreference{Code: "en"}, video, results[0]); by != matchRelease || score < defaultCutoffScore {
		t.Fatalf("score = %d %s", score, by)
	}
	// The show list is read once and reused.
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Year: 2010, Season: 2, Episode: 3, Languages: []string{"en"}}); err != nil || len(results) != 1 {
		t.Fatalf("repeat search = %+v, %v", results, err)
	}
	if count := len(slices.DeleteFunc(slices.Clone(requests), func(path string) bool { return path != "/tvshows.html" })); count != 1 {
		t.Fatalf("show list requests = %d", count)
	}
	requests = requests[:0]
	for _, query := range []SearchQuery{
		// Two shows share the name, so the year must choose; a year matching neither finds none.
		{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show Name", Year: 2015, Season: 2, Episode: 3, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Other Show", Season: 2, Episode: 3, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show Name", Year: 2010, Season: 2, Episode: 3, Languages: []string{"he"}},
		{Type: KindEpisode, Query: "Lone Show", Season: 1, Episode: 1, Languages: []string{"en"}},
		{Type: KindMovie, Query: "Show Name", Year: 2010, Languages: []string{"en"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("%+v = %+v, %v", query, results, err)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("unmatched searches requested %v", requests)
	}
	// An episode missing from the season list finds nothing; 2x3 never matches 2x30.
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Year: 2010, Season: 2, Episode: 4, Languages: []string{"en"}}); err != nil || len(results) != 0 {
		t.Fatalf("missing episode = %+v, %v", results, err)
	}
	// A country qualifier is matched only with the year, and the episode page must belong to the show.
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Other Show", Year: 2011, Season: 2, Episode: 3, Languages: []string{"en"}}); err != nil || len(results) != 0 || !slices.Contains(requests, "/episode-9103.html") {
		t.Fatalf("qualified show = %+v, %v, %v", results, err, requests)
	}
}

func TestTVSubtitlesDownloadsOnlyItsOwnArchives(t *testing.T) {
	var requests []string
	provider := newTestTVSubtitles(t, &requests)
	ctx := context.Background()
	downloaded, err := provider.Download(ctx, "7001")
	if err != nil || downloaded.FileName != "Show Name_2x03_en.zip" {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	prepared, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: "Show.Name.S02E03.1080p.WEB.H264-GRP.mkv"}, DownloadRequest{Language: "en"})
	if err != nil || prepared.FileName != "Show.Name.S02E03.srt" {
		t.Fatalf("prepared = %+v, %v", prepared, err)
	}
	requests = requests[:0]
	for id, want := range map[string]error{"7002": ErrUnsafe, "7003": ErrUnsafe, "0": ErrInvalid, "../x": ErrInvalid, "1?x=2": ErrInvalid} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, want) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if _, err := provider.Download(ctx, "7004"); err == nil || !strings.Contains(err.Error(), "ZIP archive") {
		t.Fatalf("removed archive = %v", err)
	}
	if _, err := provider.Download(ctx, "7005"); err == nil || !strings.Contains(err.Error(), "unreadable file link") {
		t.Fatalf("ambiguous link = %v", err)
	}
	if _, err := provider.Download(ctx, "7999"); err == nil {
		t.Fatal("a missing download page must fail")
	}
	if slices.ContainsFunc(requests, func(path string) bool { return strings.HasPrefix(path, "/files/") && path != "/files/removed.zip" }) {
		t.Fatalf("an unsafe link was requested: %v", requests)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}
