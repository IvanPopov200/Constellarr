package torrents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/cardigann"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	maxSourceURLBytes   = 2048
	maxAPIKeyBytes      = 512
	maxCategories       = 20
	maxResultsPerSource = 200
	maxRedirects        = 3
	maxFeedBytes        = 4 << 20
	searchTimeout       = 15 * time.Second
	resultTTL           = 30 * time.Minute
	maxCachedResults    = 2000
	defaultMinSeeders   = 1
	// The feed cache stays shorter than resultTTL so grabbed feed results are still resolvable.
	feedRefresh    = 10 * time.Minute
	feedBackoff    = 15 * time.Minute
	feedBackoffMax = 6 * time.Hour
)

type cachedFeed struct {
	at      time.Time
	results []SearchResult
}

type storedSource struct {
	workerID   int
	defPrivate bool
	defConfig  string
	defCookies string
	source     Source
	apiKey     string
	failures   int
}

type cachedResult struct {
	sourceID string
	url      string
	// magnet keeps the feed's original link with its trackers; it is never serialized to clients.
	magnet  string
	private bool
	title   string
	expires time.Time
}

type resultCache struct {
	mu      sync.Mutex
	entries map[string]cachedResult
}

func newResultCache() *resultCache {
	return &resultCache{entries: make(map[string]cachedResult)}
}

// boundedHTTPClient caps source fetches: a finite timeout, limited redirects and no key forwarding.
func boundedHTTPClient() *http.Client {
	return &http.Client{
		Timeout: searchTimeout,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("torrents: too many redirects")
			}
			if request.URL.Scheme == "magnet" {
				return http.ErrUseLastResponse
			}
			if request.URL.Scheme != "http" && request.URL.Scheme != "https" {
				return errors.New("torrents: the redirect target is not HTTP(S)")
			}
			if len(via) > 0 && !sameOrigin(via[0].URL, request.URL) {
				if query := request.URL.Query(); query.Has("apikey") {
					query.Del("apikey")
					request.URL.RawQuery = query.Encode()
				}
			}
			return nil
		},
	}
}

// sameOrigin matches an indexer endpoint and its scheme upgrades, so credentials never leave the host.
func sameOrigin(source, target *url.URL) bool {
	if source == nil || target == nil || !strings.EqualFold(source.Hostname(), target.Hostname()) {
		return false
	}
	upgrade := strings.EqualFold(source.Scheme, "http") && strings.EqualFold(target.Scheme, "https")
	if !strings.EqualFold(source.Scheme, target.Scheme) && !upgrade {
		return false
	}
	return explicitPort(source) == explicitPort(target)
}

func explicitPort(target *url.URL) string {
	port := target.Port()
	if (strings.EqualFold(target.Scheme, "https") && port == "443") || (strings.EqualFold(target.Scheme, "http") && port == "80") {
		return ""
	}
	return port
}

func (c *resultCache) put(id string, entry cachedResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCachedResults {
		now := time.Now()
		for key, value := range c.entries {
			if now.After(value.expires) {
				delete(c.entries, key)
			}
		}
	}
	c.entries[id] = entry
}

func (c *resultCache) get(id string) (cachedResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	if !ok || time.Now().After(entry.expires) {
		return cachedResult{}, false
	}
	return entry, true
}

func validateSourceURL(raw string) (string, error) {
	raw = strings.TrimSpace(strings.TrimRight(raw, "/"))
	if raw == "" || len(raw) > maxSourceURLBytes {
		return "", invalidSource("the Torznab URL is not a valid absolute HTTP(S) URL")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return "", invalidSource("the Torznab URL is not a valid absolute HTTP(S) URL")
	}
	return parsed.String(), nil
}

func invalidSource(message string) error {
	return invalid(message)
}

func validateSourceInput(input SourceInput, managed bool) error {
	name := strings.TrimSpace(input.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return invalidSource("the source name must be between 1 and 100 characters")
	}
	if _, err := validateSourceURL(input.URL); !managed && err != nil {
		return err
	}
	if len(input.APIKey) > maxAPIKeyBytes {
		return invalidSource("the API key is too long")
	}
	if len(input.Categories) > maxCategories {
		return invalidSource("at most 20 categories are supported")
	}
	for _, category := range input.Categories {
		if category < 1 || category > 1_000_000 {
			return invalidSource("the categories are out of range")
		}
	}
	if input.MinSeeders != nil && (*input.MinSeeders < 0 || *input.MinSeeders > 10_000) {
		return invalidSource("the minimum seeders must be between 0 and 10000")
	}
	return validLimits(input.SeedRatioLimit, input.SeedTimeLimitMinutes)
}

