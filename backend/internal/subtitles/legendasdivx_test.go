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

	"golang.org/x/text/encoding/charmap"
)

const (
	legendasDivxSRT       = "1\n00:00:01,000 --> 00:00:02,000\nOlá.\n"
	legendasDivxTestSID   = "0123456789abcdef0123456789abcdef"
	legendasDivxTestToken = "phpbb3_x7k"
)

// legendasDivxSite is an invented site in the shape of LegendasDivx: a phpBB sign-in form, members-only search
// and download pages in ISO-8859-15, and a daily search counter.
type legendasDivxSite struct {
	t        *testing.T
	mu       sync.Mutex
	requests []string
	logins   int
	sessions map[string]bool
	counter  int
	// action and sid override the sign-in form's target and session ID.
	action, sid string
}

func (s *legendasDivxSite) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

func legendasDivxBox(lid, flag, fps, description string) string {
	href := lid
	if !strings.Contains(lid, "?") {
		href = "?name=Downloads&amp;d_op=getit&amp;lid=" + lid
	}
	return `<div class="sub_box"><div class="sub_header"><a href="#">uploader</a></div><table><tr><th>Hits:</th><td> 1234 </td>
<th>Idioma:</th><td><img src="/modules/Downloads/img/` + flag + `.gif"></td><th>Frame Rate:</th><td>` + fps + `</td></tr>
<tr><td class="td_desc brd_up">` + description + `</td></tr></table><div class="sub_footer"><a class="sub_download" href="` + href + `">Baixar</a></div></div>`
}

