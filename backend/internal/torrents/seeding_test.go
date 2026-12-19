package torrents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

func TestSeedRulesProtectPrivateTorrentsAcrossPausesAndRestarts(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	directory := t.TempDir()
	service, err := New(ctx, pool, Options{Directory: directory, Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := service.CreateSource(ctx, SourceInput{Name: "Tracker", URL: "http://127.0.0.1:9/api", Enabled: true,
		SeedRatioLimit: new(0.0), SeedTimeLimitMinutes: new(1)})
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string, private bool, sourceID string, uploaded, seeded int64) Job {
		files := map[string]string{name: name + " bytes"}
		torrentBytes, pieces, hash := processingTorrent(t, files)
		job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: sourceFile, Private: private, SourceID: sourceID})
		if err != nil {
			t.Fatal(err)
		}
		verifiedPayload(t, service, job.ID, hash, pieces, files)
		// Upload and seed time from an earlier session must count toward the rule.
		if _, err := pool.Exec(ctx, `UPDATE torrent_jobs SET uploaded = ?2, seeding_seconds = ?3 WHERE id = ?1`,
			job.ID, uploaded, seeded); err != nil {
			t.Fatal(err)
		}
		return job
	}
	public := add("public.mkv", false, "", 1000, 0)
	private := add("private.mkv", true, "", 1000, 0)
	fromTracker := add("tracker.mkv", true, tracker.ID, 0, 58)

	service.Start(ctx)
	t.Cleanup(service.Close)
	waitUntil(t, 15*time.Second, "the public torrent to reach its stored ratio", func() bool {
		return loadJob(t, service, public.ID).Status == statusCompleted
	})
	waitUntil(t, 15*time.Second, "the tracker torrent to reach the source's seed time", func() bool {
		return loadJob(t, service, fromTracker.ID).Status == statusCompleted
	})
	if job := loadJob(t, service, fromTracker.ID); job.SeedRatioFrom != "source" || job.SeedTimeFrom != "source" || job.SeedRule != seedBoth || job.SeedingElapsed < 60 {
		t.Fatalf("the source override must decide the tracker torrent: %+v", job)
	}
	seeding := loadJob(t, service, private.ID)
	if seeding.Status != statusSeeding || seeding.SeedRule != seedBoth || seeding.Ratio < 1 ||
		seeding.SeedTimeLimitMinutes != defaultPrivateSeedMinutes || seeding.SeedTimeFrom != "default" {
		t.Fatalf("a private torrent past its ratio must keep seeding until the seed time: %+v", seeding)
	}

	if _, err := service.Pause(ctx, private.ID); err != nil {
		t.Fatal(err)
	}
	paused := loadJob(t, service, private.ID).SeedingElapsed
	time.Sleep(1500 * time.Millisecond)
	if elapsed := loadJob(t, service, private.ID).SeedingElapsed; elapsed != paused {
		t.Fatalf("paused time counted as seeding: %d then %d", paused, elapsed)
	}
	if _, err := service.Resume(ctx, private.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "the private torrent to seed for two more seconds", func() bool {
		job := loadJob(t, service, private.ID)
		return job.Status == statusSeeding && job.SeedingElapsed >= paused+2
	})

	service.Close()
	var uploaded, seconds int64
	if err := pool.QueryRow(ctx, `SELECT uploaded, seeding_seconds FROM torrent_jobs WHERE id = ?1`, private.ID).
		Scan(&uploaded, &seconds); err != nil {
		t.Fatal(err)
	}
	if uploaded != 1000 || seconds < paused+2 {
		t.Fatalf("a restart must keep the upload and seed time, got %d bytes and %d s", uploaded, seconds)
	}
	restarted, err := New(ctx, pool, Options{Directory: directory, Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	restarted.Start(ctx)
	t.Cleanup(restarted.Close)
	waitUntil(t, 15*time.Second, "the private torrent to resume seeding where it stopped", func() bool {
		job := loadJob(t, restarted, private.ID)
		return restarted.run(private.ID) != nil && job.Status == statusSeeding && job.SeedingElapsed >= seconds
	})

	// The torrent's own limits win; zero for both is an explicit choice to stop.
	stopped, err := restarted.UpdateLimits(ctx, private.ID, new(0.0), new(0))
	if err != nil || stopped.SeedRatioFrom != "torrent" || stopped.SeedTimeFrom != "torrent" {
		t.Fatalf("own limits = %+v, %v", stopped, err)
	}
	waitUntil(t, 10*time.Second, "explicit limits to stop seeding", func() bool {
		return loadJob(t, restarted, private.ID).Status == statusCompleted
	})
	inherited, err := restarted.UpdateLimits(ctx, private.ID, nil, nil)
	if err != nil || inherited.SeedRatioFrom != "default" || inherited.SeedTimeLimitMinutes != defaultPrivateSeedMinutes {
		t.Fatalf("clearing the limits must follow the defaults again: %+v, %v", inherited, err)
	}
}

// TestPauseWaitsForTheEngineStep keeps an in-flight step from restarting seeding or failing a pause.
func TestPauseWaitsForTheEngineStep(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"private.mkv": "private bytes"}
	torrentBytes, pieces, hash := processingTorrent(t, files)
	job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: sourceFile, Private: true})
	if err != nil {
		t.Fatal(err)
	}
	verifiedPayload(t, service, job.ID, hash, pieces, files)
	service.Start(ctx)
	t.Cleanup(service.Close)
	waitUntil(t, 10*time.Second, "the private torrent to seed", func() bool {
		return loadJob(t, service, job.ID).Status == statusSeeding
	})

	// Hold the step as advance does after reading the run unpaused, then let the pause race the rest of it.
	run := service.run(job.ID)
	run.step.Lock()
	paused := make(chan error, 1)
	go func() {
		_, err := service.Pause(ctx, job.ID)
		paused <- err
	}()
	select {
	case err := <-paused:
		paused <- err
	case <-time.After(200 * time.Millisecond):
	}
	err = service.finishDownload(ctx, run, time.Now(), run.uploaded(run.tor.Stats()))
	run.step.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-paused; err != nil {
		t.Fatal(err)
	}
	run.mu.Lock()
	seedingAt := run.seedingAt
	run.mu.Unlock()
	if current := loadJob(t, service, job.ID); current.Status != statusPaused || !seedingAt.IsZero() {
		t.Fatalf("the engine step restarted seeding after a pause: %s, seeding since %v", current.Status, seedingAt)
	}

	// A pause waiting on a step that drops the run for a hold still pauses the stored job.
	if _, err := service.Resume(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	run = service.run(job.ID)
	run.step.Lock()
	go func() {
		_, err := service.Pause(ctx, job.ID)
		paused <- err
	}()
	time.Sleep(200 * time.Millisecond)
	service.holdRun(run)
	run.step.Unlock()
	if err := <-paused; err != nil {
		t.Fatalf("a pause racing a hold = %v", err)
	}
	if current := loadJob(t, service, job.ID); current.Status != statusPaused {
		t.Fatalf("a pause racing a hold left the job %s", current.Status)
	}
}