const sourceColumns = `id, name, url, api_key, categories, enabled, seed_ratio_limit, seed_time_limit_minutes,
	min_seeders, rss_checked_at, rss_retry_at, rss_failures, rss_error, definition_id, worker_id,
	definition_private, definition_config, definition_cookies`

func scanSource(row interface{ Scan(...any) error }) (storedSource, error) {
	var (
		stored     storedSource
		categories []byte
	)
	source := &stored.source
	err := row.Scan(&source.ID, &source.Name, &source.URL, &stored.apiKey, &categories, &source.Enabled,
		&source.SeedRatioLimit, &source.SeedTimeLimitMinutes, &source.MinSeeders, &source.RSSCheckedAt,
		&source.RSSRetryAt, &stored.failures, &source.RSSError, &source.DefinitionID, &stored.workerID,
		&stored.defPrivate, &stored.defConfig, &stored.defCookies)
	if err != nil {
		return storedSource{}, err
	}
	source.Managed = stored.defPrivate || stored.workerID > 0
	source.APIKeyConfigured = source.Managed || stored.apiKey != ""
	source.Categories = decodeCategories(categories)
	return stored, nil
}

func (s *Service) storedSources(ctx context.Context) ([]storedSource, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+sourceColumns+` FROM torrent_sources ORDER BY name, id`)
	if err != nil {
		return nil, storeError("list sources", err)
	}
	defer rows.Close()
	sources := make([]storedSource, 0)
	for rows.Next() {
		source, err := scanSource(rows)
		if err != nil {
			return nil, storeError("list sources", err)
		}
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, storeError("list sources", err)
	}
	return sources, nil
}

func (s *Service) ListSources(ctx context.Context) ([]Source, error) {
	stored, err := s.storedSources(ctx)
	if err != nil {
		return nil, err
	}
	sources := make([]Source, 0, len(stored))
	for _, source := range stored {
		sources = append(sources, source.source)
	}
	return sources, nil
}

// loadSourceLimits refreshes the per-source seed overrides that running jobs resolve against.
func (s *Service) loadSourceLimits(ctx context.Context) error {
	sources, err := s.storedSources(ctx)
	if err != nil {
		return err
	}
	limits := make(map[string]seedLimits, len(sources))
	for _, source := range sources {
		limits[source.source.ID] = seedLimits{ratio: source.source.SeedRatioLimit, minutes: source.source.SeedTimeLimitMinutes}
	}
	s.configMu.Lock()
	s.sourceLimits = limits
	s.configMu.Unlock()
	s.feedMu.Lock()
	s.feed = cachedFeed{}
	s.feedMu.Unlock()
	return nil
}

// decodeCategories also reads rows saved as JSON null, which older imports stored for "no categories".
func decodeCategories(raw []byte) []int {
	var categories []int
	if json.Unmarshal(raw, &categories) != nil || categories == nil {
		return []int{}
	}
	return categories
}

