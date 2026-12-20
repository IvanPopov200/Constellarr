package subtitles

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/apierr"
	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/holds"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const (
	defaultScanMinutes   = 1440
	defaultSearchHours   = 6
	defaultRetryMinutes  = 60
	defaultCutoffScore   = 60
	defaultUpgradeDays   = 7
	maxUpgradeDays       = 30
	defaultProviderSecs  = 20
	maxProviders         = 8
	maxProfileLanguages  = 8
	maxProfiles          = 32
	wantedLimit          = 50
	maxWantedLimit       = 200
	maxQuotaEvents       = 200
	SchedulerInterval    = 30 * time.Second
	jobWriteTimeout      = 30 * time.Second
	scanTimeout          = 5 * time.Minute
	scanBatchSize        = 50
	scanWritePause       = 150 * time.Millisecond
	scanProbeLimit       = 50
	probeRetryAfter      = 24 * time.Hour
	defaultSyncTimeout   = 600
	defaultAITimeoutSecs = 120
	defaultAutoDaily     = 20
	// autoTranslateAfter is the number of empty automatic searches before a missing language is machine translated.
	autoTranslateAfter = 3
	sourceTranslated   = "translated"
)

var profileIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Options wires the subtitle service to the movie and TV catalogs.
type Options struct {
	Movies *movies.Service
	TV     *tv.Service
	// Catalog overrides the movie and TV adapters.
	Catalog Catalog
	// Translator overrides the configured OpenAI-compatible client, for a shared AI provider.
	Translator Translator
	Logger     *slog.Logger
}

// Service owns subtitle inventory, providers, jobs, and automation.
type Service struct {
	pool    *db.Pool
	store   *Store
	catalog Catalog
	logger  *slog.Logger

	translatorMu sync.RWMutex
	translator   Translator

	providerMu   sync.Mutex
	providerStat map[string]ProviderStatus

	jobsMu sync.Mutex
	jobs   map[string]context.CancelFunc

	// Only serialize publication with moves and removals, never the probe itself.
	libraryMu sync.Mutex
	// searchMu keeps scheduled and import-triggered searches from picking the same wanted row.
	searchMu sync.Mutex

	lastScan    atomic.Int64
	scanRunning atomic.Bool
	wake        chan struct{}

	startOnce sync.Once
	cancel    context.CancelFunc
	workers   sync.WaitGroup

	scansMu sync.Mutex
	scans   sync.WaitGroup
	closed  bool
	runCtx  context.Context
}

// New creates the subtitle service and seeds its configuration and default language profile.
func New(ctx context.Context, pool *db.Pool, opts Options) (*Service, error) {
	if pool == nil {
		return nil, errors.New("subtitles: a database pool is required")
	}
	store, err := NewStore(ctx, pool, defaultConfig())
	if err != nil {
		return nil, err
	}
	catalog := opts.Catalog
	if catalog == nil {
		if opts.Movies == nil && opts.TV == nil {
			return nil, errors.New("subtitles: the movie or TV service is required")
		}
		catalog = NewCatalog(opts.Movies, opts.TV)
	}
	logger := opts.Logger
	if logger == nil {
		logger = applog.New("subtitles")
	}
	return &Service{
		pool:         pool,
		store:        store,
		catalog:      catalog,
		logger:       logger,
		translator:   opts.Translator,
		providerStat: map[string]ProviderStatus{},
		jobs:         map[string]context.CancelFunc{},
		wake:         make(chan struct{}, 1),
	}, nil
}

// SetTranslator installs a shared AI translation provider; nil restores the configured client.
func (s *Service) SetTranslator(translator Translator) {
	s.translatorMu.Lock()
	s.translator = translator
	s.translatorMu.Unlock()
}

// Start launches the durable job worker and the recurring search scheduler.
func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.scansMu.Lock()
		s.runCtx = runCtx
		s.scansMu.Unlock()
		s.cancel = cancel
		if recovered, err := s.store.RecoverJobs(runCtx); err != nil {
			s.logger.Error("subtitles: could not recover jobs", "error", err)
		} else if recovered > 0 {
			s.logger.Info("subtitles: requeued interrupted jobs", "count", recovered)
		}
		s.workers.Add(1)
		go func() {
			defer s.workers.Done()
			s.loop(runCtx)
		}()
		s.wakeup()
	})
}

// Close stops the worker, the scheduler, tracked scans, and any running helper process.
func (s *Service) Close() {
	s.scansMu.Lock()
	s.closed = true
	s.scansMu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	s.workers.Wait()
	s.scans.Wait()
	s.jobsMu.Lock()
	for _, cancel := range s.jobs {
		cancel()
	}
	s.jobsMu.Unlock()
}

func (s *Service) wakeup() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) loop(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
		s.tick(ctx)
		timer.Reset(SchedulerInterval)
	}
}

func (s *Service) tick(ctx context.Context) {
	if err := ctx.Err(); err != nil {
		return
	}
	if jobs, err := s.store.Jobs(ctx, 5, true); err == nil {
		for _, job := range jobs {
			if job.Status == "queued" {
				s.execute(ctx, job)
				return
			}
		}
	} else if ctx.Err() == nil {
		s.logger.Error("subtitles: job queue could not be read", "error", err)
	}
	_ = operations.TrackJob("subtitles", func() error { return s.schedule(ctx) })
}

func (s *Service) schedule(ctx context.Context) error {
	cfg, err := s.store.Config(ctx)
	if err != nil || !cfg.Enabled {
		return err
	}
	last := time.Unix(s.lastScan.Load(), 0)
	if last.IsZero() || time.Since(last) >= time.Duration(cfg.ScanMinutes)*time.Minute {
		if s.beginScan() {
			_, err := s.scan(ctx)
			s.scanRunning.Store(false)
			if err != nil {
				s.logger.Error("subtitles: scheduled scan failed", "error", err)
				return err
			}
		}
	}
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	cfg.Providers = cfg.automaticProviders()
	if !s.autoSearchReady(ctx, cfg) {
		return nil
	}
	due, err := s.store.DueWanted(ctx, 10)
	if err != nil {
		s.logger.Error("subtitles: wanted queue could not be read", "error", err)
		return err
	}
	for _, item := range due {
		if ctx.Err() != nil {
			return nil
		}
		s.autoSearchItem(ctx, cfg, item)
	}
	s.searchUpgrades(ctx, cfg)
	return nil
}

// Title-only providers cannot qualify for unattended downloads, so avoid crawling them on library scans.
func (cfg Config) automaticProviders() []Provider {
	return slices.DeleteFunc(slices.Clone(cfg.Providers), func(item Provider) bool {
		kind, _ := providerType(item.Type)
		return kind.manualOnly
	})
}

// autoSearchReady reports whether automatic provider searches may run now.
func (s *Service) autoSearchReady(ctx context.Context, cfg Config) bool {
	if !cfg.AutoSearch {
		return false
	}
	// A running migration adopts live library folders; nothing writes sidecars there until the user finishes it.
	if migrating, err := holds.Active(ctx, s.pool); err != nil || migrating {
		return false
	}
	if _, paused := s.allPaused(ctx, cfg, ""); paused {
		return false
	}
	return len(s.configuredProviders(cfg, "")) > 0
}

