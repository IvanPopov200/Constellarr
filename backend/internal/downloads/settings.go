package downloads

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

const (
	maxURLBytes        = 2048
	maxCredentialBytes = 512
	maxNameRunes       = 100
	maxIndexers        = 20
	maxServers         = 16
	maxCategories      = 20
)

type InvalidSettingError string

func (e InvalidSettingError) Error() string { return string(e) }

func (e InvalidSettingError) Is(target error) bool { return target == ErrInvalid }

// SettingsUpdate replaces both source lists in priority order; a blank secret keeps the saved one of the same ID.
type SettingsUpdate struct {
	Indexers []Indexer
	Servers  []usenet.Server
	// Revision, when given, must still be the saved one, so a stale tab cannot drop entries saved elsewhere.
	Revision *string
}

// Attach the runtime limiter only to snapshots so it cannot be persisted as a setting.
func (m *Manager) Config() Config {
	m.configMu.RLock()
	cfg := m.cfg
	legacy, _ := legacySource(m.sources)
	m.configMu.RUnlock()
	cfg.Indexers = slices.Clone(cfg.Indexers)
	cfg.Usenet.Servers = slices.Clone(cfg.Usenet.Servers)
	cfg.IndexerURL, cfg.APIKey = legacy.URL, legacy.APIKey
	if m.policy != nil {
		cfg.Usenet.Limiter = m.policy.Limiter()
	}
	return cfg
}

func (m *Manager) UpdateSettings(ctx context.Context, update SettingsUpdate) error {
	return m.editSettings(ctx, func(current Config) SettingsUpdate { return update })
}

// IsMaskedPlaceholder reports values like "***", "********", or "**********" that upstream APIs substitute for secrets.
func IsMaskedPlaceholder(secret string) bool {
	trimmed := strings.TrimSpace(secret)
	return len(trimmed) >= 3 && strings.Trim(trimmed, "*") == ""
}

// AddIndexer saves an indexer, or only a non-blank key of the one with the same URL so repeated imports keep the user's edits.
func (m *Manager) AddIndexer(ctx context.Context, item Indexer) (added bool, err error) {
	err = m.editSettings(ctx, func(current Config) SettingsUpdate {
		same := func(saved Indexer) bool {
			return strings.EqualFold(strings.TrimRight(saved.URL, "/"), strings.TrimRight(strings.TrimSpace(item.URL), "/"))
		}
		update := SettingsUpdate{Indexers: slices.Clone(current.Indexers), Servers: slices.Clone(current.Usenet.Servers)}
		if i := slices.IndexFunc(update.Indexers, same); i >= 0 {
			hadReal := update.Indexers[i].APIKey != "" && !IsMaskedPlaceholder(update.Indexers[i].APIKey)
			if item.APIKey != "" {
				update.Indexers[i].APIKey = item.APIKey
				if !hadReal && item.Enabled {
					update.Indexers[i].Enabled = true
				}
			} else if !hadReal {
				update.Indexers[i].APIKey = ""
				update.Indexers[i].Enabled = false
			}
			added = false
		} else {
			item.ID, update.Indexers, added = "", append(update.Indexers, item), true
		}
		return update
	})
	return added, err
}

// AddServer saves a news server, or only a non-blank password of the one with the same host, port, and username.
func (m *Manager) AddServer(ctx context.Context, server usenet.Server) (added bool, err error) {
	err = m.editSettings(ctx, func(current Config) SettingsUpdate {
		same := func(saved usenet.Server) bool {
			return strings.EqualFold(saved.Host, strings.TrimSpace(server.Host)) && saved.Port == server.Port && saved.Username == strings.TrimSpace(server.Username)
		}
		update := SettingsUpdate{Indexers: slices.Clone(current.Indexers), Servers: slices.Clone(current.Usenet.Servers)}
		if i := slices.IndexFunc(update.Servers, same); i >= 0 {
			hadReal := update.Servers[i].Password != "" && !IsMaskedPlaceholder(update.Servers[i].Password)
			if server.Password != "" {
				update.Servers[i].Password = server.Password
				if !hadReal && server.Enabled {
					update.Servers[i].Enabled = true
				}
			} else if !hadReal {
				update.Servers[i].Password = ""
				update.Servers[i].Enabled = false
			}
			added = false
		} else {
			server.ID, update.Servers, added = "", append(update.Servers, server), true
		}
		return update
	})
	return added, err
}

