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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypePipocas = "pipocas"
	pipocasEndpoint     = "https://pipocas.tv"
	// pipocasDetails bounds the subtitle pages one search opens across all its languages.
	pipocasDetails = 10
	// A session is reused for an hour, and rejected credentials are not tried again for 15 minutes.
	pipocasSessionLifetime = time.Hour
	pipocasRejectedFor     = 15 * time.Minute
)

// Searches keep the five-second spacing Bazarr uses; sign-ins, subtitle pages and downloads share the shorter one.
var (
	pipocasSearchInterval = 5 * time.Second
	pipocasInterval       = time.Second
)

var (
	pipocasID     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	pipocasToken  = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	passwordInput = regexp.MustCompile(`(?i)<input[^>]+name=["']?password\b`)
)

type pipocasLanguage struct{ code, site string }

// The site's "portugues" filter is European Portuguese and "brasileiro" Brazilian Portuguese.
var pipocasLanguages = []pipocasLanguage{{"pt-PT", "portugues"}, {"pt-BR", "brasileiro"}, {"en", "ingles"}, {"es", "espanhol"}}

var errPipocasSignedOut = errors.New("Pipocas.tv ended the signed-in session")

type pipocasSession struct {
	jar      http.CookieJar
	until    time.Time
	rejected bool
}

// pipocasSessions keeps one cookie jar per site and account across the short-lived providers built for each request.
var pipocasSessions sync.Map

// pipocas reads the Pipocas.tv website in a signed-in session: Portuguese, Brazilian Portuguese, English and Spanish subtitles.
type pipocas struct {
	id       string
	name     string
	api      *keyedAPI
	searches *rate.Limiter
	username string
	account  [32]byte
}

func newPipocas(cfg Provider, client *http.Client) (*pipocas, error) {
	api, err := newKeyedAPI("Pipocas.tv", cfg, client, pipocasEndpoint, "", "", pipocasInterval)
	if err != nil {
		return nil, err
	}
	// Session cookies and the sign-in form must never leave the configured site.
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	// The password is never sent in a header; keeping it here only redacts it from transport errors.
	api.apiKey = cfg.Settings["password"]
	api.status = func(route string, response *http.Response) error {
		switch {
		case route == "/login" && (response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusUnprocessableEntity):
			return fmt.Errorf("%w: Pipocas.tv did not accept the username or password", ErrNotConfigured)
		case response.StatusCode == 419:
			return errPipocasSignedOut
		case strings.HasPrefix(route, "/legendas/download/") && response.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: Pipocas.tv no longer has this subtitle", ErrNotFound)
		}
		return statusOnlyError(api.provider, response)
	}
	searches, _ := accountLimiters.LoadOrStore(sha256.Sum256([]byte("Pipocas.tv search\x00"+api.endpoint)), rate.NewLimiter(rate.Every(pipocasSearchInterval), 1))
	username := strings.TrimSpace(cfg.Settings["username"])
	return &pipocas{
		id: cfg.ID, name: cfg.Name, api: api, searches: searches.(*rate.Limiter), username: username,
		account: sha256.Sum256([]byte(api.endpoint + "\x00" + username + "\x00" + api.apiKey)),
	}, nil
}

func (p *pipocas) ID() string   { return p.id }
func (p *pipocas) Name() string { return p.name }

// Search runs one site search per wanted language for the movie title or "Title S01E02", then opens at most ten
// listed subtitle pages to read each release. A release with the exact title and year, or the exact series title
// and only the wanted episode, is identified; one without the year or series title, or a season pack, stays manual.
func (p *pipocas) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	languages := pipocasWanted(query.Languages)
	if title == "" || len(languages) == 0 || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) {
		return []Result{}, nil
	}
	terms := title
	if episode {
		terms = fmt.Sprintf("%s S%02dE%02d", title, query.Season, query.Episode)
	}
	listed, rank, order := map[string]string{}, map[string]int{}, []string{}
	for _, language := range languages {
		doc, err := p.page(ctx, p.searches, "/legendas", url.Values{"t": {"rel"}, "l": {language.site}, "page": {"1"}, "s": {terms}})
		if err != nil {
			return nil, err
		}
		doc.Find("a.text-dark.no-decoration[href]").Each(func(i int, link *goquery.Selection) {
			id, ok := strings.CutPrefix(sitePath(p.api.endpoint, link.AttrOr("href", "")), "/legendas/info/")
			if !ok || !pipocasID.MatchString(id) {
				return
			}
			if previous, seen := listed[id]; !seen {
				order = append(order, id)
				listed[id], rank[id] = language.code, i
			} else if previous != language.code {
				listed[id] = ""
			}
		})
	}
	// Skip ambiguous languages and share the detail budget across the site's ranked lists.
	order = slices.DeleteFunc(order, func(id string) bool { return listed[id] == "" })
	slices.SortStableFunc(order, func(a, b string) int { return cmp.Compare(rank[a], rank[b]) })
	results := []Result{}
	for _, id := range order[:min(len(order), pipocasDetails)] {
		result, ok, err := p.detail(ctx, query, id, listed[id])
		if err != nil {
			return results, err
		}
		if ok {
			results = append(results, result)
		}
	}
	return results, nil
}

