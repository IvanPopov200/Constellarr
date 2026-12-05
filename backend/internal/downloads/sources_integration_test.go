package downloads_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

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
