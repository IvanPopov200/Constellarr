package downloads

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/media"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	defaultReserveBytes = 1 << 30
	maxReserveBytes     = 1 << 40
	maxRetentionHours   = 8760
	TidyInterval        = 5 * time.Minute
	// Workspaces with no job row may belong to a restored or fresh database, so they must sit idle this long first.
	orphanAge   = 24 * time.Hour
	trashPrefix = ".constellarr-trash-"
	// A Usenet job peaks at its article cache, assembled files, and extracted output side by side.
	footprintFactor = 3
)

// StorageSettings controls how long finished workspaces stay and how much space downloads leave free.
type StorageSettings struct {
	RetentionHours int   `json:"retentionHours"`
	ReserveBytes   int64 `json:"reserveBytes"`
}

type Storage struct {
	StorageSettings
	Directory  string `json:"directory"`
	FreeBytes  int64  `json:"freeBytes"`
	TotalBytes int64  `json:"totalBytes"`
	// UsedBytes covers Usenet workspaces and torrent data as of the last sweep.
	UsedBytes int64 `json:"usedBytes"`
	// Hold says how much space is free and needed while downloads wait for it.
	Hold string `json:"hold,omitempty"`
}

// SpaceError stops a job before it writes more than the disk can hold.
type SpaceError struct {
	Free int64
	Need int64
	// projected excludes the reserve so a changed reserve applies while the job waits.
	projected int64
}

func (e *SpaceError) Error() string { return "not enough disk space: " + e.reason() }

func (e *SpaceError) reason() string {
	return formatBytes(e.Free) + " free, needs " + formatBytes(e.Need)
}

// formatBytes matches the web interface: binary units, one decimal below ten.
func formatBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	value, unit := float64(max(n, 0)), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if value >= 10 || unit == 0 {
		return fmt.Sprintf("%.0f %s", value, units[unit])
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

func (m *Manager) Storage(ctx context.Context) (Storage, error) {
	settings, err := m.storageSettings(ctx)
	if err != nil {
		return Storage{}, err
	}
	free, total, _ := diskSpace(m.root)
	used, hold := m.SpaceStatus()
	return Storage{
		StorageSettings: settings, Directory: m.Config().Directory,
		FreeBytes: free, TotalBytes: total, UsedBytes: used, Hold: hold,
	}, nil
}

func (m *Manager) UpdateStorage(ctx context.Context, settings StorageSettings) (Storage, error) {
	if settings.RetentionHours < 0 || settings.RetentionHours > maxRetentionHours {
		return Storage{}, InvalidSettingError(fmt.Sprintf("keep finished downloads for 0 to %d hours", maxRetentionHours))
	}
	if settings.ReserveBytes < 0 || settings.ReserveBytes > maxReserveBytes {
		return Storage{}, InvalidSettingError("free space to keep must be between 0 and 1 TB")
	}
	_, err := m.pool.Exec(ctx,
		`INSERT INTO download_storage (id, retention_hours, reserve_bytes) VALUES (true, ?1, ?2)
		 ON CONFLICT (id) DO UPDATE SET retention_hours = EXCLUDED.retention_hours,
		 reserve_bytes = EXCLUDED.reserve_bytes, updated_at = `+db.Now+``,
		settings.RetentionHours, settings.ReserveBytes)
	if err != nil {
		return Storage{}, dbError("save storage settings", err)
	}
	m.Tidy()
	return m.Storage(ctx)
}

func (m *Manager) storageSettings(ctx context.Context) (StorageSettings, error) {
	settings := StorageSettings{ReserveBytes: defaultReserveBytes}
	err := m.pool.QueryRow(ctx, `SELECT retention_hours, reserve_bytes FROM download_storage WHERE id`).
		Scan(&settings.RetentionHours, &settings.ReserveBytes)
	if err != nil && !errors.Is(err, db.ErrNoRows) {
		return settings, dbError("load storage settings", err)
	}
	return settings, nil
}

// SpaceStatus reports download-folder usage and the reason the queue waits for space, if it does.
func (m *Manager) SpaceStatus() (int64, string) {
	m.spaceMu.Lock()
	defer m.spaceMu.Unlock()
	return m.usedBytes, m.spaceHold
}

// Tidy asks the workspace sweeper to run soon, for example after an import finished with a download.
func (m *Manager) Tidy() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// diskSpace is a variable so tests can simulate a full disk.
var diskSpace = func(path string) (int64, int64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), int64(stat.Blocks) * int64(stat.Bsize), nil
}

// checkSpace compares a job's projected peak footprint, less what is already on disk, with free space.
func (m *Manager) checkSpace(ctx context.Context, workspace string, size int64) error {
	if short := m.shortfall(ctx, projected(workspace, size), false); short != nil {
		return short
	}
	return nil
}

func projected(workspace string, size int64) int64 {
	used, _ := usage(workspace)
	return max(footprintFactor*size-used, 0)
}

// shortfall returns the space error for a projected need; a write that already hit a full disk always waits.
func (m *Manager) shortfall(ctx context.Context, need int64, full bool) *SpaceError {
	settings, _ := m.storageSettings(ctx)
	free, _, err := diskSpace(m.root)
	if err != nil && !full {
		return nil
	}
	if full {
		need = max(need, free+defaultReserveBytes)
	}
	if free >= need+settings.ReserveBytes {
		return nil
	}
	return &SpaceError{Free: free, Need: need + settings.ReserveBytes, projected: need}
}

