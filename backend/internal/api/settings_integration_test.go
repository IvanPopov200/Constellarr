package api_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

const (
	indexerAPIKey  = "synthetic-indexer-key"
	usenetPassword = "synthetic-usenet-password"
)

const indexerRSS = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><item>
<title>%s</title><guid isPermaLink="false">%s</guid><pubDate>Mon, 02 Jan 2006 15:04:05 -0700</pubDate>
<enclosure url="http://indexer.example/%s.nzb" length="1024" type="application/x-nzb"/>
</item></channel></rss>`

const indexerNZB = `<?xml version="1.0" encoding="UTF-8"?>
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"></nzb>`

type settingsView struct {
	Indexers []struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		URL              string `json:"url"`
		APIKeyConfigured bool   `json:"apiKeyConfigured"`
		Enabled          bool   `json:"enabled"`
		Categories       []int  `json:"categories"`
		Status           struct {
			State string    `json:"state"`
			Until time.Time `json:"until"`
			Error string    `json:"error"`
		} `json:"status"`
	} `json:"indexers"`
	Servers []struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		Host               string `json:"host"`
		Port               int    `json:"port"`
		TLS                bool   `json:"tls"`
		Username           string `json:"username"`
		PasswordConfigured bool   `json:"passwordConfigured"`
		Connections        int    `json:"connections"`
		Backup             bool   `json:"backup"`
		Enabled            bool   `json:"enabled"`
	} `json:"servers"`
	Storage struct {
		Directory string `json:"directory"`
	} `json:"storage"`
	Revision string `json:"revision"`
}

type testOutcome struct {
	Indexer *struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	} `json:"indexer"`
	Usenet *struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	} `json:"usenet"`
}

func bootstrapServer(host string) usenet.Server {
	return usenet.Server{ID: "default", Name: host, Host: host, Port: 563, TLS: true, Username: "bootstrap-user", Password: usenetPassword, Connections: 6, Enabled: true}
}

