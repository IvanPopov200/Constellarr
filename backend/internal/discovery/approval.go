package discovery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const (
	approvalTimeout    = 3 * time.Minute
	domainSyncTimeout  = 2 * time.Minute
	approvalRetryDelay = 90
	approvalAttemptCap = 5
	approvalResumeSize = 20
	trackedBatchSize   = 100
	SyncInterval       = 30 * time.Second
)

// Approve keeps the request in "approving" until the owning module confirms the add; a failed add is never reported as approved.
// Approving a request already in "approving" retries the stored attempt unchanged.
func (s *Service) Approve(ctx context.Context, actor, id string, input ApproveInput) (Request, error) {
	note, err := plainText(input.Note, maxNoteRunes, false)
	if err != nil {
		return Request{}, err
	}
	release, ok := s.claimApproval(id)
	if !ok {
		return Request{}, fmt.Errorf("%w: this request is already being approved", ErrConflict)
	}
	defer release()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Request{}, errors.New("discovery: the approval could not be recorded")
	}
	defer tx.Rollback(ctx)
	request, err := s.lockRequest(ctx, tx, id)
	if err != nil {
		return Request{}, err
	}
	switch request.Status {
	case StatusApproved, StatusAvailable:
		// Approving twice is a no-op that keeps the existing library association.
		if err := tx.Commit(ctx); err != nil {
			return Request{}, errors.New("discovery: the approval could not be recorded")
		}
		return request, nil
	case StatusApproving:
		if err := tx.Commit(ctx); err != nil {
			return Request{}, errors.New("discovery: the approval could not be recorded")
		}
		return s.finishApproval(ctx, id)
	case StatusPending:
	default:
		return Request{}, fmt.Errorf("%w: only pending requests can be approved", ErrConflict)
	}
	// A season request always monitors every episode of its seasons, so monitoring choices do not apply to it.
	if len(request.Seasons) > 0 {
		input.Monitored, input.MonitorMode = new(true), ""
	}
	state, err := s.approvalState(input, request.Delivery.Approval)
	if err != nil {
		return Request{}, err
	}
	switch input.Search {
	case "":
	case "auto":
		state.Manual = false
	case "manual":
		state.Manual = true
	default:
		return Request{}, fmt.Errorf("%w: search must be auto or manual", ErrInvalid)
	}
	if err := s.validateEdits(ctx, request.MediaType, state); err != nil {
		return Request{}, err
	}
	delivery := request.Delivery
	delivery.Attempts = 0
	delivery.Phase = StatusApproving
	delivery.Message = ""
	delivery.Approval = &state
	if err := s.setApproving(ctx, tx, request.ID, actor, note, delivery); err != nil {
		return Request{}, err
	}
	if err := s.addEvent(ctx, tx, request.ID, actor, "approving", request.Status, StatusApproving, note); err != nil {
		return Request{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Request{}, errors.New("discovery: the approval could not be recorded")
	}
	s.publish(request.ID)
	return s.finishApproval(ctx, request.ID)
}

// claimApproval reserves a request for one approval attempt; release lets the next attempt run.
func (s *Service) claimApproval(id string) (func(), bool) {
	if _, running := s.approvals.LoadOrStore(id, struct{}{}); running {
		return nil, false
	}
	return func() { s.approvals.Delete(id) }, true
}

// approvalState keeps earlier edits when a resume only repeats the decision.
func (s *Service) approvalState(input ApproveInput, previous *ApprovalState) (ApprovalState, error) {
	state := ApprovalState{Monitored: true}
	if previous != nil {
		state = *previous
	}
	if input.Monitored != nil {
		state.Monitored = *input.Monitored
	}
	if value := strings.TrimSpace(input.ProfileID); value != "" {
		state.ProfileID = value
	}
	if value := strings.TrimSpace(input.RootID); value != "" {
		state.RootID = value
	}
	if value := strings.TrimSpace(input.SubtitleProfileID); value != "" {
		state.SubtitleProfileID = value
	}
	if value := strings.ToLower(strings.TrimSpace(input.MonitorMode)); value != "" {
		if !validMonitorMode(value) {
			return ApprovalState{}, fmt.Errorf("%w: monitor mode must be all, future, missing, existing, first, latest, or none", ErrInvalid)
		}
		state.MonitorMode = value
	}
	return state, nil
}

func validMonitorMode(mode string) bool {
	switch mode {
	case "all", "future", "missing", "existing", "first", "latest", "none":
		return true
	default:
		return false
	}
}

