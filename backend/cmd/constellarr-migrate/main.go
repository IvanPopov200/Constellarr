// Command constellarr-migrate copies a stopped PostgreSQL installation into a new SQLite database file.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

// legacySchemaVersion is the last PostgreSQL migration; the SQLite baseline reproduces exactly that schema.
const legacySchemaVersion = 33

func main() {
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: SOURCE_DATABASE_URL=postgres://... constellarr-migrate -to /config/constellarr.db")
		flag.PrintDefaults()
	}
	target := flag.String("to", os.Getenv("DATABASE_PATH"), "new SQLite database file; it must not exist (default $DATABASE_PATH)")
	flag.Parse()
	source := os.Getenv("SOURCE_DATABASE_URL")
	if source == "" {
		source = os.Getenv("DATABASE_URL")
	}
	if source == "" || *target == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	counts, err := convert(ctx, source, *target, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "constellarr-migrate: "+err.Error())
		fmt.Fprintln(os.Stderr, "Nothing was written to PostgreSQL and no SQLite file was left behind.")
		os.Exit(1)
	}
	total := int64(0)
	for _, count := range counts {
		total += count
	}
	fmt.Printf("Copied %d rows from %d tables into %s. PostgreSQL was not changed.\n", total, len(counts), *target)
}

// convert reads one repeatable-read snapshot and builds the SQLite file under a temporary name, publishing it only after every check passes.
func convert(ctx context.Context, sourceURL, target string, log io.Writer) (map[string]int64, error) {
	target, err := filepath.Abs(target)
	if err != nil {
		return nil, errors.New("the target path is invalid")
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(target + suffix); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s already exists; choose a new path, existing files are never overwritten", target+suffix)
		}
	}
	source, err := pgx.Connect(ctx, sourceURL)
	if err != nil {
		// Connection errors can echo hosts and users from the DSN, so only the SQLSTATE is reported.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return nil, fmt.Errorf("cannot connect to the PostgreSQL source (SQLSTATE %s)", pgErr.Code)
		}
		return nil, errors.New("cannot connect to the PostgreSQL source; check SOURCE_DATABASE_URL and that the server is reachable")
	}
	defer source.Close(context.WithoutCancel(ctx))
	snapshot, err := source.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("cannot open a read-only snapshot: %w", err)
	}
	defer snapshot.Rollback(context.WithoutCancel(ctx))
	if err := checkSource(ctx, snapshot); err != nil {
		return nil, err
	}
	temporary := target + ".partial-" + randomHex()
	published := false
	defer func() {
		if !published {
			for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
				os.Remove(temporary + suffix)
			}
		}
	}()
	counts, err := build(ctx, snapshot, temporary, log)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(temporary + "-wal"); err == nil && info.Size() > 0 {
		return nil, errors.New("the SQLite file was not fully checkpointed")
	}
	// A hard link publishes the finished file atomically and fails instead of replacing anything created meanwhile.
	if err := os.Link(temporary, target); err != nil {
		return nil, fmt.Errorf("cannot create %s: %w", target, err)
	}
	published = true
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(temporary + suffix)
	}
	return counts, nil
}

func checkSource(ctx context.Context, snapshot pgx.Tx) error {
	var version int
	if err := snapshot.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return errors.New("the source is not a Constellarr database (schema_migrations is unreadable)")
	}
	if version != legacySchemaVersion {
		return fmt.Errorf("the source schema is version %d; run the last PostgreSQL release of Constellarr once so it reaches version %d, stop it, then convert", version, legacySchemaVersion)
	}
	return nil
}

