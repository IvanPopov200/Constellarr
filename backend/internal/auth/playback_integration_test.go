package auth_test

import (
	"cmp"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
)

type playbackResponse struct {
	ServerURL        string `json:"serverURL"`
	UserID           string `json:"userId"`
	AccessToken      string `json:"accessToken"`
	Error            string `json:"error"`
	Code             string `json:"code"`
	Permission       string `json:"permission"`
	PasswordRequired bool   `json:"passwordRequired"`
}

const daveJellyfinID = "d4000000000000000000000000000004"

func (e *env) playback(t *testing.T, creds credentials, password string, want int) playbackResponse {
	t.Helper()
	method, body := http.MethodGet, any(nil)
	if password != "" {
		method, body = http.MethodPost, map[string]string{"password": password}
	}
	recorder := e.do(t, method, "/api/v1/playback/session", body, creds)
	if recorder.Code != want {
		t.Errorf("%s playback session: %d, want %d (%s)", method, recorder.Code, want, recorder.Body.String())
	}
	if want == http.StatusOK && recorder.Header().Get("Cache-Control") != "no-store" {
		t.Error("a playback session carries a token and must not be cached")
	}
	return decode[playbackResponse](t, recorder)
}

// jellyfinTarget connects the service to whichever fake is current, so a test can move it to another server; the public URL defaults to the fake's own.
func jellyfinTarget(current *atomic.Pointer[fakeJellyfin], public string) auth.Option {
	return auth.WithJellyfin(func(context.Context) (string, string, string, error) {
		return current.Load().URL, jellyfinKey, cmp.Or(public, current.Load().URL), nil
	})
}

// playbackEnv syncs Jellyfin so "Dave" is linked to daveJellyfinID and issues a paired device token without an initial playback token.
func playbackEnv(t *testing.T, options ...auth.Option) (*env, credentials, auth.User, credentials) {
	t.Helper()
	e := newEnv(t, options...)
	admin, _ := e.setupAdmin(t)
	e.syncJellyfin(t, admin)
	dave := e.usersByName(t, admin)["Dave"]
	phone := e.newDeviceToken(t, dave.ID, "Pixel 9")
	return e, admin, dave, phone
}

