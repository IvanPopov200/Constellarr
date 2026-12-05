package torrents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

// testPool opens a fresh, migrated database file for one test.
func testPool(t *testing.T) *db.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "constellarr.db"))
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := downloads.Migrate(context.Background(), pool); err != nil {
		t.Fatalf("migrate the test database: %v", err)
	}
	return pool
}

func waitUntil(t *testing.T, timeout time.Duration, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

// loadJob reads a job through Get so processing state is included.
func loadJob(t *testing.T, service *Service, id string) Job {
	t.Helper()
	detail, err := service.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("cannot load job: %v", err)
	}
	return detail.Job
}

// verifiedPayload writes an all-complete piece bitmap so the engine treats the payload as finished.
func verifiedPayload(t *testing.T, service *Service, id, infoHash string, pieces int, files map[string]string) {
	t.Helper()
	known := make(map[int]bool, pieces)
	for index := 0; index < pieces; index++ {
		known[index] = true
	}
	bits := encodePieces(known, pieces)
	if _, err := service.pool.Exec(context.Background(),
		`UPDATE torrent_jobs SET pieces_total = ?2, pieces_done = ?2, piece_bits = ?3 WHERE id = ?1`,
		id, pieces, bits); err != nil {
		t.Fatalf("cannot mark pieces verified: %v", err)
	}
	dir, err := service.dataDir(infoHash)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
