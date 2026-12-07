package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"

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
		for _, row := range [][]movies.JellyfinItem{body.ContinueWatching, body.NextUp} {
			for i := range row {
				matchLibrary(ctx, &row[i], movieService, tvService)
			}
		}
		writeJSON(w, http.StatusOK, body)
	})
}

// matchLibrary links a Jellyfin item to the library title sharing its IMDb ID and prefers that title's poster.
func matchLibrary(ctx context.Context, item *movies.JellyfinItem, movieService *movies.Service, tvService *tv.Service) {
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
