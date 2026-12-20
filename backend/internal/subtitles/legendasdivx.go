package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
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
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeLegendasDivx = "legendasdivx"
	legendasDivxEndpoint     = "https://www.legendasdivx.pt"
	// Bazarr stops at 145 of the site's 150 daily searches so the account is never blocked.
	legendasDivxSearchLimit = 145
)

// Bazarr waits a second before every request to the site.
var legendasDivxInterval = time.Second

var (
	legendasDivxIMDb     = regexp.MustCompile(`^tt(\d{7,9})$`)
	legendasDivxFile     = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)
	legendasDivxSID      = regexp.MustCompile(`^[0-9a-f]{32}$`)
	legendasDivxSearches = regexp.MustCompile(`<!--\s*pesquisas:\s*(\d+)\s*-->`)
)

// legendasDivxLanguages maps the site's language filters: 28 is Portugal and 29 Brazil.
var legendasDivxLanguages = []struct{ code, filter, flag string }{{"pt-PT", "28", "portugal"}, {"pt-BR", "29", "brazil"}}

// legendasDivxSessions keeps one signed-in cookie jar per site and account across short-lived providers.
var legendasDivxSessions sync.Map

// legendasDivx reads LegendasDivx.pt in a signed-in phpBB session: European and Brazilian Portuguese subtitles.
type legendasDivx struct {
	id       string
	name     string
	api      *keyedAPI
	username string
	account  [32]byte
}

func newLegendasDivx(cfg Provider, client *http.Client) (*legendasDivx, error) {
	api, err := newKeyedAPI("LegendasDivx", cfg, client, legendasDivxEndpoint, "", "", legendasDivxInterval)
	if err != nil {
		return nil, err
	}
	// Session cookies and the sign-in form must never leave the configured site.
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	// The password is never sent in a header; keeping it here only redacts it from transport errors.
	api.apiKey = cfg.Settings["password"]
	api.status = func(route string, response *http.Response) error {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		switch {
		case bytes.Contains(bytes.ToLower(body), []byte("bloqueado")):
			return &limitError{kind: ErrRateLimited, message: "LegendasDivx has blocked requests from this address", wait: 24 * time.Hour}
		case route == "/modules.php" && response.StatusCode == http.StatusNotFound && response.Request != nil && response.Request.URL.Query().Get("d_op") == "getit":
			return fmt.Errorf("%w: LegendasDivx no longer has this subtitle", ErrNotFound)
		}
		return statusOnlyError(api.provider, response)
	}
	username := strings.TrimSpace(cfg.Settings["username"])
	return &legendasDivx{
		id: cfg.ID, name: cfg.Name, api: api, username: username,
		account: sha256.Sum256([]byte(api.endpoint + "\x00" + username + "\x00" + api.apiKey)),
	}, nil
}

func (p *legendasDivx) ID() string   { return p.id }
func (p *legendasDivx) Name() string { return p.name }

