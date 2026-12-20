package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeTitlovi = "titlovi"
	titloviEndpoint     = "https://kodi.titlovi.com/api/subtitles"
	titloviPages        = 3
)

// titloviInterval paces each endpoint; Titlovi documents no limit.
var titloviInterval = time.Second

// titloviLanguages maps the API's language names: Srpski is Serbian in Latin script and Cirilica Serbian in Cyrillic.
var titloviLanguages = map[string]string{"English": "en", "Srpski": "sr-Latn", "Cirilica": "sr-Cyrl", "Hrvatski": "hr", "Bosanski": "bs", "Slovenski": "sl", "Makedonski": "mk"}

// titloviFileID is the media type (1 movie, 2 series, 3 documentary), the subtitle ID and, for Serbian, the script.
var titloviFileID = regexp.MustCompile(`^([123])-([1-9][0-9]{0,9})(?:-(latn|cyrl))?$`)

var titloviAka = regexp.MustCompile(`(?i)\s+aka\s+`)

var errTitloviToken = errors.New("Titlovi rejected the sign-in token")

type titloviLogin struct {
	token string
	user  int
	until time.Time
}

// titloviLogins caches tokens per endpoint and credentials across the short-lived providers built for each request.
var titloviLogins sync.Map

type titlovi struct {
	id       string
	name     string
	api      *keyedAPI
	username string
	password string
	site     string
	account  [32]byte
}

func newTitlovi(cfg Provider, client *http.Client) (*titlovi, error) {
	api, err := newKeyedAPI("Titlovi", cfg, client, titloviEndpoint, "", "", titloviInterval)
	if err != nil {
		return nil, err
	}
	// The API takes the password and token in the query, so no API request may follow a redirect.
	api.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("%w: Titlovi redirected a signed-in request", ErrUnsafe)
	}
	api.status = func(route string, response *http.Response) error {
		switch {
		case response.StatusCode == http.StatusUnauthorized && route == "/gettoken":
			return fmt.Errorf("%w: Titlovi rejected the username or password", ErrNotConfigured)
		case response.StatusCode == http.StatusUnauthorized:
			return errTitloviToken
		case response.StatusCode == http.StatusForbidden:
			return fmt.Errorf("%w: Titlovi has not verified this account or has disabled its API access", ErrNotConfigured)
		}
		return statusOnlyError("Titlovi", response)
	}
	base, _ := url.Parse(api.endpoint)
	// The official API serves files from titlovi.com; a custom endpoint serves them from its own origin.
	site := base.Scheme + "://" + base.Host
	if strings.EqualFold(base.Host, "kodi.titlovi.com") {
		site = "https://titlovi.com"
	}
	username, password := strings.TrimSpace(cfg.Settings["username"]), cfg.Settings["password"]
	return &titlovi{
		id: cfg.ID, name: cfg.Name, api: api, username: username, password: password, site: site,
		account: sha256.Sum256([]byte(api.endpoint + "\x00" + username + "\x00" + password)),
	}, nil
}

func (p *titlovi) ID() string   { return p.id }
func (p *titlovi) Name() string { return p.name }

// login reuses a cached token until shortly before it expires.
func (p *titlovi) login(ctx context.Context, force bool) (titloviLogin, error) {
	if cached, ok := titloviLogins.Load(p.account); ok && !force && time.Now().Before(cached.(titloviLogin).until) {
		return cached.(titloviLogin), nil
	}
	var body struct {
		Token   string  `json:"Token"`
		UserID  flexInt `json:"UserId"`
		Expires string  `json:"ExpirationDate"`
	}
	params := url.Values{"username": {p.username}, "password": {p.password}, "json": {"true"}}
	if err := p.api.sendJSON(ctx, http.MethodPost, "/gettoken", params, nil, &body); err != nil {
		return titloviLogin{}, err
	}
	if body.Token == "" || body.UserID <= 0 {
		return titloviLogin{}, errors.New("Titlovi sign-in returned no token")
	}
	login := titloviLogin{token: body.Token, user: int(body.UserID), until: time.Now().Add(6 * time.Hour)}
	// The expiry carries no time zone, so leave a margin.
	if expires, err := time.Parse("2006-01-02T15:04:05.999999999", body.Expires); err == nil && expires.Add(-2*time.Hour).Before(login.until) {
		login.until = expires.Add(-2 * time.Hour)
	}
	titloviLogins.Store(p.account, login)
	return login, nil
}

// search reads one result page, signing in again once when the cached token is refused.
func (p *titlovi) search(ctx context.Context, params url.Values, out any) error {
	for retried := false; ; retried = true {
		login, err := p.login(ctx, retried)
		if err != nil {
			return err
		}
		params.Set("token", login.token)
		params.Set("userid", strconv.Itoa(login.user))
		err = p.api.getJSON(ctx, "/search", params, out)
		if !errors.Is(err, errTitloviToken) {
			return err
		}
		if retried {
			return fmt.Errorf("%w: %w", ErrNotConfigured, err)
		}
	}
}

