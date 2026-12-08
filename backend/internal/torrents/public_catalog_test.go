package torrents

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/cardigann"
)

func TestPublicCatalogReturnsDirectPublicEntriesOnly(t *testing.T) {
	defs := map[string]string{
		"internetarchive": `
id: internetarchive
name: Internet Archive
description: Public library
language: en-US
type: public
links:
  - https://archive.org/
caps:
  categories:
    video: TV/HD
  categorymappings:
    - {id: 1, cat: Movies/HD}
    - {id: 2, cat: Movies/SD}
    - {id: 3, cat: TV}
search:
  paths:
    - path: search
  rows:
    selector: tr
  fields:
    title:
      selector: td
`,
		"example": `
id: example
name: Example
type: public
links:
  - https://example.invalid/
search:
  paths:
    - path: search
  rows:
    selector: tr
  fields:
    title:
      selector: td
`,
		"private-site": `
id: private-site
name: Private Site
type: private
links:
  - https://private.invalid/
search:
  paths:
    - path: search
  rows:
    selector: tr
  fields:
    title:
      selector: td
`,
	}
	bundle, err := cardigann.EncodeBundleGzip(defs)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bundle)
	}))
	defer srv.Close()

	cat := cardigann.NewCatalog(cardigann.CatalogOptions{
		DataDir:    t.TempDir(),
		BundleURL:  srv.URL + "/bundle.json.gz",
		HTTPClient: srv.Client(),
	})
	service := &Service{definitions: cat}
	mux := http.NewServeMux()
	service.Register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/torrent-sources/catalog", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var catalog publicCatalog
	if err := json.Unmarshal(rec.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.Stale || len(catalog.Entries) != 2 {
		t.Fatalf("public catalog = %+v", catalog)
	}
	if catalog.Entries[0].ID != "example" || !catalog.Entries[0].Direct || catalog.Entries[0].Categories == nil {
		t.Fatalf("example = %+v", catalog.Entries[0])
	}
	archive := catalog.Entries[1]
	if archive.ID != "internetarchive" || !archive.Direct || archive.Website != "https://archive.org/" || archive.Language != "en-US" || archive.Description != "Public library" || !slices.Equal(archive.Categories, []string{"Movies", "TV"}) {
		t.Fatalf("Internet Archive = %+v", archive)
	}
}