func (s *Service) sourceByID(ctx context.Context, id string) (storedSource, error) {
	source, err := scanSource(s.pool.QueryRow(ctx, `SELECT `+sourceColumns+` FROM torrent_sources WHERE id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return storedSource{}, ErrNotFound
	}
	if err != nil {
		return storedSource{}, storeError("load source", err)
	}
	return source, nil
}

func (s *Service) CreateSource(ctx context.Context, input SourceInput) (Source, error) {
	if input.MinSeeders == nil {
		input.MinSeeders = new(defaultMinSeeders)
	}
	return s.saveSource(ctx, false, `INSERT INTO torrent_sources (id, name, url, api_key, categories, enabled,
		seed_ratio_limit, seed_time_limit_minutes, min_seeders, definition_id) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)
		ON CONFLICT (definition_id) WHERE definition_id <> '' DO UPDATE SET definition_id = EXCLUDED.definition_id
		RETURNING `+sourceColumns, rand.Text(), input)
}

func (s *Service) UpdateSource(ctx context.Context, id string, input SourceInput) (Source, error) {
	current, err := s.sourceByID(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if input.DefinitionID != "" && input.DefinitionID != current.source.DefinitionID {
		return Source{}, invalid("the source type cannot be changed")
	}
	input.DefinitionID = current.source.DefinitionID
	if strings.TrimSpace(input.APIKey) == "" {
		input.APIKey = current.apiKey
	}
	if input.MinSeeders == nil {
		input.MinSeeders = &current.source.MinSeeders
	}
	return s.saveSource(ctx, current.source.Managed, `UPDATE torrent_sources SET name = ?2, url = ?3, api_key = ?4, categories = ?5,
		enabled = ?6, seed_ratio_limit = ?7, seed_time_limit_minutes = ?8, min_seeders = ?9, definition_id = ?10, updated_at = `+db.Now+`
		WHERE id = ?1 RETURNING `+sourceColumns, id, input)
}

func (s *Service) saveSource(ctx context.Context, managed bool, statement, id string, input SourceInput) (Source, error) {
	if managed {
		if input.URL != "" || input.APIKey != "" {
			return Source{}, invalid("use the private tracker form to change credentials")
		}
	} else if input.DefinitionID != "" {
		def, err := s.definitions.Get(ctx, input.DefinitionID)
		if errors.Is(err, os.ErrNotExist) {
			return Source{}, invalid("this public indexer is not in the catalog")
		}
		if err != nil {
			return Source{}, err
		}
		if def.IsPrivate() {
			return Source{}, invalid("use the private tracker form to connect this tracker")
		}
		base := strings.TrimRight(def.PrimaryLink(), "/")
		if input.APIKey != "" || (input.URL != "" && strings.TrimRight(input.URL, "/") != base) || len(input.Categories) > 0 {
			return Source{}, invalid("built-in public indexers use the catalog address and accept no key or Torznab categories")
		}
		input.URL = base
	}
	if err := validateSourceInput(input, managed); err != nil {
		return Source{}, err
	}
	sourceURL, _ := validateSourceURL(input.URL)
	if input.Categories == nil {
		input.Categories = []int{}
	}
	encoded, err := json.Marshal(input.Categories)
	if err != nil {
		return Source{}, ErrInvalid
	}
	saved, err := scanSource(s.pool.QueryRow(ctx, statement, id, strings.TrimSpace(input.Name), sourceURL,
		input.APIKey, string(encoded), input.Enabled, input.SeedRatioLimit, input.SeedTimeLimitMinutes, *input.MinSeeders, input.DefinitionID))
	if errors.Is(err, db.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, storeError("save source", err)
	}
	return saved.source, s.loadSourceLimits(ctx)
}

func (s *Service) DeleteSource(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM torrent_sources WHERE id = ?1`, id)
	if err != nil {
		return storeError("delete source", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.loadSourceLimits(ctx)
}

func (s *Service) TestSource(ctx context.Context, id string) (SourceTest, error) {
	source, err := s.sourceByID(ctx, id)
	if err != nil {
		return SourceTest{}, err
	}
	if source.source.DefinitionID != "" {
		return s.testDefinitionSource(ctx, source)
	}
	body, err := s.torznabRequest(ctx, source, url.Values{"t": {"caps"}})
	if err != nil {
		return SourceTest{Error: err.Error()}, nil
	}
	var caps torznabCaps
	if err := xml.Unmarshal(body, &caps); err != nil {
		return SourceTest{Error: "the source did not return Torznab capabilities"}, nil
	}
	return SourceTest{OK: true, Caps: caps.available()}, nil
}

// Search queries the enabled sources and shows every result, so people judge the seeders themselves.
func (s *Service) Search(ctx context.Context, query, sourceID string) (SearchResponse, error) {
	return s.search(ctx, query, sourceID, false)
}

// MediaSearch backs movie, TV and music acquisition and drops results below each source's minimum seeders.
func (s *Service) MediaSearch(ctx context.Context, query string) (SearchResponse, error) {
	return s.search(ctx, query, "", true)
}

func (s *Service) search(ctx context.Context, query, sourceID string, automatic bool) (SearchResponse, error) {
	query = strings.TrimSpace(query)
	if query == "" || utf8.RuneCountInString(query) > 200 {
		return SearchResponse{}, ErrInvalid
	}
	sources, err := s.enabledSources(ctx, sourceID)
	if err != nil {
		return SearchResponse{}, err
	}
	if automatic {
		sources = slices.DeleteFunc(sources, rateLimited)
	}
	return fanOut(sources, func(source storedSource) ([]SearchResult, error) {
		results, err := s.searchSource(ctx, source, query)
		if automatic {
			results = seeded(results, source.source.MinSeeders)
		}
		return results, err
	}), nil
}

// Feed returns recent releases from every enabled source for automatic grabs; each failing source backs off on its own.
func (s *Service) Feed(ctx context.Context) ([]SearchResult, error) {
	s.feedMu.Lock()
	defer s.feedMu.Unlock()
	if !s.feed.at.IsZero() && time.Since(s.feed.at) < feedRefresh {
		return s.feed.results, nil
	}
	sources, err := s.enabledSources(ctx, "")
	if err != nil {
		return nil, err
	}
	now := time.Now()
	due := make([]storedSource, 0, len(sources))
	for _, source := range sources {
		if source.source.RSSRetryAt == nil || !now.Before(*source.source.RSSRetryAt) {
			due = append(due, source)
		}
	}
	response := fanOut(due, func(source storedSource) ([]SearchResult, error) {
		results, err := s.searchSource(ctx, source, "")
		s.recordFeed(ctx, source, err)
		return seeded(results, source.source.MinSeeders), err
	})
	if len(response.Results) == 0 && len(response.Errors) > 0 {
		return nil, fmt.Errorf("torrent RSS failed: %s: %s", response.Errors[0].Source, response.Errors[0].Error)
	}
	s.feed = cachedFeed{at: now, results: response.Results}
	return response.Results, nil
}

// recordFeed keeps each source's RSS health and backoff in the database so restarts honour it.
func (s *Service) recordFeed(ctx context.Context, source storedSource, cause error) {
	var err error
	if cause == nil {
		_, err = s.pool.Exec(ctx, `UPDATE torrent_sources SET rss_checked_at = `+db.Now+`, rss_retry_at = NULL,
			rss_failures = 0, rss_error = '' WHERE id = ?1`, source.source.ID)
	} else {
		failures := source.failures + 1
		_, err = s.pool.Exec(ctx, `UPDATE torrent_sources SET rss_checked_at = `+db.Now+`,
			rss_retry_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '+' || ?2 || ' seconds'), rss_failures = ?3, rss_error = ?4 WHERE id = ?1`,
			source.source.ID, feedDelay(failures, cause).Seconds(), failures, cause.Error())
	}
	if err != nil {
		s.setEngineError(storeError("record source feed", err).Error())
	}
}

// feedDelay doubles from 15 minutes up to 6 hours, or longer when the source sent Retry-After.
func feedDelay(failures int, cause error) time.Duration {
	delay := min(feedBackoff<<min(max(failures-1, 0), 5), feedBackoffMax)
	var status statusError
	if errors.As(cause, &status) && status.retryAfter > delay {
		delay = min(status.retryAfter, 24*time.Hour)
	}
	return delay
}

// rateLimited reports a source that asked to slow down, so automatic searches wait for its backoff too.
func rateLimited(source storedSource) bool {
	return source.source.RSSRetryAt != nil && time.Now().Before(*source.source.RSSRetryAt) &&
		source.source.RSSError == errRateLimited.Error()
}

// seeded drops results below a minimum; results without a seeder count are kept.
func seeded(results []SearchResult, minimum int) []SearchResult {
	kept := make([]SearchResult, 0, len(results))
	for _, result := range results {
		if result.Seeders < 0 || result.Seeders >= minimum {
			kept = append(kept, result)
		}
	}
	return kept
}

func (s *Service) enabledSources(ctx context.Context, sourceID string) ([]storedSource, error) {
	sources, err := s.storedSources(ctx)
	if err != nil {
		return nil, err
	}
	selected := make([]storedSource, 0, len(sources))
	for _, source := range sources {
		if source.source.Enabled && (sourceID == "" || source.source.ID == sourceID) {
			selected = append(selected, source)
		}
	}
	if len(selected) == 0 {
		return nil, ErrNotConfigured
	}
	return selected, nil
}

// fanOut queries sources in parallel and reports each failure under the source's name.
func fanOut(sources []storedSource, query func(storedSource) ([]SearchResult, error)) SearchResponse {
	response := SearchResponse{Results: []SearchResult{}}
	var mu sync.Mutex
	var wait sync.WaitGroup
	for _, source := range sources {
		wait.Go(func() {
			results, err := query(source)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				response.Errors = append(response.Errors, SearchError{Source: source.source.Name, Error: err.Error()})
				return
			}
			response.Results = append(response.Results, results...)
		})
	}
	wait.Wait()
	return response
}

func (s *Service) searchSource(ctx context.Context, source storedSource, query string) ([]SearchResult, error) {
	started := time.Now()
	if source.source.DefinitionID != "" {
		results, err := s.definitionSearch(ctx, source, query)
		operations.ReportProvider("torrent", source.source.Name, err)
		if err != nil {
			logger.Warn("torrent source search failed", "source", source.source.Name, "definition", source.source.DefinitionID, "duration_ms", time.Since(started).Milliseconds(), "error", err)
		} else {
			logger.Debug("torrent source search finished", "source", source.source.Name, "results", len(results), "duration_ms", time.Since(started).Milliseconds())
		}
		return results, err
	}
	items, err := s.torznabItems(ctx, source, query)
	operations.ReportProvider("torrent", source.source.Name, err)
	if err != nil {
		logger.Warn("torznab search failed", "source", source.source.Name, "duration_ms", time.Since(started).Milliseconds(), "error", err)
		return nil, err
	}
	results := make([]SearchResult, 0, len(items))
	for _, item := range items {
		if len(results) >= maxResultsPerSource {
			break
		}
		result, err := s.resultFromItem(source, item)
		if err != nil {
			continue
		}
		results = append(results, result)
	}
	logger.Debug("torznab search finished", "source", source.source.Name, "results", len(results), "duration_ms", time.Since(started).Milliseconds())
	return results, nil
}

func (s *Service) torznabItems(ctx context.Context, source storedSource, query string) ([]torznabItem, error) {
	params := url.Values{"t": {"search"}, "limit": {"100"}}
	// An empty query asks the indexer for its recent releases, which is how Torznab serves RSS.
	if query != "" {
		params.Set("q", query)
	}
	if len(source.source.Categories) > 0 {
		ids := make([]string, 0, len(source.source.Categories))
		for _, category := range source.source.Categories {
			ids = append(ids, strconv.Itoa(category))
		}
		params.Set("cat", strings.Join(ids, ","))
	}
	body, err := s.torznabRequest(ctx, source, params)
	if err != nil {
		return nil, err
	}
	var feed torznabFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		if source.source.Managed {
			return nil, errors.New("the private tracker did not return a Torznab feed")
		}
		return nil, torznabError(body, source.apiKey)
	}
	return feed.Channel.Items, nil
}

