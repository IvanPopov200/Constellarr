package operations

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

var (
	ErrNotFound      = errors.New("operations: not found")
	ErrConflict      = errors.New("operations: conflict")
	ErrInvalid       = errors.New("operations: invalid input")
	ErrNotConfigured = errors.New("operations: not configured")
)

// Event kinds; KindAlert, KindBackup, KindRestore and KindNotificationFailed are recorded by the service itself.
const (
	KindDownloadFailed     = "download_failed"
	KindImportError        = "import_error"
	KindProviderFailure    = "provider_failure"
	KindBackup             = "backup"
	KindBackupFailed       = "backup_failed"
	KindRestore            = "restore"
	KindUpdate             = "update"
	KindAlert              = "alert"
	KindNotificationFailed = "notification_failed"
)

const (
	severityInfo     = "info"
	severityWarning  = "warning"
	severityCritical = "critical"
)

// Version 1 archives hold PostgreSQL dumps; version 2 archives hold a SQLite database file.
const (
	postgresFormatVersion = 1
	backupFormatVersion   = 2
)

const (
	maintenanceNone = iota
	maintenanceRestore
	maintenanceUpdate
)

type Options struct {
	DataDir string
	// Quiesce pauses every automation worker before a live restore; Resume makes them reconnect afterwards.
	Quiesce func(context.Context) error
	Resume  func(context.Context) error
	// AllowLiveRestore must be set before the database may be replaced by a backup.
	AllowLiveRestore bool
	// AutoRestart reports that Resume restarts or reconnects every service, so clients wait instead of asking for a manual restart.
	AutoRestart bool
	// DisableRestoreVerification skips the full integrity check of the backup copy before a live restore.
	DisableRestoreVerification bool
	// DownloadSpace reports download-folder usage and why downloads wait for disk space, if they do.
	DownloadSpace   func() (usedBytes int64, hold string)
	MonitorInterval time.Duration
	BackupTimeout   time.Duration
	RestoreTimeout  time.Duration
	HTTPClient      *http.Client
	// ReleasesURL is where update checks list releases; it defaults to GitHubReleasesURL.
	ReleasesURL string
	// AppDir holds native Linux releases and the current symlink; it defaults to /opt/constellarr.
	AppDir string
	// RequestProcessRestart stops the server cleanly so systemd restarts into the newly installed native release.
	RequestProcessRestart func()
	// PrepareSubtitleTools prepares subtitle-tools inside a staged native release; defaults to creating a fresh venv with pip.
	PrepareSubtitleTools func(ctx context.Context, stagedDir string) error
	Logger               *slog.Logger
	Logs                 *applog.Store
}

type Service struct {
	pool       *db.Pool
	dataDir    string
	backupRoot string
	// databasePath is the live SQLite file; restores replace its contents and the maintenance lock sits beside it.
	databasePath string
	logger       *slog.Logger
	logs         *applog.Store
	options      Options

	configMu  sync.RWMutex
	rules     []alertRule
	webhook   webhookConfig
	backups   backupConfig
	alertView []alertState
	logConfig logConfig

	metrics metricsState

	maintenanceMu   sync.Mutex
	maintenanceKind int
	maintenance     atomic.Bool
	restores        atomic.Uint64
	backupMu    sync.Mutex
	scheduleMu  sync.Mutex
	// collectMu keeps the collector from writing while a restore replaces the database.
	collectMu sync.RWMutex

	scheduleAttempt time.Time
	logPruneAt      time.Time

	dbFailures atomic.Int64

	storageMu   sync.Mutex
	lastStorage storageStats

	notifyMu   sync.Mutex
	notifiedAt map[string]time.Time

	reportMu    sync.Mutex
	reportedAt  map[string]time.Time
	connections map[string]Connection

	updates updateState

	jobsMu  sync.Mutex
	jobs    []Job
	running map[string]int
	// runCtx ends when the service closes; manual jobs and the service's own passes run under workCtx, which a restore also cancels.
	runCtx   context.Context
	workCtx  context.Context
	stopWork context.CancelFunc
	work     int
	workIdle chan struct{}

	startOnce sync.Once
	stopOnce  sync.Once
	cancel    context.CancelFunc
	workers   sync.WaitGroup
	notify    chan alertEvent
}

