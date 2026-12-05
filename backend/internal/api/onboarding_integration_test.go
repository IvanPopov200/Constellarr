package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
)

func TestOnboardingResumesAfterRestart(t *testing.T) {
	pool := testSchema(t)
	settingsManager(t, pool, downloads.Config{Directory: t.TempDir()})
	h := api.New(pool)
	const path = "/api/v1/onboarding"
	const saved = `{"step":"torrent","methods":["torrent"]}`
	if status, _ := request(t, h, http.MethodPut, path, saved, nil); status != http.StatusOK {
		t.Fatalf("save returned %d", status)
	}
	for _, body := range []string{`{"step":"indexer","methods":["torrent"]}`, `{"step":"folders","methods":["ftp"]}`, `{"step":"typo","methods":[]}`} {
		if status, _ := request(t, h, http.MethodPut, path, body, nil); status != http.StatusBadRequest {
			t.Fatalf("invalid state %s returned %d", body, status)
		}
	}
	status, raw := request(t, api.New(pool), http.MethodGet, path, "", nil)
	var resumed struct {
		Step    string
		Methods []string
	}
	if status != http.StatusOK || json.Unmarshal(raw, &resumed) != nil || resumed.Step != "torrent" || !slices.Equal(resumed.Methods, []string{"torrent"}) {
		t.Fatalf("resumed setup = %d %s", status, raw)
	}
}

// Converted installations arrive with completed setup; restarts and repeated migrations must keep it.
func TestExistingAdministratorKeepsDashboardAfterUpgrade(t *testing.T) {
	pool := testSchema(t)
	cfg := downloads.Config{Directory: t.TempDir()}
	settingsManager(t, pool, cfg)
	var step string
	if err := pool.QueryRow(t.Context(), "SELECT step FROM onboarding WHERE id").Scan(&step); err != nil || step != "" {
		t.Fatalf("fresh setup step = %q, %v", step, err)
	}
	_, err := pool.Exec(t.Context(), `INSERT INTO auth_users (id, name, name_key, password_hash) VALUES ('admin', 'Admin', 'admin', 'fixture');
		UPDATE onboarding SET step = 'complete', methods = '["usenet","torrent"]' WHERE id`)
	if err != nil {
		t.Fatal(err)
	}
	settingsManager(t, pool, cfg)
	status, raw := request(t, api.New(pool), http.MethodGet, "/api/v1/onboarding", "", nil)
	var resumed struct {
		Step    string
		Methods []string
	}
	if status != http.StatusOK || json.Unmarshal(raw, &resumed) != nil || resumed.Step != "complete" || !slices.Equal(resumed.Methods, []string{"usenet", "torrent"}) {
		t.Fatalf("setup after restart = %d %s", status, raw)
	}
}
