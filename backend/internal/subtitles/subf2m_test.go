package subtitles

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

// subf2mItem is an invented release row in the shape of the site's language pages.
func subf2mItem(href string, note string, releases ...string) string {
	items := ""
	for _, release := range releases {
		items += "<li>" + release + "</li>"
	}
	return `<li class="item"><div class="col-info"><span class="language farsi-persian"></span><ul class="scrolllist">` + items +
		`</ul></div><div class="comment-col"><p>` + note + `</p></div><a class="download icon-download" href="` + href + `"></a></li>`
}

func subf2mPage(imdb string, items ...string) string {
	header := `<div class="header"><h2>Title</h2></div>`
	if imdb != "" {
		header = `<div class="header"><h2><a href="https://www.imdb.com/title/` + imdb + `">Title</a></h2></div>`
	}
	return `<html><body><div id="content">` + header + `<ul class="sublist larglist">` + strings.Join(items, "\n") + `</ul></div></body></html>`
}

func subf2mSearch(titles ...[2]string) string {
	items := ""
	for _, title := range titles {
		items += `<li><div class="title"><a href="` + title[0] + `">` + title[1] + `</a></div></li>`
	}
	return `<html><body><ul>` + items + `</ul></body></html>`
}

func subf2mFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		write := func(body string) { w.Write([]byte(body)) }
		switch r.URL.Path {
		case "/subtitles/searchbytitle":
			if r.URL.Query().Get("l") != "" || !r.URL.Query().Has("l") {
				t.Errorf("search query = %q", r.URL.RawQuery)
			}
			switch r.URL.Query().Get("query") {
			case "Film", "The Matrix":
				write(subf2mSearch([2]string{"/subtitles/film-other", "Film (2020)"}, [2]string{"/subtitles/film-1984", "Film (1984)"},
					[2]string{"https://elsewhere.example/subtitles/film-x", "Film (2020)"}, [2]string{"/subtitles/film-2020", "Film (2020)"},
					[2]string{"/subtitles/film-season", "Film - First Season (2020)"}, [2]string{"/subtitles/film", "Film (2020)"},
					[2]string{"/subtitles/film-late", "Film (2020)"}))
			case "Show Name":
				write(subf2mSearch([2]string{"/subtitles/show-name-first-season", "Show Name - First Season (2010)"},
					[2]string{"/subtitles/show-name-minisodes", "Show Name: Minisodes - Second Season (2012)"},
					[2]string{"/subtitles/show-name-second-season", "Show Name - Second Season (2011)"},
					[2]string{"/subtitles/show-name-season-2", "Show Name - Season 2 (2011)"}))
			case "Limited":
				w.WriteHeader(http.StatusTooManyRequests)
			default:
				write(subf2mSearch())
			}
		case "/subtitles/film-other/english":
			write(subf2mPage("tt0000001", subf2mItem("/subtitles/film-other/english/900", "", "Film.2020.1080p.WEB-DL.H264-GRP")))
		case "/subtitles/film-2020/english":
			write(subf2mPage("tt0133093"))
		case "/subtitles/film/english":
			write(subf2mPage("tt0133093",
				subf2mItem("/subtitles/film/english/101", "", "Film.2020.1080p.WEB-DL.H264-GRP", "Film.2020.720p.HDTV.x264-OTHER"),
				subf2mItem("/subtitles/film/english/102", "SDH for the BluRay", "Film.2020.720p.BluRay.x264-OTHER"),
				subf2mItem("/subtitles/film/english/103", "Fits every release"),
				subf2mItem("/subtitles/film/english/104", "", "Film.S01E01.WEB-GRP"),
				subf2mItem("/subtitles/film/farsi_persian/105", "", "Film.2020.1080p.WEB-DL.H264-GRP"),
				subf2mItem("/subtitles/other/english/106", "", "Film.2020.1080p.WEB-DL.H264-GRP"),
				subf2mItem("https://elsewhere.example/subtitles/film/english/107", "", "Film.2020.1080p.WEB-DL.H264-GRP"),
				subf2mItem("/subtitles/film/english/101", "", "Film.2020.1080p.WEB-DL.H264-GRP")))
		case "/subtitles/film/brazillian-portuguese":
			write(subf2mPage("tt0133093", subf2mItem("/subtitles/film/brazillian-portuguese/201", "Forced only", "Film.2020.1080p.WEB-DL.H264-GRP")))
		case "/subtitles/film/portuguese":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/subtitles/show-name-second-season/english":
			write(subf2mPage("tt7654321",
				subf2mItem("/subtitles/show-name-second-season/english/301", "", "Show.Name.S02E03.1080p.WEB.H264-GRP"),
				subf2mItem("/subtitles/show-name-second-season/english/302", "", "Show Name - Season 2 (WEBRip)"),
				subf2mItem("/subtitles/show-name-second-season/english/303", "", "Show.Name.S02E04.1080p.WEB.H264-GRP"),
				subf2mItem("/subtitles/show-name-second-season/english/304", "", "Other.Show.S02E03.1080p.WEB.H264-GRP"),
				subf2mItem("/subtitles/show-name-second-season/english/305", "All episodes", "WEB-GRP"),
				subf2mItem("/subtitles/show-name-second-season/english/306", "", "Show.Name.S02E03.WEB", "Show.Name.S02E04.WEB")))
		case "/subtitles/film/english/101", "/subtitles/film/english/103", "/subtitles/show-name-second-season/english/302", "/subtitles/show-name-second-season/english/305":
			write(`<html><a id="downloadButton" href="` + r.URL.Path + `/download">Download</a></html>`)
		case "/subtitles/film/english/101/download":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(testSRT)}))
		case "/subtitles/film/english/103/download":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(testSRT)}))
		case "/subtitles/show-name-second-season/english/302/download":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E01.720p.HDTV.x264-OTHER.srt", data: []byte("1\n00:00:01,000 --> 00:00:02,000\nWrong.\n")},
				archiveMember{name: "Show.Name.S02E03.720p.HDTV.x264-OTHER.srt", data: []byte(testSRT)}))
		case "/subtitles/show-name-second-season/english/305/download":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "subtitle.srt", data: []byte(testSRT)}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestSubf2m(t *testing.T, requests *[]string) *subf2m {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(subf2mFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newSubf2m(Provider{ID: "subf2m", Name: "Subf2m", Type: providerTypeSubf2m, Settings: map[string]string{"endpoint": server.URL + "/"}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubf2mFindsIdentifiedMovieRowsInWantedLanguages(t *testing.T) {
	var requests []string
	provider := newTestSubf2m(t, &requests)
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"en", "pt-BR"}})
	if err != nil {
		t.Fatal(err)
	}
	// The conflicting IMDb title is skipped after one page, the empty duplicate is passed over and the fourth title is never read.
	want := []string{"/subtitles/searchbytitle?l=&query=Film", "/subtitles/film-other/english", "/subtitles/film-2020/english", "/subtitles/film-2020/brazillian-portuguese",
		"/subtitles/film/english", "/subtitles/film/brazillian-portuguese"}
	if ids := resultIDs(results); !slices.Equal(ids, []string{"film/english/101", "film/english/102", "film/english/103", "film/brazillian-portuguese/201"}) || !slices.Equal(requests, want) {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if got := results[0]; got.Language != "en" || got.Release != "Film.2020.1080p.WEB-DL.H264-GRP" || got.MatchedBy != matchID || got.verifiedOnly || got.SubtitleID != "film/english/101" {
		t.Fatalf("exact = %+v", got)
	}
	if got := results[1]; !got.HI || got.MatchedBy != matchID {
		t.Fatalf("hearing impaired = %+v", got)
	}
	if got := results[2]; got.Release != "Fits every release" || got.MatchedBy != matchTitle || !got.verifiedOnly {
		t.Fatalf("no release = %+v", got)
	}
	if got := results[3]; got.Language != "pt-BR" || !got.Forced {
		t.Fatalf("brazilian = %+v", got)
	}

	// Without the IMDb ID the first listed title with rows is read, and every row stays manual.
	requests = nil
	results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}, Verify: true, VideoName: "Film.2020.1080p.WEB-DL.H264-GRP"})
	if ids := resultIDs(results); err != nil || !slices.Equal(ids, []string{"film-other/english/900"}) || results[0].MatchedBy != matchTitle || !results[0].verifiedOnly || len(requests) != 2 {
		t.Fatalf("unidentified = %v, %v, %v", ids, err, requests)
	}
	// A plain "pt" reads only European Portuguese.
	if got := subf2mWanted([]string{"pt-PT", "pt", "pt-BR", "fa", "bg"}); len(got) != 4 || got[0].code != "pt-PT" || got[0].site != "portuguese" || got[1].site != "brazillian-portuguese" || got[2].site != "farsi_persian" || got[3].site != "bulgarian" {
		t.Fatalf("languages = %v", got)
	}

	// An unattended search reads no archive when a listed release fits the video, and otherwise pins a file named for
	// the movie and the video's release from an archive listed without releases.
	name := "Film.2020.1080p.WEB-DL.H264-GRP"
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"en"}, Verify: true, VideoName: name, Video: videoRelease{Details: quality.Parse(name)}}
	requests = nil
	if results, err = provider.Search(ctx, query); err != nil || len(results) != 3 || !results[2].verifiedOnly || slices.ContainsFunc(requests, func(r string) bool { return strings.Contains(r, "/10") }) {
		t.Fatalf("exact = %v, %v, %v", resultIDs(results), err, requests)
	}
	query.blocked = map[string]bool{"subf2m/film/english/101": true}
	if results, err = provider.Search(ctx, query); err != nil || results[2].member != name+".srt" || results[2].MatchedBy != matchID || results[2].verifiedOnly {
		t.Fatalf("verified = %+v, %v", results, err)
	}

	// A rate limit keeps the results read before it.
	results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"en", "pt"}})
	if !errors.Is(err, ErrRateLimited) || len(results) != 3 {
		t.Fatalf("limited = %v, %v", resultIDs(results), err)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Limited", Year: 2020, Languages: []string{"en"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("limited search = %v", err)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Site reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestSubf2mKeepsTheWantedEpisodeAndSeasonPacks(t *testing.T) {
	var requests []string
	provider := newTestSubf2m(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, Query: "Show Name", ParentIMDbID: "tt7654321", Season: 2, Episode: 3, Languages: []string{"en"}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if ids := resultIDs(results); !slices.Equal(ids, []string{"show-name-second-season/english/301", "show-name-second-season/english/302:pack", "show-name-second-season/english/305:pack", "show-name-second-season/english/306:pack"}) ||
		!slices.Equal(requests, []string{"/subtitles/searchbytitle?l=&query=Show+Name", "/subtitles/show-name-second-season/english"}) {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if results[0].MatchedBy != matchID || results[0].verifiedOnly || results[1].MatchedBy != matchTitle || !results[1].verifiedOnly || results[2].Release != "WEB-GRP" {
		t.Fatalf("episode = %+v", results)
	}

	// Another release on disk sends an unattended search to the season archive, which pins only episode 3.
	query.Verify, query.VideoName = true, "Show.Name.S02E03.720p.HDTV.x264-OTHER"
	query.Video = videoRelease{Details: quality.Parse(query.VideoName)}
	if results, err = provider.Search(ctx, query); err != nil || results[1].member != "Show.Name.S02E03.720p.HDTV.x264-OTHER.srt" || results[1].MatchedBy != matchID {
		t.Fatalf("verified = %+v, %v", results, err)
	}

	// A conflicting series IMDb ID reads no rows.
	query = SearchQuery{Type: KindEpisode, Query: "Show Name", ParentIMDbID: "tt1111111", Season: 2, Episode: 3, Languages: []string{"en"}}
	if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
		t.Fatalf("conflicting = %v, %v", resultIDs(results), err)
	}

	// A season archive whose file names no episode is refused, never installed for any episode.
	if _, err := provider.Download(ctx, "show-name-second-season/english/305:pack"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unnamed pack = %v", err)
	}
}

func TestSubf2mDownloadFollowsOnlyTheDefaultSitesFileHost(t *testing.T) {
	fastLimiters(t)
	var hosts []string
	var mu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, strings.TrimSuffix(r.Host, ":443")+r.URL.Path)
		mu.Unlock()
		switch strings.TrimSuffix(r.Host, ":443") + r.URL.Path {
		case "subf2m.co/subtitles/film/english/101", "subf2m.co/subtitles/film/english/102", "subf2m.co/subtitles/film/english/103":
			w.Write([]byte(`<a id="downloadButton" href="` + r.URL.Path + `/download">Download</a>`))
		case "subf2m.co/subtitles/film/english/104":
			w.Write([]byte(`<a id="downloadButton" href="/subtitles/film/english/105/download">Download</a>`))
		case "subf2m.co/subtitles/film/english/101/download":
			http.Redirect(w, r, "https://isubcdn.com/files/a.zip", http.StatusFound)
		case "subf2m.co/subtitles/film/english/102/download":
			http.Redirect(w, r, "https://isubcdn.com.elsewhere.example/files/a.zip", http.StatusFound)
		case "subf2m.co/subtitles/film/english/103/download":
			http.Redirect(w, r, "http://isubcdn.com/files/a.zip", http.StatusFound)
		case "subf2m.co/subtitles/searchbytitle":
			http.Redirect(w, r, "https://isubcdn.com/files/a.zip", http.StatusFound)
		case "isubcdn.com/files/a.zip":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(testSRT)}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	// Every host resolves to the test server, as the live site and its file host would.
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}}
	open := func(endpoint string) *subf2m {
		provider, err := newSubf2m(Provider{ID: "subf2m", Name: "Subf2m", Type: providerTypeSubf2m, Settings: map[string]string{"endpoint": endpoint}}, client)
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
	ctx := context.Background()
	// A fresh provider needs only the ID.
	downloaded, err := open("").Download(ctx, "film/english/101")
	if err != nil || len(downloaded.Data) == 0 || !slices.Equal(hosts, []string{"subf2m.co/subtitles/film/english/101", "subf2m.co/subtitles/film/english/101/download", "isubcdn.com/files/a.zip"}) {
		t.Fatalf("download = %v, %v", err, hosts)
	}
	for _, id := range []string{"film/english/102", "film/english/103"} {
		if _, err := open("").Download(ctx, id); !errors.Is(err, ErrUnsafe) {
			t.Fatalf("%s = %v", id, err)
		}
	}
	if _, err := open("").Test(ctx); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("search redirect = %v", err)
	}
	// A custom site URL, even one naming the same host differently, stays on its own origin.
	recentDownloads = &downloadCache{}
	if _, err := open("https://subf2m.co:443").Download(ctx, "film/english/101"); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("custom origin = %v", err)
	}
	hosts = nil
	for _, id := range []string{"film/english/104", "film/klingon/101", "../english/101", "film/english/101?x=1", "film/english/0", "film/english/101:other"} {
		if _, err := open("").Download(ctx, id); err == nil {
			t.Fatalf("%s downloaded", id)
		}
	}
	if !slices.Equal(hosts, []string{"subf2m.co/subtitles/film/english/104"}) {
		t.Fatalf("requests = %v", hosts)
	}
}
