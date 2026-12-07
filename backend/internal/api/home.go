package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const (
	// Home waits for these rows, so a slow Jellyfin or metadata service costs it seconds at most.
	homeJellyfinTimeout = 3 * time.Second
	homeLookupBudget    = 2 * time.Second
	homeLookupLimit     = 4
	homeLookupRetry     = 5 * time.Minute
)

// registerHome serves the caller's Jellyfin rows; a Jellyfin failure still answers 200 so Home keeps working.
func registerHome(mux *http.ServeMux, pool *db.Pool, movieService *movies.Service, tvService *tv.Service) {
	failed := &recentFailures{until: map[string]time.Time{}}
	mux.HandleFunc("GET /api/v1/home/jellyfin", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		principal, _ := auth.FromContext(ctx)
		var user string
		if err := pool.QueryRow(ctx, `SELECT coalesce(jellyfin_id, '') FROM auth_users WHERE id = ?1`, principal.UserID).Scan(&user); err != nil && !errors.Is(err, db.ErrNoRows) {
			respond(w, http.StatusOK, nil, err)
			return
		}
		jellyfinCtx, cancel := context.WithTimeout(ctx, homeJellyfinTimeout)
		defer cancel()
		rows, err := movieService.Store.JellyfinRows(jellyfinCtx, user)
		body := struct {
			movies.JellyfinRows
			Error string `json:"error,omitempty"`
		}{JellyfinRows: rows}
		if err != nil && principal.IsAdmin() {
			body.Error = err.Error()
		}
		resolve := imdbResolver(ctx, movieService, failed)
		for _, row := range [][]movies.JellyfinItem{body.ContinueWatching, body.NextUp} {
			for i := range row {
				matchLibrary(ctx, &row[i], movieService, tvService, resolve)
			}
		}
		writeJSON(w, http.StatusOK, body)
	})
}

// recentFailures remembers lookups that failed, so later requests skip them for a while.
type recentFailures struct {
	mu    sync.Mutex
	until map[string]time.Time
}

func (f *recentFailures) recent(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Now().Before(f.until[key])
}

func (f *recentFailures) add(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	for old, until := range f.until {
		if now.After(until) {
			delete(f.until, old)
		}
	}
	f.until[key] = now.Add(homeLookupRetry)
}

// imdbResolver maps a TMDB or TVDB ID to an IMDb ID from the cache, plus a few bounded uncached lookups per request; failures pause further asks.
func imdbResolver(ctx context.Context, movieService *movies.Service, failed *recentFailures) func(*movies.JellyfinItem) string {
	var client *metadata.TMDB
	var unavailable bool
	lookups, deadline := homeLookupLimit, time.Now().Add(homeLookupBudget)
	return func(item *movies.JellyfinItem) string {
		if item.TMDBID == "" && (item.TVDBID == "" || item.MediaType != "tv") || unavailable {
			return ""
		}
		if client == nil {
			var err error
			if client, err = movieService.TMDB(ctx); err != nil {
				unavailable = true
				return ""
			}
		}
		if id, err := resolveIMDb(ctx, client.Offline(), item); err == nil {
			return id
		}
		key := item.MediaType + "/" + item.TMDBID + "/" + item.TVDBID
		if lookups == 0 || time.Now().After(deadline) || failed.recent("tmdb") || failed.recent(key) {
			return ""
		}
		lookups--
		lookupCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		id, err := resolveIMDb(lookupCtx, client, item)
		if providerErr, ok := errors.AsType[*metadata.Error](err); err != nil && (!ok || providerErr.Kind != "not found") {
			failed.add("tmdb")
		} else if err != nil {
			failed.add(key)
		}
		return id
	}
}

func resolveIMDb(ctx context.Context, client *metadata.TMDB, item *movies.JellyfinItem) (string, error) {
	notFound := &metadata.Error{Op: "lookup", Kind: "not found", Source: "TMDB"}
	id, _ := strconv.Atoi(item.TMDBID)
	if id == 0 && item.MediaType == "tv" && item.TVDBID != "" {
		found, err := client.FindExternal(ctx, "tvdb_id", item.TVDBID)
		if err != nil {
			return "", err
		}
		id = found.ID
	}
	if id == 0 {
		return "", notFound
	}
	details, err := client.Lookup(ctx, item.MediaType, id)
	if err == nil && details.IMDbID == "" {
		err = notFound
	}
	return details.IMDbID, err
}

// matchLibrary links a Jellyfin item to the library title sharing its IMDb ID, resolved from TMDB or TVDB when Jellyfin lacks it, and prefers that title's poster.
func matchLibrary(ctx context.Context, item *movies.JellyfinItem, movieService *movies.Service, tvService *tv.Service, resolve func(*movies.JellyfinItem) string) {
	if item.IMDbID == "" {
		item.IMDbID = resolve(item)
	}
	var id string
	var title metadata.Title
	if item.MediaType == "movie" {
		if movie, err := movieService.Store.FindIMDb(ctx, item.IMDbID); err == nil {
			id, title = movie.ID, movie.Metadata
		}
	} else if tvService != nil {
		if series, err := tvService.Store.FindIMDb(ctx, item.IMDbID); err == nil {
			id, title = series.ID, series.Metadata
		}
	}
	if id == "" {
		return
	}
	item.LibraryID = id
	if title.Poster != "" {
		item.Image = "/api/v1/movie-poster?imdbId=" + url.QueryEscape(title.IMDbID)
	}
}
