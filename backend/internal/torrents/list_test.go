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
	exec(`INSERT INTO torrent_jobs (id, info_hash, status, added_at, completed_at) VALUES
		('hand', 'h0', 'paused', '2020-01-01 00:00:00.000000', NULL),
		('grabbed', 'h1', 'completed', '2020-01-02 00:00:00.000000', '2020-01-02 00:00:00.000000')`)
	exec(`INSERT INTO downloads (id, release_id, title, nzb, protocol) VALUES ('grabbed', 'r1', 'Movie', x'', 'torrent')`)
	exec(`INSERT INTO movies (id, data) VALUES ('m1', '{"metadata":{"title":"Movie","year":2001}}')`)
	exec(`INSERT INTO movie_acquisitions (job_id, movie_id, status) VALUES ('grabbed', 'm1', 'grabbed')`)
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
	if len(jobs) != 27 || jobs["done05"].ID == "" || jobs["done04"].ID != "" {
		t.Fatalf("listed %d jobs, want both unfinished ones and the 25 latest finished", len(jobs))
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

	exec(`UPDATE movie_acquisitions SET status = 'imported' WHERE job_id = 'grabbed'`)
	if _, ok := listed()["grabbed"]; ok {
		t.Fatal("an old imported torrent stayed outside the bounded history")
	}
	if _, err := service.List(ctx, 0); err == nil {
		t.Fatal("a zero limit was accepted")
	}
}
