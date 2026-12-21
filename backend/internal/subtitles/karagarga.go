package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
)

const (
	providerTypeKaragarga  = "karagarga"
	karagargaEndpoint      = "https://karagarga.in"
	karagargaForumEndpoint = "https://forum.karagarga.in"
	// karagargaTopics bounds the forum topics one search opens, as in Bazarr.
	karagargaTopics = 3
)

// Every request, sign-ins included, is spaced at least a second apart per site and forum.
var karagargaInterval = time.Second

var (
	karagargaNumber    = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)
	karagargaFile      = regexp.MustCompile(`^([1-9][0-9]{0,11})-([1-9][0-9]{0,11})$`)
	karagargaTopicPath = regexp.MustCompile(`^/(?:index\.php\?/?)?topic/([1-9][0-9]{0,11})(?:-[^/?#&]*)?/?$`)
	karagargaApproved  = regexp.MustCompile(`\bapproved\b`)
	karagargaListing   = regexp.MustCompile(`^(.+?)\s*\((\d{4})\)`)
	karagargaToken     = regexp.MustCompile(`^[\x21-\x7e]{1,256}$`)
	karagargaAuthKey   = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)
	karagargaSiteForm  = regexp.MustCompile(`(?i)<input[^>]+name=["']?login\[password\]`)
	karagargaForumForm = regexp.MustCompile(`(?i)<input[^>]+name=["']?ips_password\b`)
)

var (
	errKaragargaRejected  = errors.New("Karagarga did not accept the username or password")
	errKaragargaSignedOut = errors.New("Karagarga ended the signed-in session")
)

// karagargaSessions keeps one signed-in cookie jar, or a recent refusal, per origin and account across short-lived providers.
var karagargaSessions sync.Map

// karagargaSite is one of Karagarga's two separately signed-in origins with its own account and cookies.
type karagargaSite struct {
	api      *keyedAPI
	label    string
	username string
	account  [32]byte
	form     *regexp.Regexp
	signIn   func(ctx context.Context, api *keyedAPI, jar http.CookieJar) error
}

// karagarga searches Karagarga's completed subtitle requests and downloads English movie subtitles from its forum.
type karagarga struct {
	id    string
	name  string
	site  *karagargaSite
	forum *karagargaSite
}

func newKaragarga(cfg Provider, client *http.Client) (*karagarga, error) {
	p := &karagarga{id: cfg.ID, name: cfg.Name}
	forumCfg := Provider{ID: cfg.ID, Name: cfg.Name, Settings: map[string]string{"endpoint": cfg.Settings["forumEndpoint"]}}
	var err error
	if p.site, err = newKaragargaSite("Karagarga", cfg, client, karagargaEndpoint, cfg.Settings["username"], cfg.Settings["password"], karagargaSiteForm, p.signInSite); err != nil {
		return nil, err
	}
	if p.forum, err = newKaragargaSite("Karagarga forum", forumCfg, client, karagargaForumEndpoint, cfg.Settings["forumUsername"], cfg.Settings["forumPassword"], karagargaForumForm, p.signInForum); err != nil {
		return nil, err
	}
	return p, nil
}

func newKaragargaSite(label string, cfg Provider, client *http.Client, fallback, username, password string, form *regexp.Regexp, signIn func(context.Context, *keyedAPI, http.CookieJar) error) (*karagargaSite, error) {
	api, err := newKeyedAPI(label, cfg, client, fallback, "", "", karagargaInterval)
	if err != nil {
		return nil, err
	}
	// Each origin keeps its own cookies, so every redirect must stay on it.
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	// The password is never sent in a header; keeping it here only redacts it from transport errors.
	api.apiKey = password
	api.status = func(route string, response *http.Response) error {
		post := response.Request != nil && response.Request.Method == http.MethodPost
		switch {
		case post && (response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusUnprocessableEntity):
			return errKaragargaRejected
		case response.StatusCode == 419:
			return errKaragargaSignedOut
		case response.StatusCode == http.StatusNotFound && response.Request != nil && response.Request.URL.Query().Get("module") == "attach":
			return fmt.Errorf("%w: the Karagarga forum no longer has this subtitle", ErrNotFound)
		}
		return statusOnlyError(label, response)
	}
	username = strings.TrimSpace(username)
	return &karagargaSite{
		api: api, label: label, username: username, form: form, signIn: signIn,
		account: sha256.Sum256([]byte(label + "\x00" + api.endpoint + "\x00" + username + "\x00" + password)),
	}, nil
}

