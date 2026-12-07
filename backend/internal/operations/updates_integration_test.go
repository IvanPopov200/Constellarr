package operations

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Update checks follow the channel and explain rate limits and outages without losing the last answer.
func TestUpdateChecksFollowChannelAndSurviveFailures(t *testing.T) {
	fixture, err := os.ReadFile("testdata/github_releases.json")
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	var mode atomic.Value
	mode.Store("ok")
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch {
		case mode.Load() == "limited":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "4102444800")
			w.WriteHeader(http.StatusForbidden)
		default:
			_, _ = w.Write(fixture)
		}
	}))
	defer github.Close()
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0-alpha.10", ""

	service := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: github.URL})
	mux := http.NewServeMux()
	service.Register(mux)
	call := func(method, path, body string) updatesView {
		t.Helper()
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
		var view updatesView
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || response.Code != http.StatusOK {
			t.Fatalf("%s %s = %d: %s", method, path, response.Code, response.Body.String())
		}
		return view
	}

	if view := call(http.MethodGet, "/api/v1/operations/updates", ""); view.Channel != "nightly" || view.Latest != nil || view.CheckedAt != nil || view.Install != "source" {
		t.Fatalf("before any check = %+v", view)
	}
	// A source build's git describe version never claims to be current or behind.
	if view := call(http.MethodPost, "/api/v1/operations/updates/check", ""); view.UpdateAvailable || view.ManualSteps != nil || view.Latest == nil {
		t.Fatalf("source build = %+v", view)
	}
	Install = "docker"
	view := call(http.MethodGet, "/api/v1/operations/updates", "")
	if !view.UpdateAvailable || view.Latest.Version != "v0.2.0-alpha.1" || !strings.Contains(view.Latest.Notes, "Nightly feature") || view.Latest.PublishedAt.IsZero() || view.Message != "" ||
		view.Latest.ManualStep || len(view.ManualSteps) != 1 || view.ManualSteps[0].Version != "v0.1.0" {
		t.Fatalf("nightly check = %+v", view)
	}
	view = call(http.MethodPut, "/api/v1/operations/updates/config", `{"channel":"stable"}`)
	if view.Channel != "stable" || !view.UpdateAvailable || view.Latest.Version != "v0.1.0" || view.Latest.URL == "" || !view.Latest.ManualStep || len(view.ManualSteps) != 1 {
		t.Fatalf("stable channel = %+v", view)
	}
	if view = call(http.MethodPost, "/api/v1/operations/updates/check", ""); view.Latest.Version != "v0.1.0" || view.Message != "" || requests.Load() != 2 {
		t.Fatalf("recheck = %+v after %d requests", view, requests.Load())
	}

	mode.Store("limited")
	view = call(http.MethodPost, "/api/v1/operations/updates/check", "")
	if !strings.Contains(view.Message, "rate limit") || view.Latest == nil || view.Latest.Version != "v0.1.0" {
		t.Fatalf("rate-limited check = %+v", view)
	}
	call(http.MethodPost, "/api/v1/operations/updates/check", "")
	if requests.Load() != 3 {
		t.Fatalf("checks while rate limited reached GitHub %d times, want 3", requests.Load())
	}

	offline := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: "http://127.0.0.1:1/releases"})
	if err := offline.checkUpdates(t.Context()); err == nil || !strings.Contains(offline.updatesView(t.Context()).Message, "could not be reached") {
		t.Fatalf("offline check = %v, %+v", err, offline.updatesView(t.Context()))
	}
	Version = "v0.1.0"
	if view := call(http.MethodGet, "/api/v1/operations/updates", ""); view.UpdateAvailable || view.ManualSteps != nil || view.Install != "docker" {
		t.Fatalf("after the manual-step release = %+v", view)
	}
	Version = "v1.0.0"
	if view := offline.updatesView(t.Context()); view.Channel != "stable" || view.UpdateAvailable {
		t.Fatalf("stable build default = %+v", view)
	}
}

// A manual step on an older page still reaches installs that skipped it, past an older backport, and pages beyond the running version are never fetched.
func TestUpdateChecksFollowPagesToTheRunningVersion(t *testing.T) {
	var requests atomic.Int32
	var github *httptest.Server
	github = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Query().Get("page") {
		case "":
			w.Header().Set("Link", `<`+github.URL+`/?page=2>; rel="next", <`+github.URL+`/?page=3>; rel="last"`)
			_, _ = w.Write([]byte(`[{"tag_name":"v0.3.0","body":"Fixes"},{"tag_name":"v0.0.9","body":"Backport"}]`))
		case "2":
			w.Header().Set("Link", `<`+github.URL+`/?page=3>; rel="next"`)
			_, _ = w.Write([]byte(`[{"tag_name":"v0.2.0","body":"## Manual step\r\nMove the data."},{"tag_name":"v0.1.0","body":""}]`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer github.Close()
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0", "docker"

	service := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: github.URL})
	mux := http.NewServeMux()
	service.Register(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/check", nil))
	var view updatesView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || view.Message != "" || view.Latest == nil || view.Latest.Version != "v0.3.0" ||
		len(view.ManualSteps) != 1 || view.ManualSteps[0].Version != "v0.2.0" || requests.Load() != 2 {
		t.Fatalf("paged check = %s after %d requests", response.Body.String(), requests.Load())
	}
	// Source builds read the first page only, to show the newest release, and never claim to be behind.
	Version, Install = "v0.1.0-12-gabcdef", ""
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/check", nil))
	var source updatesView
	if err := json.Unmarshal(response.Body.Bytes(), &source); err != nil || source.Latest == nil || source.Latest.Version != "v0.3.0" || source.UpdateAvailable || source.ManualSteps != nil || requests.Load() != 3 {
		t.Fatalf("source check = %s after %d requests", response.Body.String(), requests.Load())
	}
}

func TestUpdateChecksPinOriginOnRedirectAndPagination(t *testing.T) {
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0", "native"

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"tag_name":"v9.9.9","body":"evil"}]`))
	}))
	defer other.Close()

	var redirectHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits.Add(1)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, other.URL+"/releases", http.StatusFound)
		case "/bad-link":
			w.Header().Set("Link", `<`+other.URL+`/?page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"tag_name":"v0.2.0","body":"page 1"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer primary.Close()

	svcRedirect := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: primary.URL + "/redirect"})
	if err := svcRedirect.checkUpdates(t.Context()); err == nil || !strings.Contains(err.Error(), "untrusted host") {
		t.Fatalf("cross-origin redirect = %v, want untrusted host error", err)
	}

	svcLink := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: primary.URL + "/bad-link"})
	if err := svcLink.checkUpdates(t.Context()); err == nil || !strings.Contains(err.Error(), "untrusted host") {
		t.Fatalf("cross-origin Link pagination = %v, want untrusted host error", err)
	}
	if view := svcLink.updatesView(t.Context()); view.Latest != nil {
		t.Fatalf("untrusted pagination must not commit partial releases: %+v", view)
	}
}
