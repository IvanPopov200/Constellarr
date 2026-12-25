package movies

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/holds"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const automationLockName = "movies-automation"

// AutomationInterval is how often imports, RSS, wanted searches and metadata refreshes are checked.
const AutomationInterval = 20 * time.Second

var logger = applog.New("movies")

func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.cancel = cancel
		s.workers.Go(func() {
			ticker := time.NewTicker(AutomationInterval)
			defer ticker.Stop()
			for {
				err := operations.TrackJob("movies", func() error { _, err := s.Sync(runCtx, false); return err })
				if err != nil && runCtx.Err() == nil && !errors.Is(err, ErrConflict) {
					logger.Warn("movie automation needs attention", "error", err)
				}
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
				case <-s.wake:
				}
			}
		})
		s.workers.Go(func() {
			ticker := time.NewTicker(JellyfinIndexInterval)
			defer ticker.Stop()
			for {
				_ = operations.TrackJob("jellyfin-items", func() error { return s.Store.RefreshJellyfinIndex(runCtx) })
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
				}
			}
		})
	})
}

// Wake runs automation now, so a finished download imports without waiting for the next tick.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) Close() {
	if s.cancel != nil {
		s.cancel()
	}
	s.workers.Wait()
}

func (s *Service) Sync(ctx context.Context, force bool) (SyncResult, error) {
	return s.sync(ctx, force, "")
}

