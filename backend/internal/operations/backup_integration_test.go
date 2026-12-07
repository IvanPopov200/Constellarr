package operations

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupLifecycleImportAndTamperDetection(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{DataDir: t.TempDir()})
	ctx := context.Background()
	if err := service.RecordProviderFailure(ctx, "indexer", "search request failed"); err != nil {
		t.Fatalf("record provider failure: %v", err)
	}

	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if backup.SchemaVersion < 12 || backup.Origin != "manual" || !backup.Verified {
		t.Fatalf("unexpected backup view: %+v", backup)
	}
	if len(backup.Included) == 0 || len(backup.Excluded) == 0 {
		t.Fatalf("a backup must describe included and excluded data: %+v", backup)
	}
	for _, name := range []string{backupManifestName, backupDatabaseName, backupFilesName} {
		info, err := os.Stat(filepath.Join(service.backupDir(backup.ID), name))
		if err != nil {
			t.Fatalf("backup is missing %s: %v", name, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s must be readable only by the owner, got %v", name, info.Mode().Perm())
		}
	}
	detail, err := service.Backup(ctx, backup.ID)
	if err != nil || !detail.Verified || detail.Problem != "" {
		t.Fatalf("a fresh backup must verify: %+v (%v)", detail, err)
	}
	listed, err := service.ListBackups(ctx)
	if err != nil || len(listed) != 1 || listed[0].ID != backup.ID {
		t.Fatalf("unexpected backup list: %+v (%v)", listed, err)
	}

	var archive bytes.Buffer
	if err := service.DownloadBackup(ctx, backup.ID, &archive); err != nil {
		t.Fatalf("download backup: %v", err)
	}
	if entries := tarEntryNames(t, archive.Bytes()); strings.Join(entries, ",") != backupManifestName+","+backupDatabaseName+","+backupFilesName {
		t.Fatalf("unexpected archive entries: %v", entries)
	}

	if err := os.WriteFile(filepath.Join(service.backupDir(backup.ID), backupDatabaseName), []byte("tampered"), 0o600); err != nil {
		t.Fatalf("tamper with the dump: %v", err)
	}
	damaged, err := service.Backup(ctx, backup.ID)
	if err != nil || damaged.Verified || damaged.Problem == "" {
		t.Fatalf("tampering must be reported: %+v (%v)", damaged, err)
	}
	plan, err := service.PreviewRestore(ctx, backup.ID)
	if err != nil || plan.ChecksumVerified || len(plan.Warnings) == 0 {
		t.Fatalf("a damaged backup must not preview as restorable: %+v (%v)", plan, err)
	}
	if err := service.DeleteBackup(ctx, backup.ID); err != nil {
		t.Fatalf("delete backup: %v", err)
	}
	if err := service.DeleteBackup(ctx, backup.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting a missing backup must report not found, got %v", err)
	}

	imported, err := service.ImportBackup(ctx, bytes.NewReader(archive.Bytes()), 0)
	if err != nil {
		t.Fatalf("import backup: %v", err)
	}
	if imported.ID != backup.ID || !imported.Verified || imported.Origin != "imported" {
		t.Fatalf("unexpected imported backup: %+v", imported)
	}
	if listed, err := service.ListBackups(ctx); err != nil || len(listed) != 1 || listed[0].Origin != "imported" {
		t.Fatalf("an imported archive must stay labelled imported: %+v (%v)", listed, err)
	}
	if _, err := service.ImportBackup(ctx, bytes.NewReader(archive.Bytes()), 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("importing the same backup twice must conflict, got %v", err)
	}
	if err := service.DeleteBackup(ctx, backup.ID); err != nil {
		t.Fatalf("delete backup: %v", err)
	}
	zipped, err := service.ImportBackup(ctx, bytes.NewReader(zipFromTar(t, archive.Bytes())), 0)
	if err != nil {
		t.Fatalf("import zip backup: %v", err)
	}
	if zipped.ID != backup.ID || !zipped.Verified {
		t.Fatalf("unexpected imported zip backup: %+v", zipped)
	}

	hostile := tarArchive(t, []archiveEntry{
		{name: backupManifestName, body: []byte("{}")},
		{name: backupDatabaseName, body: []byte("dump")},
		{name: backupFilesName, body: emptyTar()},
		{name: "payload.sh", body: []byte("echo unsafe")},
	})
	if _, err := service.ImportBackup(ctx, bytes.NewReader(hostile), 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an archive with unexpected entries must be refused, got %v", err)
	}
	oversized := bytes.Repeat([]byte("x"), 1024)
	if _, err := service.ImportBackup(ctx, bytes.NewReader(oversized), 128); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an oversized upload must be refused, got %v", err)
	}
}