func (s *legendasDivxSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	cookie, _ := r.Cookie(legendasDivxTestToken + "_sid")
	signedIn := cookie != nil && s.sessions[cookie.Value]
	latin := func(page string) {
		w.Header().Set("Content-Type", "text/html; charset=iso-8859-15")
		encoded, err := charmap.ISO8859_15.NewEncoder().String(page)
		if err != nil {
			s.t.Fatal(err)
		}
		w.Write([]byte(encoded))
	}
	loginForm := func() {
		http.SetCookie(w, &http.Cookie{Name: legendasDivxTestToken + "_u", Value: "1", Path: "/"})
		sid := s.sid
		if sid == "" {
			sid = legendasDivxTestSID
		}
		action := s.action
		if action == "" {
			action = "./ucp.php?mode=login&amp;sid=" + sid
		}
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		fmt.Fprintf(w, `<form method="post" action="%s"><input type="text" name="username"><input type="password" name="password">
<input type="checkbox" name="autologin"><input type="checkbox" name="viewonline"><input type="hidden" name="redirect" value="./ucp.php?mode=login">
<input type="hidden" name="sid" value="%s"><input type="hidden" name="redirect" value="index.php"><input type="submit" name="login" value="Entrar"></form>`, action, sid)
	}
	query := r.URL.Query()
	switch {
	case r.URL.Path == "/forum/ucp.php" && r.Method == http.MethodGet:
		loginForm()
	case r.URL.Path == "/forum/ucp.php":
		r.ParseForm()
		if query.Get("mode") != "login" || r.PostForm.Get("sid") != legendasDivxTestSID || r.PostForm.Get("login") != "Entrar" ||
			!slices.Equal(r.PostForm["redirect"], []string{"./ucp.php?mode=login", "index.php"}) || r.PostForm.Has("autologin") {
			s.t.Errorf("sign-in form = %v %q", r.PostForm, r.URL.RawQuery)
		}
		if r.PostForm.Get("username") != "reader" || r.PostForm.Get("password") != "secret-pass" {
			loginForm()
			return
		}
		s.logins++
		value := fmt.Sprintf("member-%d", s.logins)
		s.sessions[value] = true
		http.SetCookie(w, &http.Cookie{Name: legendasDivxTestToken + "_u", Value: "4242", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: legendasDivxTestToken + "_sid", Value: value, Path: "/"})
		http.Redirect(w, r, "/forum/index.php", http.StatusFound)
	case r.URL.Path == "/forum/index.php":
		w.Write([]byte(`<a href="./ucp.php?mode=logout">Sair</a>`))
	case r.URL.Path != "/modules.php":
		w.WriteHeader(http.StatusNotFound)
	case !signedIn:
		latin(`<p>Para continuar faça o login.</p>`)
	case query.Get("d_op") == "getit":
		switch query.Get("lid") {
		case "101", "301":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(s.t, archiveMember{name: "legenda.srt", data: []byte(legendasDivxSRT)}))
		case "201", "108":
			if query.Get("lid") == "201" && query.Get("username") != "reader" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL.H264-GRP.srt"`)
			w.Write([]byte(legendasDivxSRT))
		case "777":
			latin(`<p>Limite de downloads diário atingido.</p><a href="/forum/ucp.php?mode=logout">Sair</a>`)
		case "888":
			latin(`<p>Legenda removida.</p><a href="/forum/ucp.php?mode=logout">Sair</a>`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	default:
		if query.Get("name") != "Downloads" || query.Get("file") != "jz" {
			s.t.Errorf("search query = %q", r.URL.RawQuery)
		}
		key := query.Get("d_op") + "|" + query.Get("op") + "|" + query.Get("faz") + "|" + query.Get("query") + "|" +
			query.Get("form_cat") + query.Get("idioma") + "|" + query.Get("temporada") + "|" + query.Get("episodio") + "|" + query.Get("imdb")
		page, ok := map[string]string{
			"search|_jz00||tt0133093|28|||": legendasDivxBox("101", "portugal", "23,976", "Film.2020.1080p.WEB-DL.H264-GRP<br />Legenda revista à mão") +
				legendasDivxBox("102", "portugal", "23.976", "Film.1984.DVDRip.XviD-OLD") +
				legendasDivxBox("103", "portugal", "23.976", "   <br>  Sincronizada para a versão BluRay") +
				legendasDivxBox("https://example.invalid/modules.php?name=Downloads&amp;d_op=getit&amp;lid=104", "portugal", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP") +
				legendasDivxBox("?name=Downloads&amp;d_op=getit&amp;lid=105&amp;sid=abc", "portugal", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP") +
				legendasDivxBox("?name=Downloads&amp;d_op=delete&amp;lid=106", "portugal", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP") +
				legendasDivxBox("107", "spain", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP") +
				legendasDivxBox("108", "portugal", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP") +
				legendasDivxBox("109", "portugal", "25.000", "Film.2020.1080p.WEB-DL.H264-GRP"),
			"search|_jz00||tt0133093|29|||": legendasDivxBox("/modules.php?name=Downloads&amp;d_op=getit&amp;lid=201&amp;username=reader", "brazil", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP") +
				legendasDivxBox("?name=Downloads&amp;d_op=getit&amp;lid=108&amp;username=reader", "brazil", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP") +
				legendasDivxBox("?name=Downloads&amp;d_op=getit&amp;lid=202&amp;username=other", "brazil", "23.976", "Film.2020.1080p.WEB-DL.H264-GRP"),
			"jz_00||pesquisa_episodio||28|2|3|7654321": legendasDivxBox("301", "portugal", "23.976", "Legenda para Show.Name.S02E03.720p.HDTV.x264-OTHER<br>Corrigida para S02E03<br>2024-03-15") +
				legendasDivxBox("302", "portugal", "23.976", "Show.Name.S02E04.720p.HDTV.x264-OTHER") +
				legendasDivxBox("303", "portugal", "23.976", "Show.Name.S02.1080p.WEB.H264-PACK") +
				legendasDivxBox("304", "portugal", "23.976", "Show.Name.S02E03.720p.HDTV.x264-OTHER<br>Show.Name.S02E04"),
			"jz_00||pesquisa_episodio||29|2|3|7654321": legendasDivxBox("303", "brazil", "23.976", "Show.Name.S02.1080p.WEB.H264-PACK"),
			`search|_jz00||"show name" s02e03|28|2|3|`: legendasDivxBox("301", "portugal", "23.976", "Legenda para Show.Name.S02E03.720p.HDTV.x264-OTHER") +
				legendasDivxBox("305", "portugal", "23.976", "Other Show S02E03 720p"),
			"search|_jz00||Unknown|28|||": `<p>A legenda não foi encontrada.</p>`,
		}[key]
		if !ok {
			latin(`<p>Manutenção</p><a href="/forum/ucp.php?mode=logout">Sair</a>`)
			return
		}
		s.counter++
		latin(fmt.Sprintf("<html><body><a href=\"/forum/ucp.php?mode=logout\">Sair</a>%s<!--pesquisas: %d--></body></html>", page, s.counter))
	}
}

func newTestLegendasDivx(t *testing.T, password string) (*legendasDivxSite, *httptest.Server, func() *legendasDivx) {
	t.Helper()
	fastLimiters(t)
	site := &legendasDivxSite{t: t, sessions: map[string]bool{}}
	server := httptest.NewServer(site)
	t.Cleanup(server.Close)
	return site, server, func() *legendasDivx {
		provider, err := newLegendasDivx(Provider{ID: "legendasdivx", Name: "LegendasDivx", Type: providerTypeLegendasDivx,
			Settings: map[string]string{"endpoint": server.URL, "username": "reader", "password": password}}, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
}

func TestLegendasDivxSearchesMoviesAndEpisodesInOneSession(t *testing.T) {
	site, _, open := newTestLegendasDivx(t, "secret-pass")
	ctx := context.Background()
	movie := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"pt", "pt-BR"}, Video: videoRelease{FPS: 23.976}}
	results, err := open().Search(ctx, movie)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range results {
		got = append(got, fmt.Sprintf("%s %s %s %v %d %.3f %s", r.FileID, r.Language, r.MatchedBy, r.verifiedOnly, r.Downloads, r.FPS, r.Release))
	}
	// Another year, off-site, token-carrying or other-operation links, an unknown flag and a subtitle under both
	// languages are left out; a description without the release and a wrong frame rate stay manual.
	want := []string{
		"101 pt-PT id false 1234 23.976 Film.2020.1080p.WEB-DL.H264-GRP",
		"103 pt-PT title true 1234 23.976 Sincronizada para a versão BluRay",
		"109 pt-PT title true 1234 25.000 Film.2020.1080p.WEB-DL.H264-GRP",
		"u201 pt-BR id false 1234 23.976 Film.2020.1080p.WEB-DL.H264-GRP",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("results = %v, requests %v", got, site.requests)
	}
	episode := SearchQuery{Type: KindEpisode, ParentIMDbID: "tt7654321", Query: "Show Name", Year: 2011, Season: 2, Episode: 3, Languages: []string{"pt-PT"}}
	results, err = open().Search(ctx, episode)
	if err != nil || len(results) != 2 || results[0].FileID != "301" || results[0].MatchedBy != matchID || results[1].FileID != "303" || !results[1].verifiedOnly {
		t.Fatalf("episode results = %+v, %v", results, err)
	}
	episode.ParentIMDbID = ""
	if results, err = open().Search(ctx, episode); err != nil || len(results) != 1 || results[0].FileID != "301" || results[0].MatchedBy != matchID {
		t.Fatalf("episode title results = %+v, %v", results, err)
	}
	if results, err = open().Search(ctx, SearchQuery{Type: KindMovie, Query: "Unknown", Year: 2020, Languages: []string{"pt-PT"}}); err != nil || len(results) != 0 {
		t.Fatalf("empty search = %+v, %v", results, err)
	}
	if _, err = open().Search(ctx, SearchQuery{Type: KindMovie, Query: "Broken", Year: 2020, Languages: []string{"pt-PT"}}); err == nil || !strings.Contains(err.Error(), "unexpected") {
		t.Fatalf("unexpected page = %v", err)
	}
	before := len(site.requests)
	if results, err := open().Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en", "es"}}); err != nil || len(results) != 0 || len(site.requests) != before {
		t.Fatalf("unsupported languages = %+v, %v", results, err)
	}
	if site.logins != 1 {
		t.Fatalf("sign-ins = %d", site.logins)
	}
	// Near the site's daily limit the page's results are kept, including one no other language lists, and no further language is searched.
	site.counter = legendasDivxSearchLimit - 1
	before = len(site.requests)
	results, err = open().Search(ctx, movie)
	if !errors.Is(err, ErrQuota) || len(results) != 4 || len(site.requests)-before != 1 {
		t.Fatalf("search limit = %v, %v, requests %v", resultIDs(results), err, site.requests[before:])
	}
}

func TestLegendasDivxSignsInAgainWhenTheSessionEndsAndDownloadsFromAFreshClient(t *testing.T) {
	site, _, open := newTestLegendasDivx(t, "secret-pass")
	ctx := context.Background()
	if message, err := open().Test(ctx); err != nil || message != "Signed in to LegendasDivx" {
		t.Fatalf("test = %q, %v", message, err)
	}
	site.expire()
	downloaded, err := open().Download(ctx, "u201")
	if err != nil || string(downloaded.Data) != legendasDivxSRT || downloaded.FileName != "Film.2020.1080p.WEB-DL.H264-GRP.srt" || site.logins != 2 {
		t.Fatalf("download = %+v, %v, sign-ins %d", downloaded, err, site.logins)
	}
	legendasDivxSessions.Clear()
	if downloaded, err := open().Download(ctx, "101"); err != nil || len(downloaded.Data) == 0 || site.logins != 3 {
		t.Fatalf("fresh download = %v, sign-ins %d", err, site.logins)
	}
	for id, want := range map[string]error{"0": ErrInvalid, "1?x=1": ErrInvalid, "../1": ErrInvalid, "404": ErrNotFound, "777": ErrQuota} {
		if _, err := open().Download(ctx, id); !errors.Is(err, want) {
			t.Errorf("download %q = %v", id, err)
		}
	}
	if _, err := open().Download(ctx, "888"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Errorf("page download = %v", err)
	}
	if site.logins != 3 {
		t.Fatalf("sign-ins = %d", site.logins)
	}
}

func TestLegendasDivxRejectsBadCredentialsAndUnsafeForms(t *testing.T) {
	site, server, open := newTestLegendasDivx(t, "wrong-pass")
	ctx := context.Background()
	if _, err := open().Test(ctx); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "wrong-pass") {
		t.Fatalf("bad credentials = %v", err)
	}
	// Rejected credentials are not tried again by searches until they change or a Test runs.
	before := len(site.requests)
	if _, err := open().Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"pt"}}); !errors.Is(err, ErrNotConfigured) || len(site.requests) != before {
		t.Fatalf("search after rejection = %v, requests %v", err, site.requests[before:])
	}
	good := func() *legendasDivx {
		provider, err := newLegendasDivx(Provider{ID: "legendasdivx", Type: providerTypeLegendasDivx, Settings: map[string]string{"endpoint": server.URL, "username": "reader", "password": "secret-pass"}}, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
	site.action = "https://example.invalid/forum/ucp.php?mode=login"
	if _, err := good().Test(ctx); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("off-site form = %v", err)
	}
	site.action, site.sid = "", "short"
	if _, err := good().Test(ctx); err == nil || !strings.Contains(err.Error(), "session ID") {
		t.Fatalf("form without a session ID = %v", err)
	}
	provider, err := newLegendasDivx(Provider{ID: "legendasdivx", Type: providerTypeLegendasDivx, Settings: map[string]string{"endpoint": "http://legendasdivx.example", "username": "reader", "password": "secret-pass"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) || site.logins != 0 {
		t.Fatalf("plain HTTP site = %v", err)
	}
}

func TestLegendasDivxDownloadsAnExactReleaseUnattended(t *testing.T) {
	for _, tc := range []struct {
		wanted, language, installed string
	}{
		{"movie-1", "pt-BR", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].pt-BR.srt"},
		{"episode-1", "pt", "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.pt.srt"},
		// Brazilian Portuguese lists only a season pack, which stays manual.
		{"episode-1", "pt-BR", ""},
	} {
		t.Run(tc.wanted+"-"+tc.language, func(t *testing.T) {
			site, server, _ := newTestLegendasDivx(t, "secret-pass")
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
			setProviders(t, fixture.service, Provider{ID: "legendasdivx", Name: "LegendasDivx", Type: providerTypeLegendasDivx, Enabled: true, Settings: map[string]string{"endpoint": server.URL, "username": "reader", "password": "secret-pass"}})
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
			legendasDivxSessions.Clear()
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" || site.logins != 2 {
				t.Fatalf("job = %+v, %v, sign-ins %d %v", stored, err, site.logins, site.requests)
			}
			if data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed)); err != nil || string(data) != legendasDivxSRT {
				entries, _ := os.ReadDir(filepath.Dir(filepath.Join(fixture.root, tc.installed)))
				t.Fatalf("installed = %q, %v, %v", data, err, entries)
			}
		})
	}
}
