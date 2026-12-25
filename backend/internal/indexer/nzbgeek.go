package indexer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	requestTimeout = 30 * time.Second
	maxSearchBytes = 16 << 20
	maxNZBBytes    = 32 << 20
	movieCategory  = 2000
	tvCategory     = 5000
	musicCategory  = 3000
	searchPageSize = 100
	maxResults     = 1000
	maxQueryRunes  = 256
	maxIDBytes     = 128
	maxTVSeason    = 100
	maxTVEpisode   = 1000
	// searchBudget keeps a slow indexer's pages inside the API's 60-second response limit.
	searchBudget = 25 * time.Second
)

type Release struct {
	ID        string    `json:"id"`
	Protocol  string    `json:"protocol,omitempty"`
	Source    string    `json:"source,omitempty"`
	Seeders   int       `json:"seeders,omitempty"`
	Title     string    `json:"title"`
	Size      int64     `json:"size"`
	Published time.Time `json:"published"`
	IMDbID    string    `json:"imdbId,omitempty"`
	Season    int       `json:"season,omitempty"`
	Episode   int       `json:"episode,omitempty"`
	TVDBID    string    `json:"tvdbId,omitempty"`
	Artist    string    `json:"artist,omitempty"`
	Album     string    `json:"album,omitempty"`
	Year      int       `json:"year,omitempty"`
}

type Error struct {
	Op         string        // call that failed: "test", "search", "movie", "tv", "music", "rss", "tv rss", "music rss", or "nzb"
	Kind       string        // stable category, for example "cross-origin redirect" or "invalid response"
	Status     int           // HTTP status code when the server answered
	Code       int           // Newznab error code when the API returned an error envelope
	RetryAfter time.Duration // server-requested wait when it reported a request limit
}

// RateLimited reports an HTTP 429 or a Newznab request or download limit (codes 429, 500 and 501).
func (e *Error) RateLimited() bool {
	return e.Kind == "rate limited"
}

func (e *Error) Error() string {
	return "indexer " + e.Op + ": " + e.Reason()
}

// Reason says what went wrong without naming the call; the server's own description stays out because it can echo request details.
func (e *Error) Reason() string {
	switch {
	case e.RateLimited():
		return "request limit reached"
	case e.Code == 100:
		return "the indexer rejected the API key; check the key"
	case e.Code == 101:
		return "the indexer account is suspended"
	case e.Code == 102:
		return "the account is not allowed to use the indexer's API"
	case e.Code == 910:
		return "the indexer's API is turned off"
	case e.Code != 0:
		return "API error " + strconv.Itoa(e.Code)
	case e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden:
		return "the indexer rejected the API key (HTTP status " + strconv.Itoa(e.Status) + "); check the key"
	case e.Status != 0:
		return "HTTP status " + strconv.Itoa(e.Status)
	default:
		return e.Kind
	}
}

type Client struct {
	base       *url.URL
	apiKey     string
	categories []int
	http       *http.Client
}

// New builds a Newznab client; categories, when given, replace the default movie (2000) and TV (5000) categories.
func New(baseURL, apiKey string, categories ...int) (*Client, error) {
	base, err := url.Parse(baseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, errors.New("indexer URL is not a valid absolute URL")
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, errors.New("indexer URL must use http or https")
	}
	if base.User != nil {
		return nil, errors.New("indexer URL must not include credentials")
	}
	if base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("indexer URL must not include a query or fragment")
	}
	client := &Client{base: base, apiKey: apiKey, categories: categories}
	client.http = &http.Client{
		Timeout:       requestTimeout,
		CheckRedirect: client.checkRedirect,
	}
	return client, nil
}

// Searches reports whether the configured categories include any in the 1000-wide group of base, such as 2000 for movies.
func (c *Client) Searches(base int) bool {
	return c.category(base) != ""
}