// Search runs one site search per wanted language, by IMDb ID or title for movies and by series IMDb ID or
// "title" SxxEyy for episodes, and reads the first page of results. Only a release that names the exact title and
// year, or the exact series and only the wanted episode, is identified for unattended downloads.
func (p *legendasDivx) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if title == "" || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) {
		return []Result{}, nil
	}
	params := url.Values{"name": {"Downloads"}, "file": {"jz"}, "d_op": {"search"}, "op": {"_jz00"}, "query": {title}, "temporada": {""}, "episodio": {""}, "imdb": {""}}
	filter, byIMDb := "form_cat", false
	if parts := legendasDivxIMDb.FindStringSubmatch(query.ParentIMDbID); episode && parts != nil {
		filter, byIMDb = "idioma", true
		params.Set("d_op", "jz_00")
		params.Set("op", "")
		params.Set("query", "")
		params.Set("faz", "pesquisa_episodio")
		params.Set("imdb", parts[1])
	} else if episode {
		params.Set("query", strings.ToLower(fmt.Sprintf(`"%s" S%02dE%02d`, title, query.Season, query.Episode)))
	} else if legendasDivxIMDb.MatchString(query.IMDbID) {
		params.Set("query", query.IMDbID)
		byIMDb = true
	}
	if episode {
		params.Set("temporada", strconv.Itoa(query.Season))
		params.Set("episodio", strconv.Itoa(query.Episode))
	}
	listed, order := map[string]Result{}, []string{}
	for _, language := range legendasDivxLanguages {
		if !slices.ContainsFunc(query.Languages, func(want string) bool {
			return strings.EqualFold(want, language.code) || (language.code == "pt-PT" && strings.EqualFold(want, "pt"))
		}) {
			continue
		}
		params.Set(filter, language.filter)
		data, _, err := p.get(ctx, "/modules.php", params, searchBodyLimit)
		if err != nil {
			return nil, err
		}
		if !legendasDivxSearchPage(data) {
			return nil, errors.New("LegendasDivx returned an unexpected search page. The site may have changed")
		}
		doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
		if err != nil {
			return nil, errors.New("LegendasDivx returned an unreadable page")
		}
		doc.Find("div.sub_box").Each(func(_ int, box *goquery.Selection) {
			result, ok := p.result(query, box, byIMDb)
			if !ok {
				return
			}
			previous, seen := listed[result.SubtitleID]
			if result.Language != language.code || (seen && previous.Language != result.Language) {
				listed[result.SubtitleID] = Result{}
				return
			}
			if !seen {
				order, listed[result.SubtitleID] = append(order, result.SubtitleID), result
			}
		})
		// The page reports the account's searches today; stop before the site's daily limit blocks it.
		if count := legendasDivxSearches.FindSubmatch(data); count != nil && atoi(string(count[1])) >= legendasDivxSearchLimit {
			return legendasDivxResults(order, listed), &limitError{kind: ErrQuota, message: "LegendasDivx daily search limit nearly reached"}
		}
	}
	return legendasDivxResults(order, listed), nil
}

// legendasDivxResults keeps listed results in site order, without those listed under both languages.
func legendasDivxResults(order []string, listed map[string]Result) []Result {
	results := []Result{}
	for _, id := range order {
		if listed[id].FileID != "" {
			results = append(results, listed[id])
		}
	}
	return results
}

// result reads one listed subtitle's language flag, hits, frame rate, description and download link.
func (p *legendasDivx) result(query SearchQuery, box *goquery.Selection, byIMDb bool) (Result, bool) {
	field := func(label string) *goquery.Selection {
		return box.Find("th").FilterFunction(func(_ int, th *goquery.Selection) bool { return strings.TrimSpace(th.Text()) == label }).First().Next()
	}
	flag, language := strings.ToLower(field("Idioma:").Find("img").AttrOr("src", "")), ""
	for _, known := range legendasDivxLanguages {
		if strings.Contains(flag, known.flag) {
			language = known.code
		}
	}
	file := p.fileID(box.Find("div.sub_footer a.sub_download").First().AttrOr("href", ""))
	fps := frameRate(strings.ReplaceAll(strings.TrimSpace(field("Frame Rate:").Text()), ",", "."))
	description := box.Find("td.td_desc.brd_up").First()
	description.Find("br").ReplaceWithHtml("\n")
	release, exact, ok := legendasDivxRelease(query, description.Text(), byIMDb)
	if language == "" || file == "" || !ok {
		return Result{}, false
	}
	result := Result{
		ProviderID: p.id, ProviderName: p.name, FileID: file, SubtitleID: strings.TrimPrefix(file, "u"), Language: language,
		Forced: legendasForced.MatchString(release), HI: hearingTag.MatchString(release), FPS: fps,
		Downloads: atoi(strings.TrimSpace(field("Hits:").Text())), Release: truncate(release, maxTextRunes), MatchedBy: matchID,
	}
	if !exact || conflicts(query, release, fps) {
		result.MatchedBy, result.verifiedOnly = matchTitle, true
	}
	return result, true
}

// The optional "u" prefix remembers that the link needs the account name without storing it in the job.
func (p *legendasDivx) fileID(href string) string {
	base, err := url.Parse(p.api.endpoint + "/modules.php")
	if err != nil {
		return ""
	}
	link, err := base.Parse(strings.TrimSpace(href))
	if err != nil || href == "" || !sameOrigin(base, link) || link.User != nil || link.Path != base.Path {
		return ""
	}
	values, err := url.ParseQuery(link.RawQuery)
	if err != nil || len(values["name"]) != 1 || values.Get("name") != "Downloads" ||
		len(values["d_op"]) != 1 || values.Get("d_op") != "getit" ||
		len(values["lid"]) != 1 || !legendasDivxFile.MatchString(values.Get("lid")) {
		return ""
	}
	if len(values) == 4 && len(values["username"]) == 1 && strings.EqualFold(values.Get("username"), p.username) {
		return "u" + values.Get("lid")
	}
	if len(values) != 3 {
		return ""
	}
	return values.Get("lid")
}

