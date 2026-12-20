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

const hungarianSRT = "1\n00:00:01,000 --> 00:00:02,000\nÁrvíztűrő tükörfúrógép.\n"

func newTestSuperSubtitles(t *testing.T, handler http.HandlerFunc) *superSubtitles {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newSuperSubtitles(Provider{ID: "feliratok", Name: "SuperSubtitles", Type: providerTypeSuperSubtitles, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func superSubtitlesFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		*requests = append(*requests, r.URL.RawQuery)
		switch {
		case r.URL.Path != "/index.php":
			w.WriteHeader(http.StatusNotFound)
		case query.Get("action") == "autoname":
			serveFixture(t, w, "supersubtitles/autoname.json")
		case query.Get("action") == "xbmc" && query.Get("sid") == "301" && query.Get("ev") == "2":
			serveFixture(t, w, "supersubtitles/episodes.json")
		case query.Get("action") == "xbmc" && query.Get("ev") == "3" && query.Has("rtol"):
			w.Write([]byte(`[]`))
		case query.Get("action") == "xbmc" && query.Get("ev") == "3":
			w.Write([]byte(`[{"language":"Angol","nev":"Show Name (Season 3) (WEB-GRP)","fnev":"Show.Name.S03.zip","felirat":"5101","evad":"3","ep":"-1","evadpakk":"1"}]`))
		case query.Get("tab") == "film":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			serveFixture(t, w, "supersubtitles/film.html")
		case query.Get("action") == "letolt" && query.Get("felirat") == "5003":
			w.Header().Set("Content-Disposition", `attachment; filename="Show.Name.S02.zip"`)
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E02.srt", data: []byte(hungarianSRT)}, archiveMember{name: "Show.Name.S02E03.srt", data: []byte(hungarianSRT)}))
		case query.Get("action") == "letolt" && query.Get("felirat") == "5101":
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S03E02.srt", data: []byte(hungarianSRT)}))
		case query.Get("action") == "letolt" && query.Get("felirat") == "6001":
			w.Header().Set("Content-Type", "application/text")
			w.Write([]byte(hungarianSRT))
		case query.Get("action") == "letolt":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html><body>Nincs ilyen felirat</body></html>"))
		}
	}
}

func TestSuperSubtitlesMatchesTheSeriesAndEpisode(t *testing.T) {
	var requests []string
	provider := newTestSuperSubtitles(t, superSubtitlesFixtures(t, &requests))
	ctx := context.Background()
	video := videoRelease{Details: quality.Parse("Show.Name.S02E03.1080p.WEB.H264-GRP")}
	results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Year: 2015, Season: 2, Episode: 3, Languages: []string{"hu", "en"}, Video: video})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, result := range results {
		ids = append(ids, result.FileID)
	}
	// Duplicate rows merge, and rows naming another episode or language are dropped.
	if !slices.Equal(ids, []string{"5001", "5002", "5003", "5007"}) {
		t.Fatalf("results = %+v", results)
	}
	if hu := results[0]; hu.Language != "hu" || hu.MatchedBy != matchID || hu.verifiedOnly || hu.Release != "WEB.1080p-GRP" || hu.FileName != "Show.Name.S02E03.WEB.1080p-GRP.hun.srt" {
		t.Fatalf("episode = %+v", hu)
	}
	if pack := results[2]; pack.MatchedBy != matchTitle || !pack.verifiedOnly {
		t.Fatalf("season pack = %+v", pack)
	}
	if score, by := scoreResult(LanguagePreference{Code: "hu"}, video, results[0]); by != matchRelease || score < defaultCutoffScore {
		t.Fatalf("score = %d %s", score, by)
	}
	// Without the year, two shows share the name, so nothing is listed.
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"hu"}}); err != nil || len(results) != 0 {
		t.Fatalf("ambiguous show = %+v, %v", results, err)
	}
	// A season listed only as a pack is read from the whole season.
	results, err = provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Year: 2015, Season: 3, Episode: 1, Languages: []string{"en"}})
	if err != nil || len(results) != 1 || results[0].FileID != "5101" || !results[0].verifiedOnly {
		t.Fatalf("season pack fallback = %+v, %v", results, err)
	}
	for _, query := range []SearchQuery{
		{Type: KindEpisode, Query: "Show Name", Year: 2015, Season: 2, Episode: 3, Languages: []string{"de"}},
		{Type: KindEpisode, Query: "Unknown", Year: 2015, Season: 2, Episode: 3, Languages: []string{"hu"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("%+v = %+v, %v", query, results, err)
		}
	}
	// The pack keeps only the wanted episode; one archive for another episode is refused.
	downloaded, err := provider.Download(ctx, "5003")
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: "Show.Name.S02E03.1080p.WEB.H264-GRP.mkv"}, DownloadRequest{Language: "hu"})
	if err != nil || prepared.FileName != "Show.Name.S02E03.srt" {
		t.Fatalf("prepared = %+v, %v", prepared, err)
	}
	downloaded, err = provider.Download(ctx, "5101")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 3, Episode: 1, Path: "Show.Name.S03E01.mkv"}, DownloadRequest{Language: "en"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another episode's archive = %v", err)
	}
}

func TestSuperSubtitlesMatchesMoviesByTitleAndYear(t *testing.T) {
	var requests []string
	provider := newTestSuperSubtitles(t, superSubtitlesFixtures(t, &requests))
	ctx := context.Background()
	video := videoRelease{Details: quality.Parse("Film.2020.1080p.WEB-DL.H264-GRP")}
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"hu", "en"}, Video: video})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, result := range results {
		ids = append(ids, result.FileID)
	}
	// Sequels, other years, foreign links and episode files are skipped; an alternative title still matches.
	if !slices.Equal(ids, []string{"6001", "6002", "6003", "6006"}) {
		t.Fatalf("results = %+v", results)
	}
	if first := results[0]; first.Language != "hu" || first.Forced || first.MatchedBy != matchID || first.Release != "WEB.1080p-GRP" {
		t.Fatalf("movie = %+v", first)
	}
	if results[1].Language != "en" || results[1].Release != "Film (2020)" || !results[2].Forced {
		t.Fatalf("listing details = %+v", results)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Other Title (Film)", Year: 2020, Languages: []string{"en"}}); err != nil || len(results) != 1 || results[0].FileID != "6006" {
		t.Fatalf("parenthesized title = %+v, %v", results, err)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"hu"}}); err != nil || len(results) == 0 || !results[0].verifiedOnly || results[0].MatchedBy != matchTitle {
		t.Fatalf("movie without a year = %+v, %v", results, err)
	}
	downloaded, err := provider.Download(ctx, "6001")
	if err != nil || string(downloaded.Data) != hungarianSRT {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	if _, err := provider.Download(ctx, "6002"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("removed subtitle = %v", err)
	}
	for _, id := range []string{"0", "../x", "1&action=x"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
	if slices.ContainsFunc(requests, func(raw string) bool { return strings.Contains(raw, "6007") }) {
		t.Fatalf("a foreign link was requested: %v", requests)
	}
}