func TestSettingsListsRoundtripAndKeepSecrets(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	directory := t.TempDir()
	indexer := newIndexerServer(t, "release-a")
	manager := settingsManager(t, pool, downloads.Config{
		IndexerURL: indexer.URL + "/api", APIKey: indexerAPIKey, Directory: directory,
		Usenet: usenet.Config{Servers: []usenet.Server{bootstrapServer("bootstrap.example")}},
	})
	handler := api.New(pool, api.Services{Downloads: manager})

	status, raw := request(t, handler, http.MethodGet, "/api/v1/settings", "", nil)
	view := decodeSettingsView(t, raw)
	if status != http.StatusOK || len(view.Indexers) != 1 || len(view.Servers) != 1 {
		t.Fatalf("GET settings: status %d, body %s", status, raw)
	}
	if got := view.Indexers[0]; got.ID != "default" || got.URL != indexer.URL+"/api" || !got.APIKeyConfigured || !got.Enabled || got.Status.State != "healthy" {
		t.Fatalf("bootstrap indexer = %+v", got)
	}
	// The web client reads categories as an array; null crashed the settings page.
	if !strings.Contains(string(raw), `"categories":[]`) {
		t.Fatalf("bootstrap indexer categories should be an empty array: %s", raw)
	}
	if got := view.Servers[0]; got.Host != "bootstrap.example" || !got.PasswordConfigured || got.Connections != 6 || !got.TLS || got.Backup {
		t.Fatalf("bootstrap server = %+v", got)
	}
	if view.Storage.Directory != directory {
		t.Fatalf("storage directory = %q, want %q", view.Storage.Directory, directory)
	}
	assertHidden(t, raw, indexerAPIKey, usenetPassword)

	// Blank secrets keep the saved value of the same id; list order is priority.
	status, raw = request(t, handler, http.MethodPut, "/api/v1/settings", `{
		"indexers": [
			{"name": "Second", "url": "https://second.example/api", "apiKey": "second-key", "enabled": true, "categories": [2040, 5040]},
			{"id": "default", "name": "Renamed", "url": "`+indexer.URL+`/api/", "apiKey": "", "enabled": true, "categories": []}
		],
		"servers": [
			{"id": "default", "name": "Main", "host": "bootstrap.example", "port": 563, "tls": true, "username": "bootstrap-user", "password": "", "connections": 40, "backup": false, "enabled": true},
			{"name": "Block", "host": "block.example", "port": 563, "tls": true, "username": "block-user", "password": "block-pass", "connections": 2, "backup": true, "enabled": false}
		]}`, nil)
	view = decodeSettingsView(t, raw)
	if status != http.StatusOK || len(view.Indexers) != 2 || len(view.Servers) != 2 {
		t.Fatalf("PUT settings: status %d, body %s", status, raw)
	}
	second, renamed := view.Indexers[0], view.Indexers[1]
	if second.Name != "Second" || second.ID == "" || second.ID == "default" || fmt.Sprint(second.Categories) != "[2040 5040]" {
		t.Fatalf("new indexer = %+v", second)
	}
	if renamed.ID != "default" || renamed.Name != "Renamed" || renamed.URL != indexer.URL+"/api/" || !renamed.APIKeyConfigured {
		t.Fatalf("edited indexer = %+v", renamed)
	}
	if main, block := view.Servers[0], view.Servers[1]; main.ID != "default" || main.Name != "Main" || main.Connections != 40 || !main.PasswordConfigured ||
		block.Name != "Block" || !block.Backup || block.Enabled || !block.PasswordConfigured {
		t.Fatalf("servers = %+v", view.Servers)
	}
	assertHidden(t, raw, indexerAPIKey, usenetPassword, "second-key", "block-pass")

	var storedIndexers, storedServers string
	if err := pool.QueryRow(ctx, `SELECT indexers::text, servers::text FROM settings`).Scan(&storedIndexers, &storedServers); err != nil {
		t.Fatalf("read settings row: %v", err)
	}
	if !strings.Contains(storedIndexers, indexerAPIKey) || !strings.Contains(storedIndexers, "second-key") ||
		!strings.Contains(storedServers, usenetPassword) || !strings.Contains(storedServers, "block-pass") {
		t.Fatal("saved secrets were lost or not persisted")
	}

	// A restart applies the saved lists over environment bootstrap values.
	restarted := settingsManager(t, pool, downloads.Config{
		IndexerURL: "https://bootstrap.invalid/api", APIKey: "bootstrap-key", Directory: t.TempDir(),
		Usenet: usenet.Config{Servers: []usenet.Server{bootstrapServer("other.example")}},
	})
	_, raw = request(t, api.New(pool, api.Services{Downloads: restarted}), http.MethodGet, "/api/v1/settings", "", nil)
	if view = decodeSettingsView(t, raw); len(view.Indexers) != 2 || view.Indexers[1].ID != "default" || view.Servers[0].Name != "Main" {
		t.Fatalf("restart did not keep the saved lists: %s", raw)
	}

	// Removing everything stays removed instead of falling back to the environment.
	if status, raw = request(t, handler, http.MethodPut, "/api/v1/settings", `{"indexers": [], "servers": []}`, nil); status != http.StatusOK {
		t.Fatalf("PUT empty lists: status %d, body %s", status, raw)
	}
	restarted = settingsManager(t, pool, downloads.Config{IndexerURL: "https://bootstrap.invalid/api", APIKey: "bootstrap-key", Directory: t.TempDir()})
	if cfg := restarted.Config(); len(cfg.Indexers) != 0 || len(cfg.Usenet.Servers) != 0 {
		t.Fatalf("emptied lists came back after a restart: %+v", cfg)
	}

	// A failed save must leave the running configuration untouched.
	pool.Close()
	status, raw = request(t, handler, http.MethodPut, "/api/v1/settings", `{"indexers": [{"url": "https://unreachable.invalid/api", "apiKey": "k", "enabled": true}], "servers": []}`, nil)
	if status != http.StatusBadGateway {
		t.Fatalf("PUT with an unavailable database: status %d, body %s", status, raw)
	}
	if cfg := manager.Config(); len(cfg.Indexers) != 0 {
		t.Fatalf("runtime settings changed after a failed save: %+v", cfg.Indexers)
	}
}

