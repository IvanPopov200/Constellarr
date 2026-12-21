package subtitles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

const titulkySRT = "1\n00:00:01,000 --> 00:00:02,000\nAhoj.\n"

// titulkySite is an invented site in the shape of Titulky.com: a sign-in answered by notice redirects, season pages
// keyed by IMDb digits, subtitle pages with a frame rate and downloads that expect the subtitle page as Referer.
type titulkySite struct {
	t        *testing.T
	mu       sync.Mutex
	requests []string
	logins   int
	sessions map[string]bool
	// notice makes signed-out pages redirect to the "please sign in" error notice instead of the public page.
	notice bool
	// expiredVIP makes signed-in pages redirect to the restricted-account error notice.
	expiredVIP bool
}

func (s *titulkySite) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

func titulkyListing(class, href, flag, release string) string {
	if !strings.Contains(href, "?") {
		href = "./?action=detail&amp;id=" + href
	}
	return `<div class="row ` + class + `"><div><a href="` + href + `">` + release + `</a></div><div>uploader</div><div><img src="img/flag-` + flag + `.gif"></div></div>`
}

func titulkyNotice(w http.ResponseWriter, r *http.Request, kind, message string) {
	http.Redirect(w, r, "/?"+url.Values{"msg_type": {kind}, "msg": {message}}.Encode(), http.StatusFound)
}

