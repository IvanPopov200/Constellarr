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

func greekSubtitlesFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	slugs := map[string]string{"300001": "Film-2020-1080p-WEB-DL-H264-GRP-", "300002": "2020-Film-720p-BluRay-", "300003": "Film-Sequel-2020-",
		"300009": "Film-2020-removed-", "400001": "Show-Name-S02E03-1080p-WEB-H264-GRP-"}
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.Path)
		id := r.URL.Query().Get("id")
		switch {
		case r.URL.Path == "/search.php" && slices.Contains([]string{"Film 2020", "Film", "The Matrix 1999"}, r.URL.Query().Get("name")):
			serveFixture(t, w, "greeksubtitles/movie.html")
		case r.URL.Path == "/search.php" && r.URL.Query().Get("name") == "Show Name S02E03":
			serveFixture(t, w, "greeksubtitles/tv.html")
		case r.URL.Path == "/search.php":
			w.Write([]byte("<html><body><table></table></body></html>"))
		case r.URL.Path == "/getp.php" && r.Header.Get("Referer") != "http://"+r.Host+"/subtitles/"+slugs[id]+"/"+id+"/":
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/getp.php" && id == "300002":
			w.Header().Set("Location", "http://elsewhere.example/subs/Film.zip")
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/getp.php" && id == "300003":
			w.Header().Set("Location", "/other/Film.zip")
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/getp.php" && id == "300009":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html><body>Not found</body></html>"))
		case r.URL.Path == "/getp.php":
			// The site names the file with spaces and sends it over plain HTTP.
			w.Header().Set("Location", "http://"+r.Host+"/subs/"+slugs[id]+" Greek.srt - "+id+".zip")
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/subs/Film-2020-1080p-WEB-DL-H264-GRP- Greek.srt - 300001.zip":
			w.Header().Set("Content-Type", "application/zip; charset=iso-8859-7")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(greekSRT)}))
		case r.URL.Path == "/subs/Show-Name-S02E03-1080p-WEB-H264-GRP- Greek.srt - 400001.zip":
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E03.1080p.WEB.H264-GRP.srt", data: []byte(greekSRT)}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestGreekSubtitles(t *testing.T, server *httptest.Server) *greekSubtitles {
	t.Helper()
	provider, err := newGreekSubtitles(Provider{ID: "greeksubtitles", Name: "GreekSubtitles", Type: providerTypeGreekSubtitles, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestGreekSubtitlesTrustsOnlyListingsNamingTheExactMovie(t *testing.T) {
	var requests []string
	fastLimiters(t)
	server := httptest.NewServer(greekSubtitlesFixtures(t, &requests))
	defer server.Close()
	provider := newTestGreekSubtitles(t, server)
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"el"}})
	if err != nil {
		t.Fatal(err)
	}
	// Another year, an episode, another language and a link to another host are left out; only the first page is read.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"300001/Film-2020-1080p-WEB-DL-H264-GRP-", "300002/2020-Film-720p-BluRay-", "300003/Film-Sequel-2020-", "300009/Film-2020-removed-"}) || len(requests) != 1 {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	for i, automatic := range []bool{true, false, false, true} {
		if got := results[i]; (got.MatchedBy == matchID) != automatic || got.verifiedOnly == automatic || got.Language != "el" {
			t.Fatalf("result %d = %+v", i, got)
		}
	}
	if got := results[0]; got.Downloads != 569 || got.Release != "Film 2020 1080p WEB DL H264 GRP" || got.SubtitleID != "300001" {
		t.Fatalf("result = %+v", got)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}}); err != nil || !slices.Equal(resultIDs(results), []string{"300004/Film-2020-ENG-"}) {
		t.Fatalf("English = %v, %v", resultIDs(results), err)
	}
	// Without a year nothing is trusted.
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"el"}}); err != nil || len(results) != 5 ||
		slices.ContainsFunc(results, func(r Result) bool { return r.MatchedBy == matchID || !r.verifiedOnly }) {
		t.Fatalf("no year = %+v, %v", results, err)
	}
	requests = nil
	downloaded, err := provider.Download(ctx, results[0].FileID)
	if err != nil || archiveKind(downloaded.Data) != "zip" || downloaded.FileName != "Film-2020-1080p-WEB-DL-H264-GRP- Greek.srt - 300001.zip" || len(requests) != 2 {
		t.Fatalf("download = %+v, %v, %v", downloaded.FileName, err, requests)
	}
	for _, id := range []string{"300002/2020-Film-720p-BluRay-", "300003/Film-Sequel-2020-"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrUnsafe) {
			t.Fatalf("redirect %s = %v", id, err)
		}
	}
	if _, err := provider.Download(ctx, "300009/Film-2020-removed-"); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("web page = %v", err)
	}
	for _, id := range []string{"300001", "http://www.greeksubtitles.info/getp.php?id=300001", "300001/../x", "0/x", "300001/.x", ""} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestGreekSubtitlesKeepsOnlyTheSingleWantedEpisode(t *testing.T) {
	var requests []string
	fastLimiters(t)
	server := httptest.NewServer(greekSubtitlesFixtures(t, &requests))
	defer server.Close()
	provider := newTestGreekSubtitles(t, server)
	query := SearchQuery{Type: KindEpisode, Query: "Show Name", Year: 2010, Season: 2, Episode: 3, Languages: []string{"el"},
		Video: videoRelease{Details: quality.Parse("Show.Name.S02E03.1080p.WEB.H264-GRP")}}
	results, err := provider.Search(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	// Another episode, a double episode and a season are left out; a listing that does not start with the title stays manual.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"400001/Show-Name-S02E03-1080p-WEB-H264-GRP-", "400002/Show-Name-2010-S02E03-720p-HDTV-", "400004/The-Show-Name-S02E03-"}) ||
		results[0].MatchedBy != matchID || results[1].MatchedBy != matchID || results[2].MatchedBy != matchTitle || !results[2].verifiedOnly {
		t.Fatalf("results = %+v", results)
	}
	query.Year = 2011
	if results, err := provider.Search(context.Background(), query); err != nil || len(results) != 3 || results[1].MatchedBy != matchTitle {
		t.Fatalf("another year = %+v, %v", results, err)
	}
}

func TestGreekSubtitlesFollowsOnlyItsOwnFileFolderOverHTTPS(t *testing.T) {
	var requests []string
	fastLimiters(t)
	handler := greekSubtitlesFixtures(t, &requests)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The fixture checks a plain HTTP referrer and redirects to plain HTTP, as the site does.
		r.Header.Set("Referer", strings.Replace(r.Header.Get("Referer"), "https://", "http://", 1))
		handler(w, r)
	}))
	defer server.Close()
	provider := newTestGreekSubtitles(t, server)
	if downloaded, err := provider.Download(context.Background(), "400001/Show-Name-S02E03-1080p-WEB-H264-GRP-"); err != nil || archiveKind(downloaded.Data) != "zip" {
		t.Fatalf("download = %v, %v", err, requests)
	}
	official, err := newGreekSubtitles(Provider{ID: "greeksubtitles", Type: providerTypeGreekSubtitles}, nil)
	if err != nil || official.api.endpoint != greekSubtitlesEndpoint || official.files.endpoint != greekSubtitlesFiles || official.details != greekSubtitlesDetails {
		t.Fatalf("official = %+v, %v", official, err)
	}
}
