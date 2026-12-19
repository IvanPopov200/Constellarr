package subtitles

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

// bulgarianSRT is a cue saved in windows-1251, as these sites serve them.
var bulgarianSRT = []byte("1\r\n00:00:01,000 --> 00:00:02,000\r\n\xc7\xe4\xf0\xe0\xe2\xe5\xe9\r\n")

// serveWindows1251 serves a UTF-8 fixture the way the sites do, encoded as windows-1251.
func serveWindows1251(t *testing.T, w http.ResponseWriter, name string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := charmap.Windows1251.NewEncoder().Bytes(data)
	if err != nil {
		t.Fatal(err)
	}
	w.Header().Set("Content-Type", "text/html; charset=windows-1251")
	w.Write(encoded)
}

// readWindows1251Form decodes a form posted in windows-1251.
func readWindows1251Form(t *testing.T, r *http.Request) url.Values {
	t.Helper()
	raw, _ := io.ReadAll(r.Body)
	form, err := url.ParseQuery(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, values := range form {
		for i, value := range values {
			values[i], _ = charmap.Windows1251.NewDecoder().String(value)
		}
	}
	return form
}

func newTestHTMLSite(t *testing.T, kind string, handler http.HandlerFunc) provider {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg := Provider{ID: kind, Name: htmlSites[kind].name, Type: kind, Settings: map[string]string{"endpoint": server.URL}}
	provider, err := openHTMLSite(kind)(cfg, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestBulgarianSitesSearchMoviesAndEpisodesAndDownloadArchives(t *testing.T) {
	for _, site := range []struct {
		kind, search, titleField, yearField, languageField, bulgarian string
		downloadPath, downloadID, attachment                          string
		archive                                                       func(...archiveMember) []byte
		movie                                                         []Result
		episode                                                       []string
	}{{
		kind: providerTypeSubsSab, search: "/index.php", titleField: "movie", yearField: "yr", languageField: "select-language", bulgarian: "2",
		downloadPath: "/index.php?act=download&attach_id=73477", downloadID: "73477", attachment: "Show.S02E03.(subs.sab.bz).rar",
		archive: rarArchive,
		movie: []Result{
			{FileID: "7212", Format: "srt", FPS: 23.976, Downloads: 1928, Release: "Film.2020.1080p.BluRay.x264-GRP"},
			{FileID: "83129", FPS: 25, Downloads: 2099, Release: "Film - Trilogy"},
		},
		episode: []string{"73477 show.s02e03.720p.bluray.x264-GRP"},
	}, {
		kind: providerTypeSubsunacs, search: "/search.php", titleField: "m", yearField: "y", languageField: "l", bulgarian: "0",
		downloadPath: "/subtitles/Show_02x03-112906/", downloadID: "Show_02x03-112906", attachment: "show.s02e03(subsunacs.net).zip",
		archive: func(files ...archiveMember) []byte { return zipArchive(t, files...) },
		movie: []Result{
			{FileID: "Film-15041", Format: "srt", FPS: 23.976, Downloads: 15856, Release: "Film.2020.720p.WEB-DL.x264-GRP"},
			{FileID: "Film-20866", FPS: 25, Downloads: 420, Release: "[Group] Film [1080p]"},
		},
		episode: []string{"Show_02x03-112906 Show.S02E03.720p.HDTV.x264-GRP", "Show_Season_2-112950 Show.S02.1080p.WEB-DL-GRP"},
	}} {
		t.Run(site.kind, func(t *testing.T) {
			var forms []url.Values
			provider := newTestHTMLSite(t, site.kind, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("User-Agent") != userAgent || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Errorf("requests must identify Constellarr and carry no credentials: %v", r.Header)
				}
				switch {
				case r.Method == http.MethodPost && r.URL.Path == site.search:
					form := readWindows1251Form(t, r)
					forms = append(forms, form)
					if strings.HasSuffix(form.Get(site.titleField), " 02 03") {
						serveWindows1251(t, w, site.kind+"/search_episode.html")
					} else {
						serveWindows1251(t, w, site.kind+"/search_movie.html")
					}
				case r.Method == http.MethodGet && r.URL.RequestURI() == site.downloadPath:
					w.Header().Set("Content-Disposition", `attachment; filename="`+site.attachment+`"`)
					w.Write(site.archive(
						archiveMember{name: "Show.S02E02.srt", data: []byte(testSRT)},
						archiveMember{name: "Show.S02E03.srt", data: bulgarianSRT}))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			ctx := context.Background()

			movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000001", Query: "Film", Year: 2020, Languages: []string{"bg", "fr"}})
			if err != nil || len(movie) != len(site.movie) || len(forms) != 1 {
				t.Fatalf("movie search = %+v, %v, %v", movie, err, forms)
			}
			if form := forms[0]; form.Get(site.titleField) != "Film" || form.Get(site.yearField) != "2020" || form.Get(site.languageField) != site.bulgarian {
				t.Fatalf("movie form = %v", form)
			}
			for i, want := range site.movie {
				got := movie[i]
				if got.Format != want.Format || got.FileID != want.FileID || got.SubtitleID != want.FileID || got.FPS != want.FPS || got.Downloads != want.Downloads || got.Release != want.Release ||
					got.Language != "bg" || got.MatchedBy != matchTitle || got.ProviderID != site.kind {
					t.Fatalf("movie result %d = %+v", i, got)
				}
			}

			forms = nil
			episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show", Year: 2019, Season: 2, Episode: 3, Languages: []string{"bg-BG"}})
			got := []string{}
			for _, result := range episode {
				got = append(got, result.FileID+" "+result.Release)
			}
			if err != nil || strings.Join(got, "|") != strings.Join(site.episode, "|") {
				t.Fatalf("episode search kept %v, %v", got, err)
			}
			if form := forms[0]; form.Get(site.titleField) != "Show 02 03" || form.Get(site.yearField) != "" {
				t.Fatalf("episode form = %v", form)
			}

			downloaded, err := provider.Download(ctx, site.downloadID)
			if err != nil || downloaded.FileName != site.attachment {
				t.Fatalf("download = %q, %v", downloaded.FileName, err)
			}
			prepared, err := prepareDownload(downloaded, Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: "Show.S02E03.mkv"}, DownloadRequest{Language: "bg"})
			if err != nil || !strings.Contains(string(prepared.Data), "Здравей") || prepared.FileName != "Show.S02E03.srt" {
				t.Fatalf("prepared = %q %q, %v", prepared.FileName, prepared.Data, err)
			}
			for _, id := range []string{"", "../1", "1/../../x", "https://example.com/1", "1?x=2"} {
				if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
					t.Fatalf("download %q must be refused before any request: %v", id, err)
				}
			}
		})
	}
}

func TestBulgarianSitesSkipOtherLanguagesAndExplainFailures(t *testing.T) {
	status, challenge := http.StatusOK, false
	provider := newTestHTMLSite(t, providerTypeSubsunacs, func(w http.ResponseWriter, r *http.Request) {
		if challenge {
			w.Header().Set("Cf-Mitigated", "challenge")
		}
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "120")
		}
		w.WriteHeader(status)
		if r.URL.Path == "/" {
			w.Write([]byte(`<form method="POST" action="search.php"><input name="m"></form>`))
		} else {
			w.Write([]byte(`<html>Not a subtitle</html>`))
		}
	})
	ctx := context.Background()

	status = http.StatusTeapot
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"fr", "pt-BR"}}); err != nil || len(results) != 0 {
		t.Fatalf("a language the site does not offer must not contact it: %+v, %v", results, err)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000001", Languages: []string{"bg"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a search without a title = %v", err)
	}

	status = http.StatusOK
	if message, err := provider.Test(ctx); err != nil || !strings.Contains(message, "no account needed") {
		t.Fatalf("test = %q, %v", message, err)
	}
	if _, err := provider.Download(ctx, "Film-1"); err == nil || !strings.Contains(err.Error(), "returned a web page instead of the subtitle") {
		t.Fatalf("an HTML download = %v", err)
	}

	status, challenge = http.StatusForbidden, true
	if _, err := provider.Test(ctx); err == nil || !strings.Contains(err.Error(), "Subsunacs answered with a browser challenge (HTTP 403)") {
		t.Fatalf("challenge = %v", err)
	}
	status, challenge = http.StatusTooManyRequests, false
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"bg"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("HTTP 429 = %v", err)
	}
	status = http.StatusServiceUnavailable
	if _, err := provider.Download(ctx, "Film-1"); err == nil || err.Error() != "Subsunacs request failed with HTTP 503" {
		t.Fatalf("HTTP 503 = %v", err)
	}
}
