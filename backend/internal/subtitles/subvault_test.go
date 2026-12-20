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

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const testVaultShow = "1WLU6zJky4nlJQa5oojv5R"

func newTestSubvault(t *testing.T, handler http.HandlerFunc) *subvault {
	t.Helper()
	fastLimiters(t)
	subvaultShows.Lock()
	clear(subvaultShows.items)
	subvaultShows.Unlock()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newSubvault(Provider{ID: "subvault", Name: "Subvault", Type: providerTypeSubvault, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubvaultSearchesEpisodesAndDownloads(t *testing.T) {
	var requests []string
	provider := newTestSubvault(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" || r.URL.RawQuery != "" {
			t.Errorf("Subvault requests carry no credentials or query: %s %v", r.URL, r.Header)
		}
		switch r.URL.Path {
		case "/shows/search/Breaking Bad":
			serveFixture(t, w, "subvault/shows.json")
		case "/media/" + testVaultShow + "/details":
			serveFixture(t, w, "subvault/details.json")
		case "/subtitles/get/" + testVaultShow + "/1/1/en":
			serveFixture(t, w, "subvault/episode.json")
		case "/subtitles/get/" + testVaultShow + "/1/1/pt-BR":
			w.WriteHeader(http.StatusLocked)
		case "/subtitles/download/5p45mvzz1jBNntcbV3ghQX":
			w.Header().Set("Content-Type", "text/srt")
			w.Header().Set("Content-Disposition", `attachment; filename=Breaking.Bad.S01E01.Bluray-CtrlHD.en.srt`)
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusTeapot)
		}
	})
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, Query: "Breaking Bad", Year: 2008, Season: 1, Episode: 1, Languages: []string{"en", "pt_BR", "en"}}

	results, err := provider.Search(ctx, query)
	if err != nil || len(results) != 4 {
		t.Fatalf("search = %+v, %v", results, err)
	}
	if got := results[0]; got.FileID != "5p45mvzz1jBNntcbV3ghQX" || got.Language != "en" || got.Release != "Bluray-CtrlHD" || got.Format != "srt" || got.Downloads != 511 || got.HI || got.MatchedBy != matchID || got.verifiedOnly {
		t.Fatalf("first result = %+v", got)
	}
	if !results[1].HI || results[2].Release != "Show.S01.1080p.AMZN.WEB-DL-NTb" || results[2].MatchedBy != matchID || results[2].Format != "" {
		t.Fatalf("hearing-impaired or pack entry lost: %+v %+v", results[1], results[2])
	}
	if pack := results[3]; pack.FileID != "sp_1sjq1qTCYkdFPd0IMjEwII_ep_1" || pack.MatchedBy != matchTitle || !pack.verifiedOnly {
		t.Fatalf("an uncatalogued pack only may hold the episode: %+v", pack)
	}
	want := "/shows/search/Breaking Bad /media/" + testVaultShow + "/details /subtitles/get/" + testVaultShow + "/1/1/en /subtitles/get/" + testVaultShow + "/1/1/pt-BR"
	if strings.Join(requests, " ") != want {
		t.Fatalf("requests = %v", requests)
	}

	// A strong show match lets a release agreement download unattended, and a frame-rate-free result keeps the cutoff scoring.
	video := videoRelease{Details: quality.Parse("Breaking.Bad.S01E01.720p.BluRay.x264-CtrlHD")}
	score, matchedBy := scoreResult(LanguagePreference{Code: "en"}, video, results[0])
	if other, _ := scoreResult(LanguagePreference{Code: "en"}, video, results[1]); matchedBy != matchRelease || score <= other {
		t.Fatalf("release score = %d %s against %d", score, matchedBy, other)
	}

	requests = nil
	if again, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Breaking Bad", Year: 2008, Season: 1, Episode: 1, Languages: []string{"en"}}); err != nil || len(again) != 4 || len(requests) != 1 {
		t.Fatalf("a remembered show must cost one request: %d results, %v, %v", len(again), err, requests)
	}
	requests = nil
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Breaking Bad", Year: 2008, Season: 1, Episode: 1, Languages: []string{"pt-BR"}}); err != nil || len(results) != 0 || len(requests) != 1 {
		t.Fatalf("unsupported language must leave translation available: %+v, %v, %v", results, err, requests)
	}
	for _, skipped := range []SearchQuery{
		{Type: KindEpisode, Query: "24", Season: 1, Episode: 1, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "暗夜", Season: 1, Episode: 1, Languages: []string{"en"}},
		{Type: KindMovie, IMDbID: "tt0133093", Query: "Breaking Bad", Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Breaking Bad", Season: 1, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Breaking Bad", Season: 1, Episode: 1, Languages: []string{"not a language"}},
	} {
		requests = nil
		if results, err := provider.Search(ctx, skipped); err != nil || len(results) != 0 || len(requests) != 0 {
			t.Fatalf("%+v = %+v, %v, %v", skipped, results, err, requests)
		}
	}

	requests = nil
	downloaded, err := provider.Download(ctx, "5p45mvzz1jBNntcbV3ghQX")
	if err != nil || downloaded.FileName != "Breaking.Bad.S01E01.Bluray-CtrlHD.en.srt" || len(requests) != 1 {
		t.Fatalf("download = %+v, %v, %v", downloaded, err, requests)
	}
	prepared, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 1, Episode: 1, Path: "Breaking.Bad.S01E01.mkv"}, DownloadRequest{Language: "en"})
	if err != nil || prepared.Format != FormatSRT {
		t.Fatalf("prepared = %+v, %v", prepared, err)
	}
	for _, id := range []string{"", "../1", "sp_2u3nJgYZknSZaUBw1bTEtf", "a/b", "https://elsewhere.example/steal", "5p45mvzz1jBNntcbV3ghQX?x=1", strings.Repeat("a", 23)} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q must be refused before any request: %v", id, err)
		}
	}
}