func (s *titulkySite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	cookie, _ := r.Cookie("titulky_session")
	signedIn := cookie != nil && s.sessions[cookie.Value]
	query := r.URL.Query()
	page := func(body string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><a href="./?action=logout">Odhlásit</a>%s</body></html>`, body)
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/":
		r.ParseForm()
		if r.Referer() != "http://"+r.Host+"/" || len(r.PostForm) != 2 {
			s.t.Errorf("sign-in = %v from %q", r.PostForm, r.Referer())
		}
		switch r.PostForm.Get("LoginName") + "/" + r.PostForm.Get("LoginPassword") {
		case "reader/secret-pass", "limited/secret-pass":
			s.logins++
			value := fmt.Sprintf("member-%d", s.logins)
			s.sessions[value] = true
			http.SetCookie(w, &http.Cookie{Name: "titulky_session", Value: value, Path: "/"})
			if r.PostForm.Get("LoginName") == "limited" {
				titulkyNotice(w, r, "i", "Přihlášení proběhlo, ale účet má omezené možnosti")
				return
			}
			titulkyNotice(w, r, "i", "Přihlášení proběhlo úspěšně")
		default:
			titulkyNotice(w, r, "e", "Špatné jméno nebo heslo")
		}
	case query.Has("msg_type"):
		page("<p>" + query.Get("msg") + "</p>")
	case !signedIn && s.notice:
		titulkyNotice(w, r, "e", "Pro tuto akci se prosím přihlašte")
	case !signedIn:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<html><body><a href="#">přihlásit</a><a href="/">Pokračujte tudy &gt;&gt;</a></body></html>`))
	case s.expiredVIP:
		titulkyNotice(w, r, "i", "Váš účet má omezené možnosti")
	case r.URL.Path == "/download.php":
		if r.Referer() != "http://"+r.Host+"/?action=detail&id="+query.Get("id") {
			s.t.Errorf("download referer = %q", r.Referer())
		}
		switch query.Get("id") {
		case "101", "301":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(s.t, archiveMember{name: "titulky.srt", data: []byte(titulkySRT)}))
		case "102":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL.H264-GRP.srt"`)
			w.Write([]byte(titulkySRT))
		case "429":
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		case "888":
			page("<p>Titulky nenalezeny</p>")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	case r.URL.Path != "/":
		w.WriteHeader(http.StatusNotFound)
	case query.Get("action") == "detail":
		w.Header().Set("Content-Type", "text/html")
		switch query.Get("id") {
		case "106":
			w.Write([]byte(`<div class="ulozil"><img src="img/ico/user.png"> uploader</div>`))
		case "107":
			w.Write([]byte(`<div class="ulozil"><img src="img/ico/Movieroll.png">25 fps</div>`))
		default:
			page(`<div class="ulozil"><img src="img/ico/user.png"> uploader</div><div class="ulozil"><img src="img/ico/Movieroll.png">23,976 fps</div>`)
		}
	case query.Get("action") != "serial":
		w.WriteHeader(http.StatusNotFound)
	default:
		switch query.Get("step") + "|" + query.Get("id") {
		case "0|0133093":
			// The site moves IMDb lookups to its own title ID.
			http.Redirect(w, r, "/?action=serial&step=0&id=88001", http.StatusFound)
		case "0|88001":
			page(`<form class="cloudForm"><div class="row"><h5></h5></div>` +
				titulkyListing("pbl1", "101", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP") +
				titulkyListing("pbl0", "102", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP") +
				`<div class="row"><h5>0.</h5></div>` +
				titulkyListing("pbl1", "103", "SK", "Film.1984.DVDRip.XviD-OLD") +
				titulkyListing("pbl1", "104", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP<img src=\"img/flag-SK.gif\">") +
				titulkyListing("pbl1", "https://example.invalid/?action=detail&amp;id=105", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP") +
				titulkyListing("pbl1", "106", "CZ", "???") +
				titulkyListing("pbl1", "107", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP") +
				titulkyListing("pbl1", "./?action=detail&amp;id=108&amp;x=1", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP") +
				titulkyListing("pbl1", "109", "CZ", "Film.S01E01.1080p.WEB-DL.H264-GRP") +
				titulkyListing("pbl1", "111", "SK", "Other.Film.2020.1080p.WEB-DL.H264-GRP") +
				titulkyListing("pbl1", "112", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP") +
				titulkyListing("pbl1", "112", "SK", "Film.2020.1080p.WEB-DL.H264-GRP") +
				`<div class="row"><h5>1.</h5></div>` + titulkyListing("pbl1", "110", "CZ", "Film.2020.1080p.WEB-DL.H264-GRP") + `</form>`)
		case "2|7654321":
			page(`<form class="cloudForm"><div class="row"><h5>2.</h5></div>` + titulkyListing("pbl1", "201", "CZ", "Show.Name.S02E02.720p.HDTV.x264-OTHER") +
				`<div class="row"><h5>3.</h5></div>` +
				titulkyListing("pbl0", "304", "CZ", "Show.Name.S02E03.720p.HDTV.x264-OTHER") +
				titulkyListing("pbl1", "301", "CZ", "Show.Name.S02E03.720p.HDTV.x264-OTHER") +
				titulkyListing("pbl1", "302", "CZ", "Show.Name.S02E04.720p.HDTV.x264-OTHER") +
				titulkyListing("pbl1", "303", "SK", "Show.Name.S02.1080p.WEB.H264-PACK") +
				titulkyListing("pbl1", "305", "CZ", "Other.Show.S02E03.720p.HDTV.x264-OTHER") +
				`<div class="row"><h5>4.</h5></div>` + titulkyListing("pbl1", "401", "CZ", "Show.Name.S02E04.720p.HDTV.x264-OTHER") + `</form>`)
		case "0|0000429":
			w.WriteHeader(http.StatusTooManyRequests)
		case "0|0000500":
			w.Write([]byte(`<html><body><p>Údržba</p></body></html>`))
		default:
			page(`<p>Nic nenalezeno</p>`)
		}
	}
}

func newTestTitulky(t *testing.T) (*titulkySite, *httptest.Server, func(username, password string) *titulky) {
	t.Helper()
	fastLimiters(t)
	site := &titulkySite{t: t, sessions: map[string]bool{}}
	server := httptest.NewServer(site)
	t.Cleanup(server.Close)
	return site, server, func(username, password string) *titulky {
		provider, err := newTitulky(Provider{ID: "titulky", Name: "Titulky.com", Type: providerTypeTitulky,
			Settings: map[string]string{"endpoint": server.URL, "username": username, "password": password}}, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
}

func TestTitulkySearchesMoviesAndEpisodesByIMDbInOneSession(t *testing.T) {
	site, _, open := newTestTitulky(t)
	ctx := context.Background()
	movie := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"cs", "sk"}, Video: videoRelease{FPS: 23.976}}
	results, err := open("reader", "secret-pass").Search(ctx, movie)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range results {
		got = append(got, fmt.Sprintf("%s %s %s %v %.3f %s", r.FileID, r.Language, r.MatchedBy, r.verifiedOnly, r.FPS, r.Release))
	}
	// Two flags, off-site or extra-parameter links and another heading are left out; approved rows come first, and
	// another year, a wrong frame rate, an episode name and an unapproved row stay manual.
	want := []string{
		"101 cs id false 23.976 Film.2020.1080p.WEB-DL.H264-GRP",
		"103 sk title true 23.976 Film.1984.DVDRip.XviD-OLD",
		"106 cs id false 0.000 ",
		"107 cs title true 25.000 Film.2020.1080p.WEB-DL.H264-GRP",
		"109 cs title true 23.976 Film.S01E01.1080p.WEB-DL.H264-GRP",
		"111 sk title true 23.976 Other.Film.2020.1080p.WEB-DL.H264-GRP",
		"102 cs title true 23.976 Film.2020.1080p.WEB-DL.H264-GRP",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("results = %v, requests %v", got, site.requests)
	}
	episode := SearchQuery{Type: KindEpisode, ParentIMDbID: "tt7654321", Query: "Show Name", Year: 2011, Season: 2, Episode: 3, Languages: []string{"cs", "sk"}}
	before := len(site.requests)
	results, err = open("reader", "secret-pass").Search(ctx, episode)
	got = got[:0]
	for _, r := range results {
		got = append(got, fmt.Sprintf("%s %s %s", r.FileID, r.Language, r.MatchedBy))
	}
	// Another episode is dropped; a season pack, another series and an unapproved row stay manual, and no subtitle page is opened without a video frame rate.
	if err != nil || !slices.Equal(got, []string{"301 cs id", "303 sk title", "305 cs title", "304 cs title"}) || len(site.requests)-before != 1 {
		t.Fatalf("episode results = %v, %v, requests %v", got, err, site.requests[before:])
	}
	before = len(site.requests)
	for _, query := range []SearchQuery{
		{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"en", "pt"}},
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"cs"}},
		{Type: KindEpisode, IMDbID: "tt0133093", Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"cs"}},
		{Type: KindEpisode, ParentIMDbID: "tt7654321", Query: "Show Name", Season: 0, Episode: 3, Languages: []string{"cs"}},
	} {
		if results, err := open("reader", "secret-pass").Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("search %+v = %+v, %v", query, results, err)
		}
	}
	if len(site.requests) != before {
		t.Fatalf("searches without IMDb ID or language sent %v", site.requests[before:])
	}
	if results, err := open("reader", "secret-pass").Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000001", Query: "Nothing", Year: 2020, Languages: []string{"cs"}}); err != nil || len(results) != 0 {
		t.Fatalf("empty search = %+v, %v", results, err)
	}
	if _, err := open("reader", "secret-pass").Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000429", Query: "Busy", Year: 2020, Languages: []string{"cs"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited search = %v", err)
	}
	if site.logins != 1 {
		t.Fatalf("sign-ins = %d", site.logins)
	}
	if _, err := open("reader", "secret-pass").Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0000500", Query: "Broken", Year: 2020, Languages: []string{"cs"}}); err == nil || !strings.Contains(err.Error(), "unexpected page") || site.logins != 2 {
		t.Fatalf("unexpected page = %v, sign-ins %d", err, site.logins)
	}
}