// Scan reconciles stored sidecars and wanted rows with the files on disk.
func (s *Service) Scan(ctx context.Context) (ScanSummary, error) {
	if !s.beginScan() {
		return ScanSummary{}, fmt.Errorf("%w: a subtitle scan is already running", ErrConflict)
	}
	defer s.scanRunning.Store(false)
	return s.scan(ctx)
}

// beginScan claims the single scan slot shared by the API and the scheduler.
func (s *Service) beginScan() bool { return s.scanRunning.CompareAndSwap(false, true) }

// launchScan runs one tracked background scan under the service context so a restore can drain it.
func (s *Service) launchScan() error {
	if !s.beginScan() {
		return fmt.Errorf("%w: a subtitle scan is already running", ErrConflict)
	}
	err := s.track(scanTimeout, func(ctx context.Context) {
		defer s.scanRunning.Store(false)
		if _, err := s.scan(ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Error("subtitles: manual scan failed", "error", err)
		}
	})
	if err != nil {
		s.scanRunning.Store(false)
	}
	return err
}

// track runs fn in the background under the service context; Close cancels and waits for it.
func (s *Service) track(timeout time.Duration, fn func(context.Context)) error {
	s.scansMu.Lock()
	defer s.scansMu.Unlock()
	if s.closed {
		return fmt.Errorf("%w: subtitles are shutting down", ErrUnavailable)
	}
	base := s.runCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, timeout)
	s.scans.Add(1)
	go func() {
		defer s.scans.Done()
		defer cancel()
		fn(ctx)
	}()
	return nil
}

func (s *Service) scan(ctx context.Context) (ScanSummary, error) {
	summary := ScanSummary{}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return summary, err
	}
	profiles, err := s.store.Profiles(ctx)
	if err != nil {
		return summary, err
	}
	inventory, err := s.store.Inventory(ctx)
	if err != nil {
		return summary, err
	}
	stored, err := s.store.Wanted(ctx)
	if err != nil {
		return summary, err
	}
	videos, err := s.catalog.Videos(ctx)
	if err != nil {
		return summary, err
	}
	var tracks map[string]trackRecord
	probesLeft := scanProbeLimit
	canProbe := probeAvailable(cfg.Sync.FFmpegPath)
	if cfg.EmbeddedSubtitles || (cfg.AI.Enabled && cfg.AI.AutoTranslate) || slices.ContainsFunc(profiles, func(p Profile) bool { return p.SkipAudioLanguages }) {
		if tracks, err = s.store.Tracks(ctx); err != nil {
			return summary, err
		}
	}
	pending, wrote := []scanChange{}, false
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		if wrote {
			// A waiting writer's busy handler sleeps up to 100ms between retries; pausing longer guarantees it a turn.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(scanWritePause):
			}
		}
		if err := s.store.ApplyScan(ctx, pending); err != nil {
			return err
		}
		pending, wrote = pending[:0], true
		return nil
	}
	for _, video := range videos {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		summary.Videos++
		records, err := diskSidecars(video)
		if err != nil {
			// A missing or unreadable directory keeps the previous inventory instead of dropping it.
			continue
		}
		summary.Sidecars += len(records)
		key := videoKey(video.Kind, video.ID)
		withStoredOrigin(records, inventory[key])
		var embedded []Sidecar
		var audio []string
		var probed *trackRecord
		profile := titleProfile(profiles, cfg, video.profileID)
		tracksAffectWanted := cfg.EmbeddedSubtitles || profile.SkipAudioLanguages
		probePending := tracksAffectWanted && canProbe
		if tracksAffectWanted || (cfg.AI.Enabled && cfg.AI.AutoTranslate) {
			abs := sidecarAbsPath(video, video.Path)
			if info, err := videoFileInfo(video); err == nil {
				record, ok := tracks[key]
				current := ok && record.current(abs, info)
				if !current && canProbe && probesLeft > 0 {
					probesLeft--
					record, _ = probeTracks(ctx, cfg.Sync.FFmpegPath, video, abs, info)
					current = true
					if ctx.Err() != nil {
						return summary, ctx.Err()
					}
					probed = &record
				}
				if current {
					probePending = false
					audio = audioLanguages(record.Streams)
					if cfg.EmbeddedSubtitles {
						embedded = embeddedSidecars(record.Streams)
					}
				}
			}
		}
		rows := wantedRows(profile, slices.Concat(records, embedded), audio, probePending, video.importedAt)
		for _, row := range rows {
			if row.Status == "wanted" {
				summary.Wanted++
			}
		}
		if probed == nil && sameSidecars(records, inventory[key]) && sameWanted(rows, stored[key]) {
			continue
		}
		pending = append(pending, scanChange{
			Kind: video.Kind, VideoID: video.ID, StoredSidecars: inventory[key], StoredWanted: stored[key],
			Sidecars: records, Wanted: rows, Tracks: probed,
		})
		if len(pending) >= scanBatchSize {
			if err := flush(); err != nil {
				return summary, err
			}
		}
	}
	if err := flush(); err != nil {
		return summary, err
	}
	// Read before listing titles so state recorded for a title added mid-scan is never taken for an orphan.
	tracked, err := s.store.TrackedVideos(ctx)
	if err != nil {
		return summary, err
	}
	titles, err := s.catalog.Titles(ctx)
	if err != nil {
		return summary, err
	}
	orphans := []videoRef{}
	for _, ref := range tracked {
		if ids, listed := titles[ref.Kind]; listed && !ids[ref.ID] {
			orphans = append(orphans, ref)
		}
	}
	if len(orphans) > 0 {
		if err := s.store.ForgetVideos(ctx, orphans); err != nil {
			return summary, err
		}
	}
	s.lastScan.Store(time.Now().Unix())
	return summary, nil
}

// withStoredOrigin carries the recorded source and digest of unchanged files, so a machine translation is still told apart.
func withStoredOrigin(records, stored []Sidecar) {
	for i, record := range records {
		if j := slices.IndexFunc(stored, func(item Sidecar) bool { return item.Path == record.Path && item.Size == record.Size }); j >= 0 {
			records[i].Source, records[i].downloadDigest = stored[j].Source, stored[j].downloadDigest
		}
	}
}

// diskSidecars lists the subtitle files beside a video as root-relative records.
func diskSidecars(video Video) ([]Sidecar, error) {
	found, err := ListSidecars(video.rootPath, video.Path)
	if err != nil {
		return nil, err
	}
	records := make([]Sidecar, 0, len(found))
	for _, file := range found {
		rel := file.Name
		if dir := path.Dir(video.Path); dir != "." {
			rel = dir + "/" + file.Name
		}
		records = append(records, Sidecar{
			Kind: video.Kind, VideoID: video.ID, Path: rel, Language: file.Language,
			Format: string(file.Format), Forced: file.Forced, HI: file.HI,
			Source: "scan", Size: file.Size, UpdatedAt: time.Now().UTC(),
		})
	}
	return records, nil
}