func TestSubvaultMatchesShowsByTitleAndYearOnly(t *testing.T) {
	var requests []string
	provider := newTestSubvault(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		year := map[string]string{"4Ji4yKadiaezvJnR8TjiVu": "2001", "7TIZ5wQ6pS29k7FcS3xSTG": "2005", "032V1Wz1y0ZEhvBcMC5cgx": "2024", testVaultShow: "2008"}
		switch path := r.URL.Path; {
		case path == "/shows/search/The Office", path == "/shows/search/The Office (US)":
			serveFixture(t, w, "subvault/shows_office.json")
		case path == "/shows/search/Breaking Bad":
			serveFixture(t, w, "subvault/shows.json")
		case path == "/shows/search/Nothing Here":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`"Couldn't find show: Nothing Here"`))
		case strings.HasPrefix(path, "/media/"):
			w.Write([]byte(`{"media":{},"details":{"releaseYear":` + year[strings.Split(path, "/")[2]] + `}}`))
		case strings.HasPrefix(path, "/subtitles/get/"):
			data, err := os.ReadFile("testdata/subvault/episode.json")
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(strings.Replace(string(data), `"season":1`, `"season":`+strings.Split(path, "/")[4], 1)))
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	ctx := context.Background()
	search := func(title string, year, season int) []Result {
		t.Helper()
		requests = nil
		results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: title, Year: year, Season: season, Episode: 1, Languages: []string{"en"}})
		if err != nil {
			t.Fatalf("%s %d: %v", title, year, err)
		}
		return results
	}

	if results := search("The Office", 2005, 1); len(results) == 0 || results[0].MatchedBy != matchID || requests[len(requests)-1] != "/subtitles/get/7TIZ5wQ6pS29k7FcS3xSTG/1/1/en" {
		t.Fatalf("the year must pick the US show: %+v %v", results, requests)
	}
	if results := search("The Office (US)", 2005, 1); len(results) == 0 || results[0].MatchedBy != matchID || requests[len(requests)-1] != "/subtitles/get/7TIZ5wQ6pS29k7FcS3xSTG/1/1/en" {
		t.Fatalf("a catalog title with the same qualifier must match: %+v %v", results, requests)
	}
	if results := search("The Office", 2001, 7); len(results) == 0 || results[0].MatchedBy != matchID || strings.Join(requests, " ") != "/shows/search/The Office /media/7TIZ5wQ6pS29k7FcS3xSTG/details /subtitles/get/477451w4WgyL0ioaHydKyJ/7/1/en" {
		t.Fatalf("a year qualifier needs no details: %+v %v", results, requests)
	}
	if results := search("The Office", 0, 1); len(results) != 0 || len(requests) != 1 {
		t.Fatalf("qualified shows without a year are ambiguous: %+v %v", results, requests)
	}
	if results := search("The Office", 2010, 1); len(results) != 0 {
		t.Fatalf("no show from that year: %+v", results)
	}
	if results := search("Breaking Bad", 0, 1); len(results) == 0 || results[0].MatchedBy != matchTitle || !results[0].verifiedOnly {
		t.Fatalf("a lone title without a year stays a manual match: %+v", results)
	}
	if results := search("Breaking Bad", 1990, 1); len(results) != 0 || strings.Contains(strings.Join(requests, " "), "/subtitles/") {
		t.Fatalf("a series year that disagrees finds nothing: %+v %v", results, requests)
	}
	if results := search("Breaking Bad", 2008, 6); len(results) != 0 || len(requests) != 1 {
		t.Fatalf("a missing season finds nothing: %+v %v", results, requests)
	}
	if results := search("Nothing Here", 2008, 1); len(results) != 0 {
		t.Fatalf("an unknown show finds nothing: %+v", results)
	}
}

