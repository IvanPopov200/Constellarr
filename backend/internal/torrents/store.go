package torrents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

const jobColumns = `id, info_hash, name, title, release_id, source_id, source, status, magnet_uri, metainfo,
	private, bytes_done, uploaded, bytes_total, pieces_total, pieces_done, piece_bits, files,
	seed_ratio_limit, seed_time_limit_minutes, seeding_started_at, seeding_seconds, error,
	added_at, updated_at, completed_at`

// listColumns omits magnet URIs, metainfo and resume bitmaps so read paths cannot leak them.
const listColumns = `id, info_hash, name, title, release_id, source_id, source, status, private, bytes_done,
	uploaded, bytes_total, pieces_total, pieces_done, files, seed_ratio_limit,
	seed_time_limit_minutes, seeding_started_at, seeding_seconds, error, added_at, updated_at, completed_at, queue_position`

// maxReorder bounds the jobs one reorder request may place.
const maxReorder = 1000

type querier interface {
	Exec(context.Context, string, ...any) (db.CommandTag, error)
	Query(context.Context, string, ...any) (db.Rows, error)
	QueryRow(context.Context, string, ...any) db.Row
}

func storeError(op string, _ error) error {
	return fmt.Errorf("torrents: %s: database error", op)
}

// jsonList encodes values for json_each, which stands in for SQL arrays.
func jsonList(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	encoded, _ := json.Marshal(values)
	return string(encoded)
}

// scanJob reads a job and resolves its effective seed rule.
func (s *Service) scanJob(row interface{ Scan(...any) error }, extra ...any) (Job, error) {
	var (
		job            Job
		filesJSON      []byte
		seedingStarted *time.Time
		completedAt    *time.Time
	)
	err := row.Scan(append([]any{&job.ID, &job.InfoHash, &job.Name, &job.Title, &job.ReleaseID, &job.SourceID, &job.Source,
		&job.Status, &job.Private, &job.BytesDone, &job.Uploaded, &job.BytesTotal, &job.PiecesTotal,
		&job.PiecesDone, &filesJSON, &job.ratioOverride, &job.minutesOverride, &seedingStarted,
		&job.SeedingElapsed, &job.Error, &job.AddedAt, &job.UpdatedAt, &completedAt, &job.QueuePosition}, extra...)...)
	if err != nil {
		return Job{}, err
	}
	job.CompletedAt = completedAt
	job.Files = make([]File, 0)
	if len(filesJSON) > 0 {
		if err := json.Unmarshal(filesJSON, &job.Files); err != nil {
			return Job{}, errors.New("torrents: stored file list is invalid")
		}
	}
	if job.Files == nil {
		job.Files = []File{}
	}
	job.Ratio = ratioOf(job.Uploaded, job.BytesTotal)
	s.applySeedRule(&job)
	return job, nil
}

