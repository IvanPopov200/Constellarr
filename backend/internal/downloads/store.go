package downloads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

var errDatabase = errors.New("downloads: database operation failed")

// hoursAgo is the stored DATETIME that many hours before now, for an SQL expression giving the hours.
func hoursAgo(hours string) string {
	return `strftime('%Y-%m-%d %H:%M:%f000', 'now', '-' || (` + hours + `) || ' hours')`
}

type querier interface {
	Exec(context.Context, string, ...any) (db.CommandTag, error)
	Query(context.Context, string, ...any) (db.Rows, error)
	QueryRow(context.Context, string, ...any) db.Row
}

func dbError(op string, _ error) error {
	return fmt.Errorf("downloads: %s: %w", op, errDatabase)
}

const jobColumns = `id, release_id, title, protocol, status, pause_reason, bytes_done, bytes_total, segments_done, ` +
	`segments_total, missing_segments, error, files, created_at, updated_at, finished_at, bytes_per_second, queue_position`

// queueOrder runs the jobs a user placed first, in their given order, then the rest as they were added.
const queueOrder = `queue_position IS NULL, queue_position, created_at, id`

// maxReorder bounds the jobs one reorder request may place.
const maxReorder = 1000

// activeStatuses are the states a running worker may write through; anything else owns the row.
const activeStatuses = `('downloading', 'verifying', 'repairing', 'extracting')`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanJob(row rowScanner, extra ...any) (Job, error) {
	var (
		job     Job
		rawJSON []byte
	)
	dest := []any{
		&job.ID, &job.ReleaseID, &job.Title, &job.Protocol, &job.Status, &job.PauseReason, &job.BytesDone, &job.BytesTotal,
		&job.SegmentsDone, &job.SegmentsTotal, &job.MissingSegments, &job.Error, &rawJSON,
		&job.CreatedAt, &job.UpdatedAt, &job.FinishedAt, &job.BytesPerSecond, &job.QueuePosition,
	}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return Job{}, err
	}
	// The last measured speed means nothing once the transfer stops.
	if job.Status != statusDownloading {
		job.BytesPerSecond = 0
	}
	job.Files = make([]OutputFile, 0)
	if len(rawJSON) > 0 {
		if err := json.Unmarshal(rawJSON, &job.Files); err != nil {
			return Job{}, err
		}
	}
	if job.Files == nil {
		job.Files = []OutputFile{}
	}
	return job, nil
}

