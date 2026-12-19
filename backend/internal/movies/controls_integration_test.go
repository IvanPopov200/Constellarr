package movies_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

// A newer import outranks an older cancelled acquisition instead of leaving the movie cancelled.
func TestCancelledMovieAcquisitionLosesToNewerImport(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, "")
	movie := env.manualMovie(t, "Newer Import Film", 2018, true)
	if _, err := env.pool.Exec(ctx,
		`INSERT INTO downloads (id, release_id, title, nzb, status) VALUES ('job-old', 'rel-old', 'Newer Import Film 2018 720p WEB-DL', X'00', 'cancelled')`); err != nil {
		t.Fatalf("insert cancelled download: %v", err)
	}
	if _, err := env.pool.Exec(ctx,
		`INSERT INTO movie_acquisitions (movie_id, job_id, release, status, updated_at)
		 VALUES (?1, 'job-old', '{}', 'queued', ?2)`, movie.ID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("insert cancelled acquisition: %v", err)
	}
	if got := statusOf(t, env, movie.ID); got.Status != "cancelled" {
		t.Fatalf("movie before import = %q, want cancelled", got.Status)
	}

	source := env.outputFile(t, "job-new", "Newer.Import.Film.2018.1080p.BluRay.x264-GRP.mkv", "film-bytes")
	env.completedJob(t, "job-new", "rel-new", "Newer Import Film 2018 1080p BluRay", []downloads.OutputFile{source})
	if err := env.service.Store.SaveAcquisition(ctx, movies.Acquisition{
		MovieID: movie.ID, JobID: "job-new", ReleaseID: "rel-new", Title: "Newer Import Film 2018 1080p BluRay", Status: "queued",
	}); err != nil {
		t.Fatalf("SaveAcquisition: %v", err)
	}
	if imported, err := env.service.SyncDownloads(ctx); err != nil || imported != 1 {
		t.Fatalf("SyncDownloads = %d, %v, want the newer release imported", imported, err)
	}

	saved := statusOf(t, env, movie.ID)
	if saved.Status == "cancelled" || len(saved.Files) == 0 {
		t.Fatalf("movie after newer import = %q with %d files, want the import to win", saved.Status, len(saved.Files))
	}
	if acquisition := acquisitionOf(t, env, "job-new"); acquisition.Status != "imported" {
		t.Fatalf("newer acquisition = %+v, want imported", acquisition)
	}
	if acquisition := acquisitionOf(t, env, "job-old"); acquisition.Status != "cancelled" {
		t.Fatalf("cancelled acquisition = %+v, want its state preserved", acquisition)
	}
}

// A paused download blocks other releases for the movie until it is resumed or cancelled.
func TestPausedMovieDownloadBlocksOtherReleases(t *testing.T) {
	ctx := context.Background()
	indexer := indexerServer(t, map[string][]releaseFixture{
		"": {
			{title: "Blocked Film 2005 1080p BluRay x264-GRP", guid: "blocked-release-a", size: 2 << 30},
			{title: "Blocked Film 2005 1080p BluRay x265-OTH", guid: "blocked-release-b", size: 2 << 30},
		},
	})
	env := newTestEnv(t, indexer.URL)
	movie := env.manualMovie(t, "Blocked Film", 2005, true)
	job, err := env.service.Grab(ctx, movie.ID, "blocked-release-a", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.manager.Pause(ctx, job.ID); err != nil {
		t.Fatal(err)
	}

	releases, err := env.service.Search(ctx, movie.ID)
	if err != nil || len(releases) != 2 {
		t.Fatalf("search while paused = %+v, %v", releases, err)
	}
	for _, release := range releases {
		if release.Decision.Allowed {
			t.Fatalf("paused download left %s selectable: %+v", release.ID, release.Decision)
		}
	}
	if _, err := env.service.Grab(ctx, movie.ID, "blocked-release-b", false); !errors.Is(err, movies.ErrConflict) ||
		!strings.Contains(err.Error(), "another release for this movie is already being processed") {
		t.Fatalf("grabbing another release while paused = %v, want a paused conflict", err)
	}
	if _, err := env.service.Grab(ctx, movie.ID, "blocked-release-a", false); !errors.Is(err, movies.ErrConflict) ||
		!strings.Contains(err.Error(), "this release is already being processed") {
		t.Fatalf("grabbing the paused release = %v, want a paused conflict", err)
	}
}

// A running transfer reports its percentage so the movie can read "Downloading 42%"; a queued one has none yet.
func TestDownloadingMovieReportsProgress(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, "")
	for _, job := range []struct {
		status string
		want   string
	}{{"downloading", "42"}, {"queued", "none"}} {
		movie := env.manualMovie(t, "Progress Film "+job.status, 2019, true)
		if _, err := env.pool.Exec(ctx,
			`INSERT INTO downloads (id, release_id, title, nzb, status, bytes_done, bytes_total) VALUES (?1, ?1, 'Progress Film 2019 1080p WEB-DL', X'00', ?2, 42, 100)`, "job-"+job.status, job.status); err != nil {
			t.Fatalf("insert %s download: %v", job.status, err)
		}
		if err := env.service.Store.SaveAcquisition(ctx, movies.Acquisition{MovieID: movie.ID, JobID: "job-" + job.status, ReleaseID: "job-" + job.status, Status: "queued"}); err != nil {
			t.Fatalf("SaveAcquisition: %v", err)
		}
		got := statusOf(t, env, movie.ID)
		progress := "none"
		if got.Progress != nil {
			progress = strconv.Itoa(*got.Progress)
		}
		if got.Status != "downloading" || progress != job.want {
			t.Fatalf("%s job: movie = %q with progress %s, want downloading with %s", job.status, got.Status, progress, job.want)
		}
	}
}

