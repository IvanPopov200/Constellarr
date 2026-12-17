package torrents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

// TestRecheckIgnoresStaleEngineStep covers a tick that listed a run just before an API call dropped it.
func TestRecheckIgnoresStaleEngineStep(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	torrentBytes, _, _ := processingTorrent(t, map[string]string{"movie.mkv": "payload"})
	job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: "file"})
	if err != nil {
		t.Fatal(err)
	}
	service.startRun(ctx, job.ID)
	stale := service.run(job.ID)
	if stale == nil {
		t.Fatal("the job did not attach")
	}
	client := events.Subscribe()
	t.Cleanup(client.Close)
	if _, err := service.Recheck(ctx, job.ID); err != nil {
		t.Fatalf("cannot recheck: %v", err)
	}
	if !published(client, job.ID) {
		t.Fatal("the recheck published no torrents event")
	}
	service.advance(ctx, stale)
	if current := loadJob(t, service, job.ID); current.Status != statusQueued {
		t.Fatalf("a stale engine step overwrote the recheck: %s", current.Status)
	}
	service.tick(ctx)
	if service.run(job.ID) == nil {
		t.Fatal("the rechecked job was not attached again")
	}
}

// TestDropWaitsForAttach covers a recheck or delete that arrives while startRun is attaching an unregistered run.
func TestDropWaitsForAttach(t *testing.T) {
	for _, drop := range []string{"Recheck", "Delete"} {
		t.Run(drop, func(t *testing.T) {
			pool := testPool(t)
			ctx := context.Background()
			service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(service.Close)
			torrentBytes, _, _ := processingTorrent(t, map[string]string{"movie.mkv": "payload"})
			job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: "file"})
			if err != nil {
				t.Fatal(err)
			}
			// Holding the engine lock parks the attach after its run is built but before it is registered.
			service.engineMu.Lock()
			attached := make(chan struct{})
			go func() {
				defer close(attached)
				service.startRun(ctx, job.ID)
			}()
			waitParked(t, "(*Service).clientFor(", nil)
			dropped := make(chan error, 1)
			go func() {
				var err error
				if drop == "Recheck" {
					_, err = service.Recheck(ctx, job.ID)
				} else {
					_, err = service.Delete(ctx, job.ID, false)
				}
				dropped <- err
			}()
			waitParked(t, "(*Service).lockJob(", dropped)
			service.engineMu.Unlock()
			<-attached
			if err := <-dropped; err != nil {
				t.Fatalf("cannot %s: %v", drop, err)
			}
			if service.run(job.ID) != nil {
				t.Fatal("the attach left a run behind after the drop")
			}
			if current, err := service.jobByID(ctx, pool, job.ID); drop == "Recheck" && (err != nil || current.Status != statusQueued) {
				t.Fatalf("the attach overwrote the recheck: %+v %v", current, err)
			}
		})
	}
}

// TestPauseDuringAttachIsKept covers a pause that reaches a registered run before the attach reads the pending intents.
func TestPauseDuringAttachIsKept(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	torrentBytes, _, _ := processingTorrent(t, map[string]string{"movie.mkv": "payload"})
	job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: "file"})
	if err != nil {
		t.Fatal(err)
	}
	// Holding the intents lock parks the attach just after it registers the run, and the pause just before it reaches it.
	service.intentsMu.Lock()
	attached := make(chan struct{})
	go func() {
		defer close(attached)
		service.startRun(ctx, job.ID)
	}()
	waitParked(t, "(*Service).pausedByIntent(", nil)
	paused := make(chan error, 1)
	go func() {
		_, err := service.Pause(ctx, job.ID)
		paused <- err
	}()
	waitParked(t, "(*Service).cancelledByIntent(", paused)
	service.intentsMu.Unlock()
	<-attached
	if err := <-paused; err != nil {
		t.Fatalf("cannot pause: %v", err)
	}
	run := service.run(job.ID)
	if run == nil {
		t.Fatal("the paused run was dropped")
	}
	run.mu.Lock()
	kept := run.paused
	run.mu.Unlock()
	if current := loadJob(t, service, job.ID); !kept || current.Status != statusPaused {
		t.Fatalf("the attach overwrote the pause: run paused %v, job %s", kept, current.Status)
	}
}

// TestPauseDuringRecheckIsKept covers a pause that finds the run already dropped while a recheck is still detaching it.
func TestPauseDuringRecheckIsKept(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	torrentBytes, _, _ := processingTorrent(t, map[string]string{"movie.mkv": "payload"})
	job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: "file"})
	if err != nil {
		t.Fatal(err)
	}
	service.startRun(ctx, job.ID)
	// An engine step holds the run, so the recheck parks while detaching it and the step then drops it for a hold.
	run := service.run(job.ID)
	run.step.Lock()
	rechecked := make(chan error, 1)
	go func() {
		_, err := service.Recheck(ctx, job.ID)
		rechecked <- err
	}()
	waitParked(t, "(*Service).detachRun(", rechecked)
	service.holdRun(run)
	paused := make(chan error, 1)
	go func() {
		_, err := service.Pause(ctx, job.ID)
		paused <- err
	}()
	waitParked(t, "(*Service).lockJob(", paused)
	run.step.Unlock()
	if err := <-rechecked; err != nil {
		t.Fatalf("cannot recheck: %v", err)
	}
	if err := <-paused; err != nil {
		t.Fatalf("cannot pause: %v", err)
	}
	if current := loadJob(t, service, job.ID); current.Status != statusPaused {
		t.Fatalf("the recheck undid the pause: %s", current.Status)
	}
}