func (m *Manager) jobByID(ctx context.Context, q querier, id string) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx, `SELECT `+jobColumns+` FROM downloads WHERE id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, dbError("load download", err)
	}
	m.addStep(&job)
	return job, nil
}

// addStep fills in the live step unless the job was stopped since.
func (m *Manager) addStep(job *Job) {
	current := m.stepOf(job.ID)
	switch job.Status {
	case statusCompleted:
		if current.name != stepImporting {
			return
		}
	case statusDownloading, "verifying", "repairing", "extracting":
	default:
		return
	}
	job.Step, job.StepPercent = current.name, current.percent
}

func (m *Manager) jobByRelease(ctx context.Context, q querier, releaseID string) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx, `SELECT `+jobColumns+` FROM downloads WHERE release_id = ?1`, releaseID))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, dbError("load download", err)
	}
	return job, nil
}

// LinkPending is true while the library still expects to import the job's files; failed and cancelled acquisitions never will.
const LinkPending = `link_status IN ('queued', 'grabbed', 'downloading', 'paused', 'verifying', 'repairing', 'extracting', 'importing', 'completed')`

// LinkColumns name the movie, series episodes, or album each job was grabbed for; a LinkScan receives them.
const LinkColumns = `coalesce(link_type, ''), coalesce(link_id, ''), coalesce(link_title, ''),
	coalesce(link_artist, ''), coalesce(link_year, 0), coalesce(link_poster, ''), coalesce(link_episodes, '[]'),
	CASE WHEN link_status IN ('imported', 'superseded') THEN 'imported' WHEN ` + LinkPending + ` THEN 'pending' ELSE 'failed' END`

const linkJoin = `LEFT JOIN (SELECT * FROM (
	SELECT *, row_number() OVER (PARTITION BY link_job) AS link_rank FROM (
	SELECT a.job_id AS link_job, 'movie' AS link_type, m.id AS link_id, m.data->>'$.metadata.title' AS link_title, '' AS link_artist,
		CAST(m.data->>'$.metadata.year' AS INTEGER) AS link_year,
		CASE WHEN m.data->>'$.metadata.poster' <> '' AND m.imdb_id IS NOT NULL THEN '/api/v1/movie-poster?imdbId=' || m.imdb_id END AS link_poster,
		NULL AS link_episodes, a.status AS link_status
	FROM movie_acquisitions a JOIN movies m ON m.id = a.movie_id
	UNION ALL
	SELECT a.job_id, 'tv', s.id, s.data->>'$.metadata.title', '', CAST(s.data->>'$.metadata.year' AS INTEGER),
		CASE WHEN s.data->>'$.metadata.poster' <> '' AND s.imdb_id IS NOT NULL THEN '/api/v1/movie-poster?imdbId=' || s.imdb_id END,
		(SELECT json_group_array(json_object('season', season, 'episode', number)) FROM (SELECT e.season, e.number
		 FROM tv_episodes e WHERE e.id IN (SELECT value FROM json_each(a.release, '$.episodeIds')) ORDER BY e.season, e.number)), a.status
	FROM tv_acquisitions a JOIN tv_series s ON s.id = a.series_id
	UNION ALL
	SELECT a.job_id, 'music', al.id, al.title, ar.name, NULL,
		CASE WHEN al.musicbrainz_id IS NOT NULL OR al.data->>'$.coverPath' <> '' THEN '/api/v1/music/albums/' || al.id || '/cover' END, NULL, a.status
	FROM music_acquisitions a JOIN music_albums al ON al.id = a.album_id JOIN music_artists ar ON ar.id = al.artist_id))
	WHERE link_rank = 1 AND `

// LinkJoin joins, as link, the library item each jobColumn job was grabbed for; filter, such as "link_job = ?1", limits the items read.
func LinkJoin(jobColumn, filter string) string {
	return linkJoin + filter + `) link ON link.link_job = ` + jobColumn
}

// LinkScan receives LinkColumns from one row.
type LinkScan struct {
	link     Link
	episodes []byte
}

func (l *LinkScan) Dest() []any {
	return []any{&l.link.MediaType, &l.link.LibraryID, &l.link.Title, &l.link.Artist, &l.link.Year, &l.link.Poster, &l.episodes, &l.link.Import}
}

// Link returns the scanned item, or nil for a job the library did not grab.
func (l *LinkScan) Link() (*Link, error) {
	if l.link.MediaType == "" {
		return nil, nil
	}
	if err := json.Unmarshal(l.episodes, &l.link.Episodes); err != nil {
		return nil, err
	}
	return &l.link, nil
}

// replaced is true for a failure whose movie, album, or episodes were grabbed again later; the newer download speaks for them.
const replaced = `(downloads.status = 'failed' AND ` + Regrabbed + `)`

// Regrabbed is true when the downloads row's movie, album, or episodes were grabbed again later.
const Regrabbed = `EXISTS (
	SELECT 1 FROM movie_acquisitions a JOIN movie_acquisitions b ON b.movie_id = a.movie_id JOIN downloads n ON n.id = b.job_id
	WHERE a.job_id = downloads.id AND n.created_at > downloads.created_at
	UNION ALL
	SELECT 1 FROM music_acquisitions a JOIN music_acquisitions b ON b.album_id = a.album_id JOIN downloads n ON n.id = b.job_id
	WHERE a.job_id = downloads.id AND n.created_at > downloads.created_at
	UNION ALL
	SELECT 1 FROM tv_acquisitions a JOIN tv_acquisitions b ON b.series_id = a.series_id
	JOIN downloads n ON n.id = b.job_id WHERE a.job_id = downloads.id AND n.created_at > downloads.created_at
	AND NOT EXISTS (SELECT 1 FROM json_each(a.release, '$.episodeIds') x
		WHERE x.value NOT IN (SELECT value FROM json_each(b.release, '$.episodeIds'))))`

// listJobs returns every unfinished or unresolved failed job of the protocol and one page of finished ones, latest finished first.
// A failure stays until it is retried, dismissed, or replaced; a before cursor pages further back through finished jobs only.
func (m *Manager) listJobs(ctx context.Context, q querier, protocol string, limit int, before string) ([]Job, error) {
	if before != "" {
		var known bool
		if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM downloads WHERE id = ?1 AND protocol = ?2 AND finished_at IS NOT NULL)`, before, protocol).Scan(&known); err != nil {
			return nil, dbError("list downloads", err)
		}
		if !known {
			return nil, fmt.Errorf("%w: before must be the ID of a finished download", ErrInvalid)
		}
	}
	rows, err := q.Query(ctx, `SELECT `+jobColumns+`, `+replaced+`, `+LinkColumns+` FROM downloads `+LinkJoin("downloads.id", "true")+`
		WHERE downloads.id IN (
			SELECT id FROM downloads WHERE protocol = ?1 AND (finished_at IS NULL OR (status = 'failed' AND NOT `+replaced+`)) AND ?3 = '')
		OR downloads.id IN (
			SELECT id FROM downloads WHERE protocol = ?1 AND finished_at IS NOT NULL
			 AND (?3 = '' OR (finished_at, id) < (SELECT finished_at, id FROM downloads WHERE id = ?3))
			 ORDER BY finished_at DESC, id DESC LIMIT ?2)
		ORDER BY finished_at DESC NULLS FIRST, created_at DESC, id DESC`, protocol, limit, before)
	if err != nil {
		return nil, dbError("list downloads", err)
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		var link LinkScan
		var replaced bool
		job, err := scanJob(rows, append([]any{&replaced}, link.Dest()...)...)
		if err == nil {
			job.Link, err = link.Link()
		}
		if err != nil {
			return nil, dbError("list downloads", err)
		}
		job.Replaced = replaced
		m.addStep(&job)
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, dbError("list downloads", err)
	}
	return jobs, nil
}

