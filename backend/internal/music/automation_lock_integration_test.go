package music_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/music"
)

// TestMusicAutomationLockStaysInItsDatabase keeps another installation's held sync from conflicting this database's automation.
func TestMusicAutomationLockStaysInItsDatabase(t *testing.T) {
	ctx := context.Background()
	gate := newSearchGate()
	busy := newEnv(t, nil, "Muse", "Absolution", gate)
	t.Cleanup(gate.letGo)
	busy.libraryConfig(t)
	busy.addAlbum(t, "Muse", "Absolution", true)
	gate.arm()
	blocked := make(chan error, 1)
	go func() {
		_, err := busy.service.Sync(ctx, true)
		blocked <- err
	}()
	select {
	case <-gate.entered:
	case err := <-blocked:
		t.Fatalf("the busy sync finished before reaching the provider: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("the busy sync never reached the provider")
	}
	// A second instance on the same database still waits its turn.
	rival, err := music.New(ctx, busy.pool, busy.manager)
	if err != nil {
		t.Fatalf("music.New: %v", err)
	}
	if _, err := rival.Sync(ctx, true); !errors.Is(err, music.ErrConflict) {
		t.Fatalf("same-database sync = %v, want ErrConflict while another instance holds automation", err)
	}
	idle := newEnv(t, nil, "Muse", "Absolution")
	idle.libraryConfig(t)
	if result, err := idle.service.Sync(ctx, true); err != nil || result.Searched != 0 || result.Queued != 0 {
		t.Fatalf("sync in an idle database = %+v, %v", result, err)
	}

	gate.letGo()
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("busy sync: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the busy sync did not finish after the provider responded")
	}
}
