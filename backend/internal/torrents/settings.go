package torrents

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

const settingsColumns = `listen_port, dht_enabled, pex_enabled, max_active_jobs, download_limit_kbps,
	upload_limit_kbps, seed_ratio_limit, seed_time_limit_minutes, private_seed_ratio_limit, private_seed_time_limit_minutes`

func loadSettings(ctx context.Context, q querier) (Settings, bool, error) {
	var cfg Settings
	err := q.QueryRow(ctx, `SELECT `+settingsColumns+` FROM torrent_settings WHERE id`).Scan(
		&cfg.ListenPort, &cfg.DHTEnabled, &cfg.PEXEnabled, &cfg.MaxActiveJobs, &cfg.DownloadLimitKBps,
		&cfg.UploadLimitKBps, &cfg.SeedRatioLimit, &cfg.SeedTimeLimitMinutes, &cfg.PrivateSeedRatio, &cfg.PrivateSeedMinutes)
	if errors.Is(err, db.ErrNoRows) {
		return Settings{}, false, nil
	}
	if err != nil {
		return Settings{}, false, storeError("load settings", err)
	}
	return cfg, true, nil
}

func saveSettings(ctx context.Context, q querier, cfg Settings) error {
	_, err := q.Exec(ctx, `INSERT INTO torrent_settings (id, `+settingsColumns+`)
		VALUES (1, ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)
		ON CONFLICT (id) DO UPDATE SET listen_port = EXCLUDED.listen_port, dht_enabled = EXCLUDED.dht_enabled,
		pex_enabled = EXCLUDED.pex_enabled, max_active_jobs = EXCLUDED.max_active_jobs,
		download_limit_kbps = EXCLUDED.download_limit_kbps, upload_limit_kbps = EXCLUDED.upload_limit_kbps,
		seed_ratio_limit = EXCLUDED.seed_ratio_limit, seed_time_limit_minutes = EXCLUDED.seed_time_limit_minutes,
		private_seed_ratio_limit = EXCLUDED.private_seed_ratio_limit,
		private_seed_time_limit_minutes = EXCLUDED.private_seed_time_limit_minutes, updated_at = `+db.Now+``,
		cfg.ListenPort, cfg.DHTEnabled, cfg.PEXEnabled, cfg.MaxActiveJobs, cfg.DownloadLimitKBps,
		cfg.UploadLimitKBps, cfg.SeedRatioLimit, cfg.SeedTimeLimitMinutes, cfg.PrivateSeedRatio, cfg.PrivateSeedMinutes)
	if err != nil {
		return storeError("save settings", err)
	}
	return nil
}

func (s *Service) Settings() Settings {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	cfg := s.cfg
	cfg.Directory = s.directory
	return cfg
}

func (s *Service) UpdateSettings(ctx context.Context, update SettingsUpdate) (Settings, error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if err := validateSettings(update); err != nil {
		return Settings{}, err
	}
	previous := s.cfg
	next := s.cfg
	next.ListenPort = update.ListenPort
	next.DHTEnabled = update.DHTEnabled
	next.PEXEnabled = update.PEXEnabled
	next.MaxActiveJobs = update.MaxActiveJobs
	next.DownloadLimitKBps = update.DownloadLimitKBps
	next.UploadLimitKBps = update.UploadLimitKBps
	next.SeedRatioLimit = update.SeedRatioLimit
	next.SeedTimeLimitMinutes = update.SeedTimeLimitMinutes
	if update.PrivateSeedRatio != nil {
		next.PrivateSeedRatio = *update.PrivateSeedRatio
	}
	if update.PrivateSeedMinutes != nil {
		next.PrivateSeedMinutes = *update.PrivateSeedMinutes
	}
	if err := saveSettings(ctx, s.pool, next); err != nil {
		return Settings{}, err
	}
	s.cfg = next
	s.applyRuntimeSettings(next)
	result := next
	result.Directory = s.directory
	result.RestartRequired = previous.ListenPort != next.ListenPort || previous.DHTEnabled != next.DHTEnabled ||
		previous.PEXEnabled != next.PEXEnabled
	return result, nil
}