func (m *Manager) insertJob(ctx context.Context, q querier, id, releaseID, title string, nzb []byte) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx,
		`INSERT INTO downloads (id, release_id, title, nzb) VALUES (?1, ?2, ?3, ?4)
		 ON CONFLICT (release_id) DO NOTHING RETURNING `+jobColumns,
		id, releaseID, title, nzb))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrConflict
	}
	if err != nil {
		return Job{}, dbError("create download", err)
	}
	events.Publish(events.Downloads, job.ID)
	return job, nil
}

// claimNext moves the first queued job to downloading in one statement, so two workers can never claim the same row.
func (m *Manager) claimNext(ctx context.Context, q querier) (Job, []byte, error) {
	// A paused policy holds the whole queue; the caller polls again once it lifts.
	if !m.policy.Allowed() {
		return Job{}, nil, ErrNotFound
	}
	var nzb []byte
	job, err := scanJob(q.QueryRow(ctx,
		`UPDATE downloads SET status = ?2, error = '', updated_at = `+db.Now+` WHERE id = (
			SELECT id FROM downloads WHERE protocol = 'usenet' AND status = ?1 ORDER BY `+queueOrder+` LIMIT 1)
		 RETURNING `+jobColumns+`, nzb`,
		statusQueued, statusDownloading), &nzb)
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, nil, ErrNotFound
	}
	if err != nil {
		return Job{}, nil, dbError("claim download", err)
	}
	events.Publish(events.Downloads, job.ID)
	return job, nzb, nil
}