func TestSeedingNeverHoldsDownloadSlots(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	directory := t.TempDir()
	service, err := New(ctx, pool, Options{Directory: directory, Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateSettings(ctx, SettingsUpdate{MaxActiveJobs: 1, SeedRatioLimit: 1}); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"private.mkv": "private bytes"}
	torrentBytes, pieces, hash := processingTorrent(t, files)
	private, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: sourceFile, Private: true})
	if err != nil {
		t.Fatal(err)
	}
	verifiedPayload(t, service, private.ID, hash, pieces, files)
	service.Start(ctx)
	t.Cleanup(service.Close)
	waitUntil(t, 10*time.Second, "the private torrent to seed", func() bool {
		return loadJob(t, service, private.ID).Status == statusSeeding
	})
	nextBytes, _, _ := processingTorrent(t, map[string]string{"next.mkv": "next bytes"})
	next, err := service.Add(ctx, AddInput{Torrent: nextBytes, Source: sourceFile})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "a new download to start while the only slot's torrent seeds", func() bool {
		return loadJob(t, service, next.ID).Status != statusQueued
	})

	service.Close()
	restarted, err := New(ctx, pool, Options{Directory: directory, Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	restarted.Start(ctx)
	t.Cleanup(restarted.Close)
	// The import bridge keeps reporting a seeding torrent as complete across the restart.
	if job := loadJob(t, restarted, private.ID); job.Status != statusSeeding {
		t.Fatalf("a restart must not requeue a seeding torrent: %+v", job)
	}
	waitUntil(t, 10*time.Second, "seeding and the download to both resume", func() bool {
		return restarted.run(private.ID) != nil && restarted.run(next.ID) != nil && loadJob(t, restarted, private.ID).Status == statusSeeding
	})
}

// TestSeedingReportsUploadProgress streams a seeding torrent's upload figures when they change, paced per torrent, and nothing while idle.
func TestSeedingReportsUploadProgress(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"private.mkv": "private bytes"}
	torrentBytes, pieces, hash := processingTorrent(t, files)
	job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: sourceFile, Private: true})
	if err != nil {
		t.Fatal(err)
	}
	verifiedPayload(t, service, job.ID, hash, pieces, files)
	service.Start(ctx)
	t.Cleanup(service.Close)
	waitUntil(t, 10*time.Second, "the private torrent to seed", func() bool {
		return loadJob(t, service, job.ID).Status == statusSeeding
	})
	client := events.Subscribe()
	t.Cleanup(client.Close)
	progress := func(wait time.Duration) []events.Transfer {
		var reported []events.Transfer
		deadline := time.After(wait)
		for {
			select {
			case event := <-client.Events:
				if transfer, ok := event.Data.(events.Transfer); ok && transfer.ID == job.ID {
					reported = append(reported, transfer)
				}
			case <-deadline:
				return reported
			}
		}
	}
	progress(2500 * time.Millisecond)
	if idle := progress(2500 * time.Millisecond); len(idle) != 0 {
		t.Fatalf("an idle seed reported progress: %+v", idle)
	}

	// Uploading changes the figures every tick, yet a seed reports once per interval.
	run := service.run(job.ID)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(250 * time.Millisecond):
				run.mu.Lock()
				run.uploadBase += 4096
				run.mu.Unlock()
			}
		}
	}()
	reported := progress(seedReportInterval - time.Second)
	if len(reported) != 1 || reported[0].State != statusSeeding || reported[0].TorrentFigures == nil ||
		reported[0].Uploaded < 4096 || reported[0].Percent != 100 {
		t.Fatalf("seeding progress = %+v, want one report with the new upload", reported)
	}
	encoded, _ := json.Marshal(reported[0])
	for _, field := range []string{"uploadBytesPerSecond", "uploaded", "peers", "seeds", "seedingSeconds"} {
		if !strings.Contains(string(encoded), `"`+field+`"`) {
			t.Fatalf("progress event %s lacks %s", encoded, field)
		}
	}
}

