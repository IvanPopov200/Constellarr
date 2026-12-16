package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mnightingale/rapidyenc"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

type streamEvent struct {
	topic string
	data  map[string]any
}

type eventEnv struct {
	server  *httptest.Server
	pool    *db.Pool
	manager *downloads.Manager
	cookie  string
}

func newEventEnv(t *testing.T) eventEnv {
	t.Helper()
	ctx := context.Background()
	pool := testSchema(t)
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	access, err := auth.New(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.New(pool, api.Services{
		Downloads: manager, Modules: []api.Module{access}, Guard: access.Middleware, Authenticate: access.Authenticate,
	}))
	t.Cleanup(server.Close)
	env := eventEnv{server: server, pool: pool, manager: manager}
	response := env.call(t, http.MethodPost, "/api/v1/auth/setup", `{"name":"admin","password":"correct horse battery"}`, nil)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("setup = %d", response.StatusCode)
	}
	env.cookie = response.Header.Get("Set-Cookie")
	return env
}

func (env eventEnv) call(t *testing.T, method, path, body string, header http.Header) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, env.server.URL+path, strings.NewReader(body))
	req.Header = header.Clone()
	if req.Header == nil {
		req.Header = http.Header{"Cookie": {env.cookie}}
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	return response
}

// stream opens the event stream and returns its events once the server confirmed the connection.
func (env eventEnv) stream(t *testing.T, header http.Header) <-chan streamEvent {
	t.Helper()
	response := env.call(t, http.MethodGet, "/api/v1/events", "", header)
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream = %d %s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	lines := bufio.NewScanner(response.Body)
	if !lines.Scan() || lines.Text() != ": connected" {
		t.Fatalf("first line = %q", lines.Text())
	}
	received := make(chan streamEvent, 1024)
	go func() {
		defer close(received)
		var event streamEvent
		for lines.Scan() {
			name, value, _ := strings.Cut(lines.Text(), ": ")
			switch name {
			case "event":
				event.topic = value
			case "data":
				_ = json.Unmarshal([]byte(value), &event.data)
				received <- event
				event = streamEvent{}
			}
		}
	}()
	return received
}

func next(t *testing.T, received <-chan streamEvent, match func(streamEvent) bool) streamEvent {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case event, open := <-received:
			if !open {
				t.Fatal("the stream closed before the expected event")
			}
			if match(event) {
				return event
			}
		case <-timeout:
			t.Fatal("the expected event never arrived")
		}
	}
}

func about(topic, id string) func(streamEvent) bool {
	return func(event streamEvent) bool { return event.topic == topic && event.data["id"] == id }
}

