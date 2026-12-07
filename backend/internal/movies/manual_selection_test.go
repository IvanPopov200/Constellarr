package movies_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

func TestManualMovieDoesNotAuthorizeAutomaticDownload(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	indexer := indexerServer(t, map[string][]releaseFixture{
		"": {{title: "Manual Film 2005 1080p BluRay", guid: "manual-release", size: 2 << 30}, {title: "Waiting Film 2005 1080p BluRay", guid: "waiting-release", size: 2 << 30}},
	})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		indexer.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	env := newTestEnv(t, proxy.URL)
	movie := env.manualMovie(t, "Manual Film", 2005, false)
	// Monitoring alone lists a title in Wanted; only Download automatically lets automation grab it.
	manual := false
	waiting, err := env.service.Add(ctx, movies.AddInput{
		Metadata: archiveTestTitle("Waiting Film", 2005), Monitored: true, AutoDownload: &manual, ProfileID: "hd", RootID: env.rootID,
	})
	if err != nil || waiting.Status != "wanted" || waiting.AutoDownload {
		t.Fatalf("monitored manual movie = %+v, %v", waiting, err)
	}
	for _, force := range []bool{false, true} {
		result, err := env.service.Sync(ctx, force)
		if err != nil || result.Searched != 0 || result.Queued != 0 {
			t.Fatalf("automatic sync of a manual movie = %+v, %v", result, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("adding a manual movie made %d indexer requests", calls.Load())
	}
	releases, err := env.service.Search(ctx, movie.ID)
	if err != nil || len(releases) != 2 {
		t.Fatalf("manual release search = %+v, %v", releases, err)
	}
	jobs, err := env.manager.List(ctx, "usenet", 50, "")
	if err != nil || len(jobs) != 0 {
		t.Fatalf("searching releases queued a download: %+v, %v", jobs, err)
	}
	job, err := env.service.Grab(ctx, movie.ID, releases[0].ID, false)
	if err != nil || job.Status != "queued" {
		t.Fatalf("explicit release selection = %+v, %v", job, err)
	}
}

func TestUpdatesKeepDownloadAutomaticallyUnlessTheyChangeIt(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, "")
	movie := env.manualMovie(t, "Kept Film", 2005, true)
	update := func(body string) movies.Movie {
		var input movies.UpdateInput
		if err := json.Unmarshal([]byte(body), &input); err != nil {
			t.Fatal(err)
		}
		updated, err := env.service.Update(ctx, movie.ID, input)
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	// Clients that predate Download automatically send the whole movie without it.
	if !update(`{"monitored":true,"tags":["kept"]}`).AutoDownload {
		t.Fatal("an update without autoDownload turned automatic downloads off")
	}
	if update(`{"monitored":true,"autoDownload":false}`).AutoDownload {
		t.Fatal("an update could not turn automatic downloads off")
	}
	on := true
	if list, err := env.service.Bulk(ctx, movies.BulkInput{IDs: []string{movie.ID}, AutoDownload: &on}); err != nil || len(list) != 1 || !list[0].AutoDownload {
		t.Fatalf("bulk turning automatic downloads on = %+v, %v", list, err)
	}
}

func TestPausedAndCancelledMovieDownloadsStayStopped(t *testing.T) {
	ctx := context.Background()
	indexer := indexerServer(t, map[string][]releaseFixture{
		"": {{title: "Controlled Film 2005 1080p BluRay", guid: "controlled-release", size: 2 << 30}},
	})
	env := newTestEnv(t, indexer.URL)
	movie := env.manualMovie(t, "Controlled Film", 2005, true)
	job, err := env.service.Grab(ctx, movie.ID, "controlled-release", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.manager.Pause(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if movie := statusOf(t, env, movie.ID); movie.Status != "paused" || movie.JobID != job.ID {
		t.Fatalf("movie after pause = %q with job %q", movie.Status, movie.JobID)
	}
	result, err := env.service.Sync(ctx, true)
	if err != nil || result.Searched != 0 || result.Queued != 0 {
		t.Fatalf("automation restarted a paused download: %+v, %v", result, err)
	}
	if _, err := env.manager.Resume(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if movie := statusOf(t, env, movie.ID); movie.Status != "downloading" {
		t.Fatalf("movie after resume = %q", movie.Status)
	}
	if _, err := env.manager.Cancel(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if movie := statusOf(t, env, movie.ID); movie.Status != "cancelled" {
		t.Fatalf("movie after cancellation = %q", movie.Status)
	}
	result, err = env.service.Sync(ctx, true)
	if err != nil || result.Searched != 0 || result.Queued != 0 {
		t.Fatalf("automation restarted a cancelled download: %+v, %v", result, err)
	}
	releases, err := env.service.Search(ctx, movie.ID)
	if err != nil || len(releases) != 1 || !releases[0].Decision.Allowed {
		t.Fatalf("cancelled release cannot be selected again: %+v, %v", releases, err)
	}
	retried, err := env.service.Grab(ctx, movie.ID, releases[0].ID, false)
	if err != nil || retried.ID != job.ID || retried.Status != "queued" {
		t.Fatalf("explicitly retrying a cancelled release = %+v, %v", retried, err)
	}
	// A failed download retried from the movie sheet is pending again, not still failed.
	if _, err := env.pool.Exec(ctx, `UPDATE downloads SET status = 'failed', error = 'broken' WHERE id = ?1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.SyncDownloads(ctx); err != nil {
		t.Fatal(err)
	}
	if movie := statusOf(t, env, movie.ID); movie.Status != "failed" || movie.JobID != job.ID {
		t.Fatalf("movie after a failed download = %q with job %q", movie.Status, movie.JobID)
	}
	if _, err := env.manager.Retry(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if movie := statusOf(t, env, movie.ID); movie.Status != "downloading" {
		t.Fatalf("movie after retrying its download = %q, want downloading", movie.Status)
	}
}

func TestSearchNowLeavesTheScheduledRSSPollForTheNextPass(t *testing.T) {
	ctx := context.Background()
	var rss atomic.Int32
	indexer := indexerServer(t, map[string][]releaseFixture{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if query := r.URL.Query(); query.Get("t") == "search" && query.Get("q") == "" && query.Get("imdbid") == "" {
			rss.Add(1)
		}
		indexer.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	env := newTestEnv(t, proxy.URL)
	automatic := true
	movie, err := env.service.Add(ctx, movies.AddInput{
		Metadata: archiveTestTitle("Wanted Film", 2005), Monitored: true, AutoDownload: &automatic, ProfileID: "hd", RootID: env.rootID,
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := env.service.SearchNow(ctx, movie.ID); err != nil {
		t.Fatalf("SearchNow: %v", err)
	}
	if rss.Load() != 0 {
		t.Fatalf("SearchNow read RSS %d times; want none", rss.Load())
	}
	if _, err := env.service.Sync(ctx, false); err != nil || rss.Load() != 1 {
		t.Fatalf("scheduled sync read RSS %d times, err %v; want once", rss.Load(), err)
	}
}
