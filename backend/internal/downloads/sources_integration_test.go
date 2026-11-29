package downloads_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

// upgradeFrom saves single-source settings with the migrations before 019, then lets New apply the rest.
func upgradeFrom(t *testing.T, row string) downloads.Config {
	t.Helper()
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
		usenet_password, usenet_connections, usenet_fallback_hosts) VALUES `+row); err != nil {
		t.Fatal(err)
	}
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir(), IndexerURL: "https://env.example/api", APIKey: "env-key"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return manager.Config()
}

// Single-source settings saved before multiple indexers and servers must survive the upgrade with their secrets.
func TestUpgradeMovesSingleSourceSettingsIntoLists(t *testing.T) {
	cfg := upgradeFrom(t, `('https://api.nzbgeek.info/api', 'legacy-key', 'news.example', 443, 'legacy-user', 'legacy-pass', 20, '["eu.example"]')`)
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

	// Defaults saved without a key or an account were never configured, so they must not become sources.
	cfg = upgradeFrom(t, `('https://api.nzbgeek.info/api', '', 'eunews.frugalusenet.com', 563, '', '', 8, '["eu.example"]')`)
	if len(cfg.Indexers) != 0 || len(cfg.Usenet.Servers) != 0 {
		t.Fatalf("unconfigured settings became sources: %+v %+v", cfg.Indexers, cfg.Usenet.Servers)
	}
}

// Importing the same sources again refreshes their secrets without undoing what the user changed since.
func TestRepeatedImportKeepsUserEdits(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	item := downloads.Indexer{Name: "Imported", URL: "https://indexer.example/api", APIKey: "first-key", Enabled: true}
	server := usenet.Server{Name: "news.example", Host: "news.example", Port: 563, TLS: true, Username: "user", Password: "first-pass", Connections: 8, Enabled: true}
	if added, err := manager.AddIndexer(ctx, item); err != nil || !added {
		t.Fatal(added, err)
	}
	if added, err := manager.AddServer(ctx, server); err != nil || !added {
		t.Fatal(added, err)
	}
	cfg := manager.Config()
	cfg.Indexers[0].Name, cfg.Indexers[0].Enabled, cfg.Indexers[0].Categories = "Mine", false, []int{2040}
	cfg.Usenet.Servers[0].Name, cfg.Usenet.Servers[0].Backup, cfg.Usenet.Servers[0].Connections = "Block", true, 2
	if err := manager.UpdateSettings(ctx, downloads.SettingsUpdate{Indexers: cfg.Indexers, Servers: cfg.Usenet.Servers}); err != nil {
		t.Fatal(err)
	}

	item.APIKey, server.Password = "second-key", "second-pass"
	// A repeat only refreshes secrets, so the importer must not report it as added.
	if added, err := manager.AddIndexer(ctx, item); err != nil || added {
		t.Fatal(added, err)
	}
	if added, err := manager.AddServer(ctx, server); err != nil || added {
		t.Fatal(added, err)
	}
	cfg = manager.Config()
	if got := fmt.Sprintf("%+v", cfg.Indexers); got != "[{ID:"+cfg.Indexers[0].ID+" Name:Mine URL:https://indexer.example/api APIKey:second-key Enabled:false Categories:[2040]}]" {
		t.Fatalf("re-imported indexers = %s", got)
	}
	if got := cfg.Usenet.Servers; len(got) != 1 || got[0].Name != "Block" || !got[0].Backup || got[0].Connections != 2 || got[0].Password != "second-pass" {
		t.Fatalf("re-imported servers = %+v", got)
	}
}