func New(ctx context.Context, pool *db.Pool, options Options) (*Service, error) {
	if pool == nil {
		return nil, errors.New("operations: a database pool is required")
	}
	dataDir := strings.TrimSpace(options.DataDir)
	if dataDir == "" {
		dataDir = strings.TrimSpace(os.Getenv("DOWNLOAD_DIR"))
	}
	if dataDir == "" {
		return nil, errors.New("operations: a data directory is required")
	}
	absolute, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, errors.New("operations: the data directory is invalid")
	}
	root := filepath.Join(absolute, "backups")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, errors.New("operations: the backup directory could not be created")
	}
	logger := options.Logger
	if logger == nil {
		logger = applog.New("operations")
	}
	if options.MonitorInterval <= 0 {
		options.MonitorInterval = 15 * time.Second
	}
	if options.BackupTimeout <= 0 {
		options.BackupTimeout = 30 * time.Minute
	}
	if options.RestoreTimeout <= 0 {
		options.RestoreTimeout = 30 * time.Minute
	}
	if options.ReleasesURL == "" {
		options.ReleasesURL = GitHubReleasesURL
	}
	if options.AppDir == "" {
		options.AppDir = defaultAppDir
	}
	if options.HTTPClient == nil {
		options.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	if pool.Path() == "" {
		return nil, errors.New("operations: backups need a file-backed database")
	}
	service := &Service{
		pool: pool, dataDir: absolute, backupRoot: root, databasePath: pool.Path(),
		logger: logger, logs: options.Logs, options: options,
		running: map[string]int{}, runCtx: ctx,
		notify: make(chan alertEvent, 64), notifiedAt: map[string]time.Time{}, reportedAt: map[string]time.Time{}, connections: map[string]Connection{}, metrics: newMetricsState(),
	}
	service.jobs = []Job{
		{Name: "health", Title: "Health check", Detail: "Checks the database, storage and alert rules.", Interval: options.MonitorInterval,
			Run: func(ctx context.Context) error { service.collect(ctx); return nil }},
		{Name: "backups", Title: "Scheduled backup", Detail: "Backs up the database and configuration, keeping the configured number.",
			Run: func(ctx context.Context) error { _, err := service.CreateBackup(ctx, "manual"); return err }},
		{Name: "updates", Title: "Update check", Detail: "Looks for newer Constellarr releases on GitHub.", Interval: updateCheckInterval,
			Run: service.checkUpdates},
	}
	if err := service.requireSchema(ctx); err != nil {
		return nil, err
	}
	if err := service.loadConfig(ctx); err != nil {
		return nil, err
	}
	service.loadLastUpdateError()
	return service, nil
}

func (s *Service) acquireMaintenance(kind int) error {
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	if s.maintenanceKind != maintenanceNone {
		if s.maintenanceKind == maintenanceUpdate {
			return ConflictError("an update is in progress; try again after it finishes")
		}
		if kind == maintenanceRestore {
			return ConflictError("another restore is already running")
		}
		return ConflictError("a database restore is in progress; try again after it finishes")
	}
	s.maintenanceKind = kind
	s.maintenance.Store(true)
	return nil
}

func (s *Service) releaseMaintenance() {
	s.maintenanceMu.Lock()
	s.maintenanceKind = maintenanceNone
	s.maintenance.Store(false)
	s.maintenanceMu.Unlock()
}

func (s *Service) maintenanceConflict(action string) error {
	s.maintenanceMu.Lock()
	kind := s.maintenanceKind
	s.maintenanceMu.Unlock()
	if kind == maintenanceUpdate {
		return ConflictError("an update is in progress; " + action)
	}
	return ConflictError("a restore is running; " + action)
}