func TestSettingsUpdateKeepsCrossInstanceRotation(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	indexer := newIndexerServer(t, "release-a")
	bootstrap := usenet.Config{Servers: []usenet.Server{{ID: "main", Host: "news.example", Port: 563, Username: "user", Password: "bootstrap", Connections: 8, Enabled: true}}}
	rotating := settingsManager(t, pool, downloads.Config{IndexerURL: indexer.URL + "/api", APIKey: "bootstrap-key-a", Directory: t.TempDir(), Usenet: bootstrap})
	stale := settingsManager(t, pool, downloads.Config{IndexerURL: indexer.URL + "/api", APIKey: "bootstrap-key-b", Directory: t.TempDir(), Usenet: bootstrap})

	if err := rotating.UpdateSettings(ctx, downloads.SettingsUpdate{
		Indexers: []downloads.Indexer{{ID: "default", URL: indexer.URL + "/api", APIKey: "rotated-key", Enabled: true}},
		Servers:  []usenet.Server{{ID: "main", Host: "news.example", Port: 563, Username: "user", Password: "rotated-password", Connections: 8, Enabled: true}},
	}); err != nil {
		t.Fatalf("rotate settings: %v", err)
	}
	// The stale instance still holds bootstrap values and saves without secrets.
	if err := stale.UpdateSettings(ctx, downloads.SettingsUpdate{
		Indexers: []downloads.Indexer{{ID: "default", Name: "Renamed", URL: indexer.URL + "/api", Enabled: true}},
		Servers:  []usenet.Server{{ID: "main", Host: "news.example", Port: 563, Username: "user", Connections: 12, Enabled: true}},
	}); err != nil {
		t.Fatalf("blank update: %v", err)
	}
	cfg := stale.Config()
	if cfg.APIKey != "rotated-key" || cfg.Usenet.Servers[0].Password != "rotated-password" || cfg.Indexers[0].Name != "Renamed" || cfg.Usenet.Servers[0].Connections != 12 {
		t.Fatalf("stale instance rolled back rotated credentials or ignored the update: %+v", cfg)
	}

	// A saved secret is never sent to an address, account, or connection other than the one it was entered for.
	for name, update := range map[string]downloads.SettingsUpdate{
		"indexer URL": {Indexers: []downloads.Indexer{{ID: "default", URL: "https://elsewhere.example/api", Enabled: true}}},
		"server host": {Servers: []usenet.Server{{ID: "main", Host: "elsewhere.example", Port: 563, Username: "user", Connections: 8, Enabled: true}}},
		"server port": {Servers: []usenet.Server{{ID: "main", Host: "news.example", Port: 119, Username: "user", Connections: 8, Enabled: true}}},
		"username":    {Servers: []usenet.Server{{ID: "main", Host: "news.example", Port: 563, Username: "other", Connections: 8, Enabled: true}}},
		"plain text":  {Servers: []usenet.Server{{ID: "main", Host: "news.example", Port: 563, Username: "user", Connections: 8, Enabled: true}}},
	} {
		if name == "plain text" {
			tls := cfg.Usenet.Servers[0]
			tls.TLS = true
			if err := stale.UpdateSettings(ctx, downloads.SettingsUpdate{Indexers: cfg.Indexers, Servers: []usenet.Server{tls}}); err != nil {
				t.Fatal(err)
			}
		}
		if err := stale.UpdateSettings(ctx, update); err == nil || !strings.Contains(err.Error(), "again") {
			t.Errorf("%s changed with a blank secret: %v", name, err)
		}
	}
}

// Two tabs load the same list; the second save must not silently drop what the first one added.
func TestStaleSettingsSaveIsRefused(t *testing.T) {
	indexer := newIndexerServer(t, "release-a")
	pool := testSchema(t)
	handler := api.New(pool, api.Services{Downloads: settingsManager(t, pool, downloads.Config{Directory: t.TempDir()})})
	save := func(name, revision string) (int, settingsView) {
		status, raw := request(t, handler, http.MethodPut, "/api/v1/settings", `{"revision":"`+revision+`","indexers":[{"name":"`+name+`","url":"`+indexer.URL+`/api","apiKey":"key","enabled":true}]}`, nil)
		return status, decodeSettingsView(t, raw)
	}
	_, raw := request(t, handler, http.MethodGet, "/api/v1/settings", "", nil)
	loaded := decodeSettingsView(t, raw).Revision
	status, first := save("Tab A", loaded)
	if status != http.StatusOK || first.Revision == loaded {
		t.Fatalf("first save: status %d, revision %q", status, first.Revision)
	}
	if status, _ := save("Tab B", loaded); status != http.StatusConflict {
		t.Fatalf("stale save: status %d, want 409", status)
	}
	if _, raw = request(t, handler, http.MethodGet, "/api/v1/settings", "", nil); !strings.Contains(string(raw), "Tab A") || decodeSettingsView(t, raw).Revision != first.Revision {
		t.Fatalf("stale save changed the settings: %s", raw)
	}
	if status, _ := save("Tab B", first.Revision); status != http.StatusOK {
		t.Fatalf("save after reload: status %d", status)
	}
}

// A clean search sends an empty failure list, so clients clear earlier notices, but names the indexers it did not ask.
func TestCleanSearchReportsNoIndexerFailures(t *testing.T) {
	indexer := newIndexerServer(t, "release-a")
	pool := testSchema(t)
	handler := api.New(pool, api.Services{Downloads: settingsManager(t, pool, downloads.Config{Directory: t.TempDir(), Indexers: []downloads.Indexer{
		{ID: "movies", Name: "Movies", URL: indexer.URL + "/api", APIKey: "key", Enabled: true},
		{ID: "tv", Name: "TV only", URL: "http://127.0.0.1:1/api", APIKey: "key", Enabled: true, Categories: []int{5000}},
	}})})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/releases?q=release", nil)
	req.Host = "localhost"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	failures, _ := url.PathUnescape(recorder.Header().Get("X-Indexer-Failures"))
	notAsked, _ := url.PathUnescape(recorder.Header().Get("X-Indexers-Not-Asked"))
	if recorder.Code != http.StatusOK || failures != "[]" || notAsked != `["TV only"]` {
		t.Fatalf("clean search: status %d, failures %q, not asked %q", recorder.Code, failures, notAsked)
	}
}

