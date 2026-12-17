package torrents

import (
	"context"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

// Two services on one database must not both drive a torrent; the waiting one takes over when the first closes.
func TestOneEnginePerDatabaseTakesOverAfterClose(t *testing.T) {
	t.Parallel()
	pool := testPool(t)
	ctx := context.Background()
	directory := t.TempDir()
	first, err := New(ctx, pool, Options{Directory: directory, Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"shared.mkv": "shared bytes"}
	torrentBytes, pieces, hash := processingTorrent(t, files)
	job, err := first.Add(ctx, AddInput{Torrent: torrentBytes, Source: sourceFile})
	if err != nil {
		t.Fatal(err)
	}
	verifiedPayload(t, first, job.ID, hash, pieces, files)
	first.Start(ctx)
	waitUntil(t, 10*time.Second, "the first engine to seed the torrent", func() bool {
		return first.run(job.ID) != nil && loadJob(t, first, job.ID).Status == statusSeeding
	})

	other, err := db.Open(ctx, pool.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	second, err := New(ctx, other, Options{Directory: directory, Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	second.Start(ctx)
	t.Cleanup(second.Close)
	time.Sleep(time.Second)
	if second.run(job.ID) != nil {
		t.Fatal("a second engine attached a torrent the first engine is still running")
	}

	first.Close()
	waitUntil(t, 15*time.Second, "the second engine to take over seeding", func() bool {
		return second.run(job.ID) != nil && loadJob(t, second, job.ID).Status == statusSeeding
	})
}
