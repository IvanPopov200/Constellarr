package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeLegendasNet = "legendasnet"
	legendasEndpoint        = "https://legendas.net/api/v1"
	// legendasPages bounds a search to 50 hits and a download's lookup of its subtitle to 100.
	legendasPages        = 2
	legendasResolvePages = 4
)

// The documented limits are 30 searches, 12 downloads and 6 sign-ins (per address) a minute.
var (
	legendasInterval         = 2 * time.Second
	legendasDownloadInterval = 5 * time.Second
	legendasLoginInterval    = 10 * time.Second
)

var (
	legendasMovieID   = regexp.MustCompile(`^m-([1-9][0-9]{0,9})-([1-9][0-9]{0,11})$`)
	legendasEpisodeID = regexp.MustCompile(`^t-([1-9][0-9]{0,9})-([0-9]{1,4})-([0-9]{1,5})-([1-9][0-9]{0,11})$`)
	legendasForced    = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:forced|foreign)(?:[^\p{L}]|$)`)
)

var errLegendasToken = errors.New("Legendas.net rejected the sign-in token")

// Legendas.net does not say which time zone its daily quota resets in; the site is Brazilian, so assume Brasília time.
var legendasQuotaZone = time.FixedZone("BRT", -3*60*60)

type legendasLogin struct {
	token string
	free  bool
	until time.Time
}

// legendasLogins caches tokens per endpoint and credentials across the short-lived providers built for each request.
var legendasLogins sync.Map

type legendasNet struct {
	id        string
	name      string
	api       *keyedAPI
	email     string
	password  string
	account   [32]byte
	logins    *rate.Limiter
	downloads *rate.Limiter
}

func newLegendasNet(cfg Provider, client *http.Client) (*legendasNet, error) {
	api, err := newKeyedAPI("Legendas.net", cfg, client, legendasEndpoint, "", "", legendasInterval)
	if err != nil {
		return nil, err
	}
	email, password := strings.TrimSpace(cfg.Settings["email"]), cfg.Settings["password"]
	// The sign-in body holds the password, which Go resends on HTTP 307 and 308, and every other request the bearer token.
	api.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("%w: Legendas.net redirected a signed-in request", ErrUnsafe)
	}
	api.status = func(route string, response *http.Response) error {
		switch {
		case route == "/login" && response.StatusCode == http.StatusUnauthorized:
			return fmt.Errorf("%w: Legendas.net rejected the email or password, or the account is not activated", ErrNotConfigured)
		case response.StatusCode == http.StatusUnauthorized:
			return errLegendasToken
		case strings.HasPrefix(route, "/download/") && response.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: Legendas.net no longer has this subtitle", ErrNotFound)
		}
		return statusOnlyError(api.provider, response)
	}
	limiter := func(kind, scope string, every time.Duration) *rate.Limiter {
		limiter, _ := accountLimiters.LoadOrStore(sha256.Sum256([]byte("Legendas.net "+kind+"\x00"+scope)), rate.NewLimiter(rate.Every(every), 1))
		return limiter.(*rate.Limiter)
	}
	return &legendasNet{
		id: cfg.ID, name: cfg.Name, api: api, email: email, password: password,
		account:   sha256.Sum256([]byte(api.endpoint + "\x00" + email + "\x00" + password)),
		logins:    limiter("login", api.endpoint, legendasLoginInterval),
		downloads: limiter("download", api.endpoint+"\x00"+email, legendasDownloadInterval),
	}, nil
}

func (p *legendasNet) ID() string   { return p.id }
func (p *legendasNet) Name() string { return p.name }

// login reuses a cached token for 50 of its 60 minutes.
func (p *legendasNet) login(ctx context.Context, force bool) (legendasLogin, error) {
	if cached, ok := legendasLogins.Load(p.account); ok && !force && time.Now().Before(cached.(legendasLogin).until) {
		return cached.(legendasLogin), nil
	}
	if err := p.logins.Wait(ctx); err != nil {
		return legendasLogin{}, fmt.Errorf("Legendas.net sign-in waited for its rate limit: %w", cmp.Or(ctx.Err(), context.DeadlineExceeded))
	}
	var body struct {
		Token string `json:"access_token"`
		User  struct {
			Type flexString `json:"user_type"`
		} `json:"user"`
	}
	if err := p.api.sendJSON(ctx, http.MethodPost, "/login", nil, map[string]string{"email": p.email, "password": p.password}, &body); err != nil {
		return legendasLogin{}, err
	}
	if body.Token == "" {
		return legendasLogin{}, errors.New("Legendas.net sign-in returned no token")
	}
	login := legendasLogin{token: body.Token, free: body.User.Type.String() == "0", until: time.Now().Add(50 * time.Minute)}
	legendasLogins.Store(p.account, login)
	return login, nil
}

// get sends one signed GET, signing in again once when the cached token is refused.
func (p *legendasNet) get(ctx context.Context, route string, params url.Values, limit int) ([]byte, http.Header, error) {
	for retried := false; ; retried = true {
		login, err := p.login(ctx, retried)
		if err != nil {
			return nil, nil, err
		}
		api := *p.api
		api.header, api.prefix, api.apiKey = "Authorization", "Bearer ", login.token
		data, header, err := api.get(ctx, route, params, limit)
		if !errors.Is(err, errLegendasToken) {
			return data, header, err
		}
		if retried {
			return nil, nil, fmt.Errorf("%w: %w", ErrNotConfigured, err)
		}
	}
}

type legendasHit struct {
	ID          flexInt `json:"id"`
	Name        string  `json:"name"`
	TMDbID      flexInt `json:"tmdb_id"`
	Path        string  `json:"path"`
	Season      flexInt `json:"season"`
	Episode     flexInt `json:"episode"`
	ReleaseName string  `json:"release_name"`
	Comment     string  `json:"comment"`
}

// search collects candidates or stops at the exact subtitle when resolving a download.
func (p *legendasNet) search(ctx context.Context, episode bool, params url.Values, resolveID string) ([]legendasHit, error) {
	route, pages := "/search/movie", legendasPages
	if episode {
		route = "/search/tv"
	}
	if resolveID != "" {
		pages = legendasResolvePages
	}
	hits := []legendasHit{}
	for page := 1; page <= pages; page++ {
		params.Set("page", strconv.Itoa(page))
		params.Set("per_page", "25")
		data, _, err := p.get(ctx, route, params, searchBodyLimit)
		if err != nil {
			return nil, err
		}
		var body struct {
			Movies []legendasHit `json:"movies"`
			Shows  []legendasHit `json:"tv_shows"`
			More   bool          `json:"has_more"`
		}
		if json.Unmarshal(data, &body) != nil {
			return nil, errors.New("Legendas.net returned an unreadable response")
		}
		items := body.Movies
		if episode {
			items = body.Shows
		}
		for _, hit := range items {
			if resolveID == "" {
				hits = append(hits, hit)
			} else if hit.ID.String() == resolveID && hit.TMDbID.String() == params.Get("tmdb_id") &&
				(!episode || (hit.Season.String() == params.Get("tv_season") && hit.Episode.String() == params.Get("tv_episode"))) {
				return []legendasHit{hit}, nil
			}
		}
		if !body.More || len(items) == 0 {
			break
		}
	}
	return hits, nil
}

// Search asks for Brazilian Portuguese subtitles by IMDb ID and, when that finds nothing, by title.
// Hits found by IMDb ID for a single TMDB title are verified; title hits need a release name with the title and year, or the video's exact name.
func (p *legendasNet) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	episode, title := query.Type == KindEpisode, strings.TrimSpace(query.Query)
	if !slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches("pt-BR", want) }) || title == "" || (episode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	params, imdb := url.Values{}, strings.ToLower(strings.TrimSpace(cmp.Or(query.IMDbID, query.ParentIMDbID)))
	if episode {
		params.Set("tv_season", strconv.Itoa(query.Season))
		params.Set("tv_episode", strconv.Itoa(query.Episode))
	}
	var hits []legendasHit
	var err error
	if imdbTitleID.MatchString(imdb) {
		params.Set("imdb_id", imdb)
		if hits, err = p.search(ctx, episode, params, ""); err != nil {
			return nil, err
		}
	}
	byID := len(hits) > 0
	// The IMDb lookup can miss titles the site has, so the title search follows.
	if !byID {
		params.Del("imdb_id")
		params.Set("name", title)
		if hits, err = p.search(ctx, episode, params, ""); err != nil {
			return nil, err
		}
	}
	type candidate struct {
		hit          legendasHit
		release      string
		exact, named bool
	}
	candidates, titles := []candidate{}, map[int]bool{}
	for _, hit := range hits {
		if hit.ID <= 0 || hit.TMDbID <= 0 || hit.Path == "" || (episode && (int(hit.Season) != query.Season || int(hit.Episode) != query.Episode)) {
			continue
		}
		release, _, ok := describedRelease(query, hit.ReleaseName)
		identity, parsed := library.ParseEpisode(release)
		if !ok || (parsed && (!episode || identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode)))) {
			continue
		}
		exact := query.VideoName != "" && strings.EqualFold(release, query.VideoName)
		named := !episode && query.Year > 0 && strings.HasPrefix(normalName(release)+" ", normalName(title)+" "+strconv.Itoa(query.Year)+" ")
		if !byID && !exact && !named && !sameName(hit.Name, title) {
			continue
		}
		candidates = append(candidates, candidate{hit, release, exact, named})
		titles[int(hit.TMDbID)] = true
	}
	results := []Result{}
	for _, c := range candidates {
		hit, release := c.hit, c.release
		// Hits for more than one TMDB title are ambiguous unless the release is the video itself.
		strong := c.exact || (len(titles) == 1 && (byID || c.named))
		fileID := "m-" + hit.TMDbID.String() + "-" + hit.ID.String()
		if episode {
			fileID = fmt.Sprintf("t-%d-%d-%d-%d", hit.TMDbID, query.Season, query.Episode, hit.ID)
		}
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       fileID,
			SubtitleID:   hit.ID.String(),
			Language:     "pt-BR",
			Forced:       legendasForced.MatchString(hit.Comment + " " + hit.ReleaseName),
			HI:           hearingTag.MatchString(hit.Comment+" "+hit.ReleaseName) || captionTag.MatchString(hit.Comment),
			Release:      cmp.Or(release, truncate(hit.Name, maxTextRunes)),
			MatchedBy:    matchID,
			verifiedOnly: !strong,
		}
		if link, err := url.Parse(hit.Path); err == nil {
			result.FileName = truncate(path.Base(link.Path), maxTextRunes)
		}
		if !strong {
			result.MatchedBy = matchTitle
		}
		results = append(results, result)
	}
	return results, nil
}

// Download looks the subtitle up again by its TMDB title (and episode), then fetches the listed path below the configured API.
// A daily quota notice arrives as HTTP 200 JSON and pauses the provider until midnight.
func (p *legendasNet) Download(ctx context.Context, fileID string) (Downloaded, error) {
	params, kind, id := url.Values{}, "movie", ""
	if parts := legendasMovieID.FindStringSubmatch(fileID); parts != nil {
		params.Set("tmdb_id", parts[1])
		id = parts[2]
	} else if parts := legendasEpisodeID.FindStringSubmatch(fileID); parts != nil {
		params = url.Values{"tmdb_id": {parts[1]}, "tv_season": {parts[2]}, "tv_episode": {parts[3]}}
		kind, id = "tv", parts[4]
	} else {
		return Downloaded{}, fmt.Errorf("%w: a Legendas.net subtitle ID is required", ErrInvalid)
	}
	hits, err := p.search(ctx, kind == "tv", params, id)
	if err != nil {
		return Downloaded{}, err
	}
	if len(hits) == 0 {
		return Downloaded{}, fmt.Errorf("%w: Legendas.net no longer lists this subtitle", ErrNotFound)
	}
	route, query, err := p.downloadRoute(kind, hits[0].Path, id)
	if err != nil {
		return Downloaded{}, err
	}
	if err := p.downloads.Wait(ctx); err != nil {
		return Downloaded{}, fmt.Errorf("Legendas.net download waited for its rate limit: %w", cmp.Or(ctx.Err(), context.DeadlineExceeded))
	}
	data, header, err := p.get(ctx, route, query, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	var notice struct {
		Message string `json:"message"`
	}
	// The notice names the account's email address, so it is never quoted.
	if trimmed := bytes.TrimSpace(data); (strings.Contains(header.Get("Content-Type"), "json") || bytes.HasPrefix(trimmed, []byte("{"))) && json.Unmarshal(trimmed, &notice) == nil {
		if strings.Contains(strings.ToLower(notice.Message), "limit") {
			now := time.Now().In(legendasQuotaZone)
			return Downloaded{}, &limitError{kind: ErrQuota, message: "Legendas.net daily download limit reached", reset: time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, legendasQuotaZone)}
		}
		return Downloaded{}, errors.New("Legendas.net returned a notice instead of the subtitle")
	}
	return Downloaded{Data: data, FileName: cmp.Or(attachmentName(header), truncate(path.Base(route), maxTextRunes))}, nil
}

// downloadRoute accepts only a path below the configured API's download folder for this kind and subtitle ID, re-escaping each segment.
func (p *legendasNet) downloadRoute(kind, link, id string) (string, url.Values, error) {
	base, _ := url.Parse(p.api.endpoint)
	prefix := base.Path + "/download/" + kind + "/"
	target, err := url.Parse(link)
	if err != nil || target.User != nil || ((target.Scheme != "" || target.Host != "") && !sameOrigin(base, target)) || !strings.HasPrefix(target.Path, prefix) || target.Query().Get("legenda_id") != id {
		return "", nil, fmt.Errorf("%w: Legendas.net listed a download path outside its API", ErrUnsafe)
	}
	segments := strings.Split(strings.TrimPrefix(target.Path, prefix), "/")
	for i, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsFunc(segment, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
			return "", nil, fmt.Errorf("%w: Legendas.net listed a download path outside its API", ErrUnsafe)
		}
		segments[i] = url.PathEscape(segment)
	}
	query := url.Values{"legenda_id": {id}}
	if movie := target.Query().Get("movie_id"); movie != "" {
		if _, err := strconv.ParseUint(movie, 10, 32); err == nil {
			query.Set("movie_id", movie)
		}
	}
	return "/download/" + kind + "/" + strings.Join(segments, "/"), query, nil
}

// Test signs in afresh.
func (p *legendasNet) Test(ctx context.Context) (string, error) {
	login, err := p.login(ctx, true)
	if err != nil {
		return "", err
	}
	if login.free {
		return "signed in; free accounts can download 15 subtitles a day", nil
	}
	return "signed in", nil
}
