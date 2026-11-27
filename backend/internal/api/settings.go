package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

const maxSettingsBytes = 64 << 10

type indexerView struct {
	ID               string                  `json:"id"`
	Name             string                  `json:"name"`
	URL              string                  `json:"url"`
	APIKeyConfigured bool                    `json:"apiKeyConfigured"`
	Enabled          bool                    `json:"enabled"`
	Categories       []int                   `json:"categories"`
	Status           downloads.IndexerStatus `json:"status"`
}

type serverView struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Host               string `json:"host"`
	Port               int    `json:"port"`
	TLS                bool   `json:"tls"`
	Username           string `json:"username"`
	PasswordConfigured bool   `json:"passwordConfigured"`
	Connections        int    `json:"connections"`
	Backup             bool   `json:"backup"`
	Enabled            bool   `json:"enabled"`
}

type settingsResponse struct {
	Indexers []indexerView `json:"indexers"`
	Servers  []serverView  `json:"servers"`
	Storage  struct {
		Directory string `json:"directory"`
	} `json:"storage"`
}

type source struct {
	Name        string `json:"name"`
	Configured  bool   `json:"configured"`
	Host        string `json:"host,omitempty"`
	Port        int    `json:"port,omitempty"`
	Connections int    `json:"connections,omitempty"`
}

type testResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func settingsView(m *downloads.Manager) settingsResponse {
	cfg := m.Config()
	view := settingsResponse{Indexers: []indexerView{}, Servers: []serverView{}}
	for _, item := range cfg.Indexers {
		view.Indexers = append(view.Indexers, indexerView{
			ID: item.ID, Name: item.Name, URL: item.URL, APIKeyConfigured: item.APIKey != "",
			Enabled: item.Enabled, Categories: append([]int{}, item.Categories...), Status: m.IndexerStatus(item.ID),
		})
	}
	for _, s := range cfg.Usenet.Servers {
		view.Servers = append(view.Servers, serverView{
			ID: s.ID, Name: s.Name, Host: s.Host, Port: s.Port, TLS: s.TLS, Username: s.Username,
			PasswordConfigured: s.Password != "", Connections: s.Connections, Backup: s.Backup, Enabled: s.Enabled,
		})
	}
	view.Storage.Directory = cfg.Directory
	return view
}

// decodeOne reads exactly one JSON value; an empty body leaves input unchanged when allowEmpty is set.
func decodeOne(w http.ResponseWriter, r *http.Request, input any, allowEmpty bool) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSettingsBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil && !(allowEmpty && errors.Is(err, io.EOF)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid settings request"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send one settings request"})
		return false
	}
	return true
}

func outcome(err error) *testResult {
	if err != nil {
		return &testResult{Error: err.Error()}
	}
	return &testResult{OK: true}
}

// reportIndexerFailures names the indexers that failed or were skipped in X-Indexer-Failures, a URL-encoded JSON array.
func reportIndexerFailures(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, failures := downloads.TrackIndexerFailures(r.Context())
		next(&failureWriter{w, failures}, r.WithContext(ctx))
	}
}

type failureWriter struct {
	http.ResponseWriter
	failures func() []downloads.IndexerFailure
}

func (w *failureWriter) WriteHeader(status int) {
	if failures := w.failures(); len(failures) > 0 && status < 300 {
		body, _ := json.Marshal(failures)
		w.Header().Set("X-Indexer-Failures", url.PathEscape(string(body)))
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *failureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func registerSettings(mux *http.ServeMux, m *downloads.Manager) {
	mux.HandleFunc("GET /api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, settingsView(m))
	})
	mux.HandleFunc("PUT /api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		// Inputs use the stored shapes; secrets are write-only and a blank one keeps the saved value of the same id.
		var input struct {
			Indexers []downloads.Indexer `json:"indexers"`
			Servers  []usenet.Server     `json:"servers"`
		}
		if !decodeOne(w, r, &input, false) {
			return
		}
		if err := m.UpdateSettings(r.Context(), downloads.SettingsUpdate{Indexers: input.Indexers, Servers: input.Servers}); err != nil {
			respond(w, 0, nil, err)
			return
		}
		writeJSON(w, http.StatusOK, settingsView(m))
	})
	mux.HandleFunc("GET /api/v1/sources", func(w http.ResponseWriter, r *http.Request) {
		cfg := m.Config()
		indexer := source{Name: "Usenet indexer", Configured: cfg.APIKey != ""}
		usenet := source{Name: "Usenet"}
		for _, item := range cfg.Indexers {
			if item.Enabled && item.APIKey != "" {
				indexer.Name = item.Name
				break
			}
		}
		for _, s := range cfg.Usenet.Servers {
			if s.Enabled && !s.Backup {
				usenet = source{Name: s.Name, Configured: true, Host: s.Host, Port: s.Port, Connections: s.Connections}
				break
			}
		}
		writeJSON(w, http.StatusOK, struct {
			Indexer source `json:"indexer"`
			Usenet  source `json:"usenet"`
		}{indexer, usenet})
	})
	// Without a body every enabled saved source is tested; with an indexer or server, only those submitted values are.
	mux.HandleFunc("POST /api/v1/sources/test", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Indexer *downloads.Indexer `json:"indexer"`
			Server  *usenet.Server     `json:"server"`
		}
		if !decodeOne(w, r, &input, true) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		var result struct {
			Indexer *testResult `json:"indexer,omitempty"`
			Usenet  *testResult `json:"usenet,omitempty"`
		}
		var tests sync.WaitGroup
		switch {
		case input.Indexer != nil || input.Server != nil:
			if input.Indexer != nil {
				tests.Go(func() { result.Indexer = outcome(m.TestIndexer(ctx, *input.Indexer)) })
			}
			if input.Server != nil {
				tests.Go(func() { result.Usenet = outcome(m.TestServer(ctx, *input.Server)) })
			}
		default:
			tests.Go(func() { result.Indexer = outcome(m.TestIndexers(ctx)) })
			tests.Go(func() { result.Usenet = outcome(m.TestServers(ctx)) })
		}
		tests.Wait()
		writeJSON(w, http.StatusOK, result)
	})
}
