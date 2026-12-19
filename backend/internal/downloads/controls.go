package downloads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/transferpolicy"
)

const (
	pauseReasonManual = "manual"
	policyPoll        = time.Second
)

// InvalidPolicyError matches ErrInvalid while carrying the policy package's user-facing reason.
type InvalidPolicyError string

func (e InvalidPolicyError) Error() string        { return string(e) }
func (e InvalidPolicyError) Is(target error) bool { return target == ErrInvalid }

// jobControl tracks one job's live cancellation and the user intent recorded for it.
type jobControl struct {
	id string

	mu     sync.Mutex
	cancel context.CancelFunc
	intent string
}

func (c *jobControl) stop() {
	c.mu.Lock()
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *jobControl) intentValue() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.intent
}

func (m *Manager) control(id string) *jobControl {
	m.controlsMu.Lock()
	defer m.controlsMu.Unlock()
	if control := m.controls[id]; control != nil {
		return control
	}
	control := &jobControl{id: id}
	m.controls[id] = control
	return control
}

// noteIntent records a user action so a job claimed later still honors it.
func (m *Manager) noteIntent(id, intent string) *jobControl {
	control := m.control(id)
	control.mu.Lock()
	control.intent = intent
	control.mu.Unlock()
	return control
}

// clearIntent drops a recorded action that no longer applies.
func (m *Manager) clearIntent(control *jobControl) {
	control.mu.Lock()
	control.intent = ""
	idle := control.cancel == nil
	control.mu.Unlock()
	if idle {
		m.forgetControl(control)
	}
}

// dropIntent clears any recorded action for a job without creating a control entry.
func (m *Manager) dropIntent(id string) {
	m.controlsMu.Lock()
	control := m.controls[id]
	m.controlsMu.Unlock()
	if control != nil {
		m.clearIntent(control)
	}
}

// running reports whether this process is working on the job right now.
func (m *Manager) running(id string) bool {
	m.controlsMu.Lock()
	control := m.controls[id]
	m.controlsMu.Unlock()
	if control == nil {
		return false
	}
	control.mu.Lock()
	defer control.mu.Unlock()
	return control.cancel != nil
}

func (m *Manager) forgetControl(control *jobControl) {
	m.controlsMu.Lock()
	defer m.controlsMu.Unlock()
	if m.controls[control.id] != control {
		return
	}
	control.mu.Lock()
	idle := control.cancel == nil && control.intent == ""
	control.mu.Unlock()
	if idle {
		delete(m.controls, control.id)
	}
}

// beginJob registers a fresh job context, stopping it immediately when the user already acted.
func (m *Manager) beginJob(ctx context.Context, id string) (context.Context, *jobControl) {
	jobCtx, cancel := context.WithCancel(ctx)
	control := m.control(id)
	control.mu.Lock()
	control.cancel = cancel
	intent := control.intent
	control.mu.Unlock()
	if intent != "" {
		cancel()
	}
	return jobCtx, control
}

func (m *Manager) endJob(control *jobControl) {
	control.mu.Lock()
	control.cancel = nil
	idle := control.intent == ""
	control.mu.Unlock()
	if idle {
		m.forgetControl(control)
	}
}

// settleStop decides a job's state after its worker stopped without failing.
func (m *Manager) settleStop(ctx context.Context, q querier, id string, control *jobControl) error {
	switch control.intentValue() {
	case statusPaused, statusCancelled, statusFailed:
		return nil
	}
	// A policy hold keeps the job queued with its progress intact.
	if err := m.requeueHeld(ctx, q, id, ""); err != nil && !errors.Is(err, ErrConflict) {
		return err
	}
	return nil
}

// holdActive stops running jobs so a newly paused policy cannot keep transferring.
func (m *Manager) holdActive() {
	m.controlsMu.Lock()
	controls := make([]*jobControl, 0, len(m.controls))
	for _, control := range m.controls {
		controls = append(controls, control)
	}
	m.controlsMu.Unlock()
	for _, control := range controls {
		control.stop()
	}
}

// watchPolicy stops running jobs whenever the resolved policy pauses them, including a pause that landed before it started.
func (m *Manager) watchPolicy(ctx context.Context) {
	ticker := time.NewTicker(policyPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.recheckSpace(ctx)
			if !m.policy.Allowed() {
				m.holdActive()
			}
		}
	}
}

func (m *Manager) Policy() *transferpolicy.Controller { return m.policy }

func (m *Manager) PolicySnapshot() transferpolicy.Snapshot { return m.policy.Snapshot() }

func policyError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, transferpolicy.ErrInvalid) {
		return InvalidPolicyError(strings.TrimPrefix(err.Error(), "transferpolicy: "))
	}
	return err
}

func (m *Manager) UpdatePolicy(ctx context.Context, cfg transferpolicy.Config) (transferpolicy.Snapshot, error) {
	snapshot, err := m.policy.Update(ctx, cfg)
	if err != nil {
		return snapshot, policyError(err)
	}
	if snapshot.Effective.Paused {
		m.holdActive()
	}
	return snapshot, nil
}

// SetPaused switches the manual global pause and stops running jobs when it engages.
func (m *Manager) SetPaused(ctx context.Context, paused bool) (transferpolicy.Snapshot, error) {
	snapshot, err := m.policy.SetPaused(ctx, paused)
	if err != nil {
		return snapshot, policyError(err)
	}
	if snapshot.Effective.Paused {
		m.holdActive()
	}
	if !paused {
		m.retryProvider()
	}
	return snapshot, nil
}