// VideosImported reconciles imported or replaced files and searches their wanted languages in the background.
func (s *Service) VideosImported(_ context.Context, kind string, ids []string) {
	err := s.track(scanTimeout, func(ctx context.Context) {
		ready := make([]string, 0, len(ids))
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			if err := s.reconcileVideo(ctx, kind, id); err != nil {
				if ctx.Err() == nil && !errors.Is(err, ErrNotFound) {
					s.logger.Warn("subtitles: imported video could not be reconciled", "kind", kind, "id", id, "error", err)
				}
				continue
			}
			ready = append(ready, id)
		}
		s.searchVideos(ctx, kind, ready)
	})
	if err != nil {
		s.logger.Warn("subtitles: imported videos were left to the next scan", "error", err)
	}
}

// reconcileVideo refreshes one video's sidecars, embedded tracks and wanted rows, and makes its wanted rows due now.
func (s *Service) reconcileVideo(ctx context.Context, kind, id string) error {
	cfg, err := s.store.Config(ctx)
	if err != nil || !cfg.Enabled {
		return err
	}
	video, err := s.catalog.Video(ctx, kind, id)
	if err != nil {
		return err
	}
	profile, err := s.videoProfile(ctx, cfg, video)
	if err != nil {
		return err
	}
	var tracks *trackRecord
	if (cfg.EmbeddedSubtitles || profile.SkipAudioLanguages || (cfg.AI.Enabled && cfg.AI.AutoTranslate)) && probeAvailable(cfg.Sync.FFmpegPath) {
		if info, err := videoFileInfo(video); err == nil {
			abs := sidecarAbsPath(video, video.Path)
			record, ok, err := s.store.VideoTracks(ctx, kind, id)
			if err != nil {
				return err
			}
			if !ok || !record.current(abs, info) {
				record, _ = probeTracks(ctx, cfg.Sync.FFmpegPath, video, abs, info)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				tracks = &record
			}
		}
	}
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	current, err := s.catalog.Video(ctx, kind, id)
	if err != nil {
		return err
	}
	if current.RootID != video.RootID || current.Path != video.Path || current.Size != video.Size {
		return ErrConflict
	}
	records, err := diskSidecars(current)
	if err != nil {
		return err
	}
	if err := s.store.SaveImport(ctx, kind, id, records, tracks); err != nil {
		return err
	}
	if err := s.reconcileWanted(ctx, kind, id); err != nil {
		return err
	}
	// Earlier attempts were made for the previous file.
	return s.store.ResetWanted(ctx, kind, id)
}

// searchVideos runs the automatic search for the due wanted rows of the given videos.
func (s *Service) searchVideos(ctx context.Context, kind string, ids []string) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	cfg, err := s.store.Config(ctx)
	cfg.Providers = cfg.automaticProviders()
	if err != nil || !cfg.Enabled || !s.autoSearchReady(ctx, cfg) {
		return
	}
	for _, id := range ids {
		rows, err := queryWanted(ctx, s.store.pool, `WHERE video_kind = ?1 AND video_id = ?2 AND status IN ('wanted', 'translated')
			AND (next_attempt_at IS NULL OR next_attempt_at <= ?3)`, kind, id, s.store.now().UTC())
		if err != nil {
			return
		}
		for _, item := range rows[videoKey(kind, id)] {
			if ctx.Err() != nil {
				return
			}
			s.autoSearchItem(ctx, cfg, item)
		}
	}
}

// VideosMoved points stored sidecars and probe results at the renamed library files.
func (s *Service) VideosMoved(ctx context.Context, kind string, moves []movies.FileMove) {
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	for _, move := range moves {
		if err := s.store.MoveSidecars(ctx, kind, move.ID, move.From, move.To); err != nil {
			s.logger.Warn("subtitles: renamed sidecars could not be recorded", "kind", kind, "id", move.ID, "error", err)
		}
	}
}

// SubtitleProfileChanged recomputes the wanted languages of videos whose title changed its subtitle selection; videos without a file are skipped.
func (s *Service) SubtitleProfileChanged(ctx context.Context, kind string, ids []string) {
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	for _, id := range ids {
		if err := s.reconcileWanted(ctx, kind, id); err != nil && !errors.Is(err, ErrNotFound) {
			s.logger.Warn("subtitles: wanted languages were left to the next scan", "kind", kind, "id", id, "error", err)
		}
	}
	// Publish once per profile edit, even for a series with hundreds of episodes.
	if len(ids) > 0 {
		// Languages the old selection could not find are worth searching again under the new one.
		if err := s.store.ResetWanted(ctx, kind, ids...); err != nil {
			s.logger.Warn("subtitles: searches keep their earlier backoff", "kind", kind, "error", err)
		}
		events.Publish(events.Subtitles, "")
	}
}

// VideosRemoved forgets the subtitle state of deleted titles; files on disk are untouched.
func (s *Service) VideosRemoved(ctx context.Context, kind string, ids []string) {
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	refs := make([]videoRef, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, videoRef{Kind: kind, ID: id})
	}
	if err := s.store.ForgetVideos(ctx, refs); err != nil {
		s.logger.Warn("subtitles: removed videos could not be forgotten", "kind", kind, "error", err)
	}
}

// announcer records a saved subtitle on its title and asks Jellyfin to rescan.
type announcer interface {
	Announce(ctx context.Context, video Video, message string)
}

// announce runs in the background so a slow Jellyfin never holds up a job or request.
func (s *Service) announce(video Video, message string) {
	if target, ok := s.catalog.(announcer); ok {
		_ = s.track(jobWriteTimeout, func(ctx context.Context) { target.Announce(ctx, video, message) })
	}
}

// reconcileWanted updates one video's wanted rows immediately after a sidecar or profile change.
func (s *Service) reconcileWanted(ctx context.Context, kind, id string) error {
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return err
	}
	video, err := s.catalog.Video(ctx, kind, id)
	if err != nil {
		return err
	}
	profile, err := s.videoProfile(ctx, cfg, video)
	if err != nil {
		return err
	}
	inventory, err := querySidecars(ctx, s.pool, `WHERE video_kind = ?1 AND video_id = ?2`, kind, id)
	if err != nil {
		return err
	}
	sidecars := inventory[videoKey(kind, id)]
	var streams []Stream
	pending := false
	if cfg.EmbeddedSubtitles || profile.SkipAudioLanguages {
		var current bool
		streams, current, err = s.currentStreams(ctx, video)
		if err != nil {
			return err
		}
		pending = !current && probeAvailable(cfg.Sync.FFmpegPath)
		if cfg.EmbeddedSubtitles {
			sidecars = append(sidecars, embeddedSidecars(streams)...)
		}
	}
	return s.store.ReplaceWanted(ctx, kind, id, wantedRows(profile, sidecars, audioLanguages(streams), pending, video.importedAt))
}

