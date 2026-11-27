package downloads

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

const (
	// releasePrefix marks release IDs that name their indexer: nzb_<indexer ID>_<indexer release ID>; see legacySource.
	releasePrefix  = "nzb_"
	movieCategory  = 2000
	tvCategory     = 5000
	maxFailureWait = time.Hour
	limitWait      = time.Hour
	maxLimitWait   = 24 * time.Hour
)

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
	if h == nil {
		return IndexerStatus{State: "healthy"}
	}
	status := IndexerStatus{State: "failing", Error: h.err}
	if time.Now().Before(h.until) {
		status.Until = h.until
		if h.limited {
			status.State = "rate-limited"
		}
	}
	return status
}

// waiting explains why an indexer in backoff is skipped instead of asked again.
func (m *Manager) waiting(src source) error {
	status := m.IndexerStatus(src.ID)
	if status.Until.IsZero() {
		return nil
	}
	reason := "failing (" + status.Error + ")"
	if status.State == "rate-limited" {
		reason = "rate limited"
	}
	return fmt.Errorf("%s: %s, next try at %s", src.Name, reason, status.Until.Format(time.RFC3339))
}

// record clears an indexer's backoff on success, honours its Retry-After on a request limit, and doubles the wait on other
// indexer failures; cancellations and rejected input say nothing about the indexer.
func (m *Manager) record(id string, err error) {
	var indexErr *indexer.Error
	if err != nil && !errors.As(err, &indexErr) {
		return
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
	h.err = err.Error()
	h.limited = indexErr.RateLimited()
	wait := min(time.Minute<<min(h.failures-1, 6), maxFailureWait)
	if h.limited {
		wait = limitWait
		if indexErr.RetryAfter > 0 {
			wait = min(indexErr.RetryAfter, maxLimitWait)
		}
	}
	h.until = time.Now().Add(wait)
}

// searchIndexers asks every enabled indexer that searches the category at once, then merges results in priority order,
// keeping the first copy of a release title. It fails only when no indexer answered.
func (m *Manager) searchIndexers(ctx context.Context, category int, call func(*indexer.Client) ([]indexer.Release, error)) ([]indexer.Release, error) {
	var sources []source
	for _, src := range m.enabledSources() {
		if src.client.Searches(category) {
			sources = append(sources, src)
		}
	}
	if len(sources) == 0 {
		return nil, ErrNotConfigured
	}
	results := make([][]indexer.Release, len(sources))
	failures := make([]error, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		if failures[i] = m.waiting(src); failures[i] != nil {
			continue
		}
		wg.Go(func() {
			items, err := call(src.client)
			m.record(src.ID, err)
			results[i] = items
			if err != nil {
				failures[i] = fmt.Errorf("%s: %w", src.Name, err)
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	merged := []indexer.Release{}
	seen := map[string]bool{}
	answered := false
	for i, items := range results {
		answered = answered || failures[i] == nil
		for _, release := range items {
			id := release.ID
			if sources[i].ID != defaultID {
				id = releasePrefix + sources[i].ID + "_" + release.ID
			}
			if key := strings.ToLower(release.Title); !seen[key] && len(id) <= maxReleaseIDBytes {
				seen[key] = true
				release.ID, release.Protocol, release.Source = id, "usenet", sources[i].Name
				merged = append(merged, release)
			}
		}
	}
	if !answered {
		return nil, fmt.Errorf("downloads: no indexer answered: %w", errors.Join(failures...))
	}
	return merged, nil
}

// legacySource is the indexer carried over from single-indexer settings, or else the primary one. Its release IDs stay
// unprefixed so blocklists and grabs saved before multiple indexers, and music's own searches, still resolve to it.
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
	if err := m.waiting(src); err != nil {
		return nil, fmt.Errorf("downloads: fetch NZB: %w", err)
	}
	nzb, err := src.client.NZB(ctx, guid)
	// One missing release says nothing about the indexer, but a download limit applies to every grab.
	if indexErr := (*indexer.Error)(nil); errors.As(err, &indexErr) && indexErr.RateLimited() {
		m.record(src.ID, err)
	}
	if err != nil {
		return nil, fmt.Errorf("downloads: fetch NZB from %s: %w", src.Name, err)
	}
	return nzb, nil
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
			m.record(src.ID, err)
			if err != nil {
				failures[i] = fmt.Errorf("%s: %w", src.Name, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(failures...)
}

// TestIndexer checks submitted values, using the saved key of the same ID when the key is left blank.
func (m *Manager) TestIndexer(ctx context.Context, item Indexer) error {
	if strings.TrimSpace(item.APIKey) == "" {
		item.APIKey = findByID(m.Config().Indexers, item.ID, func(saved Indexer) string { return saved.ID }).APIKey
	}
	if item.APIKey == "" {
		return InvalidSettingError("enter the indexer's API key")
	}
	client, err := indexer.New(strings.TrimSpace(item.URL), strings.TrimSpace(item.APIKey), item.Categories...)
	if err != nil {
		return InvalidSettingError(err.Error())
	}
	return client.Test(ctx)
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

// TestServer logs in with submitted values, using the saved password of the same ID when it is left blank.
func (m *Manager) TestServer(ctx context.Context, server usenet.Server) error {
	if strings.TrimSpace(server.Password) == "" {
		server.Password = findByID(m.Config().Usenet.Servers, server.ID, func(saved usenet.Server) string { return saved.ID }).Password
	}
	host, err := usenet.ValidateHost(server.Host)
	if err != nil {
		return InvalidSettingError(usenetMessage(err))
	}
	server.Host, server.Username = host, strings.TrimSpace(server.Username)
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
