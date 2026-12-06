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

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

// The SQLite schema starts from a baseline equal to PostgreSQL migration 33, so later versions continue that numbering.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

// SchemaState is the schema version after startup and the migrations that startup applied.
type SchemaState struct {
	Version int
	Applied []int
}

// Migrate applies every missing schema version in one immediate transaction, which also serializes concurrent starts.
func Migrate(ctx context.Context, pool *db.Pool) (SchemaState, error) {
	return MigrateThrough(ctx, pool, 0)
}

// MigrateThrough stops after version last; zero applies every version.
func MigrateThrough(ctx context.Context, pool *db.Pool, last int) (SchemaState, error) {
	migrations, err := migrationFiles()
	if err != nil {
		return SchemaState{}, err
	}
	if last > 0 {
		migrations = slices.DeleteFunc(migrations, func(migration migrationFile) bool { return migration.version > last })
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return SchemaState{}, migrationError(0, err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY,
		applied_at timestamp NOT NULL DEFAULT (`+db.Now+`))`); err != nil {
		return SchemaState{}, migrationError(0, err)
	}
	// Apply every missing version, not just those above the highest, so migrations merged out of order still run.
	rows, _ := tx.Query(ctx, `SELECT version FROM schema_migrations`)
	var applied []int
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			rows.Close()
			return SchemaState{}, migrationError(0, err)
		}
		applied = append(applied, version)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return SchemaState{}, migrationError(0, err)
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
			return SchemaState{}, migrationError(migration.version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES (?1)`, migration.version); err != nil {
			return SchemaState{}, migrationError(migration.version, err)
		}
		state.Applied = append(state.Applied, migration.version)
	}
	if err := tx.Commit(ctx); err != nil {
		return SchemaState{}, migrationError(0, err)
	}
	return state, nil
}

// migrationError keeps the cause: schema statements carry no credentials and operators need it to repair an upgrade.
func migrationError(version int, err error) error {
	if version == 0 {
		return fmt.Errorf("downloads: apply migrations: %w", err)
	}
	return fmt.Errorf("downloads: apply migration %d: %w", version, err)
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