func (s *Service) currentStreams(ctx context.Context, video Video) ([]Stream, bool, error) {
	record, stored, err := s.store.VideoTracks(ctx, video.Kind, video.ID)
	if err != nil || !stored {
		return nil, false, err
	}
	info, err := videoFileInfo(video)
	if err != nil || !record.current(sidecarAbsPath(video, video.Path), info) {
		return nil, false, nil
	}
	return record.Streams, true, nil
}

// probeTracks probes one video file and records the outcome, a failure included.
func probeTracks(ctx context.Context, ffmpegPath string, video Video, path string, info os.FileInfo) (trackRecord, error) {
	streams, err := ProbeStreams(ctx, ffmpegPath, path)
	record := trackRecord{
		Kind: video.Kind, VideoID: video.ID, Path: path, Size: info.Size(),
		ModTime: info.ModTime().UnixNano(), Streams: streams, ProbedAt: time.Now().UTC(),
	}
	if err != nil {
		record.Error = err.Error()
	}
	return record, err
}

// embeddedSidecars lists the variants that embedded subtitle tracks with a recognised language satisfy.
func embeddedSidecars(streams []Stream) []Sidecar {
	out := []Sidecar{}
	for _, stream := range streams {
		if language, ok := NormalizeLanguage(stream.Language); ok && stream.Type == "subtitle" {
			out = append(out, Sidecar{Language: language, Forced: stream.Forced, HI: stream.HI})
		}
	}
	return out
}

// audioLanguages lists the recognised languages of a video's audio tracks; untagged tracks match nothing.
func audioLanguages(streams []Stream) []string {
	out := []string{}
	for _, stream := range streams {
		if language, ok := NormalizeLanguage(stream.Language); ok && stream.Type == "audio" {
			base, _, _ := strings.Cut(language, "-")
			out = append(out, base)
		}
	}
	return out
}

// titleProfile resolves a title's subtitle selection; an empty or unknown one follows the default, and none wants nothing.
func titleProfile(profiles []Profile, cfg Config, selection string) Profile {
	if selection == movies.NoSubtitles {
		return Profile{ID: movies.NoSubtitles}
	}
	for _, id := range []string{selection, cfg.DefaultProfileID} {
		if profile, ok := findProfile(profiles, id); ok {
			return profile
		}
	}
	if len(profiles) > 0 {
		return profiles[0]
	}
	return Profile{}
}

// wantedRows computes the wanted variants of one video from its profile, sidecars and audio languages.
func wantedRows(profile Profile, sidecars []Sidecar, audio []string, probePending bool, importedAt time.Time) []Wanted {
	variants := profileVariants(profile, audio)
	if len(variants) == 0 {
		return nil
	}
	languageOrder := []string{}
	satisfiedLanguages := map[string]bool{}
	for _, variant := range variants {
		if _, ok := satisfiedLanguages[variant.Code]; !ok {
			satisfiedLanguages[variant.Code] = false
			languageOrder = append(languageOrder, variant.Code)
		}
		if sidecarSatisfies(sidecars, variant) {
			satisfiedLanguages[variant.Code] = true
		}
	}
	// An untouched machine translation counts as present but leaves the variant open to a provider subtitle.
	written := slices.DeleteFunc(slices.Clone(sidecars), machineTranslated)
	cutoff := profile.Cutoff
	if cutoff <= 0 || cutoff > len(languageOrder) {
		cutoff = len(languageOrder)
	}
	covered := 0
	for _, language := range languageOrder {
		if satisfiedLanguages[language] {
			covered++
		}
	}
	cutoffReached := covered >= cutoff
	rows := make([]Wanted, 0, len(variants))
	for _, variant := range variants {
		row := Wanted{Language: variant.Code, Forced: variant.Forced, HI: variant.HearingImpaired == HearingRequire, Status: "wanted", importedAt: importedAt}
		switch {
		case sidecarSatisfies(written, variant):
			row.Status = "satisfied"
		case sidecarSatisfies(sidecars, variant):
			row.Status = sourceTranslated
		case cutoffReached:
			row.Status = "cutoff"
		case probePending:
			// Don't search providers until the current file has had its turn in the probe batch.
			row.Status = "pending"
		}
		rows = append(rows, row)
	}
	return rows
}

func sidecarSatisfies(sidecars []Sidecar, want LanguagePreference) bool {
	for _, sidecar := range sidecars {
		if sidecar.Language == "" || sidecar.Forced != want.Forced {
			continue
		}
		if !hearingAllows(want.HearingImpaired, sidecar.HI) {
			continue
		}
		if languageMatches(sidecar.Language, want.Code) {
			return true
		}
	}
	return false
}

// machineTranslated reports an automatic translation nobody has edited since it was saved.
func machineTranslated(sidecar Sidecar) bool {
	return sidecar.Source == sourceTranslated && sidecar.downloadDigest != ""
}

// hearingAllows reports whether a subtitle with or without hearing-impaired cues fits a preference.
func hearingAllows(preference Hearing, hi bool) bool {
	return !(preference == HearingRequire && !hi) && !(preference == HearingAvoid && hi)
}

// Older profiles and Bazarr can list the plain, forced and HI choices separately.
func mergeProfileLanguages(languages []LanguagePreference) []LanguagePreference {
	out := make([]LanguagePreference, 0, len(languages))
	index := map[string]int{}
	for _, item := range languages {
		if i, ok := index[item.Code]; ok {
			out[i].Forced = out[i].Forced || item.Forced
			if out[i].HearingImpaired == HearingAny {
				out[i].HearingImpaired = item.HearingImpaired
			}
			continue
		}
		index[item.Code] = len(out)
		out = append(out, item)
	}
	return out
}

func profileVariants(profile Profile, audio []string) []LanguagePreference {
	variants := make([]LanguagePreference, 0, len(profile.Languages))
	for _, item := range profile.Languages {
		base, _, _ := strings.Cut(item.Code, "-")
		if !profile.SkipAudioLanguages || !slices.Contains(audio, base) {
			plain := item
			plain.Forced = false
			variants = append(variants, plain)
		}
		// Forced subtitles cover foreign dialogue even when the audio language matches.
		if item.Forced {
			variants = append(variants, LanguagePreference{Code: item.Code, Forced: true, HearingImpaired: HearingAny})
		}
	}
	return variants
}

// Wanted pages the titles that miss a wanted language, for one kind or both.
func (s *Service) Wanted(ctx context.Context, kind string, limit, offset int) (WantedPage, error) {
	return s.store.WantedTitles(ctx, kind, limit, offset)
}

// Attention reports subtitles waiting for review and failed jobs that no later job replaced.
func (s *Service) Attention(ctx context.Context) (Attention, error) {
	return s.store.Attention(ctx)
}

