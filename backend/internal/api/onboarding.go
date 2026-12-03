package api

import (
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"
)

type onboarding struct {
	Step    string   `json:"step"`
	Methods []string `json:"methods"`
}

func (s onboarding) valid() bool {
	if s.Methods == nil || len(s.Methods) > 2 {
		return false
	}
	torrent, usenet := slices.Contains(s.Methods, "torrent"), slices.Contains(s.Methods, "usenet")
	if len(s.Methods) == 1 && !torrent && !usenet || len(s.Methods) == 2 && !(torrent && usenet) {
		return false
	}
	switch s.Step {
	case "", "migration", "methods", "complete":
		return true
	case "folders", "review":
		return torrent || usenet
	case "torrent":
		return torrent
	case "indexer", "server":
		return usenet
	}
	return false
}

func registerOnboarding(mux *http.ServeMux, pool *pgxpool.Pool) {
	mux.HandleFunc("GET /api/v1/onboarding", func(w http.ResponseWriter, r *http.Request) {
		var state onboarding
		err := pool.QueryRow(r.Context(), "SELECT step, methods FROM onboarding WHERE id").Scan(&state.Step, &state.Methods)
		respond(w, http.StatusOK, state, err)
	})
	mux.HandleFunc("PUT /api/v1/onboarding", func(w http.ResponseWriter, r *http.Request) {
		var state onboarding
		if !decodeOne(w, r, &state, false) {
			return
		}
		if !state.valid() {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Choose a valid setup step and download method."})
			return
		}
		_, err := pool.Exec(r.Context(), "UPDATE onboarding SET step = $1, methods = $2 WHERE id", state.Step, state.Methods)
		respond(w, http.StatusOK, state, err)
	})
}