// SearchNow runs a forced pass for one movie, waiting out a running pass instead of being skipped by it.
func (s *Service) SearchNow(ctx context.Context, id string) error {
	for {
		if _, err := s.sync(ctx, true, id); !errors.Is(err, ErrConflict) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// AutoSearchResult is what an automatic search for one title grabbed, or why it grabbed nothing.
type AutoSearchResult struct {
	Grabbed    int             `json:"grabbed"`
	Jobs       []downloads.Job `json:"jobs"`
	Considered int             `json:"considered"`
	Reason     string          `json:"reason,omitempty"`
}

// NothingGrabbed explains an automatic search without a qualifying release, quoting the best release's rejection.
func NothingGrabbed(considered int, best quality.Decision) AutoSearchResult {
	reason := "No releases were found."
	if considered > 0 {
		reason = fmt.Sprintf("No release qualifies among the %d found; the best was rejected: %s.", considered, cmp.Or(strings.Join(best.Reasons, "; "), "it is not allowed"))
	}
	return AutoSearchResult{Jobs: []downloads.Job{}, Considered: considered, Reason: reason}
}

// AutoSearch searches for one movie now and grabs the release the background search would choose, even with automatic downloads off.
func (s *Service) AutoSearch(ctx context.Context, id string) (AutoSearchResult, error) {
	busy := func() error {
		acquisitions, err := s.acquisitionsFor(ctx, id)
		if err == nil && pendingAcquisition(acquisitions) != nil {
			err = fmt.Errorf("%w: a download for this movie is already in progress", ErrConflict)
		}
		return err
	}
	if err := busy(); err != nil {
		return AutoSearchResult{}, err
	}
	movie, err := s.Store.Get(ctx, id)
	if err != nil {
		return AutoSearchResult{}, err
	}
	profile, err := s.requireProfile(ctx, movie)
	if err != nil {
		return AutoSearchResult{}, err
	}
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return AutoSearchResult{}, err
	}
	if current := bestCurrent(profile, presentFiles(cfg, movie.Files)); current != nil && (!profile.Upgrade || quality.Satisfied(profile, *current)) {
		return AutoSearchResult{Jobs: []downloads.Job{}, Reason: "The current file already meets the quality profile."}, nil
	}
	work, cancel := downloads.SearchAndGrab(ctx)
	defer cancel()
	releases, err := s.Search(work, id)
	if err != nil {
		return AutoSearchResult{}, err
	}
	var grabErr error
	for _, release := range releases {
		if !release.Decision.Allowed {
			continue
		}
		job, err := s.grab(work, id, release.ID, false, false, &release.Release)
		if err == nil {
			return AutoSearchResult{Grabbed: 1, Jobs: []downloads.Job{job}, Considered: len(releases)}, nil
		}
		if !downloads.ReleaseUnavailable(err) || work.Err() != nil {
			return AutoSearchResult{}, err
		}
		// Only release-specific grab failures are blocklisted so rate limits or outages never burn candidates.
		grabErr = err
		_ = s.Store.Block(work, id, release.ID)
	}
	if grabErr != nil {
		return AutoSearchResult{}, grabErr
	}
	// Another request may have queued a download while this one searched; its releases then read as already downloading.
	if err := busy(); err != nil {
		return AutoSearchResult{}, err
	}
	if len(releases) == 0 {
		return NothingGrabbed(0, quality.Decision{}), nil
	}
	return NothingGrabbed(len(releases), releases[0].Decision), nil
}

// sync searches only one movie, without RSS, watchlists, or metadata refreshes, when only is set.
func (s *Service) sync(ctx context.Context, force bool, only string) (SyncResult, error) {
	result := SyncResult{}
	if !s.syncMu.TryLock() {
		return result, ErrConflict
	}
	defer s.syncMu.Unlock()
	release, held, err := db.TryLock(ctx, s.Store.pool, automationLockName)
	if err != nil {
		return result, errors.New("movie automation cannot acquire its lock")
	}
	if !held {
		return result, ErrConflict
	}
	defer release()

	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return result, err
	}
	before, err := s.Store.Acquisitions(ctx)
	if err != nil {
		return result, err
	}
	var backgroundErrors []error
	result.Imported, err = s.SyncDownloads(ctx)
	if err != nil {
		backgroundErrors = append(backgroundErrors, err)
	}
	if cfg.RetryFailed {
		after, err := s.Store.Acquisitions(ctx)
		if err != nil {
			return result, err
		}
		old := map[string]string{}
		for _, acquisition := range before {
			old[acquisition.JobID] = acquisition.Status
		}
		for _, acquisition := range after {
			if acquisition.Status == "failed" && old[acquisition.JobID] != "failed" && downloads.ShouldFallback(acquisition.Error) {
				if _, err := s.Store.pool.Exec(ctx, `UPDATE movies SET data = json_set(data, '$.lastSearchAt', json('null')) WHERE id = ?1`, acquisition.MovieID); err != nil {
					return result, errors.New("movie retry scheduling failed")
				}
			}
		}
	}
	watchlists, err := s.Store.Watchlists(ctx)
	if err != nil {
		return result, err
	}
	for _, list := range watchlists {
		if only != "" {
			break
		}
		if force || list.LastSyncAt == nil || time.Since(*list.LastSyncAt) >= time.Duration(list.IntervalHours)*time.Hour {
			if _, err := s.SyncWatchlist(ctx, list.ID); err != nil {
				backgroundErrors = append(backgroundErrors, err)
			}
		}
	}
	movies, err := s.List(ctx)
	if err != nil {
		return result, err
	}
	heldByMigration, err := holds.Held(ctx, s.Store.pool, holds.Movie)
	if err != nil {
		return result, err
	}
	profiles, err := s.Store.Profiles(ctx)
	if err != nil {
		return result, err
	}
	byID := map[string]quality.Profile{}
	for _, profile := range profiles {
		byID[profile.ID] = profile
	}
	eligible := []Movie{}
	for _, movie := range movies {
		if automaticCandidate(movie, cfg) && !heldByMigration[movie.Metadata.IMDbID] {
			eligible = append(eligible, movie)
		}
	}
	// The shared RSS schedule belongs to full passes, so a search for one movie leaves it alone.
	if only == "" && len(eligible) > 0 && (force || s.taskDue(ctx, "rss", time.Duration(cfg.PollMinutes)*time.Minute)) {
		if err := s.recordTask(ctx, "rss"); err != nil {
			return result, err
		}
		feed, err := s.Downloads.RSS(ctx)
		if err != nil {
			backgroundErrors = append(backgroundErrors, err)
		} else {
			for _, movie := range eligible {
				profile := byID[movie.ProfileID]
				releases := []Release{}
				for _, item := range feed {
					if !rssMatches(movie, item) {
						continue
					}
					decision := quality.Evaluate(profile, item.Title, item.Size, bestCurrent(profile, presentFiles(cfg, movie.Files)))
					if decision.Allowed {
						releases = append(releases, Release{Release: item, Decision: decision})
					}
				}
				sort.SliceStable(releases, func(i, j int) bool {
					if releases[i].Decision.Rank != releases[j].Decision.Rank {
						return releases[i].Decision.Rank < releases[j].Decision.Rank
					}
					return releases[i].Decision.Score > releases[j].Decision.Score
				})
				var grabErr error
				queued := false
				for _, release := range releases {
					blocked, err := s.Store.Blocked(ctx, movie.ID, release.ID)
					if err != nil {
						return result, err
					}
					if blocked {
						continue
					}
					if _, err := s.grab(ctx, movie.ID, release.ID, false, true, nil); err == nil {
						result.Queued++
						queued = true
						break
					} else if downloads.ReleaseUnavailable(err) {
						grabErr = err
						_ = s.Store.Block(ctx, movie.ID, release.ID)
					} else if errors.Is(err, ErrConflict) {
						break
					} else {
						grabErr = err
						break
					}
				}
				if !queued && grabErr != nil {
					backgroundErrors = append(backgroundErrors, grabErr)
				}
			}
		}
	}
	// Reload after RSS grabs so a scheduled search cannot queue a second release.
	movies, err = s.List(ctx)
	if err != nil {
		return result, err
	}
	for _, movie := range movies {
		if result.Searched >= 10 || ctx.Err() != nil {
			break
		}
		if heldByMigration[movie.Metadata.IMDbID] || !automaticCandidate(movie, cfg) || (only != "" && movie.ID != only) || (!force && movie.LastSearchAt != nil && time.Since(*movie.LastSearchAt) < time.Duration(cfg.SearchHours)*time.Hour) {
			continue
		}
		if !cfg.RetryFailed && movie.Error != "" {
			continue
		}
		now := time.Now().UTC()
		if _, err := s.Store.pool.Exec(ctx, `UPDATE movies SET data = json_set(data, '$.lastSearchAt', ?2) WHERE id = ?1`, movie.ID, now.UTC().Format(time.RFC3339Nano)); err != nil {
			return result, errors.New("movie search scheduling failed")
		}
		result.Searched++
		releases, err := s.Search(ctx, movie.ID)
		if err != nil {
			backgroundErrors = append(backgroundErrors, err)
			continue
		}
		var grabErr error
		queued := false
		for _, release := range releases {
			if !release.Decision.Allowed {
				continue
			}
			if _, err := s.grab(ctx, movie.ID, release.ID, false, false, nil); err == nil {
				result.Queued++
				queued = true
				break
			} else if downloads.ReleaseUnavailable(err) {
				grabErr = err
				_ = s.Store.Block(ctx, movie.ID, release.ID)
			} else if errors.Is(err, ErrConflict) {
				break
			} else {
				grabErr = err
				break
			}
		}
		if !queued && grabErr != nil {
			backgroundErrors = append(backgroundErrors, grabErr)
		}
	}
	// While OMDb's daily limit is reached, scheduled refreshes skip OMDb but still refresh TMDB release dates when configured.
	omdbConfigured := cfg.HasMetadata()
	omdbReady := omdbConfigured && metadata.PausedUntil(cfg.omdbBase(), cfg.MetadataAPIKey).IsZero()
	_, tmdbConfigured := cfg.TMDBSource()
	if only == "" && (omdbReady || tmdbConfigured) {
		refreshed := 0
		for _, movie := range movies {
			if refreshed >= 5 || ctx.Err() != nil {
				break
			}
			if movie.Metadata.IMDbID == "" || !s.taskDue(ctx, "metadata:"+movie.ID, metadataInterval(movie)) {
				continue
			}
			if err := s.recordTask(ctx, "metadata:"+movie.ID); err != nil {
				return result, err
			}
			refreshed++
			if _, err := s.refresh(ctx, movie.ID, !omdbReady); err != nil {
				backgroundErrors = append(backgroundErrors, err)
			}
		}
	}
	return result, errors.Join(backgroundErrors...)
}