// validateEdits checks approver choices against the domain configuration before any state changes.
func (s *Service) validateEdits(ctx context.Context, mediaType string, state ApprovalState) error {
	switch mediaType {
	case MediaMovie, MediaTV:
		if state.ProfileID != "" {
			if err := s.validateProfile(ctx, mediaType, state.ProfileID); err != nil {
				return err
			}
		}
		if state.RootID != "" {
			if err := s.validateRoot(ctx, mediaType, state.RootID); err != nil {
				return err
			}
		}
		if state.MonitorMode != "" && mediaType != MediaTV {
			return fmt.Errorf("%w: a monitor mode applies to TV requests only", ErrInvalid)
		}
		shared := s.tv.Shared
		if mediaType == MediaMovie {
			shared = s.movies.Store
		}
		if _, err := shared.SubtitleProfile(ctx, state.SubtitleProfileID); err != nil {
			if errors.Is(err, movies.ErrInvalid) {
				return fmt.Errorf("%w: subtitle profile does not exist", ErrInvalid)
			}
			return err
		}
	case MediaMusic:
		if state.ProfileID != "" || state.SubtitleProfileID != "" || state.RootID != "" || state.MonitorMode != "" {
			return fmt.Errorf("%w: music requests cannot set a quality profile, subtitles, root folder, or monitor mode", ErrInvalid)
		}
	}
	return nil
}

func (s *Service) validateProfile(ctx context.Context, mediaType, profileID string) error {
	if mediaType == MediaTV {
		if _, err := s.tv.Shared.Profile(ctx, profileID); err != nil {
			if errors.Is(err, movies.ErrNotFound) {
				return fmt.Errorf("%w: quality profile does not exist", ErrInvalid)
			}
			return err
		}
		return nil
	}
	if _, err := s.movies.Store.Profile(ctx, profileID); err != nil {
		if errors.Is(err, movies.ErrNotFound) {
			return fmt.Errorf("%w: quality profile does not exist", ErrInvalid)
		}
		return err
	}
	return nil
}

func (s *Service) validateRoot(ctx context.Context, mediaType, rootID string) error {
	roots := []movies.RootFolder{}
	if mediaType == MediaTV {
		cfg, err := s.tv.Store.Config(ctx)
		if err != nil {
			return err
		}
		roots = cfg.RootFolders
	} else {
		cfg, err := s.movies.Store.Config(ctx)
		if err != nil {
			return err
		}
		roots = cfg.RootFolders
	}
	for _, root := range roots {
		if root.ID == rootID {
			return nil
		}
	}
	return fmt.Errorf("%w: root folder does not exist", ErrInvalid)
}

// finishApproval adds the media through the owning module and records the exact library association.
func (s *Service) finishApproval(ctx context.Context, id string) (Request, error) {
	request, err := s.requestByID(ctx, s.pool, id)
	if err != nil {
		return Request{}, err
	}
	if request.Status != StatusApproving || request.Delivery.Approval == nil {
		return request, nil
	}
	state := *request.Delivery.Approval
	libraryID, err := s.addToLibrary(ctx, request, state)
	if err != nil {
		detail := publicMessage(err)
		s.recordApprovalFailure(ctx, request, detail)
		return Request{}, fmt.Errorf("%w: %s", ErrUpstream, detail)
	}
	// The media exists now, so the decision must be recorded even if the caller disconnected.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), approvalTimeout)
	defer cancel()
	tx, err := s.pool.Begin(writeCtx)
	if err != nil {
		return Request{}, errors.New("discovery: the approval could not be recorded")
	}
	defer tx.Rollback(writeCtx)
	current, err := s.lockRequest(writeCtx, tx, id)
	if err != nil {
		return Request{}, err
	}
	if current.Status != StatusApproving {
		// A decision landed while the module was adding the media; keep that decision and note the outcome.
		if err := s.addEvent(writeCtx, tx, current.ID, current.DecidedBy, "library-added", current.Status, current.Status,
			"The media was added to the library"); err != nil {
			return Request{}, err
		}
		if err := tx.Commit(writeCtx); err != nil {
			return Request{}, errors.New("discovery: the approval could not be recorded")
		}
		return s.refresh(ctx, current.ID)
	}
	delivery := current.Delivery
	delivery.Phase = PhaseSearching
	delivery.Message = ""
	delivery.Available = false
	delivery.Approval = &state
	if err := s.setDecision(writeCtx, tx, current.ID, StatusApproved, current.DecidedBy, current.DecisionNote, libraryID, delivery); err != nil {
		return Request{}, err
	}
	if err := s.addEvent(writeCtx, tx, current.ID, current.DecidedBy, "approved", StatusApproving, StatusApproved,
		"The media was added to the library"); err != nil {
		return Request{}, err
	}
	if err := tx.Commit(writeCtx); err != nil {
		return Request{}, errors.New("discovery: the approval could not be recorded")
	}
	updated, err := s.refresh(ctx, id)
	if err != nil {
		return Request{}, err
	}
	s.notify(ctx, updated)
	// Others asking for what this approval monitored are served by it.
	if state.Monitored {
		s.fulfilRequests(ctx, current.DecidedBy, current.MediaType, current.ProviderID, libraryID, current.Seasons)
	}
	// Seasons the provider could not list yet stay monitored and are searched later, and the approver hears which.
	searched, deferred := current.Seasons, []int(nil)
	if len(current.Seasons) > 0 {
		if _, loaded, err := s.tv.GetSeasons(ctx, libraryID, current.Seasons); err == nil {
			searched = loaded
			deferred = slices.DeleteFunc(slices.Clone(current.Seasons), func(season int) bool { return slices.Contains(loaded, season) })
		}
	}
	// Queue the owning module's monitor/search pass; automation already polls, this shortens the wait.
	if !state.Manual && (len(current.Seasons) == 0 || len(searched) > 0) {
		s.queueSearch(current.MediaType, libraryID, searched)
	}
	if refreshed, err := s.refreshDelivery(ctx, id); err == nil {
		updated = refreshed
	}
	updated.DeferredSeasons = deferred
	return updated, nil
}