func (s *Service) jobByID(ctx context.Context, q querier, id string) (Job, error) {
	job, err := s.scanJob(q.QueryRow(ctx, `SELECT `+listColumns+` FROM torrent_jobs WHERE id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, storeError("load job", err)
	}
	return job, nil
}

func (s *Service) jobByInfoHash(ctx context.Context, q querier, hash string) (Job, error) {
	job, err := s.scanJob(q.QueryRow(ctx, `SELECT `+listColumns+` FROM torrent_jobs WHERE info_hash = ?1`, hash))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, storeError("load job", err)
	}
	return job, nil
}

type storedJob struct {
	Job
	metainfo []byte
	magnet   string
	bits     []byte
}

func (s *Service) storedByID(ctx context.Context, q querier, id string) (storedJob, error) {
	var (
		job            storedJob
		files          []byte
		seedingStarted *time.Time
		completedAt    *time.Time
	)
	err := q.QueryRow(ctx, `SELECT `+jobColumns+` FROM torrent_jobs WHERE id = ?1`, id).Scan(
		&job.ID, &job.InfoHash, &job.Name, &job.Title, &job.ReleaseID, &job.SourceID, &job.Source, &job.Status,
		&job.magnet, &job.metainfo, &job.Private, &job.BytesDone, &job.Uploaded, &job.BytesTotal,
		&job.PiecesTotal, &job.PiecesDone, &job.bits, &files, &job.ratioOverride,
		&job.minutesOverride, &seedingStarted, &job.SeedingElapsed, &job.Error, &job.AddedAt,
		&job.UpdatedAt, &completedAt)
	if errors.Is(err, db.ErrNoRows) {
		return storedJob{}, ErrNotFound
	}
	if err != nil {
		return storedJob{}, storeError("load job", err)
	}
	job.Job.Files = []File{}
	if len(files) > 0 {
		if err := json.Unmarshal(files, &job.Job.Files); err != nil {
			return storedJob{}, errors.New("torrents: stored file list is invalid")
		}
	}
	job.Job.CompletedAt = completedAt
	return job, nil
}

// jobIDs returns the IDs of every job in status in queue order: the ones a user placed first, then the rest as they were added.
func (s *Service) jobIDs(ctx context.Context, status string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM torrent_jobs WHERE status = ?1 ORDER BY queue_position IS NULL, queue_position, added_at, id`, status)
	if err != nil {
		return nil, storeError("list jobs", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, storeError("list jobs", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, storeError("list jobs", err)
	}
	return ids, nil
}

// linkedJobs returns the jobs matching where, newest first, each with the library item it was grabbed for; linkFilter limits the items read.
func (s *Service) linkedJobs(ctx context.Context, linkFilter, where string, args ...any) ([]Job, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+listColumns+`, `+downloads.LinkColumns+` FROM torrent_jobs `+
		downloads.LinkJoin("torrent_jobs.id", linkFilter)+` WHERE `+where+` ORDER BY added_at DESC, id DESC`, args...)
	if err != nil {
		return nil, storeError("list jobs", err)
	}
	defer rows.Close()
	jobs := make([]Job, 0)
	for rows.Next() {
		var link downloads.LinkScan
		job, err := s.scanJob(rows, link.Dest()...)
		if err == nil {
			job.Link, err = link.Link()
		}
		if err != nil {
			return nil, storeError("list jobs", err)
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, storeError("list jobs", err)
	}
	return jobs, nil
}

func (s *Service) countJobs(ctx context.Context, q querier, statuses ...string) (int, error) {
	var count int
	err := q.QueryRow(ctx, `SELECT count(*) FROM torrent_jobs WHERE status IN (SELECT value FROM json_each(?1))`, jsonList(statuses)).Scan(&count)
	if err != nil {
		return 0, storeError("count jobs", err)
	}
	return count, nil
}

func (s *Service) insertJob(ctx context.Context, q querier, job storedJob) (Job, error) {
	inserted, err := s.scanJob(q.QueryRow(ctx, `INSERT INTO torrent_jobs
		(id, info_hash, name, title, release_id, source_id, source, status, magnet_uri, metainfo, private)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)
		ON CONFLICT (info_hash) DO NOTHING RETURNING `+listColumns,
		job.ID, job.InfoHash, job.Name, job.Title, job.ReleaseID, job.SourceID, job.Source, statusQueued,
		job.magnet, job.metainfo, job.Private))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrConflict
	}
	if err != nil {
		return Job{}, storeError("create job", err)
	}
	events.Publish(events.Torrents, inserted.ID)
	return inserted, nil
}

// setPrivate repairs jobs stored by versions that never copied the metainfo private flag.
func (s *Service) setPrivate(ctx context.Context, q querier, id string) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET private = 1, updated_at = `+db.Now+` WHERE id = ?1`, id)
	if err != nil {
		return storeError("update job", err)
	}
	return nil
}

func (s *Service) saveMetadata(ctx context.Context, q querier, id, name string, total int64, pieces int, files []File, metainfo []byte, private bool) error {
	encoded, err := json.Marshal(files)
	if err != nil {
		return errors.New("torrents: the file list could not be encoded")
	}
	_, err = q.Exec(ctx, `UPDATE torrent_jobs SET name = ?2, bytes_total = ?3, pieces_total = ?4,
		files = ?5, metainfo = ?6, private = ?7, updated_at = `+db.Now+` WHERE id = ?1`,
		id, name, total, pieces, string(encoded), metainfo, private)
	if err != nil {
		return storeError("save metadata", err)
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) saveProgress(ctx context.Context, q querier, id string, done, uploaded int64, piecesDone int, bits []byte, seedingSeconds int64) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET bytes_done = ?2, uploaded = ?3, pieces_done = ?4,
		piece_bits = ?5, seeding_seconds = ?6, updated_at = `+db.Now+` WHERE id = ?1 AND status <> ?7`,
		id, done, uploaded, piecesDone, bits, seedingSeconds, statusCompleted)
	if err != nil {
		return storeError("save progress", err)
	}
	return nil
}

