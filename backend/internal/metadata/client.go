package metadata

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

var logger = applog.New("metadata")

const (
	defaultBaseURL   = "https://www.omdbapi.com"
	requestTimeout   = 15 * time.Second
	maxResponseBytes = 4 << 20
	maxQueryRunes    = 256
	maxSearchPage    = 100
	cacheTTL         = time.Hour
	maxCacheEntries  = 512
	maxCachedBytes   = 64 << 10
)

// Error is a sanitized provider failure; Kind is stable for callers, Retry marks failures worth repeating, and Until ends a quota pause.
type Error struct {
	Op     string
	Kind   string
	Status int
	Retry  bool
	Until  time.Time
	Source string
}

func (e *Error) Error() string {
	detail := "metadata " + e.Op + ": "
	source := cmp.Or(e.Source, "OMDb")
	switch e.Kind {
	case "api key":
		return detail + source + " rejected the API key"
	case "rate limited":
		if !e.Until.IsZero() {
			return detail + source + " daily request limit reached; lookups pause until " + e.Until.Format("2006-01-02 15:04 UTC")
		}
		return detail + source + " rate limit reached; retry later"
	case "not found":
		return detail + "title was not found"
	case "not a movie":
		return detail + "title is not a movie"
	case "not a series":
		return detail + "title is not a series"
	case "unavailable":
		return detail + source + " is unavailable; retry later"
	case "timed out":
		return detail + "request timed out; retry later"
	case "cross-origin redirect":
		return detail + "provider redirect left the configured origin"
	case "response too large":
		return detail + "provider response is too large"
	case "invalid response":
		return detail + "provider response is not valid " + source + " data"
	default:
		if e.Status != 0 {
			return detail + "HTTP status " + strconv.Itoa(e.Status)
		}
		return detail + "request failed"
	}
}

type Client struct {
	base   *url.URL
	apiKey string
	http   *http.Client
	fresh  bool
}

func Configured(raw, key string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	_, err := New(raw, key)
	return err == nil
}

func New(baseURL, apiKey string) (*Client, error) {
	apiKey = strings.TrimSpace(apiKey)
	base, err := parseBaseURL(baseURL, defaultBaseURL)
	if err != nil {
		return nil, err
	}
	host := strings.ToLower(strings.TrimSuffix(base.Hostname(), "."))
	if apiKey == "" && (host == "omdbapi.com" || strings.HasSuffix(host, ".omdbapi.com")) {
		return nil, errors.New("metadata: an OMDb API key is required")
	}
	return &Client{base: base, apiKey: apiKey, http: &http.Client{Timeout: requestTimeout, CheckRedirect: sameOrigin(base)}}, nil
}

func (c *Client) SetTransport(t http.RoundTripper) { c.http.Transport = t }

func parseBaseURL(raw, fallback string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = fallback
	}
	base, err := url.Parse(raw)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, errors.New("metadata: URL is not a valid absolute URL")
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, errors.New("metadata: URL must use http or https")
	}
	if base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("metadata: URL must not include credentials, a query, or a fragment")
	}
	if base.Path == "" {
		base.Path = "/"
	}
	return base, nil
}

// Fresh returns a client that skips cached search and lookup answers, for explicit refreshes.
func (c *Client) Fresh() *Client {
	fresh := *c
	fresh.fresh = true
	return &fresh
}

func (c *Client) Search(ctx context.Context, query string, page int) ([]Title, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("metadata: a search query is required")
	}
	if utf8.RuneCountInString(query) > maxQueryRunes {
		return nil, errors.New("metadata: the search query is too long")
	}
	if page < 1 || page > maxSearchPage {
		return nil, errors.New("metadata: the search page must be between 1 and 100")
	}
	params := url.Values{"s": {query}, "type": {movieType}, "page": {strconv.Itoa(page)}}
	body, err := c.get(ctx, "search", params, true)
	if err != nil {
		return nil, err
	}
	return decodeSearch("search", body, movieType)
}

func (c *Client) Lookup(ctx context.Context, imdbID string) (Title, error) {
	id := strings.ToLower(strings.TrimSpace(imdbID))
	if !ValidIMDbID(id) {
		return Title{}, errors.New("metadata: an IMDb ID must be tt followed by 7 to 12 digits")
	}
	body, err := c.get(ctx, "lookup", url.Values{"i": {id}, "plot": {"full"}}, true)
	if err != nil {
		return Title{}, err
	}
	return decodeTitle("lookup", id, body, movieType)
}

func (c *Client) Test(ctx context.Context) error {
	params := url.Values{"s": {"test"}, "type": {"movie"}, "page": {"1"}}
	body, err := c.get(ctx, "test", params, false)
	if err != nil {
		return err
	}
	_, err = decodeSearch("test", body, movieType)
	return err
}

var errCrossOriginRedirect = errors.New("metadata redirect left the configured origin")

func sameOrigin(base *url.URL) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("metadata provider returned too many redirects")
		}
		if req.URL.Scheme != base.Scheme || req.URL.Host != base.Host {
			return errCrossOriginRedirect
		}
		return nil
	}
}

// OMDb quota state and successful responses are shared by every client in the process.
var shared struct {
	sync.Mutex
	paused map[string]time.Time
	cache  map[string]cachedBody
}

