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

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/media"
	"github.com/IvanPopov200/Constellarr/backend/internal/transferpolicy"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

var (
	ErrNotFound           = errors.New("downloads: not found")
	ErrConflict           = errors.New("downloads: conflict")
	ErrNotConfigured      = errors.New("downloads: source is not configured")
	ErrInvalid            = errors.New("downloads: invalid input")
	ErrPreviouslyFailed   = errors.New("the download failed before; retry it with override")
	ErrReleaseUnavailable = errors.New("downloads: release unavailable")
	logger                = applog.New("downloads")
)

var nonReleaseFailurePatterns = []string{
	"usenet source is not configured",
	"no news server is enabled",
	"every enabled server is a backup",
	"no provider hosts are configured",
	"password is required when a username is set",
	"tls handshake failed",
	"authentication failed",
	"provider quota exceeded",
	"provider did not respond in time",
	"could not reach the provider",
	"provider request failed",
	"the server did not answer",
	"bittorrent client could not start",
	"par2 command line tool is not available",
	"par2 verify failed to run",
	"par2 repair failed to run",
	"download directory is invalid",
	"download directory is not valid",
	"download directory could not be created",
	"download directory contains a symbolic link",
	"download input directory",
	"download output directory",
	"download output is not available",
	"download output file could not be written",
	"download media file could not be read",
	"extraction directory is not valid",
	"extraction directory could not be prepared",
	"create download dir",
	"create cache dir",
	"cache write failed",
	"cached part ",
	"the disk is full",
	"no space left",
	"transfer progress could not be saved",
	"could not allocate a temporary output name",
	"database operation failed",
	"database error",
	"permission denied",
	"read-only file system",
	"input/output error",
}

// ShouldFallback reports whether a download failure is tied to the release itself rather than provider, config, or local storage issues.
func ShouldFallback(message string) bool {
	lower := strings.ToLower(strings.TrimSpace(message))
	for _, needle := range nonReleaseFailurePatterns {
		if strings.Contains(lower, needle) {
			return false
		}
	}
	return true
}

const (
	statusQueued      = "queued"
	statusDownloading = "downloading"
	statusPaused      = "paused"
	statusCancelled   = "cancelled"
	statusFailed      = "failed"
	statusCompleted   = "completed"

	maxListLimit = 200
	maxGUIDBytes = 128
	// maxReleaseIDBytes leaves room for the nzb_<indexer ID>_ namespace around the longest GUID.
	maxReleaseIDBytes = maxGUIDBytes + 32
	maxTitleRunes     = 300
	maxErrorRunes     = 300
	maxOutputNameLen  = 1024
	progressInterval  = time.Second
	claimPoll         = 2 * time.Second
	lockPoll          = 5 * time.Second
	reconnectDelay    = time.Second
	persistTimeout    = 3 * time.Second
	providerRetryMax  = 15 * time.Minute
)

// providerRetry is the first wait after the news servers fail a job; each further failure doubles it up to providerRetryMax.
var providerRetry = 30 * time.Second

// SearchAndGrabTimeout bounds the search and grabs of one request, so the client hears back while it still waits.
var SearchAndGrabTimeout = 45 * time.Second

// SearchAndGrab bounds a search-and-grab that starts now and leaves its response room to be written after that bound, however long the request took to arrive.
func SearchAndGrab(ctx context.Context) (context.Context, context.CancelFunc) {
	if log, ok := ctx.Value(failureLogKey{}).(*failureLog); ok && log.response != nil {
		_ = log.response.SetWriteDeadline(time.Now().Add(SearchAndGrabTimeout + 15*time.Second))
	}
	return context.WithTimeout(ctx, SearchAndGrabTimeout)
}

// grabContext lets a grab's client cancel it until its download commits; from then on only one bound, counted from that commit, ends it.
type grabContext struct {
	context.Context
	mu    sync.Mutex
	after context.Context
	stop  context.CancelFunc
}

type grabKey struct{}

// Grabbing returns the context for a grab that may commit a download, or ctx itself when it already belongs to one; done releases it.
func Grabbing(ctx context.Context) (grab context.Context, done func()) {
	if _, ok := ctx.Value(grabKey{}).(*grabContext); ok {
		return ctx, func() {}
	}
	g := &grabContext{Context: ctx}
	return g, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.stop != nil {
			g.stop()
		}
	}
}

