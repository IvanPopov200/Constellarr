package subtitles

import (
	"bytes"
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

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeTitulky = "titulky"
	titulkyEndpoint     = "https://premium.titulky.com"
	// titulkyDetails bounds the subtitle pages one search opens to read frame rates.
	titulkyDetails = 10
)

// Every request, sign-ins included, is spaced at least a second apart per site.
var titulkyInterval = time.Second

var (
	titulkyIMDb = regexp.MustCompile(`^tt(\d{7,9})$`)
	titulkyFile = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)
)

var (
	errTitulkySignedOut  = errors.New("Titulky.com ended the signed-in session")
	errTitulkyRejected   = fmt.Errorf("%w: Titulky.com did not accept the username or password", ErrNotConfigured)
	errTitulkyRestricted = fmt.Errorf("%w: Titulky.com needs an account with active VIP access", ErrNotConfigured)
)

type titulkySession struct {
	jar     http.CookieJar
	until   time.Time
	refusal error
}

// titulkySessions keeps one signed-in cookie jar, or a recent refusal, per site and account across short-lived providers.
var titulkySessions sync.Map

// titulky reads Titulky.com's VIP site in a signed-in session: Czech and Slovak subtitles listed by IMDb ID.
type titulky struct {
	id       string
	name     string
	api      *keyedAPI
	username string
	account  [32]byte
}

func newTitulky(cfg Provider, client *http.Client) (*titulky, error) {
	api, err := newKeyedAPI("Titulky.com", cfg, client, titulkyEndpoint, "", "", titulkyInterval)
	if err != nil {
		return nil, err
	}
	// Cookies stay on the configured site; the sign-in answer and error notices arrive as redirects that are read, not followed.
	api.client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if err := sameOriginRedirects(next, via); err != nil {
			return err
		}
		params := next.URL.Query()
		if via[0].Method == http.MethodPost || strings.EqualFold(params.Get("msg_type"), "e") || strings.Contains(strings.ToLower(params.Get("msg")), "omezené") {
			return http.ErrUseLastResponse
		}
		return nil
	}
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	// The password is never sent in a header; keeping it here only redacts it from transport errors.
	api.apiKey = cfg.Settings["password"]
	api.status = func(route string, response *http.Response) error {
		if location, err := response.Location(); err == nil && response.StatusCode >= 300 && response.StatusCode < 400 {
			kind, message := strings.ToLower(location.Query().Get("msg_type")), strings.ToLower(location.Query().Get("msg"))
			signIn := response.Request != nil && response.Request.Method == http.MethodPost
			switch {
			case strings.Contains(message, "omezené"):
				return errTitulkyRestricted
			case signIn && response.StatusCode == http.StatusFound && kind == "i":
				return nil
			case signIn && kind == "e":
				return errTitulkyRejected
			case signIn:
				return errors.New("Titulky.com did not confirm the sign-in. The site may have changed")
			case kind == "e" && strings.Contains(message, "přihlašte"):
				return errTitulkySignedOut
			case kind == "e":
				return errors.New("Titulky.com refused the request")
			}
		}
		if route == "/download.php" && response.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%w: Titulky.com no longer has this subtitle", ErrNotFound)
		}
		return statusOnlyError(api.provider, response)
	}
	username := strings.TrimSpace(cfg.Settings["username"])
	return &titulky{
		id: cfg.ID, name: cfg.Name, api: api, username: username,
		account: sha256.Sum256([]byte(api.endpoint + "\x00" + username + "\x00" + api.apiKey)),
	}, nil
}

func (p *titulky) ID() string   { return p.id }
func (p *titulky) Name() string { return p.name }

type titulkyRow struct {
	id, language, release string
	approved              bool
}

