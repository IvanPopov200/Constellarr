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

const latvianSRT = "1\n00:00:01,000 --> 00:00:02,000\nSveiki.\n"

func nekurFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		if r.Header.Get("Referer") != "http://"+r.Host+"/" {
			t.Errorf("referer = %q", r.Header.Get("Referer"))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/filmu-subtitri/f/", "/filmu-subtitri/t/":
			serveFixture(t, w, "nekur/f.html")
		case "/filmu-subtitri/0/":
			w.Write([]byte(`<table><tbody><tr><td class="title"><a href="/filmu-subtitri/download/` + strings.Repeat("9", 32) + `">1917 <span class="year">(2019)</span></a></td></tr></tbody></table>`))
		case "/filmu-subtitri/download/" + strings.Repeat("a", 32):
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", "filename=film.zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.srt", data: []byte(latvianSRT)}))
		case "/filmu-subtitri/download/" + strings.Repeat("b", 32):
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.720p.HDTV.x264-OTHER.srt", data: []byte(testSRT)},
				archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(latvianSRT)}))
		case "/filmu-subtitri/download/" + strings.Repeat("f", 32):
			w.Write([]byte("<html><body>Nav atrasts</body></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestNekur(t *testing.T, requests *[]string) *nekur {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(nekurFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newNekur(Provider{ID: "nekur", Name: "Nekur", Type: providerTypeNekur, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func latvianMovieQuery(video string) SearchQuery {
	return SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"lv"}, VideoName: video, Video: videoRelease{Details: quality.Parse(video)}}
}

func TestNekurFindsMoviesInTheLetterListAndVerifiesArchives(t *testing.T) {
	var requests []string
	provider := newTestNekur(t, &requests)
	ctx := context.Background()
	query := latvianMovieQuery("Film.2020.1080p.WEB-DL.H264-GRP")
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Another IMDb ID, title or year and links off the site or outside the download route are left out; the
	// unlinked listing and the original title need the exact year. Nothing is automatic from the listing alone.
	a, b, f := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("f", 32)
	if ids := resultIDs(results); !slices.Equal(ids, []string{a, b, f}) || !slices.Equal(requests, []string{"/filmu-subtitri/f/"}) {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if got := results[0]; got.Language != "lv" || got.FPS != 23.976 || got.Release != "Film (2020)" || got.MatchedBy != matchTitle || !got.verifiedOnly {
		t.Fatalf("result = %+v", got)
	}
	// An unattended search reads at most two archives and pins the file named for the movie with the video's release.
	query.Verify = true
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	got := results[1]
	if got.member != "Film.2020.1080p.WEB-DL.H264-GRP.srt" || got.MatchedBy != matchID || got.verifiedOnly || results[0].MatchedBy != matchTitle ||
		!slices.Equal(requests[2:], []string{"/filmu-subtitri/download/" + a, "/filmu-subtitri/download/" + b}) {
		t.Fatalf("verified = %+v, requests = %v", results, requests)
	}
	if downloaded, err := provider.Download(ctx, b); err != nil || archiveKind(downloaded.Data) != "zip" || len(requests) != 4 {
		t.Fatalf("queued download = %v, %v", err, requests)
	}
	// A blocked file is skipped, and the remaining archives name no release.
	query.blocked = map[string]bool{"nekur/" + b: true}
	if results, err = provider.Search(ctx, query); err != nil || slices.ContainsFunc(results, func(r Result) bool { return !r.verifiedOnly }) {
		t.Fatalf("blocked = %+v, %v", results, err)
	}
	// Without the wanted IMDb ID, two differently identified movies of the same name stay manual.
	query.IMDbID, query.blocked = "", nil
	before := len(requests)
	if results, err = provider.Search(ctx, query); err != nil || len(results) != 4 || len(requests) != before+1 || slices.ContainsFunc(results, func(r Result) bool { return !r.verifiedOnly }) {
		t.Fatalf("ambiguous = %+v, %v, %v", results, err, requests[before:])
	}
	query = latvianMovieQuery("")
	query.Query, query.Year, query.IMDbID = "1917", 2019, ""
	if results, err := provider.Search(ctx, query); err != nil || len(results) != 1 || requests[len(requests)-1] != "/filmu-subtitri/0/" {
		t.Fatalf("digit list = %v, %v, %v", results, err, requests)
	}
	before = len(requests)
	for _, query := range []SearchQuery{
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Film", Season: 1, Episode: 1, Languages: []string{"lv"}},
		{Type: KindMovie, Query: "Ēnas", Year: 2020, Languages: []string{"lv"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 || len(requests) != before {
			t.Fatalf("search %+v = %v, %v, %v", query, results, err, requests)
		}
	}
	if _, err := provider.Download(ctx, f); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("removed file = %v", err)
	}
	for _, id := range []string{"", "../" + a, strings.ToUpper(a), a + "a", "/filmu-subtitri/download/" + a} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestNekurLetterFollowsTheSiteDirectories(t *testing.T) {
	for title, want := range map[string]string{"The Matrix": "t", "'71": "0", "(500) Days of Summer": "0", "Ēnas": "", "": ""} {
		if got := nekurLetter(title); got != want {
			t.Errorf("nekurLetter(%q) = %q, want %q", title, got, want)
		}
	}
}
