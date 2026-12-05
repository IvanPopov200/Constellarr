package downloads

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/media"
	"github.com/IvanPopov200/Constellarr/backend/internal/transferpolicy"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

var (
	ErrNotFound      = errors.New("downloads: not found")
	ErrConflict      = errors.New("downloads: conflict")
	ErrNotConfigured = errors.New("downloads: source is not configured")
	ErrInvalid       = errors.New("downloads: invalid input")
)

const (
	statusQueued      = "queued"
	statusDownloading = "downloading"
	statusPaused      = "paused"
	statusCancelled   = "cancelled"
	statusFailed      = "failed"
	statusCompleted   = "completed"

	maxListLimit      = 200
	maxReleaseIDBytes = 128
	maxTitleRunes     = 300
	maxErrorRunes     = 300
	maxOutputNameLen  = 1024
	progressInterval  = time.Second
	claimPoll         = 2 * time.Second
	lockPoll          = 5 * time.Second
	heartbeatInterval = 10 * time.Second
	probeTimeout      = 5 * time.Second
	reconnectDelay    = time.Second
	persistTimeout    = 3 * time.Second
)

// Advisory locks are database-wide, so the schema is part of the key to keep unrelated schemas independent.
const (
	coordinatorLockSQL   = `SELECT pg_try_advisory_lock(hashtextextended(current_schema() || ':' || $1, 0) & 9223372036854775807)`
	coordinatorUnlockSQL = `SELECT pg_advisory_unlock(hashtextextended(current_schema() || ':' || $1, 0) & 9223372036854775807)`
)

const lockHeldSQL = `SELECT EXISTS (
	SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND pid = $1
	AND ((classid::bigint << 32) | objid::bigint) = (hashtextextended(current_schema() || ':' || $2, 0) & 9223372036854775807))`

type OutputFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}

type Job struct {
	ID              string `json:"id"`
	Protocol        string `json:"protocol"`
	ReleaseID       string `json:"releaseId"`
	Title           string `json:"title"`
	Status          string `json:"status"`
	PauseReason     string `json:"pauseReason,omitempty"`
	BytesDone       int64  `json:"bytesDone"`
	BytesTotal      int64  `json:"bytesTotal"`
	SegmentsDone    int    `json:"segmentsDone"`
	SegmentsTotal   int    `json:"segmentsTotal"`
	MissingSegments int    `json:"missingSegments"`
	// BytesPerSecond is the recent network speed while downloading, and zero otherwise.
	BytesPerSecond int64        `json:"bytesPerSecond"`
	CreatedAt      time.Time    `json:"createdAt"`
	UpdatedAt      time.Time    `json:"updatedAt"`
	FinishedAt     *time.Time   `json:"finishedAt,omitempty"`
	Error          string       `json:"error,omitempty"`
	Files          []OutputFile `json:"files"`
	Link           *Link        `json:"link,omitempty"`
	// Replaced marks a failure whose library item was grabbed again later, so it no longer needs attention.
	Replaced bool `json:"replaced,omitempty"`
}

// Link is the library item a job was grabbed for; Poster is a local artwork URL when one exists.
type Link struct {
	MediaType string    `json:"mediaType"`
	LibraryID string    `json:"libraryId"`
	Title     string    `json:"title"`
	Artist    string    `json:"artist,omitempty"`
	Year      int       `json:"year,omitempty"`
	Poster    string    `json:"poster,omitempty"`
	Episodes  []Episode `json:"episodes,omitempty"`
	// Import is pending until the library has taken the finished files, then imported or failed.
	Import string `json:"import"`
}

type Episode struct {
	Season  int `json:"season"`
	Episode int `json:"episode"`
}

type Manager struct {
	Schema SchemaState
	pool   *pgxpool.Pool
	root   string
	policy *transferpolicy.Controller

	configMu sync.RWMutex
	cfg      Config
	sources  []source
	torrents TorrentSource
	updateMu sync.Mutex

	healthMu sync.Mutex
	health   map[string]*health

	controlsMu sync.Mutex
	controls   map[string]*jobControl

	wake      chan struct{}
	finished  []func()
	spaceMu   sync.Mutex
	spaceHold string
	spaceJob  string
	spaceNeed int64
	usedBytes int64

	started  atomic.Bool
	cancelMu sync.Mutex
	cancel   context.CancelFunc
	workers  sync.WaitGroup
}