func TestPlaybackSessionHandsJellyfinTokensToDevices(t *testing.T) {
	fake := newFakeJellyfin(t)
	var current atomic.Pointer[fakeJellyfin]
	e := newEnv(t, auth.WithJellyfin(func(context.Context) (string, string, string, error) {
		target := current.Load()
		if target == nil {
			return "", "", "", nil
		}
		return target.URL, jellyfinKey, "https://media.example.com/jellyfin/", nil
	}))
	admin, _ := e.setupAdmin(t)
	dave := e.createUser(t, admin, "dave", "dave-lantern-42", []string{"viewer"})
	_, adminPhone := e.device(t, e.deviceSignIn(t, "local", "admin", adminPassword))
	_, phone := e.device(t, e.deviceSignIn(t, "local", "dave", "dave-lantern-42"))
	current.Store(fake)

	if got := e.playback(t, phone, "", http.StatusConflict); !strings.Contains(got.Error, "not linked") {
		t.Fatalf("an unlinked account must explain itself: %+v", got)
	}
	e.check(t, admin, http.MethodPost, "/api/v1/users/"+dave.ID+"/jellyfin", http.StatusOK)
	if got := e.playback(t, admin, "", http.StatusForbidden); got.AccessToken != "" || got.Code != "device_token_required" {
		t.Fatalf("the web app must never receive a Jellyfin token: %+v", got)
	}
	// The phone tells a token it cannot use apart from an account the owner has to grant access.
	queueOnly := credentials{bearer: e.createToken(t, admin, map[string]any{"name": "queue", "permissions": []string{"downloads.read"}}).Secret}
	if got := e.playback(t, queueOnly, "", http.StatusForbidden); got.Code != "permission_denied" || got.Permission != "library.read" {
		t.Fatalf("a token without library.read = %+v", got)
	}

	// A local account gets its token through Quick Connect approved with the API key, as its own Jellyfin device.
	first := e.playback(t, phone, "", http.StatusOK)
	if first.ServerURL != "https://media.example.com/jellyfin" || first.UserID != daveJellyfinID || first.AccessToken == "" || !fake.live(first.UserID) {
		t.Fatalf("session = %+v", first)
	}
	if again := e.playback(t, phone, "", http.StatusOK); again.AccessToken != first.AccessToken || fake.quickStarts != 1 {
		t.Fatalf("a working token must be reused: %+v after %d Quick Connect requests", again, fake.quickStarts)
	}
	daveDevice := fake.device(first.AccessToken)

	// A token revoked in Jellyfin is replaced; with Quick Connect off the person's Jellyfin password is asked once.
	fake.mu.Lock()
	delete(fake.tokens, first.AccessToken)
	fake.quickOff = true
	fake.mu.Unlock()
	if got := e.playback(t, phone, "", http.StatusConflict); !got.PasswordRequired {
		t.Fatalf("Quick Connect off must ask for the password: %+v", got)
	}
	e.playback(t, phone, "wrong", http.StatusBadRequest)
	e.playback(t, admin, "jf-dave", http.StatusForbidden)
	second := e.playback(t, phone, "jf-dave", http.StatusOK)
	if second.AccessToken == "" || second.AccessToken == first.AccessToken || e.playback(t, phone, "", http.StatusOK).AccessToken != second.AccessToken {
		t.Fatalf("the password must obtain a token that later sessions reuse: %+v", second)
	}
	if fake.device(second.AccessToken) != daveDevice {
		t.Fatalf("an account must keep one Jellyfin device ID, got %q then %q", daveDevice, fake.device(second.AccessToken))
	}

	// A Jellyfin sign-in on the phone keeps a token for that account under its own device ID.
	access, alicePhone := e.device(t, e.deviceSignIn(t, "jellyfin", "alice", "jf-alice"))
	alice := e.playback(t, alicePhone, "", http.StatusOK)
	if alice.AccessToken == "" || fake.quickStarts != 1 || !fake.live(daveJellyfinID) {
		t.Fatal("the sign-in token must serve playback without Quick Connect or ending another account's token")
	}
	if aliceDevice := fake.device(alice.AccessToken); aliceDevice == "" || aliceDevice == daveDevice {
		t.Fatalf("two accounts must play as different Jellyfin devices, got %q and %q", aliceDevice, daveDevice)
	}

	// Unlinking is refused while Jellyfin is connected; deleting ends the Jellyfin tokens.
	e.check(t, admin, http.MethodDelete, "/api/v1/users/"+dave.ID+"/jellyfin", http.StatusConflict)
	e.playback(t, adminPhone, "", http.StatusConflict)
	e.check(t, admin, http.MethodDelete, "/api/v1/users/"+access.User.ID+"/jellyfin", http.StatusConflict)
	e.check(t, admin, http.MethodDelete, "/api/v1/users/"+dave.ID, http.StatusNoContent)
	e.check(t, admin, http.MethodDelete, "/api/v1/users/"+access.User.ID, http.StatusNoContent)
	if !fake.ended(daveJellyfinID) || !fake.ended(access.User.JellyfinID) || !eventually(func() bool { return e.tokenRows(t) == 0 }) {
		t.Fatal("deleting linked accounts must end their Jellyfin tokens")
	}
}

func TestPlaybackNeedsAPublicURL(t *testing.T) {
	fake := newFakeJellyfin(t)
	e, _, _, phone := playbackEnv(t, auth.WithJellyfin(func(context.Context) (string, string, string, error) { return fake.URL, jellyfinKey, "", nil }))
	if got := e.playback(t, phone, "", http.StatusConflict); !strings.Contains(got.Error, "public URL") || fake.quickStarts != 0 {
		t.Fatalf("without a public URL the server address must not be handed out: %+v", got)
	}
}

