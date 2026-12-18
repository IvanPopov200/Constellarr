package downloads_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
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

// jobID pads a readable name into the job-ID shape Add generates, which the sweeper requires.
func jobID(name string) string {
	return strings.ToUpper(name) + strings.Repeat("A", 26-len(name))
}

// age backdates everything under path so the sweeper sees it as idle for two days.
func age(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-48 * time.Hour)
	err := filepath.Walk(path, func(p string, _ os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, old, old)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// sweepOnce wakes the sweeper and waits for a pass to finish; the idle orphan sentinel sorts after every job name.
func sweepOnce(t *testing.T, manager *downloads.Manager, root string) {
	t.Helper()
	sentinel := filepath.Join(root, strings.Repeat("Z", 26))
	if err := os.Mkdir(sentinel, 0o700); err != nil {
		t.Fatal(err)
	}
	age(t, sentinel)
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

	for name, status := range map[string]string{
		"imported": "completed", "pending": "completed", "importfail": "completed", "superseded": "completed",
		"tvimported": "completed", "tvfailed": "completed", "albumimported": "completed",
		"cancelold": "cancelled", "cancelnew": "cancelled", "failedold": "failed", "failednew": "failed", "pausedjob": "paused",
	} {
		insertJob(t, ctx, pool, jobID(name), name+"-release", status, "[]")
		writeWorkspace(t, root, jobID(name))
	}
	// Idle orphans go; a fresh orphan may belong to a restored database, and foreign folders were never ours.
	for _, name := range []string{jobID("orphan"), jobID("freshorphan"), ".constellarr-trash-" + jobID("leftover"), ".trash-foreign", "complete", "incomplete", "movies"} {
		writeWorkspace(t, root, name)
	}
	for _, name := range []string{jobID("orphan"), ".trash-foreign", "complete", "incomplete", "movies"} {
		age(t, filepath.Join(root, name))
	}
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE downloads SET updated_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-25 hours') WHERE id = ?1`, []any{jobID("cancelold")}},
		{`UPDATE downloads SET updated_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-8 days') WHERE id = ?1`, []any{jobID("failedold")}},
		{`UPDATE downloads SET updated_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-2 days') WHERE id = ?1`, []any{jobID("failednew")}},
		{`INSERT INTO movies (id, data) VALUES ('m1', '{}'), ('m2', '{}'), ('m3', '{}')`, nil},
		{`INSERT INTO movie_acquisitions (job_id, movie_id, status) VALUES (?1, 'm1', 'imported'), (?2, 'm2', 'import-failed'), (?3, 'm3', 'superseded')`,
			[]any{jobID("imported"), jobID("importfail"), jobID("superseded")}},
		{`INSERT INTO tv_series (id, data) VALUES ('s1', '{}')`, nil},
		{`INSERT INTO tv_acquisitions (job_id, series_id, status) VALUES (?1, 's1', 'imported'), (?2, 's1', 'import-failed')`,
			[]any{jobID("tvimported"), jobID("tvfailed")}},
		{`INSERT INTO music_artists (id, name, data) VALUES ('a1', 'Artist', '{}')`, nil},
		{`INSERT INTO music_albums (id, artist_id, title, data) VALUES ('b1', 'a1', 'Album', '{}')`, nil},
		{`INSERT INTO music_acquisitions (job_id, album_id, status) VALUES (?1, 'b1', 'imported')`, []any{jobID("albumimported")}},
	} {
		if _, err := pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatalf("seed jobs: %s: %v", statement.sql, err)
		}
	}
	// Library files hardlinked from the output and folders reached through a link must survive.
	library := t.TempDir()
	if err := os.Link(filepath.Join(root, jobID("imported"), "output", "movie.mkv"), filepath.Join(library, "movie.mkv")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep.mkv"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, jobID("linked"))); err != nil {
		t.Fatal(err)
	}

	manager.Start(ctx)
	sweepOnce(t, manager, root)

	want := map[string]string{
		"complete": "input+output", "incomplete": "input+output", "movies": "input+output", ".trash-foreign": "input+output",
		jobID("orphan"): "", jobID("freshorphan"): "input+output", ".constellarr-trash-" + jobID("leftover"): "",
	}
	for name, kept := range map[string]string{
		"imported": "", "superseded": "", "tvimported": "", "albumimported": "", "cancelold": "", "failedold": "",
		"pending": "output", "importfail": "output", "tvfailed": "output",
		"cancelnew": "input+output", "failednew": "input+output", "pausedjob": "input+output",
	} {
		want[jobID(name)] = kept
	}
	for name, kept := range want {
		got := []string{}
		for _, part := range []string{"input", "output"} {
			if exists(filepath.Join(root, name, part)) {
				got = append(got, part)
			}
		}
		if strings.Join(got, "+") != kept {
			t.Errorf("workspace %s keeps %q, want %q", name, strings.Join(got, "+"), kept)
		}
	}
	if body, err := os.ReadFile(filepath.Join(library, "movie.mkv")); err != nil || string(body) != "video" {
		t.Fatalf("library file after cleanup = %q, %v", body, err)
	}
	if !exists(filepath.Join(root, jobID("linked"))) || !exists(filepath.Join(outside, "keep.mkv")) {
		t.Fatal("the sweep followed or removed a link out of the download directory")
	}
	// Three outputs of 5 bytes plus eight whole workspaces of 13 bytes remain.
	var storage downloads.Storage
	waitFor(t, "the usage figure", func() bool {
		storage, err = manager.Storage(ctx)
		return err == nil && storage.UsedBytes == 3*5+8*13
	})
	if storage.FreeBytes <= 0 || storage.TotalBytes < storage.FreeBytes || storage.Directory != directory {
		t.Fatalf("storage = %+v, want the volume's free space", storage)
	}

	// Retention keeps an imported workspace until its import is old enough.
	if _, err := manager.UpdateStorage(ctx, downloads.StorageSettings{RetentionHours: 1, ReserveBytes: 0}); err != nil {
		t.Fatalf("UpdateStorage: %v", err)
	}
	recent := jobID("recent")
	insertJob(t, ctx, pool, recent, "recent-release", "completed", "[]")
	writeWorkspace(t, root, recent)
	if _, err := pool.Exec(ctx, `INSERT INTO movies (id, data) VALUES ('m4', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO movie_acquisitions (job_id, movie_id, status) VALUES (?1, 'm4', 'imported')`, recent); err != nil {
		t.Fatal(err)
	}
	sweepOnce(t, manager, root)
	if !exists(filepath.Join(root, recent, "input")) || !exists(filepath.Join(root, recent, "output")) {
		t.Fatal("a workspace inside the retention period was removed")
	}
	for _, table := range []string{"movie_acquisitions WHERE job_id", "downloads WHERE id"} {
		parts := strings.SplitN(table, " WHERE ", 2)
		if _, err := pool.Exec(ctx, `UPDATE `+parts[0]+` SET updated_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-2 hours') WHERE `+parts[1]+` = ?1`, recent); err != nil {
			t.Fatal(err)
		}
	}
	sweepOnce(t, manager, root)
	if exists(filepath.Join(root, recent)) {
		t.Fatal("a workspace past the retention period was kept")
	}
}

