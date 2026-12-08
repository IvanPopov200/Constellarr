package downloads

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

func TestSafeErrorUsesOperationSnapshot(t *testing.T) {
	used := Config{Indexers: []Indexer{{APIKey: "old-key"}}, Usenet: usenet.Config{Servers: []usenet.Server{{Username: "old-user", Password: "old-password"}}}}
	message := safeError(errors.New("transfer failed for old-key with old-user/old-password"), used)
	for _, secret := range []string{"old-key", "old-user", "old-password"} {
		if strings.Contains(message, secret) {
			t.Fatalf("operation error leaks %q: %s", secret, message)
		}
	}
	if !strings.Contains(message, "[redacted]") {
		t.Fatalf("redaction marker missing: %s", message)
	}
}

func TestConfigSnapshotDuringRuntimeSwap(t *testing.T) {
	manager := &Manager{cfg: Config{Usenet: usenet.Config{Servers: []usenet.Server{{Password: "first"}}}}}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if cfg := manager.Config(); cfg.Usenet.Servers[0].Password == "" {
					t.Error("Config returned an empty snapshot")
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 100; j++ {
			manager.configMu.Lock()
			manager.cfg.Usenet.Servers = []usenet.Server{{Password: fmt.Sprintf("secret-%d", j)}}
			manager.configMu.Unlock()
		}
	}()
	wg.Wait()
}

func TestMergeSettingsRejectsAndClearsMaskedPlaceholders(t *testing.T) {
	if _, err := mergeSettings(Config{}, SettingsUpdate{
		Indexers: []Indexer{{Name: "NZBGeek", URL: "https://api.nzbgeek.info/api", APIKey: "********", Enabled: true}},
	}); err == nil || !errors.Is(err, ErrInvalid) {
		t.Fatalf("masked indexer API key must be rejected, got %v", err)
	}
	if _, err := mergeSettings(Config{}, SettingsUpdate{
		Servers: []usenet.Server{{Name: "Frugal", Host: "news.example.com", Port: 563, TLS: true, Username: "u", Password: "**********", Connections: 8, Enabled: true}},
	}); err == nil || !errors.Is(err, ErrInvalid) {
		t.Fatalf("masked server password must be rejected, got %v", err)
	}

	polluted := Config{
		Indexers: []Indexer{{ID: "idx1", Name: "NZBGeek", URL: "https://api.nzbgeek.info/api", APIKey: "********", Enabled: true}},
		Usenet: usenet.Config{Servers: []usenet.Server{{
			ID: "srv1", Name: "Frugal", Host: "news.example.com", Port: 563, TLS: true, Username: "u", Password: "**********", Connections: 8, Enabled: true,
		}}},
	}
	merged, err := mergeSettings(polluted, SettingsUpdate{
		Indexers: []Indexer{{ID: "idx1", Name: "NZBGeek", URL: "https://api.nzbgeek.info/api", Enabled: false}},
		Servers:  []usenet.Server{{ID: "srv1", Name: "Frugal", Host: "news.example.com", Port: 563, TLS: true, Username: "u", Connections: 8, Enabled: false}},
	})
	if err != nil {
		t.Fatalf("clearing polluted masked secrets failed: %v", err)
	}
	if merged.Indexers[0].APIKey != "" || merged.Usenet.Servers[0].Password != "" {
		t.Fatalf("polluted masked secrets must not be preserved: %+v %+v", merged.Indexers[0], merged.Usenet.Servers[0])
	}
}