// Committed detaches a grab from its client once its download is committed, so the queue entry, retry, and library link finish within the first commit's bound.
func Committed(ctx context.Context) {
	if g, ok := ctx.Value(grabKey{}).(*grabContext); ok {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.after == nil {
			g.after, g.stop = context.WithTimeout(context.WithoutCancel(g.Context), 10*time.Second)
		}
	}
}

func (g *grabContext) current() context.Context {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.after != nil {
		return g.after
	}
	return g.Context
}

func (g *grabContext) Deadline() (time.Time, bool) { return g.current().Deadline() }
func (g *grabContext) Done() <-chan struct{}       { return g.current().Done() }
func (g *grabContext) Err() error                  { return g.current().Err() }

func (g *grabContext) Value(key any) any {
	if key == (grabKey{}) {
		return g
	}
	return g.current().Value(key)
}

// coordinatorLock names the per-database lock that lets one manager at a time run the Usenet queue.
const coordinatorLock = "downloads-coordinator"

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
	BytesPerSecond int64 `json:"bytesPerSecond"`
	// Step is the work going on beyond fetching articles, and StepPercent how much of it is done once that is known.
	Step        string       `json:"step,omitempty"`
	StepPercent *int         `json:"stepPercent,omitempty"`
	CreatedAt   time.Time    `json:"createdAt"`
	UpdatedAt   time.Time    `json:"updatedAt"`
	FinishedAt  *time.Time   `json:"finishedAt,omitempty"`
	Error       string       `json:"error,omitempty"`
	Files       []OutputFile `json:"files"`
	Link        *Link        `json:"link,omitempty"`
	// Replaced marks a failure whose library item was grabbed again later, so it no longer needs attention.
	Replaced bool `json:"replaced,omitempty"`
	// QueuePosition is the place a user gave the job; jobs without one follow in the order they were added.
	QueuePosition *int `json:"queuePosition,omitempty"`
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
	pool   *db.Pool
	root   string
	policy *transferpolicy.Controller

	configMu sync.RWMutex
	cfg      Config
	sources  []source
	torrents TorrentSource
	updateMu sync.Mutex

	healthMu sync.Mutex
	health   map[string]*health

	foundMu sync.Mutex
	found   map[string]foundRelease

	controlsMu sync.Mutex
	controls   map[string]*jobControl

	stepsMu sync.Mutex
	steps   map[string]step

	providerMu       sync.Mutex
	providerUntil    time.Time
	providerFailures int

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

func New(ctx context.Context, pool *db.Pool, cfg Config) (*Manager, error) {
	if pool == nil {
		return nil, errors.New("downloads: a database pool is required")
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
	schema, err := Migrate(ctx, pool)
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
	return &Manager{Schema: schema, pool: pool, root: root, policy: policy, cfg: cfg, sources: sources, health: map[string]*health{}, controls: map[string]*jobControl{}, steps: map[string]step{}, wake: make(chan struct{}, 1)}, nil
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
	if !validRelease(releaseID, title) {
		return Job{}, ErrInvalid
	}
	ctx, done := Grabbing(ctx)
	defer done()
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
		Committed(ctx)
		return m.saveTorrent(ctx, job, releaseID)
	}
	nzb, err := m.fetchNZB(ctx, releaseID)
	if err != nil {
		logger.Warn("NZB fetch failed", "release", releaseID, "title", title, "error", err)
		return Job{}, err
	}
	id := rand.Text()
	job, err := m.insertJob(ctx, m.pool, id, releaseID, title, nzb)
	if errors.Is(err, ErrConflict) {
		return m.jobByRelease(ctx, m.pool, releaseID)
	}
	// A cancel can land after the insert commits, so the grab carries on whenever the job exists.
	Committed(ctx)
	if err != nil {
		if stored, lookupErr := m.jobByID(ctx, m.pool, id); lookupErr == nil {
			return stored, nil
		}
		return Job{}, err
	}
	logger.Info("usenet download queued", "job", job.ID, "title", job.Title, "nzb_bytes", len(nzb))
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
		job, err = m.saveTorrent(ctx, live, job.ReleaseID)
	} else {
		m.dropIntent(id)
		job, err = m.requeueJob(ctx, m.pool, id)
		m.retryProvider()
	}
	if err == nil {
		logger.Info("download retried", "job", job.ID, "protocol", job.Protocol, "title", job.Title)
		// Library syncs run now, so a failed grab reads pending again before a quick retry can finish.
		m.NotifyFinished()
	}
	return job, err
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
		release, err := m.coordinationLock(ctx)
		if err != nil {
			return
		}
		session := m.holdLock(ctx, release)
		m.runQueue(session)
		session.close()
		if !sleep(ctx, reconnectDelay) {
			return
		}
	}
}

