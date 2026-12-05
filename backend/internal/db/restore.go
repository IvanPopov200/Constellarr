package db

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"

	"modernc.org/sqlite"
)

// Restore replaces every page of the database with the SQLite file at path in one write transaction, through SQLite's backup API.
func (p *Pool) Restore(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	conn, err := p.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driverConn any) error {
		restorer, ok := driverConn.(interface {
			NewRestore(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("db: the SQLite driver cannot restore backups")
		}
		backup, err := restorer.NewRestore("file:" + (&url.URL{Path: abs}).EscapedPath() + "?mode=ro")
		if err != nil {
			return err
		}
		if _, err := backup.Step(-1); err != nil {
			backup.Finish()
			return err
		}
		return backup.Finish()
	})
}

// Stats reports connection pool usage for metrics.
func (p *Pool) Stats() sql.DBStats { return p.db.Stats() }