func TestPlaybackIssuanceLosesToDisable(t *testing.T) {
	fake := newFakeJellyfin(t)
	e, admin, dave, phone := playbackEnv(t, fake.option())
	_, alicePhone := e.device(t, e.deviceSignIn(t, "jellyfin", "alice", "jf-alice"))
	fake.approving, fake.release = make(chan struct{}), make(chan struct{})
	issued := make(chan playbackResponse, 1)
	go func() { issued <- e.playback(t, phone, "", http.StatusConflict) }()
	<-fake.approving

	// Another account's session does not wait for dave's issuance.
	if got := e.playback(t, alicePhone, "", http.StatusOK); got.AccessToken == "" {
		t.Fatal("another account's session must be answered while dave's waits on Jellyfin")
	}
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+dave.ID, map[string]bool{"active": false}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("disable dave: %d", recorder.Code)
	}
	close(fake.release)
	if got := <-issued; got.AccessToken != "" || !fake.ended(daveJellyfinID) {
		t.Fatalf("a token issued while the account was disabled must be ended, not returned: %+v", got)
	}
	var pending int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM auth_jellyfin_tokens t JOIN auth_users u ON u.id = t.user_id WHERE u.name = 'dave'`).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("the disabled account must hold no token: %d, %v", pending, err)
	}
}

func TestPlaybackTokensStayBoundToTheirServer(t *testing.T) {
	first, second := newFakeJellyfin(t), newFakeJellyfin(t)
	var current atomic.Pointer[fakeJellyfin]
	current.Store(first)
	e, _, _, phone := playbackEnv(t, jellyfinTarget(&current, ""))
	old := e.playback(t, phone, "", http.StatusOK)
	if old.ServerURL != first.URL || !first.live(daveJellyfinID) {
		t.Fatalf("session = %+v", old)
	}
	current.Store(second)
	fresh := e.playback(t, phone, "", http.StatusOK)
	if fresh.ServerURL != second.URL || !second.live(daveJellyfinID) || fresh.AccessToken == old.AccessToken {
		t.Fatalf("a new server must issue a new token: %+v", fresh)
	}
	if !first.ended(daveJellyfinID) || first.logouts != 1 {
		t.Fatalf("the old server's token must be ended there, logouts = %d", first.logouts)
	}

	// An old server that cannot end a token is tried once, in the background, and then forgotten.
	second.logoutGate, second.logoutDown = make(chan struct{}), true
	release := sync.OnceFunc(func() { close(second.logoutGate) })
	defer release()
	current.Store(first)
	started := time.Now()
	if e.playback(t, phone, "", http.StatusOK); time.Since(started) > 2*time.Second {
		t.Fatalf("a session must not wait for an old server's logout, took %v", time.Since(started))
	}
	release()
	if !eventually(func() bool { return e.tokenRows(t) == 1 }) || !second.live(daveJellyfinID) {
		t.Fatal("a token the old server would not end must be dropped after one attempt")
	}
}

func TestSigningOutAPhoneEndsItsJellyfinToken(t *testing.T) {
	fake := newFakeJellyfin(t)
	e, admin, dave, phone := playbackEnv(t, fake.option())
	spare := e.newDeviceToken(t, dave.ID, "iPhone")
	lost := e.playback(t, phone, "", http.StatusOK)

	e.check(t, phone, http.MethodDelete, "/api/v1/auth/devices/current", http.StatusNoContent)
	if !eventually(func() bool { return fake.device(lost.AccessToken) == "" }) {
		t.Fatal("signing a phone out must end the Jellyfin token it may still hold")
	}
	fresh := e.playback(t, spare, "", http.StatusOK)
	if fresh.AccessToken == "" || fresh.AccessToken == lost.AccessToken {
		t.Fatalf("a remaining phone must get a new token: %+v", fresh)
	}
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+dave.ID+"/password", map[string]string{"password": "dave-harbor-77"}, admin); recorder.Code != http.StatusNoContent {
		t.Fatalf("reset dave's password: %d", recorder.Code)
	}
	if !fake.ended(daveJellyfinID) {
		t.Fatal("a password reset signs phones out and must end the Jellyfin token")
	}
}

func (e *env) tokenRows(t *testing.T) int {
	t.Helper()
	var rows int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM auth_jellyfin_tokens`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestPlaybackFailuresNameTheirCause(t *testing.T) {
	fake := newFakeJellyfin(t)
	e, _, _, phone := playbackEnv(t, fake.option())

	// A rejected API key is reported as such, not as Quick Connect being off or a wrong password, and never counts as a guess.
	fake.mu.Lock()
	fake.key = "rotated"
	fake.mu.Unlock()
	if got := e.playback(t, phone, "", http.StatusBadGateway); !strings.Contains(got.Error, "API key") || got.PasswordRequired {
		t.Fatalf("a refused Quick Connect approval must point at the API key: %+v", got)
	}
	for attempt := 0; attempt < 9; attempt++ {
		if got := e.playback(t, phone, "jf-dave", http.StatusBadGateway); !strings.Contains(got.Error, "API key") {
			t.Fatalf("a refused user lookup must point at the API key: %+v", got)
		}
	}

	// Wrong Jellyfin passwords from a phone have their own limit and never block sign-in from that address.
	fake.mu.Lock()
	fake.key, fake.quickOff = jellyfinKey, true
	fake.mu.Unlock()
	for attempt := 0; attempt < 8; attempt++ {
		e.playback(t, phone, "wrong", http.StatusBadRequest)
	}
	e.playback(t, phone, "jf-dave", http.StatusTooManyRequests)
	if recorder := e.login(t, "admin", adminPassword); recorder.Code != http.StatusOK {
		t.Fatalf("playback password attempts must not lock out sign-in: %d", recorder.Code)
	}
}

