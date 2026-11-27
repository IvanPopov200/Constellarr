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

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"github.com/IvanPopov200/Constellarr/backend/internal/media"
)

const (
	defaultReserveBytes = 1 << 30
	maxReserveBytes     = 1 << 40
	maxRetentionHours   = 8760
	tidyInterval        = 5 * time.Minute
	trashPrefix         = ".trash-"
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
	UsedBytes int64  `json:"usedBytes"`
	Hold      string `json:"hold,omitempty"`
}

// SpaceError stops a job before it writes more than the disk can hold.
type SpaceError struct {
	Free int64
	Need int64
	// projected excludes the reserve so a changed reserve applies while the job waits.
	projected int64
}

func (e *SpaceError) Error() string {
	return "not enough disk space: " + formatBytes(e.Free) + " free, needs " + formatBytes(e.Need)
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
		`INSERT INTO download_storage (id, retention_hours, reserve_bytes) VALUES (true, $1, $2)
		 ON CONFLICT (id) DO UPDATE SET retention_hours = EXCLUDED.retention_hours,
		 reserve_bytes = EXCLUDED.reserve_bytes, updated_at = now()`,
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
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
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

func diskSpace(path string) (int64, int64, error) {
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
	return max(footprintFactor*size-dirBytes(workspace), 0)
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
	if !errors.As(err, &short) {
		if !errors.Is(err, media.ErrNoSpace) && !errors.Is(err, syscall.ENOSPC) {
			return false
		}
		short = m.shortfall(session.ctx, projected(workspace, size), true)
	}
	// Requeue first: the hold lifts by itself once its job is no longer queued.
	if err := m.requeueHeld(session.ctx, session.conn, id); err != nil && !errors.Is(err, ErrConflict) {
		session.fail()
		return true
	}
	m.spaceMu.Lock()
	m.spaceJob, m.spaceNeed = id, short.projected
	m.spaceMu.Unlock()
	m.holdForSpace(short.Error())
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
	_ = m.pool.QueryRow(ctx, `SELECT status FROM downloads WHERE id = $1`, id).Scan(&status)
	reason := ""
	if status == statusQueued && free < need+settings.ReserveBytes {
		reason = (&SpaceError{Free: free, Need: need + settings.ReserveBytes}).Error()
	}
	m.holdForSpace(reason)
}

func dirBytes(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if info, infoErr := entry.Info(); infoErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func (m *Manager) tidy(ctx context.Context) {
	ticker := time.NewTicker(tidyInterval)
	defer ticker.Stop()
	for {
		m.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
	}
}

// sweep removes workspaces nothing needs any more and refreshes the usage figure.
func (m *Manager) sweep(ctx context.Context) {
	settings, err := m.storageSettings(ctx)
	if err != nil {
		return
	}
	entries, _ := os.ReadDir(m.root)
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, trashPrefix):
			m.removeTrash(name)
		case entry.IsDir() && validReleaseID(name) && !m.running(name):
			if err := m.tidyWorkspace(ctx, name, settings.RetentionHours); err != nil && ctx.Err() == nil {
				slog.Warn("downloads: workspace cleanup failed", "job", name, "error", err.Error())
			}
		}
	}
	used := dirBytes(m.root) + dirBytes(filepath.Join(filepath.Dir(m.root), "torrents"))
	m.spaceMu.Lock()
	m.usedBytes = used
	m.spaceMu.Unlock()
}

// tidyWorkspace locks the job row so a retry cannot start while its workspace moves to the trash.
func (m *Manager) tidyWorkspace(ctx context.Context, id string, retentionHours int) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return dbError("clean workspace", err)
	}
	defer tx.Rollback(ctx)
	var scope string
	err = tx.QueryRow(ctx, `SELECT CASE
		WHEN status = 'cancelled' AND updated_at <= now() - make_interval(hours => $2) - interval '1 minute' THEN 'all'
		WHEN status <> 'completed' THEN ''
		WHEN EXISTS (SELECT 1 FROM (
			SELECT updated_at, status FROM movie_acquisitions WHERE job_id = d.id
			UNION ALL SELECT updated_at, status FROM tv_acquisitions WHERE job_id = d.id
			UNION ALL SELECT updated_at, status FROM music_acquisitions WHERE job_id = d.id) a
			WHERE a.status IN ('imported', 'superseded') AND a.updated_at <= now() - make_interval(hours => $2)) THEN 'all'
		WHEN updated_at <= now() - make_interval(hours => $2) THEN 'input'
		ELSE '' END
		FROM downloads d WHERE id = $1 FOR UPDATE`, id, retentionHours).Scan(&scope)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		scope = "all"
	case err != nil:
		return dbError("clean workspace", err)
	}
	target := filepath.Join(m.root, id)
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
