package operations

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
)

const (
	slowRequestThreshold    = 2 * time.Second
	statusClientClosedAbort = 499
)

var httpLog = applog.New("http")

// WrapHTTP records request counts, status codes, durations and structured request logs.
func (s *Service) WrapHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		s.metrics.startRequest()
		defer func() {
			duration := time.Since(started)
			s.metrics.finishRequest()
			status := recorder.status
			// Client-aborted polls cancel the request context and should not count as server 5xx failures.
			if status >= http.StatusInternalServerError && errors.Is(r.Context().Err(), context.Canceled) {
				status = statusClientClosedAbort
			}
			s.metrics.observeRequest(r.Method, status, duration)
			logHTTPRequest(r.Method, r.URL.Path, status, duration)
		}()
		next.ServeHTTP(recorder, r)
	})
}

func logHTTPRequest(method, path string, status int, duration time.Duration) {
	ms := duration.Milliseconds()
	switch {
	case status >= http.StatusInternalServerError:
		httpLog.Error("HTTP request failed", "method", method, "path", path, "status", status, "duration_ms", ms)
	case duration >= slowRequestThreshold && path != "/api/v1/events" && !strings.HasSuffix(path, "/download"):
		httpLog.Warn("slow HTTP request", "method", method, "path", path, "status", status, "duration_ms", ms)
	case strings.HasPrefix(path, "/api/") && path != "/api/v1/events" && path != "/api/v1/operations/logs":
		httpLog.Debug("HTTP request", "method", method, "path", path, "status", status, "duration_ms", ms)
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.wrote {
		r.wrote = true
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(body []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(body)
}

// Unwrap lets http.ResponseController reach streaming and deadline methods.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