func (s *Service) resultFromItem(source storedSource, item torznabItem) (SearchResult, error) {
	title := sanitizeDisplayName(item.Title)
	if title == "" {
		return SearchResult{}, errors.New("torrents: the result has no title")
	}
	guid := firstNonEmpty(item.GUID, item.Enclosure.URL, item.Link)
	if guid == "" {
		guid = title
	}
	magnet := item.magnetURL()
	if magnet == "" {
		// A hash-only magnet lets DHT-capable clients use infohash-only results.
		magnet = magnetFromInfoHash(item.hash(), title)
	}
	link := strings.TrimSpace(firstNonEmpty(item.Enclosure.URL, item.Link))
	if strings.HasPrefix(strings.ToLower(link), "magnet:") {
		link = ""
	}
	if link == "" && magnet == "" {
		return SearchResult{}, errors.New("torrents: the result has no download link")
	}
	sum := sha256.Sum256([]byte(source.source.ID + "\x00" + guid))
	id := hex.EncodeToString(sum[:])[:20]
	s.results.put(id, cachedResult{
		// Trackers and passkeys stay in this server-side cache and are used when the result is added.
		sourceID: source.source.ID, url: link, magnet: magnet, private: source.source.Managed || item.privateHint(), title: title,
		expires: time.Now().Add(resultTTL),
	})
	size := item.size()
	published := item.published()
	seeders, leechers := item.counts()
	result := SearchResult{
		ID: id, SourceID: source.source.ID, Source: source.source.Name, Title: title,
		Size: size, Seeders: seeders, Leechers: leechers, Published: published,
		Category: sanitizeDisplayName(item.category()),
	}
	if !source.source.Managed && !item.privateHint() {
		// Public results expose a tracker-free magnet; private trackers stay out of the browser JSON.
		result.Magnet = magnetFromInfoHash(item.hash(), title)
	}
	return result, nil
}

