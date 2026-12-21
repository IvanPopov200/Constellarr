package subtitles

import (
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

const turkishSRT = "1\n00:00:01,000 --> 00:00:02,000\nMerhaba, dünya.\n"

// animeKalesiSeason is an invented season list: a heading, the season's rows and an unrelated sidebar link.
func animeKalesiSeason(heading, season string, links ...string) string {
	rows := `<li class="adrow"><a href="/advert">Ad</a></li>`
	for _, link := range links {
		rows += `<li><span><a href="` + link + `"><span>Show Name</span> ` + animeKalesiEpisode.FindStringSubmatch(link)[3] + `. Bölüm</a></span></li>`
	}
	if season != "" {
		season = ` id="sezon` + season + `"`
	}
	return `<html><body><div id="main"><h1>` + heading + `</h1><div id="elList"><ul class="rows"` + season + `>` + rows +
		`</ul></div></div><aside><ul><li><a href="/indir_bolum-9000-show-name-2-bolum.html">Show Name 2. Bölüm</a></li></ul></aside></body></html>`
}

// animeKalesiEpisodePage has the Turkish subtitle button and a video link that must never be followed.
func animeKalesiEpisodePage(subtitle string) string {
	return `<html><body><div id="main"><article><div class="card epcard"><div class="btnrow dl">` +
		`<a class="btn primary lg" href="/s-1-indir" data-indir-penceresi>Video</a>` +
		`<a class="btn green lg" href="` + subtitle + `" rel="nofollow" data-alt-penceresi>Türkçe Altyazıyı İndir</a></div></div></article></div></body></html>`
}

func animeKalesiFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; Charset=UTF-8")
		write := func(body string) { w.Write([]byte(body)) }
		switch r.URL.Path {
		case "/tum-anime-serileri.html":
			write(`<html><body><div id="main"><ul class="namelist">` +
				`<li><a href="/anime_tanitim-133-show-name.html">Show Name</a></li>` +
				`<li><a href="/anime_tanitim-134-show-name-next.html">Show Name Next</a></li>` +
				`<li><a href="/anime_tanitim-135-busy-show.html">Busy Show</a></li>` +
				`<li><a href="https://elsewhere.example/anime_tanitim-5-show-name.html">Show Name</a></li>` +
				`</ul></div></body></html>`)
		case "/bolumler-133-show-name.html":
			switch r.URL.Query().Get("sezon") {
			case "":
				write(animeKalesiSeason("Show Name Bölümleri", "", "/indir_bolum-2027-show-name-3-bolum.html",
					"/indir_bolum-2025-show-name-1-bolum.html", "/indir_bolum-2026-show-name-2-bolum.html"))
			case "2":
				write(animeKalesiSeason("Show Name 2. Sezon Bölümleri", "2", "/indir_bolum-2068-show-name-27-bolum.html",
					"/indir_bolum-2069-show-name-28-bolum.html", "/indir_bolum-2070-show-name-29-bolum.html", "/indir_bolum-2071-show-name-30-bolum.html"))
			case "3":
				write(animeKalesiSeason("Show Name 3. Sezon Bölümleri", "3", "/indir_bolum-2100-show-name-53-bolum.html", "/indir_bolum-2102-show-name-55-bolum.html"))
			case "4":
				write(animeKalesiSeason("Show Name 5. Sezon Bölümleri", "4", "/indir_bolum-2200-show-name-80-bolum.html"))
			case "5":
				write(animeKalesiSeason("Show Name 5. Sezon Bölümleri", "5", "/indir_bolum-2067-other-series-26-bolum.html", "/indir_bolum-2068-show-name-27-bolum.html"))
			}
		case "/bolumler-135-busy-show.html":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/indir_bolum-2026-show-name-2-bolum.html", "/indir_bolum-2068-show-name-27-bolum.html":
			id := strings.Split(r.URL.Path, "-")[1]
			http.SetCookie(w, &http.Cookie{Name: "ASPSESSION", Value: "visit-" + id, Path: "/"})
			write(animeKalesiEpisodePage("/sa-" + id + "-indir"))
		case "/indir_bolum-2069-show-name-28-bolum.html":
			write(animeKalesiEpisodePage("/sa-2025-indir"))
		case "/indir_bolum-2070-show-name-29-bolum.html":
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		case "/indir_bolum-2071-show-name-30-bolum.html":
			write(animeKalesiEpisodePage("/sa-2071-indir"))
		case "/sa-2026-indir", "/sa-2068-indir", "/sa-2071-indir":
			id := strings.Split(r.URL.Path, "-")[1]
			cookie, err := r.Cookie("ASPSESSION")
			if err != nil || cookie.Value != "visit-"+id || !strings.HasSuffix(r.Referer(), "/indir_bolum-"+id+"-show-name-"+map[string]string{"2026": "2", "2068": "27"}[id]+"-bolum.html") {
				http.Redirect(w, r, "/", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream; Charset=UTF-8")
			w.Header().Set("Content-Disposition", `attachment; filename="01.srt"`)
			w.Header().Set("Content-Encoding", "gzip")
			zw := gzip.NewWriter(w)
			zw.Write([]byte("\ufeff" + turkishSRT))
			zw.Close()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestAnimeKalesi(t *testing.T, requests *[]string) *animeKalesi {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(animeKalesiFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newAnimeKalesi(Provider{ID: "animekalesi", Name: "AnimeKalesi", Type: providerTypeAnimeKalesi, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestAnimeKalesiFindsOnlyAnUnambiguousSeasonEpisode(t *testing.T) {
	var requests []string
	provider := newTestAnimeKalesi(t, &requests)
	ctx := context.Background()
	search := func(title string, season, episode int, languages ...string) []Result {
		t.Helper()
		results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: title, Season: season, Episode: episode, Languages: languages})
		if err != nil {
			t.Fatal(err)
		}
		return results
	}
	// The site numbers episodes across seasons, so season 2 episode 1 is its 27th.
	results := search("Show Name", 2, 1, "en", "tr")
	if len(results) != 1 || results[0].FileID != "2068/show-name-27-bolum" || results[0].Language != "tr" || results[0].Release != "Show Name 27. Bölüm (S02E01)" ||
		results[0].MatchedBy != matchTitle || !results[0].verifiedOnly {
		t.Fatalf("results = %+v", results)
	}
	if results := search("Show Name", 1, 2, "tr"); len(results) != 1 || results[0].FileID != "2026/show-name-2-bolum" {
		t.Fatalf("season 1 results = %+v", results)
	}
	requests = nil
	for _, tc := range []struct {
		name            string
		season, episode int
	}{
		{"a link to another episode's file", 2, 2},
		{"an episode past the season", 2, 5},
		{"a gap in the season's numbering", 3, 1},
		{"a heading for another season", 4, 1},
		{"a mismatched first row shifting the next episode", 5, 1},
		{"a missing season", 9, 1},
	} {
		if results := search("Show Name", tc.season, tc.episode, "tr"); len(results) != 0 {
			t.Fatalf("%s: results = %+v", tc.name, results)
		}
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Busy Show", Season: 1, Episode: 1, Languages: []string{"tr"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited search err = %v", err)
	}
	if results := search("Unknown Show", 1, 1, "tr"); len(results) != 0 {
		t.Fatalf("unknown series results = %+v", results)
	}
	if slices.ContainsFunc(requests, func(r string) bool {
		return strings.Contains(r, "elsewhere") || strings.Contains(r, "/s-") || strings.Contains(r, "9000")
	}) {
		t.Fatalf("followed an unrelated link: %v", requests)
	}
	requests = nil
	if results := search("Show Name", 1, 1, "en"); len(results) != 0 || len(requests) != 0 {
		t.Fatalf("non-Turkish search = %+v, requests %v", results, requests)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Show Name", Languages: []string{"tr"}}); err != nil || len(results) != 0 || len(requests) != 0 {
		t.Fatalf("movie search = %+v, %v, requests %v", results, err, requests)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestAnimeKalesiDownloadsInAFreshEpisodeSession(t *testing.T) {
	var requests []string
	provider := newTestAnimeKalesi(t, &requests)
	ctx := context.Background()
	downloaded, err := provider.Download(ctx, "2068/show-name-27-bolum")
	if err != nil || string(downloaded.Data) != "\ufeff"+turkishSRT || downloaded.FileName != "01.srt" ||
		!slices.Equal(requests, []string{"/indir_bolum-2068-show-name-27-bolum.html", "/sa-2068-indir"}) {
		t.Fatalf("download = %q, %v, requests %v", downloaded.Data, err, requests)
	}
	for _, tc := range []struct {
		id   string
		want error
	}{
		{"2068/../show-name-27-bolum", ErrInvalid},
		{"2068/show-name", ErrInvalid},
		{"2069/show-name-28-bolum", ErrNotFound},
		{"2999/show-name-99-bolum", ErrNotFound},
		{"2070/show-name-29-bolum", ErrUnsafe},
	} {
		if _, err := provider.Download(ctx, tc.id); !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v", tc.id, err)
		}
	}
	// Without the episode page's session the site redirects instead of sending the file.
	if _, err := provider.Download(ctx, "2071/show-name-30-bolum"); err == nil || !strings.Contains(err.Error(), "did not hand over") {
		t.Fatalf("sessionless download err = %v", err)
	}
}
