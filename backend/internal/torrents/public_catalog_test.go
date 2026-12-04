package torrents

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPublicCatalogUsesOnlyPublicTorrentMetadataAndCachesRefreshes(t *testing.T) {
	const definitions = `[
		{"id":"internetarchive","name":"Internet Archive","protocol":"torrent","type":"public","description":"Public library","language":"en-US","links":["javascript:void(0)","https://archive.org/"],"caps":{"categories":{"video":"TV/HD"},"categorymappings":[{"cat":"Movies/HD"},{"cat":"Movies/SD"},{"cat":"TV"}]}},
		{"id":"example","name":"Example","protocol":"torrent","type":"public"},
		{"id":"example","name":"Duplicate","protocol":"torrent","type":"public"},
		{"id":"private","name":"Private","protocol":"torrent","type":"private"},
		{"id":"semi","name":"Semi","protocol":"torrent","type":"semi-private"},
		{"id":"usenet","name":"Usenet","protocol":"usenet","type":"public"}
	]`
	body := definitions
	calls := 0
	client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.String() != "https://indexers.prowlarr.com/master/12" {
			t.Fatalf("unexpected upstream %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	path := filepath.Join(t.TempDir(), ".public-indexers.json")
	var service *Service
	var mux *http.ServeMux
	restart := func() {
		service = &Service{httpClient: client, catalog: publicCatalogCache{path: path}}
		mux = http.NewServeMux()
		service.Register(mux)
	}
	restart()
	read := func(wantStatus int) publicCatalog {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/torrent-sources/catalog?url=https%3A%2F%2Fexample.invalid", nil))
		if rec.Code != wantStatus {
			t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var catalog publicCatalog
		if err := json.Unmarshal(rec.Body.Bytes(), &catalog); err != nil {
			t.Fatal(err)
		}
		return catalog
	}
	body = `[]`
	read(http.StatusBadGateway)
	read(http.StatusBadGateway)
	if calls != 1 {
		t.Fatalf("cold failure retried %d times", calls)
	}
	service.catalog.retryAt = time.Time{}
	body = definitions
	catalog := read(http.StatusOK)
	if catalog.Stale || len(catalog.Entries) != 2 || catalog.Entries[0].ID != "example" || catalog.Entries[0].Direct || catalog.Entries[0].Categories == nil {
		t.Fatalf("public catalog = %+v", catalog)
	}
	archive := catalog.Entries[1]
	if archive.ID != "internetarchive" || !archive.Direct || archive.Website != "https://archive.org/" || archive.Language != "en-US" || archive.Description != "Public library" || !slices.Equal(archive.Categories, []string{"Movies", "TV"}) {
		t.Fatalf("Internet Archive = %+v", archive)
	}
	body = `[{"id":`
	restart()
	if restored := read(http.StatusOK); restored.Stale || len(restored.Entries) != 2 || !restored.Entries[1].Direct {
		t.Fatalf("fresh snapshot after restart = %+v", restored)
	}
	if calls != 2 {
		t.Fatalf("fresh catalog made %d upstream calls", calls)
	}
	expired := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, expired, expired); err != nil {
		t.Fatal(err)
	}
	restart()
	for range 2 {
		stale := read(http.StatusOK)
		if !stale.Stale || len(stale.Entries) != 2 {
			t.Fatalf("failed refresh discarded valid catalog: %+v", stale)
		}
	}
	if calls != 3 {
		t.Fatalf("stale catalog made %d upstream calls", calls)
	}
	for _, invalid := range []string{`[{"id":"corrupt"}]`, strings.Repeat("x", maxSnapshotBytes+1)} {
		if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
			t.Fatal(err)
		}
		restart()
		read(http.StatusBadGateway)
	}
}