func (p *karagarga) ID() string   { return p.id }
func (p *karagarga) Name() string { return p.name }

// Search reads the site's completed subtitle requests for the movie title, keeps approved English requests whose
// listing names the exact title and year, and lists the subtitle attachments of at most three of their forum topics.
// An attachment whose name starts with the exact title and year can download unattended when it agrees with the
// video's release; others stay manual.
func (p *karagarga) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := strings.TrimSpace(query.Query)
	if query.Type != KindMovie || title == "" || query.Year <= 0 ||
		!slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches("en", want) }) {
		return []Result{}, nil
	}
	data, _, err := p.site.get(ctx, "/pots.php", url.Values{"search": {title}, "status": {"completed"}}, searchBodyLimit, nil)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Karagarga returned an unreadable page")
	}
	topics := []string{}
	doc.Find(`table[cellspacing="5"]`).First().Find("tr").Each(func(_ int, row *goquery.Selection) {
		cells := row.ChildrenFiltered("td")
		if cells.Length() != 11 || len(topics) >= karagargaTopics || !karagargaTitle(query, cells.Eq(1).Text()) ||
			!strings.EqualFold(strings.TrimSpace(cells.Eq(5).Text()), "English") {
			return
		}
		status, _ := goquery.OuterHtml(cells.Eq(9))
		status = strings.ToLower(status)
		if !karagargaApproved.MatchString(status) || strings.Contains(status, "not approved") {
			return
		}
		if topic := p.topicID(cells.Eq(9).Find("a[href]").First().AttrOr("href", "")); topic != "" && !slices.Contains(topics, topic) {
			topics = append(topics, topic)
		}
	})
	results, seen := []Result{}, map[string]bool{}
	for _, topic := range topics {
		data, _, err := p.forum.get(ctx, "/index.php", url.Values{"showtopic": {topic}}, searchBodyLimit, nil)
		if err != nil {
			return results, err
		}
		doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
		if err != nil {
			return results, errors.New("The Karagarga forum returned an unreadable page")
		}
		doc.Find("div.post.entry-content").Find("p, li.attachment, div").Each(func(_ int, item *goquery.Selection) {
			count := strings.Fields(item.Find("span.desc.lighter").First().Text())
			if len(count) == 0 {
				return
			}
			link := item.Find("a[href]").FilterFunction(func(_ int, a *goquery.Selection) bool { return a.Find("strong").Length() > 0 }).First()
			attachment := p.attachmentID(link.AttrOr("href", ""))
			release := strings.Join(strings.Fields(link.Find("strong").First().Text()), " ")
			ext := strings.ToLower(path.Ext(release))
			format := sidecarFormats[ext]
			if format != "" || ext == ".zip" || ext == ".rar" {
				release = strings.TrimSpace(release[:len(release)-len(ext)])
			}
			downloads, err := strconv.Atoi(strings.ReplaceAll(count[0], ",", ""))
			if err != nil || attachment == "" || release == "" || seen[attachment] {
				return
			}
			seen[attachment] = true
			result := Result{
				ProviderID: p.id, ProviderName: p.name, FileID: topic + "-" + attachment, SubtitleID: attachment, Language: "en",
				Forced: legendasForced.MatchString(release), HI: hearingTag.MatchString(release), Downloads: downloads,
				Release: truncate(release, maxTextRunes), Format: string(format), MatchedBy: matchID,
			}
			if !namesMovie(query, release) || conflicts(query, release, 0) {
				result.MatchedBy, result.verifiedOnly = matchTitle, true
			}
			results = append(results, result)
		})
	}
	return results, nil
}

