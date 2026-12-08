package discovery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

var logger = applog.New("discovery")

// Start runs the recovery and library-tracking loop; Close stops it.
func (s *Service) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.cancelMu.Lock()
		s.cancel = cancel
		s.runCtx = runCtx
		s.cancelMu.Unlock()
		s.workers.Go(func() { s.runExplore(runCtx) })
		s.workers.Go(func() {
			ticker := time.NewTicker(SyncInterval)
			defer ticker.Stop()
			for {
				if err := operations.TrackJob("requests", func() error { _, err := s.Sync(runCtx); return err }); err != nil && runCtx.Err() == nil && !errors.Is(err, ErrConflict) {
					logger.Warn("discovery synchronization needs attention", "error", err)
				}
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
				}
			}
		})
	})
}

func (s *Service) Close() {
	s.cancelMu.Lock()
	cancel := s.cancel
	s.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.workers.Wait()
}

func (s *Service) baseContext() context.Context {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.runCtx != nil {
		return s.runCtx
	}
	return context.Background()
}

// Sync resumes interrupted approvals and refreshes delivery state for approved requests.
func (s *Service) Sync(ctx context.Context) (SyncResult, error) {
	if !s.syncMu.TryLock() {
		return SyncResult{}, ErrConflict
	}
	defer s.syncMu.Unlock()
	result := SyncResult{}
	resumes, err := s.approvalsToResume(ctx, approvalRetryDelay, approvalResumeSize)
	if err != nil {
		return result, err
	}
	for _, request := range resumes {
		if ctx.Err() != nil {
			break
		}
		release, ok := s.claimApproval(request.ID)
		if !ok {
			continue
		}
		// Re-read under the claim: an approval that finished meanwhile must be neither retried nor reverted.
		current, err := s.requestByID(ctx, s.pool, request.ID)
		if err != nil || current.Status != StatusApproving {
			release()
			continue
		}
		if current.Delivery.Attempts >= approvalAttemptCap {
			err := s.revertApproval(ctx, current)
			release()
			if err != nil {
				return result, err
			}
			result.Reverted++
			continue
		}
		_, err = s.finishApproval(ctx, current.ID)
		release()
		if err != nil {
			result.Failed++
			continue
		}
		result.Approved++
	}
	pending, err := s.pendingRequests(ctx, s.pendingAfter, trackedBatchSize)
	if err != nil {
		return result, err
	}
	s.pendingAfter = ""
	if len(pending) == trackedBatchSize {
		s.pendingAfter = pending[len(pending)-1].ID
	}
	for _, request := range pending {
		if libraryID, ok := s.monitoredInLibrary(ctx, request); ok && ctx.Err() == nil {
			same := func(current Request) bool { return current.UpdatedAt.Equal(request.UpdatedAt) }
			if err := s.fulfilRequest(ctx, "", request.ID, libraryID, same); err != nil {
				result.Failed++
				continue
			}
			result.Approved++
		}
	}
	tracked, err := s.trackedRequests(ctx, trackedBatchSize)
	if err != nil {
		return result, err
	}
	for _, request := range tracked {
		if ctx.Err() != nil {
			break
		}
		updated, err := s.refreshDelivery(ctx, request.ID)
		if err != nil {
			continue
		}
		if updated.UpdatedAt.After(request.UpdatedAt) {
			result.Updated++
		}
		if updated.Status == StatusAvailable && request.Status != StatusAvailable {
			result.Available++
		}
	}
	if err := s.markTask(ctx, "sync"); err != nil {
		return result, err
	}
	return result, nil
}

// refreshDelivery maps the owning module's state onto the request; it reports whether the request moved to available.
func (s *Service) refreshDelivery(ctx context.Context, id string) (Request, error) {
	request, err := s.requestByID(ctx, s.pool, id)
	if err != nil {
		return Request{}, err
	}
	if request.Status != StatusApproved && request.Status != StatusAvailable {
		return request, nil
	}
	delivery, available, err := s.currentDelivery(ctx, &request)
	if err != nil {
		return Request{}, err
	}
	return s.saveDelivery(ctx, request, delivery, available)
}

// currentDelivery reads the title's state for the request, following a title removed and added again to its new library ID.
func (s *Service) currentDelivery(ctx context.Context, request *Request) (Delivery, bool, error) {
	delivery, available, err := s.deliveryState(ctx, *request)
	if err != nil || delivery.Phase != PhaseRemoved {
		return delivery, available, err
	}
	if libraryID, ok := s.libraryIdentity(ctx, request.MediaType, request.ProviderID); ok && libraryID != request.LibraryID {
		request.LibraryID = libraryID
		return s.deliveryState(ctx, *request)
	}
	return delivery, available, nil
}

