package torrents

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/cardigann"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

const (
	defaultListenPort = 51413
	engineLockPoll    = 2 * time.Second
)

type Options struct {
	Directory     string
	Testing       bool
	ListenPort    int
	Policy        Policy
	OnImportReady func()
}

type Service struct {
	pool          *db.Pool
	directory     string
	root          string
	testing       bool
	onImportReady func()

	configMu     sync.RWMutex
	cfg          Settings
	sourceLimits map[string]seedLimits

	feedMu      sync.Mutex
	feed        cachedFeed
	definitions *cardigann.Catalog
	cardigann   *cardigann.Executor

	engineMu      sync.Mutex
	publicClient  *torrent.Client
	privateClient *torrent.Client
	engineErr     string
	clientErr     bool

	policy        Policy
	sharedLimiter bool

	downloadLimiter *rate.Limiter
	uploadLimiter   *rate.Limiter
	httpClient      *http.Client
	results         *resultCache

	runsMu sync.Mutex
	runs   map[string]*jobRun
	// jobLocks holds a channel per job whose attach, resume or drop is in flight; it closes when that work ends.
	jobLocksMu sync.Mutex
	jobLocks   map[string]chan struct{}

	intentsMu sync.Mutex
	intents   map[string]jobIntent

	processMu      sync.Mutex
	processCancels map[string]processWorker

	started  atomic.Bool
	cancelMu sync.Mutex
	cancel   context.CancelFunc
	release  func()
	workers  sync.WaitGroup
	wake     chan struct{}

	processingActive atomic.Int64
}

// jobIntent records pause and cancel requests that must survive a concurrent torrent attach.
type jobIntent struct {
	paused    bool
	cancelled bool
}

// New creates the torrent service; downloads migrations must have created the torrent tables.
func New(ctx context.Context, pool *db.Pool, options Options) (*Service, error) {
	if pool == nil {
		return nil, errors.New("torrents: a database pool is required")
	}
	directory := strings.TrimSpace(options.Directory)
	if directory == "" {
		return nil, errors.New("torrents: a download directory is required")
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return nil, errors.New("torrents: the download directory is invalid")
	}
	root := filepath.Join(directory, "torrents")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, errors.New("torrents: the download directory could not be created")
	}
	service := &Service{
		pool: pool, directory: directory, root: root, testing: options.Testing, onImportReady: options.OnImportReady,
		runs: make(map[string]*jobRun), intents: make(map[string]jobIntent), wake: make(chan struct{}, 1),
		jobLocks:        make(map[string]chan struct{}),
		processCancels:  make(map[string]processWorker),
		downloadLimiter: rate.NewLimiter(rate.Inf, 1<<20), uploadLimiter: rate.NewLimiter(rate.Inf, 1<<20),
		httpClient:  boundedHTTPClient(),
		results:     newResultCache(),
		definitions: cardigann.NewCatalog(cardigann.CatalogOptions{DataDir: directory}),
		cardigann:   &cardigann.Executor{AllowLoopback: options.Testing},
	}
	if usablePolicy(options.Policy) {
		service.policy = options.Policy
		// The policy owns the shared download limiter; torrent settings must not touch it.
		if limiter := options.Policy.Limiter(); limiter != nil {
			service.downloadLimiter, service.sharedLimiter = limiter, true
		}
	}
	if err := service.checkSchema(ctx, pool); err != nil {
		return nil, err
	}
	cfg, found, err := loadSettings(ctx, pool)
	if err != nil {
		return nil, err
	}
	if !found {
		cfg = Settings{
			ListenPort: defaultListenPort, DHTEnabled: true, PEXEnabled: true,
			MaxActiveJobs: 3, SeedRatioLimit: 1,
			PrivateSeedRatio: defaultPrivateSeedRatio, PrivateSeedMinutes: defaultPrivateSeedMinutes,
		}
		if options.ListenPort > 0 && options.ListenPort <= 65535 {
			cfg.ListenPort = options.ListenPort
		}
	}
	service.cfg = cfg
	service.applyRuntimeSettings(cfg)
	if err := service.loadSourceLimits(ctx); err != nil {
		return nil, err
	}
	return service, nil
}

