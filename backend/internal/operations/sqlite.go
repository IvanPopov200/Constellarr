package operations

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

var expectedTables = []string{"schema_migrations", "settings", "downloads", "operations_config"}

const legacyBackupMessage = "this backup holds a PostgreSQL dump from an earlier release; convert it with constellarr-migrate as described in docs/sqlite-migration.md"

// snapshotDatabase writes a consistent, compacted copy of the live database without blocking readers or writers for long.
func (s *Service) snapshotDatabase(ctx context.Context, destination string) error {
	if _, err := s.pool.Exec(ctx, `VACUUM INTO ?1`, destination); err != nil {
		return errors.New("operations: the database snapshot failed")
	}
	if err := os.Chmod(destination, 0o600); err != nil {
		return errors.New("operations: the database snapshot could not be secured")
	}
	conn, err := s.attach(ctx, destination)
	if err != nil {
		return err
	}
	defer s.detach(ctx, conn)
	// A rollback-journal copy is never modified by later read-only inspection, so its checksum stays stable.
	if _, err := conn.Exec(ctx, `PRAGMA inspected.journal_mode = DELETE`); err != nil {
		return errors.New("operations: the database snapshot could not be finalized")
	}
	// Phone playback tokens stay with the live server; secure_delete keeps them out of the copy's free pages too.
	for _, statement := range []string{`PRAGMA inspected.secure_delete = ON`, `DELETE FROM inspected.auth_jellyfin_tokens`} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return errors.New("operations: the database snapshot could not be finalized")
		}
	}
	_, err = inspectAttached(ctx, conn, true)
	return err
}

// inspectDatabase checks a backup database file and returns its schema version.
func (s *Service) inspectDatabase(ctx context.Context, path string, full bool) (int, error) {
	conn, err := s.attach(ctx, path)
	if err != nil {
		return 0, err
	}
	defer s.detach(ctx, conn)
	return inspectAttached(ctx, conn, full)
}

func (s *Service) attach(ctx context.Context, path string) (*db.Conn, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, errors.New("operations: the database is unavailable")
	}
	if _, err := conn.Exec(ctx, `ATTACH DATABASE ?1 AS inspected`, path); err != nil {
		conn.Release()
		return nil, InvalidError("the backup database could not be opened")
	}
	return conn, nil
}

func (s *Service) detach(ctx context.Context, conn *db.Conn) {
	if _, err := conn.Exec(context.WithoutCancel(ctx), `DETACH DATABASE inspected`); err != nil {
		s.logger.Warn("operations: a backup database could not be detached")
	}
	conn.Release()
}

// inspectAttached validates structure, references and the expected tables; full adds a page-level integrity check.
func inspectAttached(ctx context.Context, conn *db.Conn, full bool) (int, error) {
	if full {
		var result string
		if err := conn.QueryRow(ctx, `PRAGMA inspected.integrity_check(1)`).Scan(&result); err != nil || result != "ok" {
			return 0, InvalidError("the backup database failed its integrity check")
		}
	}
	var present int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM inspected.sqlite_schema WHERE type = 'table'
		AND name IN (SELECT value FROM json_each(?1))`, jsonList(expectedTables)).Scan(&present); err != nil {
		return 0, InvalidError("the backup is not a readable SQLite database")
	}
	if present != len(expectedTables) {
		return 0, InvalidError("the backup does not contain the expected Constellarr tables")
	}
	if !referencesIntact(ctx, conn, "inspected") {
		return 0, InvalidError("the backup database has broken references")
	}
	var version int
	if err := conn.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM inspected.schema_migrations`).Scan(&version); err != nil || version < 1 {
		return 0, InvalidError("the backup database does not record a schema version")
	}
	return version, nil
}

func referencesIntact(ctx context.Context, conn db.Querier, schema string) bool {
	rows, err := conn.Query(ctx, `PRAGMA `+schema+`.foreign_key_check`)
	if err != nil {
		return false
	}
	defer rows.Close()
	return !rows.Next() && rows.Err() == nil
}

// replaceDatabase stages and re-validates the backup beside the live file, then swaps every page in one transaction; a failure leaves the live data untouched.
func (s *Service) replaceDatabase(ctx context.Context, source string, full bool) error {
	scratch := s.databasePath + ".restore-" + randomHex(6)
	if err := copyFile(source, scratch); err != nil {
		return errors.New("operations: the backup could not be staged next to the database")
	}
	defer os.Remove(scratch)
	if _, err := s.inspectDatabase(ctx, scratch, full); err != nil {
		return err
	}
	if err := s.carryJellyfinTokens(ctx, scratch); err != nil {
		return err
	}
	if err := s.pool.Restore(ctx, scratch); err != nil {
		return errors.New("operations: the backup could not be copied into the database")
	}
	return nil
}

