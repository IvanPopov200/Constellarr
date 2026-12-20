package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const spanishSRT = "1\n00:00:01,000 --> 00:00:02,000\n¿Qué tal, señor?\n"

func newTestSubtitulamos(t *testing.T, handler http.HandlerFunc) *subtitulamos {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newSubtitulamos(Provider{ID: "subtitulamos", Name: "Subtitulamos.tv", Type: providerTypeSubtitulamos, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func subtitulamosFixtures(t *testing.T, pages *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*pages = append(*pages, r.URL.Path)
		html := func(name string) {
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			serveFixture(t, w, name)
		}
		switch r.URL.Path {
		case "/search/query":
			if r.URL.Query().Get("q") == "Twin" {
				w.Write([]byte(`[{"show_id":1,"show_name":"Twin (2001)"},{"show_id":2,"show_name":"Twin (2005)"}]`))
				return
			}
			serveFixture(t, w, "subtitulamos/query.json")
		case "/shows/71", "/shows/2":
			http.Redirect(w, r, "/episodes/900/show-name-1x01-pilot", http.StatusFound)
		case "/episodes/900/show-name-1x01-pilot":
			html("subtitulamos/season1.html")
		case "/episodes/920/show-name-2x01-start":
			html("subtitulamos/season2.html")
		case "/episodes/922/show-name-2x03-third":
			html("subtitulamos/episode.html")
		case "/subtitles/8001/download":
			w.Header().Set("Content-Type", "text/srt; charset=UTF-8")
			w.Write([]byte(spanishSRT))
		case "/subtitles/8004/download":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!DOCTYPE html><html></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestSubtitulamosWalksToTheEpisodeAndListsFinishedVersions(t *testing.T) {
	var pages []string
	provider := newTestSubtitulamos(t, subtitulamosFixtures(t, &pages))
	ctx := context.Background()
	video := videoRelease{Details: quality.Parse("Show.Name.S02E03.1080p.WEB.H264-GRP")}
	results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"en", "es"}, Video: video})
	if err != nil {
		t.Fatal(err)
	}
	// Unfinished Spanish (Spain) versions and other languages are skipped.
	if len(results) != 2 || results[0].FileID != "8001" || results[0].Language != "en" || results[1].FileID != "8004" || results[1].Language != "es-419" {
		t.Fatalf("results = %+v", results)
	}
	if first := results[0]; first.MatchedBy != matchID || first.verifiedOnly || first.Release != "WEB-GRP" {
		t.Fatalf("result = %+v", first)
	}
	if score, by := scoreResult(LanguagePreference{Code: "en"}, video, results[0]); by != matchRelease || score < defaultCutoffScore {
		t.Fatalf("score = %d %s", score, by)
	}
	if score, by := scoreResult(LanguagePreference{Code: "es"}, video, results[1]); by != matchRelease || score < defaultCutoffScore {
		t.Fatalf("Spanish release %q scored %d by %s", results[1].Release, score, by)
	}
	if want := "/search/query /shows/71 /episodes/900/show-name-1x01-pilot /episodes/920/show-name-2x01-start /episodes/922/show-name-2x03-third"; strings.Join(pages, " ") != want {
		t.Fatalf("pages = %v", pages)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"es-ES"}}); err != nil || len(results) != 0 {
		t.Fatalf("Spain only = %+v, %v", results, err)
	}
	for _, query := range []SearchQuery{
		{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 9, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show Name", Season: 4, Episode: 1, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show", Season: 2, Episode: 3, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Twin", Season: 1, Episode: 1, Languages: []string{"en"}},
		// The year picks the second show, but its page names another show.
		{Type: KindEpisode, Query: "Twin", Year: 2005, Season: 1, Episode: 1, Languages: []string{"en"}},
		{Type: KindMovie, Query: "Show Name", Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"fr"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("%+v = %+v, %v", query, results, err)
		}
	}
	downloaded, err := provider.Download(ctx, "8001")
	if err != nil || string(downloaded.Data) != spanishSRT {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	if _, err := provider.Download(ctx, "8004"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("page download = %v", err)
	}
	for _, id := range []string{"0", "../1", "1/download"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestSubtitulamosRefusesLinksOutsideEpisodePagesAndOtherSites(t *testing.T) {
	ctx := context.Background()
	unsafe := newTestSubtitulamos(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/query":
			w.Write([]byte(`[{"show_id":5,"show_name":"Show Name"}]`))
		case "/shows/5":
			w.Write([]byte(`<div id="show-name"><h1>Show Name</h1></div><div id="season-choices"><a href="//elsewhere.example/episodes/1" class="choice">2</a></div>`))
		}
	})
	if _, err := unsafe.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"en"}}); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("foreign season link = %v", err)
	}
	redirected := newTestSubtitulamos(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/search", http.StatusFound)
	})
	if _, err := redirected.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"en"}}); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("foreign redirect = %v", err)
	}
}