// AddFromResult downloads a searched result through the source, keeping indexer credentials server-side.
func (s *Service) AddFromResult(ctx context.Context, sourceID, resultID, title string) (Job, error) {
	source, err := s.sourceByID(ctx, sourceID)
	if err != nil {
		return Job{}, err
	}
	entry, ok := s.results.get(resultID)
	if !ok || entry.sourceID != sourceID {
		return Job{}, invalid("the search result expired; search again")
	}
	input := AddInput{Source: sourceTorznab, SourceID: sourceID, ReleaseID: resultID, Private: entry.private, Title: firstNonEmpty(title, entry.title)}
	if entry.url == "" {
		input.Magnet = entry.magnet
	} else if source.source.DefinitionID != "" {
		body, magnet, err := s.resolveDefinitionDownload(ctx, source, entry.url)
		if err != nil {
			if errors.Is(err, cardigann.ErrReleaseUnavailable) {
				return Job{}, releaseUnavailableError{err: err}
			}
			return Job{}, err
		}
		if magnet != "" {
			input.Magnet = magnet
		} else {
			input.Torrent = body
		}
	} else {
		body, err := s.fetch(ctx, source, entry.url)
		if err != nil {
			var status statusError
			if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusGone) {
				return Job{}, releaseUnavailableError{err: err}
			}
			return Job{}, err
		}
		if len(body) <= maxMagnetBytes && strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(body))), "magnet:") {
			input.Magnet = strings.TrimSpace(string(body))
		} else {
			input.Torrent = body
		}
	}
	return s.Add(ctx, input)
}

