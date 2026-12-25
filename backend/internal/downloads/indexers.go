package downloads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

const (
	// releasePrefix marks release IDs that name their indexer: nzb_<indexer ID>_<indexer release ID>; see legacySource.
	releasePrefix  = "nzb_"
	movieCategory  = 2000
	tvCategory     = 5000
	musicCategory  = 3000
	maxFailureWait = time.Hour
	limitWait      = time.Hour
	maxLimitWait   = 24 * time.Hour
)

var indexerLog = applog.New("indexer")

type source struct {
	Indexer
	client *indexer.Client
}

// IndexerStatus is healthy, rate-limited until a time, or failing with the last error and the next retry.
type IndexerStatus struct {
	State string    `json:"state"`
	Until time.Time `json:"until,omitzero"`
	Error string    `json:"error,omitempty"`
}

type health struct {
	failures int
	limited  bool
	until    time.Time
	err      string
}

func buildSources(indexers []Indexer) ([]source, error) {
	var sources []source
	for _, item := range indexers {
		if !item.Enabled || item.APIKey == "" {
			continue
		}
		client, err := indexer.New(item.URL, item.APIKey, item.Categories...)
		if err != nil {
			return nil, fmt.Errorf("downloads: %s: %w", item.Name, err)
		}
		sources = append(sources, source{item, client})
	}
	return sources, nil
}

func (m *Manager) enabledSources() []source {
	m.configMu.RLock()
	defer m.configMu.RUnlock()
	return m.sources
}

func (m *Manager) IndexerStatus(id string) IndexerStatus {
	m.healthMu.Lock()
	defer m.healthMu.Unlock()
	h := m.health[id]
	switch {
	case h == nil || (h.limited && !time.Now().Before(h.until)):
		return IndexerStatus{State: "healthy"}
	case h.limited:
		return IndexerStatus{State: "rate-limited", Until: h.until, Error: h.err}
	case time.Now().Before(h.until):
		return IndexerStatus{State: "failing", Until: h.until, Error: h.err}
	}
	return IndexerStatus{State: "failing", Error: h.err}
}

// IndexerFailure says why one indexer gave a search no results or only part of them; Until is set while it is skipped.
type IndexerFailure struct {
	Indexer string    `json:"indexer"`
	Reason  string    `json:"error"`
	Until   time.Time `json:"until,omitzero"`
}

// Error gives the wait rather than a clock time, which only the viewer can put in their own time zone.
func (f IndexerFailure) Error() string {
	wait := time.Until(f.Until)
	switch {
	case f.Until.IsZero():
		return f.Indexer + ": " + f.Reason
	case wait >= 2*time.Hour:
		return fmt.Sprintf("%s: %s, skipped for another %d h", f.Indexer, f.Reason, int(wait.Round(time.Hour).Hours()))
	default:
		return fmt.Sprintf("%s: %s, skipped for another %d min", f.Indexer, f.Reason, max(int(math.Ceil(wait.Minutes())), 1))
	}
}

// reason drops the "indexer <call>:" prefix, which names an internal request rather than anything a person can act on.
func reason(err error) string {
	if indexErr, ok := errors.AsType[*indexer.Error](err); ok {
		return indexErr.Reason()
	}
	return err.Error()
}

type failureLog struct {
	mu       sync.Mutex
	failures []IndexerFailure
	// asked maps each enabled indexer's name to whether any search in the request asked it.
	asked map[string]bool
	// response is the HTTP response a search-and-grab extends its write deadline on.
	response *http.ResponseController
}

type failureLogKey struct{}

// TrackIndexerFailures returns a context whose searches log the indexers that failed or were skipped, and a reader of that log.
func TrackIndexerFailures(ctx context.Context) (context.Context, func() []IndexerFailure) {
	log := &failureLog{asked: map[string]bool{}}
	return context.WithValue(ctx, failureLogKey{}, log), func() []IndexerFailure {
		failures, _ := log.read()
		return failures
	}
}

// read gives the failures and the enabled indexers no search asked, whose earlier failures this request says nothing about.
func (log *failureLog) read() ([]IndexerFailure, []string) {
	log.mu.Lock()
	defer log.mu.Unlock()
	notAsked := []string{}
	for name, asked := range log.asked {
		if !asked {
			notAsked = append(notAsked, name)
		}
	}
	slices.Sort(notAsked)
	return slices.Clone(log.failures), notAsked
}

