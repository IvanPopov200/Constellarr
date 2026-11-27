package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// Reloads must reuse hashed assets, revalidate index.html, and receive text compressed.
func TestSPACachingAndCompression(t *testing.T) {
	script := strings.Repeat("console.log('constellarr');\n", 200)
	handler := newSPA(fstest.MapFS{
		"index.html":                 {Data: []byte("<!doctype html><title>Constellarr</title>")},
		"assets/index-abc123.js":     {Data: []byte(script)},
		"fonts/Inter-Variable.woff2": {Data: []byte("wOF2")},
	})
	get := func(target string, headers map[string]string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		for name, value := range headers {
			request.Header.Set(name, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	asset := get("/assets/index-abc123.js", map[string]string{"Accept-Encoding": "br, gzip"})
	if asset.Code != http.StatusOK || asset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || asset.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("hashed asset: status %d, headers %v", asset.Code, asset.Header())
	}
	reader, err := gzip.NewReader(asset.Body)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(reader); string(body) != script || !strings.HasPrefix(asset.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("gzipped asset did not decode to the script (content type %q)", asset.Header().Get("Content-Type"))
	}
	if plain := get("/assets/index-abc123.js", nil); plain.Body.String() != script || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("ETag") == asset.Header().Get("ETag") {
		t.Fatalf("uncompressed asset: headers %v", plain.Header())
	}

	for _, target := range []string{"/", "/movies"} {
		page := get(target, nil)
		if page.Code != http.StatusOK || page.Header().Get("Cache-Control") != "no-cache" || page.Header().Get("ETag") == "" {
			t.Fatalf("%s: status %d, headers %v", target, page.Code, page.Header())
		}
		if again := get(target, map[string]string{"If-None-Match": page.Header().Get("ETag")}); again.Code != http.StatusNotModified {
			t.Fatalf("%s revalidation: status %d, want 304", target, again.Code)
		}
	}
	if font := get("/fonts/Inter-Variable.woff2", map[string]string{"Accept-Encoding": "gzip"}); font.Header().Get("Content-Encoding") != "" || font.Header().Get("ETag") == "" {
		t.Fatalf("font: headers %v", font.Header())
	}
	if missing := get("/assets/gone-123.js", nil); missing.Code != http.StatusNotFound {
		t.Fatalf("missing asset: status %d, want 404", missing.Code)
	}
}
