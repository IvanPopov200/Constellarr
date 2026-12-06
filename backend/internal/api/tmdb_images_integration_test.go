package api_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
)

func TestTMDBImagesUseTheLocalPosterCache(t *testing.T) {
	clearProviderEnvironment(t)
	pool, manager, _, handler := movieEnvironment(t, downloads.Config{Directory: t.TempDir()})
	image := encodedImage(t, "png")
	cdn := newProviderServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/w342/poster.png" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(image)
	})
	t.Setenv("TMDB_IMAGE_URL", cdn.URL)

	for _, invalid := range []string{"/api/v1/tmdb-image/w9999/poster.png", "/api/v1/tmdb-image/w342/poster.svg", "/api/v1/tmdb-image/w342/..%2Fsecret.png"} {
		if status, raw := request(t, handler, http.MethodGet, invalid, "", nil); status != http.StatusBadRequest {
			t.Fatalf("GET %s: status %d, body %s; want 400", invalid, status, raw)
		}
	}
	for range 2 {
		response := movieRequest(t, handler, http.MethodGet, "/api/v1/tmdb-image/w342/poster.png", "", nil)
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" || !bytes.Equal(response.Body.Bytes(), image) {
			t.Fatalf("TMDB image: status %d, type %q, %d bytes", response.Code, response.Header().Get("Content-Type"), response.Body.Len())
		}
	}
	if cdn.count() != 1 {
		t.Fatalf("CDN requests = %d; want one download, then the cached copy", cdn.count())
	}
	if status, _ := request(t, handler, http.MethodGet, "/api/v1/tmdb-image/w342/missing.png", "", nil); status != http.StatusBadGateway {
		t.Fatalf("missing TMDB image: status %d; want 502", status)
	}

	// Images older than TMDB's six-month limit are deleted and fetched again.
	cached := filepath.Join(manager.Config().Directory, "posters", "tmdb-w342-poster.png")
	old := time.Now().Add(-metadata.TMDBMaxAge - time.Hour)
	if err := os.Chtimes(cached, old, old); err != nil {
		t.Fatalf("age cached image: %v", err)
	}
	if err := metadata.PruneTMDB(t.Context(), pool, filepath.Dir(cached)); err != nil {
		t.Fatalf("PruneTMDB: %v", err)
	}
	if _, err := os.Stat(cached); !os.IsNotExist(err) {
		t.Fatalf("expired TMDB image still cached: %v", err)
	}
}