// heldQueue starts a manager whose only job cannot fit in the simulated free space and waits for the space hold.
func heldQueue(t *testing.T, free func() int64) (context.Context, *db.Pool, *downloads.Manager, downloads.Job) {
	t.Helper()
	pool := testSchema(t)
	ctx := context.Background()
	downloads.FakeFreeSpace(t, free)
	server := newNZBServer(t)
	manager, err := downloads.New(ctx, pool, downloads.Config{
		Indexers: []downloads.Indexer{{URL: server.URL + "/api", APIKey: testAPIKey, Enabled: true}}, Directory: t.TempDir(),
		Usenet: usenet.Config{Servers: []usenet.Server{{Host: "127.0.0.1", Port: closedPort(t), TLS: true, Username: "user", Password: "secret", Connections: 1, Enabled: true}}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(manager.Close)
	job, err := manager.Add(ctx, "space-release", "Space release")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	manager.Start(ctx)
	waitFor(t, "the space hold", func() bool { return manager.PolicySnapshot().Effective.Held })
	return ctx, pool, manager, job
}

// A job that cannot fit holds the whole queue with a readable reason and resumes by itself once space returns.
func TestSpaceHoldPausesQueueUntilSpaceReturns(t *testing.T) {
	var free atomic.Int64
	free.Store(512 << 20)
	ctx, pool, manager, job := heldQueue(t, free.Load)
	snapshot := manager.PolicySnapshot()
	if !snapshot.Effective.Paused || snapshot.Effective.Reason != "512 MB free, needs 1.0 GB" || manager.Policy().Allowed() {
		t.Fatalf("held policy = %+v", snapshot.Effective)
	}
	if storage, err := manager.Storage(ctx); err != nil || storage.Hold != snapshot.Effective.Reason {
		t.Fatalf("storage hold = %+v, %v; want %q", storage, err, snapshot.Effective.Reason)
	}
	if used, hold := manager.SpaceStatus(); hold != snapshot.Effective.Reason || used < 0 {
		t.Fatalf("SpaceStatus = %d, %q", used, hold)
	}
	waitForStatus(t, ctx, pool, job.ID, "queued")

	// Space returns; the job then waits only because no Usenet server listens.
	free.Store(100 << 30)
	waitFor(t, "the wait for the news server", func() bool {
		current, err := manager.Get(ctx, job.ID)
		return err == nil && current.Status == "queued" && strings.Contains(current.Error, "could not reach the provider")
	})
	if snapshot := manager.PolicySnapshot(); snapshot.Effective.Held || snapshot.Effective.Paused {
		t.Fatalf("policy after space returned = %+v", snapshot.Effective)
	}
	if _, hold := manager.SpaceStatus(); hold != "" {
		t.Fatalf("hold after space returned = %q", hold)
	}
}

// A step that fails once the disk has filled mid-job, as a full assembly or PAR2 repair would, waits for space instead of failing.
func TestFailureAfterDiskFillsWaitsForSpace(t *testing.T) {
	var checks atomic.Int64
	// The transfer preflight sees room; every later check sees a nearly full disk.
	ctx, pool, manager, job := heldQueue(t, func() int64 {
		if checks.Add(1) == 1 {
			return 100 << 30
		}
		return 1 << 20
	})
	if current, err := manager.Get(ctx, job.ID); err != nil || current.Status != "queued" || current.Error != "" {
		t.Fatalf("job waiting for space = %+v, %v", current, err)
	}
	if reason := manager.PolicySnapshot().Effective.Reason; reason != "1.0 MB free, needs 1.0 GB" {
		t.Fatalf("hold reason = %q", reason)
	}
	var failures int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE status = 'failed'`).Scan(&failures); err != nil || failures != 0 {
		t.Fatalf("failed jobs = %d, %v", failures, err)
	}
}

// Cancelling the job that waits for space must not leave the rest of the queue paused.
func TestSpaceHoldLiftsWhenWaitingJobIsCancelled(t *testing.T) {
	ctx, _, manager, job := heldQueue(t, func() int64 { return 512 << 20 })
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