// karagargaTitle reports a request listed as "Title (Year)", or "Title / Other title (Year)", for the exact movie.
func karagargaTitle(query SearchQuery, cell string) bool {
	parts := karagargaListing.FindStringSubmatch(strings.Join(strings.Fields(cell), " "))
	return parts != nil && parts[2] == strconv.Itoa(query.Year) &&
		slices.ContainsFunc(strings.Split(parts[1], " / "), func(name string) bool { return sameName(name, query.Query) })
}

// forumLink resolves a link that must stay on the configured forum and returns its route below the forum's path.
func (p *karagarga) forumLink(href string) (string, url.Values) {
	base, err := url.Parse(p.forum.api.endpoint + "/")
	if err != nil || strings.TrimSpace(href) == "" {
		return "", nil
	}
	link, err := base.Parse(strings.TrimSpace(href))
	if err != nil || !sameOrigin(base, link) || link.User != nil {
		return "", nil
	}
	route, inside := strings.CutPrefix(link.Path, strings.TrimSuffix(base.Path, "/"))
	values, err := url.ParseQuery(link.RawQuery)
	if !inside || err != nil {
		return "", nil
	}
	if link.RawQuery != "" {
		route += "?" + link.RawQuery
	}
	return route, values
}

// topicID accepts the forum's index.php?showtopic=<number> and /topic/<number>-<slug>/ links.
func (p *karagarga) topicID(href string) string {
	route, values := p.forumLink(href)
	values.Del("s")
	if strings.HasPrefix(route, "/index.php?") && len(values) == 1 && len(values["showtopic"]) == 1 && karagargaNumber.MatchString(values.Get("showtopic")) {
		return values.Get("showtopic")
	}
	if len(values) == 0 {
		route, _, _ = strings.Cut(route, "?")
	}
	if parts := karagargaTopicPath.FindStringSubmatch(route); parts != nil {
		return parts[1]
	}
	return ""
}

// attachmentID accepts only the forum's attachment route; a session parameter in the link is dropped.
func (p *karagarga) attachmentID(href string) string {
	route, values := p.forumLink(href)
	if !strings.HasPrefix(route, "/index.php?") || values.Get("app") != "core" || values.Get("module") != "attach" ||
		values.Get("section") != "attach" || len(values["attach_id"]) != 1 || !karagargaNumber.MatchString(values.Get("attach_id")) {
		return ""
	}
	for key, list := range values {
		if len(list) != 1 || !slices.Contains([]string{"app", "module", "section", "attach_id", "s"}, key) {
			return ""
		}
	}
	return values.Get("attach_id")
}