func (s *Service) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !s.started.CompareAndSwap(false, true) {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancelMu.Lock()
	s.cancel = cancel
	s.cancelMu.Unlock()
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		if !s.engineLock(runCtx) {
			return
		}
		// Transfers and seeding interrupted by the previous exit start again instead of staying idle.
		if err := s.requeueRunning(runCtx, s.pool); err != nil {
			s.setEngineError(err.Error())
		}
		if err := s.resumeProcessing(runCtx, s.pool); err != nil {
			s.setEngineError(err.Error())
		}
		s.coordinate(runCtx)
	}()
}

// engineLock waits until this service is the only torrent engine for its database; Close releases it.
func (s *Service) engineLock(ctx context.Context) bool {
	for {
		release, held, err := db.TryLock(ctx, s.pool, "torrent-engine")
		if err == nil && held {
			s.cancelMu.Lock()
			s.release = release
			s.cancelMu.Unlock()
			return true
		}
		if err != nil {
			s.setEngineError(storeError("lock torrent engine", err).Error())
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(engineLockPoll):
		}
	}
}

func (s *Service) Close() {
	s.cancelMu.Lock()
	cancel := s.cancel
	s.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.workers.Wait()
	s.cancelMu.Lock()
	release := s.release
	s.release = nil
	s.cancelMu.Unlock()
	// Another engine may take over only once this one has saved and dropped every run.
	if release != nil {
		defer release()
	}
	ctx, cancelTimeout := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelTimeout()
	for _, run := range s.runList() {
		if err := run.store.flush(ctx); err != nil {
			s.setEngineError(safeRunError(err))
		}
		piecesDone, bits := run.store.completed()
		_ = s.saveProgress(ctx, s.pool, run.job.ID, run.tor.BytesCompleted(), run.uploaded(run.tor.Stats()),
			piecesDone, bits, run.seedSeconds(time.Now()))
		run.tor.Drop()
	}
	s.closeClients()
}

func (s *Service) coordinate(ctx context.Context) {
	s.tick(ctx)
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(ctx)
		case <-s.wake:
			s.tick(ctx)
		}
	}
}

func (s *Service) wakeEngine() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type AddInput struct {
	Magnet    string
	Torrent   []byte
	Filename  string
	Source    string
	SourceID  string
	ReleaseID string
	Title     string
	// Private is a tracker-feed hint that pins the job away from DHT and PEX from the first attach.
	Private bool
}

