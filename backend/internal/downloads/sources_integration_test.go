package downloads_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

// Single-source settings saved before multiple indexers and servers must survive the upgrade with their secrets.
func TestUpgradeMovesSingleSourceSettingsIntoLists(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	files, err := filepath.Glob("migrations/0*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for version := 1; version <= 18; version++ {
		body, err := os.ReadFile(files[version-1])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(body)); err != nil {
			t.Fatalf("migration %d: %v", version, err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (indexer_url, indexer_api_key, usenet_host, usenet_port, usenet_username,
		usenet_password, usenet_connections, usenet_fallback_hosts)
		VALUES ('https://api.nzbgeek.info/api', 'legacy-key', 'news.example', 443, 'legacy-user', 'legacy-pass', 20, '["eu.example"]')`); err != nil {
		t.Fatal(err)
	}

	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir(), IndexerURL: "https://env.example/api", APIKey: "env-key"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	cfg := manager.Config()
	indexers := fmt.Sprintf("%+v", cfg.Indexers)
	if indexers != "[{ID:default Name:nzbgeek.info URL:https://api.nzbgeek.info/api APIKey:legacy-key Enabled:true Categories:[]}]" {
		t.Fatalf("migrated indexers = %s", indexers)
	}
	servers := fmt.Sprintf("%+v", cfg.Usenet.Servers)
	want := "[{ID:default Name:news.example Host:news.example Port:443 TLS:true Username:legacy-user Password:legacy-pass Connections:20 Backup:false Enabled:true} " +
		"{ID:fallback1 Name:eu.example Host:eu.example Port:443 TLS:true Username:legacy-user Password:legacy-pass Connections:20 Backup:true Enabled:true}]"
	if servers != want {
		t.Fatalf("migrated servers = %s", servers)
	}
}