// coordinationLock waits until this manager is the only one running the queue for its database.
func (m *Manager) coordinationLock(ctx context.Context) (func(), error) {
	for {
		release, held, err := db.TryLock(ctx, m.pool, coordinatorLock)
		if err == nil && held {
			return release, nil
		}
		if !sleep(ctx, lockPoll) {
			return nil, ctx.Err()
		}
	}
}

func (m *Manager) holdLock(ctx context.Context, release func()) *lockSession {
	runCtx, cancel := context.WithCancel(ctx)
	return &lockSession{conn: m.pool, ctx: runCtx, cancel: cancel, release: release}
}

// lockSession is one tenure of the coordinator lock; a storage failure ends it so the queue restarts from the database.
type lockSession struct {
	conn    *db.Pool
	ctx     context.Context
	cancel  context.CancelFunc
	release func()
	lost    atomic.Bool
}

func (s *lockSession) fail() {
	if s.lost.CompareAndSwap(false, true) {
		s.cancel()
	}
}

func (s *lockSession) close() {
	s.cancel()
	s.release()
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
		if !m.policy.Allowed() || m.providerWait() > 0 {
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
	// Until this run reports its own figures, its steps carry those of the last one.
	progress.latest = usenet.Progress{DownloadedBytes: job.BytesDone, TotalBytes: job.BytesTotal}
	setStep := func(name string, done, total int64) {
		if jobCtx.Err() == nil {
			m.setStep(progress.transfer(), name, done, total)
		}
	}
	cfg.Usenet.OnStep = setStep
	defer func() { m.setStep(progress.transfer(), "", 0, 0) }()
	logger.Info("usenet job started", "job", job.ID, "title", job.Title)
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
			m.downloadFailed(session, job, result, safeError(err, cfg), err)
		}
		return
	}
	m.retryProvider()
	outputDir, ok := m.jobDir(job.ID, "output")
	if !ok {
		m.recordFailure(session, job.ID, "download directory is invalid")
		return
	}
	if m.waitForSpace(session, job.ID, workspace, size, m.checkSpace(jobCtx, workspace, size)) {
		return
	}
	repaired := false
	setStage := func(stage string) {
		switch {
		case stage == "repairing":
			repaired = true
			usenet.ForgetJoined(inputDir)
		case stage == "extracting" && repaired:
			usenet.KeepJoined(inputDir, result)
		}
		if jobCtx.Err() != nil {
			return
		}
		logger.Debug("usenet job stage", "job", job.ID, "stage", stage)
		// A stop that races the stage write must not look like a storage failure.
		err := m.setStatus(jobCtx, session.conn, job.ID, stage)
		if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, context.Canceled) {
			session.fail()
		}
	}
	report := func(stage string, done, total int64) {
		if total == 0 {
			setStage(stage)
		}
		setStep(stage, done, total)
	}
	files, err := media.Process(jobCtx, inputDir, outputDir, result.MissingSegments, report)
	// When articles pass yEnc CRC yet fail PAR2 verify (or the initial volume lacked file descriptions), fetch deferred recovery volumes and retry.
	if result.DeferredPAR2 && (errors.Is(err, media.ErrInsufficientRecovery) || errors.Is(err, media.ErrPAR2Unreadable)) {
		logger.Info("retrying with deferred PAR2 recovery volumes", "job", job.ID, "title", job.Title, "reason", err)
		setStage(statusDownloading)
		cfg.Usenet.IncludePAR2 = true
		recoveryProgress := &progressWriter{manager: m, session: session, id: job.ID}
		result, err = usenet.Download(jobCtx, nzb, inputDir, cfg.Usenet, recoveryProgress.report)
		recoveryProgress.finish(result.MissingSegments)
		if err == nil {
			if m.waitForSpace(session, job.ID, workspace, size, m.checkSpace(jobCtx, workspace, size)) {
				return
			}
			files, err = media.Process(jobCtx, inputDir, outputDir, result.MissingSegments, report)
		}
	}
	if err != nil {
		if session.ctx.Err() != nil {
			return
		}
		if jobCtx.Err() != nil {
			m.stopForControl(session, job.ID, control)
			return
		}
		// A retry after a failure starts from the parts, in case the joined files were at fault.
		usenet.ForgetJoined(inputDir)
		if !m.waitForSpace(session, job.ID, workspace, size, err) {
			m.downloadFailed(session, job, result, safeError(err, cfg), err)
		}
		return
	}
	outputs, err := outputFiles(job.ID, outputDir, files)
	if err != nil {
		logger.Error("usenet job outputs invalid", "job", job.ID, "title", job.Title, "error", err)
		m.recordFailure(session, job.ID, err.Error())
		return
	}
	// A paused or cancelled row is not the worker's to overwrite.
	if err := m.complete(session.ctx, session.conn, job.ID, outputs); err == nil {
		logger.Info("usenet job completed", "job", job.ID, "title", job.Title, "files", len(outputs), "missing_segments", result.MissingSegments)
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

// downloadFailed fails a job for good unless the news servers failed it: then it stays queued and the Usenet queue waits, a little longer each time.
func (m *Manager) downloadFailed(session *lockSession, job Job, result usenet.Result, message string, err error) {
	if !usenet.Unavailable(err) {
		logger.Error("usenet job failed", "job", job.ID, "title", job.Title, "missing_segments", result.MissingSegments, "message", message, "error", err)
		m.recordFailure(session, job.ID, message)
		return
	}
	if err := m.requeueHeld(session.ctx, session.conn, job.ID, message); err != nil {
		if !errors.Is(err, ErrConflict) {
			session.fail()
		}
		return
	}
	m.providerMu.Lock()
	m.providerFailures++
	wait := min(providerRetry<<min(m.providerFailures-1, 10), providerRetryMax)
	m.providerUntil = time.Now().Add(wait)
	m.providerMu.Unlock()
	logger.Warn("usenet queue is waiting for the news servers", "job", job.ID, "title", job.Title, "retry_in", wait.String(), "message", message, "error", err)
}

func (m *Manager) providerWait() time.Duration {
	m.providerMu.Lock()
	defer m.providerMu.Unlock()
	return time.Until(m.providerUntil)
}

// retryProvider ends the wait for the news servers, after they served a job or once something changed that may have fixed them.
func (m *Manager) retryProvider() {
	m.providerMu.Lock()
	m.providerUntil, m.providerFailures = time.Time{}, 0
	m.providerMu.Unlock()
}

func (m *Manager) recordFailure(session *lockSession, id, message string) {
	if err := m.failJob(session.ctx, session.conn, id, message); err != nil {
		if !errors.Is(err, ErrConflict) {
			session.fail()
		}
		return
	}
	// Wake library automation immediately only for release-specific failures so provider or disk outages do not burn candidates.
	if ShouldFallback(message) {
		m.NotifyFinished()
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

	// mu serializes saves so an older update never lands after a newer one.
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

func (p *progressWriter) transfer() events.Transfer {
	p.mu.Lock()
	defer p.mu.Unlock()
	return progressTransfer(p.id, p.latest)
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
	// A busy database only delays the figures: ending the session over one would restart the transfer, and the next update saves them.
	if err := p.manager.saveProgress(ctx, p.session.conn, p.id, p.latest); err != nil && !errors.Is(err, ErrConflict) {
		logger.Debug("transfer progress was not saved", "job", p.id, "error", err)
	}
}

// finish saves the final counts and stops later flushes, which would race the next stage.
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

// Downloadable reports whether Add accepts the release, so searches can reject what a grab would refuse.
func Downloadable(release indexer.Release) bool {
	return validRelease(release.ID, release.Title)
}

func validRelease(releaseID, title string) bool {
	title = strings.TrimSpace(title)
	return validReleaseID(strings.TrimSpace(releaseID)) && title != "" && utf8.RuneCountInString(title) <= maxTitleRunes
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
