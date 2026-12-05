// Package db wraps SQLite through database/sql with the call shapes the stores use.
package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// TimeFormat is how every timestamp is stored: fixed-width UTC text with PostgreSQL's microseconds, so text order is time order.
const TimeFormat = "2006-01-02 15:04:05.000000"

// Now is the SQL expression for the current time in TimeFormat; SQLite's clock has millisecond precision.
const Now = "strftime('%Y-%m-%d %H:%M:%f000', 'now')"

var ErrNoRows = sql.ErrNoRows

type Querier interface {
	Exec(ctx context.Context, query string, args ...any) (CommandTag, error)
	Query(ctx context.Context, query string, args ...any) (Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) Row
}

type Tx interface {
	Querier
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

type Row interface {
	Scan(dest ...any) error
}

type Rows interface {
	Row
	Next() bool
	Err() error
	Close()
}

type CommandTag struct{ rowsAffected int64 }

func (t CommandTag) RowsAffected() int64 { return t.rowsAffected }

type Pool struct {
	db   *sql.DB
	path string
}

type Conn struct{ conn *sql.Conn }

type tx struct{ tx *sql.Tx }

// executor is what database/sql's DB, Conn, and Tx share.
type executor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Open opens the SQLite database at path with WAL, foreign keys, a busy timeout, and immediate write transactions.
func Open(ctx context.Context, path string) (*Pool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("db: resolve %s: %w", path, err)
	}
	// Credentials live in the database, so a new file and its WAL companions are private to the owner.
	file, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", abs, err)
	}
	file.Close()
	// Symlinked aliases of one database resolve to the same path, and so to the same locks.
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, fmt.Errorf("db: resolve %s: %w", path, err)
	}
	dsn := "file:" + (&url.URL{Path: abs}).EscapedPath() + "?_txlock=immediate" +
		"&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)"
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", abs, err)
	}
	// SQLite writes one at a time, so a few connections serve concurrent readers within a NAS footprint.
	sqlDB.SetMaxOpenConns(8)
	sqlDB.SetMaxIdleConns(4)
	if err := sqlDB.PingContext(ctx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("db: open %s: %w", abs, err)
	}
	return &Pool{db: sqlDB, path: abs}, nil
}

// Path is the absolute database file path.
func (p *Pool) Path() string { return p.path }

func (p *Pool) Ping(ctx context.Context) error { return p.db.PingContext(ctx) }

func (p *Pool) Close() { p.db.Close() }

func (p *Pool) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	return exec(ctx, p.db, query, args)
}

func (p *Pool) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	return queryRows(ctx, p.db, query, args)
}

func (p *Pool) QueryRow(ctx context.Context, query string, args ...any) Row {
	return queryRow(ctx, p.db, query, args)
}

func (p *Pool) Begin(ctx context.Context) (Tx, error) {
	t, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return tx{t}, nil
}

// Acquire reserves one connection, for work such as ATTACH or PRAGMA that must stay on it.
func (p *Pool) Acquire(ctx context.Context) (*Conn, error) {
	c, err := p.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	return &Conn{c}, nil
}

func (c *Conn) Release() { c.conn.Close() }

func (c *Conn) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	return exec(ctx, c.conn, query, args)
}

func (c *Conn) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	return queryRows(ctx, c.conn, query, args)
}

func (c *Conn) QueryRow(ctx context.Context, query string, args ...any) Row {
	return queryRow(ctx, c.conn, query, args)
}

func (c *Conn) Begin(ctx context.Context) (Tx, error) {
	t, err := c.conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return tx{t}, nil
}

func (t tx) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	return exec(ctx, t.tx, query, args)
}

func (t tx) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	return queryRows(ctx, t.tx, query, args)
}

func (t tx) QueryRow(ctx context.Context, query string, args ...any) Row {
	return queryRow(ctx, t.tx, query, args)
}

func (t tx) Commit(context.Context) error { return t.tx.Commit() }

func (t tx) Rollback(context.Context) error { return t.tx.Rollback() }

func exec(ctx context.Context, e executor, query string, args []any) (CommandTag, error) {
	result, err := e.ExecContext(ctx, query, bindArgs(args)...)
	if err != nil {
		return CommandTag{}, err
	}
	n, err := result.RowsAffected()
	return CommandTag{n}, err
}

func queryRows(ctx context.Context, e executor, query string, args []any) (Rows, error) {
	r, err := e.QueryContext(ctx, query, bindArgs(args)...)
	// A failed query still returns usable rows that report the error, as pgx did.
	return &rows{rows: r, err: err}, err
}

func queryRow(ctx context.Context, e executor, query string, args []any) Row {
	r, _ := queryRows(ctx, e, query, args)
	return &row{r.(*rows)}
}

type rows struct {
	rows *sql.Rows
	err  error
}

func (r *rows) Next() bool { return r.err == nil && r.rows.Next() }

func (r *rows) Scan(dest ...any) error { return r.rows.Scan(scanTargets(dest)...) }