func (s *Service) History(ctx context.Context, kind, id string, limit int) ([]HistoryEntry, error) {
	if kind != "" && kind != KindMovie && kind != KindEpisode {
		return nil, fmt.Errorf("%w: video kind must be movie or episode", ErrInvalid)
	}
	return s.store.History(ctx, kind, id, limit)
}

func (s *Service) Jobs(ctx context.Context, activeOnly bool, limit int) ([]Job, error) {
	return s.store.Jobs(ctx, limit, activeOnly)
}

func (s *Service) Job(ctx context.Context, id string) (Job, error) {
	if strings.TrimSpace(id) == "" || len(id) > 128 {
		return Job{}, fmt.Errorf("%w: job id is invalid", ErrInvalid)
	}
	return s.store.Job(ctx, id)
}

// CancelJob stops a queued or running job.
func (s *Service) CancelJob(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" || len(id) > 128 {
		return fmt.Errorf("%w: job id is invalid", ErrInvalid)
	}
	err := s.store.CancelJob(ctx, id)
	s.jobsMu.Lock()
	cancel := s.jobs[id]
	s.jobsMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return err
}

// Config returns the configuration with credentials removed.
func (s *Service) Config(ctx context.Context) (Config, error) {
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return Config{}, err
	}
	return configView(cfg), nil
}

// SetConfig validates and persists a configuration update.
func (s *Service) SetConfig(ctx context.Context, input Config) (Config, error) {
	next, err := normalizeConfig(input)
	if err != nil {
		return Config{}, err
	}
	saved, previous, err := s.store.SaveConfig(ctx, next)
	if err != nil {
		return Config{}, err
	}
	reconnected, added := []string{}, false
	s.providerMu.Lock()
	for _, before := range previous.Providers {
		if after, ok := findProvider(saved, before.ID); !ok || !after.sameSettings(before) {
			reconnected = append(reconnected, before.ID)
			delete(s.providerStat, before.ID)
		}
	}
	s.providerMu.Unlock()
	for _, after := range saved.automaticProviders() {
		before, ok := findProvider(previous, after.ID)
		added = added || (usableProvider(after) && (!ok || !usableProvider(before) || !after.sameSettings(before)))
	}
	if err := s.store.ForgetProviderPauses(ctx, reconnected); err != nil {
		s.logger.Warn("subtitles: provider pauses were kept", "error", err)
	}
	if saved.DefaultProfileID != previous.DefaultProfileID || saved.EmbeddedSubtitles != previous.EmbeddedSubtitles || saved.AI.AutoTranslate != previous.AI.AutoTranslate {
		s.lastScan.Store(0)
	}
	if added {
		err = s.store.RetryUnfound(ctx, nil)
	} else if saved.DefaultProfileID != previous.DefaultProfileID {
		err = s.store.RetryUnfound(ctx, new(""))
	}
	if err != nil {
		s.logger.Warn("subtitles: unfound languages keep their backoff", "error", err)
	}
	return configView(saved), nil
}

func defaultConfig() Config {
	return Config{
		Enabled:                true,
		AutoSearch:             true,
		AutoDownload:           true,
		AutoSync:               true,
		EmbeddedSubtitles:      true,
		ScanMinutes:            defaultScanMinutes,
		SearchIntervalHours:    defaultSearchHours,
		RetryMinutes:           defaultRetryMinutes,
		CutoffScore:            defaultCutoffScore,
		UpgradeDays:            defaultUpgradeDays,
		ProviderTimeoutSeconds: defaultProviderSecs,
		DefaultProfileID:       "default",
		Providers: []Provider{{
			ID: "opensubtitles", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles,
			Settings: map[string]string{"endpoint": openSubtitlesEndpoint}, Enabled: true,
		}},
		Sync: SyncConfig{
			TimeoutSeconds:         defaultSyncTimeout,
			MaxOffsetSeconds:       60,
			MinScore:               0,
			QualityMaxOffsetSecs:   30,
			MaxFramerateDeviation:  0.1,
			AudioReferenceSeconds:  3600,
			MaxEmbeddedStreamIndex: 64,
		},
		AI: AIConfig{
			TimeoutSeconds: defaultAITimeoutSecs,
			MaxTokens:      defaultMaxTokens,
			MaxRequests:    defaultMaxRequests,
			MaxTotalTokens: defaultTotalTokens,
			MaxCharacters:  defaultChunkChars,
			Temperature:    0.2,
			AutoDailyLimit: defaultAutoDaily,
		},
	}
}

func configView(cfg Config) Config {
	cfg.Providers = slices.Clone(cfg.Providers)
	for i, item := range cfg.Providers {
		if kind, ok := providerType(item.Type); ok {
			cfg.Providers[i] = kind.view(item)
		} else {
			cfg.Providers[i].Settings, cfg.Providers[i].SecretsSet = map[string]string{}, nil
		}
	}
	return cfg
}

