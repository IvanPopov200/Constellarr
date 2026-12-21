package subtitles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

const (
	animeSubInfoSRT       = "1\n00:00:01,000 --> 00:00:02,000\nCześć, świecie.\n"
	animeSubInfoMicroDVD  = "{24}{48}Cześć|świecie\n"
	animeSubInfoConverted = "1\n00:00:01,001 --> 00:00:02,002\nCześć\nświecie\n\n"
)

// animeSubInfoEpisodes is an invented series list sorted by episode, four rows a page: episode 24 has two subtitles
// split across pages 6 and 7.
var animeSubInfoEpisodes = func() []string {
	slugs := []string{}
	for n := 1; n <= 30; n++ {
		if n == 24 {
			slugs = append(slugs, "odc-24-grp")
		}
		slugs = append(slugs, fmt.Sprintf("odc-%d-alt", n))
	}
	return slugs
}()

func animeSubInfoRowHTML(title, slug, label string, downloads int) string {
	return `<div class="row"><div class="flex"><div><a href="/anime/` + title + `/napisy/` + slug + `">` + label + `</a> <span>Grupa</span> <span>01.02.2020</span> <span>` +
		strconv.Itoa(downloads) + ` pobrań</span></div><a href="/anime/` + title + `/napisy/` + slug + `/pobierz" title="Pobierz">↓</a></div></div>`
}

func animeSubInfoTitlePage(name, kind, rows, nav string) string {
	return `<html><body><main><h1>` + name + `</h1><dl><dt>Typ</dt><dd>` + kind + `</dd><dt>Przetłumaczone odcinki</dt><dd>30 / 30</dd></dl>` +
		`<div>` + rows + `</div><nav>` + nav + `</nav></main></body></html>`
}

func animeSubInfoDetailPage(heading, route, notes, file, format string) string {
	return `<html><body><main><h1>` + heading + `</h1><a href="` + route + `/pobierz">Pobierz</a>` +
		`<div><h2>Opis</h2><p>` + notes + `</p></div><div><p>` + file + `</p><p>` + format + `</p></div></main>` +
		`<footer><p>Pliki 99 FPS</p></footer></body></html>`
}

