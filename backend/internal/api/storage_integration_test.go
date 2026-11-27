package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

func TestDownloadStorageEndpoint(t *testing.T) {
	pool := testSchema(t)
	directory := t.TempDir()
	handler := api.New(pool, api.Services{Downloads: settingsManager(t, pool, downloads.Config{Directory: directory})})

	read := func(raw []byte) downloads.Storage {
		t.Helper()
		var storage downloads.Storage
		if err := json.Unmarshal(raw, &storage); err != nil {
			t.Fatalf("decode storage %s: %v", raw, err)
		}
		return storage
	}
	status, raw := request(t, handler, http.MethodGet, "/api/v1/downloads/storage", "", nil)
	if storage := read(raw); status != http.StatusOK || storage.Directory != directory || storage.RetentionHours != 0 ||
		storage.ReserveBytes != 1<<30 || storage.TotalBytes <= 0 || storage.Hold != "" {
		t.Fatalf("GET storage: status %d, body %s", status, raw)
	}

	status, raw = request(t, handler, http.MethodPut, "/api/v1/downloads/storage", `{"retentionHours":24,"reserveBytes":2147483648}`, nil)
	if storage := read(raw); status != http.StatusOK || storage.RetentionHours != 24 || storage.ReserveBytes != 2<<30 {
		t.Fatalf("PUT storage: status %d, body %s", status, raw)
	}
	for _, body := range []string{`{"retentionHours":-1,"reserveBytes":0}`, `{"retentionHours":1,"reserveBytes":0,"directory":"/srv"}`, `{}{}`, `{"retentionHours":1}`, `{"reserveBytes":0}`} {
		if status, raw := request(t, handler, http.MethodPut, "/api/v1/downloads/storage", body, nil); status != http.StatusBadRequest {
			t.Fatalf("PUT %s: status %d, body %s", body, status, raw)
		}
	}
	if _, raw = request(t, handler, http.MethodGet, "/api/v1/downloads/storage", "", nil); read(raw).RetentionHours != 24 {
		t.Fatalf("rejected updates changed the saved settings: %s", raw)
	}
}