func (s *Service) setStatus(ctx context.Context, q querier, id, status, message string) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET status = ?2, error = ?3, updated_at = `+db.Now+` WHERE id = ?1`,
		id, status, message)
	if err != nil {
		return storeError("update job", err)
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) setStatusWhen(ctx context.Context, q querier, id, status, message string, protected ...string) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET status = ?2, error = ?3, updated_at = `+db.Now+`
		WHERE id = ?1 AND status NOT IN (SELECT value FROM json_each(?4))`, id, status, message, jsonList(protected))
	if err != nil {
		return storeError("update job", err)
	}
	events.Publish(events.Torrents, id)
	return nil
}

// setQueuedState requeues a held job unless a manual pause, cancel, or failure won the race.
func (s *Service) setQueuedState(ctx context.Context, q querier, id, reason string) error {
	return s.setStatusWhen(ctx, q, id, statusQueued, reason, statusPaused, statusCancelled, statusFailed)
}

// queueUnlessCancelled requeues a job and reports a conflict when a cancel won the race.
func (s *Service) queueUnlessCancelled(ctx context.Context, q querier, id string) error {
	tag, err := q.Exec(ctx, `UPDATE torrent_jobs SET status = ?2, error = '', updated_at = `+db.Now+`
		WHERE id = ?1 AND status <> ?3`, id, statusQueued, statusCancelled)
	if err != nil {
		return storeError("queue job", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) setQueuedReason(ctx context.Context, q querier, id, reason string) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET error = ?2, updated_at = `+db.Now+`
		WHERE id = ?1 AND status = ?3`, id, reason, statusQueued)
	if err != nil {
		return storeError("update job", err)
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) markSeeding(ctx context.Context, q querier, id string, started time.Time, uploaded int64, bits []byte) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET status = ?2, error = '', seeding_started_at = ?3,
		bytes_done = bytes_total, pieces_done = pieces_total, uploaded = ?5, piece_bits = ?6,
		updated_at = `+db.Now+` WHERE id = ?1 AND status NOT IN (?4, ?7)`, id, statusSeeding, started, statusCancelled, uploaded, bits, statusFailed)
	if err != nil {
		return storeError("start seeding", err)
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) markCompleted(ctx context.Context, q querier, id string, seedingSeconds, uploaded int64, bits []byte) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET status = ?2, error = '', seeding_started_at = NULL,
		seeding_seconds = ?3, bytes_done = bytes_total, pieces_done = pieces_total, uploaded = ?5, piece_bits = ?6,
		completed_at = `+db.Now+`, updated_at = `+db.Now+` WHERE id = ?1 AND status NOT IN (?4, ?7)`,
		id, statusCompleted, seedingSeconds, statusCancelled, uploaded, bits, statusFailed)
	if err != nil {
		return storeError("complete job", err)
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) markFailed(ctx context.Context, q querier, id, message string) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET status = ?2, error = ?3, seeding_started_at = NULL,
		updated_at = `+db.Now+` WHERE id = ?1 AND status <> ?4`, id, statusFailed, message, statusCancelled)
	if err != nil {
		return storeError("fail job", err)
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) saveSeedLimits(ctx context.Context, q querier, id string, ratio *float64, minutes *int) (Job, error) {
	job, err := s.scanJob(q.QueryRow(ctx, `UPDATE torrent_jobs SET seed_ratio_limit = ?2,
		seed_time_limit_minutes = ?3, updated_at = `+db.Now+` WHERE id = ?1 RETURNING `+listColumns,
		id, ratio, minutes))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, storeError("save seed limits", err)
	}
	events.Publish(events.Torrents, id)
	return job, nil
}

// requeueRunning resumes downloads that were transferring when the previous process exited; seeding jobs re-attach as they are.
func (s *Service) requeueRunning(ctx context.Context, q querier) error {
	_, err := q.Exec(ctx, `UPDATE torrent_jobs SET status = ?1, updated_at = `+db.Now+`
		WHERE status IN (?2, ?3, ?4)`, statusQueued, statusMetadata, statusChecking, statusDownloading)
	if err != nil {
		return storeError("resume jobs", err)
	}
	events.Publish(events.Torrents, "")
	return nil
}

func (s *Service) deleteJob(ctx context.Context, q querier, id string) error {
	tag, err := q.Exec(ctx, `DELETE FROM torrent_jobs WHERE id = ?1`, id)
	if err != nil {
		return storeError("delete job", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	events.Publish(events.Torrents, id)
	return nil
}

func (s *Service) checkSchema(ctx context.Context, pool *db.Pool) error {
	var tables int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table'
		AND name IN ('torrent_jobs', 'torrent_settings', 'torrent_sources')`).Scan(&tables)
	if err != nil || tables != 3 {
		return ErrSchema
	}
	return nil
}