func TestSettingsValidationAndRequestEnforcement(t *testing.T) {
	pool := testSchema(t)
	indexer := newIndexerServer(t, "release-a")
	long := strings.Repeat("k", 600)
	manager := settingsManager(t, pool, downloads.Config{IndexerURL: indexer.URL + "/api", APIKey: long, Directory: t.TempDir()})
	handler := api.New(pool, api.Services{Downloads: manager})

	body := func(indexer, server string) string {
		return `{"indexers": [` + indexer + `], "servers": [` + server + `]}`
	}
	validIndexer := `{"id": "default", "url": "` + indexer.URL + `/api", "apiKey": "", "enabled": true}`
	validServer := `{"host": "news.example", "port": 563, "tls": true, "username": "put-user", "password": "put-password", "connections": 8, "enabled": true}`
	validBody := body(validIndexer, validServer)
	cases := []struct{ name, body string }{
		{"malformed JSON", "{"},
		{"empty body", ""},
		{"unknown field", `{"indexers": [], "servers": [], "storage": {}}`},
		{"trailing document", validBody + validBody},
		{"oversized body", body(`{"url": "https://indexer.example/`+strings.Repeat("a", 70<<10)+`"}`, "")},
		{"blank indexer URL", body(`{"url": "", "apiKey": "k"}`, "")},
		{"non-HTTP indexer URL", body(`{"url": "ftp://indexer.example/api", "apiKey": "k"}`, "")},
		{"indexer URL with credentials", body(`{"url": "https://user:pass@indexer.example/api", "apiKey": "k"}`, "")},
		{"indexer URL with query", body(`{"url": "https://indexer.example/api?x=1", "apiKey": "k"}`, "")},
		{"enabled indexer without a key", body(`{"url": "https://indexer.example/api", "enabled": true}`, "")},
		{"category out of range", body(`{"url": "https://indexer.example/api", "apiKey": "k", "categories": [42]}`, "")},
		{"oversized supplied API key", body(`{"url": "https://indexer.example/api", "apiKey": "`+long+`x"}`, "")},
		{"blank host", body("", `{"host": " ", "port": 563, "connections": 1}`)},
		{"host with port", body("", `{"host": "news.example:563", "port": 563, "connections": 1}`)},
		{"port out of range", body("", `{"host": "news.example", "port": 70000, "connections": 1}`)},
		{"connections out of range", body("", `{"host": "news.example", "port": 563, "connections": 101}`)},
		{"username without password", body("", `{"host": "news.example", "port": 563, "username": "u", "connections": 1}`)},
		{"too many servers", body("", strings.Repeat(validServer+",", 16)+validServer)},
	}
	for _, tc := range cases {
		status, raw := request(t, handler, http.MethodPut, "/api/v1/settings", tc.body, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s: status %d, body %s; want 400", tc.name, status, raw)
		}
		assertHidden(t, raw, "put-password", long)
	}

	// A trusted bootstrap key longer than the request limit survives a blank update.
	status, raw := request(t, handler, http.MethodPut, "/api/v1/settings", validBody, map[string]string{"Origin": "http://localhost"})
	if status != http.StatusOK || manager.Config().APIKey != long {
		t.Fatalf("PUT from the request origin: status %d, body %s", status, raw)
	}
	for _, contentType := range []string{"", "text/plain"} {
		if status, raw := request(t, handler, http.MethodPut, "/api/v1/settings", validBody, map[string]string{"Content-Type": contentType}); status != http.StatusUnsupportedMediaType {
			t.Errorf("PUT with content type %q: status %d, body %s; want 415", contentType, status, raw)
		}
	}
	evil := map[string]string{"Origin": "http://evil.example"}
	for method, path := range map[string]string{http.MethodPut: "/api/v1/settings", http.MethodPost: "/api/v1/sources/test"} {
		if status, raw := request(t, handler, method, path, validBody, evil); status != http.StatusForbidden {
			t.Errorf("%s from a foreign origin: status %d, body %s; want 403", path, status, raw)
		}
	}
}