func normalizeConfig(input Config) (Config, error) {
	cfg := input
	cfg.ScanMinutes = clamp(cfg.ScanMinutes, 5, 1440, defaultScanMinutes)
	cfg.SearchIntervalHours = clamp(cfg.SearchIntervalHours, 1, 168, defaultSearchHours)
	cfg.RetryMinutes = clamp(cfg.RetryMinutes, 5, 1440, defaultRetryMinutes)
	cfg.CutoffScore = clamp(cfg.CutoffScore, 0, 100, defaultCutoffScore)
	cfg.UpgradeDays = min(max(cfg.UpgradeDays, 0), maxUpgradeDays)
	cfg.ProviderTimeoutSeconds = clamp(cfg.ProviderTimeoutSeconds, 5, 120, defaultProviderSecs)
	cfg.DefaultProfileID = strings.TrimSpace(cfg.DefaultProfileID)
	if cfg.DefaultProfileID == movies.NoSubtitles || (cfg.DefaultProfileID != "" && !profileIDPattern.MatchString(cfg.DefaultProfileID)) {
		return Config{}, fmt.Errorf("%w: default profile id is invalid", ErrInvalid)
	}
	if cfg.Providers == nil {
		cfg.Providers = defaultConfig().Providers
	}
	if len(cfg.Providers) > maxProviders {
		return Config{}, fmt.Errorf("%w: at most %d providers are supported", ErrInvalid, maxProviders)
	}
	seen := map[string]bool{}
	normalized := make([]Provider, 0, len(cfg.Providers))
	for _, item := range cfg.Providers {
		item, err := normalizeProvider(item)
		if err != nil {
			return Config{}, err
		}
		if seen[item.ID] {
			return Config{}, fmt.Errorf("%w: provider id %q is used twice", ErrInvalid, item.ID)
		}
		seen[item.ID] = true
		normalized = append(normalized, item)
	}
	cfg.Providers = normalized
	if cfg.DefaultProfileID == "" {
		cfg.DefaultProfileID = "default"
	}
	cfg.Sync.HelperPath = strings.TrimSpace(cfg.Sync.HelperPath)
	cfg.Sync.FFmpegPath = strings.TrimSpace(cfg.Sync.FFmpegPath)
	cfg.Sync.TimeoutSeconds = clamp(cfg.Sync.TimeoutSeconds, 30, maxHelperTimeout, defaultSyncTimeout)
	cfg.Sync.MaxOffsetSeconds = clampFloat(cfg.Sync.MaxOffsetSeconds, 0, 600, 60)
	cfg.Sync.MinScore = clampFloat(cfg.Sync.MinScore, -1000, 1000, 0)
	cfg.Sync.QualityMaxOffsetSecs = clampFloat(cfg.Sync.QualityMaxOffsetSecs, 0, 600, 30)
	cfg.Sync.MaxFramerateDeviation = clampFloat(cfg.Sync.MaxFramerateDeviation, 0, 1, 0.1)
	cfg.Sync.AudioReferenceSeconds = clamp(cfg.Sync.AudioReferenceSeconds, 0, maxAudioSeconds, 3600)
	cfg.Sync.MaxEmbeddedStreamIndex = clamp(cfg.Sync.MaxEmbeddedStreamIndex, 0, maxStreamIndex, 64)
	cfg.Sync.VAD = strings.ToLower(strings.TrimSpace(cfg.Sync.VAD))
	if !allowedVAD[cfg.Sync.VAD] {
		return Config{}, fmt.Errorf("%w: unsupported VAD %q", ErrInvalid, cfg.Sync.VAD)
	}
	cfg.AI.TimeoutSeconds = clamp(cfg.AI.TimeoutSeconds, 10, 900, defaultAITimeoutSecs)
	cfg.AI.MaxTokens = clamp(cfg.AI.MaxTokens, 256, 16384, defaultMaxTokens)
	cfg.AI.MaxRequests = clamp(cfg.AI.MaxRequests, 1, 2000, defaultMaxRequests)
	cfg.AI.MaxTotalTokens = clamp(cfg.AI.MaxTotalTokens, 1000, 2_000_000, defaultTotalTokens)
	cfg.AI.MaxCharacters = clamp(cfg.AI.MaxCharacters, 500, maxChunkChars, defaultChunkChars)
	cfg.AI.Temperature = clampFloat(cfg.AI.Temperature, 0, 2, 0.2)
	cfg.AI.AutoDailyLimit = clamp(cfg.AI.AutoDailyLimit, 1, 1000, defaultAutoDaily)
	if !cfg.AI.Enabled {
		cfg.AI.AutoTranslate = false
	}
	return cfg, nil
}

// normalizeProvider validates one provider against its type's declaration; blank secrets stay blank for the caller to resolve.
func normalizeProvider(item Provider) (Provider, error) {
	item.Type = strings.ToLower(strings.TrimSpace(item.Type))
	kind, ok := providerType(item.Type)
	if !ok {
		return Provider{}, fmt.Errorf("%w: unsupported provider type %q", ErrInvalid, truncate(item.Type, 64))
	}
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "" {
		item.ID = kind.ID + "-" + strings.ToLower(rand.Text()[:6])
	}
	if !profileIDPattern.MatchString(item.ID) {
		return Provider{}, fmt.Errorf("%w: provider id %q is invalid", ErrInvalid, truncate(item.ID, 64))
	}
	item.Name = truncate(item.Name, 64)
	if item.Name == "" {
		item.Name = kind.Name
	}
	settings, err := kind.normalize(item.Settings)
	if err != nil {
		return Provider{}, err
	}
	item.Settings, item.SecretsSet = settings, nil
	if _, err := kind.open(item, nil); err != nil {
		return Provider{}, err
	}
	return item, nil
}

