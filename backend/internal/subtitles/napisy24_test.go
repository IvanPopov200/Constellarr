package subtitles

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const polishSRT = "1\n00:00:01,000 --> 00:00:02,000\nZażółć gęślą jaźń.\n"

// napisy24Site serves the synthetic pages: anonymous search, a cookie session per sign-in, and downloads only for signed-in sessions.
type napisy24Site struct {
	t        *testing.T
	mu       sync.Mutex
	requests []string
	logins   int
	// action overrides the sign-in form's target.
	action string
}

func (s *napisy24Site) page(w http.ResponseWriter, r *http.Request, name string) {
	data, err := os.ReadFile(filepath.Join("testdata", "napisy24", name))
	if err != nil {
		s.t.Fatal(err)
	}
	site := "http://" + r.Host
	page := strings.ReplaceAll(string(data), "SITE/cb-login", cmp.Or(s.action, site+"/cb-login"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(strings.ReplaceAll(page, "SITE", site)))
}

func (s *napisy24Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	s.mu.Unlock()
	session, _ := r.Cookie("sess")
	signedIn := session != nil && strings.HasPrefix(session.Value, "user-")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/szukaj":
		if err := r.ParseMultipartForm(1 << 20); err != nil || r.FormValue("send") != "Szukaj" || session != nil {
			s.t.Errorf("search form = %v, %v, cookie %v", r.MultipartForm, err, session)
		}
		switch r.FormValue("search") {
		case "Film":
			s.page(w, r, "search_movie.html")
		case "Show S02E03":
			s.page(w, r, "search_episode.html")
		default:
			s.t.Errorf("search phrase %q", r.FormValue("search"))
		}
	case r.Method == http.MethodGet && r.URL.Path == "/":
		if signedIn {
			s.page(w, r, "signed_in.html")
			return
		}
		s.mu.Lock()
		s.logins++
		http.SetCookie(w, &http.Cookie{Name: "sess", Value: "anon-" + string(rune('0'+s.logins)), Path: "/"})
		s.mu.Unlock()
		s.page(w, r, "home.html")
	case r.Method == http.MethodPost && r.URL.Path == "/cb-login":
		r.ParseForm()
		if session == nil || r.PostForm.Get("op2") != "login" || r.PostForm.Get("0123456789abcdef0123456789abcdef") != "1" || r.PostForm.Get("username") != "reader" {
			s.t.Errorf("sign-in form = %v, cookie %v", r.PostForm, session)
		}
		if r.PostForm.Get("passwd") != "secret-pass" {
			s.page(w, r, "home.html")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "sess", Value: "user-" + session.Value, Path: "/"})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case r.URL.Path == "/download" && !signedIn:
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("<html>Zaloguj się</html>"))
	case r.URL.RawQuery == "napisId=101&typ=sru":
		w.Write(zipArchive(s.t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(polishSRT)}))
	case r.URL.RawQuery == "napisId=201&typ=sru":
		w.Header().Set("Content-Disposition", `attachment; filename="Show.2x03.srt"`)
		w.Write([]byte(polishSRT))
	case r.URL.RawQuery == "napisId=301&typ=sru":
		s.page(w, r, "home.html")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newTestNapisy24(t *testing.T, password string) (*napisy24, *napisy24Site) {
	t.Helper()
	fastLimiters(t)
	site := &napisy24Site{t: t}
	server := httptest.NewServer(site)
	t.Cleanup(server.Close)
	provider, err := newNapisy24(Provider{ID: "napisy24", Name: "Napisy24", Type: providerTypeNapisy24, Settings: map[string]string{"username": "reader", "password": password, "endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider, site
}

func TestNapisy24KeepsTitlesAndEpisodesExact(t *testing.T) {
	provider, site := newTestNapisy24(t, "secret-pass")
	ctx := context.Background()
	movie := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"pl", "en-US"}, Video: videoRelease{Details: quality.Parse("Film.2020.1080p.WEB-DL.H264-GRP")}}
	results, err := provider.Search(ctx, movie)
	if err != nil || len(results) != 2 {
		t.Fatalf("movie = %+v, %v", results, err)
	}
	if first := results[0]; first.FileID != "101" || first.Language != "pl" || first.MatchedBy != matchID || first.verifiedOnly || first.Release != "1080p.WEB-DL.H264-GRP" || first.FPS != 23.976 || first.Format != "srt" {
		t.Fatalf("movie by IMDb = %+v", first)
	}
	if second := results[1]; second.FileID != "102" || second.Language != "en" || second.MatchedBy != matchTitle || !second.verifiedOnly {
		t.Fatalf("movie by title and year = %+v", second)
	}
	// Without the video's IMDb ID, rows for other IMDb titles of the same name and year stay title matches.
	if polish, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"pl"}}); err != nil || len(polish) != 2 || polish[0].FileID != "101" || polish[1].FileID != "108" || polish[0].MatchedBy != matchTitle || polish[1].MatchedBy != matchTitle {
		t.Fatalf("Polish only, no IMDb = %+v, %v", polish, err)
	}
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Query: "Show", Season: 2, Episode: 3, Languages: []string{"pl", "en"}, VideoName: "Show.S02E03.720p.HDTV-GRP", Video: videoRelease{Details: quality.Parse("Show.S02E03.720p.HDTV-GRP")}})
	if err != nil || len(episode) != 2 || episode[0].FileID != "201" || episode[0].MatchedBy != matchID || episode[0].Release != "720p.HDTV-GRP" || episode[1].FileID != "206" || episode[1].MatchedBy != matchTitle {
		t.Fatalf("episode = %+v, %v", episode, err)
	}
	before := len(site.requests)
	for _, query := range []SearchQuery{
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"de"}},
		{Type: KindEpisode, Query: "Show", Languages: []string{"pl"}},
		{Type: KindMovie, Year: 2020, Languages: []string{"pl"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("%+v = %+v, %v", query, results, err)
		}
	}
	if len(site.requests) != before {
		t.Fatalf("unsearchable queries sent %v", site.requests[before:])
	}
}