// editSettings serializes load-merge-save across instances in one write transaction so blank secrets cannot roll back rotations.
func (m *Manager) editSettings(ctx context.Context, edit func(Config) SettingsUpdate) error {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return dbError("save settings", err)
	}
	defer tx.Rollback(ctx)
	current := m.Config()
	if err := loadSettings(ctx, tx, &current); err != nil {
		return err
	}
	update := edit(current)
	if update.Revision != nil && *update.Revision != current.Revision {
		return fmt.Errorf("%w: connections changed elsewhere, so nothing was saved. Load the latest settings, then make your change again", ErrConflict)
	}
	merged, err := mergeSettings(current, update)
	if err != nil {
		return err
	}
	sources, err := buildSources(merged.Indexers)
	if err != nil {
		return err
	}
	if merged.Revision, err = saveSettings(ctx, tx, merged); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("save settings", err)
	}
	m.configMu.Lock()
	m.cfg, m.sources = merged, sources
	m.configMu.Unlock()
	m.retryProvider()
	m.resetHealth(current.Indexers, merged.Indexers)
	return nil
}

// mergeSettings validates both lists and keeps saved secrets that the update leaves blank.
func mergeSettings(current Config, update SettingsUpdate) (Config, error) {
	if len(update.Indexers) > maxIndexers || len(update.Servers) > maxServers {
		return Config{}, InvalidSettingError(fmt.Sprintf("add at most %d indexers and %d news servers", maxIndexers, maxServers))
	}
	merged := Config{Directory: current.Directory, Indexers: []Indexer{}, Usenet: usenet.Config{Servers: []usenet.Server{}}}
	ids := map[string]bool{}
	var err error
	for _, item := range update.Indexers {
		saved := findByID(current.Indexers, item.ID, func(saved Indexer) string { return saved.ID })
		item.ID = sourceID(saved.ID, ids)
		item.URL = strings.TrimSpace(item.URL)
		item.Name = sourceName(item.Name, strings.TrimPrefix(hostOf(item.URL), "api."))
		if item.URL == "" || len(item.URL) > maxURLBytes {
			return Config{}, InvalidSettingError(item.Name + ": the URL is not a valid absolute HTTP(S) URL")
		}
		if _, err = indexer.New(item.URL, ""); err != nil {
			return Config{}, InvalidSettingError(item.Name + ": " + err.Error())
		}
		if IsMaskedPlaceholder(item.APIKey) {
			return Config{}, InvalidSettingError(item.Name + ": enter the real API key, not a masked placeholder")
		}
		if item.APIKey, err = savedKey(item, saved); err != nil {
			return Config{}, err
		}
		if item.APIKey != saved.APIKey && len(item.APIKey) > maxCredentialBytes {
			return Config{}, InvalidSettingError(item.Name + ": the API key is too long")
		}
		if item.Enabled && item.APIKey == "" {
			return Config{}, InvalidSettingError(item.Name + ": enter the indexer's API key")
		}
		if len(item.Categories) > maxCategories || slices.ContainsFunc(item.Categories, func(c int) bool { return c < 1000 || c > 99999 }) {
			return Config{}, InvalidSettingError(fmt.Sprintf("%s: use up to %d Newznab category numbers such as 2000 or 5040", item.Name, maxCategories))
		}
		item.Categories = append([]int{}, item.Categories...)
		merged.Indexers = append(merged.Indexers, item)
	}
	ids = map[string]bool{}
	for _, server := range update.Servers {
		saved := findByID(current.Usenet.Servers, server.ID, func(saved usenet.Server) string { return saved.ID })
		server.ID = sourceID(saved.ID, ids)
		host, err := usenet.ValidateHost(server.Host)
		if err != nil {
			return Config{}, InvalidSettingError(sourceName(server.Name, "news server") + ": " + usenetMessage(err))
		}
		server.Host, server.Name = host, sourceName(server.Name, host)
		if server.Username = strings.TrimSpace(server.Username); len(server.Username) > maxCredentialBytes {
			return Config{}, InvalidSettingError(server.Name + ": the username is too long")
		}
		if IsMaskedPlaceholder(server.Password) {
			return Config{}, InvalidSettingError(server.Name + ": enter the real password, not a masked placeholder")
		}
		if server.Password, err = savedPassword(server, saved); err != nil {
			return Config{}, err
		}
		if server.Password != saved.Password && len(server.Password) > maxCredentialBytes {
			return Config{}, InvalidSettingError(server.Name + ": the password is too long")
		}
		if err := server.Validate(); err != nil {
			return Config{}, InvalidSettingError(server.Name + ": " + usenetMessage(err))
		}
		merged.Usenet.Servers = append(merged.Usenet.Servers, server)
	}
	return merged, nil
}

// savedKey keeps the saved API key for a blank one, but only for the address it was entered for.
func savedKey(item, saved Indexer) (string, error) {
	if key := strings.TrimSpace(item.APIKey); key != "" || saved.APIKey == "" || IsMaskedPlaceholder(saved.APIKey) {
		return key, nil
	}
	if !strings.EqualFold(strings.TrimRight(strings.TrimSpace(item.URL), "/"), strings.TrimRight(saved.URL, "/")) {
		return "", InvalidSettingError(sourceName(item.Name, "indexer") + ": enter the API key again for the new address")
	}
	return saved.APIKey, nil
}

