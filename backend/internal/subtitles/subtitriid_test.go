package subtitles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// subtitriIDPages are synthetic title pages: header, year, IMDb link and download link.
var subtitriIDPages = map[string][4]string{
	"/load/subtitri_2020_gada/film_2020/5-1-0-101":      {"Filma / Film", "2020", "http://www.imdb.com/title/tt0133093/", "/load/0-0-0-101-20"},
	"/load/subtitri_2020_gada/film_2020_cits/5-1-0-102": {"Film", "2020", "http://www.imdb.com/title/tt9999999/", "/load/0-0-0-102-20"},
	"/load/subtitri_2020_gada/film_2020_bez/5-1-0-103":  {"Film", "2020", "", "/load/0-0-0-999-20"},
	"/load/subtitri_2020_gada/film_2020_vel/5-1-0-104":  {"Film", "2020", "", "/load/0-0-0-104-20"},
}

func subtitriIDFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		// The site sets its cookie through a redirect to the same address before it answers.
		if _, err := r.Cookie("uid"); err != nil {
			http.SetCookie(w, &http.Cookie{Name: "uid", Value: "1", Path: "/"})
			query := r.URL.Query()
			query.Set("_ck", "1")
			http.Redirect(w, r, r.URL.Path+"?"+query.Encode(), http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		page, ok := subtitriIDPages[r.URL.Path]
		switch {
		case r.URL.Path == "/search/" && (r.URL.Query().Get("q") == "Film" || r.URL.Query().Get("q") == "The Matrix"):
			serveFixture(t, w, "subtitriid/search.html")
		case r.URL.Path == "/search/":
			w.Write([]byte(`<html><body>Nekas netika atrasts</body></html>`))
		case ok:
			imdb := ""
			if page[2] != "" {
				imdb = `<a href="` + page[2] + `" target="_blank">IMDB</a>`
			}
			fmt.Fprintf(w, `<html><body><h1 class="main-header"><kbd> %s </kbd></h1><ul><li><span id="film-page-year"><span>%s</span></span></li>
<li><span id="actors-page">%s</span></li></ul><a class="hvr hvr-sweep-to-right" href="%s">Lejuplādēt</a></body></html>`, page[0], page[1], imdb, page[3])
		case r.URL.Path == "/load/0-0-0-101-20":
			if r.Header.Get("Referer") != "http://"+r.Host+"/load/subtitri_2020_gada/film_2020/5-1-0-101" {
				w.Write([]byte("<html><body>Nav atļauts</body></html>"))
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(latvianSRT)}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestSubtitriID(t *testing.T, endpoint string, client *http.Client) *subtitriID {
	t.Helper()
	provider, err := newSubtitriID(Provider{ID: "subtitriid", Name: "subtitri.id.lv", Type: providerTypeSubtitriID, Settings: map[string]string{"endpoint": endpoint}}, client)
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubtitriIDFindsMoviesThroughTitlePagesAndVerifiesArchives(t *testing.T) {
	var requests []string
	fastLimiters(t)
	server := httptest.NewServer(subtitriIDFixtures(t, &requests))
	defer server.Close()
	provider := newTestSubtitriID(t, server.URL, server.Client())
	ctx := context.Background()
	entry := "subtitri_2020_gada/film_2020/5-1-0-101"
	query := latvianMovieQuery("Film.2020.1080p.WEB-DL.H264-GRP")
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Entries with another title or on another host are never opened, and only three named pages are read. Another
	// IMDb ID, or a download link for another entry, is left out.
	pages := []string{"/load/" + entry, "/load/subtitri_2020_gada/film_2020_cits/5-1-0-102", "/load/subtitri_2020_gada/film_2020_bez/5-1-0-103"}
	if ids := resultIDs(results); !slices.Equal(ids, []string{entry}) || !slices.Equal(requests, append([]string{"/search/?q=Film", "/search/?_ck=1&q=Film"}, pages...)) {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if got := results[0]; got.SubtitleID != "101" || got.Language != "lv" || got.Release != "Film (2020)" || got.MatchedBy != matchTitle || !got.verifiedOnly {
		t.Fatalf("result = %+v", got)
	}
	before := len(requests)
	query.Verify = true
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	want := slices.Concat([]string{"/search/?q=Film"}, pages, []string{"/load/0-0-0-101-20"})
	if got := results[0]; got.member != "Film.2020.1080p.WEB-DL.H264-GRP.srt" || got.MatchedBy != matchID || got.verifiedOnly || !slices.Equal(requests[before:], want) {
		t.Fatalf("verified = %+v, requests = %v", got, requests)
	}
	// A queued download in a fresh session reads the page again for its cookie and link, then sends it as Referer.
	recentDownloads = &downloadCache{}
	before = len(requests)
	if downloaded, err := newTestSubtitriID(t, server.URL, server.Client()).Download(ctx, entry); err != nil || archiveKind(downloaded.Data) != "zip" ||
		!slices.Equal(requests[before:], []string{"/load/" + entry, "/load/" + entry + "?_ck=1", "/load/0-0-0-101-20"}) {
		t.Fatalf("fresh download = %v, %v", err, requests[before:])
	}
	// Without the wanted IMDb ID, two differently identified movies of the same name stay manual.
	query.IMDbID = ""
	before = len(requests)
	if results, err = provider.Search(ctx, query); err != nil || len(results) != 2 || slices.Contains(requests[before:], "/load/0-0-0-101-20") || results[0].member != "" {
		t.Fatalf("ambiguous = %+v, %v, %v", results, err, requests[before:])
	}
	if _, err := provider.Download(ctx, "subtitri_2020_gada/film_2020_bez/5-1-0-103"); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("mismatched link = %v", err)
	}
	for _, id := range []string{"", "../5-1-0-101", "a/b/c/5-1-0-101", "5-1-0-0", "/load/5-1-0-101", "film/5-1-0-101?x=1", strings.Repeat("a", 120) + "/5-1-0-101"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	before = len(requests)
	for _, query := range []SearchQuery{{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}}, {Type: KindEpisode, Query: "Film", Season: 1, Episode: 1, Languages: []string{"lv"}}} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 || len(requests) != before {
			t.Fatalf("search %+v = %v, %v", query, results, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}