func clamp(value, low, high, fallback int) int {
	if value == 0 {
		return fallback
	}
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func clampFloat(value, low, high, fallback float64) float64 {
	if value == 0 {
		return fallback
	}
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

// Profiles lists language profiles.
func (s *Service) Profiles(ctx context.Context) ([]Profile, error) {
	return s.store.Profiles(ctx)
}

func normalizePreference(pref LanguagePreference) (LanguagePreference, error) {
	code, ok := NormalizeLanguage(pref.Code)
	if !ok {
		return LanguagePreference{}, fmt.Errorf("%w: unsupported language code %q", ErrInvalid, pref.Code)
	}
	pref.Code = code
	pref.HearingImpaired = cmp.Or(pref.HearingImpaired, HearingAny)
	switch pref.HearingImpaired {
	case HearingAny, HearingPrefer, HearingAvoid, HearingRequire:
		return pref, nil
	default:
		return LanguagePreference{}, fmt.Errorf("%w: hearing-impaired preference must be any, prefer, avoid or require", ErrInvalid)
	}
}

// SaveProfile validates and stores one language profile.
func (s *Service) SaveProfile(ctx context.Context, profile Profile) (Profile, error) {
	return s.saveProfile(ctx, profile, &profile.SkipAudioLanguages)
}

func (s *Service) saveProfile(ctx context.Context, profile Profile, skipAudio *bool) (Profile, error) {
	profiles, err := s.store.Profiles(ctx)
	if err != nil {
		return Profile{}, err
	}
	profile.ID = strings.TrimSpace(profile.ID)
	if profile.ID == "" {
		profile.ID = "profile-" + strings.ToLower(rand.Text()[:8])
	}
	if !profileIDPattern.MatchString(profile.ID) || profile.ID == movies.NoSubtitles {
		return Profile{}, fmt.Errorf("%w: profile id is invalid", ErrInvalid)
	}
	profile.Name = truncate(profile.Name, 64)
	if profile.Name == "" {
		profile.Name = "Subtitle profile"
	}
	if len(profile.Languages) > maxProfileLanguages {
		return Profile{}, fmt.Errorf("%w: at most %d languages are supported per profile", ErrInvalid, maxProfileLanguages)
	}
	languages := make([]LanguagePreference, 0, len(profile.Languages))
	for _, item := range profile.Languages {
		pref, err := normalizePreference(item)
		if err != nil {
			return Profile{}, err
		}
		languages = append(languages, pref)
	}
	if len(languages) == 0 {
		return Profile{}, fmt.Errorf("%w: add at least one language to the profile", ErrInvalid)
	}
	profile.Languages = mergeProfileLanguages(languages)
	profile.Cutoff = clamp(profile.Cutoff, 1, len(profile.Languages), len(profile.Languages))
	previous, exists := findProfile(profiles, profile.ID)
	profile.SkipAudioLanguages = !exists || previous.SkipAudioLanguages
	if skipAudio != nil {
		profile.SkipAudioLanguages = *skipAudio
	}
	if !exists && len(profiles) >= maxProfiles {
		return Profile{}, fmt.Errorf("%w: at most %d profiles are supported", ErrInvalid, maxProfiles)
	}
	saved, err := s.store.SaveProfile(ctx, profile)
	if err == nil && exists && (previous.Cutoff != profile.Cutoff || previous.SkipAudioLanguages != profile.SkipAudioLanguages || !slices.Equal(previous.Languages, profile.Languages)) {
		s.lastScan.Store(0)
		err = s.store.RetryUnfound(ctx, &profile.ID)
	}
	return saved, err
}

func findProfile(profiles []Profile, id string) (Profile, bool) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return Profile{}, false
}

// DeleteProfile removes a language profile that no movie or series selects.
func (s *Service) DeleteProfile(ctx context.Context, id string) error {
	return s.store.DeleteProfile(ctx, id)
}

// ProviderTypes lists the registered provider types in display order.
func (s *Service) ProviderTypes() []ProviderType {
	return providerTypes
}

// Providers reports provider health and quota without exposing credentials.
func (s *Service) Providers(ctx context.Context) ([]ProviderStatus, error) {
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return nil, err
	}
	pauses := s.providerPauses(ctx)
	statuses := make([]ProviderStatus, 0, len(cfg.Providers))
	for _, item := range cfg.Providers {
		kind, ok := providerType(item.Type)
		status := ProviderStatus{
			ProviderID: item.ID, Name: item.Name, Type: item.Type,
			Configured: ok && kind.missing(item.Settings) == "", Enabled: item.Enabled,
		}
		s.providerMu.Lock()
		if known, ok := s.providerStat[item.ID]; ok {
			status.LastError = known.LastError
			status.RateLimited = known.RateLimited
			status.QuotaRemaining = known.QuotaRemaining
			status.QuotaReset = known.QuotaReset
		}
		s.providerMu.Unlock()
		if pause, ok := pauses[item.ID]; ok {
			status.PausedUntil, status.PauseReason = &pause.Until, pause.Reason
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

// TestProviders checks each enabled provider with a bounded request.
func (s *Service) TestProviders(ctx context.Context) ([]ProviderTest, error) {
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return nil, err
	}
	results := []ProviderTest{}
	for _, item := range cfg.Providers {
		if !item.Enabled {
			continue
		}
		results = append(results, s.testProvider(ctx, cfg, item))
	}
	return results, nil
}

// TestProvider checks one unsaved provider without sending saved credentials to a different destination.
func (s *Service) TestProvider(ctx context.Context, draft Provider) (ProviderTest, error) {
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return ProviderTest{}, err
	}
	item, err := normalizeProvider(draft)
	if err != nil {
		return ProviderTest{}, err
	}
	return s.testProvider(ctx, cfg, item), nil
}

func (s *Service) testProvider(ctx context.Context, cfg Config, item Provider) ProviderTest {
	stored, ok := findProvider(cfg, item.ID)
	if kind, known := providerType(item.Type); ok && known && kind.sameConnection(item, stored) {
		item = kind.withSecrets(item, stored)
	}
	same := ok && item.sameSettings(stored)
	if same {
		if pause, paused := s.providerPauses(ctx)[item.ID]; paused {
			return ProviderTest{ProviderID: item.ID, Name: item.Name, Error: pausedMessage(item.Name, pause)}
		}
	}
	message, err := s.probeProvider(ctx, cfg, item)
	if same {
		if err != nil {
			s.noteProviderError(item.ID, err)
			s.pauseProvider(ctx, item.ID, err)
		} else {
			s.clearProviderError(item.ID, 0, "")
		}
	}
	return ProviderTest{ProviderID: item.ID, Name: item.Name, OK: err == nil, Message: truncate(message, 200), Error: publicError(err)}
}

func (s *Service) probeProvider(ctx context.Context, cfg Config, item Provider) (string, error) {
	provider, err := newProvider(item, s.providerClient())
	if err != nil {
		return "", err
	}
	kind, _ := providerType(item.Type)
	if label := kind.missing(item.Settings); label != "" {
		return "", fmt.Errorf("%w: add the %s %s", ErrNotConfigured, kind.Name, label)
	}
	testCtx, cancel := context.WithTimeout(ctx, time.Duration(clamp(cfg.ProviderTimeoutSeconds, 5, 120, defaultProviderSecs))*time.Second)
	defer cancel()
	return provider.Test(testCtx)
}

func (s *Service) providerClient() *http.Client {
	// Per-request contexts bound every provider call; this client only shares connection state.
	return &http.Client{}
}

// usableProvider reports whether a provider is enabled with every required setting.
func usableProvider(item Provider) bool {
	kind, ok := providerType(item.Type)
	return item.Enabled && ok && kind.missing(item.Settings) == ""
}

// configuredProviders builds the enabled, credentialled provider clients covering a video kind, in saved order; an empty kind takes all.
func (s *Service) configuredProviders(cfg Config, videoKind string) []provider {
	client := s.providerClient()
	out := []provider{}
	for _, item := range cfg.Providers {
		kind, _ := providerType(item.Type)
		if !usableProvider(item) || !kind.covers(videoKind) {
			continue
		}
		if provider, err := kind.open(item, client); err == nil {
			out = append(out, provider)
		}
	}
	return out
}

// pauseProvider keeps searches and downloads away from a provider that reported a quota or rate limit until it lifts:
// when the provider says, else an hour for a rate limit and the next UTC midnight for a quota.
func (s *Service) pauseProvider(ctx context.Context, id string, err error) {
	var limit *limitError
	if !errors.As(err, &limit) {
		return
	}
	now := s.store.now().UTC()
	pause := providerPause{Until: limit.reset, Reason: "rate limit reached"}
	if limit.kind == ErrQuota {
		pause.Reason = "daily limit reached"
	}
	if !pause.Until.After(now) && limit.wait > 0 {
		pause.Until = now.Add(limit.wait)
	}
	switch {
	case !pause.Until.After(now) && limit.kind == ErrQuota:
		pause.Until = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	case !pause.Until.After(now):
		pause.Until = now.Add(time.Hour)
	}
	if err := s.store.PauseProvider(ctx, id, pause); err != nil {
		s.logger.Warn("subtitles: provider pause was not saved", "provider", id, "error", err)
	}
}

// providerPauses lists the providers paused now; an unreadable table pauses none.
func (s *Service) providerPauses(ctx context.Context) map[string]providerPause {
	pauses, err := s.store.ProviderPauses(ctx)
	if err != nil {
		s.logger.Warn("subtitles: provider pauses could not be read", "error", err)
		return map[string]providerPause{}
	}
	return pauses
}

// allPaused reports whether every provider for a video kind is paused, and when the first one resumes.
func (s *Service) allPaused(ctx context.Context, cfg Config, videoKind string) (time.Time, bool) {
	providers := s.configuredProviders(cfg, videoKind)
	if len(providers) == 0 {
		return time.Time{}, false
	}
	pauses := s.providerPauses(ctx)
	var resume time.Time
	for _, item := range providers {
		pause, ok := pauses[item.ID()]
		if !ok {
			return time.Time{}, false
		}
		if resume.IsZero() || pause.Until.Before(resume) {
			resume = pause.Until
		}
	}
	return resume, true
}

func pausedMessage(name string, pause providerPause) string {
	return fmt.Sprintf("%s is paused until %s: %s", name, pause.Until.UTC().Format("Jan 2 15:04 UTC"), pause.Reason)
}

func (s *Service) noteProviderError(id string, err error) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	status := s.providerStat[id]
	status.LastError = truncate(publicError(err), maxTextRunes)
	status.RateLimited = errors.Is(err, ErrRateLimited)
	s.providerStat[id] = status
}