// Download signs in to the forum when no session is cached and fetches the attachment with its topic as Referer.
func (p *karagarga) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := karagargaFile.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a Karagarga topic and attachment number are required", ErrInvalid)
	}
	referer := http.Header{"Referer": {p.forum.api.endpoint + "/index.php?" + url.Values{"showtopic": {parts[1]}}.Encode()}}
	params := url.Values{"app": {"core"}, "module": {"attach"}, "section": {"attach"}, "attach_id": {parts[2]}}
	data, header, err := p.forum.get(ctx, "/index.php", params, downloadBodyLimit, referer)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("The Karagarga forum returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Test always signs in afresh to the site and the forum.
func (p *karagarga) Test(ctx context.Context) (string, error) {
	for _, site := range []*karagargaSite{p.site, p.forum} {
		if _, err := site.session(ctx, true); err != nil {
			return "", err
		}
	}
	return "Signed in to Karagarga and its forum", nil
}

// signInSite posts the site's own sign-in form with its token and proves the session by the pass cookie.
func (p *karagarga) signInSite(ctx context.Context, api *keyedAPI, jar http.CookieJar) error {
	form, doc, page, err := karagargaForm(ctx, api, "/login.php", nil, "login[password]", func(action *url.URL) bool { return action.RawQuery == "" })
	if err != nil {
		return err
	}
	fields := karagargaHidden(form)
	token := cmp.Or(fields.Get("login[_token]"), doc.Find(`meta[name="csrf-token"]`).AttrOr("content", ""))
	if !karagargaToken.MatchString(token) {
		return errors.New("Karagarga's sign-in form has no usable token. The site may have changed")
	}
	fields.Set("login[_token]", token)
	fields.Set("login[username]", p.site.username)
	fields.Set("login[password]", api.apiKey)
	return karagargaPost(ctx, api, jar, page, "/login.php", nil, fields, p.site.form, "pass")
}

// signInForum posts the forum's own sign-in form with its current auth_key and proves the session by its cookies.
func (p *karagarga) signInForum(ctx context.Context, api *keyedAPI, jar http.CookieJar) error {
	login := url.Values{"app": {"core"}, "module": {"global"}, "section": {"login"}}
	form, _, page, err := karagargaForm(ctx, api, "/index.php", login, "ips_password", func(action *url.URL) bool {
		values := action.Query()
		for key := range values {
			if !slices.Contains([]string{"app", "module", "section", "do", "s"}, key) {
				return false
			}
		}
		return values.Get("app") == "core" && values.Get("module") == "global" && values.Get("section") == "login" && values.Get("do") == "process"
	})
	if err != nil {
		return err
	}
	key := form.Find(`input[name="auth_key"]`).AttrOr("value", "")
	if !karagargaAuthKey.MatchString(key) {
		return errors.New("The Karagarga forum's sign-in form has no usable auth_key. The forum may have changed")
	}
	fields := url.Values{"auth_key": {key}, "ips_username": {p.forum.username}, "ips_password": {api.apiKey}, "rememberMe": {"1"}}
	login.Set("do", "process")
	return karagargaPost(ctx, api, jar, page, "/index.php", login, fields, p.forum.form, "session_id", "pass_hash")
}

// karagargaForm reads a sign-in page and returns its form holding the password field, refusing forms that post
// elsewhere or ask for a CAPTCHA.
func karagargaForm(ctx context.Context, api *keyedAPI, route string, params url.Values, password string, allowed func(*url.URL) bool) (*goquery.Selection, *goquery.Document, *url.URL, error) {
	data, _, err := api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, nil, nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s returned an unreadable page", api.provider)
	}
	form := doc.Find("form").FilterFunction(func(_ int, form *goquery.Selection) bool {
		return form.Find(`input[name="`+password+`"]`).Length() > 0
	}).First()
	if form.Length() == 0 {
		return nil, nil, nil, fmt.Errorf("%s answered without its sign-in form. The site may have changed", api.provider)
	}
	if form.Find(`[name*=captcha], [name*=Captcha], .g-recaptcha, .h-captcha, .cf-turnstile`).Length() > 0 {
		return nil, nil, nil, fmt.Errorf("%w: %s asks for a CAPTCHA; sign in on the website, then try again later", ErrNotConfigured, api.provider)
	}
	page, err := url.Parse(api.endpoint + route)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s sign-in could not be built", api.provider)
	}
	page.RawQuery = params.Encode()
	action, err := page.Parse(strings.TrimSpace(form.AttrOr("action", "")))
	if err != nil || !sameOrigin(page, action) || action.User != nil || action.Path != page.Path || !allowed(action) {
		return nil, nil, nil, fmt.Errorf("%w: %s's sign-in form points outside the configured site", ErrUnsafe, api.provider)
	}
	return form, doc, page, nil
}

func karagargaHidden(form *goquery.Selection) url.Values {
	fields := url.Values{}
	form.Find(`input[type="hidden"][name]`).Each(func(_ int, input *goquery.Selection) {
		fields.Add(input.AttrOr("name", ""), input.AttrOr("value", ""))
	})
	return fields
}

