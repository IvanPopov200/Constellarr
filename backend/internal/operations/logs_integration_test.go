package operations

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
)

func TestLogsAPIFilterConfigAndDownload(t *testing.T) {
	pool := testPool(t, true)
	logDir := t.TempDir()
	store, err := applog.Open(applog.Options{Dir: logDir, Level: slog.LevelInfo, Stderr: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("applog.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	prev := slog.Default()
	slog.SetDefault(store.Logger())
	t.Cleanup(func() { slog.SetDefault(prev) })

	service := newTestService(t, pool, Options{MonitorInterval: time.Hour, Logs: store})
	mux := http.NewServeMux()
	service.Register(mux)

	applog.New("usenet").Warn("segment missing", "missing", 3)
	applog.New("media").Debug("hidden until debug enabled")

	// Update config live via PUT and verify persistence across reloads.
	body := `{"level":"debug","maxFileSizeMb":25,"retentionFiles":8,"retentionDays":30}`
	put := httptest.NewRecorder()
	mux.ServeHTTP(put, httptest.NewRequest(http.MethodPut, "/api/v1/operations/logs/config", strings.NewReader(body)))
	if put.Code != http.StatusOK {
		t.Fatalf("PUT logs/config = %d: %s", put.Code, put.Body.String())
	}
	applog.New("media").Debug("visible after debug enabled", "set", "movie.par2")

	// Query filtered by component and search text.
	get := httptest.NewRecorder()
	mux.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/v1/operations/logs?component=media&q=movie.par2", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET logs = %d: %s", get.Code, get.Body.String())
	}
	var view logsView
	if err := json.Unmarshal(get.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode logsView: %v", err)
	}
	if view.Config.Level != "debug" || view.Config.MaxFileSizeMB != 25 || view.Config.RetentionFiles != 8 || view.Config.RetentionDays != 30 {
		t.Fatalf("unexpected config = %+v", view.Config)
	}
	if view.FileCount < 1 || view.DiskBytes <= 0 {
		t.Fatalf("expected non-zero disk stats: count=%d bytes=%d", view.FileCount, view.DiskBytes)
	}
	if len(view.Entries) != 1 || view.Entries[0].Message != "visible after debug enabled" {
		t.Fatalf("filtered entries = %+v", view.Entries)
	}

	// Download export streams plain text.
	dl := httptest.NewRecorder()
	mux.ServeHTTP(dl, httptest.NewRequest(http.MethodGet, "/api/v1/operations/logs/download", nil))
	if dl.Code != http.StatusOK || !strings.Contains(dl.Body.String(), "segment missing") || !strings.Contains(dl.Body.String(), "visible after debug enabled") {
		t.Fatalf("download = %d, body = %s", dl.Code, dl.Body.String())
	}

	// Invalid retention input is rejected cleanly.
	bad := httptest.NewRecorder()
	mux.ServeHTTP(bad, httptest.NewRequest(http.MethodPut, "/api/v1/operations/logs/config", strings.NewReader(`{"level":"info","maxFileSizeMb":0,"retentionFiles":5,"retentionDays":7}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid config status = %d, want 400", bad.Code)
	}

	// Reinitializing operations loads saved level & retention from DB.
	store.SetLevel(slog.LevelError)
	reloaded := newTestService(t, pool, Options{MonitorInterval: time.Hour, Logs: store})
	if got := reloaded.logConfigSnapshot(); got.Level != "debug" || got.RetentionDays != 30 {
		t.Fatalf("reloaded config = %+v", got)
	}
	if store.Level() != slog.LevelDebug {
		t.Fatalf("store level after reload = %v, want debug", store.Level())
	}
}

func TestWrapHTTPDowngradesClientCanceledBadGateway(t *testing.T) {
	pool := testPool(t, true)
	store, err := applog.Open(applog.Options{Dir: t.TempDir(), Level: slog.LevelDebug, Stderr: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("applog.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	prev := slog.Default()
	slog.SetDefault(store.Logger())
	t.Cleanup(func() { slog.SetDefault(prev) })

	service := newTestService(t, pool, Options{MonitorInterval: time.Hour, Logs: store})
	wrapped := service.WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/downloads", nil).WithContext(ctx)
	wrapped.ServeHTTP(httptest.NewRecorder(), req)

	if got := service.metrics.requests[reqKey{method: http.MethodGet, code: "499"}]; got != 1 {
		t.Fatalf("499 request count = %d, want 1", got)
	}
	if got := service.metrics.requests[reqKey{method: http.MethodGet, code: "502"}]; got != 0 {
		t.Fatalf("client-canceled request counted as 502: %d", got)
	}
	errLevel := slog.LevelError
	entries, _ := store.Query(applog.Filter{MinLevel: &errLevel, Limit: 10})
	if len(entries) != 0 {
		t.Fatalf("client-canceled request logged error entries: %+v", entries)
	}
}