func (c *Client) category(base int) string {
	if len(c.categories) == 0 {
		return strconv.Itoa(base)
	}
	var picked []string
	for _, category := range c.categories {
		if category >= base && category < base+1000 {
			picked = append(picked, strconv.Itoa(category))
		}
	}
	return strings.Join(picked, ",")
}

func (c *Client) Test(ctx context.Context) error {
	params := url.Values{"t": {"search"}, "limit": {"1"}}
	body, err := c.get(ctx, "test", params, maxSearchBytes)
	if err != nil {
		return err
	}
	_, err = parseSearch(body, "test")
	return err
}

func (c *Client) Search(ctx context.Context, query string) ([]Release, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("search query is required")
	}
	if utf8.RuneCountInString(query) > maxQueryRunes {
		return nil, errors.New("search query is too long")
	}
	return c.searchPages(ctx, "search", url.Values{
		"t":        {"search"},
		"q":        {query},
		"cat":      {c.category(movieCategory)},
		"extended": {"1"},
	})
}

// SearchMovie searches by IMDb ID, falling back to a title and year search without one.
func (c *Client) SearchMovie(ctx context.Context, imdbID, title string, year int) ([]Release, error) {
	id, ok := normalizeIMDbID(imdbID)
	if !ok {
		if strings.TrimSpace(imdbID) != "" {
			return nil, errors.New("IMDb ID is invalid")
		}
		query := strings.TrimSpace(title)
		if query == "" {
			return nil, errors.New("movie search needs an IMDb ID or a title")
		}
		if year > 0 {
			query += " " + strconv.Itoa(year)
		}
		return c.Search(ctx, query)
	}
	return c.searchPages(ctx, "movie", url.Values{
		"t":      {"movie"},
		"imdbid": {id},
		"cat":    {c.category(movieCategory)},
	})
}

// SearchTV searches TV releases by title; the optional IMDb ID is validated but not sent because the provider's TV search does not accept it.
func (c *Client) SearchTV(ctx context.Context, imdbID, title string, season, episode int) ([]Release, error) {
	query := strings.TrimSpace(title)
	if query == "" {
		return nil, errors.New("TV search needs a title")
	}
	if utf8.RuneCountInString(query) > maxQueryRunes {
		return nil, errors.New("search query is too long")
	}
	if _, ok := normalizeIMDbID(imdbID); !ok && strings.TrimSpace(imdbID) != "" {
		return nil, errors.New("IMDb ID is invalid")
	}
	if season < -1 || season > maxTVSeason {
		return nil, errors.New("TV season must be between 0 and 100, or -1 for all seasons")
	}
	if episode < 0 || episode > maxTVEpisode || (episode > 0 && season < 0) {
		return nil, errors.New("TV episode must be between 0 and 1000 and needs a season")
	}
	params := url.Values{
		"t":        {"tvsearch"},
		"q":        {query},
		"cat":      {c.category(tvCategory)},
		"extended": {"1"},
	}
	if season >= 0 {
		params.Set("season", strconv.Itoa(season))
		if episode > 0 {
			params.Set("ep", strconv.Itoa(episode))
		}
	}
	return c.searchPages(ctx, "tv", params)
}

// RSS retrieves the recent movie feed without a query.
func (c *Client) RSS(ctx context.Context) ([]Release, error) {
	params := url.Values{
		"t":        {"search"},
		"cat":      {c.category(movieCategory)},
		"extended": {"1"},
	}
	body, err := c.get(ctx, "rss", params, maxSearchBytes)
	if err != nil {
		return nil, err
	}
	return parseSearch(body, "rss")
}

