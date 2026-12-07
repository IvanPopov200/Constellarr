package torrents

import (
	"context"
	"fmt"
	"testing"
)

// TestListKeepsUnfinishedJobsWithLinks lists old unfinished torrents beside a bounded history, each with its library item.
func TestListKeepsUnfinishedJobsWithLinks(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Every old job below is older than the 25 newest finished ones, so it is listed only while unfinished.
	old := "2020-01-01 00:00:00.000000"
	exec(`INSERT INTO torrent_jobs (id, info_hash, status, added_at, updated_at, completed_at) VALUES
		('hand', 'h0', 'paused', ?1, ?1, NULL), ('grabbed', 'h1', 'completed', ?1, ?1, ?1), ('abandoned', 'h2', 'completed', ?1, ?1, ?1),
		('extracting', 'h3', 'completed', ?1, ?1, ?1), ('broken', 'h4', 'failed', ?1, ?1, NULL),
		('unreplaced', 'h5', 'failed', ?1, ?1, NULL), ('replaced', 'h6', 'failed', ?1, ?1, NULL)`, old)
	exec(`INSERT INTO torrent_processing (job_id, state) VALUES ('extracting', 'running')`)
	exec(`INSERT INTO movies (id, data) VALUES ('m1', '{"metadata":{"title":"Movie","year":2001}}'), ('m2', '{}'), ('m3', '{}'), ('m4', '{}')`)
	exec(`INSERT INTO downloads (id, release_id, title, nzb, protocol, created_at) VALUES
		('grabbed', 'r1', 'Movie', x'', 'torrent', ?1), ('abandoned', 'r2', 'Other', x'', 'torrent', ?1),
		('unreplaced', 'r3', 'Lost', x'', 'torrent', ?1), ('replaced', 'r4', 'Old', x'', 'torrent', ?1),
		('newer', 'r5', 'New', x'', 'usenet', '2021-01-01 00:00:00.000000')`, old)
	exec(`INSERT INTO movie_acquisitions (job_id, movie_id, status) VALUES
		('grabbed', 'm1', 'grabbed'), ('abandoned', 'm2', 'failed'), ('unreplaced', 'm3', 'failed'),
		('replaced', 'm4', 'failed'), ('newer', 'm4', 'queued')`)
	for i := range 30 {
		at := fmt.Sprintf("2021-01-01 00:00:%02d.000000", i)
		exec(`INSERT INTO torrent_jobs (id, info_hash, status, added_at, completed_at) VALUES (?1, ?1, 'completed', ?2, ?2)`,
			fmt.Sprintf("done%02d", i), at)
	}

	listed := func() map[string]Job {
		t.Helper()
		jobs, err := service.List(ctx, 25)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]Job{}
		for _, job := range jobs {
			byID[job.ID] = job
		}
		return byID
	}
	jobs := listed()
	for _, id := range []string{"hand", "grabbed", "extracting", "broken", "unreplaced", "done05", "done29"} {
		if _, ok := jobs[id]; !ok {
			t.Errorf("%s is missing from the list", id)
		}
	}
	for _, id := range []string{"abandoned", "replaced", "done04"} {
		if _, ok := jobs[id]; ok {
			t.Errorf("%s stayed in the list", id)
		}
	}
	if len(jobs) != 30 {
		t.Fatalf("listed %d jobs, want the five unfinished ones and the 25 latest finished", len(jobs))
	}
	if jobs["hand"].Link != nil {
		t.Fatalf("a torrent added by hand has a link: %+v", jobs["hand"].Link)
	}
	if link := jobs["grabbed"].Link; link == nil || link.MediaType != "movie" || link.LibraryID != "m1" ||
		link.Title != "Movie" || link.Year != 2001 || link.Import != "pending" {
		t.Fatalf("grabbed torrent link = %+v", link)
	}
	detail, err := service.Get(ctx, "grabbed")
	if err != nil || detail.Job.Link == nil || detail.Job.Link.LibraryID != "m1" {
		t.Fatalf("detail link = %+v, %v", detail.Job.Link, err)
	}
	if detail, err := service.Get(ctx, "abandoned"); err != nil || detail.Job.Link == nil || detail.Job.Link.Import != "failed" {
		t.Fatalf("a failed acquisition's link = %+v, %v, want import failed", detail.Job.Link, err)
	}
	if _, err := service.Get(ctx, "missing"); err != ErrNotFound {
		t.Fatalf("missing torrent = %v, want not found", err)
	}

	exec(`UPDATE movie_acquisitions SET status = 'imported' WHERE job_id = 'grabbed'`)
	exec(`UPDATE torrent_processing SET state = 'completed' WHERE job_id = 'extracting'`)
	jobs = listed()
	if _, ok := jobs["grabbed"]; ok {
		t.Fatal("an old imported torrent stayed outside the bounded history")
	}
	if _, ok := jobs["extracting"]; ok {
		t.Fatal("an old extracted torrent stayed outside the bounded history")
	}
	if _, err := service.List(ctx, 0); err == nil {
		t.Fatal("a zero limit was accepted")
	}
}
