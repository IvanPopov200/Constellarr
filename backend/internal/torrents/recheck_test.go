package torrents

import (
	"context"
	"testing"
)

// TestRecheckIgnoresStaleEngineStep covers a tick that listed a run just before an API call dropped it.
func TestRecheckIgnoresStaleEngineStep(t *testing.T) {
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
	stored, err := service.storedByID(ctx, pool, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	service.startRun(ctx, stored)
	stale := service.run(job.ID)
	if stale == nil {
		t.Fatal("the job did not attach")
	}
	if _, err := service.Recheck(ctx, job.ID); err != nil {
		t.Fatalf("cannot recheck: %v", err)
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