// TestEngineReachesJobsBeyondTheNewestHundred covers old seeds after a restart and the oldest queued job starting first.
func TestEngineReachesJobsBeyondTheNewestHundred(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	if _, err := service.UpdateSettings(ctx, SettingsUpdate{MaxActiveJobs: 1}); err != nil {
		t.Fatal(err)
	}
	// The two oldest jobs are queued and the 101 newer ones are seeding.
	for i := range 103 {
		hash, status := fmt.Sprintf("%040x", i+1), statusSeeding
		if i < 2 {
			status = statusQueued
		}
		if _, err := pool.Exec(ctx, `INSERT INTO torrent_jobs (id, info_hash, status, magnet_uri, added_at) VALUES (?1, ?2, ?3, ?4, ?5)`,
			fmt.Sprintf("job%03d", i), hash, status, "magnet:?xt=urn:btih:"+hash, time.Date(2020, 1, 1, 0, 0, i, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.attachSeeding(ctx); err != nil {
		t.Fatal(err)
	}
	if err := service.startQueued(ctx); err != nil {
		t.Fatal(err)
	}
	if service.run("job002") == nil || len(service.runList()) != 102 {
		t.Fatalf("the oldest seed was not attached: %d runs", len(service.runList()))
	}
	if service.run("job000") == nil || service.run("job001") != nil {
		t.Fatal("a newer queued job started before the oldest one")
	}
}

// TestReorderStartsThePlacedJobFirst covers a queued torrent moved ahead of an older one taking the free slot.
func TestReorderStartsThePlacedJobFirst(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	if _, err := service.UpdateSettings(ctx, SettingsUpdate{MaxActiveJobs: 1}); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		hash := fmt.Sprintf("%040x", i+1)
		if _, err := pool.Exec(ctx, `INSERT INTO torrent_jobs (id, info_hash, status, magnet_uri, added_at) VALUES (?1, ?2, ?3, ?4, ?5)`,
			fmt.Sprintf("job%d", i), hash, statusQueued, "magnet:?xt=urn:btih:"+hash, time.Date(2020, 1, 1, 0, 0, i, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.Reorder(ctx, []string{"job2", "job0"}); err != nil {
		t.Fatalf("Reorder: %v", err)
	}
	if err := service.startQueued(ctx); err != nil {
		t.Fatal(err)
	}
	if service.run("job2") == nil || len(service.runList()) != 1 {
		t.Fatalf("the job placed first did not take the only slot: %d runs", len(service.runList()))
	}
	// The job left out of the order keeps no position and follows the placed ones.
	jobs, err := service.List(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"job2": 0, "job0": 1, "job1": -1}
	for _, job := range jobs {
		got := -1
		if job.QueuePosition != nil {
			got = *job.QueuePosition
		}
		if got != want[job.ID] {
			t.Errorf("%s position = %d, want %d", job.ID, got, want[job.ID])
		}
	}
	if err := service.Reorder(ctx, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Reorder(nil) = %v, want ErrInvalid", err)
	}
}
