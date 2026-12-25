package tv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/holds"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const tvAutomationLockName = "tv-automation"

var logger = applog.New("tv")

const (
	AutomationInterval      = 20 * time.Second
	metadataRefreshInterval = 24 * time.Hour
	metadataRetryInterval   = 5 * time.Minute
	maxRefreshSeries        = 5
	maxAutoEpisodes         = 10
)

// Start polls completed downloads and automation on the server until Close.
func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.cancel = cancel
		s.workers.Go(func() {
			ticker := time.NewTicker(AutomationInterval)
			defer ticker.Stop()
			for {
				err := operations.TrackJob("tv", func() error { _, err := s.Sync(runCtx, false); return err })
				if err != nil && runCtx.Err() == nil && !errors.Is(err, ErrConflict) && !errors.Is(err, downloads.ErrNotConfigured) {
					logger.Warn("TV automation needs attention", "error", err)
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

type seriesWork struct {
	series  Series
	profile quality.Profile
	wanted  []Episode
}

// Sync imports completed downloads, refreshes metadata, and acquires monitored wanted episodes.
func (s *Service) Sync(ctx context.Context, force bool) (movies.SyncResult, error) {
	return s.sync(ctx, force, "")
}

// SearchNow runs a forced pass for one series, waiting out a running pass instead of being skipped by it.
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

// AutoSearch searches once for a series, season, or episode and grabs what the background search would for its needed episodes, even with automatic downloads off.
func (s *Service) AutoSearch(ctx context.Context, seriesID string, target Target) (movies.AutoSearchResult, error) {
	if err := tvValidateTarget(target); err != nil {
		return movies.AutoSearchResult{}, err
	}
	series, err := s.Store.Get(ctx, seriesID)
	if err != nil {
		return movies.AutoSearchResult{}, err
	}
	profile, err := s.tvRequireProfile(ctx, series)
	if err != nil {
		return movies.AutoSearchResult{}, err
	}
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return movies.AutoSearchResult{}, err
	}
	episodes, err := s.Store.Episodes(ctx, seriesID)
	if err != nil {
		return movies.AutoSearchResult{}, err
	}
	// Cancelled downloads wait for an explicit grab, which this search is.
	activeNow := func() (map[string]bool, error) {
		acquisitions, err := s.tvSeriesAcquisitions(ctx, seriesID)
		return activeEpisodeIDs(slices.DeleteFunc(acquisitions, func(acquisition Acquisition) bool { return acquisition.Status == "cancelled" })), err
	}
	active, err := activeNow()
	if err != nil {
		return movies.AutoSearchResult{}, err
	}
	byID := make(map[string]Episode, len(episodes))
	for _, episode := range episodes {
		byID[episode.ID] = episode
	}
	inTarget, wanted, busy := 0, map[string]bool{}, false
	for _, episode := range episodes {
		if !tvTargetCovers(target, []string{episode.ID}, byID) {
			continue
		}
		inTarget++
		episode.Files = s.presentEpisodeFiles(cfg, episode.Files)
		if !Needed(profile, episode) {
			continue
		}
		if active[episode.ID] {
			busy = true
		} else {
			wanted[episode.ID] = true
		}
	}
	busyErr := fmt.Errorf("%w: a download for these episodes is already in progress", ErrConflict)
	switch {
	case inTarget == 0:
		return movies.AutoSearchResult{}, fmt.Errorf("%w: the series has no episodes in this season or with this number", ErrNotFound)
	case len(wanted) == 0 && busy:
		return movies.AutoSearchResult{}, busyErr
	case len(wanted) == 0:
		return movies.AutoSearchResult{Jobs: []downloads.Job{}, Reason: "Nothing here needs a download: every monitored, aired episode already has a file that meets the quality profile."}, nil
	}
	work, cancel := downloads.SearchAndGrab(ctx)
	defer cancel()
	releases, err := s.Search(work, seriesID, target)
	if err != nil {
		return movies.AutoSearchResult{}, err
	}
	// Picking by itself, quality outranks the season packs a person is shown first.
	tvSortReleases(releases, false)
	result := movies.AutoSearchResult{Jobs: []downloads.Job{}, Considered: len(releases)}
	var conflict, stopped error
	for _, release := range releases {
		if len(wanted) == 0 || work.Err() != nil {
			break
		}
		if !release.Decision.Allowed || !slices.ContainsFunc(release.EpisodeIDs, func(id string) bool { return wanted[id] }) {
			continue
		}
		job, err := s.Grab(work, seriesID, GrabInput{Target: target, ReleaseID: release.ID, FromSearch: true, Found: &release.Release})
		switch {
		case downloads.ReleaseUnavailable(err):
			stopped = err
			if work.Err() == nil {
				_ = s.Store.Block(work, seriesID, release.ID)
			}
		case errors.Is(err, errFailedProvider):
			stopped = err
		// A release overlapping one grabbed above, or a grab racing the background pass, leaves the episodes to another release.
		case errors.Is(err, ErrConflict):
			conflict = err
		case err != nil:
			stopped = err
		default:
			result.Grabbed++
			result.Jobs = append(result.Jobs, job)
			for _, id := range release.EpisodeIDs {
				delete(wanted, id)
			}
		}
		if err != nil && !downloads.ReleaseUnavailable(err) && (!errors.Is(err, ErrConflict) || errors.Is(err, errFailedProvider)) {
			break
		}
	}
	if result.Grabbed > 0 {
		// The downloads already queued are reported even when the time ran out or a later grab failed.
		if stopped != nil && len(wanted) > 0 {
			logger.Warn("TV automatic search stopped early", "series", seriesID, "error", stopped)
			cause := "a download could not be queued"
			if work.Err() != nil {
				cause = "the search ran out of time"
			}
			result.Reason = fmt.Sprintf("The search stopped early because %s; episodes still wanted: %d. Search again for them.", cause, len(wanted))
		}
		return result, nil
	}
	if stopped != nil {
		return movies.AutoSearchResult{}, stopped
	}
	// Another request may have queued a download while this one searched; its releases then read as already downloading.
	if active, err = activeNow(); err != nil {
		return movies.AutoSearchResult{}, err
	}
	for id := range wanted {
		if active[id] {
			conflict = busyErr
		}
	}
	switch {
	case conflict != nil:
		return movies.AutoSearchResult{}, conflict
	case len(releases) == 0:
		return movies.NothingGrabbed(0, quality.Decision{}), nil
	}
	best := releases[0].Decision
	if i := slices.IndexFunc(releases, func(release Release) bool { return !release.Decision.Allowed }); i >= 0 {
		best = releases[i].Decision
	}
	return movies.NothingGrabbed(len(releases), best), nil
}

// sync limits searching and metadata refreshes to one series, without RSS, when only is set.
func (s *Service) sync(ctx context.Context, force bool, only string) (movies.SyncResult, error) {
	result := movies.SyncResult{}
	if !s.syncMu.TryLock() {
		return result, ErrConflict
	}
	defer s.syncMu.Unlock()
	release, held, err := db.TryLock(ctx, s.pool, tvAutomationLockName)
	if err != nil {
		return result, errors.New("tv: TV automation cannot acquire its lock")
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
	// Imports run before any provider or metadata work so finished downloads never wait.
	result.Imported, err = s.SyncDownloads(ctx)
	if err != nil {
		backgroundErrors = append(backgroundErrors, err)
	}
	if cfg.RetryFailed {
		if err := s.resetFailedSearches(ctx, before); err != nil {
			return result, err
		}
	}
	acquisitions, err := s.Store.Acquisitions(ctx)
	if err != nil {
		return result, err
	}
	active := activeEpisodeIDs(acquisitions)
	keep := func(list []Series) []Series {
		return slices.DeleteFunc(list, func(series Series) bool { return only != "" && series.ID != only })
	}
	seriesList, err := s.List(ctx)
	if err != nil {
		return result, err
	}
	seriesList = keep(seriesList)
	profiles, err := s.Shared.Profiles(ctx)
	if err != nil {
		return result, err
	}
	byProfile := make(map[string]quality.Profile, len(profiles))
	for _, profile := range profiles {
		byProfile[profile.ID] = profile
	}
	fallbackProfile := quality.Profile{}
	if len(profiles) > 0 {
		fallbackProfile = profiles[0]
	}
	if err := s.refreshDueSeries(ctx, seriesList, &backgroundErrors); err != nil {
		return result, err
	}
	seriesList, err = s.List(ctx)
	if err != nil {
		return result, err
	}
	seriesList = keep(seriesList)
	heldByMigration, err := holds.Held(ctx, s.pool, holds.Series)
	if err != nil {
		return result, err
	}
	seriesList = slices.DeleteFunc(seriesList, func(series Series) bool { return heldByMigration[series.Metadata.IMDbID] })
	work, err := s.seriesWork(ctx, cfg, seriesList, byProfile, fallbackProfile)
	if err != nil {
		return result, err
	}
	episodesQueued := 0
	// The shared RSS schedule belongs to full passes, so a search for one series leaves it alone.
	if only == "" && len(work) > 0 {
		due, err := s.Store.TaskDue(ctx, "rss", pollInterval(cfg))
		if err != nil {
			return result, err
		}
		if force || due {
			feed, err := s.Downloads.RSSTV(ctx)
			switch {
			case errors.Is(err, downloads.ErrNotConfigured):
			case err != nil:
				backgroundErrors = append(backgroundErrors, err)
			default:
				queued, err := s.acquireFromRSS(ctx, feed, work, active, maxAutoEpisodes-episodesQueued, &result)
				episodesQueued += queued
				if err != nil {
					backgroundErrors = append(backgroundErrors, err)
				}
			}
		}
	}
	searched := 0
	searchBudget := maxAutoEpisodes - episodesQueued
	if searchBudget < 0 {
		searchBudget = 0
	}
	searchInterval := searchWindow(cfg)
	for i := range work {
		if ctx.Err() != nil || searched >= searchBudget {
			break
		}
		for _, episode := range work[i].wanted {
			if ctx.Err() != nil || searched >= searchBudget {
				break
			}
			if active[episode.ID] {
				continue
			}
			if !force && episode.LastSearchAt != nil && time.Since(*episode.LastSearchAt) < searchInterval {
				continue
			}
			// Persist the search before the provider call so a restart cannot hammer the indexer.
			now := time.Now().UTC()
			if _, err := s.pool.Exec(ctx,
				`UPDATE tv_episodes SET data = json_set(data, '$.lastSearchAt', ?2) WHERE id = ?1`,
				episode.ID, now.Format(time.RFC3339Nano)); err != nil {
				return result, errors.New("tv: search scheduling failed")
			}
			searched++
			releases, err := s.Search(ctx, work[i].series.ID, Target{Season: episode.Season, Episode: episode.Number})
			if err != nil {
				if errors.Is(err, downloads.ErrNotConfigured) {
					s.restoreLastSearch(ctx, episode)
				} else {
					backgroundErrors = append(backgroundErrors, err)
				}
				continue
			}
			s.grabSearchResult(ctx, work[i].series, episode, releases, active, &result)
		}
	}
	result.Searched = searched
	return result, errors.Join(backgroundErrors...)
}

// grabSearchResult grabs the first allowed fresh result and marks every episode it covers.
func (s *Service) grabSearchResult(ctx context.Context, series Series, episode Episode, releases []Release, active map[string]bool, result *movies.SyncResult) {
	for _, release := range releases {
		if !release.Decision.Allowed {
			continue
		}
		if len(release.EpisodeIDs) > 0 && !tvContains(release.EpisodeIDs, episode.ID) {
			continue
		}
		target := Target{Season: episode.Season, Episode: episode.Number}
		if release.Pack {
			target = Target{Season: episode.Season}
		}
		covered := release.EpisodeIDs
		if len(covered) == 0 {
			covered = []string{episode.ID}
		}
		if _, err := s.Grab(ctx, series.ID, GrabInput{Target: target, ReleaseID: release.ID, Automatic: true, FromSearch: true}); err == nil {
			result.Queued++
			for _, id := range covered {
				active[id] = true
			}
			return
		} else if downloads.ReleaseUnavailable(err) {
			logger.Warn("TV release unavailable; trying next release", "series", series.ID, "release", release.ID, "error", err)
			_ = s.Store.Block(ctx, series.ID, release.ID)
		} else {
			if !errors.Is(err, ErrConflict) {
				logger.Warn("TV grab failed", "series", series.ID, "release", release.ID, "error", err)
			}
			for _, id := range covered {
				active[id] = true
			}
			return
		}
	}
}

// acquireFromRSS matches the feed with the same strict identity and quality policy as searches.
func (s *Service) acquireFromRSS(ctx context.Context, feed []indexer.Release, work []seriesWork, active map[string]bool, remaining int, result *movies.SyncResult) (int, error) {
	if remaining <= 0 {
		return 0, nil
	}
	queued := 0
	var problems []error
	for i := range work {
		if ctx.Err() != nil || queued >= remaining {
			break
		}
		series := &work[i]
		if len(series.wanted) == 0 {
			continue
		}
		candidates := make([]Release, 0, len(feed))
		for _, release := range feed {
			item := evaluateRelease(series.profile, series.series, series.wanted, release)
			if !item.Decision.Allowed || len(item.EpisodeIDs) == 0 || coversActive(item.EpisodeIDs, active) {
				continue
			}
			blocked, err := s.Store.Blocked(ctx, series.series.ID, release.ID)
			if err != nil {
				problems = append(problems, err)
				candidates = nil
				break
			}
			if blocked {
				continue
			}
			candidates = append(candidates, item)
		}
		tvSortReleases(candidates, false)
		var grabErr error
		grabbed := false
		for _, item := range candidates {
			target, ok := grabTarget(item, series.wanted)
			if !ok {
				continue
			}
			if _, err := s.Grab(ctx, series.series.ID, GrabInput{Target: target, ReleaseID: item.ID, Automatic: true}); err == nil {
				result.Queued++
				queued += len(item.EpisodeIDs)
				grabbed = true
				for _, id := range item.EpisodeIDs {
					active[id] = true
				}
				break
			} else if downloads.ReleaseUnavailable(err) {
				grabErr = err
				_ = s.Store.Block(ctx, series.series.ID, item.ID)
			} else {
				if !errors.Is(err, ErrConflict) {
					grabErr = err
				}
				for _, id := range item.EpisodeIDs {
					active[id] = true
				}
				break
			}
		}
		if !grabbed && grabErr != nil {
			problems = append(problems, grabErr)
		}
	}
	return queued, errors.Join(problems...)
}

func coversActive(episodeIDs []string, active map[string]bool) bool {
	for _, id := range episodeIDs {
		if active[id] {
			return true
		}
	}
	return false
}

// grabTarget builds a provider-safe target; the provider accepts season 0 specials.
func grabTarget(release Release, episodes []Episode) (Target, bool) {
	if !release.Pack {
		for _, episode := range episodes {
			if tvContains(release.EpisodeIDs, episode.ID) && episode.Season >= 0 {
				return Target{Season: episode.Season, Episode: episode.Number}, true
			}
		}
	}
	if release.Season >= 0 {
		return Target{Season: release.Season}, true
	}
	for _, episode := range episodes {
		if tvContains(release.EpisodeIDs, episode.ID) && episode.Season >= 0 {
			return Target{Season: episode.Season}, true
		}
	}
	return Target{}, false
}

func (s *Service) refreshDueSeries(ctx context.Context, seriesList []Series, backgroundErrors *[]error) error {
	sharedCfg, err := s.Shared.Config(ctx)
	if err != nil || !sharedCfg.HasMetadata() {
		return nil
	}
	refreshed := 0
	for _, series := range seriesList {
		if refreshed >= maxRefreshSeries || ctx.Err() != nil {
			break
		}
		if series.Metadata.IMDbID == "" {
			continue
		}
		if series.LastRefreshAt != nil && time.Since(*series.LastRefreshAt) < metadataRefreshInterval {
			continue
		}
		// A partial catalog resumes on a short window; a complete one waits for the daily refresh.
		interval := metadataRetryInterval
		if series.LastRefreshAt != nil {
			interval = metadataRefreshInterval
		}
		claimed, err := s.Store.TaskDue(ctx, "metadata-"+series.ID, interval)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		refreshed++
		if _, err := s.refresh(ctx, series.ID, false); err != nil {
			*backgroundErrors = append(*backgroundErrors, err)
		}
	}
	return nil
}

func (s *Service) seriesWork(ctx context.Context, cfg Config, seriesList []Series, byProfile map[string]quality.Profile, fallback quality.Profile) ([]seriesWork, error) {
	work := make([]seriesWork, 0, len(seriesList))
	for _, series := range seriesList {
		if !series.Monitored || (series.AutoDownload != nil && !*series.AutoDownload) {
			continue
		}
		profile, ok := byProfile[series.ProfileID]
		if series.ProfileID == "" {
			profile, ok = fallback, fallback.ID != ""
		}
		if !ok || profile.ID == "" {
			continue
		}
		episodes, err := s.Store.Episodes(ctx, series.ID)
		if err != nil {
			return nil, err
		}
		work = append(work, seriesWork{series: series, profile: profile, wanted: s.wantedEpisodes(cfg, profile, episodes)})
	}
	return work, nil
}

// wantedEpisodes keeps the shared Needed policy.
func (s *Service) wantedEpisodes(cfg Config, profile quality.Profile, episodes []Episode) []Episode {
	wanted := make([]Episode, 0, len(episodes))
	for _, episode := range episodes {
		if errMsg := strings.TrimSpace(episode.Error); errMsg != "" && !strings.HasPrefix(errMsg, missingEpisodeError) {
			if !cfg.RetryFailed || !downloads.ShouldFallback(errMsg) {
				continue
			}
		}
		fresh := episode
		fresh.Files = s.presentEpisodeFiles(cfg, episode.Files)
		if Needed(profile, fresh) {
			wanted = append(wanted, episode)
		}
	}
	return wanted
}

// restoreLastSearch keeps an episode due when the provider was never reached.
func (s *Service) restoreLastSearch(ctx context.Context, episode Episode) {
	if episode.LastSearchAt == nil {
		_, _ = s.pool.Exec(ctx, `UPDATE tv_episodes SET data = json_remove(data, '$.lastSearchAt') WHERE id = ?1`, episode.ID)
		return
	}
	_, _ = s.pool.Exec(ctx, `UPDATE tv_episodes SET data = json_set(data, '$.lastSearchAt', ?2) WHERE id = ?1`,
		episode.ID, episode.LastSearchAt.UTC().Format(time.RFC3339Nano))
}

func (s *Service) resetFailedSearches(ctx context.Context, before []Acquisition) error {
	after, err := s.Store.Acquisitions(ctx)
	if err != nil {
		return err
	}
	old := make(map[string]string, len(before))
	for _, acquisition := range before {
		old[acquisition.JobID] = acquisition.Status
	}
	for _, acquisition := range after {
		if acquisition.Status != "failed" || old[acquisition.JobID] == "failed" || !downloads.ShouldFallback(acquisition.Error) {
			continue
		}
		ids := normalizeList(acquisition.EpisodeIDs)
		if len(ids) == 0 {
			continue
		}
		// Blocking the failed release frees the episodes for alternate searches.
		encoded, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx,
			`UPDATE tv_episodes SET data = json_set(data, '$.lastSearchAt', json('null')) WHERE id IN (SELECT value FROM json_each(?1))`, string(encoded)); err != nil {
			return errors.New("tv: retry scheduling failed")
		}
	}
	return nil
}

// activeEpisodeIDs maps episodes with an in-flight or cancelled acquisition so only explicit grabs resume them.
func activeEpisodeIDs(acquisitions []Acquisition) map[string]bool {
	active := map[string]bool{}
	for _, acquisition := range acquisitions {
		switch acquisition.Status {
		case "queued", "downloading", "paused", "cancelled", "importing", "import-failed", "":
			for _, id := range acquisition.EpisodeIDs {
				active[id] = true
			}
		}
	}
	return active
}

func pollInterval(cfg Config) time.Duration {
	if cfg.PollMinutes <= 0 {
		return 15 * time.Minute
	}
	return time.Duration(cfg.PollMinutes) * time.Minute
}

func searchWindow(cfg Config) time.Duration {
	if cfg.SearchHours <= 0 {
		return 24 * time.Hour
	}
	return time.Duration(cfg.SearchHours) * time.Hour
}