func TestSubvaultMapsFailures(t *testing.T) {
	status, challenge := http.StatusTooManyRequests, false
	provider := newTestSubvault(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/application/info" && status == http.StatusOK {
			w.Write([]byte(`{"applicationVersion":"6.3.0"}`))
			return
		}
		if challenge {
			w.Header().Set("Cf-Mitigated", "challenge")
		}
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "30")
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"error":"Download limit reached"}`))
	})
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, Query: "Breaking Bad", Season: 1, Episode: 1, Languages: []string{"en"}}

	_, err := provider.Search(ctx, query)
	var limit *limitError
	if !errors.Is(err, ErrRateLimited) || !errors.As(err, &limit) || limit.wait != 30*time.Second {
		t.Fatalf("rate limit = %v", err)
	}
	if _, err := provider.Download(ctx, "5p45mvzz1jBNntcbV3ghQX"); !errors.Is(err, ErrRateLimited) || !strings.Contains(err.Error(), "Download limit reached") {
		t.Fatalf("download limit = %v", err)
	}
	status, challenge = http.StatusForbidden, true
	if _, err := provider.Test(ctx); err == nil || !strings.Contains(err.Error(), "browser challenge") || errors.Is(err, ErrNotConfigured) {
		t.Fatalf("challenge = %v", err)
	}
	challenge = false
	if _, err := provider.Search(ctx, query); err == nil || strings.Contains(err.Error(), "API key") || errors.Is(err, ErrNotConfigured) {
		t.Fatalf("forbidden = %v", err)
	}
	status = http.StatusNotFound
	if _, err := provider.Test(ctx); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("missing API endpoint = %v", err)
	}
	if _, err := provider.Download(ctx, "5p45mvzz1jBNntcbV3ghQX"); err == nil || !strings.Contains(err.Error(), "no longer has this subtitle") {
		t.Fatalf("removed subtitle = %v", err)
	}
	status = http.StatusBadGateway
	if _, err := provider.Search(ctx, query); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("server error = %v", err)
	}
	status = http.StatusOK
	if message, err := provider.Test(ctx); err != nil || message != "Subvault API 6.3.0 reachable; no account needed" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

// Opt-in: set TEST_SUBVAULT=1 to check the live contract; it spends a few requests and one download.
func TestSubvaultRealService(t *testing.T) {
	if os.Getenv("TEST_SUBVAULT") != "1" {
		t.Skip("set TEST_SUBVAULT=1 to run this test against Subvault")
	}
	provider, err := newSubvault(Provider{ID: "subvault", Name: "Subvault", Type: providerTypeSubvault}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if message, err := provider.Test(ctx); err != nil {
		t.Fatalf("test: %v", err)
	} else {
		t.Log(message)
	}
	results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Breaking Bad", Year: 2008, Season: 1, Episode: 1, Languages: []string{"en"}})
	if err != nil || len(results) == 0 || results[0].MatchedBy != matchID {
		t.Fatalf("search = %+v, %v", results, err)
	}
	downloaded, err := provider.Download(ctx, results[0].FileID)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if _, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 1, Episode: 1, Path: "Breaking.Bad.S01E01.mkv"}, DownloadRequest{Language: "en"}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
}