func New(ctx context.Context, pool *pgxpool.Pool, cfg Config) (*Manager, error) {
	if pool == nil {
		return nil, errors.New("downloads: a PostgreSQL pool is required")
	}
	directory := strings.TrimSpace(cfg.Directory)
	if directory == "" {
		return nil, errors.New("downloads: a download directory is required")
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return nil, errors.New("downloads: the download directory is invalid")
	}
	root := filepath.Join(directory, "downloads")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, errors.New("downloads: the download directory could not be created")
	}
	schema, err := migrate(ctx, pool)
	if err != nil {
		return nil, err
	}
	policy, err := transferpolicy.New(ctx, pool)
	if err != nil {
		return nil, fmt.Errorf("downloads: initialize transfer policy: %w", err)
	}
	cfg.Directory = directory
	seedIndexer(&cfg)
	if err := loadSettings(ctx, pool, &cfg); err != nil {
		return nil, err
	}
	sources, err := buildSources(cfg.Indexers)
	if err != nil {
		return nil, err
	}
	return &Manager{Schema: schema, pool: pool, root: root, policy: policy, cfg: cfg, sources: sources, health: map[string]*health{}, controls: map[string]*jobControl{}, wake: make(chan struct{}, 1)}, nil
}

func (m *Manager) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !m.started.CompareAndSwap(false, true) {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.cancelMu.Lock()
	m.cancel = cancel
	m.cancelMu.Unlock()
	m.workers.Add(4)
	go func() {
		defer m.workers.Done()
		m.policy.Run(runCtx)
	}()
	go func() {
		defer m.workers.Done()
		m.watchPolicy(runCtx)
	}()
	go func() {
		defer m.workers.Done()
		m.coordinate(runCtx)
	}()
	go func() {
		defer m.workers.Done()
		m.tidy(runCtx)
	}()
}

func (m *Manager) Close() {
	m.cancelMu.Lock()
	cancel := m.cancel
	m.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.workers.Wait()
}

func (m *Manager) Search(ctx context.Context, query string) ([]indexer.Release, error) {
	return m.searchMedia(ctx, query, func() ([]indexer.Release, error) {
		return m.searchIndexers(ctx, movieCategory, func(client *indexer.Client) ([]indexer.Release, error) {
			return client.Search(ctx, query)
		})
	})
}

func (m *Manager) Add(ctx context.Context, releaseID, title string) (Job, error) {
	releaseID = strings.TrimSpace(releaseID)
	title = strings.TrimSpace(title)
	if !validReleaseID(releaseID) || title == "" || utf8.RuneCountInString(title) > maxTitleRunes {
		return Job{}, ErrInvalid
	}
	if !strings.HasPrefix(releaseID, TorrentPrefix) {
		// Another indexer's copy of an already downloaded release resolves to that download.
		known, err := m.downloadedReleases(ctx, []string{strings.ToLower(title)})
		if err != nil {
			return Job{}, err
		}
		if id, ok := known[strings.ToLower(title)]; ok {
			releaseID = id
		}
	}
	existing, err := m.jobByRelease(ctx, m.pool, releaseID)
	if err == nil {
		if existing.Status == statusCompleted && existing.Protocol == "usenet" && !m.outputIntact(existing) {
			// An earlier import or the workspace sweep already used the files up, so the release downloads again.
			if output, ok := m.jobDir(existing.ID, "output"); ok {
				_ = os.RemoveAll(output)
			}
			return m.requeueJob(ctx, m.pool, existing.ID)
		}
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Job{}, err
	}
	if strings.HasPrefix(releaseID, TorrentPrefix) {
		source := m.torrentSource()
		if source == nil {
			return Job{}, ErrNotConfigured
		}
		job, err := source.Add(ctx, releaseID, title)
		if err != nil {
			return Job{}, err
		}
		return m.saveTorrent(ctx, job, releaseID)
	}
	nzb, err := m.fetchNZB(ctx, releaseID)
	if err != nil {
		return Job{}, err
	}
	job, err := m.insertJob(ctx, m.pool, rand.Text(), releaseID, title, nzb)
	if errors.Is(err, ErrConflict) {
		return m.jobByRelease(ctx, m.pool, releaseID)
	}
	if err != nil {
		return Job{}, err
	}
	return job, nil
}