func build(ctx context.Context, snapshot pgx.Tx, path string, log io.Writer) (map[string]int64, error) {
	pool, err := db.Open(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("cannot create the SQLite file: %w", err)
	}
	defer pool.Close()
	state, err := downloads.MigrateThrough(ctx, pool, legacySchemaVersion)
	if err != nil {
		return nil, fmt.Errorf("cannot create the SQLite schema: %w", err)
	}
	if state.Version != legacySchemaVersion {
		return nil, fmt.Errorf("this converter expects SQLite schema version %d, got %d", legacySchemaVersion, state.Version)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return nil, err
	}
	counts, err := copyAll(ctx, snapshot, conn, log)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return nil, err
	}
	// Newer migrations run on the copied rows exactly as they would on an upgraded installation.
	if _, err := downloads.Migrate(ctx, pool); err != nil {
		return nil, fmt.Errorf("cannot apply newer SQLite migrations: %w", err)
	}
	var integrity string
	if err := conn.QueryRow(ctx, `PRAGMA integrity_check(1)`).Scan(&integrity); err != nil || integrity != "ok" {
		return nil, errors.New("the new SQLite file failed its integrity check")
	}
	if _, err := conn.Exec(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return nil, fmt.Errorf("cannot checkpoint the SQLite file: %w", err)
	}
	return counts, nil
}

type object struct{ name, sql string }