func (s *Service) torznabRequest(ctx context.Context, source storedSource, params url.Values) ([]byte, error) {
	body, err := s.fetch(ctx, source, source.source.URL+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, errors.New("the source returned an empty response")
	}
	return body, nil
}

func (s *Service) fetch(ctx context.Context, source storedSource, rawURL string) ([]byte, error) {
	sourceURL, err := url.Parse(source.source.URL)
	if err != nil {
		return nil, errors.New("the indexer URL is invalid")
	}
	parsed, err := sourceURL.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("the source URL is not a valid HTTP(S) URL")
	}
	// Download links may point at a CDN; the indexer key stays on the indexer host.
	if source.apiKey != "" && sameOrigin(sourceURL, parsed) {
		query := parsed.Query()
		if query.Get("apikey") == "" {
			query.Set("apikey", source.apiKey)
			parsed.RawQuery = query.Encode()
		}
	}
	requestCtx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, errors.New("the source request could not be created")
	}
	request.Header.Set("Accept", "application/json, application/xml, text/xml, */*")
	request.Header.Set("User-Agent", "Constellarr")
	response, err := s.httpClient.Do(request)
	if err != nil {
		return nil, redactError(errors.New("the source could not be reached"), source.apiKey)
	}
	defer response.Body.Close()
	// Indexers may answer a download link with a tracker-bearing magnet redirect.
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		location := response.Header.Get("Location")
		if _, err := parseMagnet(location); err == nil {
			return []byte(location), nil
		}
	}
	if response.StatusCode != http.StatusOK {
		return nil, statusError{code: response.StatusCode, retryAfter: retryAfter(response.Header.Get("Retry-After"))}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxFeedBytes+1))
	if err != nil {
		return nil, redactError(errors.New("the source response could not be read"), source.apiKey)
	}
	if len(body) > maxFeedBytes {
		return nil, errors.New("the source response is too large")
	}
	return body, nil
}

type releaseUnavailableError struct{ err error }

func (e releaseUnavailableError) Error() string        { return e.err.Error() }
func (e releaseUnavailableError) Unwrap() error        { return e.err }
func (e releaseUnavailableError) Is(target error) bool { return target == ErrReleaseUnavailable }

// statusError reports an unexpected HTTP status and the wait a rate-limited source asked for.
type statusError struct {
	code       int
	retryAfter time.Duration
}

var errRateLimited = errors.New("the source is rate limiting requests (HTTP 429)")

func (e statusError) Error() string {
	if e.code == http.StatusTooManyRequests {
		return errRateLimited.Error()
	}
	return fmt.Sprintf("the source returned HTTP %d", e.code)
}

// torznabError explains a response that is not a feed, such as the error element indexers send with HTTP 200.
func torznabError(body []byte, apiKey string) error {
	var reported struct {
		XMLName     xml.Name `xml:"error"`
		Description string   `xml:"description,attr"`
	}
	if xml.Unmarshal(body, &reported) != nil || strings.TrimSpace(reported.Description) == "" {
		return errors.New("the source did not return a Torznab feed")
	}
	return redactError(errors.New("the source reported: "+sanitizeDisplayName(reported.Description)), apiKey)
}

func retryAfter(header string) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(header); err == nil {
		return time.Until(at)
	}
	return 0
}

// redactError makes sure a configured API key never reaches clients or logs.
func redactError(err error, secrets ...string) error {
	message := err.Error()
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	return errors.New(message)
}