// metadataInterval refreshes recent, upcoming, or undated movies daily and settled ones weekly, spread per movie.
func metadataInterval(movie Movie) time.Duration {
	interval := 7 * 24 * time.Hour
	if released, err := time.Parse(time.DateOnly, movie.Metadata.Released); err != nil || time.Since(released) < 90*24*time.Hour {
		interval = 24 * time.Hour
	}
	return metadata.Spread(movie.ID, interval)
}

func (s *Service) taskDue(ctx context.Context, name string, interval time.Duration) bool {
	var last time.Time
	err := s.Store.pool.QueryRow(ctx, `SELECT last_run FROM movie_automation WHERE name = ?1`, name).Scan(&last)
	return err != nil || time.Since(last) >= interval
}

func (s *Service) recordTask(ctx context.Context, name string) error {
	_, err := s.Store.pool.Exec(ctx, `INSERT INTO movie_automation(name, last_run) VALUES (?1, ?2) ON CONFLICT(name) DO UPDATE SET last_run = EXCLUDED.last_run`, name, time.Now().UTC())
	if err != nil {
		return errors.New("movie task state could not be saved")
	}
	return nil
}

func automaticCandidate(movie Movie, cfg Config) bool {
	if !movie.Monitored || !movie.AutoDownload || movie.Status == "downloading" || movie.Status == "paused" || movie.Status == "cancelled" || movie.Status == "importing" || movie.Status == "available" || movie.Status == "import-failed" || (movie.Error != "" && (!cfg.RetryFailed || !downloads.ShouldFallback(movie.Error))) {
		return false
	}
	return availabilityReached(movie, cfg)
}

func rssMatches(movie Movie, release indexer.Release) bool {
	if release.IMDbID != "" && movie.Metadata.IMDbID != "" {
		return release.IMDbID == movie.Metadata.IMDbID
	}
	if movie.Metadata.Year <= 0 {
		return false
	}
	prefix := NormalizeTitle(movie.Metadata.Title) + strconv.Itoa(movie.Metadata.Year)
	return strings.HasPrefix(NormalizeTitle(release.Title), prefix)
}

// NormalizeTitle keeps lower-case letters and digits, folding accents because release names are ASCII.
func NormalizeTitle(title string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFD.String(title))
}