func (s *Service) addToLibrary(ctx context.Context, request Request, state ApprovalState) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, approvalTimeout)
	defer cancel()
	automatic := !state.Manual
	switch request.MediaType {
	case MediaMovie:
		automatic = automatic && state.Monitored
		movie, err := s.movies.Add(ctx, movies.AddInput{
			IMDbID: request.ProviderID,
			Metadata: metadata.Title{
				IMDbID: request.ProviderID, Title: request.Title, Year: request.Year,
				Type: MediaMovie, Poster: request.Poster,
			},
			Monitored:         state.Monitored,
			AutoDownload:      &automatic,
			ProfileID:         state.ProfileID,
			RootID:            state.RootID,
			SubtitleProfileID: state.SubtitleProfileID,
		})
		if err != nil {
			return "", err
		}
		if state.Direct {
			return movie.ID, nil
		}
		// Add returns an existing catalogue entry unchanged, so the approver's choices are applied here;
		// choosing to search turns on automatic downloads, while choosing a release by hand leaves them as they were.
		if _, err := s.movies.Update(ctx, movie.ID, movies.UpdateInput{Movie: movies.Movie{
			Monitored: movie.Monitored || state.Monitored, ProfileID: state.ProfileID, RootID: state.RootID,
			Tags: movie.Tags, Collection: movie.Collection,
		}, AutoDownload: enabled(automatic), SubtitleProfileID: chosen(state.SubtitleProfileID)}); err != nil {
			return "", err
		}
		return movie.ID, nil
	case MediaTV:
		mode := cmp.Or(state.MonitorMode, "all")
		// A season request adds the series monitoring nothing, then monitors every episode of those seasons.
		seasons := len(request.Seasons) > 0
		input := tv.AddInput{
			IMDbID: request.ProviderID,
			Metadata: metadata.Title{
				IMDbID: request.ProviderID, Title: request.Title, Year: request.Year,
				Type: "series", Poster: request.Poster,
			},
			Monitored: state.Monitored && !seasons, MonitorMode: mode, AutoDownload: &automatic,
			ProfileID: state.ProfileID, SubtitleProfileID: state.SubtitleProfileID, RootID: state.RootID,
		}
		if seasons {
			input.MonitorMode = "none"
		}
		series, err := s.tv.Add(ctx, input)
		if err != nil {
			return "", err
		}
		if state.Direct {
			return series.ID, nil
		}
		edit := tv.Series{Monitored: series.Monitored || input.Monitored, ProfileID: state.ProfileID, SubtitleProfileID: chosen(state.SubtitleProfileID), RootID: state.RootID, Tags: series.Tags}
		// Approving seasons of a series that already monitors others keeps its automatic-download setting; the seasons follow the approval.
		if state.Monitored && (!seasons || !series.Monitored) {
			edit.AutoDownload = enabled(automatic)
		}
		// A whole-series choice, even No episodes, replaces seasons approved earlier.
		if !seasons {
			edit.MonitoredSeasons = []int{}
		}
		if input.Monitored {
			edit.MonitorMode = mode
		}
		if _, err := s.tv.Update(ctx, series.ID, edit); err != nil {
			return "", err
		}
		if seasons {
			_, err = s.tv.MonitorSeasons(ctx, series.ID, request.Seasons)
		}
		return series.ID, err
	case MediaMusic:
		if s.music == nil {
			return "", fmt.Errorf("%w: music is not configured on this server", ErrNotConfigured)
		}
		item, err := s.music.Add(ctx, MusicAddInput{ID: request.ProviderID, Title: request.Title, Year: request.Year})
		if err != nil {
			if errors.Is(err, ErrNotConfigured) {
				return "", err
			}
			if errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) {
				return "", err
			}
			return "", fmt.Errorf("%w: the music library rejected the add: %s", ErrUpstream, sanitize(err.Error()))
		}
		if id := strings.TrimSpace(item.ID); id != "" {
			return id, nil
		}
		return request.ProviderID, nil
	}
	return "", fmt.Errorf("%w: unknown media type", ErrInvalid)
}