func tarEntryNames(t *testing.T, body []byte) []string {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(body))
	var names []string
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read archive: %v", err)
		}
		names = append(names, header.Name)
	}
	return names
}

func zipFromTar(t *testing.T, body []byte) []byte {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(body))
	var entries []archiveEntry
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read archive: %v", err)
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read archive entry: %v", err)
		}
		entries = append(entries, archiveEntry{name: header.Name, body: content})
	}
	return zipArchive(t, entries)
}

func TestScheduledBackupRunsOncePerInterval(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{DataDir: t.TempDir()})
	ctx := context.Background()
	if _, err := service.UpdateBackupConfig(ctx, backupConfig{ScheduleEnabled: true, IntervalHours: 1, RetentionCount: 5}); err != nil {
		t.Fatalf("update backup config: %v", err)
	}
	service.maybeScheduleBackup()
	waitFor(t, func() bool {
		backups, err := service.ListBackups(context.Background())
		return err == nil && len(backups) == 1 && backups[0].Origin == "scheduled"
	})
	service.maybeScheduleBackup()
	time.Sleep(200 * time.Millisecond)
	backups, err := service.ListBackups(ctx)
	if err != nil || len(backups) != 1 {
		t.Fatalf("the schedule must run once per interval, got %+v (%v)", backups, err)
	}
}

