package applog

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreRedactsFiltersAndRotates(t *testing.T) {
	dir := t.TempDir()
	var stderr bytes.Buffer
	store, err := Open(Options{
		Dir:        dir,
		Level:      slog.LevelInfo,
		Stderr:     &stderr,
		MaxBytes:   512,
		MaxFiles:   2,
		BufferSize: 50,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	prev := slog.Default()
	slog.SetDefault(store.Logger())
	t.Cleanup(func() { slog.SetDefault(prev) })

	usenetLog := New("usenet")
	mediaLog := New("media")

	// Debug is dropped while level is Info.
	usenetLog.Debug("hidden debug line", "part", 1)
	usenetLog.Warn("segment fetch failed",
		"password", "hunter2",
		"api_key", "secret-key",
		"error", errors.New("GET https://user:topsecret@indexer.test/api?apikey=abc123&q=test failed: Bearer eyJhbGciOiJIUzI1NiJ9"),
	)
	mediaLog.Error("par2 repair failed", "set", "movie.par2")

	// Live level change enables Debug immediately without re-creating component loggers.
	store.SetLevel(slog.LevelDebug)
	usenetLog.Debug("visible debug line", "part", 2)

	entries, components := store.Query(Filter{Limit: 10})
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3: %+v", len(entries), entries)
	}
	if len(components) != 2 || components[0] != "media" || components[1] != "usenet" {
		t.Fatalf("components = %v, want [media usenet]", components)
	}
	if entries[0].Message != "visible debug line" || entries[0].Level != "debug" {
		t.Fatalf("newest entry = %+v", entries[0])
	}
	warnEntry := entries[2]
	if warnEntry.Attrs["password"] != redactedValue || warnEntry.Attrs["api_key"] != redactedValue {
		t.Fatalf("secret attrs not redacted: %+v", warnEntry.Attrs)
	}
	if strings.Contains(warnEntry.Attrs["error"], "topsecret") || strings.Contains(warnEntry.Attrs["error"], "abc123") || strings.Contains(warnEntry.Attrs["error"], "eyJhbGci") {
		t.Fatalf("error text leaked secrets: %s", warnEntry.Attrs["error"])
	}
	if strings.Contains(stderr.String(), "hunter2") || strings.Contains(stderr.String(), "topsecret") || strings.Contains(stderr.String(), "abc123") {
		t.Fatalf("stderr leaked secrets: %s", stderr.String())
	}

	// Filtering by minimum level, component, and query.
	minWarn := slog.LevelWarn
	filtered, _ := store.Query(Filter{MinLevel: &minWarn, Component: "media", Query: "movie.par2"})
	if len(filtered) != 1 || filtered[0].Message != "par2 repair failed" {
		t.Fatalf("filtered = %+v", filtered)
	}

	// Force rotation and verify export includes rotated history.
	for i := 0; i < 20; i++ {
		usenetLog.Info("rotation padding message with enough content to roll files", "index", i)
	}
	if _, err := os.Stat(filepath.Join(dir, logFileName+".1")); err != nil {
		t.Fatalf("expected rotated log file .1: %v", err)
	}
	var exported bytes.Buffer
	if err := store.WriteExport(&exported); err != nil {
		t.Fatalf("WriteExport: %v", err)
	}
	if !strings.Contains(exported.String(), "rotation padding message") {
		t.Fatalf("exported logs missing expected content: %s", exported.String())
	}

	// Reopening seeds the ring buffer from disk.
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := Open(Options{Dir: dir, Level: slog.LevelInfo, Stderr: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	seeded, _ := reopened.Query(Filter{Limit: 50})
	if len(seeded) == 0 {
		t.Fatal("reopened store did not seed entries from disk")
	}
}

func TestStoreRetentionPrunesCountAndAge(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(Options{
		Dir:           dir,
		Level:         slog.LevelInfo,
		Stderr:        &bytes.Buffer{},
		MaxBytes:      256,
		MaxFiles:      4,
		RetentionDays: 14,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	// Create 4 rotated files.
	for i := 1; i <= 4; i++ {
		p := filepath.Join(dir, logFileName+"."+string(rune('0'+i)))
		if err := os.WriteFile(p, []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Shrink count retention to 2 -> .3 and .4 are deleted immediately.
	store.SetRetention(Retention{MaxFileSizeMB: 10, RetentionFiles: 2, RetentionDays: 14})
	if _, err := os.Stat(filepath.Join(dir, logFileName+".2")); err != nil {
		t.Fatalf("expected .2 to remain: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, logFileName+".3")); !os.IsNotExist(err) {
		t.Fatalf("expected .3 to be pruned, err=%v", err)
	}

	// Age .2 past retentionDays -> Prune removes .2 but keeps .1 and active file.
	old := store.Stats()
	if old.Files != 3 {
		t.Fatalf("stats.Files = %d, want 3 (active + .1 + .2)", old.Files)
	}
	stale := filepath.Join(dir, logFileName+".2")
	past := time.Now().Add(-20 * 24 * time.Hour)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	store.Prune()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("expected stale .2 to be pruned by age, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, logFileName+".1")); err != nil {
		t.Fatalf("expected recent .1 to remain: %v", err)
	}
	if got := store.Stats(); got.Files != 2 {
		t.Fatalf("stats.Files after age prune = %d, want 2", got.Files)
	}
}

