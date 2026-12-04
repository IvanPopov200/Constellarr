package trackerworker

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestReleaseWorkerRestart(t *testing.T) {
	binary := os.Getenv("TEST_PROWLARR_BINARY")
	if binary == "" {
		t.Skip("set TEST_PROWLARR_BINARY to exercise an upstream release")
	}
	port, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRACKER_WORKER_PORT", strconv.Itoa(port.Addr().(*net.TCPAddr).Port))
	port.Close()
	t.Setenv("PROWLARR_BINARY", binary)
	dir := t.TempDir()
	var firstURL, firstKey string
	for i := 0; i < 2; i++ {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			c, err := Start(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			var status struct{ AppName string }
			for {
				err = c.Do(ctx, "GET", "/api/v1/system/status", nil, &status)
				if err == nil {
					break
				}
				if ctx.Err() != nil {
					t.Fatalf("worker readiness: %v", err)
				}
				time.Sleep(150 * time.Millisecond)
			}
			if status.AppName != "Prowlarr" {
				t.Fatal("unexpected worker identity")
			}
			if i == 0 {
				var schemas []json.RawMessage
				if err := c.Do(ctx, "GET", "/api/v1/indexer/schema", nil, &schemas); err != nil || len(schemas) == 0 {
					t.Fatalf("worker schemas: %v", err)
				}
				firstURL, firstKey = c.Torznab(1)
			} else if u, k := c.Torznab(1); u != firstURL || k != firstKey {
				t.Fatal("installation changed feed credentials after restart")
			}
			res, err := c.HTTPClient().Get(c.base + "/api/v1/indexer")
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != 401 {
				t.Fatalf("unauthenticated worker status %d", res.StatusCode)
			}
		}()
	}
}