// carryJellyfinTokens queues the live database's playback tokens for revocation in the restored copy, since Jellyfin still honours them.
func (s *Service) carryJellyfinTokens(ctx context.Context, scratch string) error {
	conn, err := s.attach(ctx, scratch)
	if err != nil {
		return err
	}
	defer s.detach(ctx, conn)
	var present bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inspected.sqlite_master WHERE type = 'table' AND name = 'auth_jellyfin_tokens')`).Scan(&present); err != nil {
		return errors.New("operations: the backup database could not be prepared")
	}
	if !present {
		s.logger.Warn("operations: this backup predates Jellyfin playback tokens; end any issued since in Jellyfin's Devices page")
		return nil
	}
	if _, err := conn.Exec(ctx, `INSERT OR IGNORE INTO inspected.auth_jellyfin_tokens (token, server) SELECT token, server FROM main.auth_jellyfin_tokens`); err != nil {
		return errors.New("operations: the backup database could not be prepared")
	}
	return nil
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(destination)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(destination)
		return err
	}
	return nil
}

// acquireMaintenanceLock holds an exclusive lock file beside the database for the duration of a backup or restore, across processes.
func (s *Service) acquireMaintenanceLock(ctx context.Context) (func(), error) {
	waitCtx, cancel := context.WithTimeout(ctx, maintenanceWait)
	defer cancel()
	for {
		release, held, err := db.TryLock(waitCtx, s.pool, "maintenance")
		if err != nil {
			return nil, errors.New("operations: the maintenance lock could not be acquired")
		}
		if held {
			return release, nil
		}
		select {
		case <-waitCtx.Done():
			return nil, ConflictError("another backup or restore is still running")
		case <-time.After(maintenanceRetry):
		}
	}
}

// writeFilesArchive stores configuration files from the data directory; media stays out of backups.
func (s *Service) writeFilesArchive(destination string) (int64, error) {
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, errors.New("operations: the backup file archive could not be created")
	}
	archive := tar.NewWriter(file)
	total := int64(0)
	appendFile := func(name string, info os.FileInfo) error {
		if !info.Mode().IsRegular() || info.Size() > maxConfigEntryBytes {
			return nil
		}
		source, err := os.Open(filepath.Join(s.dataDir, filepath.FromSlash(name)))
		if err != nil {
			return nil
		}
		defer source.Close()
		if err := archive.WriteHeader(&tar.Header{
			Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime(), Typeflag: tar.TypeReg,
		}); err != nil {
			return errors.New("operations: the backup file archive could not be written")
		}
		written, err := io.Copy(archive, io.LimitReader(source, maxConfigEntryBytes))
		if err != nil {
			return errors.New("operations: the backup file archive could not be written")
		}
		total += written
		if total > maxConfigArchiveTotal {
			return InvalidError("the configuration files are too large to back up")
		}
		return nil
	}
	entries, err := os.ReadDir(s.dataDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		archive.Close()
		file.Close()
		return 0, errors.New("operations: the data directory could not be read")
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.IsDir() && name == "config":
			err = filepath.WalkDir(filepath.Join(s.dataDir, name), func(current string, item os.DirEntry, walkErr error) error {
				if walkErr != nil || item.IsDir() {
					return nil
				}
				relative, relErr := filepath.Rel(s.dataDir, current)
				if relErr != nil {
					return nil
				}
				info, infoErr := item.Info()
				if infoErr != nil {
					return nil
				}
				return appendFile(filepath.ToSlash(relative), info)
			})
			if err != nil {
				archive.Close()
				file.Close()
				return 0, err
			}
		case !entry.IsDir() && allowedConfigEntry(name):
			info, infoErr := entry.Info()
			if infoErr != nil {
				continue
			}
			if err = appendFile(name, info); err != nil {
				archive.Close()
				file.Close()
				return 0, err
			}
		}
	}
	if err := archive.Close(); err != nil {
		file.Close()
		return 0, errors.New("operations: the backup file archive could not be written")
	}
	if err := file.Close(); err != nil {
		return 0, errors.New("operations: the backup file archive could not be written")
	}
	return total, nil
}

func allowedConfigEntry(name string) bool {
	if strings.Contains(name, "/") {
		if !strings.HasPrefix(name, "config/") {
			return false
		}
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json", ".yaml", ".yml", ".toml":
		return true
	}
	return false
}
