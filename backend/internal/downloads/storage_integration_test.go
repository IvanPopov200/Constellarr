package downloads_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

// writeWorkspace creates a job workspace with a cached part, an assembled archive, and an extracted file.
func writeWorkspace(t *testing.T, root, id string) {
	t.Helper()
	for name, body := range map[string]string{"input/.parts/seg.part": "cache", "input/movie.rar": "rar", "output/movie.mkv": "video"} {
		path := filepath.Join(root, id, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func closedPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// sweepOnce wakes the sweeper and waits for a pass to finish; the sentinel sorts after every job name.
func sweepOnce(t *testing.T, manager *downloads.Manager, root string) {
	t.Helper()
	sentinel := filepath.Join(root, "zzzz-sentinel")
	if err := os.Mkdir(sentinel, 0o700); err != nil {
		t.Fatal(err)
	}
	manager.Tidy()
	waitFor(t, "a sweep", func() bool { return !exists(sentinel) })
}

func TestWorkspaceSweepRemovesOnlyUnneededData(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	directory := t.TempDir()
	root := filepath.Join(directory, "downloads")
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: directory})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(manager.Close)

	for id, status := range map[string]string{
		"imported": "completed", "pending": "completed", "importfail": "completed", "superseded": "completed",
		"cancelold": "cancelled", "cancelnew": "cancelled", "failedjob": "failed", "pausedjob": "paused",
	} {
		insertJob(t, ctx, pool, id, id+"-release", status, "[]")
		writeWorkspace(t, root, id)
	}
	writeWorkspace(t, root, "orphan")
	writeWorkspace(t, root, ".trash-leftover")
	if _, err := pool.Exec(ctx, `UPDATE downloads SET updated_at = now() - interval '2 minutes' WHERE id = 'cancelold';
		INSERT INTO movies (id, data) VALUES ('m1', '{}'), ('m2', '{}'), ('m3', '{}');
		INSERT INTO movie_acquisitions (job_id, movie_id, status) VALUES
		('imported', 'm1', 'imported'), ('importfail', 'm2', 'failed'), ('superseded', 'm3', 'superseded')`); err != nil {
		t.Fatalf("seed jobs: %v", err)
	}
	// Library files hardlinked from the output and folders reached through a link must survive.
	library := t.TempDir()
	if err := os.Link(filepath.Join(root, "imported", "output", "movie.mkv"), filepath.Join(library, "movie.mkv")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep.mkv"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}

	manager.Start(ctx)
	sweepOnce(t, manager, root)

	for id, want := range map[string]string{
		"imported": "", "superseded": "", "cancelold": "", "orphan": "", ".trash-leftover": "",
		"pending": "output", "importfail": "output",
		"cancelnew": "input+output", "failedjob": "input+output", "pausedjob": "input+output",
	} {
		got := []string{}
		for _, part := range []string{"input", "output"} {
			if exists(filepath.Join(root, id, part)) {
				got = append(got, part)
			}
		}
		if strings.Join(got, "+") != want {
			t.Errorf("workspace %s keeps %q, want %q", id, strings.Join(got, "+"), want)
		}
	}
	if body, err := os.ReadFile(filepath.Join(library, "movie.mkv")); err != nil || string(body) != "video" {
		t.Fatalf("library file after cleanup = %q, %v", body, err)
	}
	if !exists(filepath.Join(root, "linked")) || !exists(filepath.Join(outside, "keep.mkv")) {
		t.Fatal("the sweep followed or removed a link out of the download directory")
	}
	// Two outputs of 5 bytes plus three whole workspaces of 13 bytes remain.
	var storage downloads.Storage
	waitFor(t, "the usage figure", func() bool {
		storage, err = manager.Storage(ctx)
		return err == nil && storage.UsedBytes == 2*5+3*13
	})
	if storage.FreeBytes <= 0 || storage.TotalBytes < storage.FreeBytes || storage.Directory != directory {
		t.Fatalf("storage = %+v, want the volume's free space", storage)
	}

	// Retention keeps an imported workspace until its import is old enough.
	if _, err := manager.UpdateStorage(ctx, downloads.StorageSettings{RetentionHours: 1, ReserveBytes: 0}); err != nil {
		t.Fatalf("UpdateStorage: %v", err)
	}
	insertJob(t, ctx, pool, "recent", "recent-release", "completed", "[]")
	writeWorkspace(t, root, "recent")
	if _, err := pool.Exec(ctx, `INSERT INTO movies (id, data) VALUES ('m4', '{}');
		INSERT INTO movie_acquisitions (job_id, movie_id, status) VALUES ('recent', 'm4', 'imported')`); err != nil {
		t.Fatal(err)
	}
	sweepOnce(t, manager, root)
	if !exists(filepath.Join(root, "recent", "input")) || !exists(filepath.Join(root, "recent", "output")) {
		t.Fatal("a workspace inside the retention period was removed")
	}
	if _, err := pool.Exec(ctx, `UPDATE movie_acquisitions SET updated_at = now() - interval '2 hours' WHERE job_id = 'recent';
		UPDATE downloads SET updated_at = now() - interval '2 hours' WHERE id = 'recent'`); err != nil {
		t.Fatal(err)
	}
	sweepOnce(t, manager, root)
	if exists(filepath.Join(root, "recent")) {
		t.Fatal("a workspace past the retention period was kept")
	}
}

// heldQueue starts a manager whose only job cannot fit under a 1 TB reserve and waits for the space hold.
func heldQueue(t *testing.T) (context.Context, *pgxpool.Pool, *downloads.Manager, downloads.Job) {
	t.Helper()
	pool := testSchema(t)
	ctx := context.Background()
	directory := t.TempDir()
	var stat unix.Statfs_t
	if err := unix.Statfs(directory, &stat); err != nil || int64(stat.Bavail)*int64(stat.Bsize) >= 1<<40 {
		t.Skip("needs a volume with less than 1 TB free to simulate a full disk")
	}
	server := newNZBServer(t)
	manager, err := downloads.New(ctx, pool, downloads.Config{
		IndexerURL: server.URL + "/api", APIKey: testAPIKey, Directory: directory,
		Usenet: usenet.Config{Host: "127.0.0.1", Port: closedPort(t), Username: "user", Password: "secret", Connections: 1},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(manager.Close)
	if _, err := manager.UpdateStorage(ctx, downloads.StorageSettings{ReserveBytes: 1 << 40}); err != nil {
		t.Fatalf("UpdateStorage: %v", err)
	}
	job, err := manager.Add(ctx, "space-release", "Space release")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	manager.Start(ctx)
	waitFor(t, "the space hold", func() bool { return manager.PolicySnapshot().Effective.Held })
	return ctx, pool, manager, job
}

// A job that cannot fit holds the whole queue with a readable reason and resumes by itself once space allows.
func TestSpaceHoldPausesQueueUntilSpaceReturns(t *testing.T) {
	ctx, pool, manager, job := heldQueue(t)
	snapshot := manager.PolicySnapshot()
	if !snapshot.Effective.Paused || !strings.Contains(snapshot.Effective.Reason, "free, needs 1.0 TB") || manager.Policy().Allowed() {
		t.Fatalf("held policy = %+v", snapshot.Effective)
	}
	if storage, err := manager.Storage(ctx); err != nil || storage.Hold != snapshot.Effective.Reason {
		t.Fatalf("storage hold = %+v, %v; want %q", storage, err, snapshot.Effective.Reason)
	}
	if used, hold := manager.SpaceStatus(); hold != snapshot.Effective.Reason || used < 0 {
		t.Fatalf("SpaceStatus = %d, %q", used, hold)
	}
	waitForStatus(t, ctx, pool, job.ID, "queued")

	// Lowering the reserve frees the queue; the job then fails only because no Usenet server listens.
	if _, err := manager.UpdateStorage(ctx, downloads.StorageSettings{ReserveBytes: 0}); err != nil {
		t.Fatalf("UpdateStorage: %v", err)
	}
	waitForStatus(t, ctx, pool, job.ID, "failed")
	if snapshot := manager.PolicySnapshot(); snapshot.Effective.Held || snapshot.Effective.Paused {
		t.Fatalf("policy after space returned = %+v", snapshot.Effective)
	}
	if _, hold := manager.SpaceStatus(); hold != "" {
		t.Fatalf("hold after space returned = %q", hold)
	}
	failed, err := manager.Get(ctx, job.ID)
	if err != nil || strings.Contains(failed.Error, "disk space") {
		t.Fatalf("job after space returned = %+v, %v", failed, err)
	}
}

// Cancelling the job that waits for space must not leave the rest of the queue paused.
func TestSpaceHoldLiftsWhenWaitingJobIsCancelled(t *testing.T) {
	ctx, _, manager, job := heldQueue(t)
	if _, err := manager.Cancel(ctx, job.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	waitFor(t, "the hold to lift", func() bool { return !manager.PolicySnapshot().Effective.Held && manager.Policy().Allowed() })
}

func TestStorageSettingsValidation(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	storage, err := manager.Storage(ctx)
	if err != nil || storage.RetentionHours != 0 || storage.ReserveBytes != 1<<30 {
		t.Fatalf("default storage = %+v, %v", storage, err)
	}
	for _, invalid := range []downloads.StorageSettings{{RetentionHours: -1}, {RetentionHours: 8761}, {ReserveBytes: -1}, {ReserveBytes: 1<<40 + 1}} {
		if _, err := manager.UpdateStorage(ctx, invalid); !errors.Is(err, downloads.ErrInvalid) {
			t.Fatalf("UpdateStorage(%+v) = %v, want ErrInvalid", invalid, err)
		}
	}
}