func (s *Service) requireSchema(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var ready bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'operations_config')`).Scan(&ready); err != nil {
		return errors.New("operations: the database could not be checked for the operations schema")
	}
	if !ready {
		return errors.New("operations: the operations schema is missing; start the server once so it applies the database migrations")
	}
	return nil
}

func (s *Service) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.cancel, s.runCtx = cancel, runCtx
		reporter.Store(s)
		s.workers.Go(func() { s.watchUpdates(runCtx) })
		s.workers.Add(2)
		go func() {
			defer s.workers.Done()
			s.monitor(runCtx)
		}()
		go func() {
			defer s.workers.Done()
			s.runNotifier(runCtx)
		}()
	})
}

func (s *Service) Close() {
	s.stopOnce.Do(func() {
		reporter.CompareAndSwap(s, nil)
		if s.cancel != nil {
			s.cancel()
		}
		s.workers.Wait()
	})
}

type Event struct {
	Kind     string
	Severity string
	Source   string
	Message  string
	Ref      string
}

func (e Event) sanitized() Event {
	e.Message = truncate(e.Message, 500)
	e.Source = truncate(e.Source, 64)
	e.Ref = truncate(e.Ref, 128)
	if e.Severity != severityInfo && e.Severity != severityWarning && e.Severity != severityCritical {
		e.Severity = severityWarning
	}
	if !validKind(e.Kind) {
		e.Kind = ""
	}
	return e
}

func validKind(kind string) bool {
	switch kind {
	case KindDownloadFailed, KindImportError, KindProviderFailure, KindBackup, KindBackupFailed,
		KindRestore, KindUpdate, KindAlert, KindNotificationFailed:
		return true
	}
	return false
}

// RecordEvent stores a structured event for other components' failures.
func (s *Service) RecordEvent(ctx context.Context, event Event) error {
	event = event.sanitized()
	if event.Kind == "" {
		return InvalidError("unknown event kind")
	}
	if event.Severity == "" {
		event.Severity = severityWarning
	}
	return s.insertEvent(ctx, event)
}

func (s *Service) RecordImportError(ctx context.Context, source, message string) error {
	return s.RecordEvent(ctx, Event{Kind: KindImportError, Severity: severityWarning, Source: source, Message: message})
}

func (s *Service) RecordProviderFailure(ctx context.Context, provider, message string) error {
	return s.RecordEvent(ctx, Event{Kind: KindProviderFailure, Severity: severityWarning, Source: provider, Message: message})
}

// RecordRequestFailure records a request delivery failure; it feeds the provider failures rule.
func (s *Service) RecordRequestFailure(ctx context.Context, message string) error {
	return s.RecordEvent(ctx, Event{Kind: KindProviderFailure, Severity: severityWarning, Source: "requests", Message: message})
}

// reporter is the running service; provider packages are built before it, so they report through ReportProvider.
var reporter atomic.Pointer[Service]

// Connection is the last outcome of calls to one external service since the server started.
type Connection struct {
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	OK        bool      `json:"ok"`
	Message   string    `json:"message,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	Since     time.Time `json:"since"`
}

// ProviderState is a provider whose last call failed; it stays listed until a call to it succeeds.
type ProviderState struct {
	Name    string    `json:"name"`
	Message string    `json:"message"`
	Since   time.Time `json:"since"`
}

// ReportProvider records the outcome of one call to a connection of a kind such as indexer, usenet, torrent, metadata or subtitles; the same failure is recorded as an event once a minute.
func ReportProvider(kind, name string, err error) {
	s := reporter.Load()
	if s == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	now := time.Now()
	s.reportMu.Lock()
	key := kind + "\x00" + name
	state, known := s.connections[key]
	if !known || state.OK != (err == nil) {
		state.Since = now
	}
	state = Connection{Kind: kind, Name: name, OK: err == nil, CheckedAt: now, Since: state.Since}
	if err != nil {
		state.Message = err.Error()
	}
	s.connections[key] = state
	if err == nil {
		s.reportMu.Unlock()
		return
	}
	key += "\x00" + err.Error()
	recent := now.Sub(s.reportedAt[key]) < time.Minute
	if !recent {
		maps.DeleteFunc(s.reportedAt, func(_ string, at time.Time) bool { return now.Sub(at) >= time.Minute })
		s.reportedAt[key] = now
	}
	s.reportMu.Unlock()
	if recent {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.RecordProviderFailure(ctx, name, err.Error()); err != nil {
		s.logger.Warn("record provider failure", "provider", name, "error", err)
	}
}

func (s *Service) connectionStates() []Connection {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	return slices.SortedFunc(maps.Values(s.connections), func(a, b Connection) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Name, b.Name))
	})
}

type InvalidError string

func (e InvalidError) Error() string { return "operations: " + string(e) }

func (e InvalidError) Is(target error) bool { return target == ErrInvalid }

type ConflictError string

func (e ConflictError) Error() string { return "operations: " + string(e) }

func (e ConflictError) Is(target error) bool { return target == ErrConflict }

func truncate(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "")
}
