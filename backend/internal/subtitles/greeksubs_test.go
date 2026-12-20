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

const greekSRT = "1\n00:00:01,000 --> 00:00:02,000\nΓεια σου.\n"

func greekSubsFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	pages := map[string]string{"tt0133093": "movie.html", "tt7654321": "series.html", "tt7000203": "episode.html"}
	files := map[string]string{"Ab12c-5f0000000001": "tt0133093", "Ab12c-5f0000000004": "tt0133093", "Cd34e-5f0000000001": "tt7000203"}
	codes := map[string]string{"tt0133093": "Code123", "tt7000203": "Code789"}
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.Path)
		if imdb, ok := strings.CutPrefix(r.URL.Path, "/en/view/"); ok && pages[imdb] != "" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "s-" + imdb, Path: "/"})
			serveFixture(t, w, "greeksubs/"+pages[imdb])
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/dll/"), "/")
		if len(parts) != 3 || !strings.HasPrefix(r.URL.Path, "/dll/") || parts[1] != "0" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		page := files[parts[0]]
		cookie, err := r.Cookie("session")
		referer := "/en/view/" + page
		if r.Method == http.MethodPost {
			referer = r.URL.Path
		}
		// A stale code or a request without the page's session is sent back to the page, as the site does.
		if page == "" || parts[2] != codes[page] || err != nil || cookie.Value != "s-"+page || r.Referer() != "http://"+r.Host+referer {
			http.Redirect(w, r, "/en/view/"+page, http.StatusFound)
			return
		}
		if page == "tt7000203" {
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "text/html")
				w.Write([]byte(`<html><form method="post"><input name="langcode" value="el"><input name="uid" value="12"><input name="output" value="srt"><input name="dll" value="ticket"></form></html>`))
				return
			}
			if r.Method != http.MethodPost || r.PostFormValue("langcode") != "el" || r.PostFormValue("uid") != "12" || r.PostFormValue("output") != "srt" || r.PostFormValue("dll") != "ticket" {
				t.Error("wrong download form")
			}
		}
		if parts[0] == "Ab12c-5f0000000004" {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL.H264-GRP.srt"`)
		w.Write([]byte(greekSRT))
	}
}

func newTestGreekSubs(t *testing.T, requests *[]string) *greekSubs {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(greekSubsFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newGreekSubs(Provider{ID: "greeksubs", Name: "GreekSubs", Type: providerTypeGreekSubs, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestGreekSubsListsAMoviePageAndDownloadsWithAFreshCode(t *testing.T) {
	var requests []string
	provider := newTestGreekSubs(t, &requests)
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"el", "en"}})
	if err != nil {
		t.Fatal(err)
	}
	// English, episode and malformed rows are left out.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"tt0133093/Ab12c-5f0000000001", "tt0133093/Ab12c-5f0000000004"}) {
		t.Fatalf("results = %v", ids)
	}
	if got := results[0]; got.Language != "el" || got.MatchedBy != matchID || got.Downloads != 7730 || got.Release != "Film.2020.1080p.WEB-DL.H264-GRP" || strings.Contains(got.FileID, "Code") {
		t.Fatalf("result = %+v", got)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}}); err != nil || len(results) != 0 || len(requests) != 1 {
		t.Fatalf("an English search must not reach the site: %v %v %v", results, err, requests)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000001", Languages: []string{"el"}}); err != nil || len(results) != 0 {
		t.Fatalf("missing title = %v, %v", results, err)
	}
	requests = nil
	downloaded, err := provider.Download(ctx, results[0].FileID)
	if err != nil || string(downloaded.Data) != greekSRT || downloaded.FileName != "Film.2020.1080p.WEB-DL.H264-GRP.srt" || !slices.Equal(requests, []string{"/en/view/tt0133093", "/dll/Ab12c-5f0000000001/0/Code123"}) {
		t.Fatalf("download = %+v, %v, %v", downloaded, err, requests)
	}
	// A broken transfer never quotes the one-use code.
	if _, err := provider.Download(ctx, "tt0133093/Ab12c-5f0000000004"); err == nil || strings.Contains(err.Error(), "Code123") {
		t.Fatalf("broken transfer = %v", err)
	}
	if _, err := provider.Download(ctx, "tt0133093/Ab12c-5f0000000009"); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("unlisted subtitle = %v", err)
	}
	for _, id := range []string{"Ab12c-5f0000000001", "tt0133093/../x", "tt0133093/Ab12c-5f0000000001/Code123", "https://elsewhere.example/dll/x", ""} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestGreekSubsFindsOnlyTheExactEpisodePage(t *testing.T) {
	var requests []string
	provider := newTestGreekSubs(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, ParentIMDbID: "tt7654321", Season: 2, Episode: 3, Languages: []string{"el"},
		VideoName: "Show.Name.S02E03.1080p.WEB.H264-GRP", Video: videoRelease{Details: quality.Parse("Show.Name.S02E03.1080p.WEB.H264-GRP")}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// The season pack and the link to another host are ignored; the row for another episode is left out.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"tt7000203/Cd34e-5f0000000001"}) || results[0].MatchedBy != matchID || !slices.Equal(requests, []string{"/en/view/tt7654321", "/en/view/tt7000203"}) {
		t.Fatalf("results = %+v, requests = %v", results, requests)
	}
	if downloaded, err := provider.Download(ctx, results[0].FileID); err != nil || string(downloaded.Data) != greekSRT {
		t.Fatalf("download = %v", err)
	}
	// Episode 4's page does not exist and episode 1 is not linked, so neither is searched further.
	for _, episode := range []int{4, 1} {
		query.Episode = episode
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("episode %d = %v, %v", episode, results, err)
		}
	}
}