// TestResumeDuringAttachIsKept covers a resume sent after an attach has read an earlier pause but before it applies it.
func TestResumeDuringAttachIsKept(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	torrentBytes, _, _ := processingTorrent(t, map[string]string{"movie.mkv": "payload"})
	job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: "file"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Pause(ctx, job.ID); err != nil {
		t.Fatalf("cannot pause: %v", err)
	}
	// The intents lock parks the attach once its run is registered; the run's lock then parks it after it read the pause.
	service.intentsMu.Lock()
	attached := make(chan struct{})
	go func() {
		defer close(attached)
		service.startRun(ctx, job.ID)
	}()
	waitParked(t, "(*Service).pausedByIntent(", nil)
	run := service.run(job.ID)
	run.mu.Lock()
	release := sync.OnceFunc(run.mu.Unlock)
	defer release()
	service.intentsMu.Unlock()
	waitParked(t, "(*Service).startRun(", nil)
	resumed := make(chan error, 1)
	go func() {
		_, err := service.Resume(ctx, job.ID)
		resumed <- err
	}()
	// The resume must wait for the attach itself, not race it for the run's lock.
	waitParked(t, "(*Service).lockJob(", resumed)
	if len(resumed) != 0 {
		t.Fatal("the resume finished while the attach was in flight")
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	if _, err := service.Resume(stopped, job.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("a resume with an ended request kept waiting or ran: %v", err)
	}
	other, err := service.Add(ctx, AddInput{Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("3d", 20), Source: "magnet"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Pause(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Resume(ctx, other.ID); err != nil {
		t.Fatalf("a resume waited for another torrent's attach: %v", err)
	}
	release()
	<-attached
	if err := <-resumed; err != nil {
		t.Fatalf("cannot resume: %v", err)
	}
	run.mu.Lock()
	paused := run.paused
	run.mu.Unlock()
	if current := loadJob(t, service, job.ID); paused || current.Status == statusPaused {
		t.Fatalf("the attach undid the resume: run paused %v, job %s", paused, current.Status)
	}
}

// TestStaleDeleteKeepsReplacement covers a delete that waited while its torrent was deleted and added again.
func TestStaleDeleteKeepsReplacement(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	torrentBytes, _, _ := processingTorrent(t, map[string]string{"movie.mkv": "payload"})
	job, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: "file"})
	if err != nil {
		t.Fatal(err)
	}
	// The held lock stands in for an earlier delete of the same job.
	unlock, err := service.lockJob(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(unlock)
	defer release()
	deleted := make(chan error, 1)
	go func() {
		_, err := service.Delete(ctx, job.ID, true)
		deleted <- err
	}()
	waitParked(t, "(*Service).lockJob(", deleted)
	if err := service.deleteJob(ctx, pool, job.ID); err != nil {
		t.Fatal(err)
	}
	replacement, err := service.Add(ctx, AddInput{Torrent: torrentBytes, Source: "file"})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := service.dataDir(replacement.InfoHash)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(dir, "movie.mkv")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payload, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-deleted; !errors.Is(err, ErrNotFound) {
		t.Fatalf("the stale delete did not report the job as gone: %v", err)
	}
	if _, err := os.Stat(payload); err != nil {
		t.Fatalf("the stale delete removed the replacement's payload: %v", err)
	}
	if _, err := service.jobByID(ctx, pool, replacement.ID); err != nil {
		t.Fatalf("the replacement job is gone: %v", err)
	}
}

// TestLockJobRefusesEndedRequest covers a waiter whose request ended just as the lock was handed to it.
func TestLockJobRefusesEndedRequest(t *testing.T) {
	service := &Service{jobLocks: make(map[string]chan struct{})}
	ended, end := context.WithCancel(context.Background())
	end()
	if unlock, err := service.lockJob(ended, "job"); !errors.Is(err, context.Canceled) {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("an ended request took a free job lock: %v", err)
	}
}

// waitParked waits until a goroutine blocks on a mutex or select directly inside fn, or until done is ready.
func waitParked(t *testing.T, fn string, done chan error) {
	pattern := regexp.MustCompile(`(\(\*Mutex\)\.Lock\(.*\)\n\t.*|\[select.*\]:)\n.*` + regexp.QuoteMeta(fn))
	buf := make([]byte, 1<<20)
	for deadline := time.Now().Add(10 * time.Second); !pattern.Match(buf[:runtime.Stack(buf, true)]); runtime.Gosched() {
		if len(done) != 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no goroutine blocked in %s", fn)
		}
	}
}

// published reports whether client already holds a torrents event for id.
func published(client *events.Client, id string) bool {
	for {
		select {
		case event := <-client.Events:
			if item, ok := event.Data.(events.Item); ok && event.Topic == events.Torrents && item.ID == id {
				return true
			}
		default:
			return false
		}
	}
}