func TestPlaybackRefusesATokenRetiredDuringItsCheck(t *testing.T) {
	fake := newFakeJellyfin(t)
	e, admin, dave, phone := playbackEnv(t, fake.option())
	e.playback(t, phone, "", http.StatusOK)
	fake.meGate, fake.meIn = make(chan struct{}), make(chan struct{})
	checked := make(chan playbackResponse, 1)
	go func() { checked <- e.playback(t, phone, "", http.StatusConflict) }()
	<-fake.meIn
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+dave.ID, map[string]bool{"active": false}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("disable dave: %d", recorder.Code)
	}
	close(fake.meGate)
	if got := <-checked; got.AccessToken != "" || !fake.ended(daveJellyfinID) {
		t.Fatalf("a token retired while Jellyfin checked it must not be handed out: %+v", got)
	}
}

// queuedTokens prepares a database holding tokens that wait to be ended on server, as after a restore without a Jellyfin connection.
func queuedTokens(t *testing.T, server string, tokens ...string) (*auth.Service, func() int) {
	return queuedTokensWithOpts(t, server, nil, tokens...)
}

func queuedTokensWithOpts(t *testing.T, server string, opts []auth.Option, tokens ...string) (*auth.Service, func() int) {
	t.Helper()
	pool := authSchemaPool(t)
	applyAuthMigration(t, pool)
	for _, token := range tokens {
		if _, err := pool.Exec(context.Background(), `INSERT INTO auth_jellyfin_tokens (token, server) VALUES (?1, ?2)`, token, server); err != nil {
			t.Fatal(err)
		}
	}
	service, err := auth.New(context.Background(), pool, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return service, func() int {
		var rows int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM auth_jellyfin_tokens`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
}

func TestQueuedTokensAreEndedAfterARestart(t *testing.T) {
	fake := newFakeJellyfin(t)
	fake.mu.Lock()
	fake.tokens["carried"] = fakeToken{daveJellyfinID, "constellarr-" + daveJellyfinID}
	fake.mu.Unlock()
	service, rows := queuedTokens(t, fake.URL, "carried")
	service.Start(context.Background())
	t.Cleanup(service.Close)
	if !fake.ended(daveJellyfinID) || !eventually(func() bool { return rows() == 0 }) {
		t.Fatal("a token queued before a restart must be ended without waiting for an unrelated action")
	}
}

func TestRevocationNeverHoldsUpShutdown(t *testing.T) {
	fake := newFakeJellyfin(t)
	fake.logoutGate = make(chan struct{})
	defer close(fake.logoutGate)
	service, rows := queuedTokens(t, fake.URL, "hung-1", "hung-2", "hung-3")
	service.Start(context.Background())
	if !eventually(func() bool { return fake.logoutsHeld.Load() == 1 }) {
		t.Fatal("the worker must try the queued tokens")
	}
	started := time.Now()
	service.Close()
	if elapsed := time.Since(started); elapsed > 2*time.Second || fake.logoutsHeld.Load() != 1 {
		t.Fatalf("shutdown must cancel a pending logout at once, took %v after %d attempts", elapsed, fake.logoutsHeld.Load())
	}
	if rows() != 3 {
		t.Fatal("a logout cut short by shutdown is not the one attempt an old server gets")
	}
}

func TestPlaybackAndAuthRefusePublicCleartextHTTP(t *testing.T) {
	fake := newFakeJellyfin(t)
	fakeTLS := httptest.NewTLSServer(fake.Config.Handler)
	t.Cleanup(fakeTLS.Close)
	var serverAddr, publicAddr atomic.Value
	serverAddr.Store(fake.URL)
	publicAddr.Store(fake.URL)

	base := http.DefaultTransport
	var outboundCalls atomic.Int32
	var reroute atomic.Bool
	dialer := &net.Dialer{}
	tr := base.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		outboundCalls.Add(1)
		if reroute.Load() {
			if _, port, _ := net.SplitHostPort(addr); port == "8920" {
				return dialer.DialContext(ctx, network, fakeTLS.Listener.Addr().String())
			}
			return dialer.DialContext(ctx, network, fake.Listener.Addr().String())
		}
		return dialer.DialContext(ctx, network, addr)
	}
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = base })

	serverAddr.Store("")
	publicAddr.Store("")
	e := newEnv(t, auth.WithJellyfin(func(context.Context) (string, string, string, error) {
		return serverAddr.Load().(string), jellyfinKey, publicAddr.Load().(string), nil
	}))
	admin, _ := e.setupAdmin(t)
	dave := e.createUser(t, admin, "dave", "dave-lantern-42", []string{"viewer"})
	phone := e.newDeviceToken(t, dave.ID, "Pixel 9")
	unlinked := e.createUser(t, admin, "alice", "alice-lantern-42", []string{"viewer"})
	unlinkedPhone := e.newDeviceToken(t, unlinked.ID, "iPhone")
	bob := e.createUser(t, admin, "bob", "bob-lantern-42", []string{"viewer"})

	// Connect Jellyfin on loopback, link dave and alice, and obtain dave's saved token so the saved-token path is exercised too.
	serverAddr.Store(fake.URL)
	publicAddr.Store(fake.URL)
	e.check(t, admin, http.MethodPost, "/api/v1/users/"+dave.ID+"/jellyfin", http.StatusOK)
	e.check(t, admin, http.MethodPost, "/api/v1/users/"+unlinked.ID+"/jellyfin", http.StatusOK)
	e.playback(t, phone, "", http.StatusOK)

	// Switch to public plain HTTP and turn Quick Connect off; every credential-bearing endpoint must refuse before any outbound call.
	fake.mu.Lock()
	fake.quickOff = true
	fake.mu.Unlock()
	serverAddr.Store("http://jellyfin.example.com:8096")
	publicAddr.Store("https://media.example.com")
	outboundCalls.Store(0)

	if got := e.playback(t, phone, "", http.StatusConflict); got.Code != "jellyfin_cleartext" || got.AccessToken != "" || got.PasswordRequired {
		t.Fatalf("GET playback with saved token on public HTTP = %+v", got)
	}
	if got := e.playback(t, unlinkedPhone, "", http.StatusConflict); got.Code != "jellyfin_cleartext" || got.PasswordRequired {
		t.Fatalf("GET playback without token and Quick Connect off on public HTTP = %+v", got)
	}
	if got := e.playback(t, phone, "jf-dave", http.StatusConflict); got.Code != "jellyfin_cleartext" || got.AccessToken != "" {
		t.Fatalf("POST playback password on public HTTP = %+v", got)
	}
	if rec := e.jellyfinLogin(t, "alice", "jf-alice"); rec.Code != http.StatusConflict {
		t.Fatalf("POST /api/v1/auth/jellyfin on public HTTP = %d %s", rec.Code, rec.Body.String())
	} else if body := decode[playbackResponse](t, rec); body.Code != "jellyfin_cleartext" {
		t.Fatalf("POST /api/v1/auth/jellyfin code = %+v", body)
	}
	if rec := e.deviceSignIn(t, "jellyfin", "alice", "jf-alice"); rec.Code != http.StatusConflict {
		t.Fatalf("POST /api/v1/auth/devices jellyfin on public HTTP = %d %s", rec.Code, rec.Body.String())
	} else if body := decode[playbackResponse](t, rec); body.Code != "jellyfin_cleartext" {
		t.Fatalf("POST /api/v1/auth/devices jellyfin code = %+v", body)
	}
	if rec := e.do(t, http.MethodPost, "/api/v1/users/"+bob.ID+"/jellyfin", nil, admin); rec.Code != http.StatusConflict {
		t.Fatalf("POST /api/v1/users/{id}/jellyfin on public HTTP = %d %s", rec.Code, rec.Body.String())
	} else if body := decode[playbackResponse](t, rec); body.Code != "jellyfin_cleartext" {
		t.Fatalf("POST /api/v1/users/{id}/jellyfin code = %+v", body)
	}
	if rec := e.do(t, http.MethodPost, "/api/v1/users/jellyfin/sync", nil, admin); rec.Code != http.StatusConflict {
		t.Fatalf("POST /api/v1/users/jellyfin/sync on public HTTP = %d %s", rec.Code, rec.Body.String())
	} else if body := decode[playbackResponse](t, rec); body.Code != "jellyfin_cleartext" || !strings.Contains(body.Error, "unencrypted HTTP") {
		t.Fatalf("POST /api/v1/users/jellyfin/sync body = %+v", body)
	}
	if got := outboundCalls.Load(); got != 0 {
		t.Fatalf("public plain HTTP must make zero outbound requests, made %d", got)
	}

	// Playback allows a public HTTP publicURL when Constellarr reaches Jellyfin privately; the mobile app handles client-side consent for serverURL.
	serverAddr.Store(fake.URL)
	publicAddr.Store("http://jellyfin.example.com:8096")
	if got := e.playback(t, phone, "", http.StatusOK); got.ServerURL != "http://jellyfin.example.com:8096" || got.AccessToken == "" {
		t.Fatalf("GET playback with private serverURL and public HTTP publicURL = %+v", got)
	}

	// Queued token revocation for a retired public plain HTTP server drops the token without sending it,
	// whereas a queued token for the current Jellyfin server stays queued when refused as cleartext.
	outboundCalls.Store(0)
	revoker, rows := queuedTokens(t, "http://jellyfin.example.com:8096", "cleartext-token")
	revoker.Start(context.Background())
	t.Cleanup(revoker.Close)
	if !eventually(func() bool { return rows() == 0 }) {
		t.Fatal("queued token for retired public plain HTTP server must be dropped")
	}
	if got := outboundCalls.Load(); got != 0 {
		t.Fatalf("revoking a public HTTP token must make zero outbound requests, made %d", got)
	}

	curRevoker, curRows := queuedTokensWithOpts(t, "http://jellyfin.example.com:8096", []auth.Option{
		auth.WithJellyfin(func(context.Context) (string, string, string, error) {
			return "http://jellyfin.example.com:8096", "secret-key", "", nil
		}),
	}, "current-cleartext-token")
	curRevoker.Start(context.Background())
	t.Cleanup(curRevoker.Close)
	time.Sleep(150 * time.Millisecond)
	if curRows() != 1 || outboundCalls.Load() != 0 {
		t.Fatalf("queued token for current refused server = rows:%d calls:%d; want 1, 0", curRows(), outboundCalls.Load())
	}

	// Public HTTPS and private HTTP addresses must continue to work normally.
	fake.mu.Lock()
	fake.quickOff = false
	fake.mu.Unlock()
	reroute.Store(true)
	for _, addr := range []string{
		"https://jellyfin.example.com:8920",
		"http://192.168.1.5:8096",
		"http://localhost:8096",
	} {
		serverAddr.Store(addr)
		publicAddr.Store(addr)
		if rec := e.jellyfinLogin(t, "alice", "jf-alice"); rec.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/auth/jellyfin with allowed %s = %d %s", addr, rec.Code, rec.Body.String())
		}
		if got := e.playback(t, phone, "", http.StatusOK); got.AccessToken == "" {
			t.Fatalf("GET playback with allowed %s = %+v", addr, got)
		}
	}
}