// fakeIndexer answers Newznab requests with the given handler and counts them by function.
func fakeIndexer(t *testing.T, key string, handle func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("apikey") != key {
			fmt.Fprint(w, `<error code="100" description="Incorrect user credentials"/>`)
			return
		}
		handle(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func feed(items ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "get" {
			fmt.Fprint(w, indexerNZB)
			return
		}
		fmt.Fprint(w, `<?xml version="1.0"?><rss><channel>`)
		for _, item := range items {
			title, guid, _ := strings.Cut(item, "|")
			fmt.Fprintf(w, `<item><title>%s</title><guid>%s</guid></item>`, title, guid)
		}
		fmt.Fprint(w, `</channel></rss>`)
	}
}

func TestSearchFansOutAndBacksOffRateLimitedIndexers(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	first, firstCalls := fakeIndexer(t, "first-key", feed("Shared.Release.2008.1080p|first-shared", "First.Only.2008.720p|first-only"))
	limited, limitedCalls := fakeIndexer(t, "limited-key", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	capped, cappedCalls := fakeIndexer(t, "capped-key", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<error code="500" description="Request limit reached"/>`)
	})
	var grabbed atomic.Value
	third, _ := fakeIndexer(t, "third-key", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "get" {
			grabbed.Store(r.URL.Query().Get("id"))
		}
		feed("shared.release.2008.1080p|third-shared", "Third_Only.2008|third_only")(w, r)
	})
	tvOnly, tvCalls := fakeIndexer(t, "tv-key", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cat") != "5040" {
			t.Errorf("TV-only indexer was asked for categories %q", r.URL.Query().Get("cat"))
		}
		feed("Show.S01E01.1080p|tv-release")(w, r)
	})
	disabled, disabledCalls := fakeIndexer(t, "off-key", feed("Never|never"))
	manager := settingsManager(t, pool, downloads.Config{Directory: t.TempDir()})
	if err := manager.UpdateSettings(ctx, downloads.SettingsUpdate{Indexers: []downloads.Indexer{
		{Name: "First", URL: first.URL, APIKey: "first-key", Enabled: true},
		{Name: "Limited", URL: limited.URL, APIKey: "limited-key", Enabled: true},
		{Name: "Capped", URL: capped.URL, APIKey: "capped-key", Enabled: true},
		{Name: "Third", URL: third.URL, APIKey: "third-key", Enabled: true},
		{Name: "TV only", URL: tvOnly.URL, APIKey: "tv-key", Enabled: true, Categories: []int{5040}},
		{Name: "Off", URL: disabled.URL, APIKey: "off-key", Enabled: false},
	}}); err != nil {
		t.Fatalf("save indexers: %v", err)
	}
	handler := api.New(pool, api.Services{Downloads: manager})

	search := func() ([]struct{ ID, Title, Source, Protocol string }, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/releases?q=release", nil)
		req.Host = "localhost"
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		var releases []struct{ ID, Title, Source, Protocol string }
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &releases) != nil {
			t.Fatalf("search: status %d, body %s", recorder.Code, recorder.Body)
		}
		failures, err := url.PathUnescape(recorder.Header().Get("X-Indexer-Failures"))
		if err != nil {
			t.Fatal(err)
		}
		return releases, failures
	}
	releases, failures := search()
	// A partial failure still answers, and names each indexer that failed and why.
	if !strings.Contains(failures, `{"indexer":"Limited","error":"request limit reached"}`) ||
		!strings.Contains(failures, `{"indexer":"Capped","error":"request limit reached"}`) || strings.Contains(failures, "First") {
		t.Fatalf("partial failures = %s", failures)
	}
	var summary []string
	for _, release := range releases {
		summary = append(summary, release.Source+":"+release.Title)
	}
	if strings.Join(summary, ",") != "First:Shared.Release.2008.1080p,First:First.Only.2008.720p,Third:Third_Only.2008" {
		t.Fatalf("merged releases = %v, want priority order without the duplicate", summary)
	}
	if releases[2].Protocol != "usenet" || !strings.HasPrefix(releases[2].ID, "nzb_") || !strings.HasSuffix(releases[2].ID, "_third_only") {
		t.Fatalf("release does not name its indexer: %+v", releases[2])
	}

	_, raw := request(t, handler, http.MethodGet, "/api/v1/settings", "", nil)
	view := decodeSettingsView(t, raw)
	states := map[string]string{}
	for _, item := range view.Indexers {
		states[item.Name] = item.Status.State
		if item.Name == "Limited" && time.Until(item.Status.Until).Round(time.Minute) != 2*time.Minute {
			t.Fatalf("Retry-After was not honoured: until %s", item.Status.Until)
		}
		if item.Name == "Capped" && time.Until(item.Status.Until) < 50*time.Minute {
			t.Fatalf("Newznab request limit backs off too briefly: until %s", item.Status.Until)
		}
	}
	if fmt.Sprint(states) != "map[Capped:rate-limited First:healthy Limited:rate-limited Off:healthy TV only:healthy Third:healthy]" {
		t.Fatalf("indexer states = %v", states)
	}

	// Rate-limited indexers are skipped until their backoff ends; the rest keep answering.
	if _, failures = search(); !strings.Contains(failures, `"indexer":"Capped","error":"rate limited","until":"`) {
		t.Fatalf("skipped indexers are not reported: %s", failures)
	}
	if limitedCalls.Load() != 1 || cappedCalls.Load() != 1 || disabledCalls.Load() != 0 || tvCalls.Load() != 0 {
		t.Fatalf("calls: limited %d, capped %d, disabled %d, tv %d", limitedCalls.Load(), cappedCalls.Load(), disabledCalls.Load(), tvCalls.Load())
	}

	// The NZB comes from the indexer that listed the release, by that indexer's own ID.
	status, raw := request(t, handler, http.MethodPost, "/api/v1/downloads", `{"releaseId":"`+releases[2].ID+`","title":"Third_Only.2008"}`, nil)
	if status != http.StatusCreated || grabbed.Load() != "third_only" {
		t.Fatalf("grab: status %d, body %s, indexer saw %v", status, raw, grabbed.Load())
	}

	// Grabs from an indexer in backoff, or one that is gone, are refused without contacting anything.
	for _, item := range view.Indexers {
		if item.Name == "Capped" {
			status, raw = request(t, handler, http.MethodPost, "/api/v1/downloads", `{"releaseId":"nzb_`+item.ID+`_x","title":"X"}`, nil)
			if status != http.StatusBadGateway || !strings.Contains(string(raw), "Capped: rate limited") || cappedCalls.Load() != 1 {
				t.Fatalf("grab from a rate-limited indexer: status %d, body %s", status, raw)
			}
		}
	}
	if status, raw = request(t, handler, http.MethodPost, "/api/v1/downloads", `{"releaseId":"nzb_gone_x","title":"X"}`, nil); status != http.StatusServiceUnavailable {
		t.Fatalf("grab from a removed indexer: status %d, body %s", status, raw)
	}

	// TV searches and RSS reach the TV-only indexer with its own categories.
	tv, err := manager.SearchTV(ctx, "", "Show", 1, 1)
	if err != nil || len(tv) != 4 || tvCalls.Load() != 1 {
		t.Fatalf("TV search = %+v, %v (tv calls %d)", tv, err, tvCalls.Load())
	}
	if feedItems, err := manager.RSSTV(ctx); err != nil || len(feedItems) != 4 || tvCalls.Load() != 2 {
		t.Fatalf("TV RSS = %+v, %v", feedItems, err)
	}

	// When no indexer can answer, the error names each one and why.
	only := settingsManager(t, testSchema(t), downloads.Config{Directory: t.TempDir()})
	if err := only.UpdateSettings(ctx, downloads.SettingsUpdate{Indexers: []downloads.Indexer{
		{Name: "Capped", URL: capped.URL, APIKey: "capped-key", Enabled: true},
		{Name: "Wrong key", URL: first.URL, APIKey: "wrong", Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	onlyHandler := api.New(pool, api.Services{Downloads: only})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/releases?q=release", nil)
	req.Host = "localhost"
	recorder := httptest.NewRecorder()
	onlyHandler.ServeHTTP(recorder, req)
	if raw := recorder.Body.String(); recorder.Code != http.StatusBadGateway || !strings.Contains(raw, "Capped: request limit reached") || !strings.Contains(raw, "Wrong key: the indexer rejected the API key") {
		t.Fatalf("all-failed search: status %d, body %s", recorder.Code, raw)
	}
	// The structured failures also go out with the error, so clients can show each retry time in the viewer's own zone.
	if failures, _ := url.PathUnescape(recorder.Header().Get("X-Indexer-Failures")); !strings.Contains(failures, `"indexer":"Capped"`) || !strings.Contains(failures, `"indexer":"Wrong key"`) {
		t.Fatalf("all-failed search failures header = %q", failures)
	}

	// A short failure backoff does not block a grab, which still asks the indexer.
	saved := only.Config().Indexers
	before := firstCalls.Load()
	status, raw = request(t, onlyHandler, http.MethodPost, "/api/v1/downloads", `{"releaseId":"nzb_`+saved[1].ID+`_x","title":"X"}`, nil)
	if status != http.StatusBadGateway || !strings.Contains(string(raw), "rejected the API key") || firstCalls.Load() != before+1 {
		t.Fatalf("grab from a failing indexer: status %d, body %s", status, raw)
	}

	// Correcting the key clears the backoff, so the next search asks the indexer again.
	saved[1].APIKey = "first-key"
	if err := only.UpdateSettings(ctx, downloads.SettingsUpdate{Indexers: saved}); err != nil {
		t.Fatal(err)
	}
	if status := only.IndexerStatus(saved[1].ID); status.State != "healthy" || only.IndexerStatus(saved[0].ID).State != "rate-limited" {
		t.Fatalf("statuses after the fix: %+v, %+v", status, only.IndexerStatus(saved[0].ID))
	}
	if status, raw = request(t, onlyHandler, http.MethodGet, "/api/v1/releases?q=release", "", nil); status != http.StatusOK || !strings.Contains(string(raw), "First.Only.2008.720p") {
		t.Fatalf("search after fixing the key: status %d, body %s", status, raw)
	}
}

// Every indexer's copy of a downloaded release keeps the download's ID, so blocklists and duplicate checks still apply.
func TestSameReleaseFromAnotherIndexerKeepsItsDownload(t *testing.T) {
	pool := testSchema(t)
	ctx := context.Background()
	var grabs atomic.Int32
	listing := func(guid string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("t") == "get" {
				grabs.Add(1)
			}
			feed("Same.Movie.2008.1080p|"+guid)(w, r)
		}
	}
	a, _ := fakeIndexer(t, "a-key", listing("ga"))
	b, _ := fakeIndexer(t, "b-key", listing("gb"))
	manager := settingsManager(t, pool, downloads.Config{Directory: t.TempDir()})
	if err := manager.UpdateSettings(ctx, downloads.SettingsUpdate{Indexers: []downloads.Indexer{
		{Name: "A", URL: a.URL, APIKey: "a-key", Enabled: true},
		{Name: "B", URL: b.URL, APIKey: "b-key", Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	first, err := manager.Search(ctx, "same")
	if err != nil || len(first) != 1 {
		t.Fatalf("search = %+v, %v", first, err)
	}
	job, err := manager.Add(ctx, first[0].ID, first[0].Title)
	if err != nil {
		t.Fatalf("grab: %v", err)
	}

	saved := manager.Config().Indexers
	if err := manager.UpdateSettings(ctx, downloads.SettingsUpdate{Indexers: []downloads.Indexer{saved[1], saved[0]}}); err != nil {
		t.Fatal(err)
	}
	again, err := manager.Search(ctx, "same")
	if err != nil || len(again) != 1 || again[0].ID != first[0].ID || again[0].Source != "B" {
		t.Fatalf("after reordering, search = %+v, %v; want B's copy under ID %s", again, err, first[0].ID)
	}
	other, err := manager.Add(ctx, "nzb_"+saved[1].ID+"_gb", "same.movie.2008.1080p")
	if err != nil || other.ID != job.ID || grabs.Load() != 1 {
		t.Fatalf("B's copy queued %+v (%v) beside %s after %d NZB fetches", other, err, job.ID, grabs.Load())
	}
}

// fakeNewsServer accepts one username and password over plain TCP and answers the commands a connection test sends.
func fakeNewsServer(t *testing.T, user, pass string) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				fmt.Fprint(conn, "200 ready\r\n")
				reader := bufio.NewReader(conn)
				userOK := false
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					command, argument, _ := strings.Cut(strings.TrimSpace(line), " ")
					switch strings.ToUpper(command) {
					case "AUTHINFO":
						kind, value, _ := strings.Cut(argument, " ")
						switch {
						case strings.EqualFold(kind, "USER"):
							userOK = value == user
							fmt.Fprint(conn, "381 password required\r\n")
						case userOK && value == pass:
							fmt.Fprint(conn, "281 ok\r\n")
						default:
							fmt.Fprint(conn, "481 rejected\r\n")
						}
					case "DATE":
						fmt.Fprint(conn, "111 20260101000000\r\n")
					case "QUIT":
						fmt.Fprint(conn, "205 bye\r\n")
						return
					default:
						fmt.Fprint(conn, "500 unknown\r\n")
					}
				}
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestSourceTestsUseSubmittedValuesAndSavedSecrets(t *testing.T) {
	pool := testSchema(t)
	saved, _ := fakeIndexer(t, "saved-key", feed())
	unsaved, unsavedCalls := fakeIndexer(t, "new-key", feed())
	port := fakeNewsServer(t, "news-user", "news-pass")
	manager := settingsManager(t, pool, downloads.Config{
		IndexerURL: saved.URL, APIKey: "saved-key", Directory: t.TempDir(),
		Usenet: usenet.Config{Servers: []usenet.Server{{ID: "main", Host: "127.0.0.1", Port: port, Username: "news-user", Password: "news-pass", Connections: 1, Enabled: true}}},
	})
	handler := api.New(pool, api.Services{Downloads: manager})
	test := func(body string) testOutcome {
		t.Helper()
		status, raw := request(t, handler, http.MethodPost, "/api/v1/sources/test", body, nil)
		var outcome testOutcome
		if status != http.StatusOK || json.Unmarshal(raw, &outcome) != nil {
			t.Fatalf("test %s: status %d, body %s", body, status, raw)
		}
		assertHidden(t, raw, "saved-key", "new-key", "news-pass")
		return outcome
	}

	if got := test(""); got.Indexer == nil || !got.Indexer.OK || got.Usenet == nil || !got.Usenet.OK {
		t.Fatalf("saved sources = %+v %+v", got.Indexer, got.Usenet)
	}
	if got := test(`{"indexer": {"id": "default", "url": "` + saved.URL + `", "apiKey": ""}}`); !got.Indexer.OK || got.Usenet != nil {
		t.Fatalf("blank key did not fall back to the saved one: %+v", got.Indexer)
	}
	if got := test(`{"indexer": {"id": "default", "url": "` + unsaved.URL + `", "apiKey": "new-key"}}`); !got.Indexer.OK || unsavedCalls.Load() != 1 {
		t.Fatalf("unsaved indexer values were not tested: %+v", got.Indexer)
	}
	if got := test(`{"indexer": {"id": "default", "url": "` + unsaved.URL + `", "apiKey": ""}}`); got.Indexer.OK || !strings.Contains(got.Indexer.Error, "again") || unsavedCalls.Load() != 1 {
		t.Fatalf("the saved key was offered to a new address: %+v", got.Indexer)
	}
	if got := test(`{"indexer": {"url": "` + saved.URL + `", "apiKey": "wrong"}}`); got.Indexer.OK || got.Indexer.Error != "the indexer rejected the API key; check the key" {
		t.Fatalf("wrong key = %+v", got.Indexer)
	}
	server := fmt.Sprintf(`"host": "127.0.0.1", "port": %d, "tls": false, "username": "news-user", "connections": 1`, port)
	if got := test(`{"server": {"id": "main", ` + server + `, "password": ""}}`); !got.Usenet.OK || got.Indexer != nil {
		t.Fatalf("blank password did not fall back to the saved one: %+v", got.Usenet)
	}
	if got := test(`{"server": {` + server + `, "password": "wrong"}}`); got.Usenet.OK || !strings.Contains(got.Usenet.Error, "authentication failed") {
		t.Fatalf("wrong password = %+v", got.Usenet)
	}
	moved := strings.Replace(server, `"username": "news-user"`, `"username": "other-user"`, 1)
	if got := test(`{"server": {"id": "main", ` + moved + `, "password": ""}}`); got.Usenet.OK || !strings.Contains(got.Usenet.Error, "again") {
		t.Fatalf("the saved password was offered to another account: %+v", got.Usenet)
	}
	if cfg := manager.Config(); cfg.IndexerURL != saved.URL {
		t.Fatalf("a test changed saved settings: %+v", cfg)
	}

	status, raw := request(t, handler, http.MethodGet, "/api/v1/sources", "", nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":true,"host":"127.0.0.1"`) {
		t.Fatalf("GET sources: status %d, body %s", status, raw)
	}
}

func decodeSettingsView(t *testing.T, raw []byte) settingsView {
	t.Helper()
	var view settingsView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("settings response is not JSON: %v (%s)", err, raw)
	}
	return view
}

func assertHidden(t *testing.T, body []byte, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(string(body), secret) {
			t.Fatalf("response leaks a secret: %s", body)
		}
	}
}

func request(t *testing.T, handler http.Handler, method, path, body string, headers map[string]string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder.Code, recorder.Body.Bytes()
}

type syntheticIndexer struct {
	*httptest.Server
}

func newIndexerServer(t *testing.T, id string) *syntheticIndexer {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("t") {
		case "search":
			fmt.Fprintf(w, indexerRSS, "Synthetic "+id, id, id)
		case "get":
			if r.URL.Query().Get("id") != id {
				http.Error(w, "unexpected release", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, indexerNZB)
		default:
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	return &syntheticIndexer{Server: server}
}

func settingsManager(t *testing.T, pool *pgxpool.Pool, cfg downloads.Config) *downloads.Manager {
	t.Helper()
	manager, err := downloads.New(context.Background(), pool, cfg)
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	return manager
}

// testSchema creates an isolated schema and a pool scoped to it, leaving real tables untouched.
func testSchema(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL to a reachable PostgreSQL server to run this test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("cannot create a pool from TEST_DATABASE_URL: %v", err)
	}
	schema := "api_settings_test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatalf("cannot create an isolated test schema: %v", err)
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		admin.Close()
		t.Fatalf("TEST_DATABASE_URL is invalid: %v", err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		admin.Close()
		t.Fatalf("cannot create a pool for the test schema: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(dropCtx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Errorf("cannot drop the test schema: %v", err)
		}
		admin.Close()
	})
	return pool
}