// SearchMusic uses the Newznab audio search, falling back to a plain search on indexers without it; some, including NZBGeek, only filter on q.
func (c *Client) SearchMusic(ctx context.Context, artist, album, query string, year int) ([]Release, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("music search needs an artist, album, or query")
	}
	if utf8.RuneCountInString(query) > maxQueryRunes || utf8.RuneCountInString(artist) > maxQueryRunes || utf8.RuneCountInString(album) > maxQueryRunes {
		return nil, errors.New("search query is too long")
	}
	params := url.Values{"t": {"music"}, "q": {query}, "cat": {c.category(musicCategory)}, "extended": {"1"}}
	if artist = strings.TrimSpace(artist); artist != "" {
		params.Set("artist", artist)
	}
	if album = strings.TrimSpace(album); album != "" {
		params.Set("album", album)
	}
	if year > 0 {
		params.Set("year", strconv.Itoa(year))
	}
	releases, err := c.searchPages(ctx, "music", params)
	var apiErr *Error
	if len(releases) == 0 && errors.As(err, &apiErr) && apiErr.Code != 0 {
		params.Set("t", "search")
		return c.searchPages(ctx, "music", params)
	}
	return releases, err
}

// RSSMusic retrieves the recent audio feed without a query.
func (c *Client) RSSMusic(ctx context.Context) ([]Release, error) {
	return c.searchAs(ctx, "music rss", url.Values{"t": {"search"}, "cat": {c.category(musicCategory)}, "extended": {"1"}})
}

func (c *Client) searchAs(ctx context.Context, op string, params url.Values) ([]Release, error) {
	body, err := c.get(ctx, op, params, maxSearchBytes)
	if err != nil {
		return nil, err
	}
	return parseSearch(body, op)
}

// searchPages reads every page of a search, because indexers list the newest posts first and a season pack is often older than hundreds of episodes.
// When a later page fails, the releases found so far are returned with the error.
func (c *Client) searchPages(ctx context.Context, op string, params url.Values) ([]Release, error) {
	params.Set("limit", strconv.Itoa(searchPageSize))
	releases := []Release{}
	seen := map[string]bool{}
	started := time.Now()
	for offset := 0; offset < maxResults; {
		if time.Since(started) > searchBudget {
			return releases, &Error{Op: op, Kind: "timed out"}
		}
		params.Set("offset", strconv.Itoa(offset))
		body, err := c.get(ctx, op, params, maxSearchBytes)
		if err != nil {
			return releases, err
		}
		feed, err := parseFeed(body, op)
		if err != nil {
			return releases, err
		}
		found := len(releases)
		for _, release := range feed.releases(op) {
			if !seen[release.ID] {
				seen[release.ID] = true
				releases = append(releases, release)
			}
		}
		size := len(feed.Channel.Items)
		offset += size
		total, _ := strconv.Atoi(feed.Channel.Response.Total)
		// An indexer that ignores the offset repeats its first page; one that caps pages below the limit still reports the total.
		if len(releases) == found || (size < searchPageSize && offset >= total) {
			break
		}
	}
	return releases, nil
}

// RSSTV retrieves the recent TV feed without a query.
func (c *Client) RSSTV(ctx context.Context) ([]Release, error) {
	params := url.Values{
		"t":        {"search"},
		"cat":      {c.category(tvCategory)},
		"extended": {"1"},
	}
	body, err := c.get(ctx, "tv rss", params, maxSearchBytes)
	if err != nil {
		return nil, err
	}
	return parseSearch(body, "tv rss")
}

func (c *Client) NZB(ctx context.Context, id string) ([]byte, error) {
	if !validID(id) {
		return nil, errors.New("release ID is invalid")
	}
	body, err := c.get(ctx, "nzb", url.Values{"t": {"get"}, "id": {id}}, maxNZBBytes)
	if err != nil {
		return nil, err
	}
	root, attrs, err := firstElement(body)
	if err != nil {
		return nil, &Error{Op: "nzb", Kind: "invalid response"}
	}
	if root == "error" {
		return nil, apiError("nzb", attrs)
	}
	if root != "nzb" {
		return nil, &Error{Op: "nzb", Kind: "invalid response"}
	}
	return body, nil
}

