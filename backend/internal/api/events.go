package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

var (
	keepAlive = 20 * time.Second
	// How often an open stream confirms its session or token still exists and refreshes its permissions.
	recheck = 5 * time.Second
	// Requests are left out: the discovery module publishes each request change itself, with its ID.
	hinted = []string{events.Downloads, events.Torrents, events.Movies, events.TV, events.Music, events.Subtitles}
)

func registerEvents(mux *http.ServeMux, authenticate func(*http.Request) (auth.Principal, error)) {
	mux.HandleFunc("GET /api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		principal, ok := auth.FromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		client := events.Subscribe()
		defer client.Close()
		control := http.NewResponseController(w)
		// The server's request timeouts would otherwise end every stream within a minute.
		_ = control.SetReadDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		write := func(format string, args ...any) bool {
			_ = control.SetWriteDeadline(time.Now().Add(keepAlive))
			_, err := fmt.Fprintf(w, format, args...)
			return err == nil && control.Flush() == nil
		}
		ping, check := time.NewTicker(keepAlive), time.NewTicker(recheck)
		defer ping.Stop()
		defer check.Stop()
		for ok = write(": connected\n\n"); ok; {
			select {
			case <-r.Context().Done():
				return
			case <-client.Done:
				return
			case <-ping.C:
				ok = write(": keep-alive\n\n")
			case <-check.C:
				current, err := authenticate(r)
				if errors.Is(err, auth.ErrUnauthenticated) {
					write("event: %s\ndata: {}\n\n", events.SignedOut)
					return
				}
				// A lookup that could not run says nothing about the credential, so the stream keeps its last permissions.
				if err == nil && (!slices.Equal(current.Permissions, principal.Permissions) || !slices.Equal(current.Roles, principal.Roles)) {
					principal = current
					ok = write("event: %s\ndata: {}\n\n", events.Account)
				}
			case <-client.Behind:
				for len(client.Events) > 0 {
					<-client.Events
				}
				ok = write("event: %s\ndata: {}\n\n", events.Resync)
			case event := <-client.Events:
				if permission, known := auth.EventPermissions[event.Topic]; known && principal.Can(permission) {
					if event.Topic == events.Recommendations {
						owner, ok := event.Data.(events.Item)
						if !ok || owner.ID == "" || owner.ID != principal.UserID {
							continue
						}
						event.Data = events.Item{}
					}
					data, _ := json.Marshal(event.Data)
					ok = write("event: %s\ndata: %s\n\n", event.Topic, data)
				}
			}
		}
	})
}

// publishChanges hints the topic and item a successful write touched, whichever client made it.
func publishChanges(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		recorder := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		// The mux records the matched pattern, such as "POST /api/v1/movies/{id}", on the request it was given.
		parts := strings.Split(r.Pattern, "/")
		if recorder.status < 300 && len(parts) > 3 && parts[1] == "api" && slices.Contains(hinted, parts[3]) {
			events.Publish(parts[3], r.PathValue("id"))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