func logFailures(ctx context.Context, category int, enabled []source, failures []error) {
	log, _ := ctx.Value(failureLogKey{}).(*failureLog)
	if log == nil {
		return
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	for _, src := range enabled {
		log.asked[src.Name] = log.asked[src.Name] || src.client.Searches(category)
	}
	for _, err := range failures {
		if failure, ok := err.(IndexerFailure); ok && !slices.Contains(log.failures, failure) {
			log.failures = append(log.failures, failure)
		}
	}
}

// skipped explains why an indexer in backoff is not asked; grabs pass limitsOnly because one failed search says little about a download.
func (m *Manager) skipped(src source, limitsOnly bool) error {
	status := m.IndexerStatus(src.ID)
	if status.Until.IsZero() || (limitsOnly && status.State != "rate-limited") {
		return nil
	}
	reason := "rate limited"
	if status.State != "rate-limited" {
		reason = status.Error
	}
	return IndexerFailure{Indexer: src.Name, Reason: reason, Until: status.Until}
}

// resetHealth forgets the backoff of indexers whose address, key, or categories changed, or that were removed or re-enabled.
func (m *Manager) resetHealth(before, after []Indexer) {
	m.healthMu.Lock()
	defer m.healthMu.Unlock()
	for id := range m.health {
		old := findByID(before, id, func(item Indexer) string { return item.ID })
		updated := findByID(after, id, func(item Indexer) string { return item.ID })
		if updated.ID == "" || updated.URL != old.URL || updated.APIKey != old.APIKey || !slices.Equal(updated.Categories, old.Categories) || (updated.Enabled && !old.Enabled) {
			delete(m.health, id)
		}
	}
}

// record clears an indexer's backoff on success and backs off on its failures, and tells System Health; other errors say nothing about the indexer.
func (m *Manager) record(id, name string, err error) {
	var indexErr *indexer.Error
	if err != nil && !errors.As(err, &indexErr) {
		return
	}
	if err != nil {
		operations.ReportProvider("indexer", name, fmt.Errorf("%s: %s", name, reason(err)))
	} else {
		operations.ReportProvider("indexer", name, nil)
	}
	m.healthMu.Lock()
	defer m.healthMu.Unlock()
	if err == nil {
		delete(m.health, id)
		return
	}
	h := m.health[id]
	if h == nil {
		h = &health{}
		m.health[id] = h
	}
	h.failures++
	h.err = reason(err)
	h.limited = indexErr.RateLimited()
	// Request limits wait for Retry-After or an hour; other failures double the wait.
	wait := min(time.Minute<<min(h.failures-1, 6), maxFailureWait)
	if h.limited {
		wait = limitWait
		if indexErr.RetryAfter > 0 {
			wait = min(indexErr.RetryAfter, maxLimitWait)
		}
	}
	h.until = time.Now().Add(wait)
}

// searchIndexers asks every enabled indexer for the category at once and merges results in priority order, one per title.
func (m *Manager) searchIndexers(ctx context.Context, category int, call func(*indexer.Client) ([]indexer.Release, error)) ([]indexer.Release, error) {
	var sources []source
	enabled := m.enabledSources()
	for _, src := range enabled {
		if src.client.Searches(category) {
			sources = append(sources, src)
		}
	}
	if len(sources) == 0 {
		logFailures(ctx, category, enabled, nil)
		return nil, ErrNotConfigured
	}
	results := make([][]indexer.Release, len(sources))
	failures := make([]error, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		if failures[i] = m.skipped(src, false); failures[i] != nil {
			continue
		}
		wg.Go(func() {
			started := time.Now()
			items, err := call(src.client)
			m.record(src.ID, src.Name, err)
			results[i] = items
			if err != nil {
				indexerLog.Warn("indexer search failed", "indexer", src.Name, "category", category, "duration_ms", time.Since(started).Milliseconds(), "error", err)
				failures[i] = IndexerFailure{Indexer: src.Name, Reason: reason(err)}
			} else {
				indexerLog.Debug("indexer search finished", "indexer", src.Name, "category", category, "results", len(items), "duration_ms", time.Since(started).Milliseconds())
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	logFailures(ctx, category, enabled, failures)
	merged := []indexer.Release{}
	var titles []string
	seen := map[string]bool{}
	answered := false
	for i, items := range results {
		answered = answered || failures[i] == nil || len(items) > 0
		for _, release := range items {
			id := release.ID
			// A bare ID that reads as a torrent or another indexer's release is namespaced so Add routes and resolves it.
			if sources[i].ID != defaultID || strings.HasPrefix(id, TorrentPrefix) || strings.HasPrefix(id, releasePrefix) {
				id = releasePrefix + sources[i].ID + "_" + release.ID
			}
			if key := strings.ToLower(release.Title); !seen[key] && len(id) <= maxReleaseIDBytes {
				seen[key] = true
				titles = append(titles, key)
				release.ID, release.Protocol, release.Source = id, "usenet", sources[i].Name
				merged = append(merged, release)
			}
		}
	}
	if !answered {
		return nil, fmt.Errorf("downloads: no indexer answered: %w", errors.Join(failures...))
	}
	known, err := m.downloadedReleases(ctx, titles)
	if err != nil {
		return nil, err
	}
	for i, title := range titles {
		if id, ok := known[title]; ok {
			merged[i].ID = id
		}
	}
	return merged, nil
}

// downloadedReleases maps lower-cased titles to their first download's ID, so blocklists and duplicate checks span indexers.
func (m *Manager) downloadedReleases(ctx context.Context, titles []string) (map[string]string, error) {
	encoded, err := json.Marshal(titles)
	if err != nil {
		return nil, dbError("match downloaded releases", err)
	}
	// Unicode lowercasing preserves the character count, so SQLite can narrow candidates with a portable index.
	rows, err := m.pool.Query(ctx, `WITH wanted(title) AS (SELECT value FROM json_each(?1))
		SELECT unicode_lower(title), release_id FROM downloads
		WHERE protocol = 'usenet' AND length(title) IN (SELECT length(title) FROM wanted)
		  AND unicode_lower(title) IN (SELECT title FROM wanted)
		ORDER BY created_at, id`, string(encoded))
	if err != nil {
		return nil, dbError("match downloaded releases", err)
	}
	defer rows.Close()
	known := map[string]string{}
	for rows.Next() {
		var title, id string
		if err := rows.Scan(&title, &id); err != nil {
			return nil, dbError("match downloaded releases", err)
		}
		if _, exists := known[title]; !exists {
			known[title] = id
		}
	}
	if err := rows.Err(); err != nil {
		return nil, dbError("match downloaded releases", err)
	}
	return known, nil
}

// legacySource is the migrated single indexer, or else the primary one; its unprefixed IDs keep music grabs resolving.
func legacySource(sources []source) (source, bool) {
	if i := slices.IndexFunc(sources, func(src source) bool { return src.ID == defaultID }); i >= 0 {
		return sources[i], true
	}
	if len(sources) > 0 {
		return sources[0], true
	}
	return source{}, false
}

// releaseSource finds the indexer that listed a release and the ID that indexer knows it by.
func (m *Manager) releaseSource(releaseID string) (source, string, error) {
	sources := m.enabledSources()
	if rest, prefixed := strings.CutPrefix(releaseID, releasePrefix); prefixed {
		id, guid, _ := strings.Cut(rest, "_")
		if i := slices.IndexFunc(sources, func(src source) bool { return src.ID == id }); i >= 0 {
			return sources[i], guid, nil
		}
		return source{}, "", fmt.Errorf("%w: the indexer that listed this release is no longer enabled", ErrNotConfigured)
	}
	if src, ok := legacySource(sources); ok {
		return src, releaseID, nil
	}
	return source{}, "", ErrNotConfigured
}

func (m *Manager) fetchNZB(ctx context.Context, releaseID string) ([]byte, error) {
	src, guid, err := m.releaseSource(releaseID)
	if err != nil {
		return nil, err
	}
	if len(guid) > maxGUIDBytes {
		return nil, ErrInvalid
	}
	if err := m.skipped(src, true); err != nil {
		return nil, fmt.Errorf("downloads: fetch NZB: %w", err)
	}
	nzb, err := src.client.NZB(ctx, guid)
	// One missing release says nothing about the indexer, but a download limit applies to every grab.
	if indexErr := (*indexer.Error)(nil); errors.As(err, &indexErr) && indexErr.RateLimited() {
		m.record(src.ID, src.Name, err)
	}
	if err != nil {
		return nil, fmt.Errorf("downloads: fetch NZB from %s: %w", src.Name, err)
	}
	return nzb, nil
}

// ReleaseUnavailable reports a grab error tied to the release itself (404/410, Newznab 300, oversized NZB,
// missing torrent link, or a duplicate of an already-failed release) rather than rate limits, auth failures, or outages.
func ReleaseUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrReleaseUnavailable) || errors.Is(err, ErrPreviouslyFailed) {
		return true
	}
	var indexErr *indexer.Error
	if errors.As(err, &indexErr) {
		if indexErr.RateLimited() {
			return false
		}
		switch {
		case indexErr.Status == http.StatusNotFound || indexErr.Status == http.StatusGone:
			return true
		case indexErr.Code == 300:
			return true
		case indexErr.Op == "nzb" && indexErr.Kind == "response too large":
			return true
		}
	}
	return false
}

// TestIndexers checks every enabled indexer and updates their health.
func (m *Manager) TestIndexers(ctx context.Context) error {
	sources := m.enabledSources()
	if len(sources) == 0 {
		return ErrNotConfigured
	}
	failures := make([]error, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Go(func() {
			err := src.client.Test(ctx)
			m.record(src.ID, src.Name, err)
			if err != nil {
				failures[i] = fmt.Errorf("%s: %s", src.Name, reason(err))
			}
		})
	}
	wg.Wait()
	return errors.Join(failures...)
}

// TestIndexer checks submitted values; a blank key reuses the saved one for the same address, and a saved indexer's result updates its health.
func (m *Manager) TestIndexer(ctx context.Context, item Indexer) error {
	if IsMaskedPlaceholder(item.APIKey) {
		return InvalidSettingError("enter the real API key, not a masked placeholder")
	}
	saved := findByID(m.Config().Indexers, item.ID, func(saved Indexer) string { return saved.ID })
	item.URL = strings.TrimSpace(item.URL)
	key, err := savedKey(item, saved)
	if err != nil {
		return err
	}
	if key == "" {
		return InvalidSettingError("enter the indexer's API key")
	}
	client, err := indexer.New(item.URL, key, item.Categories...)
	if err != nil {
		return InvalidSettingError(err.Error())
	}
	err = client.Test(ctx)
	if saved.ID != "" && saved.URL == item.URL && saved.APIKey == key {
		m.record(saved.ID, saved.Name, err)
	}
	if err != nil {
		return errors.New(reason(err))
	}
	return nil
}

// TestServers logs in to every enabled news server.
func (m *Manager) TestServers(ctx context.Context) error {
	var servers []usenet.Server
	for _, server := range m.Config().Usenet.Servers {
		if server.Enabled {
			servers = append(servers, server)
		}
	}
	if len(servers) == 0 {
		return ErrNotConfigured
	}
	failures := make([]error, len(servers))
	var wg sync.WaitGroup
	for i, server := range servers {
		wg.Go(func() { failures[i] = usenet.Test(ctx, server) })
	}
	wg.Wait()
	return errors.Join(failures...)
}

// TestServer logs in with submitted values; a blank password reuses the saved one only for the same server and account.
func (m *Manager) TestServer(ctx context.Context, server usenet.Server) error {
	if IsMaskedPlaceholder(server.Password) {
		return InvalidSettingError("enter the real password, not a masked placeholder")
	}
	host, err := usenet.ValidateHost(server.Host)
	if err != nil {
		return InvalidSettingError(usenetMessage(err))
	}
	server.Host, server.Username = host, strings.TrimSpace(server.Username)
	saved := findByID(m.Config().Usenet.Servers, server.ID, func(saved usenet.Server) string { return saved.ID })
	if server.Password, err = savedPassword(server, saved); err != nil {
		return err
	}
	return usenet.Test(ctx, server)
}

func usenetConfigured(cfg Config) bool {
	for _, server := range cfg.Usenet.Servers {
		if server.Enabled {
			return true
		}
	}
	return false
}