// karagargaPost sends a sign-in form as the browser would and requires the named signed-in cookies.
// A page that still shows the sign-in form means the credentials were rejected.
func karagargaPost(ctx context.Context, api *keyedAPI, jar http.CookieJar, page *url.URL, route string, params, fields url.Values, form *regexp.Regexp, cookies ...string) error {
	api.headers = http.Header{"Origin": {page.Scheme + "://" + page.Host}, "Referer": {page.String()}}
	data, header, err := api.send(ctx, http.MethodPost, route, params, fields, searchBodyLimit)
	if err != nil {
		return err
	}
	if webPage(data, header) && form.Match(data) {
		return errKaragargaRejected
	}
	base, _ := url.Parse(api.endpoint + "/")
	for _, name := range cookies {
		if !slices.ContainsFunc(jar.Cookies(base), func(cookie *http.Cookie) bool {
			return cookie.Name == name && cookie.Value != "" && cookie.Value != "0" && cookie.Value != "deleted"
		}) {
			return fmt.Errorf("%s did not confirm the sign-in. The site may have changed", api.provider)
		}
	}
	return nil
}

// session returns the account's cookie jar for this origin, signing in when none is cached or force is set.
func (s *karagargaSite) session(ctx context.Context, force bool) (http.CookieJar, error) {
	rejected := fmt.Errorf("%w: %s did not accept the username or password", ErrNotConfigured, s.label)
	if cached, ok := karagargaSessions.Load(s.account); ok && !force && time.Now().Before(cached.(pipocasSession).until) {
		if cached.(pipocasSession).rejected {
			return nil, rejected
		}
		return cached.(pipocasSession).jar, nil
	}
	base, _ := url.Parse(s.api.endpoint)
	if ip := net.ParseIP(base.Hostname()); base.Scheme != "https" && base.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%w: %s sign-in needs an HTTPS URL", ErrNotConfigured, s.label)
	}
	if s.username == "" || s.api.apiKey == "" {
		return nil, fmt.Errorf("%w: add the %s username and password", ErrNotConfigured, s.label)
	}
	jar, _ := cookiejar.New(nil)
	err := s.signIn(ctx, s.with(jar, nil), jar)
	switch {
	case errors.Is(err, errKaragargaRejected):
		karagargaSessions.Store(s.account, pipocasSession{until: time.Now().Add(pipocasRejectedFor), rejected: true})
		return nil, rejected
	case errors.Is(err, errKaragargaSignedOut):
		return nil, fmt.Errorf("%s refused its own sign-in form. Try again later", s.label)
	case err != nil:
		return nil, err
	}
	karagargaSessions.Store(s.account, pipocasSession{jar: jar, until: time.Now().Add(pipocasSessionLifetime)})
	return jar, nil
}

// get sends one GET in the account's session and signs in once more when the origin shows its sign-in form again.
func (s *karagargaSite) get(ctx context.Context, route string, params url.Values, limit int, headers http.Header) ([]byte, http.Header, error) {
	for retried := false; ; retried = true {
		jar, err := s.session(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		data, header, err := s.with(jar, headers).get(ctx, route, params, limit)
		if err == nil && webPage(data, header) && s.form.Match(data) {
			err = errKaragargaSignedOut
		}
		if !errors.Is(err, errKaragargaSignedOut) {
			return data, header, err
		}
		if cached, ok := karagargaSessions.Load(s.account); ok && cached.(pipocasSession).jar == jar {
			karagargaSessions.CompareAndDelete(s.account, cached)
		}
		if retried {
			return nil, nil, fmt.Errorf("%s signed the account out right after signing in", s.label)
		}
	}
}

// with copies the request path with a session's cookie jar and, when given, other request headers.
func (s *karagargaSite) with(jar http.CookieJar, headers http.Header) *keyedAPI {
	api, client := *s.api, *s.api.client
	client.Jar, api.client = jar, &client
	if headers != nil {
		api.headers = headers
	}
	return &api
}