func TestTitulkySignsInAgainWhenTheSessionEndsAndDownloadsFromAFreshClient(t *testing.T) {
	site, _, open := newTestTitulky(t)
	ctx := context.Background()
	if message, err := open("reader", "secret-pass").Test(ctx); err != nil || message != "Signed in to Titulky.com with VIP access" {
		t.Fatalf("test = %q, %v", message, err)
	}
	// A signed-out search answers with the public page; a signed-out download with the sign-in notice.
	site.expire()
	query := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"cs"}}
	if results, err := open("reader", "secret-pass").Search(ctx, query); err != nil || len(results) != 5 || site.logins != 2 {
		t.Fatalf("search after expiry = %v, %v, sign-ins %d", resultIDs(results), err, site.logins)
	}
	site.expire()
	site.notice = true
	downloaded, err := open("reader", "secret-pass").Download(ctx, "102")
	if err != nil || string(downloaded.Data) != titulkySRT || downloaded.FileName != "Film.2020.1080p.WEB-DL.H264-GRP.srt" || site.logins != 3 {
		t.Fatalf("download = %+v, %v, sign-ins %d", downloaded, err, site.logins)
	}
	titulkySessions.Clear()
	if downloaded, err := open("reader", "secret-pass").Download(ctx, "101"); err != nil || len(downloaded.Data) == 0 || site.logins != 4 {
		t.Fatalf("fresh download = %v, sign-ins %d", err, site.logins)
	}
	for id, want := range map[string]error{"0": ErrInvalid, "01": ErrInvalid, "1&x=1": ErrInvalid, "../1": ErrInvalid, "404": ErrNotFound, "429": ErrRateLimited} {
		if _, err := open("reader", "secret-pass").Download(ctx, id); !errors.Is(err, want) {
			t.Errorf("download %q = %v", id, err)
		}
	}
	if _, err := open("reader", "secret-pass").Download(ctx, "888"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Errorf("page download = %v", err)
	}
	if site.logins != 4 {
		t.Fatalf("sign-ins = %d", site.logins)
	}
}

