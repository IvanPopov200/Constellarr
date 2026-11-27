package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// spaFile is one embedded asset with its validator and, for text, a gzip copy made once at startup.
type spaFile struct {
	body, gzipped []byte
	etag          string
}

type spaHandler struct {
	files map[string]spaFile
	ready bool
}

var compressible = map[string]bool{".html": true, ".js": true, ".css": true, ".svg": true, ".json": true, ".txt": true, ".webmanifest": true}

func newSPA(files fs.FS) *spaHandler {
	h := &spaHandler{files: map[string]spaFile{}}
	_ = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		file := spaFile{body: body, etag: hex.EncodeToString(sum[:12])}
		if compressible[path.Ext(name)] {
			var buffer bytes.Buffer
			writer, _ := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
			_, _ = writer.Write(body)
			if writer.Close() == nil && buffer.Len() < len(body) {
				file.gzipped = buffer.Bytes()
			}
		}
		h.files[name] = file
		return nil
	})
	_, h.ready = h.files["index.html"]
	return h
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.ready {
		http.Error(w, "frontend assets are not built: run \"npm run build\" in frontend/, or use the Vite dev server", http.StatusServiceUnavailable)
		return
	}

	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	file, ok := h.files[name]
	if !ok {
		if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
		file = h.files[name]
	}
	header := w.Header()
	switch {
	case strings.HasPrefix(name, "assets/"):
		// Vite puts a content hash in every assets/ name, so a deploy never reuses one.
		header.Set("Cache-Control", "public, max-age=31536000, immutable")
	case name == "index.html":
		header.Set("Cache-Control", "no-cache")
	default:
		header.Set("Cache-Control", "public, max-age=604800")
	}
	body, etag := file.body, file.etag
	if file.gzipped != nil {
		header.Add("Vary", "Accept-Encoding")
		if acceptsGzip(r.Header.Get("Accept-Encoding")) {
			body, etag = file.gzipped, etag+"-gz"
			header.Set("Content-Encoding", "gzip")
		}
	}
	header.Set("ETag", `"`+etag+`"`)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
}

func acceptsGzip(accept string) bool {
	for _, part := range strings.Split(accept, ",") {
		coding, params, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			return strings.ReplaceAll(params, " ", "") != "q=0"
		}
	}
	return false
}
