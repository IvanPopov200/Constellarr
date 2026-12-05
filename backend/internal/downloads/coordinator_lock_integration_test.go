package downloads_test

import (
	"context"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

// TestCoordinatorLockStaysWithItsDatabase keeps one installation's running coordinator from starving another's queue.
func TestCoordinatorLockStaysWithItsDatabase(t *testing.T) {
	ctx := context.Background()
	first, second := testSchema(t), testSchema(t)
	firstManager, err := downloads.New(ctx, first, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("New first: %v", err)
	}
	secondManager, err := downloads.New(ctx, second, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("New second: %v", err)
	}
	// Each database has its own queued job, so both coordinators must claim work instead of sharing one lock.
	insertJob(t, ctx, first, "first-job", "first-release", "queued", "[]")
	insertJob(t, ctx, second, "second-job", "second-release", "queued", "[]")
	firstManager.Start(ctx)
	secondManager.Start(ctx)
	t.Cleanup(firstManager.Close)
	t.Cleanup(secondManager.Close)
	// A job fails without a usenet source, which shows the coordinator for its database picked it up.
	waitForStatus(t, ctx, first, "first-job", "failed")
	waitForStatus(t, ctx, second, "second-job", "failed")
}