// pipocasWanted lists the site filters for the wanted languages in their order; a plain "pt" means European Portuguese.
func pipocasWanted(wanted []string) []pipocasLanguage {
	languages := []pipocasLanguage{}
	for _, want := range wanted {
		_, region, _ := strings.Cut(strings.ToLower(want), "-")
		for _, language := range pipocasLanguages {
			if languageMatches(language.code, want) && (language.code != "pt-BR" || region == "br") && !slices.Contains(languages, language) {
				languages = append(languages, language)
			}
		}
	}
	return languages
}

// detail reads a subtitle page's release, hits and same-site download link.
func (p *pipocas) detail(ctx context.Context, query SearchQuery, id, language string) (Result, bool, error) {
	doc, err := p.page(ctx, nil, "/legendas/info/"+id, nil)
	if err != nil {
		return Result{}, false, err
	}
	release := strings.Join(strings.Fields(doc.Find("h3.title span.font-normal").First().Text()), " ")
	file := ""
	doc.Find("a[href]").EachWithBreak(func(_ int, link *goquery.Selection) bool {
		route, ok := strings.CutPrefix(sitePath(p.api.endpoint, link.AttrOr("href", "")), "/legendas/download/")
		if ok && pipocasID.MatchString(route) {
			file = route
		}
		return file == ""
	})
	exact, ok := pipocasMatch(query, release)
	if file == "" || !ok {
		return Result{}, false, nil
	}
	hits := strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, doc.Find("span.hits.hits-pd div").First().Text())
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       file,
		SubtitleID:   id,
		Language:     language,
		Forced:       legendasForced.MatchString(release),
		HI:           hearingTag.MatchString(release),
		Downloads:    atoi(hits),
		Release:      truncate(release, maxTextRunes),
		MatchedBy:    matchID,
	}
	if !exact {
		result.MatchedBy, result.verifiedOnly = matchTitle, true
	}
	return result, true, nil
}

// pipocasMatch keeps a release for the wanted movie or episode and reports whether it identifies it exactly.
func pipocasMatch(query SearchQuery, release string) (exact, ok bool) {
	identity, parsed := library.ParseEpisode(release)
	if query.Type != KindEpisode {
		return namesMovie(query, release), release != "" && !parsed && (namesTitle(query, release) || sameName(release, query.Query))
	}
	if !parsed || episodeReleaseConflict(query, identity) ||
		(identity.Title != "" && !sameName(identity.Title, query.Query)) {
		return false, false
	}
	return identity.Title != "" && !identity.Pack && slices.Equal(identity.Numbers, []int{query.Episode}), true
}

func episodeReleaseConflict(query SearchQuery, identity library.EpisodeIdentity) bool {
	if identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode)) {
		return true
	}
	// The parser can also return a numeric show title such as 1923 as the year.
	return identity.Year > 0 && query.Year > 0 && identity.Year != query.Year && !slices.Contains(nameWords(query.Query), strconv.Itoa(identity.Year))
}

