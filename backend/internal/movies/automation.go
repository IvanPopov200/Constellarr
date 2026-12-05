package movies

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/IvanPopov200/Constellarr/backend/internal/holds"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

// Advisory locks are database-wide, so the schema is part of the key to keep unrelated schemas independent.
const (
	automationLockName  = "movies-automation"
	automationLockSQL   = `SELECT pg_try_advisory_lock((hashtextextended(current_schema() || ':' || $1, 0)) & 9223372036854775807)`
	automationUnlockSQL = `SELECT pg_advisory_unlock((hashtextextended(current_schema() || ':' || $1, 0)) & 9223372036854775807)`
)

func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.cancel = cancel
		s.workers.Go(func() {
			ticker := time.NewTicker(20 * time.Second)
			defer ticker.Stop()
			for {
				_, err := s.Sync(runCtx, false)
				if err != nil && runCtx.Err() == nil && !errors.Is(err, ErrConflict) {
					slog.Warn("movie automation needs attention", "error", err)
				}
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
				case <-s.wake:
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
	result := SyncResult{}
	if !s.syncMu.TryLock() {
		return result, ErrConflict
	}
	defer s.syncMu.Unlock()
	conn, err := s.Store.pool.Acquire(ctx)
	if err != nil {
		return result, errors.New("movie automation cannot reach the database")
	}
	defer conn.Release()
	var held bool
	if err := conn.QueryRow(ctx, automationLockSQL, automationLockName).Scan(&held); err != nil {
		return result, errors.New("movie automation cannot acquire its lock")
	}
	if !held {
		return result, ErrConflict
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(unlockCtx, automationUnlockSQL, automationLockName); err != nil {
			_ = conn.Conn().Close(unlockCtx)
		}
	}()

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
			if acquisition.Status == "failed" && old[acquisition.JobID] != "failed" {
				if _, err := s.Store.pool.Exec(ctx, `UPDATE movies SET data = jsonb_set(data, '{lastSearchAt}', 'null'::jsonb) WHERE id = $1`, acquisition.MovieID); err != nil {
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
	if len(eligible) > 0 && (force || s.taskDue(ctx, "rss", time.Duration(cfg.PollMinutes)*time.Minute)) {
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
				for _, release := range releases {
					blocked, err := s.Store.Blocked(ctx, movie.ID, release.ID)
					if err != nil {
						return result, err
					}
					if blocked {
						continue
					}
					if _, err := s.Grab(ctx, movie.ID, release.ID, false); err == nil {
						result.Queued++
						break
					} else if errors.Is(err, ErrConflict) {
						break
					} else {
						backgroundErrors = append(backgroundErrors, err)
						break
					}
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
		if heldByMigration[movie.Metadata.IMDbID] || !automaticCandidate(movie, cfg) || (!force && movie.LastSearchAt != nil && time.Since(*movie.LastSearchAt) < time.Duration(cfg.SearchHours)*time.Hour) {
			continue
		}
		if !cfg.RetryFailed && movie.Error != "" {
			continue
		}
		now := time.Now().UTC()
		if _, err := s.Store.pool.Exec(ctx, `UPDATE movies SET data = jsonb_set(data, '{lastSearchAt}', to_jsonb($2::timestamptz)) WHERE id = $1`, movie.ID, now); err != nil {
			return result, errors.New("movie search scheduling failed")
		}
		result.Searched++
		releases, err := s.Search(ctx, movie.ID)
		if err != nil {
			backgroundErrors = append(backgroundErrors, err)
			continue
		}
		for _, release := range releases {
			if !release.Decision.Allowed {
				continue
			}
			if _, err := s.Grab(ctx, movie.ID, release.ID, false); err == nil {
				result.Queued++
			} else if !errors.Is(err, ErrConflict) {
				backgroundErrors = append(backgroundErrors, err)
			}
			break
		}
	}
	// While OMDb's daily limit is reached, scheduled refreshes wait instead of spending their turn on failures.
	if metadata.Configured(cfg.MetadataURL, cfg.MetadataAPIKey) && metadata.PausedUntil(cfg.MetadataURL, cfg.MetadataAPIKey).IsZero() {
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
			if _, err := s.Refresh(ctx, movie.ID); err != nil {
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
	err := s.Store.pool.QueryRow(ctx, `SELECT last_run FROM movie_automation WHERE name = $1`, name).Scan(&last)
	return err != nil || time.Since(last) >= interval
}

func (s *Service) recordTask(ctx context.Context, name string) error {
	_, err := s.Store.pool.Exec(ctx, `INSERT INTO movie_automation(name) VALUES ($1) ON CONFLICT(name) DO UPDATE SET last_run = now()`, name)
	if err != nil {
		return errors.New("movie task state could not be saved")
	}
	return nil
}

func automaticCandidate(movie Movie, cfg Config) bool {
	if !movie.Monitored || !movie.AutoDownload || movie.Status == "downloading" || movie.Status == "paused" || movie.Status == "cancelled" || movie.Status == "importing" || movie.Status == "available" || movie.Status == "import-failed" || (!cfg.RetryFailed && movie.Error != "") {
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
