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

// ReportIndexerFailures names the indexers that failed or were skipped in X-Indexer-Failures, a URL-encoded JSON array.
// A clean search sends an empty array, so clients can clear the notice an earlier search left.
func ReportIndexerFailures(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, failures := TrackIndexerFailures(r.Context())
		next(&failureWriter{w, failures}, r.WithContext(ctx))
	}
}

type failureWriter struct {
	http.ResponseWriter
	failures func() []IndexerFailure
}

func (w *failureWriter) WriteHeader(status int) {
	body, _ := json.Marshal(append([]IndexerFailure{}, w.failures()...))
	w.Header().Set("X-Indexer-Failures", url.PathEscape(string(body)))
	w.ResponseWriter.WriteHeader(status)
}

func (w *failureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