func TestRestoreReplacesDatabaseAndKeepsRollbackCopy(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	var (
		quiesced = false
		resumed  = false
	)
	options := Options{
		DataDir: t.TempDir(), AllowLiveRestore: true, AutoRestart: true,
		Quiesce: func(context.Context) error { quiesced = true; return nil },
		Resume:  func(context.Context) error { resumed = true; return nil },
	}
	service := newTestService(t, pool, options)
	if _, err := pool.Exec(ctx, `CREATE TABLE restore_probe (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create probe table: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO restore_probe (id) VALUES ('kept')`); err != nil {
		t.Fatalf("insert probe row: %v", err)
	}
	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM restore_probe`); err != nil {
		t.Fatalf("delete probe row: %v", err)
	}

	plan, err := service.PreviewRestore(ctx, backup.ID)
	if err != nil || !plan.ChecksumVerified || !plan.SchemaCompatible || !plan.WillCreateRollbackBackup || !plan.LiveRestoreEnabled || !plan.RequiresRestart || !plan.AutoRestart {
		t.Fatalf("unexpected restore plan: %+v (%v)", plan, err)
	}
	if _, err := service.Restore(ctx, backup.ID, "wrong"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a mismatched confirmation must be refused, got %v", err)
	}

	result, err := service.Restore(ctx, backup.ID, backup.ID)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !result.RestartRequired || !result.AutoRestart || result.RollbackBackupID == "" || result.BackupID != backup.ID {
		t.Fatalf("unexpected restore result: %+v", result)
	}
	mentionsAutoRestart := false
	for _, note := range result.Notes {
		if strings.Contains(note, "automatically") {
			mentionsAutoRestart = true
		}
	}
	if !mentionsAutoRestart {
		t.Fatalf("an automatic restart must be reported in the notes: %+v", result.Notes)
	}
	if !quiesced || !resumed {
		t.Fatalf("automation must be paused and resumed around the restore (quiesced=%v resumed=%v)", quiesced, resumed)
	}
	var restored string
	if err := pool.QueryRow(ctx, `SELECT id FROM restore_probe`).Scan(&restored); err != nil || restored != "kept" {
		t.Fatalf("the restored database is missing the probe row: %q (%v)", restored, err)
	}
	rollback, err := service.Backup(ctx, result.RollbackBackupID)
	if err != nil || rollback.Origin != "rollback" || rollback.RollbackFor != backup.ID || !rollback.Verified {
		t.Fatalf("unexpected rollback copy: %+v (%v)", rollback, err)
	}
	logged, err := service.listEvents(ctx, eventFilter{kinds: []string{KindRestore}})
	if err != nil || len(logged) != 1 {
		t.Fatalf("the restore must be recorded: %+v (%v)", logged, err)
	}
}

func TestRestoreRequiresExplicitLiveRestoreOptIn(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	dataDir := t.TempDir()
	service := newTestService(t, pool, Options{DataDir: dataDir})
	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if _, err := service.Restore(ctx, backup.ID, backup.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("restores must be refused without an opt-in, got %v", err)
	}
	withQuiesce := Options{DataDir: dataDir, AllowLiveRestore: true}
	other := newTestService(t, pool, withQuiesce)
	if _, err := other.Restore(ctx, backup.ID, backup.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("restores must be refused without a quiesce hook, got %v", err)
	}
}

func TestRestoreRefusesNewerSchemaVersion(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	service := newTestService(t, pool, Options{
		DataDir: t.TempDir(), AllowLiveRestore: true,
		Quiesce: func(context.Context) error { return nil }, Resume: func(context.Context) error { return nil },
	})
	id := "20990101T000000Z-abcdef99"
	value, database, files := testManifest(id, 999)
	writeBackupDir(t, service.backupDir(id), value, database, files)
	plan, err := service.PreviewRestore(ctx, id)
	if err != nil || plan.SchemaCompatible || len(plan.Warnings) == 0 {
		t.Fatalf("a newer schema version must be reported: %+v (%v)", plan, err)
	}
	if _, err := service.Restore(ctx, id, id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("restoring a newer schema version must be refused, got %v", err)
	}
	if staged, _ := filepath.Glob(service.databasePath + ".restore-*"); len(staged) > 0 {
		t.Fatalf("a refused restore left its staged copy: %v", staged)
	}
}

func TestRetentionPreservesPostgresAndRollbackBackups(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{DataDir: t.TempDir()})
	ctx := context.Background()
	if _, err := service.UpdateBackupConfig(ctx, backupConfig{IntervalHours: 24, RetentionCount: 1}); err != nil {
		t.Fatalf("update backup config: %v", err)
	}
	now := time.Now().UTC()
	manual := []struct {
		id      string
		created time.Time
	}{
		{"20260101T000000Z-00000001", now.Add(-3 * time.Hour)},
		{"20260101T000000Z-00000002", now.Add(-2 * time.Hour)},
		{"20260101T000000Z-00000003", now.Add(-1 * time.Hour)},
	}
	for _, entry := range manual {
		value, database, files := testManifest(entry.id, 12)
		value.Origin = "manual"
		value.CreatedAt = entry.created
		if entry.id == manual[0].id {
			value.FormatVersion = postgresFormatVersion
		}
		writeBackupDir(t, service.backupDir(entry.id), value, database, files)
	}
	rollback, rollbackDatabase, rollbackFiles := testManifest("20260101T000000Z-00000004", 12)
	rollback.Origin = "rollback"
	rollback.CreatedAt = now.Add(-4 * time.Hour)
	writeBackupDir(t, service.backupDir(rollback.ID), rollback, rollbackDatabase, rollbackFiles)

	service.pruneBackups(ctx)
	remaining, err := service.ListBackups(ctx)
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	kept := map[string]bool{}
	for _, backup := range remaining {
		kept[backup.ID] = true
	}
	if !kept[manual[0].id] || !kept[manual[2].id] || !kept[rollback.ID] || len(remaining) != 3 {
		t.Fatalf("retention kept the wrong backups: %+v", remaining)
	}
}

func TestPostgresFormatBackupsListButNeverRestore(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	quiesced := false
	service := newTestService(t, pool, Options{
		AllowLiveRestore: true,
		Quiesce:          func(context.Context) error { quiesced = true; return nil },
		Resume:           func(context.Context) error { return nil },
	})
	id := "20250101T000000Z-0000aaaa"
	value, database, files := testManifest(id, 30)
	value.FormatVersion = postgresFormatVersion
	writeBackupDir(t, service.backupDir(id), value, database, files)
	if listed, err := service.ListBackups(ctx); err != nil || len(listed) != 1 {
		t.Fatalf("a PostgreSQL-format backup must stay listed: %+v (%v)", listed, err)
	}
	plan, err := service.PreviewRestore(ctx, id)
	if err != nil || plan.SchemaCompatible || len(plan.Warnings) == 0 {
		t.Fatalf("a PostgreSQL-format backup must preview as incompatible: %+v (%v)", plan, err)
	}
	if _, err := service.Restore(ctx, id, id); !errors.Is(err, ErrInvalid) || quiesced {
		t.Fatalf("a PostgreSQL-format backup must be refused before automation pauses, got %v (quiesced=%v)", err, quiesced)
	}
	var archive bytes.Buffer
	if err := service.DownloadBackup(ctx, id, &archive); err != nil {
		t.Fatalf("a PostgreSQL-format backup must stay downloadable: %v", err)
	}
	if err := service.DeleteBackup(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ImportBackup(ctx, bytes.NewReader(archive.Bytes()), 0); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "constellarr-migrate") {
		t.Fatalf("importing a PostgreSQL-format backup must point at the converter, got %v", err)
	}
}

func TestDamagedDatabaseFileIsRefusedAndLiveDataKept(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	quiesced := false
	service := newTestService(t, pool, Options{
		AllowLiveRestore: true,
		Quiesce:          func(context.Context) error { quiesced = true; return nil },
		Resume:           func(context.Context) error { return nil },
	})
	if err := service.RecordProviderFailure(ctx, "indexer", "kept"); err != nil {
		t.Fatal(err)
	}
	id := "20260101T000000Z-0000bbbb"
	value, _, files := testManifest(id, 1)
	database := bytes.Repeat([]byte("not a database "), 512)
	value.DatabaseSHA256, value.DatabaseBytes = sha256Hex(database), int64(len(database))
	writeBackupDir(t, service.backupDir(id), value, database, files)
	if _, err := service.Restore(ctx, id, id); !errors.Is(err, ErrInvalid) || quiesced {
		t.Fatalf("a damaged database file must be refused before automation pauses, got %v (quiesced=%v)", err, quiesced)
	}
	events, err := service.listEvents(ctx, eventFilter{})
	if err != nil || len(events) != 1 || events[0].Message != "kept" {
		t.Fatalf("the live database must be unchanged: %+v (%v)", events, err)
	}
}

func TestRestoreKeepsIdentifierSequences(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	service := newTestService(t, pool, Options{
		AllowLiveRestore: true,
		Quiesce:          func(context.Context) error { return nil },
		Resume:           func(context.Context) error { return nil },
	})
	for range 3 {
		if err := service.RecordProviderFailure(ctx, "indexer", "failure"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM operations_events WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Restore(ctx, backup.ID, backup.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	var next int64
	if err := pool.QueryRow(ctx, `INSERT INTO operations_events (kind, severity) VALUES ('alert', 'info') RETURNING id`).Scan(&next); err != nil {
		t.Fatal(err)
	}
	// The snapshot holds rows 1 and 2 with a sequence of 3; the restore event takes id 4, so reusing id 3 would show up as 4 here.
	if next != 5 {
		t.Fatalf("a restore must not reuse identifiers already issued in the backup, got %d", next)
	}
}

func TestBackupsLeaveJellyfinPlaybackTokensBehind(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	service := newTestService(t, pool, Options{
		AllowLiveRestore: true,
		Quiesce:          func(context.Context) error { return nil },
		Resume:           func(context.Context) error { return nil },
	})
	const token = "playback-token-that-must-not-leave"
	if _, err := pool.Exec(ctx, `INSERT INTO auth_users (id, name, name_key, password_hash) VALUES ('dave', 'dave', 'dave', '');
		INSERT INTO auth_jellyfin_tokens (token, server, user_id) VALUES (?1, 'http://jellyfin.test', 'dave')`, token); err != nil {
		t.Fatal(err)
	}
	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil || !backup.Verified {
		t.Fatalf("create backup: %+v, %v", backup, err)
	}
	var archive bytes.Buffer
	if err := service.DownloadBackup(ctx, backup.ID, &archive); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(archive.Bytes(), []byte(token)) {
		t.Fatal("a downloadable backup must not carry Jellyfin playback tokens")
	}
	// A token issued after the backup is as live in Jellyfin as the one taken out of it.
	if _, err := pool.Exec(ctx, `INSERT INTO auth_jellyfin_tokens (token, server) VALUES ('issued-later', 'http://jellyfin.test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Restore(ctx, backup.ID, backup.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	var queued int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM auth_jellyfin_tokens WHERE user_id IS NULL AND token IN (?1, 'issued-later')`, token).Scan(&queued); err != nil || queued != 2 {
		t.Fatalf("a restore must keep every live playback token queued for revocation, got %d (%v)", queued, err)
	}
}