func (r *rows) Err() error {
	if r.err != nil {
		return r.err
	}
	return r.rows.Err()
}

func (r *rows) Close() {
	if r.rows != nil {
		r.rows.Close()
	}
}

type row struct{ rows *rows }

func (r *row) Scan(dest ...any) error {
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return ErrNoRows
	}
	if err := r.rows.Scan(dest...); err != nil {
		return err
	}
	return r.rows.rows.Close()
}

func bindArgs(args []any) []any {
	out := make([]any, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case time.Time:
			out[i] = v.UTC().Format(TimeFormat)
		case *time.Time:
			if v != nil {
				out[i] = v.UTC().Format(TimeFormat)
			}
		case json.RawMessage:
			if v != nil {
				out[i] = string(v)
			}
		default:
			out[i] = arg
		}
	}
	return out
}

func scanTargets(dest []any) []any {
	out := make([]any, len(dest))
	for i, d := range dest {
		switch v := d.(type) {
		case *time.Time:
			out[i] = timeScanner{value: v}
		case **time.Time:
			out[i] = timeScanner{ptr: v}
		default:
			out[i] = d
		}
	}
	return out
}

// timeScanner accepts stored timestamps and the text that expressions such as max(at) return.
type timeScanner struct {
	value *time.Time
	ptr   **time.Time
}

func (s timeScanner) Scan(src any) error {
	var t time.Time
	switch v := src.(type) {
	case nil:
		if s.ptr == nil {
			return errors.New("db: cannot scan NULL into time.Time")
		}
		*s.ptr = nil
		return nil
	case time.Time:
		t = v.UTC()
	case string:
		return s.Scan([]byte(v))
	case []byte:
		parsed, err := ParseTime(string(v))
		if err != nil {
			return err
		}
		t = parsed
	default:
		return fmt.Errorf("db: cannot scan %T into time.Time", src)
	}
	if s.ptr != nil {
		*s.ptr = &t
	} else {
		*s.value = t
	}
	return nil
}

// ParseTime reads TimeFormat text and the other layouts SQLite's date functions produce.
func ParseTime(text string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05.999999999", time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02"} {
		if t, err := time.Parse(layout, text); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("db: %q is not a timestamp", text)
}

func code(err error) int {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code()
	}
	return 0
}

// IsUnique reports unique and primary key violations, and the ownership conflicts schema triggers raise.
func IsUnique(err error) bool {
	switch code(err) {
	case sqlite3.SQLITE_CONSTRAINT_UNIQUE, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY, sqlite3.SQLITE_CONSTRAINT_TRIGGER:
		return true
	}
	return false
}

func IsForeignKey(err error) bool { return code(err) == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY }

// lockFile is one database's open lock file and how many of its locks this process holds.
type lockFile struct {
	file *os.File
	held int
}

// locks tracks named locks in this process; one byte-range lock per name in a single file excludes other processes.
var locks = struct {
	sync.Mutex
	files map[string]*lockFile
	held  map[string]*unix.Flock_t
}{files: map[string]*lockFile{}, held: map[string]*unix.Flock_t{}}

// TryLock takes a named lock on this database without waiting; held is false while another holder has it.
func TryLock(_ context.Context, pool *Pool, name string) (release func(), held bool, err error) {
	locks.Lock()
	defer locks.Unlock()
	key := pool.path + "\x00" + name
	if locks.held[key] != nil {
		return nil, false, nil
	}
	// POSIX record locks are per process and drop when any descriptor closes, so a database shares one file while it holds locks.
	lf := locks.files[pool.path]
	if lf == nil {
		file, err := os.OpenFile(pool.path+".locks", os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, false, fmt.Errorf("db: lock %s: %w", name, err)
		}
		lf = &lockFile{file: file}
		locks.files[pool.path] = lf
	}
	// Names map to byte offsets, so they never reach the filesystem and add no files.
	sum := sha256.Sum256([]byte(name))
	lock := &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: int64(binary.BigEndian.Uint64(sum[:]) >> 2), Len: 1}
	if err := unix.FcntlFlock(lf.file.Fd(), unix.F_SETLK, lock); err != nil {
		closeUnused(pool.path, lf)
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EACCES) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("db: lock %s: %w", name, err)
	}
	locks.held[key] = lock
	lf.held++
	return func() {
		locks.Lock()
		defer locks.Unlock()
		if locks.held[key] != lock {
			return
		}
		delete(locks.held, key)
		unlock := *lock
		unlock.Type = unix.F_UNLCK
		_ = unix.FcntlFlock(lf.file.Fd(), unix.F_SETLK, &unlock)
		lf.held--
		closeUnused(pool.path, lf)
	}, true, nil
}

// closeUnused closes a lock file once this process holds none of its locks; locks.Mutex must be held.
func closeUnused(path string, lf *lockFile) {
	if lf.held == 0 {
		lf.file.Close()
		delete(locks.files, path)
	}
}