// chosen leaves a title's subtitle selection alone unless the approver picked one.
func chosen(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// enabled turns a true choice into a setting and leaves a false one unset, so the saved value stays.
func enabled(value bool) *bool {
	if !value {
		return nil
	}
	return &value
}

// fulfilRequests approves the pending requests a monitoring add or approval serves, crediting whoever made it.
func (s *Service) fulfilRequests(ctx context.Context, actor, mediaType, providerID, libraryID string, seasons []int) {
	covered := func(Request) bool { return true }
	if mediaType == MediaTV {
		// A season approval credits only requests sharing a season with it; others the library serves on its own.
		covered = func(request Request) bool {
			if len(request.Seasons) == 0 {
				return len(seasons) == 0
			}
			shared := len(seasons) == 0 || slices.ContainsFunc(request.Seasons, func(season int) bool { return slices.Contains(seasons, season) })
			return shared && s.covers(ctx, libraryID, request.Seasons)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM discovery_requests WHERE media_type = ?1 AND provider_id = ?2 AND status = 'pending'`, mediaType, providerID)
	if err != nil {
		logger.Warn("discovery requests for an added title could not be read", "error", err)
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := s.fulfilRequest(ctx, actor, id, libraryID, covered); err != nil {
			logger.Warn("discovery request for an added title stays open", "request", id, "error", err)
		}
	}
}

// fulfilRequest approves one pending request when covered accepts what it asks for.
func (s *Service) fulfilRequest(ctx context.Context, actor, id, libraryID string, covered func(Request) bool) error {
	request, err := s.requestByID(ctx, s.pool, id)
	if err != nil || request.Status != StatusPending || !covered(request) {
		return err
	}
	// The title's current delivery is saved with the fulfilment, so a download that already failed is reported once.
	request.LibraryID = libraryID
	delivery, available, err := s.deliveryState(ctx, request)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// A request changed meanwhile, such as one widened, waits for the next pass, which judges it afresh.
	locked, err := s.lockRequest(ctx, tx, id)
	if err != nil || locked.Status != StatusPending || !locked.UpdatedAt.Equal(request.UpdatedAt) {
		return err
	}
	// Without an actor the title was added or monitored outside Requests, so the library, not a person, fulfilled it.
	note, action := "Added to the library", "approved"
	if actor == "" {
		note, action = "The library is already monitoring this title", "library-added"
	}
	if err := s.setDecision(ctx, tx, id, StatusApproved, actor, note, libraryID, delivery); err != nil {
		return err
	}
	if err := s.addEvent(ctx, tx, id, actor, action, StatusPending, StatusApproved, note); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// A title already on disk moves straight on to available, which notifies by itself.
	if available {
		_, err := s.refreshDelivery(ctx, id)
		return err
	}
	updated, err := s.refresh(ctx, id)
	if err != nil {
		return err
	}
	s.notify(ctx, updated)
	return nil
}

// monitoredInLibrary finds the request's title monitored in the library, however and whenever that happened.
func (s *Service) monitoredInLibrary(ctx context.Context, request Request) (string, bool) {
	switch request.MediaType {
	case MediaMovie:
		movie, err := s.movies.Store.FindIMDb(ctx, request.ProviderID)
		return movie.ID, err == nil && movie.Monitored
	case MediaTV:
		found, err := s.tv.Store.FindIMDb(ctx, request.ProviderID)
		if err != nil || !found.Monitored {
			return found.ID, false
		}
		if len(request.Seasons) == 0 {
			return found.ID, cmp.Or(found.MonitorMode, "all") != "none"
		}
		return found.ID, s.covers(ctx, found.ID, request.Seasons)
	}
	return "", false
}

// covers reports whether a monitored series wants some seasons, judged by episode flags and files like pendingRequests.
func (s *Service) covers(ctx context.Context, seriesID string, seasons []int) bool {
	series, loaded, err := s.tv.GetSeasons(ctx, seriesID, seasons)
	if err != nil || !series.Monitored {
		return false
	}
	base := cmp.Or(series.MonitorMode, "all")
	return !slices.ContainsFunc(seasons, func(season int) bool {
		known := false
		for _, episode := range series.Episodes {
			if episode.Season == season && !episode.Monitored && !episode.HasFile() {
				return true
			}
			known = known || episode.Season == season
		}
		// Episodes the provider has not listed yet get the policy, so a season not fully listed needs one that wants them.
		return !(known && slices.Contains(loaded, season)) && !slices.Contains(series.MonitoredSeasons, season) && base != "all" && base != "missing"
	})
}

func (s *Service) recordApprovalFailure(ctx context.Context, request Request, detail string) {
	// The caller context may already be expired; the failure still has to be durable.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	delivery := request.Delivery
	delivery.Attempts++
	delivery.Phase = StatusApproving
	delivery.Message = detail
	if err := s.setDelivery(writeCtx, s.pool, request.ID, delivery); err != nil {
		logger.Warn("discovery approval state could not be saved", "request", request.ID, "error", err)
	}
	if err := s.addEvent(writeCtx, s.pool, request.ID, request.DecidedBy, "approve-failed", StatusApproving, StatusApproving, detail); err != nil {
		logger.Warn("discovery approval audit could not be saved", "request", request.ID, "error", err)
	}
	s.publish(request.ID)
}

// revertApproval returns a repeatedly failing approval to the queue so no request stays stuck.
func (s *Service) revertApproval(ctx context.Context, request Request) error {
	message := request.Delivery.Message
	if message == "" {
		message = "the library module could not complete this approval"
	}
	delivery := request.Delivery
	delivery.Phase = PhaseFailed
	delivery.Message = message
	if err := s.setStatus(ctx, s.pool, request.ID, StatusPending, delivery); err != nil {
		return err
	}
	if err := s.addEvent(ctx, s.pool, request.ID, request.DecidedBy, "approve-reverted", StatusApproving, StatusPending, message); err != nil {
		return err
	}
	updated, err := s.refresh(ctx, request.ID)
	if err != nil {
		return err
	}
	s.notify(ctx, updated)
	return nil
}

// queueSearch searches for one added movie or series in the background, waiting for a running automation pass rather than
// being dropped by it; music queues one collapsed pass of its module.
func (s *Service) queueSearch(mediaType, libraryID string, seasons []int) {
	if mediaType == MediaMovie || mediaType == MediaTV {
		s.workers.Go(func() {
			ctx, cancel := context.WithTimeout(s.baseContext(), domainSyncTimeout)
			defer cancel()
			search := s.movies.SearchNow
			if mediaType == MediaTV {
				search = s.tv.SearchNow
			}
			// A season approval searches only its seasons, which loaded at approval, even when the series downloads nothing else automatically.
			if len(seasons) > 0 {
				search = func(ctx context.Context, id string) (err error) {
					for _, season := range seasons {
						_, failed := s.tv.AutoSearch(ctx, id, tv.Target{Season: season})
						err = errors.Join(err, failed)
					}
					return err
				}
			}
			if err := search(ctx, libraryID); err != nil {
				logger.Debug("discovery search for an added title skipped", "type", mediaType, "id", libraryID, "error", err)
			}
		})
		return
	}
	if !s.queueMu.TryLock() {
		return
	}
	s.workers.Go(func() {
		defer s.queueMu.Unlock()
		ctx, cancel := context.WithTimeout(s.baseContext(), domainSyncTimeout)
		defer cancel()
		switch mediaType {
		case MediaMusic:
			// The music hook opts in through Sync; throttled so a queued pass respects the module's schedule.
			if syncer, ok := s.music.(musicSyncer); ok {
				if err := syncer.Sync(ctx, false); err != nil {
					logger.Debug("discovery music search queue skipped", "error", err)
				}
			}
		}
	})
}