func TestEventStreamFollowsADownloadFromStartToFinish(t *testing.T) {
	env := newEventEnv(t)
	ctx := context.Background()
	if _, err := env.manager.AddServer(ctx, usenet.Server{Host: "127.0.0.1", Port: nntpServer(t, bytes.Repeat([]byte("film"), 4096)), Connections: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	received := env.stream(t, nil)
	if _, err := env.pool.Exec(ctx, `INSERT INTO downloads (id, release_id, title, nzb) VALUES ('stream-job', 'stream-release', 'Stream Film 2020', ?1)`, streamNZB); err != nil {
		t.Fatal(err)
	}
	env.manager.Start(ctx)

	next(t, received, about(events.Downloads, "stream-job"))
	progress := next(t, received, about(events.Progress, "stream-job"))
	if percent, _ := progress.data["percent"].(float64); progress.data["topic"] != events.Downloads || progress.data["state"] != "downloading" || percent < 0 || percent > 100 {
		t.Fatalf("progress = %v", progress.data)
	}
	for _, key := range []string{"bytesPerSecond", "remainingSeconds"} {
		if _, ok := progress.data[key]; !ok {
			t.Fatalf("progress lacks %s: %v", key, progress.data)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for status := ""; status != "completed"; {
		next(t, received, about(events.Downloads, "stream-job"))
		if time.Now().After(deadline) || env.pool.QueryRow(ctx, `SELECT status FROM downloads WHERE id = 'stream-job'`).Scan(&status) != nil {
			t.Fatalf("the download never completed; last status %q", status)
		}
	}
}

func TestEventStreamFiltersTopicsAndClosesOnRevocation(t *testing.T) {
	env := newEventEnv(t)
	response := env.call(t, http.MethodPost, "/api/v1/auth/tokens", `{"name":"phone","permissions":["library.read"]}`, nil)
	var token struct {
		ID     string `json:"id"`
		Secret string `json:"token"`
	}
	raw, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusCreated || json.Unmarshal(raw, &token) != nil || token.Secret == "" {
		t.Fatalf("create token = %d %s", response.StatusCode, raw)
	}
	var device struct {
		Token string `json:"token"`
	}
	response = env.call(t, http.MethodPost, "/api/v1/auth/devices", `{"name":"admin","password":"correct horse battery","method":"local","device":"Phone"}`, http.Header{})
	if raw, _ := io.ReadAll(response.Body); response.StatusCode != http.StatusOK || json.Unmarshal(raw, &device) != nil || device.Token == "" {
		t.Fatalf("device sign-in = %d %s", response.StatusCode, raw)
	}
	*api.Recheck = 50 * time.Millisecond
	t.Cleanup(func() { *api.Recheck = 5 * time.Second })
	phone := http.Header{"Authorization": {"Bearer " + device.Token}}
	limited := env.stream(t, http.Header{"Authorization": {"Bearer " + token.Secret}})
	devices := env.stream(t, phone)
	admin := env.stream(t, nil)

	events.Publish(events.Downloads, "hidden-job")
	events.Publish(events.Alerts, "7")
	events.PublishUpdate(events.Update{Stage: "downloading", TargetVersion: "v0.2.0"})
	events.Publish(events.Movies, "shown-movie")
	next(t, admin, about(events.Downloads, "hidden-job"))
	next(t, admin, func(event streamEvent) bool {
		return event.topic == events.Updates && event.data["stage"] == "downloading"
	})
	next(t, admin, about(events.Movies, "shown-movie"))
	if event := next(t, limited, func(streamEvent) bool { return true }); event.topic != events.Movies || event.data["id"] != "shown-movie" {
		t.Fatalf("a library-only token received %s %v first", event.topic, event.data)
	}

	next(t, devices, about(events.Downloads, "hidden-job"))

	if response := env.call(t, http.MethodDelete, "/api/v1/auth/tokens/"+token.ID, "", nil); response.StatusCode >= 300 {
		t.Fatalf("revoke = %d", response.StatusCode)
	}
	if response := env.call(t, http.MethodDelete, "/api/v1/auth/devices/current", "", phone); response.StatusCode >= 300 {
		t.Fatalf("device sign-out = %d", response.StatusCode)
	}
	// Each stream may still hold events sent before the revocation, then must say so and close.
	for _, revoked := range []<-chan streamEvent{limited, devices} {
		signedOut(t, revoked)
	}
	events.Publish(events.Movies, "after-revoke")
	next(t, admin, about(events.Movies, "after-revoke"))
}

// signedOut waits for the stream's final signed-out event and its close.
func signedOut(t *testing.T, received <-chan streamEvent) {
	t.Helper()
	last := ""
	for timeout := time.After(5 * time.Second); ; {
		select {
		case event, open := <-received:
			if !open {
				if last != events.SignedOut {
					t.Fatalf("the stream closed after %q, not %q", last, events.SignedOut)
				}
				return
			}
			last = event.topic
		case <-timeout:
			t.Fatal("a stream stayed open after its credential was revoked")
		}
	}
}

// Role changes reach an open stream as account events, and disabling the account ends it with signed-out.
func TestRecommendationEventsReachOnlyTheOwningViewer(t *testing.T) {
	env := newEventEnv(t)
	var owner struct{ ID string }
	response := env.call(t, http.MethodGet, "/api/v1/auth/me", "", nil)
	if err := json.NewDecoder(response.Body).Decode(&owner); err != nil || owner.ID == "" {
		t.Fatal("could not read the signed-in user")
	}
	response = env.call(t, http.MethodPost, "/api/v1/users", `{"name":"viewer","password":"viewer lantern 42","roles":["viewer"]}`, nil)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create viewer = %d", response.StatusCode)
	}
	withToken := func(response *http.Response) <-chan streamEvent {
		t.Helper()
		var result struct{ Token string }
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil || result.Token == "" {
			t.Fatalf("could not sign in: %d", response.StatusCode)
		}
		return env.stream(t, http.Header{"Authorization": {"Bearer " + result.Token}})
	}
	browser := env.stream(t, nil)
	phone := withToken(env.call(t, http.MethodPost, "/api/v1/auth/devices", `{"name":"admin","password":"correct horse battery","device":"Phone"}`, http.Header{}))
	other := withToken(env.call(t, http.MethodPost, "/api/v1/auth/devices", `{"name":"viewer","password":"viewer lantern 42","device":"Tablet"}`, http.Header{}))
	limited := withToken(env.call(t, http.MethodPost, "/api/v1/auth/tokens", `{"name":"limited","permissions":["downloads.read"]}`, nil))

	events.Publish(events.Recommendations, "")
	events.Publish(events.Recommendations, owner.ID)
	events.Publish(events.Downloads, "after-refresh")
	for name, stream := range map[string]<-chan streamEvent{"browser": browser, "phone": phone, "other": other, "limited": limited} {
		first := func() streamEvent { return next(t, stream, func(streamEvent) bool { return true }) }
		if name == "browser" || name == "phone" {
			if event := first(); event.topic != events.Recommendations || event.data == nil || len(event.data) != 0 {
				t.Fatalf("%s wanted one private refresh hint, got %+v", name, event)
			}
		}
		if event := first(); !about(events.Downloads, "after-refresh")(event) {
			t.Fatalf("unexpected event for %s: %+v", name, event)
		}
	}
}

func TestEventStreamReportsAccountChanges(t *testing.T) {
	env := newEventEnv(t)
	*api.Recheck = 50 * time.Millisecond
	t.Cleanup(func() { *api.Recheck = 5 * time.Second })
	response := env.call(t, http.MethodPost, "/api/v1/users", `{"name":"viewer","password":"viewer lantern 42","roles":["viewer"]}`, nil)
	var user struct {
		ID string `json:"id"`
	}
	if raw, _ := io.ReadAll(response.Body); response.StatusCode != http.StatusCreated || json.Unmarshal(raw, &user) != nil {
		t.Fatalf("create user = %d %s", response.StatusCode, raw)
	}
	var device struct {
		Token string `json:"token"`
	}
	response = env.call(t, http.MethodPost, "/api/v1/auth/devices", `{"name":"viewer","password":"viewer lantern 42","method":"local","device":"Phone"}`, http.Header{})
	if raw, _ := io.ReadAll(response.Body); response.StatusCode != http.StatusOK || json.Unmarshal(raw, &device) != nil {
		t.Fatalf("device sign-in = %d %s", response.StatusCode, raw)
	}
	received := env.stream(t, http.Header{"Authorization": {"Bearer " + device.Token}})
	first := func() streamEvent { return next(t, received, func(streamEvent) bool { return true }) }
	setUser := func(body string) {
		if response := env.call(t, http.MethodPut, "/api/v1/users/"+user.ID, body, nil); response.StatusCode != http.StatusOK {
			t.Fatalf("update user %s = %d", body, response.StatusCode)
		}
	}

	setUser(`{"roles":["requester"]}`)
	if event := first(); event.topic != events.Account {
		t.Fatalf("after losing downloads.read the stream sent %s first", event.topic)
	}
	events.Publish(events.Downloads, "hidden")
	events.Publish(events.Requests, "shown")
	if event := first(); event.topic != events.Requests || event.data["id"] != "shown" {
		t.Fatalf("after the account event the stream sent %s %v", event.topic, event.data)
	}
	setUser(`{"roles":["requester","viewer"]}`)
	if event := first(); event.topic != events.Account {
		t.Fatalf("after a new grant the stream sent %s first", event.topic)
	}
	setUser(`{"active":false}`)
	signedOut(t, received)
}

// A recheck that cannot read the credential keeps the stream open instead of signing the client out.
func TestEventStreamSurvivesAFailedCredentialLookup(t *testing.T) {
	env := newEventEnv(t)
	*api.Recheck = 20 * time.Millisecond
	t.Cleanup(func() { *api.Recheck = 5 * time.Second })
	received := env.stream(t, nil)
	ctx := context.Background()
	if _, err := env.pool.Exec(ctx, `ALTER TABLE auth_sessions RENAME TO broken_sessions`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := env.pool.Exec(ctx, `ALTER TABLE broken_sessions RENAME TO auth_sessions`); err != nil {
		t.Fatal(err)
	}
	events.Publish(events.Movies, "after-outage")
	next(t, received, about(events.Movies, "after-outage"))
}

func TestEventStreamAsksALaggingClientToResync(t *testing.T) {
	env := newEventEnv(t)
	received := env.stream(t, nil)
	for range 100_000 {
		events.Publish(events.Downloads, "burst")
	}
	next(t, received, func(event streamEvent) bool { return event.topic == events.Resync })
	// The client stays behind until the server has worked through the burst.
	for quiet := false; !quiet; {
		select {
		case <-received:
		case <-time.After(300 * time.Millisecond):
			quiet = true
		}
	}
	events.Publish(events.Downloads, "after-resync")
	next(t, received, about(events.Downloads, "after-resync"))
}

const streamNZB = `<?xml version="1.0" encoding="UTF-8"?>
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
  <file poster="poster@example.com" date="1136214245" subject="[1/1] - &quot;movie.mkv&quot; yEnc (1/1)">
    <groups><group>alt.binaries.test</group></groups>
    <segments><segment bytes="16384" number="1">stream-part-1@example.com</segment></segments>
  </file>
</nzb>`

// nntpServer answers every article request with one yEnc-encoded movie.mkv part holding payload.
func nntpServer(t *testing.T, payload []byte) int {
	var article bytes.Buffer
	encoder, err := rapidyenc.NewEncoder(&article, rapidyenc.Meta{FileName: "movie.mkv", FileSize: int64(len(payload)), PartNumber: 1, TotalParts: 1, PartSize: int64(len(payload))})
	if err == nil {
		_, err = encoder.Write(payload)
	}
	if err != nil || encoder.Close() != nil {
		t.Fatalf("yEnc encode: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.WriteString(conn, "200 ready\r\n")
				for lines := bufio.NewScanner(conn); lines.Scan(); {
					switch command := strings.ToUpper(lines.Text()); {
					case strings.HasPrefix(command, "BODY"):
						_, _ = io.WriteString(conn, "222 0 body\r\n"+article.String()+".\r\n")
					case strings.HasPrefix(command, "STAT"):
						_, _ = io.WriteString(conn, "223 0 stat\r\n")
					case command == "DATE":
						_, _ = io.WriteString(conn, "111 20261003000000\r\n")
					case command == "QUIT":
						_, _ = io.WriteString(conn, "221 bye\r\n")
						return
					default:
						_, _ = io.WriteString(conn, "500 unknown\r\n")
					}
				}
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

// Creating a request reaches the stream once, with its ID, from the discovery module alone.
func TestRequestCreationPublishesOneEvent(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	tvService, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tvService.Close)
	access, err := auth.New(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	requests, err := discovery.New(ctx, pool, movieService, tvService, discovery.Options{
		Can: func(r *http.Request, permission string) bool {
			principal, _ := auth.FromContext(r.Context())
			return principal.Can(permission)
		},
		Actor: func(r *http.Request) (string, bool) {
			principal, _ := auth.FromContext(r.Context())
			return principal.UserID, principal.Can(auth.PermRequestsApprove)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(requests.Close)
	server := httptest.NewServer(api.New(pool, api.Services{
		Downloads: manager, Movies: movieService, TV: tvService, Modules: []api.Module{access, requests}, Guard: access.Middleware, Authenticate: access.Authenticate,
	}))
	t.Cleanup(server.Close)
	env := eventEnv{server: server, pool: pool, manager: manager}
	response := env.call(t, http.MethodPost, "/api/v1/auth/setup", `{"name":"admin","password":"correct horse battery"}`, nil)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("setup = %d", response.StatusCode)
	}
	env.cookie = response.Header.Get("Set-Cookie")
	received := env.stream(t, nil)
	response = env.call(t, http.MethodPost, "/api/v1/requests", `{"mediaType":"movie","providerId":"tt0133093","title":"The Matrix","year":1999}`, nil)
	var created discovery.Request
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil || response.StatusCode != http.StatusCreated || created.ID == "" {
		t.Fatalf("create = %d %+v %v", response.StatusCode, created, err)
	}
	var seen []map[string]any
	for quiet := time.After(time.Second); ; {
		select {
		case event := <-received:
			if event.topic == events.Requests {
				seen = append(seen, event.data)
			}
			continue
		case <-quiet:
		}
		break
	}
	if len(seen) != 1 || seen[0]["id"] != created.ID {
		t.Fatalf("request events = %v; want one about %s", seen, created.ID)
	}
}
