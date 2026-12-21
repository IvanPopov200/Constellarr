package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

// subtitleCatSearch is an invented results table in the shape of the site's search page; each row is a link and a note.
func subtitleCatSearch(rows ...[2]string) string {
	body := ""
	for _, row := range rows {
		body += `<tr><td><a href="` + row[0] + `">` + strings.TrimSuffix(row[0][strings.LastIndex(row[0], "/")+1:], ".html") + `</a> ` + row[1] +
			`</td><td>90 KB</td><td>7 downloads</td></tr>`
	}
	return `<html><body><table class="table sub-table"><thead><tr><th>Name</th></tr></thead><tbody>` + body + `</tbody></table></body></html>`
}

// subtitleCatPageHTML lists download links as language code and href pairs.
func subtitleCatPageHTML(links ...[2]string) string {
	body := ""
	for _, link := range links {
		body += `<div class="sub-single"><span>` + link[0] + `</span><a id="download_` + link[0] + `" href="` + link[1] + `">Download</a></div>`
	}
	return `<html><body>` + body + `</body></html>`
}

func subtitleCatFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	english := "(translated from English)"
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		write := func(body string) { w.Write([]byte(body)) }
		if strings.HasSuffix(r.URL.Path, ".srt") {
			if strings.Contains(r.URL.Path, "Broken") {
				write("<html><body>Not here</body></html>")
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			write(testSRT)
			return
		}
		switch r.URL.Path {
		case "/index.php":
			switch r.URL.Query().Get("search") {
			case "Film 2020":
				write(subtitleCatSearch(
					[2]string{"subs/12/Film.1984.DVDRip.html", english},
					[2]string{"subs/13/Other.Movie.2020.WEB.html", english},
					[2]string{"https://elsewhere.example/subs/17/Film.2020.WEB.html", english},
					[2]string{"subs/../admin.html", english},
					[2]string{"subs/15/Film.2020.WEB.html", "(translated from Spanish)"},
					[2]string{"subs/16/Film.2020.HDTV.html", ""},
					[2]string{"subs/10/Film.2020.1080p.WEB-DL.H264-GRP.html", english},
					[2]string{"subs/11/Film.2020.720p.BluRay.x264-OTHER.html", "(translated from French)"},
					[2]string{"subs/14/Film.2020.Directors.Cut.1080p.WEB.html", english},
					[2]string{"subs/20/Film.2020.x264-FILL.html", english},
					[2]string{"subs/21/Film.2020.x264-LIMIT.html", "(translated from French)"},
					[2]string{"subs/22/Film.2020.x264-LATE.html", english}))
			case "Show Name S02E03":
				write(subtitleCatSearch(
					[2]string{"subs/31/Show.Name.S02E04.WEB.html", english},
					[2]string{"subs/32/Other.Show.S02E03.WEB.html", english},
					[2]string{"subs/30/Show.Name.S02.Complete.WEB.html", english},
					[2]string{"subs/35/Show.Name.S02E03.HDTV.html", ""},
					[2]string{"subs/34/Show.Name.S02E03.720p.HDTV.x264-OTHER.html", "(translated from Spanish)"},
					[2]string{"subs/30/Show.Name.S02E03.1080p.WEB.H264-GRP.html", english}))
			case "The Matrix 1999":
				write(subtitleCatSearch(
					[2]string{"subs/1/The.Matrix.1999.WEB.html", "(translated from Hebrew)"},
					[2]string{"subs/2/The.Matrix.Reloaded.2003.WEB.html", "(translated from Hebrew)"},
					[2]string{"subs/3/The.Matrix.1999." + strings.Repeat("א", 60) + ".html", "(translated from Hebrew)"}))
			case "Limited 2020":
				w.WriteHeader(http.StatusTooManyRequests)
			default:
				write(subtitleCatSearch())
			}
		case "/subs/1/The.Matrix.1999.WEB.html":
			write(subtitleCatPageHTML([2]string{"iw", "/subs/7/The.Matrix.1999.WEB-iw.srt"}))
		case "/subs/21/Film.2020.x264-LIMIT.html":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/subs/41/Film.2020.WEB.html":
			http.Redirect(w, r, "https://elsewhere.example/subs/41/Film.2020.WEB.html", http.StatusFound)
		case "/subs/40/Film.2020.WEB.html":
			write(subtitleCatPageHTML([2]string{"en", "https://elsewhere.example/subs/77/Film.2020.WEB-en.srt"}, [2]string{"fr", "/subs/78/Other.Name-fr.srt"},
				[2]string{"de", "/subs/78/Film.2020.WEB-de.srt?x=1"}))
		default:
			page := subtitleCatPage.FindStringSubmatch(r.URL.Path)
			if page == nil || slices.Contains([]string{"20", "22"}, page[1]) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			// Each file sits in another numeric folder than its page, as on the live site.
			links := [][2]string{}
			for i, code := range []string{"en", "es", "fr", "de"} {
				links = append(links, [2]string{code, "/subs/" + strconv.Itoa(79+10*i) + "/" + page[2] + "-" + code + ".srt"})
			}
			write(subtitleCatPageHTML(links...))
		}
	}
}