func (m *Manager) requeueInterrupted(ctx context.Context, q querier) error {
	_, err := q.Exec(ctx,
		`UPDATE downloads SET status = ?1, updated_at = `+db.Now+`
		 WHERE protocol = 'usenet' AND status IN ('downloading', 'verifying', 'repairing', 'extracting')`, statusQueued)
	if err != nil {
		return dbError("requeue downloads", err)
	}
	events.Publish(events.Downloads, "")
	return nil
}

// saveProgress only writes while a worker owns the job, so a paused or cancelled row keeps its state.
func (m *Manager) saveProgress(ctx context.Context, q querier, id string, progress usenet.Progress) error {
	tag, err := q.Exec(ctx,
		`UPDATE downloads SET bytes_done = ?2, bytes_total = ?3, segments_done = ?4,
		 segments_total = ?5, missing_segments = ?6, bytes_per_second = ?7, updated_at = `+db.Now+`
		 WHERE id = ?1 AND status IN `+activeStatuses,
		id, progress.DownloadedBytes, progress.TotalBytes, progress.CompletedSegments,
		progress.TotalSegments, progress.MissingSegments, progress.BytesPerSecond)
	if err != nil {
		return dbError("save download progress", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	transfer := progressTransfer(id, progress)
	current := m.stepOf(id)
	transfer.Step, transfer.StepPercent = current.name, current.percent
	if progress.BytesPerSecond > 0 {
		transfer.RemainingSeconds = (progress.TotalBytes - progress.DownloadedBytes) / progress.BytesPerSecond
	}
	events.Report(transfer)
	return nil
}

func progressTransfer(id string, progress usenet.Progress) events.Transfer {
	transfer := events.Transfer{Topic: events.Downloads, ID: id, State: statusDownloading, BytesPerSecond: progress.BytesPerSecond}
	if progress.TotalBytes > 0 {
		transfer.Percent = float64(progress.DownloadedBytes) * 100 / float64(progress.TotalBytes)
	}
	return transfer
}

func (m *Manager) setStatus(ctx context.Context, q querier, id, status string) error {
	tag, err := q.Exec(ctx,
		`UPDATE downloads SET status = ?2, updated_at = `+db.Now+` WHERE id = ?1 AND status IN `+activeStatuses,
		id, status)
	if err != nil {
		return dbError("update download", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	events.Publish(events.Downloads, id)
	return nil
}

func (m *Manager) complete(ctx context.Context, q querier, id string, files []OutputFile) error {
	encoded, err := json.Marshal(files)
	if err != nil {
		return errors.New("downloads: output files could not be encoded")
	}
	tag, err := q.Exec(ctx,
		`UPDATE downloads SET status = ?2, error = '', pause_reason = '', files = ?3, updated_at = `+db.Now+`
		 WHERE id = ?1 AND status IN `+activeStatuses,
		id, statusCompleted, string(encoded))
	if err != nil {
		return dbError("complete download", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	events.Publish(events.Downloads, id)
	return nil
}

func (m *Manager) failJob(ctx context.Context, q querier, id, message string) error {
	tag, err := q.Exec(ctx,
		`UPDATE downloads SET status = ?2, error = ?3, updated_at = `+db.Now+`
		 WHERE id = ?1 AND status IN `+activeStatuses,
		id, statusFailed, message)
	if err != nil {
		return dbError("fail download", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	events.Publish(events.Downloads, id)
	return nil
}

func (m *Manager) requeueJob(ctx context.Context, q querier, id string) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx,
		`UPDATE downloads SET status = ?2, error = '', pause_reason = '', updated_at = `+db.Now+`
		 WHERE id = ?1 AND status IN ('failed', 'cancelled', 'completed') RETURNING `+jobColumns,
		id, statusQueued))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrConflict
	}
	if err != nil {
		return Job{}, dbError("retry download", err)
	}
	events.Publish(events.Downloads, job.ID)
	return job, nil
}

// pauseJob pauses queued work and running work; a worker's guarded writes cannot undo it.
func (m *Manager) pauseJob(ctx context.Context, q querier, id string) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx,
		`UPDATE downloads SET status = ?2, pause_reason = ?3, error = '', updated_at = `+db.Now+`
		 WHERE id = ?1 AND status IN ('queued', 'downloading', 'verifying', 'repairing', 'extracting')
		 RETURNING `+jobColumns,
		id, statusPaused, pauseReasonManual))
	if errors.Is(err, db.ErrNoRows) {
		current, loadErr := m.jobByID(ctx, q, id)
		if loadErr != nil {
			return Job{}, loadErr
		}
		if current.Status == statusPaused {
			return current, nil
		}
		return Job{}, ErrConflict
	}
	if err != nil {
		return Job{}, dbError("pause download", err)
	}
	events.Publish(events.Downloads, job.ID)
	return job, nil
}

// resumeJob requeues paused work; running work is already where the user wants it.
func (m *Manager) resumeJob(ctx context.Context, q querier, id string) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx,
		`UPDATE downloads SET status = ?2, pause_reason = '', error = '', updated_at = `+db.Now+`
		 WHERE id = ?1 AND status = ?3 RETURNING `+jobColumns,
		id, statusQueued, statusPaused))
	if errors.Is(err, db.ErrNoRows) {
		current, loadErr := m.jobByID(ctx, q, id)
		if loadErr != nil {
			return Job{}, loadErr
		}
		switch current.Status {
		case statusQueued, statusDownloading, "verifying", "repairing", "extracting":
			return current, nil
		}
		return Job{}, ErrConflict
	}
	if err != nil {
		return Job{}, dbError("resume download", err)
	}
	events.Publish(events.Downloads, job.ID)
	return job, nil
}