// Search opens the site's season page for the movie's or series' IMDb ID (season 0 for movies) and reads the rows
// under the wanted episode's heading. Approved rows whose release does not contradict the title can download
// unattended when they agree with the video's release; unapproved rows stay manual.
func (p *titulky) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	imdb, step, heading := query.IMDbID, 0, 0
	if query.Type == KindEpisode {
		imdb, step, heading = query.ParentIMDbID, query.Season, query.Episode
		if query.Season <= 0 || query.Episode <= 0 {
			return []Result{}, nil
		}
	} else if query.Type != KindMovie {
		return []Result{}, nil
	}
	digits := titulkyIMDb.FindStringSubmatch(imdb)
	languages := slices.DeleteFunc([]string{"cs", "sk"}, func(code string) bool {
		return !slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(code, want) })
	})
	if digits == nil || len(languages) == 0 {
		return []Result{}, nil
	}
	data, _, err := p.get(ctx, "/", url.Values{"action": {"serial"}, "step": {strconv.Itoa(step)}, "id": {digits[1]}}, searchBodyLimit, "")
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Titulky.com returned an unreadable page")
	}
	rows, seen, current := []titulkyRow{}, map[string]int{}, -1
	doc.Find("form.cloudForm div.row").Each(func(_ int, row *goquery.Selection) {
		if number := row.Find("h5"); number.Length() > 0 {
			text := strings.TrimSuffix(strings.TrimSpace(number.First().Text()), ".")
			current = -1
			if n, err := strconv.Atoi(text); text == "" || (err == nil && n >= 0) {
				current = n
			}
			return
		}
		if current != heading || (!row.HasClass("pbl1") && !row.HasClass("pbl0")) {
			return
		}
		czech, slovak := row.Find(`img[src*="flag-CZ"]`).Length() > 0, row.Find(`img[src*="flag-SK"]`).Length() > 0
		entry := titulkyRow{language: "cs", approved: row.HasClass("pbl1")}
		if czech == slovak {
			return
		} else if slovak {
			entry.language = "sk"
		}
		row.Find("a[href]").EachWithBreak(func(_ int, link *goquery.Selection) bool {
			if entry.id = p.detailID(link.AttrOr("href", "")); entry.id != "" {
				entry.release = strings.Join(strings.Fields(link.Text()), " ")
			}
			return entry.id == ""
		})
		if entry.id == "" {
			return
		}
		if entry.release == "???" {
			entry.release = ""
		}
		// A subtitle listed twice with different details is left out.
		if at, ok := seen[entry.id]; ok {
			if rows[at] != entry {
				rows[at].id = ""
			}
			return
		}
		seen[entry.id], rows = len(rows), append(rows, entry)
	})
	rows = slices.DeleteFunc(rows, func(row titulkyRow) bool { return row.id == "" || !slices.Contains(languages, row.language) })
	slices.SortStableFunc(rows, func(a, b titulkyRow) int {
		if a.approved == b.approved {
			return 0
		} else if a.approved {
			return -1
		}
		return 1
	})
	results, details := []Result{}, 0
	for _, row := range rows {
		exact, ok := titulkyRelease(query, row.release)
		if !ok {
			continue
		}
		result := Result{
			ProviderID: p.id, ProviderName: p.name, FileID: row.id, SubtitleID: row.id, Language: row.language,
			Forced: legendasForced.MatchString(row.release), HI: hearingTag.MatchString(row.release),
			Release: truncate(row.release, maxTextRunes), MatchedBy: matchID,
		}
		// The frame rate only matters against a known video rate, so subtitle pages are opened only then.
		checked := query.Video.FPS <= 0
		if !checked && details < titulkyDetails {
			details++
			if result.FPS, err = p.frameRate(ctx, row.id); err != nil {
				if errors.Is(err, ErrNotConfigured) {
					return nil, err
				}
				return results, err
			}
			checked = true
		}
		if !row.approved || !exact || !checked || conflicts(query, row.release, result.FPS) {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	return results, nil
}

// titulkyRelease drops a release that names another season or episode, and reports whether it leaves the listing's
// title, year and episode unchallenged.
func titulkyRelease(query SearchQuery, release string) (exact, ok bool) {
	identity, parsed := library.ParseEpisode(release)
	if query.Type == KindEpisode {
		if !parsed || identity.AirDate != "" {
			return true, true
		}
		if episodeReleaseConflict(query, identity) {
			return false, false
		}
		return !identity.Pack && slices.Equal(identity.Numbers, []int{query.Episode}) && (identity.Title == "" || sameName(identity.Title, query.Query)), true
	}
	title := nameWords(query.Query)
	words := nameWords(release)
	for i, word := range words {
		if yearToken.MatchString(word) && !slices.Contains(title, word) && (word != strconv.Itoa(query.Year) || (i > 0 && !slices.Equal(words[:i], title))) {
			return false, true
		}
	}
	return !parsed, true
}

// detailID returns the subtitle number of a ./?action=detail&id=<number> link on the configured site.
func (p *titulky) detailID(href string) string {
	base, err := url.Parse(p.api.endpoint + "/")
	if err != nil || strings.TrimSpace(href) == "" {
		return ""
	}
	link, err := base.Parse(strings.TrimSpace(href))
	if err != nil || !sameOrigin(base, link) || link.User != nil || link.Path != base.Path {
		return ""
	}
	values, err := url.ParseQuery(link.RawQuery)
	if err != nil || len(values) != 2 || len(values["action"]) != 1 || values.Get("action") != "detail" ||
		len(values["id"]) != 1 || !titulkyFile.MatchString(values.Get("id")) {
		return ""
	}
	return values.Get("id")
}

// frameRate reads "23,976 fps" from the subtitle page's div.ulozil with the Movieroll icon, or 0 when it is missing.
func (p *titulky) frameRate(ctx context.Context, id string) (float64, error) {
	data, _, err := p.get(ctx, "/", url.Values{"action": {"detail"}, "id": {id}}, searchBodyLimit, "")
	if err != nil {
		return 0, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return 0, errors.New("Titulky.com returned an unreadable page")
	}
	fields := strings.Fields(doc.Find("div.ulozil").Has(`img[src="img/ico/Movieroll.png"]`).First().Text())
	if len(fields) < 2 || !strings.EqualFold(fields[1], "fps") {
		return 0, nil
	}
	return frameRate(strings.ReplaceAll(fields[0], ",", ".")), nil
}

// Download signs in when no session is cached and fetches the subtitle or archive by its listed number,
// sent from its subtitle page as the site expects.
func (p *titulky) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !titulkyFile.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a Titulky.com subtitle number is required", ErrInvalid)
	}
	referer := p.api.endpoint + "/?" + url.Values{"action": {"detail"}, "id": {fileID}}.Encode()
	data, header, err := p.get(ctx, "/download.php", url.Values{"id": {fileID}}, downloadBodyLimit, referer)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("Titulky.com returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Test always signs in afresh; the site's sign-in answer also says whether the account has VIP access.
func (p *titulky) Test(ctx context.Context) (string, error) {
	if _, err := p.session(ctx, true); err != nil {
		return "", err
	}
	return "Signed in to Titulky.com with VIP access", nil
}

// session returns the account's cookie jar, signing in with the site's own form when none is cached or force is set.
func (p *titulky) session(ctx context.Context, force bool) (http.CookieJar, error) {
	if cached, ok := titulkySessions.Load(p.account); ok && !force && time.Now().Before(cached.(titulkySession).until) {
		if refusal := cached.(titulkySession).refusal; refusal != nil {
			return nil, refusal
		}
		return cached.(titulkySession).jar, nil
	}
	base, _ := url.Parse(p.api.endpoint + "/")
	if ip := net.ParseIP(base.Hostname()); base.Scheme != "https" && base.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%w: Titulky.com sign-in needs an HTTPS site URL", ErrNotConfigured)
	}
	if p.username == "" || p.api.apiKey == "" {
		return nil, fmt.Errorf("%w: add the Titulky.com username and password", ErrNotConfigured)
	}
	jar, _ := cookiejar.New(nil)
	data, _, err := p.with(jar, "").send(ctx, http.MethodPost, "/", nil, url.Values{"LoginName": {p.username}, "LoginPassword": {p.api.apiKey}}, searchBodyLimit)
	// Success is a redirect to an information notice; a page answered in place of it means the sign-in failed.
	if err == nil && (data != nil || len(jar.Cookies(base)) == 0) {
		err = errTitulkyRejected
	}
	if errors.Is(err, errTitulkyRejected) || errors.Is(err, errTitulkyRestricted) {
		titulkySessions.Store(p.account, titulkySession{until: time.Now().Add(pipocasRejectedFor), refusal: err})
	}
	if err != nil {
		return nil, err
	}
	titulkySessions.Store(p.account, titulkySession{jar: jar, until: time.Now().Add(pipocasSessionLifetime)})
	return jar, nil
}