// legendasDivxRelease picks the description line or word that names the wanted title, and drops descriptions that
// name another year or episode. A search by IMDb ID can list a subtitle described in other words for manual choice.
func legendasDivxRelease(query SearchQuery, description string, byIMDb bool) (release string, exact, ok bool) {
	description = strings.TrimSpace(description)
	lines := strings.FieldsFunc(description, func(r rune) bool { return r == '\n' || r == '\r' })
	title := nameWords(query.Query)
	for i, candidate := range append(lines, strings.Fields(description)...) {
		candidate = strings.TrimSpace(candidate)
		if query.Type == KindEpisode {
			identity, parsed := library.ParseEpisode(candidate)
			if !parsed || identity.AirDate != "" {
				continue
			}
			if episodeReleaseConflict(query, identity) {
				return "", false, false
			}
			// A bare episode number taken out of a longer line loses the series title.
			if i >= len(lines) && identity.Title == "" {
				continue
			}
		} else if words := nameWords(candidate); len(words) > len(title) && slices.Equal(words[:len(title)], title) && !namesTitle(query, candidate) {
			return "", false, false
		}
		matchExact, matched := pipocasMatch(query, candidate)
		if matched && (!ok || (matchExact && !exact)) {
			release, exact, ok = candidate, matchExact, true
		}
	}
	if !ok && byIMDb && len(lines) > 0 {
		return strings.TrimSpace(lines[0]), false, true
	}
	return release, exact, ok
}

