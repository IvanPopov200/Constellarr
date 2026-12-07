package operations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const quiesceTimeout = 60 * time.Second

type RestorePlan struct {
	Backup                   Backup   `json:"backup"`
	LiveRestoreEnabled       bool     `json:"liveRestoreEnabled"`
	QuiesceConfigured        bool     `json:"quiesceConfigured"`
	ChecksumVerified         bool     `json:"checksumVerified"`
	SchemaCompatible         bool     `json:"schemaCompatible"`
	CurrentSchemaVersion     int      `json:"currentSchemaVersion"`
	WillCreateRollbackBackup bool     `json:"willCreateRollbackBackup"`
	RequiresRestart          bool     `json:"requiresRestart"`
	AutoRestart              bool     `json:"autoRestart"`
	Warnings                 []string `json:"warnings,omitempty"`
}

type RestoreResult struct {
	BackupID         string   `json:"backupId"`
	RollbackBackupID string   `json:"rollbackBackupId,omitempty"`
	RestartRequired  bool     `json:"restartRequired"`
	AutoRestart      bool     `json:"autoRestart"`
	DurationSeconds  float64  `json:"durationSeconds"`
	Notes            []string `json:"notes,omitempty"`
}

func (s *Service) PreviewRestore(ctx context.Context, id string) (RestorePlan, error) {
	if !validBackupID(id) {
		return RestorePlan{}, ErrNotFound
	}
	value, err := loadManifest(s.backupDir(id))
	if err != nil {
		return RestorePlan{}, err
	}
	plan := RestorePlan{
		Backup: viewOfManifest(value, false), LiveRestoreEnabled: s.options.AllowLiveRestore,
		QuiesceConfigured: s.options.Quiesce != nil, WillCreateRollbackBackup: true,
		RequiresRestart: true, AutoRestart: s.options.AutoRestart,
	}
	if err := verifyBackup(s.backupDir(id), value); err != nil {
		plan.Warnings = append(plan.Warnings, err.Error())
	} else {
		plan.ChecksumVerified = true
		plan.Backup.Verified = true
	}
	current, err := s.schemaVersion(ctx)
	if err != nil {
		return RestorePlan{}, err
	}
	plan.CurrentSchemaVersion = current
	plan.SchemaCompatible = value.FormatVersion == backupFormatVersion && value.SchemaVersion <= current
	if value.FormatVersion != backupFormatVersion {
		plan.Warnings = append(plan.Warnings, "This backup holds a PostgreSQL dump from an earlier release and cannot be restored directly; see docs/sqlite-migration.md.")
	} else if !plan.SchemaCompatible {
		plan.Warnings = append(plan.Warnings, "The backup was created by a newer schema version.")
	}
	if !plan.LiveRestoreEnabled {
		plan.Warnings = append(plan.Warnings, "Live restores are disabled; the database is never replaced automatically.")
	}
	return plan, nil
}