// cancelJob stops a job, or dismisses a failed one, without touching its files, cache, or history.
func (m *Manager) cancelJob(ctx context.Context, q querier, id string) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx,
		`UPDATE downloads SET status = ?2, pause_reason = '', error = '', updated_at = `+db.Now+`
		 WHERE id = ?1 AND status IN ('queued', 'paused', 'downloading', 'verifying', 'repairing', 'extracting', 'failed')
		 RETURNING `+jobColumns,
		id, statusCancelled))
	if errors.Is(err, db.ErrNoRows) {
		current, loadErr := m.jobByID(ctx, q, id)
		if loadErr != nil {
			return Job{}, loadErr
		}
		if current.Status == statusCancelled {
			return current, nil
		}
		return Job{}, ErrConflict
	}
	if err != nil {
		return Job{}, dbError("cancel download", err)
	}
	events.Publish(events.Downloads, job.ID)
	return job, nil
}

// rejectJob marks a job failed so library automation blocklists its release instead of holding it cancelled.
func (m *Manager) rejectJob(ctx context.Context, q querier, id string) (Job, error) {
	job, err := scanJob(q.QueryRow(ctx,
		`UPDATE downloads SET status = ?2, pause_reason = '', error = ?3, updated_at = `+db.Now+`
		 WHERE id = ?1 AND status IN ('queued', 'paused', 'downloading', 'verifying', 'repairing', 'extracting', 'cancelled')
		 RETURNING `+jobColumns,
		id, statusFailed, "release rejected by user"))
	if errors.Is(err, db.ErrNoRows) {
		current, loadErr := m.jobByID(ctx, q, id)
		if loadErr != nil {
			return Job{}, loadErr
		}
		if current.Status == statusFailed {
			return current, nil
		}
		return Job{}, ErrConflict
	}
	if err != nil {
		return Job{}, dbError("reject download", err)
	}
	events.Publish(events.Downloads, job.ID)
	return job, nil
}

// requeueHeld returns a stopped job to the queue with its progress intact; waiting says what it waits for, when that is not the global policy.
func (m *Manager) requeueHeld(ctx context.Context, q querier, id, waiting string) error {
	tag, err := q.Exec(ctx,
		`UPDATE downloads SET status = ?2, error = ?3, updated_at = `+db.Now+` WHERE id = ?1 AND status IN `+activeStatuses,
		id, statusQueued, waiting)
	if err != nil {
		return dbError("requeue download", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	events.Publish(events.Downloads, id)
	return nil
}
