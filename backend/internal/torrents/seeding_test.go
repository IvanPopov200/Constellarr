package torrents

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestSeedRulesProtectPrivateTorrentsAcrossPausesAndRestarts(t *testing.T) {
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
		if _, err := pool.Exec(ctx, `UPDATE torrent_jobs SET uploaded = $2, seeding_seconds = $3 WHERE id = $1`,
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
	if err := pool.QueryRow(ctx, `SELECT uploaded, seeding_seconds FROM torrent_jobs WHERE id = $1`, private.ID).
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

func TestSeedingNeverHoldsDownloadSlots(t *testing.T) {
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

func TestSeedingRulesUpgradeDropsCopiedLimits(t *testing.T) {
	pool := testPool(t, torrentMigrations[:3]...)
	ctx := context.Background()
	// The public defaults changed after the jobs were added, so their copied limits no longer match them.
	if _, err := pool.Exec(ctx, `INSERT INTO torrent_settings (id, seed_ratio_limit, seed_time_limit_minutes) VALUES (true, 2, 0);
		INSERT INTO torrent_jobs (id, info_hash, private, metainfo, seed_ratio_limit, seed_time_limit_minutes) VALUES
		('private', 'a', true, NULL, 1, 0),
		('unflagged', 'b', false, convert_to('d4:infod7:privatei1eee', 'UTF8'), 1, 0),
		('copied', 'c', false, NULL, 2, 0),
		('own', 'd', false, NULL, 5, 30)`); err != nil {
		t.Fatal(err)
	}
	applyMigrations(t, pool, torrentMigrations[3:]...)
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"private": "both 1 20160 default", "unflagged": "both 1 20160 default",
		"copied": "either 2 0 default", "own": "either 5 30 torrent",
	}
	for id, rule := range want {
		job := loadJob(t, service, id)
		if got := fmt.Sprintf("%s %g %d %s", job.SeedRule, job.SeedRatioLimit, job.SeedTimeLimitMinutes, job.SeedRatioFrom); got != rule {
			t.Fatalf("%s after the upgrade: %s, want %s", id, got, rule)
		}
	}
}
