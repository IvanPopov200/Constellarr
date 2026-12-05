package downloads

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// Distinct advisory lock keys; the migration and settings locks are transaction-scoped.
	migrationLock int64 = 0x436F6E7374656C6C
	settingsLock  int64 = migrationLock + 2
)

// The coordinator lock is schema-scoped because each worker holds it for its lifetime.
const coordinatorLockName = "downloads-coordinator"

//go:embed migrations/*.sql
var migrationsFS embed.FS

// SchemaState is the schema version after startup and the migrations that startup applied.
type SchemaState struct {
	Version int
	Applied []int
}

func migrate(ctx context.Context, pool *pgxpool.Pool) (SchemaState, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return SchemaState{}, dbError("apply migrations", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
		return SchemaState{}, dbError("apply migrations", err)
	}
	if _, err := tx.Exec(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return SchemaState{}, dbError("apply migrations", err)
	}
	// Apply every missing version, not just those above the highest, so migrations merged out of order still run.
	rows, _ := tx.Query(ctx, `SELECT version FROM schema_migrations`)
	applied, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return SchemaState{}, dbError("apply migrations", err)
	}
	migrations, err := migrationFiles()
	if err != nil {
		return SchemaState{}, err
	}
	state := SchemaState{Version: migrations[len(migrations)-1].version, Applied: []int{}}
	for _, migration := range migrations {
		if slices.Contains(applied, migration.version) {
			continue
		}
		body, err := migrationsFS.ReadFile("migrations/" + migration.name)
		if err != nil {
			return SchemaState{}, fmt.Errorf("downloads: read migration %s: %w", migration.name, err)
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			return SchemaState{}, dbError("apply migration "+strconv.Itoa(migration.version), err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, migration.version); err != nil {
			return SchemaState{}, dbError("apply migrations", err)
		}
		state.Applied = append(state.Applied, migration.version)
	}
	if err := tx.Commit(ctx); err != nil {
		return SchemaState{}, dbError("apply migrations", err)
	}
	return state, nil
}

type migrationFile struct {
	version int
	name    string
}

func migrationFiles() ([]migrationFile, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("downloads: read migrations: %w", err)
	}
	files := make([]migrationFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		version, convErr := strconv.Atoi(prefix)
		if !ok || convErr != nil || version < 1 {
			return nil, fmt.Errorf("downloads: migration %q has no version prefix", entry.Name())
		}
		files = append(files, migrationFile{version: version, name: entry.Name()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].version < files[j].version })
	return files, nil
}
