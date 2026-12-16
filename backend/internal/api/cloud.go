package api

import (
	"errors"
	"net/http"

	"github.com/IvanPopov200/Constellarr/backend/internal/cloud"
)

func registerCloud(mux *http.ServeMux, service *cloud.Service) {
	mux.HandleFunc("GET /api/v1/cloud", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, service.Status())
	})
	mux.HandleFunc("PUT /api/v1/cloud", func(w http.ResponseWriter, r *http.Request) {
		var cfg struct {
			cloud.Settings
			Choice *bool `json:"enabled"`
		}
		if !decodeOne(w, r, &cfg, false) {
			return
		}
		if cfg.Choice == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Choose whether to enable Cloud."})
			return
		}
		cfg.Enabled = *cfg.Choice
		err := service.Configure(r.Context(), cfg.Settings)
		if errors.Is(err, cloud.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		respond(w, http.StatusOK, service.Status(), err)
	})
}