func newTestSubtitleCat(t *testing.T, requests *[]string, settings map[string]string) *subtitleCat {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(subtitleCatFixtures(t, requests))
	t.Cleanup(server.Close)
	settings["endpoint"] = server.URL + "/"
	provider, err := newSubtitleCat(Provider{ID: "subtitlecat", Name: "SubtitleCat", Type: providerTypeSubtitleCat, Settings: settings}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubtitleCatFindsOriginalMovieUploadsInWantedLanguages(t *testing.T) {
	var requests []string
	provider := newTestSubtitleCat(t, &requests, map[string]string{})
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en", "fr"}})
	// Other titles, years, sites and paths, and uploads in unwanted or unknown languages are never read. Another cut
	// than the video's ranks last, and the rate limited fourth page keeps the results before it and stops the search.
	want := []string{"/index.php?search=Film+2020", "/subs/10/Film.2020.1080p.WEB-DL.H264-GRP.html", "/subs/11/Film.2020.720p.BluRay.x264-OTHER.html",
		"/subs/20/Film.2020.x264-FILL.html", "/subs/21/Film.2020.x264-LIMIT.html"}
	ids := resultIDs(results)
	if !errors.Is(err, ErrRateLimited) || !slices.Equal(requests, want) || !slices.Equal(ids, []string{"10/Film.2020.1080p.WEB-DL.H264-GRP/en", "11/Film.2020.720p.BluRay.x264-OTHER/fr"}) {
		t.Fatalf("results = %v, %v, requests = %v", ids, err, requests)
	}
	if got := results[0]; got.Language != "en" || got.Release != "Film.2020.1080p.WEB-DL.H264-GRP" || got.MatchedBy != matchID || got.verifiedOnly ||
		got.Downloads != 7 || got.FileName != "Film.2020.1080p.WEB-DL.H264-GRP-en.srt" || got.Format != "srt" {
		t.Fatalf("original = %+v", got)
	}
	if got := results[1]; got.Language != "fr" || got.MatchedBy != matchID {
		t.Fatalf("french original = %+v", got)
	}
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}}
	cut := subtitleCatRow{page: "14", name: "Film.2020.Directors.Cut.1080p.WEB", release: "Film.2020.Directors.Cut.1080p.WEB", source: "English", exact: true}
	if got, ok := provider.result(query, cut, "en", []string{"en", "fr"}); !ok || got.MatchedBy != matchTitle || !got.verifiedOnly {
		t.Fatalf("other cut = %+v", got)
	}
	// An upload language two links could be is no verified original.
	if _, ok := provider.result(query, subtitleCatRow{page: "10", name: "Film", release: "Film.2020", source: "English", exact: true}, "en", []string{"en", "en-GB"}); ok {
		t.Fatal("ambiguous original was kept")
	}

	// The video's release is read first, so the shared release ranks ahead of the exact title alone.
	requests = nil
	name := "Film.2020.720p.BluRay.x264-OTHER"
	results, _ = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en", "fr"}, Video: videoRelease{Details: quality.Parse(name)}})
	if len(requests) < 2 || requests[1] != "/subs/11/"+name+".html" {
		t.Fatalf("ranked = %v", requests)
	}

	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Limited", Year: 2020, Languages: []string{"en"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("limited search = %v", err)
	}
	requests = nil
	results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "The Matrix", Year: 1999, Languages: []string{"he"}})
	if err != nil || len(requests) != 2 || len(results) != 1 || results[0].Language != "he" || results[0].FileID != "1/The.Matrix.1999.WEB/iw" {
		t.Fatalf("original upload = %+v, %v, requests = %v", results, err, requests)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
	if _, err := newSubtitleCat(Provider{ID: "subtitlecat", Settings: map[string]string{"machineTranslations": "sometimes"}}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("setting = %v", err)
	}
}

