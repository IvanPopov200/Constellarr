package operations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Status combines failing connections, low folders and firing alerts into one state and lists every connection's last result.
func TestStatusReportsHealthConnectionsAndStorage(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{MonitorInterval: time.Hour})
	ctx := context.Background()
	library := t.TempDir()
	if _, err := pool.Exec(ctx, `INSERT INTO movie_config (id, data) VALUES (true, json_object('rootFolders', json_array(json_object('id', 'a', 'path', ?1))))
		ON CONFLICT (id) DO UPDATE SET data = excluded.data`, library); err != nil {
		t.Fatalf("configure movie root folder: %v", err)
	}
	// A quiet low-space rule keeps the first check independent of the test machine's free space.
	setLowSpace(t, service, ctx, severityWarning, 0)
	reporter.Store(service)
	t.Cleanup(func() { reporter.CompareAndSwap(service, nil) })
	ReportProvider("indexer", "NZBGeek", errors.New("NZBGeek: the API key was rejected"))
	ReportProvider("metadata", "OMDb", nil)

	status := fetchStatus(t, service, ctx)
	if status.Health.State != "degraded" || !slices.ContainsFunc(status.Health.Reasons, func(reason string) bool { return strings.HasPrefix(reason, "NZBGeek is failing") }) {
		t.Fatalf("health with a failing indexer = %+v", status.Health)
	}
	if len(status.Connections) != 2 || status.Connections[0].Name != "NZBGeek" || status.Connections[0].OK || status.Connections[1].Name != "OMDb" || !status.Connections[1].OK {
		t.Fatalf("connections = %+v", status.Connections)
	}
	labels := []string{}
	for _, path := range status.Storage.Paths {
		labels = append(labels, path.Label)
		if !path.Known || path.Low || path.TotalBytes <= 0 {
			t.Fatalf("storage path %+v should be inspected and above the quiet threshold", path)
		}
	}
	if !slices.Equal(labels, []string{"Data", "Downloads", "Movies"}) || status.Storage.Paths[2].Path != library {
		t.Fatalf("storage paths = %+v", status.Storage.Paths)
	}

	ReportProvider("indexer", "NZBGeek", nil)
	setLowSpace(t, service, ctx, severityCritical, 1<<62)
	status = fetchStatus(t, service, ctx)
	if status.Health.State != "failing" || len(status.Providers) != 0 || !status.Connections[0].OK {
		t.Fatalf("health after recovery with a critical low-space alert = %+v, providers %+v", status.Health, status.Providers)
	}
	if !slices.ContainsFunc(status.Storage.Paths, func(path PathStorage) bool { return path.Label == "Movies" && path.Low }) {
		t.Fatalf("library folder below the threshold is not flagged: %+v", status.Storage.Paths)
	}
}

func setLowSpace(t *testing.T, service *Service, ctx context.Context, severity string, minimumFree int64) {
	t.Helper()
	rule := alertRule{name: "filesystem_low_space", enabled: true, severity: severity, thresholds: alertThresholds{MinimumFreeBytes: int64Pointer(minimumFree), MinimumFreePercent: floatPointer(0)}}
	if err := service.saveRules(ctx, []alertRule{rule}); err != nil {
		t.Fatalf("save rules: %v", err)
	}
	reloadRules(t, service, ctx)
}

func fetchStatus(t *testing.T, service *Service, ctx context.Context) statusView {
	t.Helper()
	service.collect(ctx)
	mux := http.NewServeMux()
	service.Register(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/operations/status", nil))
	var status statusView
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || response.Code != http.StatusOK {
		t.Fatalf("status %d: %v (%s)", response.Code, err, response.Body.String())
	}
	return status
}

// About reports the build, database and folders, including the newest backup.
func TestAboutReportsBuildAndDatabase(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{MonitorInterval: time.Hour})
	backup, err := service.CreateBackup(context.Background(), "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/operations/about", nil))
	var about aboutView
	if err := json.Unmarshal(response.Body.Bytes(), &about); err != nil || response.Code != http.StatusOK {
		t.Fatalf("about %d: %v (%s)", response.Code, err, response.Body.String())
	}
	if about.Version != Version || about.GoVersion == "" || about.SQLiteVersion == "" || about.SchemaVersion < 34 || about.DatabaseBytes <= 0 {
		t.Fatalf("about = %+v", about)
	}
	if about.DatabasePath != pool.Path() || about.ConfigDir != filepath.Dir(pool.Path()) || about.LastBackupAt == nil || !about.LastBackupAt.Equal(backup.CreatedAt) {
		t.Fatalf("about database and folders = %+v, backup %s", about, backup.CreatedAt)
	}
}
