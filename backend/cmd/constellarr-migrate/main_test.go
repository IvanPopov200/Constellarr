package main

import (
	"context"
	"crypto/rand"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

// legacyDatabase creates a disposable PostgreSQL database with the pinned pre-SQLite migrations applied.
func legacyDatabase(t *testing.T) string {
	t.Helper()
	adminURL := os.Getenv("TEST_LEGACY_DATABASE_URL")
	if adminURL == "" {
		t.Skip("set TEST_LEGACY_DATABASE_URL to a disposable PostgreSQL server to run the converter test")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to TEST_LEGACY_DATABASE_URL: %v", err)
	}
	name := "constellarr_convert_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+ident(name)); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+ident(name)+` WITH (FORCE)`)
		admin.Close(context.Background())
	})
	parsed, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("TEST_LEGACY_DATABASE_URL must be a URL: %v", err)
	}
	parsed.Path = "/" + name
	source := parsed.String()
	conn, err := pgx.Connect(ctx, source)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `CREATE TABLE schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	paths, _ := filepath.Glob(filepath.Join("testdata", "postgres", "*.sql"))
	sort.Strings(paths)
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(body)); err != nil {
			t.Fatalf("apply %s: %v", filepath.Base(path), err)
		}
		version, _ := strconv.Atoi(strings.SplitN(filepath.Base(path), "_", 2)[0])
		if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
			t.Fatal(err)
		}
	}
	return source
}

func TestConvertCopiesLegacyRowsAndKeepsIdentifiersMonotonic(t *testing.T) {
	source := legacyDatabase(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.UTC)
	if _, err := conn.Exec(ctx, `
		INSERT INTO auth_users (id, name, name_key, password_hash, active, created_at) VALUES ('user-1', 'Admin', 'admin', 'hash', true, '2026-03-04 05:06:07.123456+00');
		INSERT INTO auth_tokens (id, user_id, name, token_hash, permissions) VALUES ('token-1', 'user-1', 'Phone', '\xdeadbeef', ARRAY['library.read', 'downloads.manage']);
		INSERT INTO downloads (id, release_id, title, nzb, status, files, protocol) VALUES ('job-1', 'release-1', 'Movie', '\x00ff10', 'failed', '[{"name": "movie.mkv"}]', 'usenet');
		INSERT INTO movies (id, data) VALUES ('movie-1', '{"title": "Movie", "monitored": true}');
		INSERT INTO movie_acquisitions (job_id, movie_id, release) VALUES ('job-1', 'movie-1', '{"size": 42}');
		INSERT INTO movie_history (movie_id, type, message) VALUES ('movie-1', 'grabbed', 'one'), ('movie-1', 'grabbed', 'two'), ('movie-1', 'grabbed', 'three');
		DELETE FROM movie_history WHERE message = 'three';
		UPDATE onboarding SET step = 'complete', methods = ARRAY['usenet', 'torrent'];
		UPDATE operations_alert_rules SET enabled = false WHERE name = 'job_stuck';`); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	conn.Close(ctx)

	target := filepath.Join(t.TempDir(), "constellarr.db")
	counts, err := convert(ctx, source, target, io.Discard)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if counts["movie_history"] != 2 || counts["downloads"] != 1 || counts["operations_alert_rules"] != 5 {
		t.Fatalf("unexpected row counts: %v", counts)
	}
	pool, err := db.Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var (
		permissions, files, data, methods, step string
		nzb, tokenHash                          []byte
		active, jobStuck                        bool
		userCreated                             time.Time
		mediaType                               string
	)
	if err := pool.QueryRow(ctx, `SELECT u.active, u.created_at, t.permissions, t.token_hash FROM auth_users u JOIN auth_tokens t ON t.user_id = u.id`).
		Scan(&active, &userCreated, &permissions, &tokenHash); err != nil {
		t.Fatal(err)
	}
	if !active || !userCreated.Equal(created) || permissions != `["library.read","downloads.manage"]` || string(tokenHash) != "\xde\xad\xbe\xef" {
		t.Fatalf("auth rows changed: active=%v created=%v permissions=%s hash=%x", active, userCreated, permissions, tokenHash)
	}
	var defaultRole string
	if err := pool.QueryRow(ctx, `SELECT default_role FROM auth_jellyfin`).Scan(&defaultRole); err != nil || defaultRole != "viewer" {
		t.Fatalf("migrations after the baseline must run on converted data: role %q, %v", defaultRole, err)
	}
	if err := pool.QueryRow(ctx, `SELECT nzb, files, media_type FROM downloads WHERE id = 'job-1'`).Scan(&nzb, &files, &mediaType); err != nil {
		t.Fatal(err)
	}
	if string(nzb) != "\x00\xff\x10" || files != `[{"name": "movie.mkv"}]` {
		t.Fatalf("download payload changed: nzb=%x files=%s", nzb, files)
	}
	if err := pool.QueryRow(ctx, `SELECT data FROM movies WHERE id = 'movie-1'`).Scan(&data); err != nil || !strings.Contains(data, `"monitored": true`) {
		t.Fatalf("movie JSON changed: %s (%v)", data, err)
	}
	if err := pool.QueryRow(ctx, `SELECT step, methods FROM onboarding`).Scan(&step, &methods); err != nil || step != "complete" || methods != `["usenet","torrent"]` {
		t.Fatalf("onboarding seed was not replaced: %s %s (%v)", step, methods, err)
	}
	if err := pool.QueryRow(ctx, `SELECT enabled FROM operations_alert_rules WHERE name = 'job_stuck'`).Scan(&jobStuck); err != nil || jobStuck {
		t.Fatalf("seeded alert rules must take the source values: %v (%v)", jobStuck, err)
	}
	// The deleted third history row's id must not be handed out again.
	var next int64
	if err := pool.QueryRow(ctx, `INSERT INTO movie_history (movie_id, type, message) VALUES ('movie-1', 'grabbed', 'four') RETURNING id`).Scan(&next); err != nil || next != 4 {
		t.Fatalf("identifiers must continue after the PostgreSQL sequence, got %d (%v)", next, err)
	}
	if _, err := convert(ctx, source, target, io.Discard); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("an existing target must never be overwritten, got %v", err)
	}
}

func TestConvertRefusesOutdatedSourceAndLeavesNothingBehind(t *testing.T) {
	source := legacyDatabase(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM schema_migrations WHERE version = 33`); err != nil {
		t.Fatal(err)
	}
	conn.Close(ctx)
	dir := t.TempDir()
	if _, err := convert(ctx, source, filepath.Join(dir, "constellarr.db"), io.Discard); err == nil || !strings.Contains(err.Error(), "version 32") {
		t.Fatalf("an outdated source must be refused, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a refused conversion left files behind: %v", entries)
	}
}

func TestConvertRefusesExistingTargetBeforeConnecting(t *testing.T) {
	target := filepath.Join(t.TempDir(), "constellarr.db")
	if err := os.WriteFile(target+"-wal", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := convert(context.Background(), "postgres://nobody@127.0.0.1:1/none", target, io.Discard); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("leftover database files must block the conversion, got %v", err)
	}
}
