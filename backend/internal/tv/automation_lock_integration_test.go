package tv_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

// TestTVAutomationLockStaysInItsDatabase keeps another installation's held sync from conflicting this database's automation.
func TestTVAutomationLockStaysInItsDatabase(t *testing.T) {
	ctx := context.Background()
	entered, released := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	gated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enteredOnce.Do(func() { close(entered) })
		<-released
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel></channel></rss>`)
	}))
	t.Cleanup(gated.Close)

	// Two database files stand in for two installations: a sync held in one must not conflict the other.
	busy := newTVEnv(t, library.ModeLink, gated.URL)
	series := busy.addSeries(t, "Busy Show", 2012, "tt1111111")
	busy.addEpisode(t, series.ID, 1, 1)
	env := newTVEnv(t, library.ModeLink)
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
	shared, err := movies.NewStore(ctx, busy.pool, movies.Config{})
	if err != nil {
		t.Fatalf("movies.NewStore: %v", err)
	}
	rival, err := tv.New(ctx, busy.pool, busy.manager, shared)
	if err != nil {
		t.Fatalf("tv.New: %v", err)
	}
	if _, err := rival.Sync(ctx, true); !errors.Is(err, tv.ErrConflict) {
		t.Fatalf("same-database sync = %v, want ErrConflict while another instance holds automation", err)
	}
	if _, err := env.service.Sync(ctx, false); err != nil {
		t.Fatalf("sync in an idle database: %v", err)
	}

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
