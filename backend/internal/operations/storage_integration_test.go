package operations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A download queue waiting for disk space fires the low-space alert and shows in System Health.
func TestDownloadSpaceHoldFiresLowSpaceAlert(t *testing.T) {
	pool := testPool(t, true)
	hold := "not enough disk space: 3.1 GB free, needs 8.4 GB"
	service := newTestService(t, pool, Options{MonitorInterval: time.Hour, DownloadSpace: func() (int64, string) { return 4096, hold }})
	ctx := context.Background()
	// Thresholds alone would never fire, so only the hold can.
	quiet := alertRule{name: "filesystem_low_space", enabled: true, severity: severityWarning, thresholds: alertThresholds{MinimumFreeBytes: int64Pointer(1), MinimumFreePercent: floatPointer(0)}}
	if err := service.saveRules(ctx, []alertRule{quiet}); err != nil {
		t.Fatalf("save rules: %v", err)
	}
	reloadRules(t, service, ctx)
	service.collect(ctx)
	if state := stateForName(service.statesSnapshot(), "filesystem_low_space"); !state.Firing || !strings.Contains(state.Message, "needs 8.4 GB") {
		t.Fatalf("low-space alert while downloads wait for space = %+v", state)
	}

	mux := http.NewServeMux()
	service.Register(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/operations/status", nil))
	var status statusView
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || status.Storage.DownloadBytes != 4096 || status.Storage.DownloadHold != hold {
		t.Fatalf("status storage = %+v, %v (%s)", status.Storage, err, response.Body.String())
	}
}