// Download signs in when no session is cached and fetches the subtitle or archive by its ID from the configured site.
func (p *pipocas) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !pipocasID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a Pipocas.tv subtitle ID is required", ErrInvalid)
	}
	data, header, err := p.get(ctx, nil, "/legendas/download/"+fileID, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("Pipocas.tv returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Test always signs in afresh.
func (p *pipocas) Test(ctx context.Context) (string, error) {
	if _, err := p.session(ctx, true); err != nil {
		return "", err
	}
	return "Signed in to Pipocas.tv", nil
}

// session returns the account's cookie jar, signing in through the site's own form when none is cached or force is set.
func (p *pipocas) session(ctx context.Context, force bool) (http.CookieJar, error) {
	if cached, ok := pipocasSessions.Load(p.account); ok && !force && time.Now().Before(cached.(pipocasSession).until) {
		if cached.(pipocasSession).rejected {
			return nil, fmt.Errorf("%w: Pipocas.tv did not accept the username or password", ErrNotConfigured)
		}
		return cached.(pipocasSession).jar, nil
	}
	base, _ := url.Parse(p.api.endpoint)
	if ip := net.ParseIP(base.Hostname()); base.Scheme != "https" && base.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%w: Pipocas.tv sign-in needs an HTTPS site URL", ErrNotConfigured)
	}
	if p.username == "" || p.api.apiKey == "" {
		return nil, fmt.Errorf("%w: add the Pipocas.tv username and password", ErrNotConfigured)
	}
	jar, _ := cookiejar.New(nil)
	api := p.with(jar, nil)
	data, _, err := api.get(ctx, "/login", nil, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Pipocas.tv returned an unreadable page")
	}
	form := doc.Find("form").FilterFunction(func(_ int, form *goquery.Selection) bool {
		return form.Find(`input[name="password"]`).Length() > 0
	}).First()
	if form.Length() == 0 {
		return nil, errors.New("Pipocas.tv answered without its sign-in form. The site may have changed")
	}
	if action := strings.TrimSpace(form.AttrOr("action", "")); action != "" && sitePath(p.api.endpoint, action) != "/login" {
		return nil, fmt.Errorf("%w: Pipocas.tv's sign-in form points outside the configured site", ErrUnsafe)
	}
	token := cmp.Or(form.Find(`input[name="_token"]`).AttrOr("value", ""), doc.Find(`meta[name="csrf-token"]`).AttrOr("content", ""))
	if !pipocasToken.MatchString(token) {
		return nil, errors.New("Pipocas.tv's sign-in form has no usable token. The site may have changed")
	}
	data, header, err := api.send(ctx, http.MethodPost, "/login", nil, url.Values{"_token": {token}, "username": {p.username}, "password": {p.api.apiKey}}, searchBodyLimit)
	if errors.Is(err, errPipocasSignedOut) {
		return nil, errors.New("Pipocas.tv refused its own sign-in form. Try again later")
	}
	if errors.Is(err, ErrNotConfigured) || (err == nil && pipocasSignedOut(data, header)) {
		pipocasSessions.Store(p.account, pipocasSession{until: time.Now().Add(pipocasRejectedFor), rejected: true})
		return nil, fmt.Errorf("%w: Pipocas.tv did not accept the username or password", ErrNotConfigured)
	}
	if err != nil {
		return nil, err
	}
	// A maintenance page can return 200 and a guest cookie. Check the members-only page if sign-in is unclear.
	if !bytes.Contains(data, []byte("/logout")) {
		data, header, err = api.get(ctx, "/legendas", nil, searchBodyLimit)
		if err != nil {
			return nil, err
		}
		if pipocasSignedOut(data, header) || (!bytes.Contains(data, []byte("/logout")) && !bytes.Contains(data, []byte("/legendas"))) {
			return nil, errors.New("Pipocas.tv did not confirm access to its subtitles after sign-in")
		}
	}
	pipocasSessions.Store(p.account, pipocasSession{jar: jar, until: time.Now().Add(pipocasSessionLifetime)})
	return jar, nil
}

// get sends one GET in the account's session and signs in once more when the site has ended the cached session.
func (p *pipocas) get(ctx context.Context, limiter *rate.Limiter, route string, params url.Values, limit int) ([]byte, http.Header, error) {
	for retried := false; ; retried = true {
		jar, err := p.session(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		data, header, err := p.with(jar, limiter).get(ctx, route, params, limit)
		if err == nil && pipocasSignedOut(data, header) {
			err = errPipocasSignedOut
		}
		if !errors.Is(err, errPipocasSignedOut) {
			return data, header, err
		}
		if cached, ok := pipocasSessions.Load(p.account); ok && cached.(pipocasSession).jar == jar {
			pipocasSessions.CompareAndDelete(p.account, cached)
		}
		if retried {
			return nil, nil, fmt.Errorf("%w: Pipocas.tv signed the account out right after signing in", ErrNotConfigured)
		}
	}
}

func (p *pipocas) page(ctx context.Context, limiter *rate.Limiter, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := p.get(ctx, limiter, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Pipocas.tv returned an unreadable page")
	}
	return doc, nil
}

// with copies the request path with a session's cookie jar and, for searches, the search limiter.
func (p *pipocas) with(jar http.CookieJar, limiter *rate.Limiter) *keyedAPI {
	api, client := *p.api, *p.api.client
	client.Jar, api.client = jar, &client
	if limiter != nil {
		api.limiter = limiter
	}
	return &api
}

// pipocasSignedOut reports the sign-in page the site shows in place of members-only pages.
func pipocasSignedOut(data []byte, header http.Header) bool {
	return webPage(data, header) && (bytes.Contains(data, []byte("Cria uma conta")) || passwordInput.Match(data))
}