// A failed grab whose download is retried reads pending again, so a completed download shows failed only when the library gave up.
func TestRetriedFailedGrabReadsPendingUntilImported(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, "")
	movie := env.manualMovie(t, "Retried Film", 2019, true)
	source := env.outputFile(t, "job-retry", "Retried.Film.2019.1080p.WEB-DL.x264-GRP.mkv", "film-bytes")
	env.completedJob(t, "job-retry", "rel-retry", "Retried Film 2019 1080p WEB-DL", []downloads.OutputFile{source})
	setStatus := func(status string) {
		t.Helper()
		if _, err := env.pool.Exec(ctx, `UPDATE downloads SET status = ?1, finished_at = `+db.Now+` WHERE id = 'job-retry'`, status); err != nil {
			t.Fatal(err)
		}
	}
	importState := func() string {
		t.Helper()
		jobs, err := env.manager.List(ctx, "usenet", 50, "")
		if err != nil || len(jobs) != 1 || jobs[0].Link == nil {
			t.Fatalf("List = %+v, %v", jobs, err)
		}
		return jobs[0].Link.Import
	}
	sync := func() {
		t.Helper()
		if _, err := env.service.SyncDownloads(ctx); err != nil {
			t.Fatalf("SyncDownloads: %v", err)
		}
	}
	setStatus("failed")
	if err := env.service.Store.SaveAcquisition(ctx, movies.Acquisition{
		MovieID: movie.ID, JobID: "job-retry", ReleaseID: "rel-retry", Title: "Retried Film 2019 1080p WEB-DL", Status: "queued",
	}); err != nil {
		t.Fatalf("SaveAcquisition: %v", err)
	}
	sync()
	if got := importState(); got != "failed" {
		t.Fatalf("failed download import = %q, want failed", got)
	}

	if _, err := env.manager.Retry(ctx, "job-retry"); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	sync()
	setStatus("completed")
	if got := importState(); got != "pending" {
		t.Fatalf("retried download import before the library took it = %q, want pending", got)
	}
	sync()
	if got := importState(); got != "imported" {
		t.Fatalf("retried download import = %q, want imported", got)
	}
}

func TestRemovingAMovieCancelsItsUnfinishedDownload(t *testing.T) {
	ctx := context.Background()
	indexer := indexerServer(t, map[string][]releaseFixture{
		"": {{title: "Removed Film 2005 1080p BluRay", guid: "removed-release", size: 2 << 30}},
	})
	env := newTestEnv(t, indexer.URL)
	movie := env.manualMovie(t, "Removed Film", 2005, true)
	job, err := env.service.Grab(ctx, movie.ID, "removed-release", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.service.Remove(ctx, movie.ID, false); err != nil {
		t.Fatal(err)
	}
	if stopped, err := env.manager.Get(ctx, job.ID); err != nil || stopped.Status != "cancelled" {
		t.Fatalf("download after its movie was removed = %q, %v; want cancelled", stopped.Status, err)
	}
}