func validateSettings(update SettingsUpdate) error {
	switch {
	case update.ListenPort < 0 || update.ListenPort > 65535:
		return invalid("the listening port must be between 0 and 65535")
	case update.MaxActiveJobs < 1 || update.MaxActiveJobs > 20:
		return invalid("active torrents must be between 1 and 20")
	case update.DownloadLimitKBps < 0 || update.DownloadLimitKBps > 10_000_000:
		return invalid("the download limit is out of range")
	case update.UploadLimitKBps < 0 || update.UploadLimitKBps > 10_000_000:
		return invalid("the upload limit is out of range")
	}
	if err := validLimits(&update.SeedRatioLimit, &update.SeedTimeLimitMinutes); err != nil {
		return err
	}
	return validLimits(update.PrivateSeedRatio, update.PrivateSeedMinutes)
}

// validLimits checks seed limits; nil values are not being set.
func validLimits(ratio *float64, minutes *int) error {
	if ratio != nil && (*ratio < 0 || *ratio > MaxSeedRatio || math.IsNaN(*ratio)) {
		return invalid("the seed ratio limit must be between 0 and 1000")
	}
	if minutes != nil && (*minutes < 0 || *minutes > MaxSeedMinutes) {
		return invalid("the seed time limit must be between 0 and 525600 minutes")
	}
	return nil
}

// The largest seed limits; together they stand for seeding without a limit.
const (
	MaxSeedRatio   = 1000.0
	MaxSeedMinutes = 525_600
)

const (
	seedBoth   = "both"
	seedEither = "either"

	defaultPrivateSeedRatio   = 1.0
	defaultPrivateSeedMinutes = 14 * 24 * 60
)

// seedLimits holds a source's seed overrides; nil follows the defaults.
type seedLimits struct {
	ratio   *float64
	minutes *int
}

// applySeedRule resolves a job's effective limits from its own, then its source's, then the private or public defaults.
func (s *Service) applySeedRule(job *Job) {
	s.configMu.RLock()
	cfg, source := s.cfg, s.sourceLimits[job.SourceID]
	s.configMu.RUnlock()
	job.SeedRule, job.SeedRatioFrom, job.SeedTimeFrom = seedEither, "default", "default"
	job.SeedRatioLimit, job.SeedTimeLimitMinutes = cfg.SeedRatioLimit, cfg.SeedTimeLimitMinutes
	if job.Private {
		job.SeedRule = seedBoth
		job.SeedRatioLimit, job.SeedTimeLimitMinutes = cfg.PrivateSeedRatio, cfg.PrivateSeedMinutes
	}
	for _, layer := range []struct {
		name    string
		ratio   *float64
		minutes *int
	}{{"source", source.ratio, source.minutes}, {"torrent", job.ratioOverride, job.minutesOverride}} {
		if layer.ratio != nil {
			job.SeedRatioLimit, job.SeedRatioFrom = *layer.ratio, layer.name
		}
		if layer.minutes != nil {
			job.SeedTimeLimitMinutes, job.SeedTimeFrom = *layer.minutes, layer.name
		}
	}
}

// seedingDone reports whether a resolved job may stop seeding; private torrents must reach both limits.
func seedingDone(job Job, ratio float64, seconds int64) bool {
	ratioMet := ratio >= job.SeedRatioLimit
	timeMet := seconds >= int64(job.SeedTimeLimitMinutes)*60
	if job.SeedRule == seedBoth {
		return ratioMet && timeMet
	}
	if job.SeedRatioLimit <= 0 && job.SeedTimeLimitMinutes <= 0 {
		return true
	}
	return (job.SeedRatioLimit > 0 && ratioMet) || (job.SeedTimeLimitMinutes > 0 && timeMet)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
