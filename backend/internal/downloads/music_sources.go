package downloads

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
)

// SearchMusic asks every enabled indexer with audio categories; music runs its torrent search on its own.
func (m *Manager) SearchMusic(ctx context.Context, artist, album, query string, year int) ([]indexer.Release, error) {
	return m.searchIndexers(ctx, musicCategory, func(client *indexer.Client) ([]indexer.Release, error) {
		return client.SearchMusic(ctx, artist, album, query, year)
	})
}

func (m *Manager) RSSMusic(ctx context.Context) ([]indexer.Release, error) {
	return m.searchIndexers(ctx, musicCategory, func(client *indexer.Client) ([]indexer.Release, error) { return client.RSSMusic(ctx) })
}

// ReportIndexerFailures names failed or skipped indexers in X-Indexer-Failures, a URL-encoded JSON array that is empty after a clean search,
// and the enabled indexers whose categories the search did not cover in X-Indexers-Not-Asked, so clients keep their earlier failures.
func ReportIndexerFailures(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		log := &failureLog{asked: map[string]bool{}, response: http.NewResponseController(w)}
		next(&failureWriter{w, log}, r.WithContext(context.WithValue(r.Context(), failureLogKey{}, log)))
	}
}

type failureWriter struct {
	http.ResponseWriter
	log *failureLog
}

func (w *failureWriter) WriteHeader(status int) {
	failures, notAsked := w.log.read()
	for name, list := range map[string]any{"X-Indexer-Failures": append([]IndexerFailure{}, failures...), "X-Indexers-Not-Asked": notAsked} {
		body, _ := json.Marshal(list)
		w.Header().Set(name, url.PathEscape(string(body)))
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *failureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