// List returns every unfinished job of the protocol plus up to limit finished jobs, older than the before job when given.
func (m *Manager) List(ctx context.Context, protocol string, limit int, before string) ([]Job, error) {
	if protocol != "usenet" && protocol != "torrent" {
		return nil, fmt.Errorf("%w: protocol must be usenet or torrent", ErrInvalid)
	}
	if limit < 1 || limit > maxListLimit {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalid, maxListLimit)
	}
	return m.listJobs(ctx, m.pool, protocol, limit, before)
}

func (m *Manager) Get(ctx context.Context, id string) (Job, error) {
	job, err := m.jobByID(ctx, m.pool, id)
	if err != nil || job.Protocol != "torrent" {
		return job, err
	}
	source := m.torrentSource()
	if source == nil {
		return Job{}, ErrNotConfigured
	}
	live, err := source.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	return m.saveTorrent(ctx, live, job.ReleaseID)
}

func (m *Manager) Retry(ctx context.Context, id string) (Job, error) {
	job, err := m.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	switch job.Status {
	case statusFailed, statusCancelled:
	default:
		return Job{}, ErrConflict
	}
	if job.Protocol == "torrent" {
		source := m.torrentSource()
		if source == nil {
			return Job{}, ErrNotConfigured
		}
		live, err := source.Retry(ctx, id)
		if err != nil {
			return Job{}, err
		}
		return m.saveTorrent(ctx, live, job.ReleaseID)
	}
	m.dropIntent(id)
	return m.requeueJob(ctx, m.pool, id)
}

func (m *Manager) OpenFile(ctx context.Context, id, name string) (*os.File, error) {
	job, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if job.Status != statusCompleted {
		return nil, ErrConflict
	}
	declared := false
	for _, file := range job.Files {
		if file.Name == name {
			declared = true
			break
		}
	}
	if !declared || name == "" || len(name) > maxOutputNameLen || !filepath.IsLocal(name) {
		return nil, ErrNotFound
	}
	directory, err := m.OutputDirectory(job.ID)
	if err != nil {
		return nil, ErrNotFound
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return m.openLibraryFile(ctx, id, name)
	}
	defer root.Close()
	handle, err := root.Open(name)
	if err != nil {
		return m.openLibraryFile(ctx, id, name)
	}
	info, err := handle.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		handle.Close()
		return nil, ErrNotFound
	}
	return handle, nil
}

// outputIntact reports whether every file a completed usenet job produced is still in its output folder.
func (m *Manager) outputIntact(job Job) bool {
	output, ok := m.jobDir(job.ID, "output")
	if !ok {
		return false
	}
	root, err := os.OpenRoot(output)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, file := range job.Files {
		if _, err := root.Stat(file.Name); err != nil {
			return false
		}
	}
	return true
}

func (m *Manager) jobDir(id, part string) (string, bool) {
	if id == "" || !filepath.IsLocal(id) {
		return "", false
	}
	return filepath.Join(m.root, id, part), true
}

func (m *Manager) coordinate(ctx context.Context) {
	for {
		conn, err := m.coordinationLock(ctx)
		if err != nil {
			return
		}
		session := m.holdLock(ctx, conn)
		m.runQueue(session)
		session.close()
		if !sleep(ctx, reconnectDelay) {
			return
		}
	}
}

func (m *Manager) coordinationLock(ctx context.Context) (*pgxpool.Conn, error) {
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		acquireCtx, cancel := context.WithTimeout(ctx, probeTimeout)
		conn, err := m.pool.Acquire(acquireCtx)
		cancel()
		if err == nil {
			probeCtx, probeCancel := context.WithTimeout(ctx, probeTimeout)
			var locked bool
			err = conn.QueryRow(probeCtx, coordinatorLockSQL, coordinatorLockName).Scan(&locked)
			probeCancel()
			if err == nil && locked {
				return conn, nil
			}
			conn.Release()
		}
		if !sleep(ctx, lockPoll) {
			return nil, ctx.Err()
		}
	}
}

func (m *Manager) holdLock(ctx context.Context, conn *pgxpool.Conn) *lockSession {
	runCtx, cancel := context.WithCancel(ctx)
	session := &lockSession{
		manager: m, conn: conn, ctx: runCtx, cancel: cancel, stop: make(chan struct{}),
		pid: int64(conn.Conn().PgConn().PID()),
	}
	go session.watch()
	return session
}

