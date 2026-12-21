package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

// yifyRow is an invented subtitle row in the shape of the site's movie pages.
func yifyRow(href, language string, rating string, hi bool, releases ...string) string {
	other := ""
	if hi {
		other = `<span class="hi-subtitle" title="hearing impaired"></span>`
	}
	return `<tr><td class="rating-cell"><span class="label">` + rating + `</span></td><td class="flag-cell"><span class="flag"></span><span class="sub-lang">` + language +
		`</span></td><td><a href="` + href + `"><span class="text-muted">subtitle</span> ` + strings.Join(releases, "<br />\n") +
		`</a></td><td class="other-cell">` + other + `</td><td class="uploader-cell"><a href="/user/uploader">uploader</a></td></tr>`
}

func yifyPage(imdb string, rows ...string) string {
	link := ""
	if imdb != "" {
		link = `<a href="https://www.imdb.com/title/` + imdb + `/">IMDB link</a>`
	}
	return `<html><body><ul><li>` + link + `</li></ul><table class="table other-subs"><thead><tr><th>rating</th></tr></thead><tbody>` +
		strings.Join(rows, "\n") + `</tbody></table></body></html>`
}

func yifyFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.URL.Path+" "+strings.TrimPrefix(r.Referer(), "http://"+r.Host))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		zip := func(name string) {
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "readme.txt", data: []byte("Downloaded from an example site")}, archiveMember{name: name, data: []byte(testSRT)}))
		}
		switch r.URL.Path {
		case "/movie-imdb/tt0133093":
			w.Write([]byte(yifyPage("tt0133093",
				yifyRow("/subtitles/film-2020-english-yify-101", "English", "5", false, "Film.2020.1080p.WEB-DL.H264-GRP", "Film.2020.720p.BluRay.x264-OTHER"),
				yifyRow("/subtitles/film-2020-english-yify-102", "English", "3", true, "Film.2020.720p.BluRay.x264-OTHER"),
				yifyRow("/subtitles/film-2020-english-yify-103", "English", "-1", false, "Film", "Film.2020.S01E01.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/film-2020-english-yify-104", "English", "9", false, "Film.S01E01.WEB-GRP"),
				yifyRow("https://elsewhere.example/subtitles/film-2020-english-yify-105", "English", "9", false, "Film.2020.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/../film-2020-english-yify-106", "English", "9", false, "Film.2020.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/film-2020-english-yify-101", "English", "9", false, "Film.2020.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/film-2020-klingon-yify-107", "Klingon", "9", false, "Film.2020.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/film-2020-brazilian-portuguese-yify-201", "Brazillian Portuguese", "2", false, "Film.2020.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/film-2020-portuguese-yify-202", "Portuguese", "2", false, "Film.2020.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/film-2020-farsi-persian-yify-301", "Farsi/Persian", "2", false, "Film.2020.1080p.WEB-DL.H264-GRP"))))
		case "/movie-imdb/tt0000001":
			w.Write([]byte(yifyPage("tt0000002", yifyRow("/subtitles/other-2020-english-yify-900", "English", "1", false, "Film.2020.1080p.WEB-DL.H264-GRP"))))
		case "/movie-imdb/tt0000004":
			w.Write([]byte(`<html><title>Just a moment...</title></html>`))
		case "/movie-imdb/tt0000005":
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/movie-imdb/tt0000006", "/subtitle/film-2020-english-yify-108.zip":
			w.Header().Set("Cf-Mitigated", "challenge")
			w.WriteHeader(http.StatusForbidden)
		case "/movie-imdb/tt0000007":
			w.Write([]byte(yifyPage("tt0000007",
				yifyRow("/subtitles/film-2020-portuguese-yify-204", "Portuguese", "5", true, "Film.2020.1080p.WEB-DL.H264-GRP"),
				yifyRow("/subtitles/film-2020-brazilian-portuguese-yify-205", "Brazilian Portuguese", "5", false, "Film"),
				yifyRow("/subtitles/film-2020-brazilian-portuguese-yify-206", "Brazilian Portuguese", "5", false, "Film"),
				yifyRow("/subtitles/film-2020-brazilian-portuguese-yify-203", "Brazilian Portuguese", "4", true, "Film"))))
		case "/subtitles/film-2020-english-yify-101", "/subtitles/film-2020-english-yify-103", "/subtitles/film-2020-english-yify-108", "/subtitles/film-2020-brazilian-portuguese-yify-203":
			w.Write([]byte(`<html><a class="btn-icon download-subtitle" href="/subtitle/` + strings.TrimPrefix(r.URL.Path, "/subtitles/") + `.zip">DOWNLOAD SUBTITLE</a></html>`))
		case "/subtitles/film-2020-english-yify-102":
			w.Write([]byte(`<html><a class="btn-icon download-subtitle" href="/subtitle/film-2020-english-yify-101.zip">DOWNLOAD SUBTITLE</a></html>`))
		case "/subtitles/film-2020-brazilian-portuguese-yify-201":
			w.Write([]byte(`<html><a class="btn-icon download-subtitle" href="https://elsewhere.example/subtitle/film-2020-brazilian-portuguese-yify-201.zip">DOWNLOAD SUBTITLE</a></html>`))
		case "/subtitles/film-2020-portuguese-yify-202":
			w.Write([]byte(`<html><a class="btn-icon download-subtitle" href="/subtitle/film-2020-portuguese-yify-202.zip">DOWNLOAD SUBTITLE</a></html>`))
		case "/subtitle/film-2020-portuguese-yify-202.zip":
			http.Redirect(w, r, "https://elsewhere.example/a.zip", http.StatusFound)
		case "/subtitle/film-2020-english-yify-101.zip", "/subtitle/film-2020-english-yify-103.zip", "/subtitle/film-2020-brazilian-portuguese-yify-203.zip":
			zip("Film.2020.1080p.WEB-DL.H264-GRP.srt")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestYify(t *testing.T, requests *[]string) *yify {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(yifyFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newYify(Provider{ID: "yify", Name: "YIFY Subtitles", Type: providerTypeYify, Settings: map[string]string{"endpoint": server.URL + "/"}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestYifyListsIdentifiedMovieRowsInWantedLanguages(t *testing.T) {
	var requests []string
	provider := newTestYify(t, &requests)
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"en", "pt", "fa"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"tt0133093/film-2020-english-yify-101", "tt0133093/film-2020-english-yify-102", "tt0133093/film-2020-english-yify-103",
		"tt0133093/film-2020-brazilian-portuguese-yify-201", "tt0133093/film-2020-portuguese-yify-202", "tt0133093/film-2020-farsi-persian-yify-301"}
	if ids := resultIDs(results); !slices.Equal(ids, want) || !slices.Equal(requests, []string{"/movie-imdb/tt0133093 /"}) {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	languages := []string{}
	for _, result := range results {
		languages = append(languages, result.Language)
	}
	if !slices.Equal(languages, []string{"en", "en", "en", "pt-BR", "pt-PT", "fa"}) {
		t.Fatalf("languages = %v", languages)
	}
	if got := results[0]; got.MatchedBy != matchID || got.verifiedOnly || got.HI || got.Rating != 5 || got.Release != "Film.2020.1080p.WEB-DL.H264-GRP" {
		t.Fatalf("exact = %+v", got)
	}
	if got := results[1]; !got.HI || got.MatchedBy != matchID {
		t.Fatalf("hearing impaired = %+v", got)
	}
	// A release that does not name the title and year needs its archive checked.
	if got := results[2]; got.MatchedBy != matchTitle || !got.verifiedOnly || got.Rating != -1 {
		t.Fatalf("unnamed = %+v", got)
	}

	// The best listed release is the one that agrees with the video.
	name := "Film.2020.720p.BluRay.x264-OTHER"
	if results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"en"}, Video: videoRelease{Details: quality.Parse(name)}}); err != nil || results[0].Release != name {
		t.Fatalf("best release = %+v, %v", results, err)
	}

	// An unattended search reads no archive when a listed release fits the video, and otherwise pins a file named for
	// the movie and the video's release from an archive listed without one.
	name = "Film.2020.1080p.WEB-DL.H264-GRP"
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"en"}, Verify: true, VideoName: name, Video: videoRelease{Details: quality.Parse(name)}}
	requests = nil
	if results, err = provider.Search(ctx, query); err != nil || len(results) != 3 || !results[2].verifiedOnly || len(requests) != 1 {
		t.Fatalf("exact = %v, %v, %v", resultIDs(results), err, requests)
	}
	query.blocked = map[string]bool{"yify/tt0133093/film-2020-english-yify-101": true}
	requests = nil
	if results, err = provider.Search(ctx, query); err != nil || results[2].MatchedBy != matchID || results[2].verifiedOnly || results[2].member != name+".srt" ||
		!slices.Equal(requests, []string{"/movie-imdb/tt0133093 /", "/subtitles/film-2020-english-yify-103 /movie-imdb/tt0133093",
			"/subtitle/film-2020-english-yify-103.zip /subtitles/film-2020-english-yify-103"}) {
		t.Fatalf("verified = %+v, %v, %v", results, err, requests)
	}

	requests = nil
	if cached, err := provider.Download(ctx, results[2].FileID); err != nil || len(cached.Data) == 0 || len(requests) != 0 {
		t.Errorf("verified download made requests %v, %v", requests, err)
	}

	// Neither the wrong region nor two non-HI rows can use up the archive checks for the Brazilian HI row.
	query.IMDbID, query.Languages, query.hearing = "tt0000007", []string{"pt-BR"}, HearingRequire
	if results, err = provider.Search(ctx, query); err != nil || len(results) != 1 || results[0].Language != "pt-BR" || !results[0].HI || results[0].member != name+".srt" {
		t.Fatalf("Brazilian HI archive = %+v, %v", results, err)
	}

	// Episodes, other IMDb pages and missing pages list nothing; a page without its IMDb link is reported.
	for _, query := range []SearchQuery{
		{Type: KindEpisode, ParentIMDbID: "tt0133093", Season: 1, Episode: 1, Languages: []string{"en"}},
		{Type: KindMovie, IMDbID: "tt0000001", Languages: []string{"en"}},
		{Type: KindMovie, IMDbID: "tt0000003", Languages: []string{"en"}},
		{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"de"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("%+v = %v, %v", query, resultIDs(results), err)
		}
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000004", Languages: []string{"en"}}); err == nil || !strings.Contains(err.Error(), "IMDb link") {
		t.Fatalf("unexpected page = %v", err)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000005", Languages: []string{"en"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited = %v", err)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000006", Languages: []string{"en"}}); err == nil || !strings.Contains(err.Error(), "browser challenge (HTTP 403)") {
		t.Fatalf("challenge = %v", err)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestYifyDownloadsOnlyTheArchiveItsSubtitlePageNames(t *testing.T) {
	var requests []string
	provider := newTestYify(t, &requests)
	ctx := context.Background()
	downloaded, err := provider.Download(ctx, "tt0133093/film-2020-english-yify-101")
	if err != nil || archiveKind(downloaded.Data) != "zip" ||
		!slices.Equal(requests, []string{"/subtitles/film-2020-english-yify-101 /movie-imdb/tt0133093", "/subtitle/film-2020-english-yify-101.zip /subtitles/film-2020-english-yify-101"}) {
		t.Fatalf("download = %v, %v", err, requests)
	}
	prepared, err := prepareDownload(downloaded, Video{Kind: KindMovie, Path: "Movies/Film (2020)/Film.2020.1080p.WEB-DL.H264-GRP.mkv"}, DownloadRequest{Language: "en"})
	if err != nil || string(prepared.Data) != testSRT {
		t.Fatalf("prepared = %q, %v", prepared.Data, err)
	}
	for _, tc := range []struct {
		id   string
		want error
		text string
	}{
		{"film-2020-english-yify-101", ErrInvalid, ""},
		{"tt0133093/../film-2020-english-yify-101", ErrInvalid, ""},
		{"tt0133093/film-2020-english-yify-109", ErrNotFound, "no longer has"},
		{"tt0133093/film-2020-english-yify-102", nil, "listed no download"},
		{"tt0133093/film-2020-brazilian-portuguese-yify-201", nil, "listed no download"},
		{"tt0133093/film-2020-portuguese-yify-202", ErrUnsafe, ""},
		{"tt0133093/film-2020-english-yify-108", nil, "browser challenge"},
	} {
		_, err := provider.Download(ctx, tc.id)
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || !strings.Contains(err.Error(), tc.text) {
			t.Fatalf("%s = %v", tc.id, err)
		}
	}
}