// waitForSpace holds the queue and requeues the job when err shows the disk cannot take it.
func (m *Manager) waitForSpace(session *lockSession, id, workspace string, size int64, err error) bool {
	var short *SpaceError
	if err == nil {
		return false
	}
	if !errors.As(err, &short) {
		full := errors.Is(err, media.ErrNoSpace) || errors.Is(err, syscall.ENOSPC)
		if !full && size == 0 {
			return false
		}
		// A step that failed while the disk cannot hold the rest of the job, such as a PAR2 repair, waits for space too.
		if short = m.shortfall(session.ctx, projected(workspace, size), full); short == nil {
			return false
		}
	}
	// Requeue first: the hold lifts by itself once its job is no longer queued.
	if err := m.requeueHeld(session.ctx, session.conn, id); err != nil && !errors.Is(err, ErrConflict) {
		session.fail()
		return true
	}
	m.spaceMu.Lock()
	m.spaceJob, m.spaceNeed = id, short.projected
	m.spaceMu.Unlock()
	m.holdForSpace(short.reason())
	return true
}

func (m *Manager) holdForSpace(reason string) {
	m.spaceMu.Lock()
	m.spaceHold = reason
	m.spaceMu.Unlock()
	m.policy.Hold(reason)
}

// recheckSpace lifts a space hold once free space covers the waiting job or the job no longer waits, and keeps the reason current.
func (m *Manager) recheckSpace(ctx context.Context) {
	m.spaceMu.Lock()
	held, id, need := m.spaceHold != "", m.spaceJob, m.spaceNeed
	m.spaceMu.Unlock()
	if !held {
		return
	}
	settings, err := m.storageSettings(ctx)
	free, _, statErr := diskSpace(m.root)
	if err != nil || statErr != nil {
		return
	}
	var status string
	if err := m.pool.QueryRow(ctx, `SELECT status FROM downloads WHERE id = ?1`, id).Scan(&status); err != nil && !errors.Is(err, db.ErrNoRows) {
		return
	}
	reason := ""
	if status == statusQueued && free < need+settings.ReserveBytes {
		reason = (&SpaceError{Free: free, Need: need + settings.ReserveBytes}).reason()
	}
	m.holdForSpace(reason)
}

// usage sums regular file sizes under path without following links and reports the newest change.
func usage(path string) (int64, time.Time) {
	var total int64
	var newest time.Time
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil {
			if entry.Type().IsRegular() {
				total += info.Size()
			}
			if info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
		return nil
	})
	return total, newest
}

// isJobID matches the rand.Text names Add gives jobs, so folders Constellarr did not create are never swept.
func isJobID(name string) bool {
	return len(name) == 26 && strings.Trim(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

func (m *Manager) tidy(ctx context.Context) {
	ticker := time.NewTicker(TidyInterval)
	defer ticker.Stop()
	for {
		_ = operations.TrackJob("download-cleanup", func() error { m.Sweep(ctx); return nil })
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
	}
}

// Sweep removes workspaces nothing needs any more and refreshes the usage figure.
func (m *Manager) Sweep(ctx context.Context) {
	settings, err := m.storageSettings(ctx)
	if err != nil {
		return
	}
	entries, _ := os.ReadDir(m.root)
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, trashPrefix) && isJobID(strings.TrimPrefix(name, trashPrefix)):
			m.removeTrash(name)
		case entry.IsDir() && isJobID(name) && !m.running(name):
			if err := m.tidyWorkspace(ctx, name, settings.RetentionHours); err != nil && ctx.Err() == nil {
				slog.Warn("downloads: workspace cleanup failed", "job", name, "error", err.Error())
			}
		}
	}
	workspaces, _ := usage(m.root)
	torrents, _ := usage(filepath.Join(filepath.Dir(m.root), "torrents"))
	used := workspaces + torrents
	m.spaceMu.Lock()
	m.usedBytes = used
	m.spaceMu.Unlock()
}

// tidyWorkspace holds the write transaction so a retry cannot start while its workspace moves to the trash.
func (m *Manager) tidyWorkspace(ctx context.Context, id string, retentionHours int) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return dbError("clean workspace", err)
	}
	defer tx.Rollback(ctx)
	var scope string
	err = tx.QueryRow(ctx, `SELECT CASE
		WHEN status = 'cancelled' AND updated_at <= `+hoursAgo("max(?2, 24)")+` THEN 'all'
		WHEN status = 'failed' AND updated_at <= `+hoursAgo("max(?2, 168)")+` THEN 'all'
		WHEN status <> 'completed' THEN ''
		WHEN EXISTS (SELECT 1 FROM (
			SELECT updated_at, status FROM movie_acquisitions WHERE job_id = d.id
			UNION ALL SELECT updated_at, status FROM tv_acquisitions WHERE job_id = d.id
			UNION ALL SELECT updated_at, status FROM music_acquisitions WHERE job_id = d.id) a
			WHERE a.status IN ('imported', 'superseded') AND a.updated_at <= `+hoursAgo("?2")+`) THEN 'all'
		WHEN updated_at <= `+hoursAgo("?2")+` THEN 'input'
		ELSE '' END
		FROM downloads d WHERE id = ?1`, id, retentionHours).Scan(&scope)
	target := filepath.Join(m.root, id)
	switch {
	case errors.Is(err, db.ErrNoRows):
		if _, newest := usage(target); time.Since(newest) < orphanAge {
			return nil
		}
		scope = "all"
	case err != nil:
		return dbError("clean workspace", err)
	}
	switch scope {
	case "":
		return nil
	case "input":
		// Imports and file links read only the output, so the cache and assembled files go first.
		target = filepath.Join(target, "input")
	}
	trash := trashPrefix + rand.Text()
	if err := os.Rename(target, filepath.Join(m.root, trash)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("clean workspace", err)
	}
	m.removeTrash(trash)
	return nil
}

func (m *Manager) removeTrash(name string) {
	if err := os.RemoveAll(filepath.Join(m.root, name)); err != nil {
		slog.Warn("downloads: removing a finished workspace failed", "error", err.Error())
	}
}
