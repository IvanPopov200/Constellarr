package migration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
)

const (
	testBodyBytes     = 64 << 10
	previewBodyBytes  = 64 << 10
	applyBodyBytes    = 512 << 10
	previewTimeout    = 50 * time.Second
	connectionTimeout = 25 * time.Second
)

type connectionTest struct {
	App     App    `json:"app"`
	OK      bool   `json:"ok"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
	Code    string `json:"code,omitempty"`
}

// Register adds the migration wizard routes; the API layer's origin and content-type checks run first.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/migration/connections/test", s.handleTest)
	mux.HandleFunc("POST /api/v1/migration/preview", s.handlePreview)
	mux.HandleFunc("GET /api/v1/migration/plans/{id}", s.handlePlan)
	mux.HandleFunc("POST /api/v1/migration/plans/{id}/apply", s.handleApply)
	mux.HandleFunc("POST /api/v1/migration/paths/check", s.handlePaths)
	mux.HandleFunc("GET /api/v1/migration/status", s.handleStatus)
	mux.HandleFunc("GET /api/v1/migration/active", s.handleActive)
	mux.HandleFunc("POST /api/v1/migration/finish", s.handleFinish)
}

func (s *Service) handleTest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Connections []Connection `json:"connections"`
	}
	if !decodeBody(w, r, &input, testBodyBytes) {
		return
	}
	if len(input.Connections) == 0 || len(input.Connections) > maxConnections {
		respond(w, 0, nil, fmt.Errorf("%w: provide between 1 and %d connections", ErrInvalid, maxConnections))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), connectionTimeout)
	defer cancel()
	// Every app gets its own result, so one bad entry never hides the others.
	results := make([]connectionTest, len(input.Connections))
	seen := map[App]bool{}
	var group sync.WaitGroup
	for i, connection := range input.Connections {
		connection = connection.normalize()
		results[i].App = connection.App
		err := connection.validate()
		if err == nil && seen[connection.App] {
			err = fmt.Errorf("%w: %s is listed twice", ErrInvalid, connection.App.label())
		}
		seen[connection.App] = true
		if err != nil {
			results[i].Error = appError(err, connection.secrets())
			continue
		}
		group.Go(func() {
			version, err := s.connect(ctx, connection)
			results[i].Version = version
			if err != nil {
				results[i].Error = appError(err, connection.secrets())
				if errors.Is(err, jellyfin.ErrCleartext) {
					results[i].Code = jellyfin.CleartextCode
				}
			} else {
				results[i].OK = true
			}
		})
	}
	group.Wait()
	sort.Slice(results, func(i, j int) bool { return results[i].App < results[j].App })
	writeJSON(w, http.StatusOK, struct {
		Results []connectionTest `json:"results"`
	}{results})
}

func (s *Service) handlePreview(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Connections []Connection `json:"connections"`
	}
	if !decodeBody(w, r, &input, previewBodyBytes) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	view, err := s.Preview(ctx, input.Connections)
	if err != nil {
		respond(w, 0, nil, sanitizeErr(err, connectSecrets(input.Connections)))
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Service) handlePlan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || len(id) > 128 {
		respond(w, 0, nil, ErrNotFound)
		return
	}
	plan, err := s.load(r.Context(), id)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	view, err := s.view(r.Context(), plan)
	respond(w, http.StatusOK, view, err)
}

func (s *Service) handleApply(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || len(id) > 128 {
		respond(w, 0, nil, ErrNotFound)
		return
	}
	var input ApplyInput
	if !decodeBody(w, r, &input, applyBodyBytes) {
		return
	}
	for _, roots := range []*map[string]string{&input.MoviesRoots, &input.TVRoots, &input.MusicRoots, &input.TorrentRoots, &input.Profiles, &input.MusicProfiles} {
		if *roots == nil {
			*roots = map[string]string{}
		}
	}
	result, err := s.Apply(r.Context(), id, input)
	if errors.Is(err, errJellyfinPermission) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": err.Error(), "code": "permission_denied", "permission": auth.PermUsersManage,
		})
		return
	}
	if err != nil {
		respond(w, 0, nil, sanitizeErr(err, applySecrets(input)))
		return
	}
	writeJSON(w, http.StatusOK, result)
}
