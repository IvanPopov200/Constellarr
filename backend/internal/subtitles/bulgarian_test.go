package subtitles

import (
	"cmp"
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

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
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
			{FileID: "7212", Format: "srt", FPS: 23.976, Downloads: 1928, Release: "Film.2020.1080p.BluRay.x264-GRP", MatchedBy: matchID},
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
		episode: []string{"Show_02x03-112906 Show.S02E03.720p.HDTV.x264-GRP", "Show_Season_2-112950 Show.S02E03.1080p.WEB-DL-GRP"},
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

			movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"bg", "fr"}})
			if err != nil || len(movie) != len(site.movie) || len(forms) != 1 {
				t.Fatalf("movie search = %+v, %v, %v", movie, err, forms)
			}
			if form := forms[0]; form.Get(site.titleField) != "Film" || form.Get(site.yearField) != "2020" || form.Get(site.languageField) != site.bulgarian {
				t.Fatalf("movie form = %v", form)
			}
			for i, want := range site.movie {
				got := movie[i]
				if got.Format != want.Format || got.FileID != want.FileID || got.SubtitleID != want.FileID || got.FPS != want.FPS || got.Downloads != want.Downloads || got.Release != want.Release ||
					got.Language != "bg" || got.MatchedBy != cmp.Or(want.MatchedBy, matchTitle) || got.ProviderID != site.kind {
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

// verifyingSite serves the search fixtures and counts archive downloads, which hold the given members.
func verifyingSite(t *testing.T, kind string, downloads *int, archives map[string][]archiveMember) provider {
	t.Helper()
	site := htmlSites[kind]
	return newTestHTMLSite(t, kind, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			form := readWindows1251Form(t, r)
			if strings.HasSuffix(form.Get("movie")+form.Get("m"), " 02 03") {
				serveWindows1251(t, w, kind+"/search_episode.html")
			} else {
				serveWindows1251(t, w, kind+"/search_movie.html")
			}
			return
		}
		for id, members := range archives {
			if r.URL.RequestURI() == site.download(id) {
				*downloads++
				if kind == providerTypeSubsSab {
					w.Write(rarArchive(members...))
				} else {
					w.Write(zipArchive(t, members...))
				}
				return
			}
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	})
}

func TestBulgarianSitesVerifyReleasesForUnattendedSearches(t *testing.T) {
	archives := map[string][]archiveMember{
		"Film-20866":           {{name: "Film.bg.srt", data: []byte(testSRT)}, {name: "Film.2020.1080p.BluRay.x264-OTHER.srt", data: bulgarianSRT}},
		"Show_Season_2-112950": {{name: "Show.S02E02.1080p.WEB-DL-GRP.srt", data: []byte(testSRT)}, {name: "Show.S02E03.1080p.WEB-DL-GRP.bg.hi.srt", data: bulgarianSRT}},
	}
	movie := func(imdb, name string, fps float64, verify bool) SearchQuery {
		return SearchQuery{Type: KindMovie, IMDbID: imdb, Query: "Film", Year: 2020, Languages: []string{"bg"},
			VideoName: name, Video: videoRelease{Details: quality.Parse(name), FPS: fps}, Verify: verify}
	}
	episode := func(title, imdb, name string) SearchQuery {
		return SearchQuery{Type: KindEpisode, ParentIMDbID: imdb, Query: title, Season: 2, Episode: 3, Languages: []string{"bg"},
			VideoName: name, Video: videoRelease{Details: quality.Parse(name)}, Verify: true}
	}
	for _, tc := range []struct {
		name, kind string
		query      SearchQuery
		// verified lists the file IDs matched by ID or file name, with the archive member a download must keep.
		verified  map[string]string
		results   int
		downloads int
	}{
		{"IMDb link and release", providerTypeSubsSab, movie("tt0133093", "Film.2020.1080p.BluRay.x264-GRP", 0, true), map[string]string{"7212": ""}, 2, 0},
		{"conflicting IMDb link", providerTypeSubsSab, movie("tt9999999", "Film.2020.1080p.BluRay.x264-GRP", 0, true), nil, 0, 0},
		{"other cut despite IMDb", providerTypeSubsSab, movie("tt0133093", "Film.2020.Extended.1080p.BluRay.x264-GRP", 0, true), nil, 2, 0},
		{"other frame rate despite IMDb", providerTypeSubsSab, movie("tt0133093", "Film.2020.1080p.BluRay.x264-GRP", 25, true), nil, 2, 0},
		{"episode IMDb link", providerTypeSubsSab, episode("Show", "tt0000002", "Show.S02E03.720p.BluRay.x264-GRP"), map[string]string{"73477": ""}, 1, 0},
		{"episode of another series", providerTypeSubsSab, episode("Show", "tt0000009", "Show.S02E03.720p.BluRay.x264-GRP"), nil, 0, 0},
		{"notes name the release", providerTypeSubsunacs, movie("", "Film.2020.720p.WEB-DL.x264-GRP", 0, true), map[string]string{"Film-15041": ""}, 2, 0},
		{"archive file named like the video", providerTypeSubsunacs, movie("", "Film.2020.1080p.BluRay.x264-OTHER", 0, true), map[string]string{"Film-20866": "Film.2020.1080p.BluRay.x264-OTHER.srt"}, 2, 1},
		{"manual searches skip archives", providerTypeSubsunacs, movie("", "Film.2020.1080p.BluRay.x264-OTHER", 0, false), nil, 2, 0},
		{"generic file name", providerTypeSubsunacs, movie("", "Film.2020.1080p", 0, true), nil, 2, 0},
		{"listed frame rate differs", providerTypeSubsunacs, movie("", "Film.2020.1080p.BluRay.x264-OTHER", 23.976, true), nil, 2, 0},
		{"other cut in the archive", providerTypeSubsunacs, movie("", "Film.2020.Directors.Cut.1080p.BluRay.x264-OTHER", 0, true), nil, 2, 0},
		{"episode notes name the release", providerTypeSubsunacs, episode("Show", "", "Show.S02E03.720p.HDTV.x264-GRP"), map[string]string{"Show_02x03-112906": ""}, 2, 0},
		{"episode inside a season pack", providerTypeSubsunacs, episode("Show", "", "Show.S02E03.1080p.WEB-DL-GRP"), map[string]string{"Show_Season_2-112950": "Show.S02E03.1080p.WEB-DL-GRP.bg.hi.srt"}, 2, 1},
		{"another show's episode", providerTypeSubsunacs, episode("Other Show", "", "Show.S02E03.1080p.WEB-DL-GRP"), nil, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			downloads := 0
			provider := verifyingSite(t, tc.kind, &downloads, archives)
			results, err := provider.Search(context.Background(), tc.query)
			if err != nil || len(results) != tc.results || downloads != tc.downloads {
				t.Fatalf("search = %+v, %v after %d downloads", results, err, downloads)
			}
			for _, result := range results {
				member, verified := tc.verified[result.FileID]
				if verified != (result.MatchedBy == matchID) || result.member != member || !result.verifiedOnly {
					t.Fatalf("%s matched by %s with member %q", result.FileID, result.MatchedBy, result.member)
				}
				if member == "" {
					continue
				}
				if result.FileName != member || result.Release != tc.query.VideoName || result.HI != strings.HasSuffix(member, ".hi.srt") {
					t.Fatalf("verified member result = %+v", result)
				}
				// The queued download reuses the archive the search read and keeps exactly the matched file.
				downloaded, err := provider.Download(context.Background(), result.FileID)
				if err == nil {
					downloaded, err = keepMember(downloaded, member)
				}
				if err != nil || downloads != tc.downloads || downloaded.FileName != member || string(downloaded.Data) != string(bulgarianSRT) {
					t.Fatalf("download = %q, %v after %d downloads", downloaded.FileName, err, downloads)
				}
			}
		})
	}
}