func (s *Service) clearProviderError(id string, remaining int, reset string) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	status := s.providerStat[id]
	status.LastError, status.RateLimited = "", false
	if remaining > 0 || reset != "" {
		value := remaining
		status.QuotaRemaining = &value
		status.QuotaReset = reset
	}
	s.providerStat[id] = status
}

// execute runs one durable job and records its terminal state.
func (s *Service) execute(parent context.Context, job Job) {
	ctx, cancel := context.WithCancel(parent)
	s.jobsMu.Lock()
	if _, running := s.jobs[job.ID]; running {
		s.jobsMu.Unlock()
		cancel()
		return
	}
	s.jobs[job.ID] = cancel
	s.jobsMu.Unlock()
	defer func() {
		s.jobsMu.Lock()
		delete(s.jobs, job.ID)
		s.jobsMu.Unlock()
		cancel()
	}()

	startCtx, cancelStart := context.WithTimeout(ctx, jobWriteTimeout)
	started, err := s.store.StartJob(startCtx, job.ID)
	cancelStart()
	if err != nil || !started {
		return
	}
	result := &JobResult{}
	detail, err := s.runJob(ctx, job, result)
	status, message := "done", ""
	switch {
	case ctx.Err() != nil:
		status, detail, result = "cancelled", "cancelled", nil
	case err != nil:
		status, message, result = "failed", publicError(err), nil
		detail = publicDetail(detail, message)
	}
	// Recording the outcome must still work after a long job or cancellation.
	finishCtx, cancelFinish := context.WithTimeout(context.Background(), jobWriteTimeout)
	defer cancelFinish()
	if err := s.store.UpdateJob(finishCtx, job.ID, status, 100, detail, message, result); err != nil {
		s.logger.Error("subtitles: job outcome could not be recorded", "job", job.ID, "status", status, "error", err)
	}
}

func (s *Service) jobProgress(ctx context.Context, id string, percent int, detail string) {
	writeCtx, cancel := context.WithTimeout(ctx, jobWriteTimeout)
	defer cancel()
	_ = s.store.UpdateJob(writeCtx, id, "running", percent, detail, "", nil)
}

// runJob runs one job, filling result with the figures the UI shows once it is done.
func (s *Service) runJob(ctx context.Context, job Job, result *JobResult) (string, error) {
	switch job.Kind {
	case "download":
		return s.runDownload(ctx, job, result)
	case "sync":
		return s.runSync(ctx, job, result)
	case "translate":
		return s.runTranslate(ctx, job, result)
	case "extract":
		return s.runExtract(ctx, job, result)
	default:
		return "", fmt.Errorf("%w: unsupported job kind %q", ErrInvalid, job.Kind)
	}
}

// VideoDetail is one video with its subtitle state and recent history.
type VideoDetail struct {
	Video    Video          `json:"video"`
	Sidecars []Sidecar      `json:"sidecars"`
	Wanted   []Wanted       `json:"wanted"`
	Outputs  []Output       `json:"outputs"`
	History  []HistoryEntry `json:"history"`
	// Jobs is the queued and running subtitle work for this video.
	Jobs []Job `json:"jobs"`
	// Profile is the language profile in effect, or none when the title turned subtitles off.
	Profile   string               `json:"profileId"`
	Languages []LanguagePreference `json:"languages"`
	// Monitored is derived from the title selection for older clients.
	Monitored bool `json:"monitored"`
}

// Detail returns one catalog video with its stored subtitle state.
func (s *Service) Detail(ctx context.Context, kind, id string, historyLimit int) (VideoDetail, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return VideoDetail{}, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return VideoDetail{}, err
	}
	profiles, err := s.store.Profiles(ctx)
	if err != nil {
		return VideoDetail{}, err
	}
	sidecars, err := querySidecars(ctx, s.pool, `WHERE video_kind = ?1 AND video_id = ?2`, kind, id)
	if err != nil {
		return VideoDetail{}, err
	}
	wanted, err := queryWanted(ctx, s.pool, `WHERE video_kind = ?1 AND video_id = ?2`, kind, id)
	if err != nil {
		return VideoDetail{}, err
	}
	outputs, err := s.store.Outputs(ctx, kind, id)
	if err != nil {
		return VideoDetail{}, err
	}
	history, err := s.store.History(ctx, kind, id, historyLimit)
	if err != nil {
		return VideoDetail{}, err
	}
	jobs, err := s.store.queryJobs(ctx, `WHERE video_kind = ?1 AND video_id = ?2 AND status IN ('queued', 'running') ORDER BY created_at DESC`, kind, id)
	if err != nil {
		return VideoDetail{}, err
	}
	key := videoKey(kind, id)
	profile := titleProfile(profiles, cfg, video.profileID)
	detail := VideoDetail{
		Video: video, Sidecars: sidecars[key], Wanted: wanted[key], Outputs: outputs,
		History: history, Profile: profile.ID, Languages: profileVariants(profile, nil),
		Monitored: video.profileID != movies.NoSubtitles, Jobs: jobs,
	}
	if detail.Sidecars == nil {
		detail.Sidecars = []Sidecar{}
	}
	if detail.Wanted == nil {
		detail.Wanted = []Wanted{}
	}
	if detail.Outputs == nil {
		detail.Outputs = []Output{}
	}
	if detail.History == nil {
		detail.History = []HistoryEntry{}
	}
	return detail, nil
}

// OpenSidecar returns a subtitle file and the catalog video path used to interpret its name.
func (s *Service) OpenSidecar(ctx context.Context, kind, id, rel string) (*os.File, string, error) {
	video, err := s.catalog.Video(ctx, kind, id)
	if err != nil {
		return nil, "", err
	}
	if err := ValidateSidecarPath(video.Path, rel); err != nil {
		return nil, "", err
	}
	clean, err := cleanRel(rel)
	if err != nil {
		return nil, "", err
	}
	handle, err := library.Open(video.rootPath, clean)
	if err != nil {
		return nil, "", fmt.Errorf("%w: subtitle file is not available", ErrNotFound)
	}
	return handle, video.Path, nil
}

// publicError renders an error for API responses without leaking database internals.
func publicError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errDatabase) {
		return "The subtitle database operation failed"
	}
	return truncate(apierr.Message(err, ErrNotFound, ErrInvalid, ErrConflict, ErrNotConfigured), 400)
}

func publicDetail(detail, message string) string {
	detail = strings.TrimSpace(detail)
	message = strings.TrimSpace(message)
	if detail == "" {
		return truncate(message, maxTextRunes)
	}
	if message == "" || strings.Contains(detail, message) {
		return truncate(detail, maxTextRunes)
	}
	return truncate(detail+" ("+message+")", maxTextRunes)
}
