package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

// registerHome serves the caller's Jellyfin rows; a Jellyfin failure still answers 200 so Home keeps working.
func registerHome(mux *http.ServeMux, pool *db.Pool, movieService *movies.Service, tvService *tv.Service) {
	mux.HandleFunc("GET /api/v1/home/jellyfin", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		principal, _ := auth.FromContext(ctx)
		var user string
		if err := pool.QueryRow(ctx, `SELECT coalesce(jellyfin_id, '') FROM auth_users WHERE id = ?1`, principal.UserID).Scan(&user); err != nil && !errors.Is(err, db.ErrNoRows) {
			respond(w, http.StatusOK, nil, err)
			return
		}
		rows, err := movieService.Store.JellyfinRows(ctx, user)
		body := struct {
			movies.JellyfinRows
			Error string `json:"error,omitempty"`
		}{JellyfinRows: rows}
		if err != nil && principal.IsAdmin() {
			body.Error = err.Error()
		}
		resolve := imdbResolver(ctx, movieService)
		for _, row := range [][]movies.JellyfinItem{body.ContinueWatching, body.NextUp} {
			for i := range row {
				matchLibrary(ctx, &row[i], movieService, tvService, resolve)
			}
		}
		writeJSON(w, http.StatusOK, body)
	})
}

// imdbResolver maps an item's TMDB or TVDB ID to an IMDb ID through the cached TMDB client, which is created once per request when first needed.
func imdbResolver(ctx context.Context, movieService *movies.Service) func(*movies.JellyfinItem) string {
	var client *metadata.TMDB
	var unavailable bool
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
		id, _ := strconv.Atoi(item.TMDBID)
		if id == 0 && item.MediaType == "tv" {
			if found, err := client.FindExternal(ctx, "tvdb_id", item.TVDBID); err == nil {
				id = found.ID
			}
		}
		if id == 0 {
			return ""
		}
		details, err := client.Lookup(ctx, item.MediaType, id)
		if err != nil {
			return ""
		}
		return details.IMDbID
	}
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
