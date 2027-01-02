package downloads_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

const testAPIKey = "synthetic-key-123"

const testNZB = `<?xml version="1.0" encoding="UTF-8"?>
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
  <head><meta type="title">Big Buck Bunny</meta></head>
  <file poster="poster &lt;poster@example.com&gt;" date="1136214245" subject="[1/1] - &quot;big.buck.bunny.mkv&quot; yEnc (1/1)">
    <groups><group>alt.binaries.test</group></groups>
    <segments><segment bytes="1024" number="1">synthetic-part-1@example.com</segment></segments>
  </file>
</nzb>`

// testSchema opens a fresh database file for one test; New applies the schema.
func testSchema(t *testing.T) *db.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "constellarr.db"))
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestManagerMigrationsAndDuplicateRelease(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	directory := t.TempDir()

	// Concurrent startup on a fresh schema must apply every migration exactly once.
	var starts sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		starts.Add(1)
		go func() {
			defer starts.Done()
			_, err := downloads.New(ctx, pool, downloads.Config{Directory: directory})
			errs <- err
		}()
	}
	starts.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent New: %v", err)
		}
	}
	if _, err := downloads.New(ctx, pool, downloads.Config{Directory: directory}); err != nil {
		t.Fatalf("New after migrations (idempotence): %v", err)
	}
	if _, err := pool.Exec(ctx, `SELECT 1 FROM downloads LIMIT 1`); err != nil {
		t.Fatalf("downloads table is missing: %v", err)
	}
	if _, err := pool.Exec(ctx, `SELECT 1 FROM settings LIMIT 1`); err != nil {
		t.Fatalf("settings table is missing: %v", err)
	}

	// An unconfigured source still starts, lists, and reports ErrNotConfigured.
	idle, err := downloads.New(ctx, pool, downloads.Config{Directory: directory})
	if err != nil {
		t.Fatalf("New without sources: %v", err)
	}
	if _, err := idle.Search(ctx, "dune"); !errors.Is(err, downloads.ErrNotConfigured) {
		t.Fatalf("Search without an indexer: got %v, want ErrNotConfigured", err)
	}
	if err := idle.TestIndexers(ctx); !errors.Is(err, downloads.ErrNotConfigured) {
		t.Fatalf("TestIndexers without an indexer: got %v, want ErrNotConfigured", err)
	}
	if err := idle.TestServers(ctx); !errors.Is(err, downloads.ErrNotConfigured) {
		t.Fatalf("TestServers without a provider: got %v, want ErrNotConfigured", err)
	}
	if _, err := idle.Add(ctx, "release-one", "Title"); !errors.Is(err, downloads.ErrNotConfigured) {
		t.Fatalf("Add without an indexer: got %v, want ErrNotConfigured", err)
	}
	if jobs, err := idle.List(ctx, "usenet", 50, ""); err != nil || jobs == nil || len(jobs) != 0 {
		t.Fatalf("List without sources: got %+v, %v", jobs, err)
	}
	if _, err := idle.Get(ctx, "missing-job"); !errors.Is(err, downloads.ErrNotFound) {
		t.Fatalf("Get of a missing job: got %v, want ErrNotFound", err)
	}

	// Storage failures surface as a sanitized error without the database location.
	brokenPath := filepath.Join(t.TempDir(), "supersecret-location.db")
	broken, err := db.Open(ctx, brokenPath)
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	if _, err := downloads.New(ctx, broken, downloads.Config{Directory: t.TempDir()}); err == nil {
		t.Fatal("New with a closed database succeeded")
	} else if strings.Contains(err.Error(), "supersecret") || strings.Contains(err.Error(), brokenPath) {
		t.Fatalf("database error leaks its location: %v", err)
	}

	var nzbRequests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nzbRequests++
		query := r.URL.Query()
		if query.Get("t") != "get" || query.Get("id") != "duplicate-release_1" || query.Get("apikey") != testAPIKey {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-nzb")
		fmt.Fprint(w, testNZB)
	}))
	defer server.Close()
	manager, err := downloads.New(ctx, pool, downloads.Config{
		IndexerURL: server.URL + "/api", APIKey: testAPIKey, Directory: directory,
	})
	if err != nil {
		t.Fatalf("New with a synthetic indexer: %v", err)
	}

	first, err := manager.Add(ctx, "duplicate-release_1", "Big Buck Bunny 2008 1080p")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	second, err := manager.Add(ctx, "duplicate-release_1", "Big Buck Bunny 2008 1080p")
	if err != nil {
		t.Fatalf("Add duplicate: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("duplicate add created %s and %s, want one job", first.ID, second.ID)
	}
	if nzbRequests != 1 {
		t.Fatalf("the NZB was fetched %d times, want 1 for a duplicate release", nzbRequests)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE release_id = ?1`, "duplicate-release_1").Scan(&rows); err != nil {
		t.Fatalf("count duplicate rows: %v", err)
	}
	if rows != 1 {
		t.Fatalf("release stored %d times, want 1", rows)
	}
	var stored []byte
	if err := pool.QueryRow(ctx, `SELECT nzb FROM downloads WHERE id = ?1`, first.ID).Scan(&stored); err != nil {
		t.Fatalf("read stored NZB: %v", err)
	}
	if string(stored) != testNZB {
		t.Fatalf("stored NZB differs from the fetched document")
	}

	encoded, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal job: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("job JSON is invalid: %s", encoded)
	}
	for _, key := range []string{"id", "releaseId", "title", "status", "bytesDone", "bytesTotal",
		"segmentsDone", "segmentsTotal", "missingSegments", "createdAt", "updatedAt", "files"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("job JSON is missing %q: %s", key, encoded)
		}
	}
	if _, ok := fields["error"]; ok {
		t.Fatalf("job JSON includes an empty error: %s", encoded)
	}
	if string(fields["files"]) != "[]" {
		t.Fatalf("empty files = %s, want []", fields["files"])
	}
	if first.Status != "queued" || first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() {
		t.Fatalf("new job = %+v, want a queued job with timestamps", first)
	}

	for name, input := range map[string][2]string{
		"unsafe release ID":    {"bad id!", "Title"},
		"blank title":          {"safe-release", "   "},
		"oversized title":      {"safe-release", strings.Repeat("x", 301)},
		"oversized release ID": {strings.Repeat("a", 129), "Title"},
	} {
		if _, err := manager.Add(ctx, input[0], input[1]); !errors.Is(err, downloads.ErrInvalid) {
			t.Fatalf("%s: got %v, want ErrInvalid", name, err)
		}
	}
	if nzbRequests != 1 {
		t.Fatalf("an invalid add reached the indexer: %d requests", nzbRequests)
	}

	// A restart keeps the job and its persisted NZB.
	restarted, err := downloads.New(ctx, pool, downloads.Config{
		IndexerURL: server.URL + "/api", APIKey: testAPIKey, Directory: directory,
	})
	if err != nil {
		t.Fatalf("New after restart: %v", err)
	}
	reloaded, err := restarted.Get(ctx, first.ID)
	if err != nil {
		t.Fatalf("Get after restart: %v", err)
	}
	if reloaded.ID != first.ID || reloaded.ReleaseID != first.ReleaseID || reloaded.Status != "queued" || reloaded.Title != first.Title {
		t.Fatalf("reloaded job = %+v, want the original queued job", reloaded)
	}
	listed, err := restarted.List(ctx, "usenet", 50, "")
	if err != nil || len(listed) != 1 || listed[0].ID != first.ID {
		t.Fatalf("List after restart = %+v, %v", listed, err)
	}

	// Unfinished jobs are never cut off; finished ones come a page at a time, newest first.
	const extra = 55
	for i := 0; i < extra; i++ {
		id := fmt.Sprintf("extra-job-%02d", i)
		if _, err := pool.Exec(ctx,
			`INSERT INTO downloads (id, release_id, title, nzb, created_at, updated_at)
			 VALUES (?1, ?2, ?3, ?4, strftime('%Y-%m-%d %H:%M:%f000', 'now', '+' || ?5 || ' seconds'), `+db.Now+`)`,
			id, "release-"+id, "Extra "+id, []byte(testNZB), i); err != nil {
			t.Fatalf("insert extra job: %v", err)
		}
	}
	listed, err = restarted.List(ctx, "usenet", 50, "")
	if err != nil || len(listed) != extra+1 {
		t.Fatalf("List of queued jobs = %d jobs, %v; want all %d", len(listed), err, extra+1)
	}
	// The extra jobs finished in creation order; the long-queued first job finishes last and must lead the first page.
	if _, err := pool.Exec(ctx, `UPDATE downloads SET status = 'completed',
		finished_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-' || (55 - CAST(substr(id, 11) AS INTEGER)) || ' seconds') WHERE id LIKE 'extra-job-%'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE downloads SET status = 'failed', error = 'articles are missing' WHERE id = ?1`, first.ID); err != nil {
		t.Fatal(err)
	}
	listed, err = restarted.List(ctx, "usenet", 50, "")
	if err != nil || len(listed) != 50 || listed[0].ID != first.ID || listed[0].FinishedAt == nil || listed[1].ID != fmt.Sprintf("extra-job-%02d", extra-1) {
		t.Fatalf("first page = %d jobs, %v; want the just-failed job and then the latest finished", len(listed), err)
	}
	older, err := restarted.List(ctx, "usenet", 50, listed[49].ID)
	if err != nil || len(older) != extra+1-50 || older[0].ID != "extra-job-05" {
		t.Fatalf("next page = %+v, %v; want the 6 oldest finished jobs", older, err)
	}
	// A failure stays on the first page however many jobs finish after it, until it is retried.
	if _, err := pool.Exec(ctx, `UPDATE downloads SET finished_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-1 hours') WHERE id = ?1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if listed, err = restarted.List(ctx, "usenet", 50, ""); err != nil || len(listed) != 51 || listed[50].ID != first.ID {
		t.Fatalf("first page = %d jobs, %v; want 50 finished jobs and the older failure", len(listed), err)
	}
	// A newer grab for the same movie replaces the failure, and dismissing it lets it age out too.
	if _, err := pool.Exec(ctx, `INSERT INTO movies (id, data) VALUES ('m1', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO movie_acquisitions (job_id, movie_id) VALUES (?1, 'm1'), ('extra-job-00', 'm1')`, first.ID); err != nil {
		t.Fatal(err)
	}
	if listed, err = restarted.List(ctx, "usenet", 50, ""); err != nil || len(listed) != 50 || slices.ContainsFunc(listed, func(job downloads.Job) bool { return job.ID == first.ID }) {
		t.Fatalf("first page = %d jobs, %v; want the replaced failure to age out", len(listed), err)
	}
	if older, err = restarted.List(ctx, "usenet", 50, listed[49].ID); err != nil || older[len(older)-1].ID != first.ID || !older[len(older)-1].Replaced {
		t.Fatalf("older page = %+v, %v; want the failure marked replaced", older, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM movie_acquisitions`); err != nil {
		t.Fatal(err)
	}
	if dismissed, err := restarted.Cancel(ctx, first.ID); err != nil || dismissed.Status != "cancelled" {
		t.Fatalf("dismiss failure = %+v, %v", dismissed, err)
	}
	if listed, err = restarted.List(ctx, "usenet", 50, ""); err != nil || len(listed) != 50 {
		t.Fatalf("first page = %d jobs, %v; want the dismissed failure to age out", len(listed), err)
	}
	if _, err := restarted.List(ctx, "usenet", 50, "missing-job"); !errors.Is(err, downloads.ErrInvalid) {
		t.Fatalf("List before an unknown job = %v, want ErrInvalid", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE downloads SET status = 'queued' WHERE id = ?1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if listed, err = restarted.List(ctx, "usenet", 1, ""); err != nil || len(listed) != 2 || listed[0].ID != first.ID || listed[0].FinishedAt != nil {
		t.Fatalf("after a retry = %+v, %v; want the job unfinished and listed first", listed, err)
	}
	for _, bad := range []struct {
		protocol string
		limit    int
	}{{"nzb", 50}, {"usenet", 0}, {"usenet", 201}} {
		if _, err := restarted.List(ctx, bad.protocol, bad.limit, ""); !errors.Is(err, downloads.ErrInvalid) {
			t.Fatalf("List(%q, %d) = %v, want ErrInvalid", bad.protocol, bad.limit, err)
		}
	}
}

func TestManagerRetryAndInterruptedRequeue(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	directory := t.TempDir()
	server := newNZBServer(t)
	manager, err := downloads.New(ctx, pool, downloads.Config{
		IndexerURL: server.URL + "/api", APIKey: testAPIKey, Directory: directory,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	job, err := manager.Add(ctx, "interrupted-release", "Interrupted release")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := manager.Retry(ctx, job.ID); !errors.Is(err, downloads.ErrConflict) {
		t.Fatalf("Retry of a queued job: got %v, want ErrConflict", err)
	}
	completed, err := manager.Add(ctx, "completed-release", "Completed release")
	if err != nil {
		t.Fatalf("Add completed: %v", err)
	}
	files, err := json.Marshal([]downloads.OutputFile{{
		Name: "movie.mkv", Size: 4,
		URL: "/api/v1/downloads/" + completed.ID + "/file?name=movie.mkv",
	}})
	if err != nil {
		t.Fatalf("marshal output files: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE downloads SET status = 'completed', files = ?2 WHERE id = ?1`,
		completed.ID, string(files)); err != nil {
		t.Fatalf("mark completed: %v", err)
	}
	// Simulate a download interrupted mid-transfer with persisted progress.
	if _, err := pool.Exec(ctx,
		`UPDATE downloads SET status = 'downloading', bytes_done = 4096, bytes_total = 8192,
		 segments_done = 3, segments_total = 10, missing_segments = 1 WHERE id = ?1`, job.ID); err != nil {
		t.Fatalf("simulate interruption: %v", err)
	}

	// A restarted manager requeues interrupted work and fails it without Usenet configured.
	restarted, err := downloads.New(ctx, pool, downloads.Config{Directory: directory})
	if err != nil {
		t.Fatalf("New after restart: %v", err)
	}
	t.Cleanup(restarted.Close)
	restarted.Start(context.Background())
	waitForStatus(t, ctx, pool, job.ID, "failed")
	closed := make(chan struct{})
	go func() {
		restarted.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(15 * time.Second):
		t.Fatal("Close did not stop the coordinator")
	}

	failed, err := restarted.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("Get after requeue: %v", err)
	}
	if failed.Status != "failed" || failed.Error == "" {
		t.Fatalf("interrupted job = %+v, want a failed job with an error", failed)
	}
	if !strings.Contains(failed.Error, "not configured") {
		t.Fatalf("failure message %q is not actionable", failed.Error)
	}
	if failed.BytesDone != 4096 || failed.BytesTotal != 8192 || failed.SegmentsDone != 3 ||
		failed.SegmentsTotal != 10 || failed.MissingSegments != 1 {
		t.Fatalf("interrupted progress was not preserved: %+v", failed)
	}
	untouched, err := restarted.Get(ctx, completed.ID)
	if err != nil {
		t.Fatalf("Get completed job: %v", err)
	}
	if untouched.Status != "completed" || len(untouched.Files) != 1 {
		t.Fatalf("completed job was disturbed: %+v", untouched)
	}

	retried, err := restarted.Retry(ctx, job.ID)
	if err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if retried.Status != "queued" || retried.Error != "" || retried.ID != job.ID || retried.ReleaseID != job.ReleaseID {
		t.Fatalf("retried job = %+v, want the same queued job without an error", retried)
	}
	if _, err := restarted.Retry(ctx, job.ID); !errors.Is(err, downloads.ErrConflict) {
		t.Fatalf("Retry of a queued job: got %v, want ErrConflict", err)
	}
	if _, err := restarted.Retry(ctx, completed.ID); !errors.Is(err, downloads.ErrConflict) {
		t.Fatalf("Retry of a completed job: got %v, want ErrConflict", err)
	}
	if _, err := restarted.Retry(ctx, "missing-job"); !errors.Is(err, downloads.ErrNotFound) {
		t.Fatalf("Retry of a missing job: got %v, want ErrNotFound", err)
	}
	var nzb []byte
	if err := pool.QueryRow(ctx, `SELECT nzb FROM downloads WHERE id = ?1`, job.ID).Scan(&nzb); err != nil {
		t.Fatalf("read retried NZB: %v", err)
	}
	if string(nzb) != testNZB {
		t.Fatal("retry changed the stored NZB")
	}
}

func TestManagerOpenFileGuards(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	directory := t.TempDir()
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: directory})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	const jobID = "completed-file-job"
	outputDir := filepath.Join(directory, "downloads", jobID, "output")
	if err := os.MkdirAll(filepath.Join(outputDir, "Movie"), 0o700); err != nil {
		t.Fatalf("create output: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outputDir, "Movie", "movie.mkv"), []byte("data"), 0o600); err != nil {
		t.Fatalf("write media: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outputDir, "empty.mkv"), nil, 0o600); err != nil {
		t.Fatalf("write empty media: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "secret.mkv"), []byte("secret"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	files, err := json.Marshal([]downloads.OutputFile{
		{Name: "Movie/movie.mkv", Size: 4, URL: "/api/v1/downloads/" + jobID + "/file?name=Movie%2Fmovie.mkv"},
		{Name: "empty.mkv", Size: 0, URL: "/api/v1/downloads/" + jobID + "/file?name=empty.mkv"},
		{Name: "missing.mkv", Size: 10, URL: "/api/v1/downloads/" + jobID + "/file?name=missing.mkv"},
	})
	if err != nil {
		t.Fatalf("marshal output files: %v", err)
	}
	insertJob(t, ctx, pool, jobID, "file-release", "completed", string(files))
	insertJob(t, ctx, pool, "queued-file-job", "queued-file-release", "queued", "[]")

	file, err := manager.OpenFile(ctx, jobID, "Movie/movie.mkv")
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	content, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(content) != "data" {
		t.Fatalf("OpenFile content = %q, %v; want the declared media", content, err)
	}

	for name, tc := range map[string]struct {
		job  string
		file string
		want error
	}{
		"traversal":            {jobID, "../secret.mkv", downloads.ErrNotFound},
		"cleaned traversal":    {jobID, "Movie/../../secret.mkv", downloads.ErrNotFound},
		"absolute path":        {jobID, "/etc/hosts", downloads.ErrNotFound},
		"unknown entry":        {jobID, "other.mkv", downloads.ErrNotFound},
		"empty name":           {jobID, "", downloads.ErrNotFound},
		"declared but missing": {jobID, "missing.mkv", downloads.ErrNotFound},
		"declared but empty":   {jobID, "empty.mkv", downloads.ErrNotFound},
		"active job":           {"queued-file-job", "Movie/movie.mkv", downloads.ErrConflict},
		"unknown job":          {"no-such-job", "Movie/movie.mkv", downloads.ErrNotFound},
	} {
		handle, err := manager.OpenFile(ctx, tc.job, tc.file)
		if handle != nil {
			handle.Close()
		}
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}

// One coordinator per database runs the queue; a second waits and takes over the interrupted work once the first stops.
func TestCoordinatorLockHandsOverWithoutDuplicateWork(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	server := newNZBServer(t)
	cfg := downloads.Config{IndexerURL: server.URL + "/api", APIKey: testAPIKey, Directory: t.TempDir()}
	first, err := downloads.New(ctx, pool, cfg)
	if err != nil {
		t.Fatalf("New first: %v", err)
	}
	job, err := first.Add(ctx, "handover-first", "First release")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	first.Start(context.Background())
	waitForStatus(t, ctx, pool, job.ID, "failed")

	// A second manager on its own pool shares the database file, as a second process would.
	other, err := db.Open(ctx, pool.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	second, err := downloads.New(ctx, other, cfg)
	if err != nil {
		t.Fatalf("New second: %v", err)
	}
	t.Cleanup(second.Close)
	second.Start(context.Background())
	// The row looks claimed by the running coordinator, so the waiting one must not requeue it.
	insertJob(t, ctx, pool, "handover-interrupted", "handover-interrupted-release", "downloading", "[]")
	if _, err := pool.Exec(ctx,
		`UPDATE downloads SET bytes_done = 2048, bytes_total = 4096, segments_done = 2, segments_total = 8 WHERE id = ?1`,
		"handover-interrupted"); err != nil {
		t.Fatalf("simulate interruption: %v", err)
	}
	time.Sleep(time.Second)
	waitForStatus(t, ctx, pool, "handover-interrupted", "downloading")

	closed := make(chan struct{})
	go func() {
		first.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(15 * time.Second):
		t.Fatal("Close did not stop the coordinator")
	}
	// The new holder requeues the stranded job with its progress and runs it; without a Usenet source it fails.
	waitForStatus(t, ctx, pool, "handover-interrupted", "failed")
	reloaded, err := second.Get(ctx, "handover-interrupted")
	if err != nil {
		t.Fatalf("Get interrupted: %v", err)
	}
	if reloaded.BytesDone != 2048 || reloaded.BytesTotal != 4096 || reloaded.SegmentsDone != 2 || reloaded.SegmentsTotal != 8 {
		t.Fatalf("interrupted progress was not preserved across the handover: %+v", reloaded)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM downloads`).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("job rows = %d, %v; want 2 without duplicates", rows, err)
	}
}

// Concurrent claims from many managers and connections hand each queued job to exactly one of them.
func TestConcurrentClaimsNeverShareAJob(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	const jobs, workers = 40, 8
	managers := make([]*downloads.Manager, workers)
	for i := range managers {
		other, err := db.Open(ctx, pool.Path())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(other.Close)
		if managers[i], err = downloads.New(ctx, other, downloads.Config{Directory: t.TempDir()}); err != nil {
			t.Fatalf("New: %v", err)
		}
	}
	for i := 0; i < jobs; i++ {
		insertJob(t, ctx, pool, fmt.Sprintf("claim-job-%02d", i), fmt.Sprintf("claim-release-%02d", i), "queued", "[]")
	}
	var mu sync.Mutex
	claimed := map[string]int{}
	var wg sync.WaitGroup
	for _, manager := range managers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				id, err := downloads.ClaimNext(ctx, manager)
				if errors.Is(err, downloads.ErrNotFound) {
					return
				}
				if err != nil {
					t.Errorf("ClaimNext: %v", err)
					return
				}
				mu.Lock()
				claimed[id]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(claimed) != jobs {
		t.Fatalf("claimed %d distinct jobs, want %d", len(claimed), jobs)
	}
	for id, count := range claimed {
		if count != 1 {
			t.Fatalf("job %s was claimed %d times", id, count)
		}
	}
	var downloading int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE status = 'downloading'`).Scan(&downloading); err != nil || downloading != jobs {
		t.Fatalf("downloading rows = %d, %v; want %d", downloading, err, jobs)
	}
}

func insertJob(t *testing.T, ctx context.Context, pool *db.Pool, id, releaseID, status, files string) {
	t.Helper()
	if _, err := pool.Exec(ctx,
		`INSERT INTO downloads (id, release_id, title, nzb, status, files) VALUES (?1, ?2, ?3, ?4, ?5, ?6)`,
		id, releaseID, "Synthetic "+id, []byte(testNZB), status, files); err != nil {
		t.Fatalf("insert job %s: %v", id, err)
	}
}

func newNZBServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") != "get" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-nzb")
		fmt.Fprint(w, testNZB)
	}))
	t.Cleanup(server.Close)
	return server
}

func waitForStatus(t *testing.T, ctx context.Context, pool *db.Pool, id, status string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var current string
		if err := pool.QueryRow(ctx, `SELECT status FROM downloads WHERE id = ?1`, id).Scan(&current); err != nil {
			t.Fatalf("read job status: %v", err)
		}
		if current == status {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("job %s never reached status %q", id, status)
}

func encodeYEnc(name string, raw []byte) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "=ybegin line=128 size=%d name=%s\r\n", len(raw), name)
	col := 0
	for _, b := range raw {
		c := b + 42
		if c == 0 || c == '\r' || c == '\n' || c == '=' || (col == 0 && c == '.') {
			buf.WriteByte('=')
			buf.WriteByte(c + 64)
			col += 2
		} else {
			buf.WriteByte(c)
			col++
		}
		if col >= 128 {
			buf.WriteString("\r\n")
			col = 0
		}
	}
	if col > 0 {
		buf.WriteString("\r\n")
	}
	fmt.Fprintf(&buf, "=yend size=%d crc32=%08x\r\n", len(raw), crc32.ChecksumIEEE(raw))
	return buf.Bytes()
}

// A news server outage keeps the job queued with the reason and finishes it once the server answers again; it never fails the job.
func TestManagerWaitsOutANewsServerOutage(t *testing.T) {
	downloads.SetProviderRetry(t, 100*time.Millisecond)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	payload := bytes.Repeat([]byte("Constellarr"), 512)
	var up atomic.Bool
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if !up.Load() {
					return
				}
				r, w := bufio.NewReader(c), bufio.NewWriter(c)
				fmt.Fprint(w, "200 ready\r\n")
				_ = w.Flush()
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if id, ok := strings.CutPrefix(strings.TrimSpace(line), "BODY "); ok {
						fmt.Fprintf(w, "222 0 %s\r\n%s.\r\n", id, encodeYEnc("big.buck.bunny.mkv", payload))
					} else {
						fmt.Fprint(w, "500 unknown\r\n")
					}
					_ = w.Flush()
				}
			}(conn)
		}
	}()

	pool := testSchema(t)
	ctx := context.Background()
	directory := t.TempDir()
	manager, err := downloads.New(ctx, pool, downloads.Config{
		Directory: directory,
		Usenet: usenet.Config{Servers: []usenet.Server{{
			ID: "local", Name: "local", Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Connections: 1, Enabled: true,
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	insertJob(t, ctx, pool, "outage", "rel-outage", "queued", "[]")
	manager.Start(context.Background())

	waiting := func() (status, message string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT status, error FROM downloads WHERE id = 'outage'`).Scan(&status, &message); err != nil {
			t.Fatal(err)
		}
		if status == "failed" {
			t.Fatalf("the outage failed the job: %s", message)
		}
		return status, message
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if status, message := waiting(); status == "queued" && strings.Contains(message, "could not reach the provider") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the job never went back to the queue with the outage as its reason")
		}
		time.Sleep(25 * time.Millisecond)
	}
	up.Store(true)
	for time.Now().Before(deadline) {
		if status, _ := waiting(); status == "completed" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	job, err := manager.Get(ctx, "outage")
	if err != nil || job.Status != "completed" || job.Error != "" {
		t.Fatalf("job after the outage = %+v, %v; want it completed without an error", job, err)
	}
	got, err := os.ReadFile(filepath.Join(directory, "downloads", "outage", "output", "big.buck.bunny.mkv"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded file differs from the article (err=%v, len=%d)", err, len(got))
	}
}

// A transfer that stalls right after a burst of updates must still store the newest one, not the first of the burst.
func TestProgressSavesTheLastUpdateBeforeAStall(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	insertJob(t, ctx, pool, "stalled-job", "stalled-release", "downloading", "[]")
	downloads.ReportProgress(manager, "stalled-job",
		usenet.Progress{TotalSegments: 8, TotalBytes: 800},
		usenet.Progress{TotalSegments: 8, TotalBytes: 800, CompletedSegments: 3, DownloadedBytes: 300})
	deadline := time.Now().Add(3 * time.Second)
	for segments := 0; segments != 3; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("stored segments = %d after the stall, want the last reported 3", segments)
		}
		if err := pool.QueryRow(ctx, `SELECT segments_done FROM downloads WHERE id = 'stalled-job'`).Scan(&segments); err != nil {
			t.Fatal(err)
		}
	}
}

func TestManagerFetchesDeferredPAR2OnVerifyDamage(t *testing.T) {
	par2Bin, err := exec.LookPath("par2")
	if err != nil {
		t.Skip("par2 not installed")
	}
	srcDir := t.TempDir()
	original := bytes.Repeat([]byte("ConstellarrPAR2!"), 1024)
	if err := os.WriteFile(filepath.Join(srcDir, "movie.mkv"), original, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(par2Bin, "create", "-q", "-s1024", "-r50", "-n2", "movie.par2", "movie.mkv")
	cmd.Dir = srcDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("par2 create: %v (%s)", err, out)
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	var volNames []string
	for _, entry := range entries {
		if strings.Contains(strings.ToLower(entry.Name()), ".vol") {
			volNames = append(volNames, entry.Name())
		}
	}
	if len(volNames) < 2 {
		t.Fatalf("par2 create produced %d recovery volumes, want >= 2", len(volNames))
	}
	sort.Slice(volNames, func(a, b int) bool {
		ia, _ := os.Stat(filepath.Join(srcDir, volNames[a]))
		ib, _ := os.Stat(filepath.Join(srcDir, volNames[b]))
		return ia.Size() < ib.Size()
	})
	smallVolName, largeVolName := volNames[0], volNames[len(volNames)-1]

	// Corrupt five distinct 1024-byte slices so one 4-block recovery volume cannot repair alone and the deferred volume is required.
	corrupted := append([]byte(nil), original...)
	for i := range 5 {
		corrupted[i*1024] ^= 0xff
	}

	// stripFileDescPackets removes FileDesc packets so par2Set returns ErrPAR2Unreadable until a deferred volume arrives.
	stripFileDescPackets := func(raw []byte) []byte {
		var out bytes.Buffer
		for off := 0; off+64 <= len(raw); {
			if string(raw[off:off+8]) != "PAR2\x00PKT" {
				break
			}
			size := int(binary.LittleEndian.Uint64(raw[off+8 : off+16]))
			if size < 64 || off+size > len(raw) {
				break
			}
			if string(raw[off+48:off+64]) != "PAR 2.0\x00FileDesc" {
				out.Write(raw[off : off+size])
			}
			off += size
		}
		return out.Bytes()
	}

	cases := []struct {
		name            string
		includeIndex    bool
		stripSmallVolFD bool
	}{
		{name: "index=true", includeIndex: true},
		{name: "index=false", includeIndex: false},
		{name: "no_index_stripped_small_vol", includeIndex: false, stripSmallVolFD: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			articles := map[string][]byte{}
			var nzbBuf bytes.Buffer
			nzbBuf.WriteString(`<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">`)
			var largeVolID string
			for i, entry := range entries {
				name := entry.Name()
				if !tc.includeIndex && strings.EqualFold(name, "movie.par2") {
					continue
				}
				raw := corrupted
				if name != "movie.mkv" {
					raw, err = os.ReadFile(filepath.Join(srcDir, name))
					if err != nil {
						t.Fatal(err)
					}
					if tc.stripSmallVolFD && name == smallVolName {
						raw = stripFileDescPackets(raw)
					}
				}
				id := fmt.Sprintf("deferred-par2-%s-%d@example.com", tc.name, i+1)
				if name == largeVolName {
					largeVolID = id
				}
				articles[id] = encodeYEnc(name, raw)
				fmt.Fprintf(&nzbBuf, `<file poster="p" date="1" subject="[1/1] &quot;%s&quot; yEnc (1/1)"><groups><group>alt.test</group></groups><segments><segment bytes="%d" number="1">%s</segment></segments></file>`, name, len(articles[id]), id)
			}
			nzbBuf.WriteString(`</nzb>`)
			if largeVolID == "" {
				t.Fatal("missing deferred large recovery volume")
			}

			dir := t.TempDir()
			assembledInput := filepath.Join(dir, "downloads", "par2-deferred", "input", "movie.mkv")
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			var fetchMu sync.Mutex
			fetches := map[string]int{}
			fetchedAfterVerify := false
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					go func(c net.Conn) {
						defer c.Close()
						r, w := bufio.NewReader(c), bufio.NewWriter(c)
						_, _ = w.WriteString("200 ready\r\n")
						_ = w.Flush()
						for {
							line, err := r.ReadString('\n')
							if err != nil {
								return
							}
							cmd := strings.TrimSpace(line)
							switch {
							case strings.HasPrefix(strings.ToUpper(cmd), "BODY "):
								id := strings.Trim(strings.TrimSpace(cmd[5:]), "<>")
								fetchMu.Lock()
								fetches[id]++
								if id == largeVolID {
									if _, statErr := os.Stat(assembledInput); statErr == nil {
										fetchedAfterVerify = true
									}
								}
								fetchMu.Unlock()
								if body, ok := articles[id]; ok {
									fmt.Fprintf(w, "222 0 <%s>\r\n", id)
									_, _ = w.Write(body)
									_, _ = w.WriteString(".\r\n")
								} else {
									_, _ = w.WriteString("430 no such article\r\n")
								}
								_ = w.Flush()
							case strings.EqualFold(cmd, "QUIT"):
								_, _ = w.WriteString("221 bye\r\n")
								_ = w.Flush()
								return
							default:
								_, _ = w.WriteString("500 unknown\r\n")
								_ = w.Flush()
							}
						}
					}(conn)
				}
			}()

			pool := testSchema(t)
			ctx := context.Background()
			port := ln.Addr().(*net.TCPAddr).Port
			manager, err := downloads.New(ctx, pool, downloads.Config{
				Directory: dir,
				Usenet: usenet.Config{Servers: []usenet.Server{{
					ID: "local", Name: "local", Host: "127.0.0.1", Port: port, Connections: 1, Enabled: true,
				}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(manager.Close)
			if _, err := pool.Exec(ctx,
				`INSERT INTO downloads (id, release_id, title, nzb, status, files) VALUES ('par2-deferred', 'rel-par2', 'Corrupt Release', ?1, 'queued', '[]')`,
				nzbBuf.Bytes()); err != nil {
				t.Fatal(err)
			}
			manager.Start(context.Background())
			waitForStatus(t, ctx, pool, "par2-deferred", "completed")

			fetchMu.Lock()
			volFetches := fetches[largeVolID]
			afterVerify := fetchedAfterVerify
			fetchMu.Unlock()
			if volFetches != 1 {
				t.Fatalf("deferred PAR2 volume fetched %d times, want 1", volFetches)
			}
			if !afterVerify {
				t.Fatal("deferred PAR2 volume was fetched before Phase 1 assembled movie.mkv for verification")
			}
			repaired, err := os.ReadFile(filepath.Join(dir, "downloads", "par2-deferred", "output", "movie.mkv"))
			if err != nil || !bytes.Equal(repaired, original) {
				t.Fatalf("repaired movie.mkv mismatch (err=%v, len=%d)", err, len(repaired))
			}
		})
	}
}

func TestImportingShowsHowMuchIsCopied(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	if _, err := pool.Exec(ctx, `INSERT INTO downloads (id, release_id, title, nzb, status, files)
		VALUES ('copying', 'rel', 'Release', x'00', 'completed', '[{"name":"movie.mkv","size":400}]')`); err != nil {
		t.Fatal(err)
	}
	load := func() downloads.Job {
		t.Helper()
		job, err := manager.Get(ctx, "copying")
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	importCtx, done := manager.Importing(ctx, load())
	if job := load(); job.Step != "importing" || job.StepPercent != nil {
		t.Fatalf("import before copying = %q %v", job.Step, job.StepPercent)
	}
	library.Copied(importCtx, 100)
	if job := load(); job.StepPercent == nil || *job.StepPercent != 25 {
		t.Fatalf("import after a quarter = %v", job.StepPercent)
	}
	done()
	if job := load(); job.Step != "" {
		t.Fatalf("finished import still shows %q", job.Step)
	}
}
