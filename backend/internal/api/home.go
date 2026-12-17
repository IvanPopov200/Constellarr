package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const (
	homeJellyfinTimeout = 3 * time.Second
	// Uncached TMDB requests one Home request may make, and how long they may take together.
	homeLookupLimit  = 4
	homeLookupBudget = 2 * time.Second
	homeLookupRetry  = 5 * time.Minute
	homeFailureLimit = 256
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
		if errors.Is(err, jellyfin.ErrCleartext) {
			respond(w, 0, nil, err)
			return
		}
		body := struct {
			movies.JellyfinRows
			Error string `json:"error,omitempty"`
		}{JellyfinRows: rows}
		if err != nil && principal.IsAdmin() {
			body.Error = err.Error()
		}
		resolver := &imdbResolver{ctx: ctx, pool: pool, service: movieService, failed: failed, lookups: homeLookupLimit, deadline: time.Now().Add(homeLookupBudget)}
		for _, row := range [][]movies.JellyfinItem{body.ContinueWatching, body.NextUp} {
			for i := range row {
				matchLibrary(ctx, &row[i], movieService, tvService, resolver.imdb)
			}
		}
		writeJSON(w, http.StatusOK, body)
	})
}

// recentFailures remembers failed TMDB requests, keyed by the TMDB configuration that made them, keeping only the newest few.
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
	for len(f.until) >= homeFailureLimit {
		var oldest string
		for old, until := range f.until {
			if oldest == "" || until.Before(f.until[oldest]) {
				oldest = old
			}
		}
		delete(f.until, oldest)
	}
	f.until[key] = now.Add(homeLookupRetry)
}

const providerFailure = "provider"

// imdbResolver maps a Jellyfin item's TMDB or TVDB ID to an IMDb ID for one request.
type imdbResolver struct {
	ctx      context.Context
	pool     *db.Pool
	service  *movies.Service
	failed   *recentFailures
	client   *metadata.TMDB
	scope    string
	started  bool
	lookups  int
	deadline time.Time
}

func (r *imdbResolver) imdb(item *movies.JellyfinItem) string {
	id, _ := strconv.Atoi(item.TMDBID)
	if tvdb, _ := strconv.Atoi(item.TVDBID); id <= 0 && tvdb > 0 && item.MediaType == "tv" {
		var found metadata.TMDBTitle
		if !r.call("find tvdb "+strconv.Itoa(tvdb), func(ctx context.Context, client *metadata.TMDB) (err error) {
			found, err = client.FindExternal(ctx, "tvdb_id", strconv.Itoa(tvdb))
			return err
		}) {
			return ""
		}
		id = found.ID
	}
	if id <= 0 {
		return ""
	}
	var details metadata.TMDBDetails
	if !r.call("lookup "+item.MediaType+" "+strconv.Itoa(id), func(ctx context.Context, client *metadata.TMDB) (err error) {
		details, err = client.Lookup(ctx, item.MediaType, id)
		return err
	}) {
		return ""
	}
	return details.IMDbID
}

// call answers one TMDB request from the cache, or else spends one of the request's uncached lookups unless TMDB or this request failed recently.
func (r *imdbResolver) call(key string, run func(context.Context, *metadata.TMDB) error) bool {
	if !r.started {
		r.started = true
		// The client and the failure scope come from one configuration read, so a failure is filed under the configuration that caused it.
		cfg, err := r.service.Store.Config(r.ctx)
		base, ok := cfg.TMDBSource()
		if err != nil || !ok {
			return false
		}
		if r.client, err = cfg.TMDBClient(r.pool, base); err != nil {
			return false
		}
		fingerprint := sha256.Sum256([]byte(cfg.TMDBAPIKey))
		scope := base
		// Host names ignore case, so one server spelled two ways shares its failures.
		if u, err := url.Parse(base); err == nil {
			u.Host = strings.ToLower(u.Host)
			scope = u.String()
		}
		r.scope = scope + " " + hex.EncodeToString(fingerprint[:8]) + " "
	}
	if r.client == nil {
		return false
	}
	err := run(r.ctx, r.client.Offline())
	if err == nil || tmdbNotFound(err) {
		return err == nil
	}
	if r.lookups == 0 || time.Now().After(r.deadline) || r.failed.recent(r.scope+providerFailure) || r.failed.recent(r.scope+key) {
		return false
	}
	r.lookups--
	ctx, cancel := context.WithDeadline(r.ctx, r.deadline)
	defer cancel()
	switch err = run(ctx, r.client); {
	case err == nil:
		return true
	case r.ctx.Err() != nil:
		// The caller went away, which says nothing about TMDB.
	case tmdbNotFound(err):
		r.failed.add(r.scope + key)
	default:
		r.failed.add(r.scope + providerFailure)
	}
	return false
}

func tmdbNotFound(err error) bool {
	providerErr, ok := errors.AsType[*metadata.Error](err)
	return ok && providerErr.Kind == "not found"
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
			if item.Season != nil && item.Episode != nil {
				item.EpisodeID, _ = tvService.Store.EpisodeID(ctx, id, *item.Season, *item.Episode)
			}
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