type cachedBody struct {
	body    []byte
	expires time.Time
}

// PausedUntil reports when lookups for this OMDb origin and key resume after the daily limit, or zero.
func PausedUntil(baseURL, apiKey string) time.Time {
	client, err := New(baseURL, apiKey)
	if err != nil {
		return time.Time{}
	}
	return client.PausedUntil()
}

func (c *Client) PausedUntil() time.Time {
	shared.Lock()
	defer shared.Unlock()
	return c.pausedLocked()
}

// Spread lengthens a refresh interval by up to a quarter, fixed per item, so titles added together fall due apart.
func Spread(id string, interval time.Duration) time.Duration {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(id))
	return interval + interval*time.Duration(hash.Sum32()%256)/1024
}

func (c *Client) quotaKey() string {
	return c.base.Scheme + "://" + c.base.Host + "\x00" + c.apiKey
}

func (c *Client) pausedLocked() time.Time {
	until := shared.paused[c.quotaKey()]
	if time.Now().After(until) {
		return time.Time{}
	}
	return until
}

// get answers repeated searches and lookups from a short shared cache; seasons and tests always reach OMDb.
func (c *Client) get(ctx context.Context, op string, params url.Values, cacheable bool) (body []byte, err error) {
	target := *c.base
	target.RawQuery = params.Encode()
	cacheKey := c.quotaKey() + target.String()
	shared.Lock()
	until := c.pausedLocked()
	cached, hit := shared.cache[cacheKey]
	shared.Unlock()
	if !until.IsZero() {
		return nil, &Error{Op: op, Kind: "rate limited", Retry: true, Until: until}
	}
	if hit && cacheable && !c.fresh && time.Now().Before(cached.expires) {
		return cached.body, nil
	}
	defer func() { report("OMDb", err) }()
	if c.apiKey != "" {
		params.Set("apikey", c.apiKey)
	}
	target.RawQuery = params.Encode()
	resp, body, err := fetch(ctx, c.http, op, target, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	status := resp.StatusCode
	message := envelopeError(body)
	if providerErr := classifyProviderError(op, message, status); message != "" && providerErr.Kind == "rate limited" {
		providerErr.Until = c.pause()
		return nil, providerErr
	}
	if err := statusError(op, status); err != nil {
		if message != "" {
			return nil, classifyProviderError(op, message, status)
		}
		return nil, err
	}
	if cacheable && len(body) <= maxCachedBytes && (message == "" || notFound(message)) {
		c.remember(cacheKey, body)
	}
	return body, nil
}

// report tells System Health how a call that reached the provider went; a title it does not have is an answer, not a failure.
func report(source string, err error) {
	if providerErr, ok := errors.AsType[*Error](err); ok && providerErr.Kind == "not found" {
		err = nil
	}
	operations.ReportProvider("metadata", source, err)
}

// fetch performs one GET, returning the closed response with its body, and maps transport failures to sanitized errors.
func fetch(ctx context.Context, client *http.Client, op string, target url.URL, maxBytes int64) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, nil, &Error{Op: op, Kind: "request failed"}
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, ctxErr
		}
		if errors.Is(err, errCrossOriginRedirect) {
			return nil, nil, &Error{Op: op, Kind: "cross-origin redirect"}
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Timeout() {
			return nil, nil, &Error{Op: op, Kind: "timed out", Retry: true}
		}
		return nil, nil, &Error{Op: op, Kind: "request failed", Retry: true}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, ctxErr
		}
		return nil, nil, &Error{Op: op, Kind: "request failed", Retry: true}
	}
	if int64(len(body)) > maxBytes {
		return nil, nil, &Error{Op: op, Kind: "response too large"}
	}
	return resp, body, nil
}

// pause stops calls with this key until the next UTC day, when OMDb's daily quota resets.
func (c *Client) pause() time.Time {
	until := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	shared.Lock()
	defer shared.Unlock()
	if shared.paused == nil {
		shared.paused = map[string]time.Time{}
	}
	if !shared.paused[c.quotaKey()].Equal(until) {
		logger.Warn("OMDb daily request limit reached; metadata lookups are paused", "until", until)
	}
	shared.paused[c.quotaKey()] = until
	return until
}

func (c *Client) remember(key string, body []byte) {
	shared.Lock()
	defer shared.Unlock()
	now := time.Now()
	if len(shared.cache) >= maxCacheEntries {
		for name, entry := range shared.cache {
			if now.After(entry.expires) || len(shared.cache) >= maxCacheEntries {
				delete(shared.cache, name)
			}
		}
	}
	if shared.cache == nil {
		shared.cache = map[string]cachedBody{}
	}
	shared.cache[key] = cachedBody{body: body, expires: now.Add(cacheTTL)}
}

func statusError(op string, status int) error {
	switch {
	case status >= http.StatusOK && status < http.StatusMultipleChoices:
		return nil
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &Error{Op: op, Kind: "api key", Status: status}
	case status == http.StatusTooManyRequests:
		return &Error{Op: op, Kind: "rate limited", Status: status, Retry: true}
	case status >= http.StatusInternalServerError:
		return &Error{Op: op, Kind: "unavailable", Status: status, Retry: true}
	default:
		return &Error{Op: op, Kind: "request failed", Status: status}
	}
}
