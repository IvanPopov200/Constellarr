package downloads_test

import (
	"context"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

func TestGrabFollowsItsClientUntilTheFirstCommitThenOneBound(t *testing.T) {
	client, leave := context.WithCancel(context.Background())
	defer leave()
	grab, done := downloads.Grabbing(client)
	defer done()
	// A download add inside a library grab joins it, and releasing the add leaves the grab running.
	add, addDone := downloads.Grabbing(grab)
	downloads.Committed(add)
	addDone()
	first, ok := grab.Deadline()
	if !ok || time.Until(first) > 10*time.Second {
		t.Fatalf("deadline after the commit = %v, %v; want one within the post-commit bound", first, ok)
	}
	time.Sleep(10 * time.Millisecond)
	downloads.Committed(grab)
	if second, _ := grab.Deadline(); !second.Equal(first) {
		t.Fatalf("a later stage moved the deadline from %v to %v; want the commit's bound kept", first, second)
	}
	leave()
	if err := grab.Err(); err != nil {
		t.Fatalf("grab after the client left past the commit: %v; want it still running", err)
	}

	early, earlyLeave := context.WithCancel(context.Background())
	uncommitted, uncommittedDone := downloads.Grabbing(early)
	defer uncommittedDone()
	earlyLeave()
	if uncommitted.Err() == nil {
		t.Fatal("grab whose client left before a commit kept running")
	}
}
