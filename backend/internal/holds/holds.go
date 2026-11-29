// Package holds reads the migration hold that keeps migrated catalog items out of automatic search until the user finishes.
package holds

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kinds name what a hold key identifies: an IMDb ID for movies and series, a MusicBrainz ID for artists.
const (
	Movie  = "movie"
	Series = "series"
	Artist = "artist"
)

var errRead = errors.New("the migration hold could not be read")

// Held lists the identities of one kind that a migration keeps out of automatic search.
func Held(ctx context.Context, pool *pgxpool.Pool, kind string) (map[string]bool, error) {
	rows, err := pool.Query(ctx, `SELECT key FROM migration_holds WHERE kind = $1`, kind)
	if err != nil {
		return nil, errRead
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, errRead
	}
	held := make(map[string]bool, len(keys))
	for _, key := range keys {
		held[key] = true
	}
	return held, nil
}

// Active reports whether a migration is holding anything, which also pauses automatic subtitle downloads.
func Active(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var active bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM migration_holds)`).Scan(&active); err != nil {
		return false, errRead
	}
	return active, nil
}