func TestTitulkyRejectsBadCredentialsAndAccountsWithoutVIP(t *testing.T) {
	site, _, open := newTestTitulky(t)
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"cs"}}
	if _, err := open("reader", "wrong-pass").Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "username or password") || strings.Contains(err.Error(), "wrong-pass") {
		t.Fatalf("bad credentials = %v", err)
	}
	// Refused credentials are not tried again by searches until they change or a Test runs.
	before := len(site.requests)
	if _, err := open("reader", "wrong-pass").Search(ctx, query); !errors.Is(err, ErrNotConfigured) || len(site.requests) != before {
		t.Fatalf("search after rejection = %v, requests %v", err, site.requests[before:])
	}
	if _, err := open("limited", "secret-pass").Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "VIP") {
		t.Fatalf("restricted account = %v", err)
	}
	before = len(site.requests)
	if _, err := open("limited", "secret-pass").Download(ctx, "101"); !errors.Is(err, ErrNotConfigured) || len(site.requests) != before {
		t.Fatalf("download after restriction = %v", err)
	}
	// VIP access that lapses during a session pauses further requests the same way.
	site.expiredVIP = true
	if _, err := open("reader", "secret-pass").Search(ctx, query); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "VIP") {
		t.Fatalf("expired VIP = %v", err)
	}
	site.expiredVIP = false
	before = len(site.requests)
	if _, err := open("reader", "secret-pass").Search(ctx, query); !errors.Is(err, ErrNotConfigured) || len(site.requests) != before {
		t.Fatalf("search after expired VIP = %v", err)
	}
	if _, err := open("reader", "secret-pass").Test(ctx); err != nil {
		t.Fatalf("test after renewal = %v", err)
	}
	provider, err := newTitulky(Provider{ID: "titulky", Type: providerTypeTitulky, Settings: map[string]string{"endpoint": "http://titulky.example", "username": "reader", "password": "secret-pass"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	logins := site.logins
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) || site.logins != logins {
		t.Fatalf("plain HTTP site = %v", err)
	}
	if _, err := open("", "").Test(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing credentials = %v", err)
	}
}

func TestTitulkyDownloadsAnApprovedReleaseUnattended(t *testing.T) {
	for _, tc := range []struct {
		wanted, language, installed string
	}{
		{"movie-1", "cs", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].cs.srt"},
		{"episode-1", "cs", "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.cs.srt"},
		// Slovak lists only a season pack, which stays manual.
		{"episode-1", "sk", ""},
	} {
		t.Run(tc.wanted+"-"+tc.language, func(t *testing.T) {
			site, server, _ := newTestTitulky(t)
			fixture := newServiceFixture(t, nil)
			ctx := context.Background()
			kind := KindMovie
			if tc.wanted == "episode-1" {
				kind = KindEpisode
				fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2011, SeriesID: "series-1",
					SeriesTitle: "Show Name", SeriesIMDbID: "tt7654321", Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.mkv", Size: 17}))
				if _, err := fixture.service.Scan(ctx); err != nil {
					t.Fatal(err)
				}
			}
			setProviders(t, fixture.service, Provider{ID: "titulky", Name: "Titulky.com", Type: providerTypeTitulky, Enabled: true, Settings: map[string]string{"endpoint": server.URL, "username": "reader", "password": "secret-pass"}})
			if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: tc.language}}}); err != nil {
				t.Fatal(err)
			}
			cfg, err := fixture.service.store.Config(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cfg.AutoDownload = true
			fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: kind, VideoID: tc.wanted, Language: tc.language})
			jobs, err := fixture.service.Jobs(ctx, true, 10)
			if tc.installed == "" {
				if err != nil || len(jobs) != 0 {
					t.Fatalf("queued jobs = %+v, %v", jobs, err)
				}
				return
			}
			if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
				t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, site.requests)
			}
			// The queued job runs as after a restart, with no cached session.
			titulkySessions.Clear()
			fixture.service.execute(ctx, jobs[0])
			// The approved, release-matching row is the one fetched, not the unapproved row with the same release.
			want := "GET /download.php?id=" + map[string]string{"movie-1": "101", "episode-1": "301"}[tc.wanted]
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" || site.logins != 2 || site.requests[len(site.requests)-1] != want {
				t.Fatalf("job = %+v, %v, sign-ins %d %v", stored, err, site.logins, site.requests)
			}
			if data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed)); err != nil || string(data) != titulkySRT {
				entries, _ := os.ReadDir(filepath.Dir(filepath.Join(fixture.root, tc.installed)))
				t.Fatalf("installed = %q, %v, %v", data, err, entries)
			}
		})
	}
}
