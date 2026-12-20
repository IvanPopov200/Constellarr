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

const romanianSRT = "1\n00:00:01,000 --> 00:00:02,000\nSalut.\n"

func titrariFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		query := r.URL.Query()
		switch {
		case r.URL.Path == "/" && !query.Has("page"):
			serveFixture(t, w, "titrari/home.html")
		case r.URL.Path == "/" && query.Get("page") == "cautaresite" && query.Get("z5") == "0133093":
			serveFixture(t, w, "titrari/movie.html")
		case r.URL.Path == "/" && query.Get("page") == "cautaresite" && query.Get("z5") == "7654321" && query.Get("z1") == "5":
			serveFixture(t, w, "titrari/tv2.html")
		case r.URL.Path == "/" && query.Get("page") == "cautaresite" && query.Get("z5") == "7654321":
			serveFixture(t, w, "titrari/tv1.html")
		case r.URL.Path == "/get.php" && query.Get("id") == "101":
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(romanianSRT)}))
		case r.URL.Path == "/get.php" && query.Get("id") == "201":
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E03.srt", data: []byte(romanianSRT)},
				archiveMember{name: "Show.Name.S02E04.720p.WEB-DL-GRP.srt", data: []byte(romanianSRT)}))
		case r.URL.Path == "/get.php" && query.Get("id") == "205":
			w.Write(zipArchive(t, archiveMember{name: "Show Name.srt", data: []byte(romanianSRT)}))
		case r.URL.Path == "/get.php" && query.Get("id") == "207":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html><body>Not found</body></html>"))
		case r.URL.Path == "/get.php" && query.Get("id") == "208":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte("Too many requests. Try again later."))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestTitrari(t *testing.T, requests *[]string) *titrari {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(titrariFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newTitrari(Provider{ID: "titrari", Name: "Titrari.ro", Type: providerTypeTitrari, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func resultIDs(results []Result) []string {
	ids := []string{}
	for _, result := range results {
		ids = append(ids, result.FileID)
	}
	return ids
}

func TestTitrariFindsMoviesByIMDbThroughTheAdvertisedSearchPage(t *testing.T) {
	var requests []string
	provider := newTestTitrari(t, &requests)
	ctx := context.Background()
	video := videoRelease{Details: quality.Parse("Film.2020.1080p.WEB-DL.H264-GRP")}
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"ro", "en"}, Video: video})
	if err != nil {
		t.Fatal(err)
	}
	// Multi-disc subtitles and rows filed under another IMDb ID are left out.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"101", "104"}) {
		t.Fatalf("results = %v", ids)
	}
	first := results[0]
	if first.Language != "ro" || first.MatchedBy != matchID || first.FPS != 23.976 || first.Downloads != 50 || first.Release != "Film.2020.1080p.WEB-DL.H264-GRP" || results[1].Language != "en" {
		t.Fatalf("results = %+v", results)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"ro"}}); err != nil {
		t.Fatal(err)
	}
	// The home page is read once, and the language filter is 1 for Romanian alone and -1 for both.
	if len(requests) != 3 || requests[0] != "/" || !strings.Contains(requests[1], "z8=-1") || !strings.Contains(requests[2], "z8=1") || !strings.Contains(requests[2], "z5=0133093") {
		t.Fatalf("requests = %v", requests)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "", Query: "Film", Languages: []string{"ro"}}); err != nil || len(results) != 0 || len(requests) != 3 {
		t.Fatalf("a movie without an IMDb ID must not be searched: %v %v", results, err)
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestTitrariKeepsTheEpisodeAndItsSeasonArchives(t *testing.T) {
	var requests []string
	provider := newTestTitrari(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, ParentIMDbID: "tt7654321", Season: 2, Episode: 3, Languages: []string{"ro", "en"},
		VideoName: "Show.Name.S02E03.720p.WEB-DL-GRP", Video: videoRelease{Details: quality.Parse("Show.Name.S02E03.720p.WEB-DL-GRP")}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Season 1 and another episode are left out; a second page is read for episodes.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"206:pack", "202", "205:pack", "201:pack"}) {
		t.Fatalf("results = %v", ids)
	}
	if exact := results[1]; exact.MatchedBy != matchID || exact.verifiedOnly || exact.Language != "en" || exact.Release != "Show.Name.S02E03.1080p.WEB.H264-GRP" {
		t.Fatalf("exact episode = %+v", exact)
	}
	if pack := results[0]; pack.MatchedBy != matchTitle || !pack.verifiedOnly || pack.member != "" {
		t.Fatalf("an unverified season archive must stay manual: %+v", pack)
	}

	// The matching pack is on page two, after a 25 FPS pack and an unnamed release.
	requests = requests[:0]
	query.Languages, query.Verify, query.Video.FPS = []string{"ro"}, true, 23.976
	results, err = provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if pack := results[2]; pack.FileID != "201:pack" || pack.MatchedBy != matchID || pack.verifiedOnly || pack.member != "Show.Name.S02E03.srt" || pack.Release != "Show.Name.S02.720p.WEB-DL-GRP" {
		t.Fatalf("verified season archive = %+v", pack)
	}
	if len(requests) != 3 || requests[2] != "/get.php?id=201" {
		t.Fatalf("requests = %v", requests)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt7654321", Languages: []string{"ro"}}); err != nil || len(results) != 0 {
		t.Fatalf("an episode without numbers must not be searched: %v %v", results, err)
	}
}

func TestTitrariDownloadsOnlyByIDAndRefusesUnclearSeasonArchives(t *testing.T) {
	var requests []string
	provider := newTestTitrari(t, &requests)
	ctx := context.Background()
	if downloaded, err := provider.Download(ctx, "201:pack"); err != nil || archiveKind(downloaded.Data) != "zip" {
		t.Fatalf("season archive = %v", err)
	}
	// One unnamed file cannot be told apart from another episode, so a season listing refuses it.
	if _, err := provider.Download(ctx, "205:pack"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unnamed season file = %v", err)
	}
	if _, err := provider.Download(ctx, "205"); err != nil {
		t.Fatalf("a listing for one title keeps its only file: %v", err)
	}
	if _, err := provider.Download(ctx, "207"); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("web page = %v", err)
	}
	if _, err := provider.Download(ctx, "208"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("too many requests = %v", err)
	}
	for _, id := range []string{"", "0", "1/../x", "http://elsewhere.example/get.php?id=1", "201:other"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
}