// Pause stops one job; pausing an already paused job is a no-op.
func (m *Manager) Pause(ctx context.Context, id string) (Job, error) {
	job, err := m.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if job.Protocol == "torrent" {
		source := m.torrentSource()
		if source == nil {
			return Job{}, ErrNotConfigured
		}
		live, err := source.Pause(ctx, id)
		if err != nil {
			return Job{}, err
		}
		return m.saveTorrent(ctx, live, job.ReleaseID)
	}
	control := m.noteIntent(id, statusPaused)
	paused, err := m.pauseJob(ctx, m.pool, id)
	if err != nil {
		m.clearIntent(control)
		return Job{}, err
	}
	control.stop()
	return paused, nil
}

// Resume requeues one paused job; resuming work that is not paused is a no-op.
func (m *Manager) Resume(ctx context.Context, id string) (Job, error) {
	job, err := m.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if job.Protocol == "torrent" {
		source := m.torrentSource()
		if source == nil {
			return Job{}, ErrNotConfigured
		}
		live, err := source.Resume(ctx, id)
		if err != nil {
			return Job{}, err
		}
		return m.saveTorrent(ctx, live, job.ReleaseID)
	}
	control := m.control(id)
	resumed, err := m.resumeJob(ctx, m.pool, id)
	if err != nil {
		return Job{}, err
	}
	m.clearIntent(control)
	m.retryProvider()
	return resumed, nil
}

// Cancel stops one job, or dismisses a failed one, and keeps its history; the sweeper removes its workspace after a day or the retention period, whichever is longer.
func (m *Manager) Cancel(ctx context.Context, id string) (Job, error) {
	job, err := m.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if job.Protocol == "torrent" {
		source := m.torrentSource()
		if source == nil {
			return Job{}, ErrNotConfigured
		}
		live, err := source.Cancel(ctx, id)
		if err != nil {
			return Job{}, err
		}
		return m.saveTorrent(ctx, live, job.ReleaseID)
	}
	control := m.noteIntent(id, statusCancelled)
	cancelled, err := m.cancelJob(ctx, m.pool, id)
	if err != nil {
		m.clearIntent(control)
		return Job{}, err
	}
	control.stop()
	return cancelled, nil
}

// CancelFor stops the unfinished downloads grabbed for a movie, series or album that is being removed, since nothing could import them afterwards.
// Finished downloads keep their history and seeding.
func (m *Manager) CancelFor(ctx context.Context, mediaType, libraryID string) error {
	rows, err := m.pool.Query(ctx, `SELECT d.id FROM downloads d JOIN (
		SELECT job_id, 'movie' AS media_type, movie_id AS library_id FROM movie_acquisitions
		UNION ALL SELECT job_id, 'tv', series_id FROM tv_acquisitions
		UNION ALL SELECT job_id, 'music', album_id FROM music_acquisitions) a ON a.job_id = d.id
		WHERE a.media_type = ?1 AND a.library_id = ?2 AND d.status NOT IN ('completed', 'cancelled')`, mediaType, libraryID)
	if err != nil {
		return dbError("list downloads to cancel", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return dbError("list downloads to cancel", err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return dbError("list downloads to cancel", err)
	}
	for _, id := range ids {
		// The stored status of a torrent can trail the engine, so the live one decides.
		job, err := m.Get(ctx, id)
		if err == nil && job.Status != statusCompleted && job.Status != statusCancelled {
			_, err = m.Cancel(ctx, id)
		}
		// A download that finished or was removed in the meantime has nothing left to stop.
		if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

// Reorder puts the listed Usenet jobs first in the queue, in the given order.
func (m *Manager) Reorder(ctx context.Context, ids []string) error {
	if len(ids) == 0 || len(ids) > maxReorder {
		return fmt.Errorf("%w: list between 1 and %d downloads", ErrInvalid, maxReorder)
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	if _, err := m.pool.Exec(ctx,
		`UPDATE downloads SET queue_position = (SELECT min(key) FROM json_each(?1) WHERE value = downloads.id)
		 WHERE protocol = 'usenet' AND id IN (SELECT value FROM json_each(?1))`, string(encoded)); err != nil {
		return dbError("reorder downloads", err)
	}
	events.Publish(events.Downloads, "")
	// The transfer under way gives way to a queued job that now comes first, and requeues with its progress.
	var yields bool
	if err := m.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM downloads WHERE protocol = 'usenet' AND status = 'downloading') AND 'queued' = (
			SELECT status FROM downloads WHERE protocol = 'usenet' AND status IN ('queued', 'downloading')
			ORDER BY `+queueOrder+` LIMIT 1)`).Scan(&yields); err != nil {
		return dbError("reorder downloads", err)
	}
	if yields {
		m.holdActive()
	}
	return nil
}

// Reject stops a download and marks it failed so library automation blocklists the release and falls back when automatic downloads are enabled.
func (m *Manager) Reject(ctx context.Context, id string) (Job, error) {
	job, err := m.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if job.Protocol == "torrent" {
		source, ok := m.torrentSource().(torrentRejecter)
		if !ok {
			return Job{}, ErrNotConfigured
		}
		live, err := source.Reject(ctx, id)
		if err != nil {
			return Job{}, err
		}
		saved, err := m.saveTorrent(ctx, live, job.ReleaseID)
		if err == nil {
			m.NotifyFinished()
		}
		return saved, err
	}
	control := m.noteIntent(id, statusFailed)
	rejected, err := m.rejectJob(ctx, m.pool, id)
	if err != nil {
		m.clearIntent(control)
		return Job{}, err
	}
	control.stop()
	m.NotifyFinished()
	return rejected, nil
}