// Download signs in when no session is cached and fetches the subtitle or archive by its listed number.
func (p *legendasDivx) Download(ctx context.Context, fileID string) (Downloaded, error) {
	id, withUser := strings.CutPrefix(fileID, "u")
	if !legendasDivxFile.MatchString(id) {
		return Downloaded{}, fmt.Errorf("%w: a LegendasDivx subtitle number is required", ErrInvalid)
	}
	params := url.Values{"name": {"Downloads"}, "d_op": {"getit"}, "lid": {id}}
	if withUser {
		params.Set("username", p.username)
	}
	data, header, err := p.get(ctx, "/modules.php", params, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		if bytes.Contains(bytes.ToLower(data), []byte("limite de downloads diário atingido")) {
			return Downloaded{}, &limitError{kind: ErrQuota, message: "LegendasDivx daily download limit reached"}
		}
		return Downloaded{}, errors.New("LegendasDivx returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Test always signs in afresh and spends none of the account's daily searches.
func (p *legendasDivx) Test(ctx context.Context) (string, error) {
	if _, err := p.session(ctx, true); err != nil {
		return "", err
	}
	return "Signed in to LegendasDivx", nil
}

// session returns the account's cookie jar, signing in through the forum's own form when none is cached or force is set.
func (p *legendasDivx) session(ctx context.Context, force bool) (http.CookieJar, error) {
	if cached, ok := legendasDivxSessions.Load(p.account); ok && !force && time.Now().Before(cached.(pipocasSession).until) {
		if cached.(pipocasSession).rejected {
			return nil, fmt.Errorf("%w: LegendasDivx did not accept the username or password", ErrNotConfigured)
		}
		return cached.(pipocasSession).jar, nil
	}
	base, _ := url.Parse(p.api.endpoint)
	if ip := net.ParseIP(base.Hostname()); base.Scheme != "https" && base.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%w: LegendasDivx sign-in needs an HTTPS site URL", ErrNotConfigured)
	}
	if p.username == "" || p.api.apiKey == "" {
		return nil, fmt.Errorf("%w: add the LegendasDivx username and password", ErrNotConfigured)
	}
	jar, _ := cookiejar.New(nil)
	api := p.with(jar)
	login := url.Values{"mode": {"login"}}
	data, _, err := api.get(ctx, "/forum/ucp.php", login, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("LegendasDivx returned an unreadable page")
	}
	form := doc.Find("form").FilterFunction(func(_ int, form *goquery.Selection) bool {
		return form.Find(`input[name="password"]`).Length() > 0
	}).First()
	if form.Length() == 0 {
		return nil, errors.New("LegendasDivx answered without its sign-in form. The site may have changed")
	}
	target, err := url.Parse(p.api.endpoint + "/forum/ucp.php?mode=login")
	if err != nil {
		return nil, errors.New("LegendasDivx sign-in could not be built")
	}
	action, err := target.Parse(strings.TrimSpace(form.AttrOr("action", "")))
	if err != nil || !sameOrigin(target, action) || action.User != nil || action.Path != target.Path || action.Query().Get("mode") != "login" {
		return nil, fmt.Errorf("%w: LegendasDivx's sign-in form points outside the configured site", ErrUnsafe)
	}
	fields := url.Values{}
	form.Find(`input[type="hidden"][name]`).Each(func(_ int, input *goquery.Selection) {
		fields.Add(input.AttrOr("name", ""), input.AttrOr("value", ""))
	})
	if !legendasDivxSID.MatchString(fields.Get("sid")) {
		return nil, errors.New("LegendasDivx's sign-in form has no usable session ID. The site may have changed")
	}
	fields.Set("username", p.username)
	fields.Set("password", p.api.apiKey)
	fields.Set("login", cmp.Or(form.Find(`input[name="login"]`).AttrOr("value", ""), "Login"))
	if _, _, err := api.send(ctx, http.MethodPost, "/forum/ucp.php", login, fields, searchBodyLimit); err != nil {
		return nil, err
	}
	// phpBB keeps the anonymous user ID 1 in its <prefix>_u cookie when it rejects a sign-in.
	signedIn := slices.ContainsFunc(jar.Cookies(base), func(cookie *http.Cookie) bool {
		return strings.HasPrefix(cookie.Name, "phpbb") && strings.HasSuffix(cookie.Name, "_u") && cookie.Value != "" && cookie.Value != "1"
	})
	if !signedIn {
		legendasDivxSessions.Store(p.account, pipocasSession{until: time.Now().Add(pipocasRejectedFor), rejected: true})
		return nil, fmt.Errorf("%w: LegendasDivx did not accept the username or password", ErrNotConfigured)
	}
	legendasDivxSessions.Store(p.account, pipocasSession{jar: jar, until: time.Now().Add(pipocasSessionLifetime)})
	return jar, nil
}

// get sends one GET in the account's session, returns web pages as UTF-8, and signs in once more when the site has
// ended the cached session.
func (p *legendasDivx) get(ctx context.Context, route string, params url.Values, limit int) ([]byte, http.Header, error) {
	for retried := false; ; retried = true {
		jar, err := p.session(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		data, header, err := p.with(jar).get(ctx, route, params, limit)
		if err != nil || !webPage(data, header) {
			return data, header, err
		}
		data = legendasDivxUTF8(data, header)
		if lower := bytes.ToLower(data); legendasDivxSearchPage(data) || bytes.Contains(lower, []byte("limite de downloads")) ||
			(!passwordInput.Match(data) && (!bytes.Contains(lower, []byte("login")) || bytes.Contains(lower, []byte("logout")))) {
			return data, header, nil
		}
		if cached, ok := legendasDivxSessions.Load(p.account); ok && cached.(pipocasSession).jar == jar {
			legendasDivxSessions.CompareAndDelete(p.account, cached)
		}
		if retried {
			return nil, nil, fmt.Errorf("%w: LegendasDivx signed the account out right after signing in", ErrNotConfigured)
		}
	}
}

// with copies the request path with a session's cookie jar.
func (p *legendasDivx) with(jar http.CookieJar) *keyedAPI {
	api, client := *p.api, *p.api.client
	client.Jar, api.client = jar, &client
	return &api
}

// legendasDivxSearchPage reports a members' search page: a result, the empty-search notice or the search counter.
func legendasDivxSearchPage(data []byte) bool {
	return bytes.Contains(data, []byte("sub_box")) || bytes.Contains(data, []byte("A legenda não foi encontrada")) || legendasDivxSearches.Match(data)
}

// legendasDivxUTF8 decodes the site's ISO-8859-15 pages; pages that are already UTF-8 are kept.
func legendasDivxUTF8(data []byte, header http.Header) []byte {
	if utf8.Valid(data) {
		return data
	}
	_, params, _ := mime.ParseMediaType(header.Get("Content-Type"))
	encoding, err := htmlindex.Get(params["charset"])
	if err != nil {
		encoding = charmap.ISO8859_15
	}
	if decoded, err := encoding.NewDecoder().Bytes(data); err == nil {
		return decoded
	}
	return data
}