// savedPassword keeps the saved password for a blank one, but only for the host, port, account, and encryption it was entered for.
func savedPassword(server, saved usenet.Server) (string, error) {
	if strings.TrimSpace(server.Password) != "" || saved.Password == "" || IsMaskedPlaceholder(saved.Password) {
		return server.Password, nil
	}
	if !strings.EqualFold(server.Host, saved.Host) || server.Port != saved.Port || server.Username != saved.Username || (saved.TLS && !server.TLS) {
		return "", InvalidSettingError(sourceName(server.Name, server.Host) + ": enter the password again for the changed server")
	}
	return saved.Password, nil
}

func findByID[T any](items []T, id string, idOf func(T) string) T {
	var zero T
	if id == "" {
		return zero
	}
	if i := slices.IndexFunc(items, func(item T) bool { return idOf(item) == id }); i >= 0 {
		return items[i]
	}
	return zero
}

// sourceID keeps a known ID and mints a fresh one otherwise, so release IDs never point at a reused indexer ID.
func sourceID(saved string, used map[string]bool) string {
	id := saved
	if id == "" || used[id] {
		id = strings.ToLower(rand.Text()[:8])
	}
	used[id] = true
	return id
}

func sourceName(name, fallback string) string {
	if name = strings.TrimSpace(name); name == "" {
		name = fallback
	}
	if runes := []rune(name); len(runes) > maxNameRunes {
		name = string(runes[:maxNameRunes])
	}
	return name
}

func hostOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return "indexer"
	}
	return parsed.Hostname()
}

func usenetMessage(err error) string {
	return strings.TrimPrefix(err.Error(), "usenet: ")
}

// seedIndexer turns the bootstrap indexer URL and key into the first indexer when no list was given.
func seedIndexer(cfg *Config) {
	if len(cfg.Indexers) == 0 && cfg.IndexerURL != "" && cfg.APIKey != "" {
		cfg.Indexers = []Indexer{{ID: defaultID, Name: strings.TrimPrefix(hostOf(cfg.IndexerURL), "api."), URL: cfg.IndexerURL, APIKey: cfg.APIKey, Enabled: true}}
	}
}

// loadSettings replaces the bootstrap lists once settings have been saved.
func loadSettings(ctx context.Context, q querier, cfg *Config) error {
	var indexers, servers []byte
	var saved time.Time
	err := q.QueryRow(ctx, `SELECT indexers, servers, updated_at FROM settings WHERE id`).Scan(&indexers, &servers, &saved)
	if errors.Is(err, db.ErrNoRows) {
		return nil
	}
	if err != nil {
		return dbError("load settings", err)
	}
	cfg.Indexers, cfg.Usenet.Servers, cfg.Revision = nil, nil, revision(saved)
	if json.Unmarshal(indexers, &cfg.Indexers) != nil || json.Unmarshal(servers, &cfg.Usenet.Servers) != nil {
		return errors.New("downloads: saved settings are invalid")
	}
	// Earlier migrations could save upstream star placeholders ("********", "**********"); clear and disable them on load.
	for i := range cfg.Indexers {
		if IsMaskedPlaceholder(cfg.Indexers[i].APIKey) {
			cfg.Indexers[i].APIKey = ""
			cfg.Indexers[i].Enabled = false
		}
	}
	for i := range cfg.Usenet.Servers {
		if IsMaskedPlaceholder(cfg.Usenet.Servers[i].Password) {
			cfg.Usenet.Servers[i].Password = ""
			cfg.Usenet.Servers[i].Enabled = false
		}
	}
	return nil
}

// saveSettings returns the new revision; the write transaction orders saves, and each one moves the revision forward.
func saveSettings(ctx context.Context, q querier, cfg Config) (string, error) {
	indexers, err := json.Marshal(cfg.Indexers)
	if err != nil {
		return "", errors.New("downloads: settings could not be encoded")
	}
	servers, err := json.Marshal(cfg.Usenet.Servers)
	if err != nil {
		return "", errors.New("downloads: settings could not be encoded")
	}
	saved := time.Now().UTC().Truncate(time.Microsecond)
	if previous, err := strconv.ParseInt(cfg.Revision, 36, 64); err == nil && !saved.After(time.UnixMicro(previous)) {
		saved = time.UnixMicro(previous + 1).UTC()
	}
	_, err = q.Exec(ctx, `INSERT INTO settings (id, indexers, servers, updated_at) VALUES (1, ?1, ?2, ?3)
		 ON CONFLICT (id) DO UPDATE SET indexers = EXCLUDED.indexers, servers = EXCLUDED.servers, updated_at = EXCLUDED.updated_at`,
		string(indexers), string(servers), saved)
	if err != nil {
		return "", dbError("save settings", err)
	}
	return revision(saved), nil
}

func revision(saved time.Time) string {
	return strconv.FormatInt(saved.UnixMicro(), 36)
}
