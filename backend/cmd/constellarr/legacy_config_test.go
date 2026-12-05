package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyInstallationCannotStartAsEmptySQLiteServer(t *testing.T) {
	for _, key := range []string{"DATABASE_URL", "POSTGRES_PASSWORD", "LEGACY_POSTGRES_CONFIG"} {
		t.Run(key, func(t *testing.T) {
			for _, name := range []string{"DATABASE_URL", "POSTGRES_PASSWORD", "LEGACY_POSTGRES_CONFIG"} {
				t.Setenv(name, "")
			}
			t.Setenv(key, "private-fixture-value")
			path := filepath.Join(t.TempDir(), "config", "constellarr.db")
			t.Setenv("DATABASE_PATH", path)
			t.Setenv("DOWNLOAD_DIR", t.TempDir())
			t.Setenv("HTTP_ADDR", "invalid address")
			err := run()
			if err == nil || !strings.Contains(err.Error(), "docs/sqlite-migration.md") || strings.Contains(err.Error(), "private-fixture-value") {
				t.Fatalf("expected a safe migration instruction, got %v", err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected database file after startup refusal: %v", err)
			}
		})
	}
}
