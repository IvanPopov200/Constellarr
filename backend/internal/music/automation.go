package music

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/holds"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	musicAutomationLockName = "music-automation"
	AutomationInterval      = 30 * time.Second
	artistRefreshHours      = 24
	albumRefreshHours       = 72
)

var logger = applog.New("music")

// Start runs the monitor loop; it keeps working without a browser session.
func (s *Service) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.cancel = cancel
		s.workers.Go(func() {
			ticker := time.NewTicker(AutomationInterval)
			defer ticker.Stop()
			for {
				if err := operations.TrackJob("music", func() error { _, err := s.Sync(runCtx, false); return err }); err != nil && runCtx.Err() == nil && !errors.Is(err, ErrConflict) {
					logger.Warn("music automation needs attention", "error", err)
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

// Wake prompts the monitor loop to import newly completed downloads immediately.
func (s *Service) Wake() {
	if s == nil || s.wake == nil {
		return
	}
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

// Sync imports finished downloads and runs monitoring, RSS, retry, and upgrade work.
func (s *Service) Sync(ctx context.Context, force bool) (SyncResult, error) {
	result := SyncResult{}
	if !s.syncMu.TryLock() {
		return result, ErrConflict
	}
	defer s.syncMu.Unlock()
	release, held, err := db.TryLock(ctx, s.Store.pool, musicAutomationLockName)
	if err != nil {
		return result, errors.New("music: automation cannot acquire its lock")
	}
	if !held {
		return result, ErrConflict
	}
	defer release()

	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return result, err
	}
	var backgroundErrors []error
	before := map[string]string{}
	if acquisitions, err := s.Store.Acquisitions(ctx); err == nil {
		for _, acquisition := range acquisitions {
			before[acquisition.JobID] = acquisition.Status
		}
	}
	result.Imported, err = s.SyncDownloads(ctx)
	if err != nil {
		backgroundErrors = append(backgroundErrors, err)
	}
	if cfg.RetryFailed {
		if err := s.rescheduleFailed(ctx, before); err != nil {
			backgroundErrors = append(backgroundErrors, err)
		}
	}
	if err := s.refreshArtists(ctx, cfg, force); err != nil {
		backgroundErrors = append(backgroundErrors, err)
	}
	if err := s.refreshAlbums(ctx, cfg, force); err != nil {
		backgroundErrors = append(backgroundErrors, err)
	}
	if err := s.syncFeed(ctx, cfg, force, &result); err != nil {
		backgroundErrors = append(backgroundErrors, err)
	}
	if err := s.runScheduledSearches(ctx, cfg, force, &result); err != nil {
		backgroundErrors = append(backgroundErrors, err)
	}
	return result, errors.Join(backgroundErrors...)
}

// rescheduleFailed clears the search throttle so a failed album is retried with another release.
func (s *Service) rescheduleFailed(ctx context.Context, before map[string]string) error {
	acquisitions, err := s.Store.Acquisitions(ctx)
	if err != nil {
		return err
	}
	for _, acquisition := range acquisitions {
		if acquisition.Status != "failed" || before[acquisition.JobID] == "failed" || !downloads.ShouldFallback(acquisition.Error) {
			continue
		}
		album, err := s.Store.Album(ctx, acquisition.AlbumID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !album.Monitored {
			continue
		}
		if err := s.Store.PatchAlbumData(ctx, album.ID, map[string]any{"lastSearchAt": nil}); err != nil {
			return err
		}
	}
	return nil
}

// refreshArtists adds newly released albums for monitored artists.
func (s *Service) refreshArtists(ctx context.Context, cfg Config, force bool) error {
	artists, err := s.Store.Artists(ctx)
	if err != nil {
		return err
	}
	held, err := holds.Held(ctx, s.Store.pool, holds.Artist)
	if err != nil {
		return err
	}
	refreshed := 0
	for _, artist := range artists {
		if refreshed >= maxArtistsRefresh || ctx.Err() != nil {
			break
		}
		// A refresh during a migration would add the albums the import is about to add itself.
		if !artist.Monitored || artist.MusicBrainzID == "" || artist.MonitorOption == "none" || held[artist.MusicBrainzID] {
			continue
		}
		if !force && artist.LastRefreshAt != nil && time.Since(*artist.LastRefreshAt) < artistRefreshHours*time.Hour {
			continue
		}
		if !force && !s.Store.TaskDue(ctx, "artist:"+artist.ID, artistRefreshHours*time.Hour) {
			continue
		}
		if err := s.Store.RecordTask(ctx, "artist:"+artist.ID); err != nil {
			return err
		}
		refreshed++
		if _, err := s.RefreshArtist(ctx, artist.ID); err != nil {
			logger.Warn("music artist refresh failed", "artist", artist.ID, "error", err)
		}
	}
	return nil
}

// refreshAlbums fills in tracklists for albums that have none yet.
func (s *Service) refreshAlbums(ctx context.Context, cfg Config, force bool) error {
	albums, err := s.Store.Albums(ctx)
	if err != nil {
		return err
	}
	refreshed := 0
	for _, album := range albums {
		if refreshed >= maxArtistsRefresh || ctx.Err() != nil {
			break
		}
		if album.MusicBrainzID == "" || !album.Monitored {
			continue
		}
		if !force && !s.Store.TaskDue(ctx, "album:"+album.ID, albumRefreshHours*time.Hour) {
			continue
		}
		tracks, err := s.Store.Tracks(ctx, album.ID)
		if err != nil {
			return err
		}
		if len(tracks) > 0 && !force {
			if err := s.Store.RecordTask(ctx, "album:"+album.ID); err != nil {
				return err
			}
			continue
		}
		if err := s.Store.RecordTask(ctx, "album:"+album.ID); err != nil {
			return err
		}
		refreshed++
		if _, err := s.RefreshAlbum(ctx, album.ID); err != nil {
			logger.Warn("music album refresh failed", "album", album.ID, "error", err)
		}
	}
	return nil
}

// syncFeed matches the recent audio feed against monitored albums.
func (s *Service) syncFeed(ctx context.Context, cfg Config, force bool, result *SyncResult) error {
	if !force && !s.Store.TaskDue(ctx, "rss", time.Duration(cfg.PollMinutes)*time.Minute) {
		return nil
	}
	albums, err := s.candidates(ctx, cfg)
	if err != nil {
		return err
	}
	if len(albums) == 0 {
		return nil
	}
	if err := s.Store.RecordTask(ctx, "rss"); err != nil {
		return err
	}
	items, err := s.Downloads.RSSMusic(ctx)
	if err != nil {
		return err
	}
	feed := usenetReleases(items)
	for _, album := range albums {
		if result.Queued >= maxScheduledSearches || ctx.Err() != nil {
			break
		}
		matches := make([]Release, 0, 4)
		for _, release := range feed {
			if !releaseMatchesAlbum(album, release) {
				continue
			}
			matches = append(matches, release)
		}
		if len(matches) == 0 {
			continue
		}
		profile, _ := profileByID(cfg, album.ProfileID)
		evaluated, err := s.evaluateReleases(ctx, cfg, profile, album, matches)
		if err != nil {
			return err
		}
		for _, release := range evaluated {
			if !release.Decision.Allowed {
				continue
			}
			if _, err := s.grab(ctx, album.ID, release.ID, &release, false); err == nil {
				result.Queued++
				break
			} else if downloads.ReleaseUnavailable(err) {
				_ = s.Store.Block(ctx, album.ID, release.ID)
			} else {
				break
			}
		}
	}
	return nil
}

// AutomaticResult is the release an automatic album search grabbed, or why it grabbed none.
type AutomaticResult struct {
	Grabbed    *Release       `json:"grabbed"`
	Job        *downloads.Job `json:"job,omitempty"`
	Considered int            `json:"considered"`
	Reason     string         `json:"reason,omitempty"`
}

// HTTPStatus answers 202 when a download was queued and 200 when the result explains why none was.
func (r AutomaticResult) HTTPStatus() int {
	if r.Job != nil {
		return http.StatusAccepted
	}
	return http.StatusOK
}

// SearchAutomatic searches once for one album and grabs the release the scheduled search would pick, even when it is unmonitored.
func (s *Service) SearchAutomatic(ctx context.Context, albumID string) (AutomaticResult, error) {
	busy := func() error {
		acquisitions, err := s.Store.AcquisitionsFor(ctx, albumID)
		if err == nil && pendingAcquisition(acquisitions) != nil {
			err = fmt.Errorf("%w: a download for this album is already in progress", ErrConflict)
		}
		return err
	}
	if err := busy(); err != nil {
		return AutomaticResult{}, err
	}
	work, cancel := downloads.SearchAndGrab(ctx)
	defer cancel()
	releases, err := s.Search(work, albumID)
	if err != nil {
		return AutomaticResult{}, err
	}
	var grabErr error
	for _, release := range releases {
		if !release.Decision.Allowed {
			continue
		}
		job, err := s.grab(work, albumID, release.ID, &release, false)
		if err == nil {
			return AutomaticResult{Grabbed: &release, Job: &job, Considered: len(releases)}, nil
		}
		if !downloads.ReleaseUnavailable(err) || work.Err() != nil {
			return AutomaticResult{}, err
		}
		grabErr = err
		_ = s.Store.Block(work, albumID, release.ID)
	}
	if grabErr != nil {
		return AutomaticResult{}, grabErr
	}
	// Another request may have queued a download while this one searched; its releases then read as already downloading.
	if err := busy(); err != nil {
		return AutomaticResult{}, err
	}
	reason := "No releases were found."
	if len(releases) > 0 {
		reason = fmt.Sprintf("No release qualifies among the %d found; the best was rejected: %s.", len(releases), strings.Join(releases[0].Decision.Reasons, "; "))
	}
	return AutomaticResult{Considered: len(releases), Reason: reason}, nil
}

// runScheduledSearches retries wanted albums and upgrades files below their cutoff.
func (s *Service) runScheduledSearches(ctx context.Context, cfg Config, force bool, result *SyncResult) error {
	albums, err := s.candidates(ctx, cfg)
	if err != nil {
		return err
	}
	for _, album := range albums {
		if result.Searched >= maxScheduledSearches || ctx.Err() != nil {
			break
		}
		if !force && album.LastSearchAt != nil && time.Since(*album.LastSearchAt) < time.Duration(cfg.SearchHours)*time.Hour {
			continue
		}
		if album.Error != "" && (!cfg.RetryFailed || !downloads.ShouldFallback(album.Error)) {
			continue
		}
		// Stamp only the search time so a concurrent import or monitor change survives.
		if err := s.Store.PatchAlbumData(ctx, album.ID, map[string]any{"lastSearchAt": time.Now().UTC()}); err != nil {
			return err
		}
		result.Searched++
		releases, err := s.Search(ctx, album.ID)
		if err != nil {
			logger.Warn("music search failed", "album", album.ID, "error", err)
			continue
		}
		for _, release := range releases {
			if !release.Decision.Allowed {
				continue
			}
			if _, err := s.grab(ctx, album.ID, release.ID, &release, false); err == nil {
				result.Queued++
				break
			} else if downloads.ReleaseUnavailable(err) {
				_ = s.Store.Block(ctx, album.ID, release.ID)
			} else {
				break
			}
		}
	}
	return nil
}

// candidates lists monitored albums that still need files or an upgrade.
func (s *Service) candidates(ctx context.Context, cfg Config) ([]Album, error) {
	albums, err := s.Albums(ctx)
	if err != nil {
		return nil, err
	}
	heldByMigration, err := holds.Held(ctx, s.Store.pool, holds.Artist)
	if err != nil {
		return nil, err
	}
	artists, err := s.Store.Artists(ctx)
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	for _, artist := range artists {
		held[artist.ID] = heldByMigration[artist.MusicBrainzID]
	}
	wanted := make([]Album, 0, 16)
	for _, album := range albums {
		if !album.Monitored || album.Status == "downloading" || held[album.ArtistID] {
			continue
		}
		if album.Error != "" && (!cfg.RetryFailed || !downloads.ShouldFallback(album.Error)) {
			continue
		}
		profile, _ := profileByID(cfg, album.ProfileID)
		switch album.Status {
		case "wanted":
			wanted = append(wanted, album)
		case "failed":
			if cfg.RetryFailed {
				wanted = append(wanted, album)
			}
		case "cutoff-unmet":
			if profile.Upgrade {
				wanted = append(wanted, album)
			}
		}
	}
	return wanted, nil
}
