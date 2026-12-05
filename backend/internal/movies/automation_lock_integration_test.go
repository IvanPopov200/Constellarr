package movies_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

// TestAutomationLockStaysInItsDatabase keeps another installation's blocked sync from stalling this database's imports.
func TestAutomationLockStaysInItsDatabase(t *testing.T) {
	ctx := context.Background()
	indexer := indexerServer(t, map[string][]releaseFixture{"": {{title: "Prompt Film 2018 1080p BluRay x264-GRP", guid: "rel-prompt", size: 2 << 30}}})
	entered, released := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	gated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enteredOnce.Do(func() { close(entered) })
		<-released
		indexer.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(gated.Close)

	// Two database files stand in for two installations: a sync held in one must not block the other.
	busy := newTestEnv(t, gated.URL)
	busy.manualMovie(t, "Busy Film", 2019, true)
	env := newTestEnv(t, indexer.URL)
	if _, err := env.manager.AddServer(ctx, usenet.Server{Host: "127.0.0.1", Port: nntpServer(t, []byte("prompt-film-bytes")), Connections: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseOnce.Do(func() { close(released) }) })

	blocked := make(chan error, 1)
	go func() {
		_, err := busy.service.Sync(ctx, true)
		blocked <- err
	}()
	select {
	case <-entered:
	case err := <-blocked:
		t.Fatalf("the busy sync finished before reaching the indexer: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("the busy sync never reached the indexer")
	}
	// A second instance on the same database still waits its turn.
	rival, err := movies.New(ctx, busy.pool, busy.manager)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rival.Sync(ctx, true); !errors.Is(err, movies.ErrConflict) {
		t.Fatalf("same-database sync = %v, want ErrConflict while another instance holds automation", err)
	}

	importState := func(jobID string) string {
		jobs, err := env.manager.List(ctx, "usenet", 10, "")
		for _, job := range jobs {
			if job.ID == jobID && job.Link != nil {
				return job.Link.Import
			}
		}
		t.Fatalf("queue = %+v, %v", jobs, err)
		return ""
	}
	waitImported := func(jobID string) {
		for deadline := time.Now().Add(5 * time.Second); importState(jobID) != "imported"; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("download %s was not imported promptly", jobID)
			}
		}
	}
	earlier := env.manualMovie(t, "Earlier Film", 2017, false)
	source := env.outputFile(t, "job-earlier", "Earlier.Film.2017.1080p.BluRay.x264-GRP.mkv", "film-bytes")
	env.completedJob(t, "job-earlier", "rel-earlier", "Earlier Film 2017 1080p BluRay", []downloads.OutputFile{source})
	if err := env.service.Store.SaveAcquisition(ctx, movies.Acquisition{MovieID: earlier.ID, JobID: "job-earlier", ReleaseID: "rel-earlier", Status: "queued"}); err != nil {
		t.Fatal(err)
	}
	env.service.Start(ctx)
	t.Cleanup(env.service.Close)
	waitImported("job-earlier")
	prompt := env.manualMovie(t, "Prompt Film", 2018, false)
	job, err := env.service.Grab(ctx, prompt.ID, "rel-prompt", false)
	if err != nil {
		t.Fatal(err)
	}
	env.manager.Start(ctx)
	t.Cleanup(env.manager.Close)
	waitImported(job.ID)

	releaseOnce.Do(func() { close(released) })
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("busy sync: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the busy sync did not finish after the indexer responded")
	}
}
