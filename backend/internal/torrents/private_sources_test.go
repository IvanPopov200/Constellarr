package torrents

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/cardigann"
)

func TestManagedTrackerCredentialsIdentityAndPrivateSearch(t *testing.T) {
	ctx := t.Context()
	s, err := New(ctx, testPool(t), Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	validKey := "account-test-key"
	searchCalls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth != "Bearer "+validKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/check":
			http.SetCookie(w, &http.Cookie{Name: "tracker_sess", Value: "ok", Path: "/"})
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/search":
			searchCalls++
			_, _ = w.Write([]byte(`{"data":[{"name":"Fixture","magnet":"magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&tr=https://tracker.invalid/example-private","size":1024,"seeders":9,"leechers":2}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	defYAML := `
id: example
name: Example
description: Example private tracker
language: en-US
type: private
links:
  - ` + srv.URL + `/
settings:
  - name: apikey
    type: text
    label: API Key
login:
  path: api/check
  method: get
search:
  paths:
    - path: api/search
      response:
        type: json
  headers:
    Authorization: ["Bearer {{ .Config.apikey }}"]
  inputs:
    q: "{{ .Keywords }}"
  rows:
    selector: data
  fields:
    title:
      selector: name
    download:
      selector: magnet
    size:
      selector: size
    seeders:
      selector: seeders
    leechers:
      selector: leechers
`
	if err := s.definitions.SetDefinitionsForTest(map[string]string{"example": defYAML}); err != nil {
		t.Fatal(err)
	}
	s.cardigann = &cardigann.Executor{Client: srv.Client(), AllowLoopback: true}

	for _, bad := range []map[string]any{
		{"foo": "bad"},
		{"baseUrl": "https://other.invalid"},
		{"baseUrl": []any{srv.URL + "/"}},
		{"apikey": "rejected"},
	} {
		if _, err := s.connectPrivate(ctx, "example", bad); err == nil {
			t.Fatalf("accepted invalid settings %+v", bad)
		}
	}

	src, err := s.connectPrivate(ctx, "example", map[string]any{"apikey": validKey})
	if err != nil {
		t.Fatal(err)
	}
	if !src.Managed || src.URL != "" || !src.APIKeyConfigured {
		t.Fatalf("invalid source flags: %+v", src)
	}
	var savedURL, savedKey, savedCookies string
	if err := s.pool.QueryRow(ctx, `SELECT url, api_key, definition_cookies FROM torrent_sources WHERE id = ?1`, src.ID).Scan(&savedURL, &savedKey, &savedCookies); err != nil || savedURL != "" || savedKey != "" || !strings.Contains(savedCookies, "tracker_sess") {
		t.Fatalf("unexpected persisted row: url=%q key=%q cookies=%q err=%v", savedURL, savedKey, savedCookies, err)
	}
	if _, err = s.UpdateSource(ctx, src.ID, SourceInput{Name: "Renamed", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	validKey = "rotated"
	rotated, err := s.connectPrivate(ctx, "example", map[string]any{"apikey": "rotated"})
	if err != nil || rotated.ID != src.ID || rotated.Name != "Renamed" {
		t.Fatalf("reconnect changed identity/settings: %+v %v", rotated, err)
	}

	results, err := s.Search(ctx, "fixture", src.ID)
	if err != nil || len(results.Results) != 1 || results.Results[0].Magnet != "" || searchCalls != 1 {
		t.Fatalf("private search: err=%v results=%+v calls=%d", err, results, searchCalls)
	}
	entry, ok := s.results.get(results.Results[0].ID)
	if !ok || !entry.private {
		t.Fatal("private result lost its privacy flag")
	}
	raw, _ := json.Marshal(results)
	if strings.Contains(string(raw), "example-private") {
		t.Fatal("tracker passkey exposed")
	}

	testRes, err := s.TestSource(ctx, src.ID)
	if err != nil || !testRes.OK {
		t.Fatalf("TestSource: %+v %v", testRes, err)
	}

	// Simulate an upgraded legacy worker row with empty definition_config; search must ask to reconnect.
	if _, err := s.pool.Exec(ctx, `UPDATE torrent_sources SET worker_id = 9, definition_private = false, definition_config = '{}' WHERE id = ?1`, src.ID); err != nil {
		t.Fatal(err)
	}
	results, err = s.Search(ctx, "fixture", src.ID)
	if err != nil || len(results.Errors) != 1 || !strings.Contains(results.Errors[0].Error, "Reconnect") {
		t.Fatalf("expected reconnect error for legacy worker row, got err=%v results=%+v", err, results)
	}

	if err = s.DeleteSource(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.sourceByID(ctx, src.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("did not remove source")
	}
}
