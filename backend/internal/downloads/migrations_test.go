package downloads_test

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

func migratedPool(t *testing.T) *db.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := db.Open(ctx, filepath.Join(t.TempDir(), "constellarr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := downloads.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestMigrateConcurrentlyOnceWithSeeds(t *testing.T) {
	ctx := context.Background()
	pool, err := db.Open(ctx, filepath.Join(t.TempDir(), "constellarr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	states := make(chan downloads.SchemaState, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			state, err := downloads.Migrate(ctx, pool)
			if err != nil {
				t.Error(err)
			}
			states <- state
		})
	}
	wg.Wait()
	close(states)
	applied := 0
	for state := range states {
		if state.Version != 33 {
			t.Fatalf("schema version = %d, want the PostgreSQL-equivalent 33", state.Version)
		}
		applied += len(state.Applied)
	}
	if applied != 1 {
		t.Fatalf("baseline applied %d times, want once", applied)
	}
	var rules, configs, policies, storage int
	var step, methods string
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM operations_alert_rules), (SELECT count(*) FROM operations_config),
		(SELECT count(*) FROM download_policy WHERE id), (SELECT count(*) FROM download_storage WHERE reserve_bytes = 1073741824),
		step, methods FROM onboarding WHERE id`).Scan(&rules, &configs, &policies, &storage, &step, &methods); err != nil {
		t.Fatal(err)
	}
	if rules != 5 || configs != 2 || policies != 1 || storage != 1 || step != "" || methods != "[]" {
		t.Fatalf("seeds = %d rules, %d configs, %d policies, %d storage, onboarding %q %s", rules, configs, policies, storage, step, methods)
	}
}

func TestSchemaRejectsValuesPostgreSQLRejected(t *testing.T) {
	ctx := context.Background()
	pool := migratedPool(t)
	for name, query := range map[string]string{
		"null text key":    `INSERT INTO movies (id, data) VALUES (NULL, '{}')`,
		"json blob":        `INSERT INTO movies (id, data) VALUES ('m', x'7b7d')`,
		"invalid json":     `INSERT INTO movies (id, data) VALUES ('m', '{')`,
		"array not object": `INSERT INTO migration_holds (kind, key, owned) VALUES ('movie', 'm', '{}')`,
		"unknown status":   `INSERT INTO downloads (id, release_id, title, nzb, status) VALUES ('d', 'r', 't', x'', 'lost')`,
		"second singleton": `INSERT INTO download_policy (id) VALUES (false)`,
	} {
		if _, err := pool.Exec(ctx, query); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestDownloadFinishTime(t *testing.T) {
	ctx := context.Background()
	pool := migratedPool(t)
	finished := func() *time.Time {
		var at *time.Time
		if err := pool.QueryRow(ctx, `SELECT finished_at FROM downloads WHERE id = 'd'`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if _, err := pool.Exec(ctx, `INSERT INTO downloads (id, release_id, title, nzb, status) VALUES ('d', 'r', 't', x'', 'completed')`); err != nil {
		t.Fatal(err)
	}
	first := finished()
	if first == nil {
		t.Fatal("a download inserted as completed has no finish time")
	}
	// A seeding torrent's later progress keeps its original finish time.
	if _, err := pool.Exec(ctx, `UPDATE downloads SET bytes_done = 1, status = 'failed' WHERE id = 'd'`); err != nil {
		t.Fatal(err)
	}
	if again := finished(); again == nil || !again.Equal(*first) {
		t.Fatalf("finish time after update = %v, want %v", again, first)
	}
	if _, err := pool.Exec(ctx, `UPDATE downloads SET status = 'queued' WHERE id = 'd'`); err != nil {
		t.Fatal(err)
	}
	if at := finished(); at != nil {
		t.Fatalf("retried download keeps finish time %v", at)
	}
}

func TestMediaTypesClaimDownloadsOnce(t *testing.T) {
	ctx := context.Background()
	pool := migratedPool(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO downloads (id, release_id, title, nzb) VALUES ('movie', 'r1', 't', x''), ('music', 'r2', 't', x'');
		INSERT INTO movies (id, data) VALUES ('m', '{}');
		INSERT INTO music_artists (id, name, data) VALUES ('ar', 'Artist', '{}');
		INSERT INTO music_albums (id, artist_id, title, data) VALUES ('al', 'ar', 'Album', '{}'), ('al2', 'ar', 'Other', '{}');
		INSERT INTO movie_acquisitions (job_id, movie_id) VALUES ('movie', 'm');
		INSERT INTO music_acquisitions (job_id, album_id) VALUES ('music', 'al')`); err != nil {
		t.Fatal(err)
	}
	var types []string
	rows, _ := pool.Query(ctx, `SELECT media_type || ':' || movie_adopted FROM downloads ORDER BY id`)
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		types = append(types, value)
	}
	rows.Close()
	if !slices.Equal(types, []string{"movie:1", "music:1"}) {
		t.Fatalf("claimed media types = %v", types)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO music_acquisitions (job_id, album_id) VALUES ('movie', 'al')`); !db.IsUnique(err) {
		t.Fatalf("music claiming a movie download = %v, want a unique violation", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO movie_acquisitions (job_id, movie_id) VALUES ('music', 'm')`); !db.IsUnique(err) {
		t.Fatalf("movie claiming a music download = %v, want a unique violation", err)
	}
	// Music reclaims its own download after the album that held it is removed.
	if _, err := pool.Exec(ctx, `DELETE FROM music_albums WHERE id = 'al'; INSERT INTO music_acquisitions (job_id, album_id) VALUES ('music', 'al2')`); err != nil {
		t.Fatalf("music reclaiming its download: %v", err)
	}
}
