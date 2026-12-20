package subtitles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

const pipocasSRT = "1\n00:00:01,000 --> 00:00:02,000\nOlá.\n"

// pipocasSite is an invented site in the shape of Pipocas.tv: a token sign-in form, members-only pages and a cookie session.
type pipocasSite struct {
	t        *testing.T
	mu       sync.Mutex
	requests []string
	logins   int
	sessions map[string]bool
	// action overrides the sign-in form's target.
	action string
}

func (s *pipocasSite) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

func (s *pipocasSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	cookie, _ := r.Cookie("pipocas_session")
	signedIn := cookie != nil && s.sessions[cookie.Value]
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	link := func(href, text string) string {
		return `<a class="text-dark no-decoration" href="` + href + `">` + text + `</a>`
	}
	switch {
	case r.URL.Path == "/login" && r.Method == http.MethodGet:
		action := s.action
		if action == "" {
			action = "http://" + r.Host + "/login"
		}
		fmt.Fprintf(w, `<meta name="csrf-token" content="csrf0123456789abcdefXYZ"><form method="POST" action="%s"><input type="hidden" name="_token" value="csrf0123456789abcdefXYZ">
<input type="text" name="username"><input type="password" name="password"><input type="checkbox" name="remember"></form><a href="/register">Cria uma conta</a>`, action)
	case r.URL.Path == "/login":
		if r.FormValue("_token") != "csrf0123456789abcdefXYZ" || r.URL.RawQuery != "" {
			s.t.Errorf("sign-in form = %v %q", r.PostForm, r.URL.RawQuery)
		}
		if r.FormValue("password") == "maintenance" {
			http.SetCookie(w, &http.Cookie{Name: "pipocas_session", Value: "guest", Path: "/"})
			w.Write([]byte("<p>Temporarily unavailable</p>"))
			return
		}
		if r.FormValue("username") != "reader" || r.FormValue("password") != "secret-pass" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		s.logins++
		value := fmt.Sprintf("member-%d", s.logins)
		s.sessions[value] = true
		http.SetCookie(w, &http.Cookie{Name: "pipocas_session", Value: value, Path: "/"})
		http.Redirect(w, r, "/", http.StatusFound)
	case !signedIn:
		http.Redirect(w, r, "/login", http.StatusFound)
	case r.URL.Path == "/":
		w.Write([]byte(`<a href="/logout">Sair</a>`))
	case r.URL.Path == "/legendas":
		query := r.URL.Query()
		if query.Get("t") != "rel" || query.Get("page") != "1" {
			s.t.Errorf("search query = %q", r.URL.RawQuery)
		}
		if query.Get("l") == "ingles" {
			for id := 401; id <= 412; id++ {
				w.Write([]byte(link(fmt.Sprintf("/legendas/info/%d", id), "Film")))
			}
			return
		}
		w.Write([]byte(map[string]string{
			"portugues#Film": link("/legendas/info/101", "Film") + link("/legendas/info/102", "Film") + link("/legendas/info/104", "Film") +
				link("/legendas/info/105", "Film") + link("/legendas/info/106", "Film") + link("https://example.invalid/legendas/info/107", "Film") +
				link("/legendas/info/../108", "Film") + link("/legendas/info/101", "Film"),
			"brasileiro#Film": link("http://"+r.Host+"/legendas/info/201", "Film") + link("/legendas/info/105", "Film"),
			"espanhol#Film":   link("/legendas/info/106", "Film"),
			"portugues#Show Name S02E03": link("/legendas/info/301", "Show") + link("/legendas/info/302", "Show") +
				link("/legendas/info/303", "Show") + link("/legendas/info/304", "Show") + link("/legendas/info/305", "Show"),
		}[query.Get("l")+"#"+query.Get("s")]))
	case strings.HasPrefix(r.URL.Path, "/legendas/info/"):
		id := strings.TrimPrefix(r.URL.Path, "/legendas/info/")
		release, download := map[string]string{
			"101": "Film.2020.1080p.WEB-DL.H264-GRP", "102": "Film.1984.DVDRip.XviD-OLD", "104": "Film.2020.720p.BluRay.x264-OFF",
			"105": "Film.2020.1080p.WEB-DL.H264-GRP", "106": "Film.1080p.WEB-DL.H264-NOYEAR", "201": "Film.2020.1080p.WEB-DL.H264-GRP",
			"301": "Show.Name.S02E03.720p.HDTV.x264-OTHER", "302": "Show.Name.S02E04.720p.HDTV.x264-OTHER",
			"303": "Show.Name.S02.1080p.WEB.H264-PACK", "304": "Other.Show.S02E03.720p.HDTV.x264-OTHER",
			"305": "Show.Name.1990.S02E03.720p.HDTV.x264-OTHER",
		}[id], "/legendas/download/f"+id
		if id == "104" {
			download = "https://example.invalid/legendas/download/f104"
		}
		fmt.Fprintf(w, `<h3 class="title">Legenda <span class="font-normal"> %s </span></h3><span class="hits hits-pd"><div>1.234</div></span><a href="%s">Download</a>`, release, download)
	case r.URL.Path == "/legendas/download/f101" || r.URL.Path == "/legendas/download/f301":
		w.Header().Set("Content-Type", "application/zip")
		w.Write(zipArchive(s.t, archiveMember{name: "legenda.srt", data: []byte(pipocasSRT)}))
	case r.URL.Path == "/legendas/download/f201" || r.URL.Path == "/legendas/download/f105":
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL.H264-GRP.srt"`)
		w.Write([]byte(pipocasSRT))
	case r.URL.Path == "/legendas/download/gone-page":
		w.Write([]byte(`<p>Legenda removida</p>`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newTestPipocas(t *testing.T, password string) (*pipocasSite, *httptest.Server, func() *pipocas) {
	t.Helper()
	fastLimiters(t)
	site := &pipocasSite{t: t, sessions: map[string]bool{}}
	server := httptest.NewServer(site)
	t.Cleanup(server.Close)
	return site, server, func() *pipocas {
		provider, err := newPipocas(Provider{ID: "pipocas", Name: "Pipocas.tv", Type: providerTypePipocas,
			Settings: map[string]string{"endpoint": server.URL, "username": "reader", "password": password}}, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
}

func TestPipocasSearchesMoviesAndEpisodesInOneSession(t *testing.T) {
	site, _, open := newTestPipocas(t, "secret-pass")
	provider := open()
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"pt", "pt-BR"}})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range results {
		got = append(got, fmt.Sprintf("%s %s %s %s %v %d", r.FileID, r.SubtitleID, r.Language, r.MatchedBy, r.verifiedOnly, r.Downloads))
	}
	// A wrong year, an off-site download link and a subtitle listed under both Portuguese filters are left out.
	want := []string{"f101 101 pt-PT id false 1234", "f201 201 pt-BR id false 1234", "f106 106 pt-PT title true 1234"}
	if !slices.Equal(got, want) {
		t.Fatalf("results = %v, requests %v", got, site.requests)
	}
	results, err = open().Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Year: 2011, Season: 2, Episode: 3, Languages: []string{"pt-PT"}})
	if err != nil || len(results) != 2 || results[0].FileID != "f301" || results[0].MatchedBy != matchID ||
		results[1].FileID != "f303" || !results[1].verifiedOnly || site.logins != 1 {
		t.Fatalf("episode results = %+v, %v, sign-ins %d", results, err, site.logins)
	}
	if detail := slices.DeleteFunc(slices.Clone(site.requests), func(r string) bool { return !strings.Contains(r, "/info/") }); len(detail) != 10 {
		t.Fatalf("subtitle pages opened = %v", detail)
	}
	before := len(site.requests)
	results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en", "pt-BR"}})
	if err != nil || len(site.requests)-before != 2+pipocasDetails || !slices.Contains(resultIDs(results), "f201") {
		t.Fatalf("long listing = %v, %v, requests %v", resultIDs(results), err, site.requests[before:])
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en-US", "fr"}}); err != nil || len(results) != 0 {
		t.Fatalf("unsupported languages = %+v, %v", results, err)
	}
}

func TestPipocasLanguageFilters(t *testing.T) {
	for wanted, want := range map[string]string{"pt": "portugues", "pt-PT": "portugues", "pt-BR": "brasileiro", "en": "ingles", "es": "espanhol", "es-MX": "", "en-GB": ""} {
		got := ""
		for _, language := range pipocasWanted([]string{wanted}) {
			got += language.site
		}
		if got != want {
			t.Errorf("%s = %q, want %q", wanted, got, want)
		}
	}
}

func TestPipocasSignsInAgainWhenTheSessionEndsAndDownloadsFromAFreshClient(t *testing.T) {
	site, _, open := newTestPipocas(t, "secret-pass")
	ctx := context.Background()
	if message, err := open().Test(ctx); err != nil || message != "Signed in to Pipocas.tv" {
		t.Fatalf("test = %q, %v", message, err)
	}
	site.expire()
	downloaded, err := open().Download(ctx, "f201")
	if err != nil || string(downloaded.Data) != pipocasSRT || downloaded.FileName != "Film.2020.1080p.WEB-DL.H264-GRP.srt" || site.logins != 2 {
		t.Fatalf("download = %+v, %v, sign-ins %d", downloaded, err, site.logins)
	}
	pipocasSessions.Clear()
	if downloaded, err := open().Download(ctx, "f101"); err != nil || len(downloaded.Data) == 0 || site.logins != 3 {
		t.Fatalf("fresh download = %v, sign-ins %d", err, site.logins)
	}
	for id, want := range map[string]error{"../f101": ErrInvalid, "f1?x=1": ErrInvalid, "missing": ErrNotFound} {
		if _, err := open().Download(ctx, id); !errors.Is(err, want) {
			t.Errorf("download %q = %v", id, err)
		}
	}
	if _, err := open().Download(ctx, "gone-page"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Errorf("page download = %v", err)
	}
}

func TestPipocasRejectsBadCredentialsAndUnsafeForms(t *testing.T) {
	_, _, unavailable := newTestPipocas(t, "maintenance")
	if _, err := unavailable().Test(context.Background()); err == nil {
		t.Fatal("a maintenance page was accepted as a signed-in session")
	}
	site, server, open := newTestPipocas(t, "wrong-pass")
	ctx := context.Background()
	if _, err := open().Test(ctx); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "wrong-pass") {
		t.Fatalf("bad credentials = %v", err)
	}
	// Rejected credentials are not tried again by searches until they change or a Test runs.
	before := len(site.requests)
	if _, err := open().Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"pt"}}); !errors.Is(err, ErrNotConfigured) || len(site.requests) != before {
		t.Fatalf("search after rejection = %v, requests %v", err, site.requests[before:])
	}
	site.action = "https://example.invalid/login"
	provider, err := newPipocas(Provider{ID: "pipocas", Type: providerTypePipocas, Settings: map[string]string{"endpoint": server.URL, "username": "reader", "password": "secret-pass"}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Test(ctx); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("off-site form = %v", err)
	}
	provider, err = newPipocas(Provider{ID: "pipocas", Type: providerTypePipocas, Settings: map[string]string{"endpoint": "http://pipocas.example", "username": "reader", "password": "secret-pass"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) || site.logins != 0 {
		t.Fatalf("plain HTTP site = %v", err)
	}
}

func TestPipocasDownloadsAnExactReleaseUnattended(t *testing.T) {
	for _, tc := range []struct {
		wanted, language, installed string
	}{
		{"movie-1", "pt-BR", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].pt-BR.srt"},
		{"episode-1", "pt", "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.pt.srt"},
		// Spanish lists only a release without the year, which stays manual.
		{"movie-1", "es", ""},
	} {
		t.Run(tc.wanted+"-"+tc.language, func(t *testing.T) {
			site, server, _ := newTestPipocas(t, "secret-pass")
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
			setProviders(t, fixture.service, Provider{ID: "pipocas", Name: "Pipocas.tv", Type: providerTypePipocas, Enabled: true, Settings: map[string]string{"endpoint": server.URL, "username": "reader", "password": "secret-pass"}})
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
			pipocasSessions.Clear()
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" || site.logins != 2 {
				t.Fatalf("job = %+v, %v, sign-ins %d %v", stored, err, site.logins, site.requests)
			}
			if data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed)); err != nil || string(data) != pipocasSRT {
				entries, _ := os.ReadDir(filepath.Dir(filepath.Join(fixture.root, tc.installed)))
				t.Fatalf("installed = %q, %v, %v", data, err, entries)
			}
		})
	}
}