// copyAll replaces the baseline's seed rows with the source rows in one transaction, with triggers held back so they cannot rewrite copied values.
func copyAll(ctx context.Context, snapshot pgx.Tx, conn *db.Conn, log io.Writer) (map[string]int64, error) {
	tables, err := names(ctx, conn, `SELECT name, sql FROM sqlite_schema WHERE type = 'table'
		AND name NOT LIKE 'sqlite\_%' ESCAPE '\' AND name <> 'schema_migrations' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	triggers, err := names(ctx, conn, `SELECT name, sql FROM sqlite_schema WHERE type = 'trigger' ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	if err := sameTables(ctx, snapshot, tables); err != nil {
		return nil, err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	for _, trigger := range triggers {
		if _, err := tx.Exec(ctx, `DROP TRIGGER `+ident(trigger.name)); err != nil {
			return nil, fmt.Errorf("cannot pause trigger %s: %w", trigger.name, err)
		}
	}
	counts := map[string]int64{}
	for _, table := range tables {
		count, err := copyTable(ctx, snapshot, tx, table.name)
		if err != nil {
			return nil, fmt.Errorf("table %s: %w", table.name, err)
		}
		counts[table.name] = count
		fmt.Fprintf(log, "%-40s %d rows\n", table.name, count)
		if strings.Contains(strings.ToUpper(table.sql), "AUTOINCREMENT") {
			if err := carrySequence(ctx, snapshot, tx, table.name); err != nil {
				return nil, fmt.Errorf("table %s: %w", table.name, err)
			}
		}
	}
	for _, trigger := range triggers {
		if _, err := tx.Exec(ctx, trigger.sql); err != nil {
			return nil, fmt.Errorf("cannot restore trigger %s: %w", trigger.name, err)
		}
	}
	if err := checkReferences(ctx, tx); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return counts, nil
}

func checkReferences(ctx context.Context, tx db.Tx) error {
	rows, err := tx.Query(ctx, `SELECT "table", parent FROM pragma_foreign_key_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		var table, parent string
		if err := rows.Scan(&table, &parent); err != nil {
			return err
		}
		return fmt.Errorf("a %s row references a missing %s row; the source data is inconsistent", table, parent)
	}
	return rows.Err()
}

func names(ctx context.Context, conn *db.Conn, query string) ([]object, error) {
	rows, err := conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var objects []object
	for rows.Next() {
		var item object
		if err := rows.Scan(&item.name, &item.sql); err != nil {
			return nil, err
		}
		objects = append(objects, item)
	}
	return objects, rows.Err()
}

// sameTables refuses sources with tables the SQLite schema lacks, so no data is silently dropped.
func sameTables(ctx context.Context, snapshot pgx.Tx, tables []object) error {
	rows, err := snapshot.Query(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' AND table_name <> 'schema_migrations'`)
	if err != nil {
		return err
	}
	sourceTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, name := range sourceTables {
		if !slices.ContainsFunc(tables, func(table object) bool { return table.name == name }) {
			return fmt.Errorf("the source table %s has no SQLite counterpart", name)
		}
	}
	return nil
}

func copyTable(ctx context.Context, snapshot pgx.Tx, tx db.Tx, table string) (int64, error) {
	columns, err := targetColumns(ctx, tx, table)
	if err != nil {
		return 0, err
	}
	types, err := sourceColumns(ctx, snapshot, table)
	if err != nil {
		return 0, err
	}
	if len(types) != len(columns) {
		return 0, fmt.Errorf("the source has %d columns, SQLite has %d", len(types), len(columns))
	}
	expressions := make([]string, len(columns))
	placeholders := make([]string, len(columns))
	for i, column := range columns {
		dataType, ok := types[column]
		if !ok {
			return 0, fmt.Errorf("column %s is missing from the source", column)
		}
		expressions[i] = sourceExpression(ident(column), dataType)
		placeholders[i] = fmt.Sprintf("?%d", i+1)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM `+ident(table)); err != nil {
		return 0, err
	}
	insert := `INSERT INTO ` + ident(table) + ` (` + joinIdents(columns) + `) VALUES (` + strings.Join(placeholders, ", ") + `)`
	rows, err := snapshot.Query(ctx, `SELECT `+strings.Join(expressions, ", ")+` FROM `+ident(table))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	copied := int64(0)
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, insert, values...); err != nil {
			return 0, fmt.Errorf("row %d: %w", copied+1, err)
		}
		copied++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var expected, written int64
	if err := snapshot.QueryRow(ctx, `SELECT count(*) FROM `+ident(table)).Scan(&expected); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+ident(table)).Scan(&written); err != nil {
		return 0, err
	}
	if copied != expected || written != expected {
		return 0, fmt.Errorf("copied %d of %d rows", written, expected)
	}
	return copied, nil
}

// sourceExpression maps PostgreSQL types to the SQLite representation: JSON and arrays as JSON text, exact types as text, timestamps as time.Time.
func sourceExpression(column, dataType string) string {
	switch dataType {
	case "json", "jsonb":
		return column + "::text"
	case "ARRAY":
		return "to_json(" + column + ")::text"
	case "text", "character varying", "character", "bytea", "boolean", "smallint", "integer", "bigint",
		"double precision", "real", "timestamp with time zone", "timestamp without time zone":
		return column
	}
	return column + "::text"
}

func targetColumns(ctx context.Context, tx db.Tx, table string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT name FROM pragma_table_info(?1) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	return columns, rows.Err()
}

func sourceColumns(ctx context.Context, snapshot pgx.Tx, table string) (map[string]string, error) {
	rows, err := snapshot.Query(ctx, `SELECT column_name, data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	types := map[string]string{}
	for rows.Next() {
		var name, dataType string
		if err := rows.Scan(&name, &dataType); err != nil {
			return nil, err
		}
		types[name] = dataType
	}
	if len(types) == 0 && rows.Err() == nil {
		return nil, errors.New("the table is missing from the source")
	}
	return types, rows.Err()
}

// carrySequence keeps identifiers monotonic: ids PostgreSQL already handed out, including deleted ones, are never reused.
func carrySequence(ctx context.Context, snapshot pgx.Tx, tx db.Tx, table string) error {
	var sequence *string
	if err := snapshot.QueryRow(ctx, `SELECT pg_get_serial_sequence(quote_ident($1), 'id')`, table).Scan(&sequence); err != nil || sequence == nil {
		return errors.New("the source id sequence was not found")
	}
	var last int64
	var called bool
	if err := snapshot.QueryRow(ctx, `SELECT last_value, is_called FROM `+*sequence).Scan(&last, &called); err != nil {
		return err
	}
	if !called {
		last--
	}
	tag, err := tx.Exec(ctx, `UPDATE sqlite_sequence SET seq = max(seq, ?2) WHERE name = ?1`, table, last)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 && last > 0 {
		_, err = tx.Exec(ctx, `INSERT INTO sqlite_sequence (name, seq) VALUES (?1, ?2)`, table, last)
	}
	return err
}

func ident(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func joinIdents(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = ident(name)
	}
	return strings.Join(quoted, ", ")
}

func randomHex() string {
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		return fmt.Sprint(time.Now().UnixNano())
	}
	return hex.EncodeToString(random)
}