type lockSession struct {
	manager *Manager
	conn    *pgxpool.Conn
	ctx     context.Context
	cancel  context.CancelFunc
	stop    chan struct{}
	pid     int64
	lost    atomic.Bool
}

// watch probes from a pooled connection because the lock connection is not safe for concurrent use.
func (s *lockSession) watch() {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			probeCtx, cancel := context.WithTimeout(s.ctx, probeTimeout)
			var held bool
			err := s.manager.pool.QueryRow(probeCtx, lockHeldSQL, s.pid, coordinatorLockName).Scan(&held)
			cancel()
			if err != nil || !held {
				s.fail()
				return
			}
		}
	}
}

func (s *lockSession) fail() {
	if s.lost.CompareAndSwap(false, true) {
		s.cancel()
	}
}

func (s *lockSession) close() {
	close(s.stop)
	s.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	if s.lost.Load() {
		raw := s.conn.Hijack()
		_ = raw.Close(ctx)
		return
	}
	_, _ = s.conn.Exec(ctx, coordinatorUnlockSQL, coordinatorLockName)
	s.conn.Release()
}

func (m *Manager) runQueue(session *lockSession) {
	if err := m.requeueInterrupted(session.ctx, session.conn); err != nil {
		session.fail()
		return
	}
	for {
		if session.ctx.Err() != nil {
			return
		}
		if !m.policy.Allowed() {
			if !sleep(session.ctx, claimPoll) {
				return
			}
			continue
		}
		job, nzb, err := m.claimNext(session.ctx, session.conn)
		switch {
		case errors.Is(err, ErrNotFound):
			if !sleep(session.ctx, claimPoll) {
				return
			}
		case err != nil:
			session.fail()
			return
		default:
			m.process(session, job, nzb)
		}
	}
}

func (m *Manager) process(session *lockSession, job Job, nzb []byte) {
	jobCtx, control := m.beginJob(session.ctx, job.ID)
	defer m.endJob(control)
	if !m.policy.Allowed() {
		m.stopForControl(session, job.ID, control)
		return
	}
	cfg := m.Config()
	if !usenetConfigured(cfg) {
		m.recordFailure(session, job.ID, "Usenet source is not configured")
		return
	}
	workspace, _ := m.jobDir(job.ID, "")
	inputDir, ok := m.jobDir(job.ID, "input")
	if !ok {
		m.recordFailure(session, job.ID, "download directory is invalid")
		return
	}
	if err := os.MkdirAll(inputDir, 0o700); err != nil {
		m.recordFailure(session, job.ID, "download directory could not be created")
		return
	}
	var size int64
	cfg.Usenet.Preflight = func(total int64) error {
		size = total
		return m.checkSpace(jobCtx, workspace, total)
	}
	progress := &progressWriter{manager: m, session: session, id: job.ID}
	result, err := usenet.Download(jobCtx, nzb, inputDir, cfg.Usenet, progress.report)
	progress.finish(result.MissingSegments)
	if err != nil {
		if session.ctx.Err() != nil {
			return
		}
		if jobCtx.Err() != nil {
			m.stopForControl(session, job.ID, control)
			return
		}
		if !m.waitForSpace(session, job.ID, workspace, size, err) {
			m.recordFailure(session, job.ID, safeError(err, cfg))
		}
		return
	}
	outputDir, ok := m.jobDir(job.ID, "output")
	if !ok {
		m.recordFailure(session, job.ID, "download directory is invalid")
		return
	}
	if m.waitForSpace(session, job.ID, workspace, size, m.checkSpace(jobCtx, workspace, size)) {
		return
	}
	files, err := media.Process(jobCtx, inputDir, outputDir, result.MissingSegments, func(stage string) {
		if jobCtx.Err() != nil {
			return
		}
		// A stop that races the stage write must not look like a storage failure.
		err := m.setStatus(jobCtx, session.conn, job.ID, stage)
		if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, context.Canceled) {
			session.fail()
		}
	})
	if err != nil {
		if session.ctx.Err() != nil {
			return
		}
		if jobCtx.Err() != nil {
			m.stopForControl(session, job.ID, control)
			return
		}
		if !m.waitForSpace(session, job.ID, workspace, size, err) {
			m.recordFailure(session, job.ID, safeError(err, cfg))
		}
		return
	}
	outputs, err := outputFiles(job.ID, outputDir, files)
	if err != nil {
		m.recordFailure(session, job.ID, err.Error())
		return
	}
	// A paused or cancelled row is not the worker's to overwrite.
	if err := m.complete(session.ctx, session.conn, job.ID, outputs); err == nil {
		m.NotifyFinished()
	} else if !errors.Is(err, ErrConflict) {
		session.fail()
	}
	m.Tidy()
}