// Restore replaces the live database from a verified backup after pausing automation.
func (s *Service) Restore(ctx context.Context, id, confirm string) (RestoreResult, error) {
	started := time.Now()
	if !validBackupID(id) {
		return RestoreResult{}, ErrNotFound
	}
	if strings.TrimSpace(confirm) != id {
		return RestoreResult{}, InvalidError("type the backup identifier to confirm the restore")
	}
	value, err := loadManifest(s.backupDir(id))
	if err != nil {
		return RestoreResult{}, err
	}
	if !s.options.AllowLiveRestore {
		return RestoreResult{}, ConflictError("live restores are disabled; the database was not changed")
	}
	if s.options.Quiesce == nil {
		return RestoreResult{}, ConflictError("live restores need a Quiesce callback that stops automation")
	}
	// Admission happens before any blocking lock so a queued request cannot start a second restore.
	if !s.maintenance.CompareAndSwap(false, true) {
		return RestoreResult{}, ConflictError("another restore is already running")
	}
	defer s.maintenance.Store(false)
	// A rejected backup must leave running work alone, so its staged copy is validated before the drain.
	scratch, err := s.stageRestore(ctx, id, value)
	if err != nil {
		return RestoreResult{}, err
	}
	defer os.Remove(scratch)
	// One bound covers the drain and the locks, since a backup can hold them while it waits on the database.
	waitCtx, cancelWait := context.WithTimeout(ctx, quiesceTimeout)
	defer cancelWait()
	if err := s.drainWork(waitCtx); err != nil {
		return RestoreResult{}, errors.New("operations: running jobs did not stop: " + err.Error())
	}
	for !s.backupMu.TryLock() {
		select {
		case <-waitCtx.Done():
			return RestoreResult{}, ConflictError("another backup or restore is still running")
		case <-time.After(maintenanceRetry):
		}
	}
	defer s.backupMu.Unlock()
	s.collectMu.Lock()
	defer s.collectMu.Unlock()
	if err := ctx.Err(); err != nil {
		return RestoreResult{}, ConflictError("the restore request was cancelled")
	}
	release, err := s.acquireMaintenanceLock(waitCtx)
	if err != nil {
		return RestoreResult{}, err
	}
	defer release()
	quiesceCtx, cancelQuiesce := context.WithTimeout(ctx, quiesceTimeout)
	pauseErr := s.options.Quiesce(quiesceCtx)
	cancelQuiesce()
	if pauseErr != nil {
		return RestoreResult{}, errors.New("operations: automation could not be paused: " + truncate(pauseErr.Error(), 200))
	}
	var notes []string
	defer func() {
		resumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), quiesceTimeout)
		defer cancel()
		if err := s.options.Resume(resumeCtx); err != nil {
			s.logger.Warn("operations: automation resume failed after restore", "error", truncate(err.Error(), 200))
		}
	}()
	rollback, err := s.createBackupLocked(ctx, "rollback", id)
	if err != nil {
		return RestoreResult{}, errors.New("operations: the rollback copy could not be created; the database was not changed")
	}
	notes = append(notes, "Rollback copy "+rollback.ID+" holds the database state from before this restore.")
	restoreCtx, cancelRestore := context.WithTimeout(ctx, s.options.RestoreTimeout)
	defer cancelRestore()
	if err := s.replaceDatabase(restoreCtx, scratch, !s.options.DisableRestoreVerification); err != nil {
		message := strings.TrimPrefix(err.Error(), "operations: ")
		notes = append(notes, "The restore failed inside a single transaction; the previous database state remains in place.")
		s.recordRestoreFailure(ctx, id, message)
		return RestoreResult{BackupID: id, RollbackBackupID: rollback.ID, Notes: notes}, errors.New("operations: the database restore failed: " + message)
	}
	s.restores.Add(1)
	if err := s.loadConfig(ctx); err != nil {
		notes = append(notes, "Restored settings could not be reloaded; restart the server.")
	}
	if err := s.insertEvent(ctx, Event{
		Kind: KindRestore, Severity: severityWarning, Source: "backups",
		Message: "Database restored from backup " + id + " (rollback copy " + rollback.ID + ").", Ref: id,
	}); err != nil {
		s.logger.Debug("operations: restore event could not be recorded")
	}
	s.logger.Warn("operations: database restored", "backup", id, "rollback", rollback.ID)
	notes = append(notes, s.restartNote())
	return RestoreResult{
		BackupID: id, RollbackBackupID: rollback.ID, RestartRequired: true, AutoRestart: s.options.AutoRestart,
		DurationSeconds: time.Since(started).Seconds(), Notes: notes,
	}, nil
}

// stageRestore copies the backup's database beside the live file and validates that copy, so the bytes checked are the bytes restored.
func (s *Service) stageRestore(ctx context.Context, id string, value manifest) (scratch string, err error) {
	if value.FormatVersion != backupFormatVersion {
		return "", InvalidError(legacyBackupMessage)
	}
	if err := verifyBackup(s.backupDir(id), value); err != nil {
		return "", err
	}
	scratch = s.databasePath + ".restore-" + randomHex(6)
	if err := copyFile(filepath.Join(s.backupDir(id), backupDatabaseName), scratch); err != nil {
		return "", errors.New("operations: the backup could not be staged next to the database")
	}
	defer func() {
		if err != nil {
			os.Remove(scratch)
		}
	}()
	if sum, size, err := hashFile(scratch); err != nil || sum != value.DatabaseSHA256 || size != value.DatabaseBytes {
		return "", InvalidError("the backup database file does not match its checksum")
	}
	current, err := s.schemaVersion(ctx)
	if err != nil {
		return "", err
	}
	if value.SchemaVersion > current {
		return "", InvalidError("the backup was created by a newer schema version and cannot be restored")
	}
	stored, err := s.inspectDatabase(ctx, scratch, false)
	if err != nil {
		return "", err
	}
	if stored > current {
		return "", InvalidError("the backup was created by a newer schema version and cannot be restored")
	}
	return scratch, nil
}

func (s *Service) restartNote() string {
	if s.options.AutoRestart {
		return "The server restarts and reconnects automatically after this restore."
	}
	return "Restart the server so every service reconnects to the restored database."
}

func randomHex(bytes int) string {
	random := make([]byte, bytes)
	if _, err := rand.Read(random); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(random)
}

func (s *Service) recordRestoreFailure(ctx context.Context, id, message string) {
	if err := s.insertEvent(ctx, Event{
		Kind: KindRestore, Severity: severityCritical, Source: "backups",
		Message: "Restore of backup " + id + " failed: " + message, Ref: id,
	}); err != nil {
		s.logger.Debug("operations: restore failure could not be recorded")
	}
}