// saveDelivery stores a delivery computed from request unless the request changed meanwhile, which the next pass judges afresh.
func (s *Service) saveDelivery(ctx context.Context, request Request, delivery Delivery, available bool) (Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Request{}, errors.New("discovery: request state could not be saved")
	}
	defer tx.Rollback(ctx)
	current, err := s.lockRequest(ctx, tx, request.ID)
	if err != nil {
		return Request{}, err
	}
	if !current.UpdatedAt.Equal(request.UpdatedAt) || current.Status != request.Status {
		return current, tx.Commit(ctx)
	}
	relinked := current.LibraryID != request.LibraryID
	if relinked {
		if _, err := tx.Exec(ctx, `UPDATE discovery_requests SET library_id = ?2, updated_at = ?3 WHERE id = ?1`, request.ID, request.LibraryID, time.Now().UTC()); err != nil {
			return Request{}, errors.New("discovery: request state could not be saved")
		}
	}
	// A request follows its title both ways: it becomes available once complete, and returns to approved, quietly,
	// when the title stops being complete, such as a series with a newly aired episode.
	moved := available != (request.Status == StatusAvailable)
	var notified bool
	switch {
	case moved:
		from, to, action, message := StatusApproved, StatusAvailable, "available", "The media is available in the library"
		if !available {
			from, to, action, message = StatusAvailable, StatusApproved, "incomplete", "The library no longer has everything requested"
		}
		if available {
			delivery.Phase = PhaseAvailable
			delivery.Available = true
			delivery.Message = "In the library"
		}
		// Only the first arrival notifies; a title that comes back after a gap just updates.
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM discovery_request_events WHERE request_id = ?1 AND action = 'available')`, request.ID).Scan(&notified); err != nil {
			return Request{}, errors.New("discovery: request state could not be saved")
		}
		if err := s.setStatus(ctx, tx, request.ID, to, delivery); err != nil {
			return Request{}, err
		}
		if err := s.addEvent(ctx, tx, request.ID, "system", action, from, to, message); err != nil {
			return Request{}, err
		}
	case !equalDelivery(delivery, request.Delivery):
		if err := s.setDelivery(ctx, tx, request.ID, delivery); err != nil {
			return Request{}, err
		}
	case !relinked:
		return request, tx.Commit(ctx)
	}
	if err := tx.Commit(ctx); err != nil {
		return Request{}, errors.New("discovery: request state could not be saved")
	}
	updated, err := s.refresh(ctx, request.ID)
	if err != nil {
		return Request{}, err
	}
	// Report one failure per transition so a failing download is not reported on every pass; notify publishes too.
	if moved && available && !notified || !moved && delivery.Phase == PhaseFailed && request.Delivery.Phase != PhaseFailed {
		s.notify(ctx, updated)
	} else {
		s.publish(request.ID)
	}
	return updated, nil
}

func equalDelivery(a, b Delivery) bool {
	left, errA := encodeJSON(a)
	right, errB := encodeJSON(b)
	return errA == nil && errB == nil && left == right
}

func (s *Service) deliveryState(ctx context.Context, request Request) (Delivery, bool, error) {
	switch request.MediaType {
	case MediaMovie:
		return s.movieDelivery(ctx, request)
	case MediaTV:
		return s.tvDelivery(ctx, request)
	case MediaMusic:
		return s.musicDelivery(ctx, request)
	default:
		return Delivery{Phase: PhaseUnknown}, false, nil
	}
}

func (s *Service) movieDelivery(ctx context.Context, request Request) (Delivery, bool, error) {
	movie, err := s.movies.Get(ctx, request.LibraryID)
	if err != nil {
		if errors.Is(err, movies.ErrNotFound) {
			return Delivery{Phase: PhaseRemoved, Message: "The library item was removed"}, false, nil
		}
		return Delivery{}, false, errors.New("discovery: the movie library could not be read")
	}
	present := 0
	for _, file := range movie.Files {
		if !file.Missing {
			present++
		}
	}
	if present > 0 {
		return Delivery{Phase: PhaseAvailable, Available: true, Message: "In the library"}, true, nil
	}
	delivery := Delivery{Phase: PhaseSearching}
	switch movie.Status {
	case "downloading":
		delivery.Phase = PhaseDownloading
		delivery.JobID, delivery.Progress = s.movieProgress(ctx, movie.ID)
	case "paused":
		delivery.Phase, delivery.Message = "paused", "Download paused"
	case "cancelled":
		delivery.Phase, delivery.Message = "cancelled", "Download cancelled; choose a release to try again"
	case "importing":
		delivery.Phase = PhaseImporting
	case "failed", "import-failed":
		delivery.Phase = PhaseFailed
		delivery.Message = sanitize(movie.Error)
	case "unmonitored":
		delivery.Phase = PhaseUnmonitored
	}
	return delivery, false, nil
}

// movieProgress reports the newest job for a movie without failing when the download state is missing.
func (s *Service) movieProgress(ctx context.Context, movieID string) (string, *float64) {
	if s.movies.Downloads == nil {
		return "", nil
	}
	acquisitions, err := s.movies.Store.Acquisitions(ctx)
	if err != nil {
		return "", nil
	}
	jobID := ""
	for _, acquisition := range acquisitions {
		if acquisition.MovieID != movieID {
			continue
		}
		switch acquisition.Status {
		case "queued", "downloading", "":
			jobID = acquisition.JobID
		}
	}
	if jobID == "" {
		return "", nil
	}
	job, err := s.movies.Downloads.Get(ctx, jobID)
	if err != nil || job.BytesTotal <= 0 {
		return jobID, nil
	}
	progress := float64(job.BytesDone) / float64(job.BytesTotal)
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	return jobID, &progress
}

func (s *Service) tvDelivery(ctx context.Context, request Request) (Delivery, bool, error) {
	series, loaded, err := tv.Series{}, []int(nil), error(nil)
	if len(request.Seasons) > 0 {
		series, loaded, err = s.tv.GetSeasons(ctx, request.LibraryID, request.Seasons)
	} else {
		series, err = s.tv.Get(ctx, request.LibraryID)
	}
	if err != nil {
		if errors.Is(err, tv.ErrNotFound) {
			return Delivery{Phase: PhaseRemoved, Message: "The library item was removed"}, false, nil
		}
		return Delivery{}, false, errors.New("discovery: the TV library could not be read")
	}
	delivery := Delivery{Phase: PhaseSearching, Done: series.Downloaded, Total: series.Total}
	if series.Total > 0 {
		progress := float64(series.Downloaded) / float64(series.Total)
		delivery.Progress = &progress
	}
	complete := series.Complete()
	if len(request.Seasons) > 0 {
		// Requested seasons are complete once loaded and every episode listed in each has a file, monitored or not.
		complete = len(loaded) == len(request.Seasons) && series.Downloaded == series.Total && !slices.ContainsFunc(request.Seasons, func(season int) bool {
			return !slices.ContainsFunc(series.Episodes, func(episode tv.Episode) bool { return episode.Season == season })
		})
	}
	if complete {
		return Delivery{Phase: PhaseAvailable, Available: true, Message: "In the library",
			Done: series.Downloaded, Total: series.Total, Progress: delivery.Progress}, true, nil
	}
	switch series.Status {
	case "downloading":
		delivery.Phase = PhaseDownloading
	case "paused":
		delivery.Phase, delivery.Message = "paused", "Download paused"
	case "cancelled":
		delivery.Phase, delivery.Message = "cancelled", "Download cancelled; choose a release to try again"
	case "importing":
		delivery.Phase = PhaseImporting
	case "failed", "import-failed":
		delivery.Phase = PhaseFailed
		delivery.Message = sanitize(series.Error)
	case "unmonitored":
		delivery.Phase = PhaseUnmonitored
	}
	return delivery, false, nil
}

func (s *Service) musicDelivery(ctx context.Context, request Request) (Delivery, bool, error) {
	if s.music == nil {
		return Delivery{Phase: PhaseUnknown, Message: "The music library is not configured"}, false, nil
	}
	item, err := s.music.Status(ctx, request.LibraryID)
	if err != nil {
		return Delivery{Phase: PhaseUnknown, Message: "The music library could not be read"}, false, nil
	}
	if item.Available {
		return Delivery{Phase: PhaseAvailable, Available: true, Message: "In the library"}, true, nil
	}
	delivery := Delivery{Phase: PhaseSearching}
	switch strings.ToLower(strings.TrimSpace(item.Status)) {
	case "downloading":
		delivery.Phase = PhaseDownloading
	case "paused":
		delivery.Phase, delivery.Message = "paused", "Download paused"
	case "cancelled":
		delivery.Phase, delivery.Message = "cancelled", "Download cancelled; choose a release to try again"
	case "importing":
		delivery.Phase = PhaseImporting
	case "failed":
		delivery.Phase = PhaseFailed
		delivery.Message = sanitize(item.Error)
	}
	return delivery, false, nil
}

// sanitize keeps stored and returned messages bounded and free of control characters.
func sanitize(value string) string {
	value = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if len(value) > 300 {
		value = strings.TrimSpace(value[:300])
	}
	return value
}

// publish hints clients that one request changed, without sending a notification.
func (s *Service) publish(id string) {
	events.Publish(events.Requests, id)
}

func (s *Service) notify(ctx context.Context, request Request) {
	s.publish(request.ID)
	if s.notifyFn == nil {
		return
	}
	s.notifyFn(ctx, request)
}

// refresh loads one request with display names, for single-request responses and notifications.
func (s *Service) refresh(ctx context.Context, id string) (Request, error) {
	request, err := s.requestByID(ctx, s.pool, id)
	if err != nil {
		return Request{}, err
	}
	s.namesFor(ctx, newNameResolver(s.userNameFn), &request)
	return request, nil
}