var errCrossOriginRedirect = errors.New("indexer redirect left the configured origin")

func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("indexer returned too many redirects")
	}
	if req.URL.Scheme != c.base.Scheme || req.URL.Host != c.base.Host {
		return errCrossOriginRedirect
	}
	return nil
}

func (c *Client) get(ctx context.Context, op string, params url.Values, maxBytes int64) ([]byte, error) {
	params.Set("apikey", c.apiKey)
	target := *c.base
	target.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, &Error{Op: op, Kind: "request failed"}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, errCrossOriginRedirect) {
			return nil, &Error{Op: op, Kind: "cross-origin redirect"}
		}
		return nil, &Error{Op: op, Kind: transportFailure(err)}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &Error{Op: op, Kind: "rate limited", Status: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, &Error{Op: op, Status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, &Error{Op: op, Kind: "request failed"}
	}
	if int64(len(body)) > maxBytes {
		return nil, &Error{Op: op, Kind: "response too large"}
	}
	return body, nil
}

func parseSearch(body []byte, op string) ([]Release, error) {
	feed, err := parseFeed(body, op)
	if err != nil {
		return nil, err
	}
	return feed.releases(op), nil
}

func parseFeed(body []byte, op string) (rss, error) {
	root, attrs, err := firstElement(body)
	if err != nil {
		return rss{}, &Error{Op: op, Kind: "invalid response"}
	}
	if root == "error" {
		return rss{}, apiError(op, attrs)
	}
	if root != "rss" {
		return rss{}, &Error{Op: op, Kind: "invalid response"}
	}
	var feed rss
	if err := xml.Unmarshal(body, &feed); err != nil {
		return rss{}, &Error{Op: op, Kind: "invalid response"}
	}
	return feed, nil
}

func (feed rss) releases(op string) []Release {
	releases := make([]Release, 0, len(feed.Channel.Items))
	for _, item := range feed.Channel.Items {
		// Indexers that ignore cat can answer an audio search with other media, which music must not grab.
		if release, ok := item.release(); ok && (!strings.HasPrefix(op, "music") || item.inGroup(musicCategory)) {
			releases = append(releases, release)
		}
	}
	return releases
}

func firstElement(body []byte) (string, map[string]string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", nil, err
		}
		if start, ok := token.(xml.StartElement); ok {
			attrs := make(map[string]string, len(start.Attr))
			for _, attr := range start.Attr {
				attrs[attr.Name.Local] = attr.Value
			}
			return start.Name.Local, attrs, nil
		}
	}
}

func apiError(op string, attrs map[string]string) *Error {
	code, _ := strconv.Atoi(attrs["code"])
	kind := "api"
	if code == 429 || code == 500 || code == 501 || strings.Contains(strings.ToLower(attrs["description"]), "limit") {
		kind = "rate limited"
	}
	return &Error{Op: op, Kind: kind, Code: code}
}

// transportFailure names the cause without the *url.Error text, which contains the request URL and its API key.
func transportFailure(err error) string {
	var urlErr *url.Error
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &urlErr) && urlErr.Timeout():
		return "timed out"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.As(err, &dnsErr):
		return "host not found"
	case errors.As(err, &certErr):
		return "certificate not trusted"
	default:
		return "request failed"
	}
}

// retryAfter accepts delta seconds or an HTTP date, the two forms RFC 9110 allows.
func retryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}

