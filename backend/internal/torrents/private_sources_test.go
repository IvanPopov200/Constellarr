package torrents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/trackerworker"
)

type testTrackerWorker struct {
	feed     *httptest.Server
	template trackerTemplate
	saved    workerIndexer
	token    string
	removed  bool
}

func (p *testTrackerWorker) Torznab(_ int) (string, string) {
	return p.feed.URL + "/9/api", "worker-test-key"
}
func (p *testTrackerWorker) HTTPClient() *http.Client { return p.feed.Client() }
func (p *testTrackerWorker) Do(_ context.Context, method, path string, body, dst any) error {
	var response any
	switch method + " " + path {
	case "GET " + workerIndexers + "/schema":
		response = []trackerTemplate{p.template}
	case "GET /api/v1/appprofile":
		response = []map[string]int{{"id": 1}}
	case "GET " + workerIndexers:
		response = []workerIndexer{p.saved}
	case "GET " + workerPath(9):
		response = p.saved
	case "POST " + workerIndexers, "PUT " + workerPath(9):
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		var payload trackerTemplate
		if err := json.Unmarshal(raw, &payload); err != nil {
			return err
		}
		token := ""
		for _, f := range payload.Fields {
			if f.Name == "apikey" {
				token, _ = f.Value.(string)
			}
		}
		if token == "" || token == "rejected" {
			return trackerworker.ErrSettingsRejected
		}
		p.token = token
		p.saved = workerIndexer{ID: 9, Name: payload.Name, Definition: payload.Definition}
		response = p.saved
	case "DELETE " + workerPath(9):
		p.saved = workerIndexer{}
		p.removed = true
	default:
		return fmt.Errorf("unknown fixture request %s %s", method, path)
	}
	if dst == nil {
		return nil
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func TestManagedTrackerCredentialsIdentityAndPrivateSearch(t *testing.T) {
	ctx := t.Context()
	s, err := New(ctx, testPool(t), Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	const feed = `<rss><channel><item><title>Fixture</title><link>magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&amp;tr=https://tracker.invalid/example-private</link></item></channel></rss>`
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/9/api" || r.URL.Query().Get("apikey") != "worker-test-key" {
			t.Error("wrong feed address or key")
		}
		fmt.Fprint(w, feed)
	}))
	defer srv.Close()
	p := &testTrackerWorker{feed: srv, template: trackerTemplate{Name: "Example", Definition: "example", Privacy: "private", Protocol: "torrent", Implementation: "Cardigann", SupportsSearch: true, URLs: []string{"https://example.invalid/"}, Fields: []templateField{{Name: "definitionFile", Value: "example", Hidden: "hidden"}, {Name: "baseUrl", Type: "select"}, {Name: "apikey", Type: "textbox"}}}}
	s.privateTrackers = p
	for _, bad := range []map[string]any{{"foo": "bad"}, {"definitionFile": "another"}, {"baseUrl": "https://other.invalid"}, {"baseUrl": []any{"https://example.invalid/"}}, {"apikey": "rejected"}} {
		if _, err := s.connectPrivate(ctx, "example", bad); err == nil {
			t.Fatal("accepted invalid settings")
		}
	}
	key := "account-test-key"
	src, err := s.connectPrivate(ctx, "example", map[string]any{"apikey": key})
	if err != nil {
		t.Fatal(err)
	}
	if !src.Managed || src.URL != "" || !src.APIKeyConfigured {
		t.Fatal("invalid source flags")
	}
	var savedURL, savedKey string
	if err := s.pool.QueryRow(ctx, `SELECT url,api_key FROM torrent_sources WHERE id=$1`, src.ID).Scan(&savedURL, &savedKey); err != nil || savedURL != "" || savedKey != "" {
		t.Fatal("stored worker URL/key or missing source", err)
	}
	if _, err = s.UpdateSource(ctx, src.ID, SourceInput{Name: "Renamed", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	rotated, err := s.connectPrivate(ctx, "example", map[string]any{"apikey": "rotated"})
	if err != nil || p.token != "rotated" || rotated.ID != src.ID || rotated.Name != "Renamed" {
		t.Fatal("reconnect changed identity/settings", err)
	}
	results, err := s.Search(ctx, "fixture", src.ID)
	if err != nil || len(results.Results) != 1 || results.Results[0].Magnet != "" || calls != 1 {
		t.Fatal("private search", err, results)
	}
	entry, ok := s.results.get(results.Results[0].ID)
	if !ok || !entry.private {
		t.Fatal("private result lost its privacy flag")
	}
	raw, _ := json.Marshal(results)
	if strings.Contains(string(raw), "example-private") {
		t.Fatal("tracker passkey exposed")
	}
	p.saved.Definition = "unrelated"
	results, err = s.Search(ctx, "fixture", src.ID)
	if err != nil || len(results.Errors) != 1 || calls != 1 {
		t.Fatal("reused an unrelated worker ID")
	}
	if err = s.DeleteSource(ctx, src.ID); err != nil || p.removed {
		t.Fatal("removed an unrelated worker record", err)
	}
	p.saved = workerIndexer{}
	src, err = s.connectPrivate(ctx, "example", map[string]any{"apikey": key})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteSource(ctx, src.ID); err != nil || !p.removed {
		t.Fatal("did not clean up worker record", err)
	}
	if _, err = s.sourceByID(ctx, src.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("did not remove source")
	}
}
