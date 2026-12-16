package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/cloud"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

func TestCloudOptInReportsAndOfflineRemoval(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	var token, report string
	var enrollments, reports, deletes, lookups int
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth := r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		if token == "" && r.Method == "PUT" {
			token = auth
		}
		if len(auth) != 71 || auth != token || !strings.HasPrefix(auth, "Bearer ") || strings.Contains(string(body), "private") || r.URL.Query().Has("apikey") || r.URL.Query().Has("api_key") {
			t.Error("unexpected credential or private data in hosted request")
		}
		switch r.Method + " " + r.URL.Path {
		case "PUT /v1/installation":
			enrollments++
			fmt.Fprint(w, `{"aiAvailable":true}`)
		case "GET /v1/metadata/":
			lookups++
			fmt.Fprint(w, `{"Response":"True","imdbID":"tt1234567","Title":"Synthetic","Type":"movie"}`)
		case "GET /v1/metadata/tmdb/3/trending/all/week":
			lookups++
			fmt.Fprint(w, `{"results":[]}`)
		case "POST /v1/report":
			reports++
			if reports == 1 {
				report = string(body)
				w.WriteHeader(502)
				return
			}
			var data struct {
				ID string `json:"id"`
				cloud.Report
			}
			if string(body) != report || json.Unmarshal(body, &data) != nil || len(data.ID) != 32 || data.Version != "v1.0" ||
				data.Platform == nil || len(data.Errors) != 1 || data.Errors[0] != (cloud.Failure{Code: "disk_full", Count: 2}) {
				t.Error("expected an identical retry with only new, grouped failures and platform counts")
			}
		case "POST /v1/diagnosis":
			if strings.TrimSpace(string(body)) != `{"code":"disk_full"}` {
				t.Error("unexpected diagnosis request")
			}
			fmt.Fprint(w, `{"advice":"Review free space."}`)
		case "DELETE /v1/installation":
			deletes++
			if deletes == 1 {
				w.WriteHeader(503)
			}
		default:
			t.Errorf("unexpected Cloud call to %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer host.Close()
	for _, name := range []string{"OMDB_URL", "OMDB_API_KEY", "TMDB_API_KEY", "CONSTELLARR_CLOUD_URL"} {
		t.Setenv(name, "")
	}
	t.Setenv("OMDB_PROXY_URL", host.URL)
	pool := testSchema(t)
	manager := settingsManager(t, pool, downloads.Config{Directory: t.TempDir()})
	defer manager.Close()
	lib, err := movies.New(ctx, pool, manager)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	load := func() *cloud.Service {
		s, err := cloud.New(ctx, pool, "v1.0")
		if err != nil {
			t.Fatal(err)
		}
		lib.Store.Cloud = s
		return s
	}
	s := load()
	handler := api.New(pool, api.Services{Movies: lib})
	save := func(body string, want int) cloud.Status {
		t.Helper()
		code, raw := request(t, handler, "PUT", "/api/v1/cloud", body, nil)
		var status cloud.Status
		if code != want || json.Unmarshal(raw, &status) != nil || strings.Contains(strings.ToLower(string(raw)), "token") {
			t.Fatalf("unexpected public Cloud response (HTTP %d)", code)
		}
		return status
	}
	assertOff := func() {
		t.Helper()
		view, err := lib.ConfigView(ctx)
		if err != nil || view.MetadataConfigured || view.TMDBConfigured {
			t.Fatalf("the default proxy must be disabled: %v", err)
		}
	}
	assertOff()
	save(`{}`, 400)
	save(`{"enabled":true,"policy":0}`, 400)
	if status := save(`{"enabled":false}`, 200); !status.Decided || status.Enabled {
		t.Fatal("decline was not recorded")
	}
	assertOff()
	addEvent := func(message string) {
		if _, err := pool.Exec(ctx, "INSERT INTO operations_events(kind,severity,message) VALUES ('download_failed','warning',?)", message); err != nil {
			t.Fatal(err)
		}
	}
	addEvent("private earlier failure")
	if status := save(`{"enabled":true,"policy":1,"diagnostics":true,"analytics":true,"ai":true}`, 200); !status.Enabled || status.PendingSync || !status.AIAvailable || status.AcceptedAt == nil {
		t.Fatal("enrollment was not acknowledged")
	}
	cfg, err := lib.Store.Config(ctx)
	if err != nil || !cfg.HasMetadata() {
		t.Fatal("missing hosted metadata")
	}
	omdb, err := cfg.MetadataClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := omdb.Lookup(ctx, "tt1234567"); err != nil {
		t.Fatal(err)
	}
	tmdb, err := lib.TMDB(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmdb.List(ctx, "trending/all/week", nil); err != nil {
		t.Fatal(err)
	}
	addEvent("private file: no space left on device")
	addEvent("disk full on /private")
	if err := s.Sync(ctx); err == nil || s.Status().Report != nil {
		t.Fatal("failed report was acknowledged")
	}
	s = load()
	if err := s.Configure(ctx, s.Status().Settings); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if status := s.Status(); status.LastReportAt == nil || len(status.Diagnoses) != 1 || status.Diagnoses[0].Advice != "Review free space." {
		t.Fatal("missing diagnosis after restart")
	}
	if err := s.Configure(ctx, cloud.Settings{}); err != nil || !s.Status().PendingRemoval {
		t.Fatal("offline removal must be queued")
	}
	assertOff()
	t.Setenv("CONSTELLARR_CLOUD_URL", host.URL+"/other")
	other := load()
	if other.Status().Enabled || len(other.Status().PreviousEndpoints) != 1 || other.Sync(ctx) != nil {
		t.Fatal("a different endpoint must not get credentials or erase pending removal")
	}
	t.Setenv("CONSTELLARR_CLOUD_URL", "")
	s = load()
	if !s.Status().PendingRemoval {
		t.Fatal("original endpoint lost its removal request")
	}
	if err := s.Sync(ctx); err != nil || s.Status().PendingRemoval || s.Status().Report != nil {
		t.Fatal("pending removal did not finish")
	}
	assertOff()
	mu.Lock()
	defer mu.Unlock()
	if enrollments != 2 || lookups != 2 || reports != 2 || deletes != 2 {
		t.Fatalf("enrollment %d, metadata %d, reports %d, removals %d", enrollments, lookups, reports, deletes)
	}
}
