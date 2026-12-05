package db_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

func open(t *testing.T) *db.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestOpenCreatesAPrivateDatabase(t *testing.T) {
	pool := open(t)
	info, err := os.Stat(pool.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("database mode = %v, want 0600", info.Mode().Perm())
	}
	var journal string
	var foreignKeys, synchronous int
	if err := pool.QueryRow(context.Background(), `SELECT journal_mode, foreign_keys, synchronous FROM pragma_journal_mode, pragma_foreign_keys, pragma_synchronous`).Scan(&journal, &foreignKeys, &synchronous); err != nil {
		t.Fatal(err)
	}
	if journal != "wal" || foreignKeys != 1 || synchronous != 2 {
		t.Fatalf("journal %q, foreign_keys %d, synchronous %d; want wal, 1, 2 (FULL)", journal, foreignKeys, synchronous)
	}
}

func TestTimesKeepMicrosecondsAndSortAsText(t *testing.T) {
	ctx := context.Background()
	pool := open(t)
	if _, err := pool.Exec(ctx, `CREATE TABLE events (id integer PRIMARY KEY, at timestamp, done timestamp)`); err != nil {
		t.Fatal(err)
	}
	local := time.FixedZone("east", 5*3600)
	early := time.Date(2026, 1, 2, 3, 4, 5, 123456789, local)
	late := early.Add(time.Microsecond)
	for i, at := range []time.Time{late, early} {
		if _, err := pool.Exec(ctx, `INSERT INTO events (id, at) VALUES (?1, ?2)`, i, at); err != nil {
			t.Fatal(err)
		}
	}
	var first, latest time.Time
	var done *time.Time
	if err := pool.QueryRow(ctx, `SELECT at, done FROM events ORDER BY at LIMIT 1`).Scan(&first, &done); err != nil {
		t.Fatal(err)
	}
	// Expressions lose the declared type, so the wrapper parses their text.
	if err := pool.QueryRow(ctx, `SELECT max(at) FROM events`).Scan(&latest); err != nil {
		t.Fatal(err)
	}
	if want := early.Truncate(time.Microsecond).UTC(); !first.Equal(want) || first.Location() != time.UTC || done != nil {
		t.Fatalf("first = %v, done = %v; want %v and nil", first, done, want)
	}
	if want := late.Truncate(time.Microsecond); !latest.Equal(want) {
		t.Fatalf("max(at) = %v, want %v", latest, want)
	}
	var now time.Time
	if err := pool.QueryRow(ctx, `SELECT `+db.Now).Scan(&now); err != nil || time.Since(now).Abs() > time.Minute {
		t.Fatalf("db.Now = %v, %v", now, err)
	}
}

