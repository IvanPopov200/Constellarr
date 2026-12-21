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

const karagargaSRT = "1\n00:00:01,000 --> 00:00:02,000\nHello.\n"

// karagargaFixture is an invented site and forum in the shape of Karagarga: a token sign-in form and a request
// table on the site, an auth_key sign-in form, topics and attachments on the forum, each with its own cookies.
type karagargaFixture struct {
	t        *testing.T
	mu       sync.Mutex
	requests []string
	site     *httptest.Server
	forum    *httptest.Server
	logins   map[string]int
	sessions map[string]bool
	issued   map[string]int
	// captcha adds a CAPTCHA to the site form, and elsewhere points the forum form at another origin.
	captcha, elsewhere bool
}

func (f *karagargaFixture) expire(prefix string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key := range f.sessions {
		if strings.HasPrefix(key, prefix) {
			delete(f.sessions, key)
		}
	}
}

func (f *karagargaFixture) page(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<html><body>%s</body></html>`, body)
}

func (f *karagargaFixture) signedIn(r *http.Request, name, prefix string) bool {
	cookie, _ := r.Cookie(name)
	return cookie != nil && f.sessions[prefix+cookie.Value]
}

func (f *karagargaFixture) posted(r *http.Request, origin, referer string) {
	r.ParseForm()
	if r.Header.Get("Origin") != origin || r.Referer() != referer {
		f.t.Errorf("sign-in from origin %q referer %q", r.Header.Get("Origin"), r.Referer())
	}
}

func karagargaRequest(title, language, status string) string {
	cells := []string{"<td>1</td>", "<td><a href=\"/details.php?id=1\">" + title + "</a></td>", "<td>Director</td>", "<td>Drama</td>", "<td>reader</td>",
		"<td>" + language + "</td>", "<td>5</td>", "<td>0</td>", "<td>2024-01-01</td>", "<td>" + status + "</td>", "<td>filled</td>"}
	return "<tr>" + strings.Join(cells, "") + "</tr>"
}

func karagargaAttachment(tag, href, release, downloads string) string {
	return `<` + tag + ` class="attachment"><a href="` + href + `"><img src="mime.gif"></a> <a href="` + href + `"><strong>` + release +
		`</strong></a> <span class="desc"><strong>(12K)</strong></span> <small><span class="desc lighter">` + downloads + `</span></small></` + tag + `>`
}

func (f *karagargaFixture) serveSite(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, "site "+r.Method+" "+r.URL.RequestURI())
	if _, err := r.Cookie("session_id"); err == nil {
		f.t.Errorf("forum cookie sent to the site")
	}
	signIn := `<form method="post"><input type="text" name="login[username]"><input type="password" name="login[password]">` +
		`<input type="hidden" name="login[_token]" value="tok%d">%s<button>Log In</button></form>`
	switch {
	case r.URL.Path == "/login.php" && r.Method == http.MethodGet:
		f.issued["site"]++
		captcha := ""
		if f.captcha {
			captcha = `<div class="g-recaptcha"></div>`
		}
		f.page(w, fmt.Sprintf(signIn, f.issued["site"], captcha))
	case r.URL.Path == "/login.php":
		f.posted(r, f.site.URL, f.site.URL+"/login.php")
		if r.PostForm.Get("login[_token]") != fmt.Sprintf("tok%d", f.issued["site"]) || len(r.PostForm) != 3 {
			f.t.Errorf("site sign-in = %v", r.PostForm)
		}
		if r.PostForm.Get("login[username]")+"/"+r.PostForm.Get("login[password]") != "member/site-pass" {
			f.page(w, fmt.Sprintf(signIn, f.issued["site"], "<p>Invalid</p>"))
			return
		}
		f.logins["site"]++
		value := fmt.Sprintf("s%d", f.logins["site"])
		f.sessions["site"+value] = true
		http.SetCookie(w, &http.Cookie{Name: "pass", Value: value, Path: "/"})
		http.Redirect(w, r, "/", http.StatusFound)
	case !f.signedIn(r, "pass", "site"):
		http.Redirect(w, r, "/login.php", http.StatusFound)
	case r.URL.Path == "/":
		f.page(w, `<a href="/logout.php">Log out</a>`)
	case r.URL.Path == "/pots.php" && r.URL.Query().Get("search") == "Busy":
		w.WriteHeader(http.StatusTooManyRequests)
	case r.URL.Path == "/pots.php":
		if r.URL.Query().Get("status") != "completed" {
			f.t.Errorf("pots query = %v", r.URL.Query())
		}
		approved := func(href string) string { return `<a href="` + href + `">approved</a>` }
		topic := func(id int) string {
			return approved(fmt.Sprintf("%s/index.php?s=guest&amp;showtopic=%d", f.forum.URL, id))
		}
		f.page(w, `<table cellspacing="5"><tr><td>head</td></tr>`+
			karagargaRequest("Film (2020)", "English", fmt.Sprintf(`<a href="%s/index.php?showtopic=7">disapproved</a>`, f.forum.URL))+
			karagargaRequest("Film (2020)", "Non-English", topic(8))+
			karagargaRequest("Film (2020)", "English", topic(11))+
			karagargaRequest("Film (2019)", "English", topic(12))+
			karagargaRequest("Film (2020)", "French", topic(13))+
			karagargaRequest("Film (2020)", "English", fmt.Sprintf(`<a href="%s/index.php?showtopic=14">unapproved</a>`, f.forum.URL))+
			karagargaRequest("Film 2 (2020)", "English", topic(15))+
			karagargaRequest("Film (2020)", "English", approved("https://example.invalid/index.php?showtopic=16"))+
			"<tr><td>1</td><td>Film (2020)</td><td>English</td><td>"+topic(20)+"</td></tr>"+
			karagargaRequest("Other Name / Film (2020)", "English", approved(f.forum.URL+"/topic/17-film_%C3%A9t%C3%A9/?s=guest"))+
			karagargaRequest("Film (2020)", "English", topic(11))+
			karagargaRequest("Film (2020)", "English", topic(18))+
			karagargaRequest("Film (2020)", "English", topic(19))+`</table>`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *karagargaFixture) serveForum(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, "forum "+r.Method+" "+r.URL.RequestURI())
	if _, err := r.Cookie("pass"); err == nil {
		f.t.Errorf("site cookie sent to the forum")
	}
	query := r.URL.Query()
	signIn := func(key int) string {
		action := "/index.php?app=core&amp;module=global&amp;section=login&amp;do=process&amp;s=guest"
		if f.elsewhere {
			action = "https://example.invalid" + action
		}
		return fmt.Sprintf(`<form method="post" action="%s"><input type="hidden" name="auth_key" value="%032d">`+
			`<input name="ips_username"><input type="password" name="ips_password"><input type="checkbox" name="rememberMe" value="1" checked>`+
			`<input type="checkbox" name="anonymous" value="1"></form>`, action, key)
	}
	switch {
	case r.Method == http.MethodGet && query.Get("section") == "login":
		f.issued["forum"]++
		http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "guest", Path: "/"})
		f.page(w, signIn(f.issued["forum"])+signIn(f.issued["forum"]))
	case r.Method == http.MethodPost:
		f.posted(r, f.forum.URL, f.forum.URL+"/index.php?app=core&module=global&section=login")
		want := fmt.Sprintf("%032d", f.issued["forum"])
		if r.URL.RawQuery != "app=core&do=process&module=global&section=login" || r.PostForm.Get("auth_key") != want ||
			r.PostForm.Get("rememberMe") != "1" || len(r.PostForm) != 4 {
			f.t.Errorf("forum sign-in = %s %v", r.URL.RawQuery, r.PostForm)
		}
		if r.PostForm.Get("ips_username")+"/"+r.PostForm.Get("ips_password") != "poster/forum-pass" {
			f.page(w, "<p>Wrong</p>"+signIn(f.issued["forum"]))
			return
		}
		f.logins["forum"]++
		value := fmt.Sprintf("f%d", f.logins["forum"])
		f.sessions["forum"+value] = true
		http.SetCookie(w, &http.Cookie{Name: "session_id", Value: value, Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "pass_hash", Value: "hash", Path: "/"})
		http.Redirect(w, r, "/index.php", http.StatusFound)
	case !f.signedIn(r, "session_id", "forum"):
		f.page(w, "<p>Sign in to view this topic</p>"+signIn(0))
	case query.Get("module") == "attach":
		if want := f.forum.URL + "/index.php?showtopic=11"; r.Referer() != want {
			f.t.Errorf("attachment referer = %q", r.Referer())
		}
		switch query.Get("attach_id") {
		case "101":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(f.t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(karagargaSRT)}))
		case "102":
			w.Header().Set("Content-Type", "application/x-subrip")
			w.Header().Set("Content-Disposition", `attachment; filename="Film 1080p.srt"`)
			w.Write([]byte(karagargaSRT))
		case "429":
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		case "888":
			f.page(w, "<p>The attachment could not be found</p>")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	case query.Get("showtopic") == "11":
		session := f.forum.URL + "/index.php?app=core&amp;module=attach&amp;section=attach&amp;s=abc&amp;attach_id="
		attach := "/index.php?app=core&amp;module=attach&amp;section=attach&amp;attach_id="
		f.page(w, `<div class="post entry-content"><p>Thanks!</p><ul>`+
			karagargaAttachment("li", session+"101", "Film.2020.1080p.WEB-DL.H264-GRP.ZIP", "42 downloads")+
			karagargaAttachment("p", attach+"102", "Film 1080p.srt", "1,204 downloads")+
			karagargaAttachment("li", "https://example.invalid"+attach+"103", "Film.2020.1080p.WEB-DL.H264-GRP", "9 downloads")+
			karagargaAttachment("li", attach+"104&amp;x=1", "Film.2020.1080p.WEB-DL.H264-GRP", "9 downloads")+
			karagargaAttachment("li", attach+"101", "Film.2020.1080p.WEB-DL.H264-GRP", "42 downloads")+
			karagargaAttachment("li", attach+"105", "Film.2020.Directors.Cut.1080p.BluRay.x264-GRP", "3 downloads")+
			karagargaAttachment("li", attach+"106", "Film.2020.1080p.WEB-DL.H264-GRP", "")+
			karagargaAttachment("li", "/index.php?showtopic=11", "Film.2020.1080p.WEB-DL.H264-GRP", "9 downloads")+`</ul></div>`)
	case query.Get("showtopic") == "17":
		f.page(w, `<div class="post entry-content">`+karagargaAttachment("div", "/index.php?app=core&amp;module=attach&amp;section=attach&amp;attach_id=171", "Film.2020.DVDRip.XviD-KG", "7 downloads")+`</div>`)
	default:
		f.page(w, "<p>This topic is no longer available</p>")
	}
}

func newTestKaragarga(t *testing.T) (*karagargaFixture, func(settings map[string]string) *karagarga) {
	t.Helper()
	fastLimiters(t)
	f := &karagargaFixture{t: t, logins: map[string]int{}, sessions: map[string]bool{}, issued: map[string]int{}}
	f.site = httptest.NewServer(http.HandlerFunc(f.serveSite))
	f.forum = httptest.NewServer(http.HandlerFunc(f.serveForum))
	t.Cleanup(f.site.Close)
	t.Cleanup(f.forum.Close)
	return f, func(changes map[string]string) *karagarga {
		settings := f.settings()
		for key, value := range changes {
			settings[key] = value
		}
		provider, err := newKaragarga(Provider{ID: "karagarga", Name: "Karagarga", Type: providerTypeKaragarga, Settings: settings}, f.site.Client())
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
}

func (f *karagargaFixture) settings() map[string]string {
	return map[string]string{"endpoint": f.site.URL, "forumEndpoint": f.forum.URL, "username": "member", "password": "site-pass",
		"forumUsername": "poster", "forumPassword": "forum-pass"}
}

func (f *karagargaFixture) posts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	posts := 0
	for _, request := range f.requests {
		if strings.Contains(request, " POST ") {
			posts++
		}
	}
	return posts
}

func (f *karagargaFixture) topicRequests() []string {
	topics := []string{}
	for _, request := range f.requests {
		if _, topic, ok := strings.Cut(request, "showtopic="); ok {
			topics = append(topics, topic)
		}
	}
	return topics
}

func TestKaragargaSearchesApprovedEnglishRequestsAndTheirForumAttachments(t *testing.T) {
	f, open := newTestKaragarga(t)
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"en"}}
	results, err := open(nil).Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range results {
		got = append(got, fmt.Sprintf("%s %s %s %s %v %d %s", r.FileID, r.SubtitleID, r.Language, r.MatchedBy, r.verifiedOnly, r.Downloads, r.Release))
	}
	// Off-forum, extra-parameter, non-attachment and repeated links are left out; a release without the year or
	// naming another cut stays manual.
	want := []string{
		"11-101 101 en id false 42 Film.2020.1080p.WEB-DL.H264-GRP",
		"11-102 102 en title true 1204 Film 1080p",
		"11-105 105 en title true 3 Film.2020.Directors.Cut.1080p.BluRay.x264-GRP",
		"17-171 171 en id false 7 Film.2020.DVDRip.XviD-KG",
	}
	if !slices.Equal(got, want) || results[1].Format != "srt" {
		t.Fatalf("results = %v, requests %v", got, f.requests)
	}
	// Only the first three approved English topics with the exact title and year are opened.
	if topics := f.topicRequests(); !slices.Equal(topics, []string{"11", "17", "18"}) || f.logins["site"] != 1 || f.logins["forum"] != 1 {
		t.Fatalf("topics = %v, sign-ins %v", topics, f.logins)
	}
	before := len(f.requests)
	for _, query := range []SearchQuery{
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"fr", "de"}},
		{Type: KindMovie, Query: "Film", Languages: []string{"en"}},
		{Type: KindMovie, Year: 2020, Languages: []string{"en"}},
		{Type: KindEpisode, ParentIMDbID: "tt7654321", Query: "Film", Year: 2020, Season: 1, Episode: 1, Languages: []string{"en"}},
	} {
		if results, err := open(nil).Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("search %+v = %+v, %v", query, results, err)
		}
	}
	if len(f.requests) != before {
		t.Fatalf("unsupported searches sent %v", f.requests[before:])
	}
	if _, err := open(nil).Search(ctx, SearchQuery{Type: KindMovie, Query: "Busy", Year: 2020, Languages: []string{"en"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited search = %v", err)
	}
}

func TestKaragargaSignsInAgainWhenASessionEndsAndDownloadsFromAFreshClient(t *testing.T) {
	f, open := newTestKaragarga(t)
	ctx := context.Background()
	if message, err := open(nil).Test(ctx); err != nil || message != "Signed in to Karagarga and its forum" {
		t.Fatalf("test = %q, %v", message, err)
	}
	// Each origin signs in again on its own when only its session ends.
	f.expire("forum")
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}}
	if results, err := open(nil).Search(ctx, query); err != nil || len(results) != 4 || f.logins["site"] != 1 || f.logins["forum"] != 2 {
		t.Fatalf("search after forum expiry = %v, %v, sign-ins %v", resultIDs(results), err, f.logins)
	}
	f.expire("site")
	if results, err := open(nil).Search(ctx, query); err != nil || len(results) != 4 || f.logins["site"] != 2 || f.logins["forum"] != 2 {
		t.Fatalf("search after site expiry = %v, %v, sign-ins %v", resultIDs(results), err, f.logins)
	}
	// A queued download after a restart needs only the forum session.
	karagargaSessions.Clear()
	downloaded, err := open(nil).Download(ctx, "11-102")
	if err != nil || string(downloaded.Data) != karagargaSRT || downloaded.FileName != "Film 1080p.srt" || f.logins["site"] != 2 || f.logins["forum"] != 3 {
		t.Fatalf("fresh download = %+v, %v, sign-ins %v", downloaded, err, f.logins)
	}
	for id, want := range map[string]error{"101": ErrInvalid, "0-101": ErrInvalid, "11-01": ErrInvalid, "11-101&s=abc": ErrInvalid, "../11-101": ErrInvalid,
		"11-404": ErrNotFound, "11-429": ErrRateLimited} {
		if _, err := open(nil).Download(ctx, id); !errors.Is(err, want) {
			t.Errorf("download %q = %v", id, err)
		}
	}
	if _, err := open(nil).Download(ctx, "11-888"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Errorf("page download = %v", err)
	}
	if f.logins["forum"] != 3 {
		t.Fatalf("sign-ins = %v", f.logins)
	}
}

func TestKaragargaKeepsSiteAndForumCredentialsApart(t *testing.T) {
	f, open := newTestKaragarga(t)
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}}
	// The site password is never tried on the forum, nor the forum password on the site.
	for _, tc := range []struct {
		settings map[string]string
		label    string
	}{
		{map[string]string{"password": "forum-pass"}, "Karagarga did not accept"},
		{map[string]string{"forumPassword": "site-pass"}, "Karagarga forum did not accept"},
		{map[string]string{"forumUsername": "member"}, "Karagarga forum did not accept"},
	} {
		karagargaSessions.Clear()
		_, err := open(tc.settings).Test(ctx)
		if !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), tc.label) || strings.Contains(err.Error(), "-pass") {
			t.Fatalf("%v test = %v", tc.settings, err)
		}
		// Refused credentials are not tried again by searches until they change or a Test runs.
		posts := f.posts()
		if _, err := open(tc.settings).Search(ctx, query); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), tc.label) || f.posts() != posts {
			t.Fatalf("search after rejection = %v, sign-in posts %d then %d", err, posts, f.posts())
		}
	}
	for _, missing := range []string{"forumUsername", "forumPassword", "username", "password"} {
		if _, err := open(map[string]string{missing: ""}).Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "add the") {
			t.Fatalf("missing %s = %v", missing, err)
		}
	}
	logins := len(f.requests)
	for _, plain := range []map[string]string{{"endpoint": "http://karagarga.example"}, {"forumEndpoint": "http://forum.karagarga.example"}} {
		if _, err := open(plain).Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "HTTPS") {
			t.Fatalf("plain HTTP %v = %v", plain, err)
		}
	}
	if _, err := open(map[string]string{"forumEndpoint": "http://forum.karagarga.example"}).Download(ctx, "11-101"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("plain HTTP download = %v", err)
	}
	karagargaSessions.Clear()
	f.captcha = true
	if _, err := open(nil).Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "CAPTCHA") {
		t.Fatalf("captcha = %v", err)
	}
	f.captcha, f.elsewhere = false, true
	if _, err := open(nil).Test(ctx); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("forum form elsewhere = %v", err)
	}
	f.elsewhere = false
	if _, err := open(nil).Test(ctx); err != nil {
		t.Fatalf("test after fixes = %v", err)
	}
	for _, request := range f.requests[logins:] {
		if strings.Contains(request, "example") {
			t.Fatalf("request left the fixtures: %s", request)
		}
	}
}

func TestKaragargaRegistryDeclaresSeparateSecrets(t *testing.T) {
	kind, ok := providerType(providerTypeKaragarga)
	if !ok || !kind.Movies || kind.TV || kind.manualOnly {
		t.Fatalf("karagarga type = %+v", kind)
	}
	settings, err := kind.normalize(map[string]string{"username": "member", "password": "site-pass", "forumUsername": "poster", "forumPassword": "forum-pass"})
	if err != nil || settings["endpoint"] != karagargaEndpoint || settings["forumEndpoint"] != karagargaForumEndpoint || kind.missing(settings) != "" {
		t.Fatalf("normalized = %v, %v", settings, err)
	}
	view := kind.view(Provider{Type: providerTypeKaragarga, Settings: settings})
	if !slices.Equal(view.SecretsSet, []string{"password", "forumPassword"}) || view.Settings["password"] != "" || view.Settings["forumPassword"] != "" {
		t.Fatalf("view = %+v", view)
	}
	if provider, err := newProvider(Provider{Type: providerTypeKaragarga, Settings: settings}, nil); err != nil || provider.(*karagarga).forum.api.endpoint != karagargaForumEndpoint {
		t.Fatalf("open = %v", err)
	}
}

func TestKaragargaDownloadsAnExactReleaseUnattended(t *testing.T) {
	f, _ := newTestKaragarga(t)
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	setProviders(t, fixture.service, Provider{ID: "karagarga", Name: "Karagarga", Type: providerTypeKaragarga, Enabled: true, Settings: f.settings()})
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en"}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "en"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, f.requests)
	}
	// The queued job runs as after a restart, with no cached session; the more popular manual result is not taken.
	karagargaSessions.Clear()
	fixture.service.execute(ctx, jobs[0])
	last := f.requests[len(f.requests)-1]
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" || f.logins["forum"] != 2 || !strings.Contains(last, "attach_id=101&") {
		t.Fatalf("job = %+v, %v, sign-ins %v %v", stored, err, f.logins, f.requests)
	}
	installed := filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt")
	if data, err := os.ReadFile(installed); err != nil || string(data) != karagargaSRT {
		entries, _ := os.ReadDir(filepath.Dir(installed))
		t.Fatalf("installed = %q, %v, %v", data, err, entries)
	}
}