// get sends one GET in the account's session and signs in once more when the site has ended the cached session.
func (p *titulky) get(ctx context.Context, route string, params url.Values, limit int, referer string) ([]byte, http.Header, error) {
	for retried := false; ; retried = true {
		jar, err := p.session(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		data, header, err := p.with(jar, referer).get(ctx, route, params, limit)
		// A detail frame can omit both the site's navigation and the optional frame rate.
		detail := params.Get("action") == "detail" && (bytes.Contains(data, []byte("ulozil")) || bytes.Contains(data, []byte("download.php")))
		if err == nil && webPage(data, header) && !detail && !bytes.Contains(data, []byte("cloudForm")) && !bytes.Contains(data, []byte("action=logout")) {
			err = errTitulkySignedOut
		}
		if errors.Is(err, errTitulkyRestricted) {
			titulkySessions.Store(p.account, titulkySession{until: time.Now().Add(pipocasRejectedFor), refusal: err})
		}
		if !errors.Is(err, errTitulkySignedOut) {
			return data, header, err
		}
		if cached, ok := titulkySessions.Load(p.account); ok && cached.(titulkySession).jar == jar {
			titulkySessions.CompareAndDelete(p.account, cached)
		}
		if retried {
			return nil, nil, errors.New("Titulky.com answered a fresh sign-in with a signed-out or unexpected page. The site may have changed")
		}
	}
}

// with copies the request path with a session's cookie jar and, for downloads, the subtitle page as Referer.
func (p *titulky) with(jar http.CookieJar, referer string) *keyedAPI {
	api, client := *p.api, *p.api.client
	client.Jar, api.client = jar, &client
	if referer != "" {
		api.headers = http.Header{"Referer": {referer}}
	}
	return &api
}