func TestErrorsAndRows(t *testing.T) {
	ctx := context.Background()
	pool := open(t)
	if _, err := pool.Exec(ctx, `CREATE TABLE parents (id text NOT NULL PRIMARY KEY);
		CREATE TABLE children (id text NOT NULL PRIMARY KEY, parent text NOT NULL REFERENCES parents(id))`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO parents VALUES (?1)`, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO parents VALUES (?1)`, "a"); !db.IsUnique(err) {
		t.Fatalf("duplicate insert = %v, want unique violation", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO children VALUES ('c', 'missing')`); !db.IsForeignKey(err) {
		t.Fatalf("orphan insert = %v, want foreign key violation", err)
	}
	var id string
	if err := pool.QueryRow(ctx, `SELECT id FROM parents WHERE id = ?1`, "b").Scan(&id); !errors.Is(err, db.ErrNoRows) {
		t.Fatalf("missing row = %v, want ErrNoRows", err)
	}
	tag, err := pool.Exec(ctx, `UPDATE parents SET id = id`)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("update = %v, %v; want 1 row", tag.RowsAffected(), err)
	}
	// A failed query still yields rows that report the error, as pgx did.
	rows, _ := pool.Query(ctx, `SELECT nope FROM parents`)
	for rows.Next() {
		t.Fatal("failed query returned a row")
	}
	rows.Close()
	if rows.Err() == nil {
		t.Fatal("failed query reported no error")
	}
}

func TestImmediateTransactionsSerializeWriters(t *testing.T) {
	ctx := context.Background()
	pool := open(t)
	if _, err := pool.Exec(ctx, `CREATE TABLE counter (n integer NOT NULL); INSERT INTO counter VALUES (0)`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() {
			tx, err := pool.Begin(ctx)
			if err != nil {
				errs <- err
				return
			}
			defer tx.Rollback(ctx)
			var n int
			if err := tx.QueryRow(ctx, `SELECT n FROM counter`).Scan(&n); err != nil {
				errs <- err
				return
			}
			if _, err := tx.Exec(ctx, `UPDATE counter SET n = ?1`, n+1); err != nil {
				errs <- err
				return
			}
			errs <- tx.Commit(ctx)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent read-modify-write: %v", err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT n FROM counter`).Scan(&n); err != nil || n != 20 {
		t.Fatalf("counter = %d, %v; want 20 without lost updates", n, err)
	}
}

func TestTryLock(t *testing.T) {
	ctx := context.Background()
	pool := open(t)
	release, held, err := db.TryLock(ctx, pool, "worker/../../escape")
	if err != nil || !held {
		t.Fatalf("first lock = %v, %v", held, err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(pool.Path())); len(entries) > 4 {
		t.Fatalf("lock names created files: %v", entries)
	}
	// A symlinked path to the same database shares its locks.
	alias := filepath.Join(t.TempDir(), "alias.db")
	if err := os.Symlink(pool.Path(), alias); err != nil {
		t.Fatal(err)
	}
	aliased, err := db.Open(ctx, alias)
	if err != nil {
		t.Fatal(err)
	}
	defer aliased.Close()
	if _, held, err := db.TryLock(ctx, aliased, "worker/../../escape"); held || err != nil {
		t.Fatalf("second holder through an alias = %v, %v; want not held", held, err)
	}
	other, held, err := db.TryLock(ctx, pool, "other")
	if err != nil || !held {
		t.Fatalf("independent name = %v, %v", held, err)
	}
	defer other()
	release()
	again, held, err := db.TryLock(ctx, pool, "worker/../../escape")
	if err != nil || !held {
		t.Fatalf("lock after release = %v, %v", held, err)
	}
	// A stale release must not free the new holder's lock.
	release()
	if _, held, _ := db.TryLock(ctx, pool, "worker/../../escape"); held {
		t.Fatal("stale release freed the current holder")
	}
	again()
	other()
	if open := openLockFiles(t); open != 0 {
		t.Fatalf("%d lock files stay open after every lock was released", open)
	}
}

// openLockFiles counts this process's descriptors on lock files.
func openLockFiles(t *testing.T) int {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("no /proc to inspect descriptors")
	}
	count := 0
	for _, entry := range entries {
		if target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name())); err == nil && strings.HasSuffix(target, ".locks") {
			count++
		}
	}
	return count
}

func TestTryLockExcludesOtherProcesses(t *testing.T) {
	ctx := context.Background()
	if path := os.Getenv("DB_LOCK_CHILD"); path != "" {
		pool, err := db.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		_, held, err := db.TryLock(ctx, pool, "coordinator")
		if err != nil {
			t.Fatal(err)
		}
		if held != (os.Getenv("DB_LOCK_WANT") == "held") {
			t.Fatalf("child held = %v, want %s", held, os.Getenv("DB_LOCK_WANT"))
		}
		return
	}
	pool := open(t)
	child := func(want string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestTryLockExcludesOtherProcesses$")
		cmd.Env = append(os.Environ(), "DB_LOCK_CHILD="+pool.Path(), "DB_LOCK_WANT="+want)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child process wanting %s: %v\n%s", want, err, out)
		}
	}
	release, held, err := db.TryLock(ctx, pool, "coordinator")
	if err != nil || !held {
		t.Fatalf("parent lock = %v, %v", held, err)
	}
	child("blocked")
	release()
	child("held")
}