func TestSubtitleCatKeepsTheWantedEpisodeAndMarksOptInTranslationsManual(t *testing.T) {
	var requests []string
	provider := newTestSubtitleCat(t, &requests, map[string]string{})
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"en", "es"}}
	results, err := provider.Search(ctx, query)
	ids := resultIDs(results)
	if err != nil || !slices.Equal(ids, []string{"34/Show.Name.S02E03.720p.HDTV.x264-OTHER/es", "30/Show.Name.S02E03.1080p.WEB.H264-GRP/en", "30/Show.Name.S02.Complete.WEB/en"}) {
		t.Fatalf("results = %v, %v, requests = %v", ids, err, requests)
	}
	if results[0].MatchedBy != matchID || results[1].MatchedBy != matchID || results[2].MatchedBy != matchTitle || !results[2].verifiedOnly {
		t.Fatalf("episode = %+v", results)
	}

	requests = nil
	provider = newTestSubtitleCat(t, &requests, map[string]string{"machineTranslations": "Include"})
	results, err = provider.Search(ctx, query)
	if err != nil || len(results) != 8 {
		t.Fatalf("translations = %v, %v", resultIDs(results), err)
	}
	for _, result := range results {
		original := slices.Contains(ids, result.FileID)
		translated := strings.Contains(result.Release, "[machine translated from ")
		if original == translated || (!original && (result.MatchedBy != matchTitle || !result.verifiedOnly)) {
			t.Fatalf("translation = %+v", result)
		}
	}
	if got := results[len(results)-1]; got.FileID != "35/Show.Name.S02E03.HDTV/es" || got.Release != "Show.Name.S02E03.HDTV [machine translated from an unknown language]" {
		t.Fatalf("unknown source = %+v", got)
	}
}

func TestSubtitleCatDownloadRebuildsTheFileRouteFromTheReleasePage(t *testing.T) {
	var requests []string
	provider := newTestSubtitleCat(t, &requests, map[string]string{})
	ctx := context.Background()
	downloaded, err := provider.Download(ctx, "10/Film.2020.1080p.WEB-DL.H264-GRP/en")
	if err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "Film.2020.1080p.WEB-DL.H264-GRP-en.srt" ||
		!slices.Equal(requests, []string{"/subs/10/Film.2020.1080p.WEB-DL.H264-GRP.html", "/subs/79/Film.2020.1080p.WEB-DL.H264-GRP-en.srt"}) {
		t.Fatalf("download = %q, %v, %v", downloaded.Data, err, requests)
	}
	if _, err := provider.Download(ctx, "50/Broken.Release/en"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("web page = %v", err)
	}
	if _, err := provider.Download(ctx, "41/Film.2020.WEB/en"); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("redirect = %v", err)
	}
	requests = nil
	for _, id := range []string{"40/Film.2020.WEB/en", "40/Film.2020.WEB/fr", "40/Film.2020.WEB/de", "40/Film.2020.WEB/it", "20/Film.2020.x264-FILL/en"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s = %v", id, err)
		}
	}
	for _, id := range []string{"0/Film/en", "10/../en", "10/Film/../en", "10/Film/english", "10/.hidden/en", "10/Film?x=1/en", "10/Film%2F/en", strings.Repeat("a", 129)} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s = %v", id, err)
		}
	}
	if len(requests) != 5 {
		t.Fatalf("requests = %v", requests)
	}
}