// OnFinished registers a non-blocking callback for completed downloads; call it before Start.
func (m *Manager) OnFinished(notify func()) {
	m.finished = append(m.finished, notify)
}

// NotifyFinished wakes library imports after either transfer engine has usable files on disk.
func (m *Manager) NotifyFinished() {
	for _, notify := range m.finished {
		notify()
	}
}

func (m *Manager) stopForControl(session *lockSession, id string, control *jobControl) {
	if err := m.settleStop(session.ctx, session.conn, id, control); err != nil {
		session.fail()
	}
}

func (m *Manager) recordFailure(session *lockSession, id, message string) {
	if err := m.failJob(session.ctx, session.conn, id, message); err != nil && !errors.Is(err, ErrConflict) {
		session.fail()
	}
}

// safeError redacts the credentials an operation started with, even if settings changed since.
func safeError(err error, cfg Config) string {
	message := strings.TrimSpace(err.Error())
	var secrets []string
	for _, item := range cfg.Indexers {
		secrets = append(secrets, item.APIKey)
	}
	for _, server := range cfg.Usenet.Servers {
		secrets = append(secrets, server.Username, server.Password)
	}
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	if message == "" {
		message = "download failed"
	}
	if runes := []rune(message); len(runes) > maxErrorRunes {
		message = string(runes[:maxErrorRunes])
	}
	return message
}

func outputFiles(id, directory string, files []media.File) ([]OutputFile, error) {
	if len(files) == 0 {
		return nil, errors.New("download produced no media files")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, errors.New("download output is not available")
	}
	defer root.Close()
	outputs := make([]OutputFile, 0, len(files))
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		name := file.Name
		if name == "" || len(name) > maxOutputNameLen || !filepath.IsLocal(name) || seen[name] {
			return nil, errors.New("download output contains an unusable file name")
		}
		seen[name] = true
		handle, err := root.Open(name)
		if err != nil {
			return nil, errors.New("download output is incomplete")
		}
		info, err := handle.Stat()
		handle.Close()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return nil, errors.New("download output is incomplete")
		}
		outputs = append(outputs, OutputFile{
			Name: name,
			Size: info.Size(),
			URL:  "/api/v1/downloads/" + id + "/file?name=" + url.QueryEscape(name),
		})
	}
	return outputs, nil
}

// progressWriter saves at most one update per interval; the newest one is saved when its interval ends, so a quiet spell never hides it.
type progressWriter struct {
	manager *Manager
	session *lockSession
	id      string

	// mu serializes saves, because the lock connection is not safe for concurrent use.
	mu      sync.Mutex
	last    time.Time
	latest  usenet.Progress
	seen    bool
	pending *time.Timer
	done    bool
}

func (p *progressWriter) report(update usenet.Progress) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.latest, p.seen = update, true
	if wait := progressInterval - time.Since(p.last); wait > 0 {
		if p.pending == nil {
			p.pending = time.AfterFunc(wait, p.flush)
		}
		return
	}
	p.saveLocked(p.session.ctx)
}

func (p *progressWriter) flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.done {
		p.saveLocked(p.session.ctx)
	}
}

func (p *progressWriter) saveLocked(ctx context.Context) {
	if p.pending != nil {
		p.pending.Stop()
		p.pending = nil
	}
	p.last = time.Now()
	if err := p.manager.saveProgress(ctx, p.session.conn, p.id, p.latest); err != nil && !errors.Is(err, ErrConflict) {
		p.session.fail()
	}
}

// finish saves the final counts and stops later flushes, which would race the next stage on the lock connection.
func (p *progressWriter) finish(missing int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done = true
	if !p.seen || p.session.lost.Load() {
		if p.pending != nil {
			p.pending.Stop()
		}
		return
	}
	if missing > 0 {
		p.latest.MissingSegments = missing
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(p.session.ctx), persistTimeout)
	defer cancel()
	p.saveLocked(ctx)
}

func validReleaseID(id string) bool {
	if id == "" || len(id) > maxReleaseIDBytes {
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

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