func windows1250(t *testing.T, text string) []byte {
	t.Helper()
	data, err := charmap.Windows1250.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func animeSubInfoFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.URL.RequestURI())
		mu.Unlock()
		site := "http://" + r.Host
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		write := func(body string) { w.Write([]byte(body)) }
		result := func(href, name, kind string) string {
			return `<a href="` + href + `"><img alt=""><div><span>` + kind + `</span><h2>` + name + `</h2><span>3 napisy</span></div></a>`
		}
		file := func(data []byte) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(data)
		}
		switch path := r.URL.Path; {
		case path == "/szukaj":
			switch r.URL.Query().Get("q") {
			case "Show Name", "Naruto":
				write(`<html><body><main>` + result(site+"/anime/show-name-tv", "Show Name", "Serial TV") + result("/anime/show-name-film", "Show Name", "Film") +
					result("/anime/show-name-next-tv", "Show Name Next", "Serial TV") + result("https://elsewhere.example/anime/show-name-tv", "Show Name", "Serial TV") + `</main></body></html>`)
			case "Film":
				write(`<html><body><main>` + result(site+"/anime/film-film", "Film", "Film") + result("/anime/film-tv", "Film", "Serial TV") + `</main></body></html>`)
			case "Twin":
				write(`<html><body><main>` + result("/anime/twin-tv", "Twin", "Serial TV") + result("/anime/twin-tv-2", "Twin", "Serial TV") + `</main></body></html>`)
			case "Busy":
				w.WriteHeader(http.StatusTooManyRequests)
			default:
				write(`<html><body><main><p>Brak wyników</p></main></body></html>`)
			}
		case path == "/anime/show-name-tv":
			page := max(1, atoi(r.URL.Query().Get("page")))
			rows := ""
			for i, slug := range animeSubInfoEpisodes[min(len(animeSubInfoEpisodes), (page-1)*4):min(len(animeSubInfoEpisodes), page*4)] {
				rows += animeSubInfoRowHTML("show-name-tv", slug, "Odcinek "+strings.Split(slug, "-")[1], 10+i)
			}
			write(animeSubInfoTitlePage("Show Name", "Serial TV", rows, `<a href="`+site+`/anime/show-name-tv?page=2">2</a><a href="?page=8">8</a>`+
				`<a href="https://elsewhere.example/anime/show-name-tv?page=99">99</a>`))
		case path == "/anime/film-film":
			write(animeSubInfoTitlePage("Film", "Film", animeSubInfoRowHTML("film-film", "special-grp", "Special", 50)+
				animeSubInfoRowHTML("film-film", "special-other", "Special", 10)+animeSubInfoRowHTML("film-film", "odc-2-grp", "Odcinek 2", 99), ""))
		case path == "/anime/show-name-tv/napisy/odc-24-grp":
			write(animeSubInfoDetailPage("Show Name Odcinek 24", path, `Synchro: "Show.Name.S01E24.1080p.WEB.H264-GRP.mkv"; 23,976FPS → <a href="https://elsewhere.example/x">link</a>`,
				"Show Name - 24.srt", "SubRip (.srt) · 2 KB"))
		case path == "/anime/show-name-tv/napisy/odc-1-alt":
			write(`<html><body><main><h1>Show Name Odcinek 1</h1></main></body></html>`)
		case path == "/anime/show-name-tv/napisy/odc-2-alt":
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		case strings.HasPrefix(path, "/anime/show-name-tv/napisy/") && !strings.HasSuffix(path, "/pobierz"):
			number := strings.Split(strings.TrimPrefix(path, "/anime/show-name-tv/napisy/"), "-")[1]
			write(animeSubInfoDetailPage("Show Name Odcinek "+number, path, "Tłumaczenie: Grupa", "Show Name - "+number+".ass", "Advanced SSA (.ass) · 39 KB"))
		case path == "/anime/film-film/napisy/special-grp":
			write(animeSubInfoDetailPage("Film Special", path, `Napisy dopasowane do wersji: "[Grp] Film.mkv"; 1324MB; 23,976FPS; 768x432`, "[Grp] Film.txt", "MicroDVD (.sub) · 52 KB"))
		case path == "/anime/film-film/napisy/special-other":
			write(animeSubInfoDetailPage("Film Special", path, "Do wersji 25 FPS, nie 23.976 fps", "Film.txt", "MicroDVD (.sub) · 52 KB"))
		case path == "/anime/show-name-tv/napisy/odc-24-grp/pobierz":
			file(windows1250(t, animeSubInfoSRT))
		case path == "/anime/show-name-tv/napisy/odc-3-alt/pobierz":
			http.Redirect(w, r, "/login", http.StatusFound)
		case path == "/anime/film-film/napisy/special-grp/pobierz", path == "/anime/film-film/napisy/special-other/pobierz":
			file(windows1250(t, animeSubInfoMicroDVD))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestAnimeSubInfo(t *testing.T, requests *[]string) *animeSubInfo {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(animeSubInfoFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newAnimeSubInfo(Provider{ID: "animesubinfo", Name: "AnimeSub.info", Type: providerTypeAnimeSubInfo, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestAnimeSubInfoFindsEpisodesAcrossPagesAndMoviesByTitle(t *testing.T) {
	var requests []string
	provider := newTestAnimeSubInfo(t, &requests)
	ctx := context.Background()
	search := func(query SearchQuery) []Result {
		t.Helper()
		results, err := provider.Search(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		return results
	}
	episode := SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 24, Languages: []string{"en", "pl"}}
	// Episode 24 ends page 6 and starts page 7, which the search finds by halves.
	results := search(episode)
	if len(results) != 2 || results[1].FileID != "show-name-tv/odc-24-alt" || results[1].MatchedBy != matchTitle || !results[1].verifiedOnly ||
		results[1].Release != "Show Name - 24" || results[1].Format != "ass" || results[1].Downloads != 10 {
		t.Fatalf("results = %+v", results)
	}
	if got := results[0]; got.FileID != "show-name-tv/odc-24-grp" || got.MatchedBy != matchID || got.verifiedOnly || got.Language != "pl" ||
		got.Release != "Show.Name.S01E24.1080p.WEB.H264-GRP" || got.FPS != 23.976 || got.FileName != "Show Name - 24.srt" {
		t.Fatalf("release result = %+v", got)
	}
	if !slices.Equal(requests, []string{"/szukaj?q=Show+Name", "/anime/show-name-tv", "/anime/show-name-tv?page=5", "/anime/show-name-tv?page=7",
		"/anime/show-name-tv?page=6", "/anime/show-name-tv/napisy/odc-24-grp", "/anime/show-name-tv/napisy/odc-24-alt"}) {
		t.Fatalf("requests = %v", requests)
	}
	// A blocked subtitle costs no request, and a different cut keeps a named release manual.
	episode.blocked = map[string]bool{"animesubinfo/show-name-tv/odc-24-alt": true}
	episode.Video.Edition = "Director's Cut"
	if results := search(episode); len(results) != 1 || results[0].FileID != "show-name-tv/odc-24-grp" || !results[0].verifiedOnly {
		t.Fatalf("blocked or other cut results = %+v", results)
	}
	if results := search(SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 30, Languages: []string{"pl"}}); len(results) != 1 || results[0].FileID != "show-name-tv/odc-30-alt" {
		t.Fatalf("last page results = %+v", results)
	}
	requests = nil
	for _, query := range []SearchQuery{
		{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 1, Languages: []string{"pl"}},
		{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 31, Languages: []string{"pl"}},
		{Type: KindEpisode, Query: "Twin", Season: 1, Episode: 1, Languages: []string{"pl"}},
		{Type: KindEpisode, Query: "Unknown", Season: 1, Episode: 1, Languages: []string{"pl"}},
	} {
		if results := search(query); len(results) != 0 {
			t.Fatalf("%+v: results = %+v", query, results)
		}
	}
	if slices.ContainsFunc(requests, func(r string) bool {
		return strings.Contains(r, "elsewhere") || strings.Contains(r, "page=99") || strings.Contains(r, "-film")
	}) {
		t.Fatalf("followed an unrelated link: %v", requests)
	}
	requests = nil
	// The site numbers episodes from the series start, so later seasons are never mapped onto them.
	for _, query := range []SearchQuery{
		{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 1, Languages: []string{"pl"}},
		{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 24, Languages: []string{"en"}},
	} {
		if results := search(query); len(results) != 0 || len(requests) != 0 {
			t.Fatalf("%+v: results = %+v, requests %v", query, results, requests)
		}
	}
	// The film page states no year, so its releases stay manual; the other notes state two frame rates.
	results = search(SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"pl"}})
	if len(results) != 2 || results[0].FileID != "film-film/special-grp" || results[0].Release != "[Grp] Film" || results[0].FPS != 23.976 ||
		results[0].Format != "srt" || !results[0].verifiedOnly || results[1].FileID != "film-film/special-other" || results[1].FPS != 0 {
		t.Fatalf("movie results = %+v", results)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Busy", Season: 1, Episode: 1, Languages: []string{"pl"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited search err = %v", err)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestAnimeSubInfoDownloadsAndTimesMicroDVDFromThePage(t *testing.T) {
	var requests []string
	provider := newTestAnimeSubInfo(t, &requests)
	ctx := context.Background()
	downloaded, err := provider.Download(ctx, "show-name-tv/odc-24-grp")
	if err != nil || string(downloaded.Data) != animeSubInfoSRT || downloaded.FileName != "Show Name - 24.srt" ||
		!slices.Equal(requests, []string{"/anime/show-name-tv/napisy/odc-24-grp", "/anime/show-name-tv/napisy/odc-24-grp/pobierz"}) {
		t.Fatalf("download = %q, %v, requests %v", downloaded.Data, err, requests)
	}
	if downloaded, err := provider.Download(ctx, "film-film/special-grp"); err != nil || string(downloaded.Data) != animeSubInfoConverted || downloaded.FileName != "[Grp] Film.srt" {
		t.Fatalf("MicroDVD download = %q, %+v, %v", downloaded.Data, downloaded, err)
	}
	if _, err := provider.Download(ctx, "film-film/special-other"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "frame rate") {
		t.Fatalf("ambiguous frame rate err = %v", err)
	}
	for _, tc := range []struct {
		id   string
		want error
	}{
		{"show-name-tv/../odc-24-grp", ErrInvalid},
		{"show-name-tv", ErrInvalid},
		{"show-name-tv/odc-99-gone", ErrNotFound},
		{"show-name-tv/odc-1-alt", ErrNotFound},
		{"show-name-tv/odc-2-alt", ErrUnsafe},
	} {
		if _, err := provider.Download(ctx, tc.id); !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v", tc.id, err)
		}
	}
	if _, err := provider.Download(ctx, "show-name-tv/odc-3-alt"); err == nil || !strings.Contains(err.Error(), "redirected instead") {
		t.Fatalf("redirected file err = %v", err)
	}
}
