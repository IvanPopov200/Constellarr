package movies_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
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
	var rss, searches atomic.Int32
	release := releaseFixture{title: "Wanted Film 2005 1080p BluRay x264-GRP", guid: "wanted-release", size: 8 << 30, imdb: "tt7070707"}
	indexer := indexerServer(t, map[string][]releaseFixture{"": {release}, "7070707": {release}})
	empty := indexerServer(t, map[string][]releaseFixture{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("t") == "search" && query.Get("q") == "" && query.Get("imdbid") == "" {
			rss.Add(1)
		}
		// The release drops out of the indexer between the search and the grab's re-check.
		if query.Get("imdbid") != "" && searches.Add(1) > 1 {
			empty.Config.Handler.ServeHTTP(w, r)
			return
		}
		indexer.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	env := newTestEnv(t, proxy.URL)
	automatic := true
	movie, err := env.service.Add(ctx, movies.AddInput{
		Metadata: metadata.Title{Title: "Wanted Film", Year: 2005, Type: "movie", Released: "2005-01-01", IMDbID: "tt7070707"}, Monitored: true, AutoDownload: &automatic, ProfileID: "hd", RootID: env.rootID,
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := env.service.SearchNow(ctx, movie.ID); err != nil && !errors.Is(err, movies.ErrInvalid) {
		t.Fatalf("SearchNow: %v", err)
	}
	if jobs, err := env.manager.List(ctx, "usenet", 50, ""); err != nil || len(jobs) != 0 || searches.Load() != 2 || rss.Load() != 0 {
		t.Fatalf("jobs = %+v, err %v, searches %d, RSS reads %d; want a search and re-check but no grab or RSS read for a vanished result", jobs, err, searches.Load(), rss.Load())
	}
	// The next scheduled pass still reads RSS and takes the release from the feed.
	if result, err := env.service.Sync(ctx, false); err != nil || rss.Load() == 0 || result.Queued != 1 {
		t.Fatalf("scheduled sync = %+v, err %v, RSS reads %d; want the feed release queued", result, err, rss.Load())
	}
}

func TestAutomaticMovieFallsBackAcrossMissingNZBAndFailedDownloads(t *testing.T) {
	ctx := context.Background()
	r1 := releaseFixture{title: "Fallback Film 2020 1080p Remux x264-ONE", guid: "rel-missing-nzb", size: 8 << 30, imdb: "tt8080808"}
	r2 := releaseFixture{title: "Fallback Film 2020 1080p BluRay x264-TWO", guid: "rel-fails-dl", size: 6 << 30, imdb: "tt8080808"}
	r3 := releaseFixture{title: "Fallback Film 2020 1080p WEB-DL x264-THREE", guid: "rel-good", size: 4 << 30, imdb: "tt8080808"}
	base := indexerServer(t, map[string][]releaseFixture{"": {r1, r2, r3}, "8080808": {r1, r2, r3}})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "get" && r.URL.Query().Get("id") == r1.guid {
			http.Error(w, "nzb not found", http.StatusNotFound)
			return
		}
		base.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)

	env := newTestEnv(t, proxy.URL)
	automatic := true
	movie, err := env.service.Add(ctx, movies.AddInput{
		Metadata: metadata.Title{Title: "Fallback Film", Year: 2020, Type: "movie", Released: "2020-01-01", IMDbID: "tt8080808"},
		Monitored: true, AutoDownload: &automatic, ProfileID: "hd", RootID: env.rootID,
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	// First sync hits 404 on r1's NZB, blocklists it, and immediately grabs r2 instead.
	if result, err := env.service.Sync(ctx, true); err != nil || result.Queued != 1 {
		t.Fatalf("first sync = %+v, %v; want r2 queued after r1 NZB 404", result, err)
	}
	jobs, err := env.manager.List(ctx, "usenet", 50, "")
	if err != nil || len(jobs) != 1 || jobs[0].ReleaseID != r2.guid {
		t.Fatalf("jobs after first sync = %+v, %v; want %s", jobs, err, r2.guid)
	}
	// Rejecting/failing r2 wakes automatic fallback to grab r3 on the next sync.
	if _, err := env.manager.Reject(ctx, jobs[0].ID); err != nil {
		t.Fatalf("Reject r2: %v", err)
	}
	// Even before Sync runs, Search already sees r2 as failed and allows selecting r3 manually.
	releases, err := env.service.Search(ctx, movie.ID)
	if err != nil {
		t.Fatalf("Search after reject: %v", err)
	}
	allowedR3 := false
	for _, rel := range releases {
		if rel.ID == r3.guid && rel.Decision.Allowed {
			allowedR3 = true
		}
	}
	if !allowedR3 {
		t.Fatalf("r3 was not immediately selectable after r2 failed: %+v", releases)
	}
	if result, err := env.service.Sync(ctx, false); err != nil || result.Queued != 1 {
		t.Fatalf("fallback sync = %+v, %v; want r3 queued automatically", result, err)
	}
	jobs, err = env.manager.List(ctx, "usenet", 50, "")
	if err != nil || len(jobs) != 2 || jobs[0].ReleaseID != r3.guid {
		t.Fatalf("jobs after fallback sync = %+v, %v; want %s queued", jobs, err, r3.guid)
	}

	// Grabbing a manual replacement right after a failure (before SyncDownloads) must survive the next SyncDownloads.
	r4 := releaseFixture{title: "Manual Replace 2020 1080p BluRay x264-A", guid: "rel-manual-a", size: 6 << 30, imdb: "tt8080809"}
	r5 := releaseFixture{title: "Manual Replace 2020 1080p WEB-DL x264-B", guid: "rel-manual-b", size: 4 << 30, imdb: "tt8080809"}
	manualIndexer := indexerServer(t, map[string][]releaseFixture{"": {r4, r5}, "8080809": {r4, r5}})
	manualEnv := newTestEnv(t, manualIndexer.URL)
	manual := false
	manualMovie, err := manualEnv.service.Add(ctx, movies.AddInput{
		Metadata: metadata.Title{Title: "Manual Replace", Year: 2020, Type: "movie", Released: "2020-01-01", IMDbID: "tt8080809"},
		Monitored: true, AutoDownload: &manual, ProfileID: "hd", RootID: manualEnv.rootID,
	})
	if err != nil {
		t.Fatalf("Add manual movie: %v", err)
	}
	firstJob, err := manualEnv.service.Grab(ctx, manualMovie.ID, r4.guid, false)
	if err != nil {
		t.Fatalf("Grab r4: %v", err)
	}
	if _, err := manualEnv.manager.Reject(ctx, firstJob.ID); err != nil {
		t.Fatalf("Reject r4: %v", err)
	}
	replacementJob, err := manualEnv.service.Grab(ctx, manualMovie.ID, r5.guid, false)
	if err != nil {
		t.Fatalf("Grab replacement r5 before sync: %v", err)
	}
	if _, err := manualEnv.service.SyncDownloads(ctx); err != nil {
		t.Fatalf("SyncDownloads after immediate replacement: %v", err)
	}
	if got := statusOf(t, manualEnv, manualMovie.ID); got.Status != "downloading" || got.JobID != replacementJob.ID {
		t.Fatalf("movie after SyncDownloads = status %q job %q, want downloading %q", got.Status, got.JobID, replacementJob.ID)
	}
	if blocked, err := manualEnv.service.Store.Blocked(ctx, manualMovie.ID, r4.guid); err != nil || !blocked {
		t.Fatalf("rejected release r4 blocked = %v, %v; want true", blocked, err)
	}

	// HTTP 429 rate limits must not blocklist any release.
	rl1 := releaseFixture{title: "Rate Film 2020 1080p BluRay x264-ONE", guid: "rel-rl-1", size: 6 << 30, imdb: "tt8080810"}
	rl2 := releaseFixture{title: "Rate Film 2020 1080p WEB-DL x264-TWO", guid: "rel-rl-2", size: 4 << 30, imdb: "tt8080810"}
	rlBase := indexerServer(t, map[string][]releaseFixture{"": {rl1, rl2}, "8080810": {rl1, rl2}})
	rlProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "get" {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		rlBase.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(rlProxy.Close)
	rlEnv := newTestEnv(t, rlProxy.URL)
	rlMovie, err := rlEnv.service.Add(ctx, movies.AddInput{
		Metadata: metadata.Title{Title: "Rate Film", Year: 2020, Type: "movie", Released: "2020-01-01", IMDbID: "tt8080810"},
		Monitored: true, AutoDownload: &automatic, ProfileID: "hd", RootID: rlEnv.rootID,
	})
	if err != nil {
		t.Fatalf("Add rate-limited movie: %v", err)
	}
	if _, err := rlEnv.service.AutoSearch(ctx, rlMovie.ID); err == nil {
		t.Fatal("AutoSearch on 429 unexpectedly succeeded")
	}
	for _, guid := range []string{rl1.guid, rl2.guid} {
		if blocked, err := rlEnv.service.Store.Blocked(ctx, rlMovie.ID, guid); err != nil || blocked {
			t.Fatalf("rate-limited release %s blocked = %v, %v; want false", guid, blocked, err)
		}
	}

	// HTTP 200 HTML maintenance pages on NZB fetch must not blocklist any release.
	maintProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "get" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><body>Maintenance in progress</body></html>`))
			return
		}
		rlBase.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(maintProxy.Close)
	maintEnv := newTestEnv(t, maintProxy.URL)
	maintMovie, err := maintEnv.service.Add(ctx, movies.AddInput{
		Metadata: metadata.Title{Title: "Rate Film", Year: 2020, Type: "movie", Released: "2020-01-01", IMDbID: "tt8080810"},
		Monitored: true, AutoDownload: &automatic, ProfileID: "hd", RootID: maintEnv.rootID,
	})
	if err != nil {
		t.Fatalf("Add maintenance movie: %v", err)
	}
	if _, err := maintEnv.service.AutoSearch(ctx, maintMovie.ID); err == nil {
		t.Fatal("AutoSearch on HTML maintenance page unexpectedly succeeded")
	}
	for _, guid := range []string{rl1.guid, rl2.guid} {
		if blocked, err := maintEnv.service.Store.Blocked(ctx, maintMovie.ID, guid); err != nil || blocked {
			t.Fatalf("maintenance-failed release %s blocked = %v, %v; want false", guid, blocked, err)
		}
	}

	// Provider auth failures must neither blocklist the release nor burn candidates during Sync even with RetryFailed enabled.
	authEnv := newTestEnv(t, rlBase.URL)
	cfg, err := authEnv.service.Store.Config(ctx)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	cfg.RetryFailed = true
	if _, err := authEnv.service.Store.SaveConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	authMovie, err := authEnv.service.Add(ctx, movies.AddInput{
		Metadata: metadata.Title{Title: "Rate Film", Year: 2020, Type: "movie", Released: "2020-01-01", IMDbID: "tt8080810"},
		Monitored: true, AutoDownload: &automatic, ProfileID: "hd", RootID: authEnv.rootID,
	})
	if err != nil {
		t.Fatalf("Add auth-failed movie: %v", err)
	}
	authJob, err := authEnv.service.Grab(ctx, authMovie.ID, rl1.guid, false)
	if err != nil {
		t.Fatalf("Grab rl1: %v", err)
	}
	if _, err := authEnv.pool.Exec(ctx, `UPDATE downloads SET status = 'failed', error = 'usenet: news.example: authentication failed (check the username and password)' WHERE id = ?1`, authJob.ID); err != nil {
		t.Fatalf("mark download auth-failed: %v", err)
	}
	syncRes, err := authEnv.service.Sync(ctx, false)
	if err != nil {
		t.Fatalf("Sync after auth failure: %v", err)
	}
	if syncRes.Queued != 0 {
		t.Fatalf("Sync queued %d replacements after provider auth failure, want 0", syncRes.Queued)
	}
	if blocked, err := authEnv.service.Store.Blocked(ctx, authMovie.ID, rl1.guid); err != nil || blocked {
		t.Fatalf("auth-failed release rl1 blocked = %v, %v; want false", blocked, err)
	}
}