type rss struct {
	Channel struct {
		Response struct {
			Total string `xml:"total,attr"`
		} `xml:"response"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title     string `xml:"title"`
	GUID      string `xml:"guid"`
	PubDate   string `xml:"pubDate"`
	Enclosure struct {
		Length string `xml:"length,attr"`
	} `xml:"enclosure"`
	Attributes []rssAttribute `xml:"attr"`
}

type rssAttribute struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

func (item rssItem) release() (Release, bool) {
	title := strings.TrimSpace(item.Title)
	if title == "" {
		return Release{}, false
	}
	id := normalizeID(item.attribute("guid"))
	if !validID(id) {
		id = normalizeID(item.GUID)
	}
	if !validID(id) {
		return Release{}, false
	}
	size, _ := strconv.ParseInt(strings.TrimSpace(item.attribute("size")), 10, 64)
	if size <= 0 {
		size, _ = strconv.ParseInt(strings.TrimSpace(item.Enclosure.Length), 10, 64)
	}
	if size < 0 {
		size = 0
	}
	return Release{
		ID: id, Title: title, Size: size, Published: parseDate(item.PubDate), IMDbID: item.imdbID(),
		Season: item.positiveValue("season"), Episode: item.positiveValue("episode"), TVDBID: item.tvdbID(),
		Artist: strings.TrimSpace(item.attributeFold("artist")), Album: strings.TrimSpace(item.attributeFold("album")), Year: item.positiveValue("year"),
	}, true
}

func (item rssItem) attribute(name string) string {
	for _, attr := range item.Attributes {
		if attr.Name == name {
			return attr.Value
		}
	}
	return ""
}

func (item rssItem) attributeFold(name string) string {
	for _, attr := range item.Attributes {
		if strings.EqualFold(strings.TrimSpace(attr.Name), name) {
			return attr.Value
		}
	}
	return ""
}

// inGroup reports whether the item is untagged or tagged with a category in base's 1000-wide group.
func (item rssItem) inGroup(base int) bool {
	tagged := false
	for _, attr := range item.Attributes {
		if !strings.EqualFold(strings.TrimSpace(attr.Name), "category") {
			continue
		}
		for _, field := range strings.FieldsFunc(attr.Value, func(r rune) bool { return r == ',' || r == ' ' }) {
			if number, err := strconv.Atoi(field); err == nil && number >= 1000 && number < 10000 {
				if number >= base && number < base+1000 {
					return true
				}
				tagged = true
			}
		}
	}
	return !tagged
}

// positiveValue parses a numeric attribute strictly, treating missing or invalid values as unknown.
func (item rssItem) positiveValue(name string) int {
	value, err := strconv.Atoi(strings.TrimSpace(item.attributeFold(name)))
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

func (item rssItem) tvdbID() string {
	value := strings.TrimSpace(item.attributeFold("tvdbid"))
	if value == "" {
		value = strings.TrimSpace(item.attributeFold("tvdb"))
	}
	if value == "" {
		return ""
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return ""
		}
	}
	return value
}

func (item rssItem) imdbID() string {
	for _, attr := range item.Attributes {
		switch strings.ToLower(strings.TrimSpace(attr.Name)) {
		case "imdb", "imdbid":
			if digits, ok := normalizeIMDbID(attr.Value); ok {
				return "tt" + digits
			}
		}
	}
	return ""
}

func normalizeID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := url.Parse(raw); err == nil && (parsed.Host != "" || strings.HasPrefix(raw, "/")) {
		segment := path.Base(parsed.Path)
		if segment == "." || segment == "/" {
			return ""
		}
		raw = segment
	}
	if len(raw) > 4 && strings.EqualFold(raw[len(raw)-4:], ".nzb") {
		raw = raw[:len(raw)-4]
	}
	return raw
}

// normalizeIMDbID returns the digit part of an IMDb ID, accepting an optional tt prefix.
func normalizeIMDbID(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 2 && (raw[0] == 't' || raw[0] == 'T') && (raw[1] == 't' || raw[1] == 'T') {
		raw = raw[2:]
	}
	if len(raw) < 7 || len(raw) > 12 {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return "", false
		}
	}
	return raw, true
}

func validID(id string) bool {
	if id == "" || len(id) > maxIDBytes {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

var dateLayouts = []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822, time.ANSIC}

func parseDate(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range dateLayouts {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed
		}
	}
	return time.Time{}
}