func (s *Service) Add(ctx context.Context, input AddInput) (Job, error) {
	magnet := strings.TrimSpace(input.Magnet)
	hasTorrent := len(input.Torrent) != 0
	switch {
	case magnet != "" && hasTorrent:
		return Job{}, ErrInvalid
	case magnet == "" && !hasTorrent:
		return Job{}, ErrInvalid
	}
	source := input.Source
	if source != sourceMagnet && source != sourceFile && source != sourceTorznab {
		if hasTorrent {
			source = sourceFile
		} else {
			source = sourceMagnet
		}
	}
	job := storedJob{}
	job.Source = source
	job.SourceID = strings.TrimSpace(input.SourceID)
	job.ReleaseID = strings.TrimSpace(input.ReleaseID)
	job.Title = strings.TrimSpace(input.Title)
	if utf8.RuneCountInString(job.Title) > maxNameRunes || len(job.ReleaseID) > 200 {
		return Job{}, ErrInvalid
	}
	if hasTorrent {
		meta, hash, err := loadMetainfo(input.Torrent)
		if err != nil {
			return Job{}, err
		}
		info, err := meta.UnmarshalInfo()
		if err != nil {
			return Job{}, invalid("the torrent file has no readable metadata")
		}
		job.InfoHash = hash
		job.Name = sanitizeDisplayName(info.BestName())
		job.metainfo = input.Torrent
		job.Private = input.Private || privateFromMetainfo(&info)
		if job.Title == "" {
			job.Title = job.Name
		}
	} else {
		hash, err := parseMagnet(magnet)
		if err != nil {
			return Job{}, err
		}
		job.InfoHash = hash
		job.magnet = magnet
		job.Private = input.Private
		if job.Private && !magnetHasTrackers(magnet) {
			return Job{}, invalid("a private magnet needs its tracker; supply the torrent file instead")
		}
		if job.Title == "" {
			job.Title = magnetDisplayName(magnet)
		}
		if job.Title == "" {
			job.Title = hash
		}
	}
	if existing, err := s.jobByInfoHash(ctx, s.pool, job.InfoHash); err == nil {
		return s.liveJob(existing), nil
	} else if !errors.Is(err, ErrNotFound) {
		return Job{}, err
	}
	job.ID = rand.Text()
	if filename := strings.TrimSpace(input.Filename); filename != "" && job.Name == "" {
		if name := sanitizeDisplayName(filename); name != "" {
			job.Name = name
		}
	}
	created, err := s.insertJob(ctx, s.pool, job)
	if errors.Is(err, ErrConflict) {
		existing, err := s.jobByInfoHash(ctx, s.pool, job.InfoHash)
		if err != nil {
			return Job{}, err
		}
		return s.liveJob(existing), nil
	}
	// A cancel can land after the insert commits, so a grab carries on whenever the torrent exists.
	downloads.Committed(ctx)
	if err != nil {
		if created, err = s.jobByID(ctx, s.pool, job.ID); err != nil {
			return Job{}, err
		}
	}
	logger.Info("torrent queued", "job", created.ID, "title", created.Title, "source", created.Source)
	if !s.policyAllowed() {
		reason := s.holdReason()
		if err := s.setQueuedReason(ctx, s.pool, created.ID, reason); err != nil {
			s.setEngineError(err.Error())
		} else {
			created.Error = reason
		}
	}
	s.wakeEngine()
	return s.liveJob(created), nil
}

func magnetDisplayName(magnet string) string {
	values, err := url.ParseQuery(strings.TrimPrefix(magnet, "magnet:?"))
	if err != nil {
		return ""
	}
	return sanitizeDisplayName(values.Get("dn"))
}

func sanitizeDisplayName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if utf8.RuneCountInString(name) > maxNameRunes {
		name = string([]rune(name)[:maxNameRunes])
	}
	return name
}

