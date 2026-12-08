package operations

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
)

const (
	logLevelDebug         = "debug"
	logLevelInfo          = "info"
	logLevelWarn          = "warn"
	logLevelError         = "error"
	defaultLogLimit       = 200
	maxLogLimit           = 1000
	defaultLogMaxSizeMB   = 10
	minLogMaxSizeMB       = 1
	maxLogMaxSizeMB       = 250
	defaultLogFiles       = 5
	minLogFiles           = 1
	maxLogFiles           = 50
	defaultLogDays        = 14
	maxLogDays            = 365
	logPruneCheckInterval = time.Hour
)

type logConfig struct {
	Level          string `json:"level"`
	MaxFileSizeMB  int    `json:"maxFileSizeMb"`
	RetentionFiles int    `json:"retentionFiles"`
	RetentionDays  int    `json:"retentionDays"`
}

func defaultLogConfig() logConfig {
	return logConfig{
		Level:          logLevelInfo,
		MaxFileSizeMB:  defaultLogMaxSizeMB,
		RetentionFiles: defaultLogFiles,
		RetentionDays:  defaultLogDays,
	}
}

func (c logConfig) normalized() logConfig {
	if level, ok := applog.ParseLevel(c.Level); ok {
		c.Level = applog.LevelName(level)
	} else {
		c.Level = logLevelInfo
	}
	if c.MaxFileSizeMB < minLogMaxSizeMB || c.MaxFileSizeMB > maxLogMaxSizeMB {
		c.MaxFileSizeMB = defaultLogMaxSizeMB
	}
	if c.RetentionFiles < minLogFiles || c.RetentionFiles > maxLogFiles {
		c.RetentionFiles = defaultLogFiles
	}
	if c.RetentionDays < 0 || c.RetentionDays > maxLogDays {
		c.RetentionDays = defaultLogDays
	}
	return c
}

type logsView struct {
	Config     logConfig      `json:"config"`
	File       string         `json:"file,omitempty"`
	FileCount  int            `json:"fileCount"`
	DiskBytes  int64          `json:"diskBytes"`
	Components []string       `json:"components"`
	Entries    []applog.Entry `json:"entries"`
}

func (s *Service) loadLogConfig(ctx context.Context) error {
	cfg := defaultLogConfig()
	if s.logs != nil {
		cfg.Level = applog.LevelName(s.logs.Level())
	}
	raw, err := s.configData(ctx, "logging")
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		var saved logConfig
		if err := json.Unmarshal(raw, &saved); err != nil {
			s.logger.Warn("operations: ignoring an unreadable logging configuration")
		} else {
			cfg = saved.normalized()
		}
	}
	if s.logs != nil {
		if level, ok := applog.ParseLevel(cfg.Level); ok {
			s.logs.SetLevel(level)
		}
		s.logs.SetRetention(applog.Retention{
			MaxFileSizeMB:  cfg.MaxFileSizeMB,
			RetentionFiles: cfg.RetentionFiles,
			RetentionDays:  cfg.RetentionDays,
		})
	}
	s.configMu.Lock()
	s.logConfig = cfg
	s.configMu.Unlock()
	return nil
}

func (s *Service) logConfigSnapshot() logConfig {
	s.configMu.RLock()
	cfg := s.logConfig
	s.configMu.RUnlock()
	if cfg.Level == "" {
		cfg = defaultLogConfig()
	}
	if s.logs != nil {
		cfg.Level = applog.LevelName(s.logs.Level())
	}
	return cfg
}

func (s *Service) UpdateLogConfig(ctx context.Context, input logConfig) (logConfig, error) {
	level, ok := applog.ParseLevel(input.Level)
	if !ok {
		return logConfig{}, InvalidError("log level must be debug, info, warn or error")
	}
	if input.MaxFileSizeMB < minLogMaxSizeMB || input.MaxFileSizeMB > maxLogMaxSizeMB {
		return logConfig{}, InvalidError("max log file size must be between 1 and 250 MB")
	}
	if input.RetentionFiles < minLogFiles || input.RetentionFiles > maxLogFiles {
		return logConfig{}, InvalidError("retained log files must be between 1 and 50")
	}
	if input.RetentionDays < 0 || input.RetentionDays > maxLogDays {
		return logConfig{}, InvalidError("log retention days must be between 0 and 365")
	}
	cfg := logConfig{
		Level:          applog.LevelName(level),
		MaxFileSizeMB:  input.MaxFileSizeMB,
		RetentionFiles: input.RetentionFiles,
		RetentionDays:  input.RetentionDays,
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return logConfig{}, err
	}
	if err := s.saveConfigData(ctx, "logging", body); err != nil {
		return logConfig{}, err
	}
	if s.logs != nil {
		s.logs.SetLevel(level)
		s.logs.SetRetention(applog.Retention{
			MaxFileSizeMB:  cfg.MaxFileSizeMB,
			RetentionFiles: cfg.RetentionFiles,
			RetentionDays:  cfg.RetentionDays,
		})
	}
	s.configMu.Lock()
	s.logConfig = cfg
	s.configMu.Unlock()
	s.logger.Info("logging configuration updated",
		"level", cfg.Level,
		"max_file_size_mb", cfg.MaxFileSizeMB,
		"retention_files", cfg.RetentionFiles,
		"retention_days", cfg.RetentionDays,
	)
	return cfg, nil
}

func (s *Service) maybePruneLogs() {
	if s.logs == nil {
		return
	}
	now := time.Now()
	s.scheduleMu.Lock()
	if !s.logPruneAt.IsZero() && now.Sub(s.logPruneAt) < logPruneCheckInterval {
		s.scheduleMu.Unlock()
		return
	}
	s.logPruneAt = now
	s.scheduleMu.Unlock()
	s.logs.Prune()
}

func (s *Service) handleLogs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter := applog.Filter{
		Component: query.Get("component"),
		Query:     query.Get("q"),
		Limit:     parseLogLimit(query.Get("limit")),
	}
	if rawLevel := strings.TrimSpace(query.Get("level")); rawLevel != "" {
		level, ok := applog.ParseLevel(rawLevel)
		if !ok {
			s.respondError(w, InvalidError("level filter must be debug, info, warn or error"))
			return
		}
		filter.MinLevel = &level
	}
	view := logsView{
		Config:     s.logConfigSnapshot(),
		Components: []string{},
		Entries:    []applog.Entry{},
	}
	if s.logs != nil {
		view.File = s.logs.FilePath()
		stats := s.logs.Stats()
		view.FileCount = stats.Files
		view.DiskBytes = stats.Bytes
		entries, components := s.logs.Query(filter)
		if entries != nil {
			view.Entries = entries
		}
		if components != nil {
			view.Components = components
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Service) handleSaveLogConfig(w http.ResponseWriter, r *http.Request) {
	input, err := decodeJSON[logConfig](w, r, maxSmallBody)
	if err != nil {
		s.respondError(w, err)
		return
	}
	config, err := s.UpdateLogConfig(r.Context(), input)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, config)
}

func (s *Service) handleDownloadLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="constellarr.log"`)
	w.Header().Set("Cache-Control", "no-store")
	if s.logs == nil {
		return
	}
	if err := s.logs.WriteExport(w); err != nil {
		s.logger.Warn("log export interrupted", "error", err)
	}
}

func parseLogLimit(raw string) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value <= 0 {
		return defaultLogLimit
	}
	return min(value, maxLogLimit)
}