type titloviResult struct {
	ID            flexInt    `json:"Id"`
	Title         string     `json:"Title"`
	Year          flexInt    `json:"Year"`
	Type          flexInt    `json:"Type"`
	Season        flexInt    `json:"Season"`
	Episode       flexInt    `json:"Episode"`
	Lang          string     `json:"Lang"`
	Release       string     `json:"Release"`
	Rating        flexString `json:"Rating"`
	DownloadCount flexInt    `json:"DownloadCount"`
}

// Search asks for the title in the wanted languages and media type, reading at most three pages.
// Titlovi returns no IMDb ID, so only an exact title with the movie's year, or the series' exact episode, can download unattended.
func (p *titlovi) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	names := []string{}
	for name, tag := range titloviLanguages {
		if slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(tag, want) }) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	title := strings.TrimSpace(query.Query)
	if len(names) == 0 || title == "" || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	params := url.Values{"query": {title}, "lang": {strings.Join(names, "|")}, "json": {"true"}, "type": {"1", "3"}}
	if query.Type == KindEpisode {
		params["type"] = []string{"2"}
		params.Set("season", strconv.Itoa(query.Season))
		params["episode"] = []string{"0", strconv.Itoa(query.Episode)}
	}
	results := []Result{}
	for page := 1; page <= titloviPages; page++ {
		if page > 1 {
			params.Set("pg", strconv.Itoa(page))
		}
		var body struct {
			Results []titloviResult `json:"SubtitleResults"`
			Pages   int             `json:"PagesAvailable"`
		}
		if err := p.search(ctx, params, &body); err != nil {
			return results, err
		}
		for _, item := range body.Results {
			if result, ok := p.result(query, item); ok && !slices.ContainsFunc(results, func(r Result) bool { return r.FileID == result.FileID }) {
				results = append(results, result)
			}
		}
		if page >= body.Pages || len(body.Results) == 0 {
			break
		}
	}
	return results, nil
}

func (p *titlovi) result(query SearchQuery, item titloviResult) (Result, bool) {
	language, ok := titloviLanguages[item.Lang]
	movie := item.Type == 1 || item.Type == 3
	if !ok || item.ID <= 0 || movie == (query.Type == KindEpisode) || (!movie && item.Type != 2) ||
		!slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(language, want) }) {
		return Result{}, false
	}
	names, wanted := titloviAka.Split(item.Title, -1), normalName(query.Query)
	exact := slices.ContainsFunc(names, func(name string) bool { return sameName(name, query.Query) })
	if !exact && !slices.ContainsFunc(names, func(name string) bool { return strings.Contains(" "+normalName(name)+" ", " "+wanted+" ") }) {
		return Result{}, false
	}
	var strong bool
	if movie {
		if item.Year > 0 && query.Year > 0 && int(item.Year) != query.Year {
			return Result{}, false
		}
		strong = exact && query.Year > 0 && int(item.Year) == query.Year
	} else {
		if int(item.Season) != query.Season || (item.Episode != 0 && int(item.Episode) != query.Episode) {
			return Result{}, false
		}
		// Episode 0 is a season pack, which stays manual.
		strong = exact && int(item.Episode) == query.Episode
	}
	release, _, ok := describedRelease(query, item.Release)
	identity, parsed := library.ParseEpisode(release)
	if !ok || (parsed && (movie || identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode)))) {
		return Result{}, false
	}
	fileID := item.Type.String() + "-" + item.ID.String()
	if script, serbian := strings.CutPrefix(language, "sr-"); serbian {
		fileID += "-" + strings.ToLower(script)
	}
	rating, _ := strconv.ParseFloat(item.Rating.String(), 64)
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       fileID,
		SubtitleID:   item.ID.String(),
		Language:     language,
		Downloads:    int(item.DownloadCount),
		Rating:       rating,
		Release:      cmp.Or(release, truncate(item.Title, maxTextRunes)),
		MatchedBy:    matchTitle,
		verifiedOnly: !strong,
	}
	if strong {
		result.MatchedBy = matchID
	}
	return result, true
}

// Download fetches the archive from the Titlovi site by type and ID, without credentials, then keeps the result's script.
func (p *titlovi) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := titloviFileID.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a Titlovi subtitle ID is required", ErrInvalid)
	}
	downloaded, _, err := p.api.fetchLink(ctx, p.site+"/download/?"+url.Values{"type": {parts[1]}, "mediaid": {parts[2]}}.Encode())
	if err != nil {
		return Downloaded{}, err
	}
	// Titlovi answers an unknown ID with a tiny page instead of an error.
	if archiveKind(downloaded.Data) == "" && len(bytes.TrimSpace(downloaded.Data)) < 16 {
		return Downloaded{}, fmt.Errorf("%w: Titlovi no longer has this subtitle", ErrNotFound)
	}
	switch parts[3] {
	case "cyrl":
		downloaded.scriptLanguage = "sr-Cyrl"
	case "latn":
		downloaded.scriptLanguage = "sr-Latn"
	}
	return downloaded, nil
}

// Test signs in with a fresh token.
func (p *titlovi) Test(ctx context.Context) (string, error) {
	if _, err := p.login(ctx, true); err != nil {
		return "", err
	}
	return "signed in as " + truncate(p.username, 64), nil
}