// List returns unfinished torrents, including pending imports or extractions and failures not grabbed again, plus limit finished ones.
func (s *Service) List(ctx context.Context, limit int) ([]Job, error) {
	if limit < 1 || limit > maxHistoryLimit {
		return nil, invalid("limit must be between 1 and " + strconv.Itoa(maxHistoryLimit))
	}
	jobs, err := s.linkedJobs(ctx, "true", `status NOT IN ('completed', 'failed', 'cancelled')
		OR (status = 'completed' AND `+downloads.LinkPending+`)
		OR (status = 'failed' AND NOT EXISTS (SELECT 1 FROM downloads WHERE downloads.id = torrent_jobs.id AND `+downloads.Regrabbed+`))
		OR torrent_jobs.id IN (SELECT job_id FROM torrent_processing WHERE state IN ('pending', 'running'))
		OR torrent_jobs.id IN (SELECT id FROM torrent_jobs WHERE status IN ('completed', 'failed', 'cancelled')
			ORDER BY coalesce(completed_at, updated_at) DESC, id DESC LIMIT ?1)`, limit)
	if err != nil {
		return nil, err
	}
	states, err := s.processingByJob(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	for index := range jobs {
		jobs[index] = s.liveJob(jobs[index])
		if row, ok := states[jobs[index].ID]; ok {
			jobs[index].Processing = row.public()
		}
	}
	return jobs, nil
}

// JobByInfoHash finds the job for a torrent wherever it sits in the list.
func (s *Service) JobByInfoHash(ctx context.Context, hash string) (Job, error) {
	return s.jobByInfoHash(ctx, s.pool, strings.ToLower(hash))
}

func (s *Service) Get(ctx context.Context, id string) (Detail, error) {
	jobs, err := s.linkedJobs(ctx, "link_job = ?1", `torrent_jobs.id = ?1`, id)
	if err != nil {
		return Detail{}, err
	}
	if len(jobs) == 0 {
		return Detail{}, ErrNotFound
	}
	job := s.liveJob(jobs[0])
	detail := Detail{Job: job, Peers: []Peer{}}
	if row, err := s.loadProcessing(ctx, s.pool, id); err == nil {
		detail.Job.Processing = row.public()
		if row.state == processCompleted && (job.Status == statusSeeding || job.Status == statusCompleted) {
			detail.Extracted = row.files
			readyFiles(job.ID, detail.Extracted)
		}
	}
	if run := s.run(id); run != nil {
		detail.Peers = peersOf(run)
	}
	return detail, nil
}

func (s *Service) liveJob(job Job) Job {
	s.applySeedRule(&job)
	if job.Files == nil {
		job.Files = []File{}
	}
	if job.Status == statusCompleted || job.Status == statusSeeding {
		readyFiles(job.ID, job.Files)
	}
	if job.Status == statusCompleted {
		// Older rows could retain the last periodic byte count even after every piece was verified.
		job.BytesDone, job.PiecesDone = job.BytesTotal, job.PiecesTotal
		return job
	}
	run := s.run(job.ID)
	if run == nil {
		return job
	}
	tor := run.torrent()
	if tor == nil {
		return job
	}
	stats := tor.Stats()
	job.BytesDone = tor.BytesCompleted()
	job.Uploaded = run.uploaded(stats)
	// A magnet has no piece information until its metadata arrives.
	// Length and NumPieces read the info without its lock, so they come from the locked Info copy.
	if info := tor.Info(); info != nil {
		if length := info.TotalLength(); length > 0 {
			job.BytesTotal = length
			job.Ratio = ratioOf(job.Uploaded, length)
		}
		if pieces := info.NumPieces(); pieces > 0 {
			job.PiecesTotal = pieces
			job.PiecesDone = stats.PiecesComplete
		}
	}
	run.mu.Lock()
	job.DownloadRate, job.UploadRate = int64(run.downRate), int64(run.upRate)
	run.mu.Unlock()
	job.SeedingElapsed = run.seedSeconds(time.Now())
	if job.DownloadRate > 0 && job.BytesTotal > job.BytesDone {
		job.ETASeconds = (job.BytesTotal - job.BytesDone) / job.DownloadRate
	}
	job.Peers = stats.ActivePeers + stats.PendingPeers
	job.Seeds = stats.ConnectedSeeders
	if job.Status != statusCompleted && job.Status != statusSeeding {
		liveFiles(tor, job.Files)
	}
	return job
}

func liveFiles(tor *torrent.Torrent, files []File) {
	byName := make(map[string]*torrent.File, len(files))
	info := tor.Info()
	if info == nil {
		return
	}
	for _, file := range tor.Files() {
		byName[safeFilePath(info, file.FileInfo())] = file
	}
	for index := range files {
		if file := byName[files[index].Name]; file != nil {
			files[index].Done = file.BytesCompleted()
		}
	}
}

func readyFiles(id string, files []File) {
	for i := range files {
		files[i].Done = files[i].Size
		files[i].URL = torrentFileURL(id, files[i].Name)
	}
}

func torrentFileURL(id, name string) string {
	return "/api/v1/torrents/" + url.PathEscape(id) + "/file?name=" + url.QueryEscape(name)
}

func peersOf(run *jobRun) []Peer {
	tor := run.torrent()
	if tor == nil {
		return []Peer{}
	}
	conns := tor.PeerConns()
	peers := make([]Peer, 0, len(conns))
	pieces := 0
	if info := tor.Info(); info != nil {
		pieces = info.NumPieces()
	}
	for _, conn := range conns {
		peer := Peer{Address: conn.RemoteAddr.String(), Direction: "outgoing", Client: clientName(conn)}
		if conn.Discovery == torrent.PeerSourceIncoming {
			peer.Direction = "incoming"
		}
		if pieces > 0 {
			peer.Progress = float64(conn.PeerPieces().GetCardinality()) / float64(pieces)
		}
		peers = append(peers, peer)
	}
	return peers
}

func clientName(conn *torrent.PeerConn) string {
	if value, ok := conn.PeerClientName.Load().(string); ok {
		return sanitizeDisplayName(value)
	}
	return ""
}

func ratioOf(uploaded, downloaded int64) float64 {
	if downloaded <= 0 {
		return 0
	}
	value := float64(uploaded) / float64(downloaded)
	if math.IsInf(value, 0) || math.IsNaN(value) {
		return 0
	}
	return value
}

// lockJob serializes work on one job and gives up when ctx ends; the returned func releases it.
func (s *Service) lockJob(ctx context.Context, id string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.jobLocksMu.Lock()
		busy, held := s.jobLocks[id]
		if !held {
			done := make(chan struct{})
			s.jobLocks[id] = done
			s.jobLocksMu.Unlock()
			return func() {
				s.jobLocksMu.Lock()
				delete(s.jobLocks, id)
				s.jobLocksMu.Unlock()
				close(done)
			}, nil
		}
		s.jobLocksMu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// markPauseIntent records a pause before any status write so a concurrently attached torrent cannot miss it.
func (s *Service) markPauseIntent(id string, paused bool) {
	s.intentsMu.Lock()
	defer s.intentsMu.Unlock()
	intent := s.intents[id]
	intent.paused = paused
	s.storeIntentLocked(id, intent)
}

func (s *Service) pausedByIntent(id string) bool {
	s.intentsMu.Lock()
	defer s.intentsMu.Unlock()
	return s.intents[id].paused
}

// markCancelIntent records a cancel before any status write so a concurrent attach cannot revive the job.
func (s *Service) markCancelIntent(id string, cancelled bool) {
	s.intentsMu.Lock()
	defer s.intentsMu.Unlock()
	intent := s.intents[id]
	intent.cancelled = cancelled
	s.storeIntentLocked(id, intent)
}

func (s *Service) cancelledByIntent(id string) bool {
	s.intentsMu.Lock()
	defer s.intentsMu.Unlock()
	return s.intents[id].cancelled
}

func (s *Service) storeIntentLocked(id string, intent jobIntent) {
	if intent == (jobIntent{}) {
		delete(s.intents, id)
		return
	}
	s.intents[id] = intent
}

func (s *Service) Pause(ctx context.Context, id string) (Job, error) {
	if s.cancelledByIntent(id) {
		return Job{}, ErrConflict
	}
	// The job lock keeps a recheck or attach from requeueing the job after the pause is saved.
	unlock, err := s.lockJob(ctx, id)
	if err != nil {
		return Job{}, err
	}
	defer unlock()
	if run := s.run(id); run != nil {
		if s.pauseRun(ctx, run) {
			return s.liveJob(run.snapshot().Job), nil
		}
		// Unless a cancel won, the engine dropped the run during its step and the stored job decides.
		if s.cancelledByIntent(id) {
			return Job{}, ErrConflict
		}
	}
	job, err := s.jobByID(ctx, s.pool, id)
	if err != nil {
		return Job{}, err
	}
	switch job.Status {
	case statusPaused:
		return job, nil
	case statusQueued, statusMetadata, statusChecking, statusDownloading, statusSeeding:
	default:
		return Job{}, ErrConflict
	}
	s.markPauseIntent(id, true)
	if err := s.setStatusWhen(ctx, s.pool, id, statusPaused, "", statusCancelled); err != nil {
		s.markPauseIntent(id, false)
		return Job{}, err
	}
	job.Status, job.Error = statusPaused, ""
	return job, nil
}

// pauseRun pauses a still-attached, uncancelled run after its in-flight engine step so that step cannot restart seeding.
func (s *Service) pauseRun(ctx context.Context, run *jobRun) bool {
	run.step.Lock()
	defer run.step.Unlock()
	if s.run(run.job.ID) != run {
		return false
	}
	run.mu.Lock()
	if run.cancelled {
		run.mu.Unlock()
		return false
	}
	run.paused = true
	run.job.Status, run.job.Error, run.job.UpdatedAt = statusPaused, "", time.Now()
	// A paused torrent is not seeding, so its time no longer counts toward the seed time.
	if !run.seedingAt.IsZero() {
		run.seedBase += int64(time.Since(run.seedingAt).Seconds())
		run.seedingAt = time.Time{}
	}
	run.mu.Unlock()
	if tor := run.torrent(); tor != nil {
		tor.DisallowDataDownload()
		tor.DisallowDataUpload()
	}
	if err := s.setStatusWhen(ctx, s.pool, run.job.ID, statusPaused, "", statusCancelled); err != nil {
		s.setEngineError(err.Error())
	}
	return true
}

func (s *Service) Resume(ctx context.Context, id string) (Job, error) {
	// An attach in flight may already have read a pause, so the resume waits for it and acts on the attached run.
	unlock, err := s.lockJob(ctx, id)
	if err != nil {
		return Job{}, err
	}
	defer unlock()
	job, err := s.jobByID(ctx, s.pool, id)
	if err != nil {
		return Job{}, err
	}
	if job.Status == statusCancelled || s.cancelledByIntent(id) {
		return s.resumeCancelled(ctx, job)
	}
	retried := s.retryProcessing(ctx, id)
	if run := s.run(id); run != nil {
		run.mu.Lock()
		paused := run.paused
		run.mu.Unlock()
		if !paused && job.Status != statusPaused {
			if retried {
				// The extraction retry was accepted even though the transfer is still seeding.
				current := s.liveJob(run.snapshot().Job)
				current.Processing = &Processing{State: processPending}
				return current, nil
			}
			return Job{}, ErrConflict
		}
		s.markPauseIntent(id, false)
		run.mu.Lock()
		run.paused = false
		run.mu.Unlock()
		if tor := run.torrent(); tor != nil {
			tor.AllowDataDownload()
			tor.AllowDataUpload()
		}
		s.setRunStatus(ctx, run, statusDownloading, "")
		return s.liveJob(run.snapshot().Job), nil
	}
	switch job.Status {
	case statusPaused, statusCompleted, statusFailed:
	case statusQueued:
		return job, nil
	default:
		return Job{}, ErrConflict
	}
	s.markPauseIntent(id, false)
	if job.Status == statusFailed {
		s.markCancelIntent(id, false)
		if _, err := s.pool.Exec(ctx, `UPDATE torrent_jobs SET error = '' WHERE id = ?1`, id); err != nil {
			return Job{}, storeError("resume job", err)
		}
		job.Error = ""
	}
	if err := s.queueUnlessCancelled(ctx, s.pool, id); err != nil {
		return Job{}, err
	}
	job.Status = statusQueued
	s.wakeEngine()
	return job, nil
}

// resumeCancelled requeues a cancelled job; cancelled jobs never restart without this explicit request.
func (s *Service) resumeCancelled(ctx context.Context, job Job) (Job, error) {
	s.markCancelIntent(job.ID, false)
	s.markPauseIntent(job.ID, false)
	s.retryProcessing(ctx, job.ID)
	// The guard in startRun keeps a cancel that races this requeue from being lost.
	if err := s.setStatus(ctx, s.pool, job.ID, statusQueued, ""); err != nil {
		return Job{}, err
	}
	job.Status, job.Error = statusQueued, ""
	s.wakeEngine()
	return job, nil
}

// Reorder puts the listed jobs first in the queue, in the given order; queued ones start in it as slots free up.
func (s *Service) Reorder(ctx context.Context, ids []string) error {
	if len(ids) == 0 || len(ids) > maxReorder {
		return invalid("list between 1 and " + strconv.Itoa(maxReorder) + " torrents")
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE torrent_jobs SET queue_position = (SELECT min(key) FROM json_each(?1) WHERE value = torrent_jobs.id)
		 WHERE id IN (SELECT value FROM json_each(?1))`, jsonList(ids)); err != nil {
		return storeError("reorder jobs", err)
	}
	events.Publish(events.Torrents, "")
	return nil
}

// Cancel stops a job's transfer and extraction without deleting its files; resume is the only way back.
func (s *Service) Cancel(ctx context.Context, id string) (Job, error) {
	job, err := s.jobByID(ctx, s.pool, id)
	if err != nil {
		return Job{}, err
	}
	if job.Status == statusCancelled || s.cancelledByIntent(id) {
		return job, nil
	}
	s.markCancelIntent(id, true)
	s.markPauseIntent(id, false)
	s.cancelProcessing(id)
	if run := s.run(id); run != nil {
		run.mu.Lock()
		run.cancelled = true
		run.mu.Unlock()
		if tor := run.torrent(); tor != nil {
			tor.DisallowDataDownload()
			tor.DisallowDataUpload()
		}
		s.persistRunNow(run)
		s.detachRun(run)
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
	defer cancel()
	if err := s.setStatus(writeCtx, s.pool, id, statusCancelled, ""); err != nil {
		return Job{}, err
	}
	job.Status, job.Error = statusCancelled, ""
	return job, nil
}

// Reject stops a torrent and marks it failed so library automation blocklists its release and tries another when automatic downloads are on.
func (s *Service) Reject(ctx context.Context, id string) (Job, error) {
	unlock, err := s.lockJob(ctx, id)
	if err != nil {
		return Job{}, err
	}
	defer unlock()
	job, err := s.jobByID(ctx, s.pool, id)
	if err != nil {
		return Job{}, err
	}
	if job.Status == statusFailed {
		return job, nil
	}
	if job.Status == statusCompleted || job.Status == statusSeeding {
		return Job{}, ErrConflict
	}
	s.markCancelIntent(id, true)
	s.markPauseIntent(id, false)
	s.cancelProcessing(id)
	if run := s.run(id); run != nil {
		run.mu.Lock()
		run.cancelled = true
		run.mu.Unlock()
		if tor := run.torrent(); tor != nil {
			tor.DisallowDataDownload()
			tor.DisallowDataUpload()
		}
		s.persistRunNow(run)
		s.detachRun(run)
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
	defer cancel()
	const reason = "release rejected by user"
	if err := s.setStatus(writeCtx, s.pool, id, statusFailed, reason); err != nil {
		return Job{}, err
	}
	s.markCancelIntent(id, false)
	job.Status, job.Error = statusFailed, reason
	if s.onImportReady != nil {
		s.onImportReady()
	}
	return job, nil
}

// Recheck clears verified pieces and requeues the job so the engine hashes the data again.
func (s *Service) Recheck(ctx context.Context, id string) (Job, error) {
	unlock, err := s.lockJob(ctx, id)
	if err != nil {
		return Job{}, err
	}
	defer unlock()
	job, err := s.jobByID(ctx, s.pool, id)
	if err != nil {
		return Job{}, err
	}
	if job.Status == statusCancelled {
		return Job{}, ErrConflict
	}
	if run := s.run(id); run != nil {
		s.detachRun(run)
	}
	// A cancel that lands mid-recheck must win over the requeue below.
	tag, err := s.pool.Exec(ctx, `UPDATE torrent_jobs SET pieces_done = 0, piece_bits = X'', status = ?2,
		error = '', seeding_started_at = NULL, updated_at = `+db.Now+` WHERE id = ?1 AND status <> ?3`,
		id, statusQueued, statusCancelled)
	if err != nil {
		return Job{}, storeError("recheck job", err)
	}
	if tag.RowsAffected() == 0 {
		return Job{}, ErrConflict
	}
	events.Publish(events.Torrents, id)
	job.Status, job.PiecesDone = statusQueued, 0
	s.markPauseIntent(id, false)
	s.wakeEngine()
	return job, nil
}

// UpdateLimits sets a job's own seed limits; nil follows its source and then the defaults.
func (s *Service) UpdateLimits(ctx context.Context, id string, ratio *float64, minutes *int) (Job, error) {
	if err := validLimits(ratio, minutes); err != nil {
		return Job{}, err
	}
	job, err := s.saveSeedLimits(ctx, s.pool, id, ratio, minutes)
	if err != nil {
		return Job{}, err
	}
	if run := s.run(id); run != nil {
		run.mu.Lock()
		run.job.ratioOverride, run.job.minutesOverride = ratio, minutes
		run.mu.Unlock()
	}
	return s.liveJob(job), nil
}

// Delete removes a job; downloaded files are kept unless removeFiles is set.
func (s *Service) Delete(ctx context.Context, id string, removeFiles bool) (bool, error) {
	// Only a delete holding this lock removes the row, so a row read under it cannot belong to a replaced torrent.
	unlock, err := s.lockJob(ctx, id)
	if err != nil {
		return false, err
	}
	defer unlock()
	job, err := s.jobByID(ctx, s.pool, id)
	if err != nil {
		return false, err
	}
	if run := s.run(id); run != nil {
		s.detachRun(run)
	}
	s.markPauseIntent(id, false)
	s.markCancelIntent(id, false)
	// A cancelled job is never re-attached or re-extracted, so nothing writes its files again if the row stays.
	if err := s.setStatus(ctx, s.pool, id, statusCancelled, ""); err != nil {
		return false, err
	}
	if done := s.cancelProcessing(id); done != nil {
		<-done
	}
	removed := false
	if removeFiles {
		dir, err := s.dataDir(job.InfoHash)
		if err != nil {
			return false, err
		}
		if err := s.removeDataDir(dir); err != nil {
			return false, err
		}
		if err := s.removeProcessedDir(job.InfoHash); err != nil {
			return false, err
		}
		removed = true
	}
	if err := s.deleteJob(ctx, s.pool, id); err != nil {
		return removed, err
	}
	return removed, nil
}

// AddPeers attaches explicit peer addresses to a running job; used by tests and advanced setups.
func (s *Service) AddPeers(ctx context.Context, id string, addrs []string) error {
	return s.addPeers(ctx, id, addrs)
}

func (s *Service) Health(ctx context.Context) Health {
	health := Health{OK: true, Started: s.started.Load()}
	settings := s.Settings()
	health.DHTEnabled, health.PEXEnabled = settings.DHTEnabled, settings.PEXEnabled
	health.ListenPort = s.livePort()
	health.ActiveJobs = len(s.runList())
	if queued, err := s.countJobs(ctx, s.pool, statusQueued); err == nil {
		health.QueuedJobs = queued
	} else {
		health.OK = false
	}
	if failed, err := s.countJobs(ctx, s.pool, statusFailed); err == nil {
		health.FailedJobs = failed
	} else {
		health.OK = false
	}
	if extracting, err := s.countProcessing(ctx); err == nil {
		health.ProcessingJobs = extracting
	} else {
		health.OK = false
	}
	if message := s.engineError(); message != "" {
		health.OK, health.Error = false, message
	}
	return health
}