func TestNapisy24SignsInPerDownloadAndRejectsPages(t *testing.T) {
	provider, site := newTestNapisy24(t, "secret-pass")
	ctx := context.Background()
	if message, err := provider.Test(ctx); err != nil || !strings.Contains(message, "Signed in") {
		t.Fatalf("test = %q, %v", message, err)
	}
	archive, err := provider.Download(ctx, "101")
	if err != nil {
		t.Fatal(err)
	}
	if prepared, err := prepareDownload(archive, Video{Kind: KindMovie, Path: "Film.2020.1080p.WEB-DL.H264-GRP.mkv"}, DownloadRequest{Language: "pl"}); err != nil || string(prepared.Data) != polishSRT {
		t.Fatalf("archive = %q, %v", prepared.Data, err)
	}
	if raw, err := provider.Download(ctx, "201"); err != nil || string(raw.Data) != polishSRT || raw.FileName != "Show.2x03.srt" {
		t.Fatalf("raw = %+v, %v", raw, err)
	}
	if _, err := provider.Download(ctx, "301"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("page download = %v", err)
	}
	if _, err := provider.Download(ctx, "999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed download = %v", err)
	}
	// Every Test and download signs in from a fresh, empty session.
	if site.logins != 5 {
		t.Fatalf("sign-ins = %d, requests %v", site.logins, site.requests)
	}
	before := len(site.requests)
	for _, id := range []string{"0", "../101", "101&typ=mdvd", "12345678901"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if len(site.requests) != before {
		t.Fatalf("invalid IDs sent %v", site.requests[before:])
	}

	wrong, wrongSite := newTestNapisy24(t, "wrong-pass")
	if _, err := wrong.Download(ctx, "101"); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "wrong-pass") {
		t.Fatalf("wrong password = %v", err)
	}
	if slices.ContainsFunc(wrongSite.requests, func(request string) bool { return strings.HasPrefix(request, "GET /download") }) {
		t.Fatalf("download without a session: %v", wrongSite.requests)
	}

	elsewhere, elsewhereSite := newTestNapisy24(t, "secret-pass")
	elsewhereSite.action = "http://other.invalid/cb-login"
	if _, err := elsewhere.Test(ctx); !errors.Is(err, ErrUnsafe) || len(elsewhereSite.requests) != 1 {
		t.Fatalf("foreign sign-in form = %v, requests %v", err, elsewhereSite.requests)
	}

	plain, err := newNapisy24(Provider{ID: "n", Name: "Napisy24", Type: providerTypeNapisy24, Settings: map[string]string{"username": "reader", "password": "secret-pass", "endpoint": "http://napisy24.invalid"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("plain HTTP sign-in = %v", err)
	}
}
