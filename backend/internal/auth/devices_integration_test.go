package auth_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
)

type deviceResponse struct {
	User  auth.User `json:"user"`
	Token string    `json:"token"`
	ID    string    `json:"id"`
}

func (e *env) deviceSignIn(t *testing.T, method, name, password string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, http.MethodPost, "/api/v1/auth/devices", map[string]string{"name": name, "password": password, "method": method, "device": "Pixel 9"}, credentials{})
}

func (e *env) device(t *testing.T, recorder *httptest.ResponseRecorder) (deviceResponse, credentials) {
	t.Helper()
	if recorder.Code != http.StatusOK || sessionCookie(t, recorder) != "" {
		t.Fatalf("device access: %d %s", recorder.Code, recorder.Body.String())
	}
	access := decode[deviceResponse](t, recorder)
	if access.Token == "" || access.ID == "" {
		t.Fatalf("device access = %s", recorder.Body.String())
	}
	return access, credentials{bearer: access.Token}
}

func (e *env) startPairing(t *testing.T, creds credentials) string {
	t.Helper()
	recorder := e.do(t, http.MethodPost, "/api/v1/auth/devices/pair/start", nil, creds)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("pair start: %d %s", recorder.Code, recorder.Body.String())
	}
	return decode[map[string]string](t, recorder)["code"]
}

func (e *env) pair(t *testing.T, code string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, http.MethodPost, "/api/v1/auth/devices/pair", map[string]string{"code": code, "device": "iPhone"}, credentials{})
}

func TestDeviceSignInWithAccountPermissions(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.setupAdmin(t)
	viewer := e.createUser(t, admin, "viewer", viewerPassword, []string{"viewer"})
	manual := e.createToken(t, credentials{cookie: sessionCookie(t, e.login(t, "viewer", viewerPassword))}, map[string]any{"name": "script"})

	if recorder := e.deviceSignIn(t, "local", "viewer", "wrong-password"); recorder.Code != http.StatusBadRequest || sessionCookie(t, recorder) != "" {
		t.Fatalf("wrong password: %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := e.deviceSignIn(t, "ldap", "viewer", viewerPassword); recorder.Code != http.StatusBadRequest {
		t.Fatalf("unknown method: %d", recorder.Code)
	}
	access, phone := e.device(t, e.deviceSignIn(t, "local", "Viewer", viewerPassword))
	if access.User.ID != viewer.ID || !slices.Equal(access.User.Permissions, viewer.Permissions) {
		t.Fatalf("device user = %+v", access.User)
	}
	e.check(t, phone, http.MethodGet, "/api/v1/movies", http.StatusOK)
	e.check(t, phone, http.MethodPost, "/api/v1/movies", http.StatusForbidden)

	// The device follows the account's roles instead of a fixed scope.
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+viewer.ID, map[string]any{"roles": []string{"operator"}}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("promote: %d", recorder.Code)
	}
	e.check(t, phone, http.MethodPost, "/api/v1/movies", http.StatusOK)

	// A device token cannot reach the cookie-only credential routes.
	e.check(t, phone, http.MethodGet, "/api/v1/auth/tokens", http.StatusForbidden)
	e.check(t, phone, http.MethodPut, "/api/v1/auth/password", http.StatusForbidden)
	e.check(t, phone, http.MethodPost, "/api/v1/auth/devices/pair/start", http.StatusForbidden)

	session := credentials{cookie: sessionCookie(t, e.login(t, "viewer", viewerPassword))}
	listed := decode[[]auth.Token](t, e.do(t, http.MethodGet, "/api/v1/auth/tokens", nil, session))
	if len(listed) != 2 || !listed[0].Device || listed[0].Name != "Pixel 9" || listed[0].ExpiresAt != nil || listed[1].Device {
		t.Fatalf("tokens = %+v", listed)
	}

	// Changing the password signs devices out but keeps hand-made API tokens.
	changed := e.do(t, http.MethodPut, "/api/v1/auth/password", map[string]string{"currentPassword": viewerPassword, "newPassword": "rotated-lantern-42"}, session)
	if changed.Code != http.StatusNoContent {
		t.Fatalf("password change: %d %s", changed.Code, changed.Body.String())
	}
	e.check(t, phone, http.MethodGet, "/api/v1/movies", http.StatusUnauthorized)
	e.check(t, credentials{bearer: manual.Secret}, http.MethodGet, "/api/v1/movies", http.StatusOK)

	// An administrator reset does the same.
	_, phone = e.device(t, e.deviceSignIn(t, "local", "viewer", "rotated-lantern-42"))
	if reset := e.do(t, http.MethodPut, "/api/v1/users/"+viewer.ID+"/password", map[string]string{"password": "reset-lantern-42"}, admin); reset.Code != http.StatusNoContent {
		t.Fatalf("reset: %d", reset.Code)
	}
	e.check(t, phone, http.MethodGet, "/api/v1/movies", http.StatusUnauthorized)

	// Phone sign-in shares the browser's limiter and audit events.
	for attempt := 0; attempt < 8; attempt++ {
		e.deviceSignIn(t, "local", "viewer", "wrong-password")
	}
	if blocked := e.login(t, "viewer", "reset-lantern-42"); blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("browser sign-in after phone failures: %d", blocked.Code)
	}
	if blocked := e.deviceSignIn(t, "local", "viewer", "reset-lantern-42"); blocked.Code != http.StatusTooManyRequests || blocked.Header().Get("Retry-After") == "" {
		t.Fatalf("limited phone sign-in: %d", blocked.Code)
	}
	audit := decode[[]auth.AuditEntry](t, e.do(t, http.MethodGet, "/api/v1/audit?limit=200", nil, admin))
	var events []string
	for _, entry := range audit {
		events = append(events, entry.Action+":"+entry.Outcome)
	}
	for _, want := range []string{"login:failure", "login:success", "device.create:success"} {
		if !slices.Contains(events, want) {
			t.Fatalf("audit lacks %s: %v", want, events)
		}
	}
}

func TestDeviceSignInWithJellyfin(t *testing.T) {
	fake := newFakeJellyfin(t)
	e := newEnv(t, fake.option())
	e.setupAdmin(t)
	if recorder := e.deviceSignIn(t, "jellyfin", "alice", "wrong"); recorder.Code != http.StatusBadRequest {
		t.Fatalf("wrong Jellyfin password: %d", recorder.Code)
	}
	access, phone := e.device(t, e.deviceSignIn(t, "jellyfin", "alice", "jf-alice"))
	if access.User.Name != "Alice" || access.User.HasPassword {
		t.Fatalf("Jellyfin device user = %+v", access.User)
	}
	e.check(t, phone, http.MethodGet, "/api/v1/movies", http.StatusOK)
	if !fake.live(access.User.JellyfinID) {
		t.Fatal("the Jellyfin token from sign-in must be kept for playback")
	}
}

func TestDevicePairingAndSelfRevocation(t *testing.T) {
	e := newEnv(t)
	admin, setup := e.setupAdmin(t)
	adminID := decode[auth.User](t, setup).ID

	code := e.startPairing(t, admin)
	access, phone := e.device(t, e.pair(t, code))
	if access.User.ID != adminID {
		t.Fatalf("paired account = %+v", access.User)
	}
	e.check(t, phone, http.MethodGet, "/api/v1/users", http.StatusOK)
	if again := e.pair(t, code); again.Code != http.StatusBadRequest {
		t.Fatalf("second use of a code: %d", again.Code)
	}

	// Starting again replaces the earlier code.
	first, second := e.startPairing(t, admin), e.startPairing(t, admin)
	if recorder := e.pair(t, first); recorder.Code != http.StatusBadRequest {
		t.Fatalf("replaced code: %d", recorder.Code)
	}
	auth.ExpirePairings(e.service)
	if recorder := e.pair(t, second); recorder.Code != http.StatusBadRequest {
		t.Fatalf("expired code: %d", recorder.Code)
	}

	// Signing out on the phone revokes that token only.
	_, other := e.device(t, e.pair(t, e.startPairing(t, admin)))
	e.check(t, admin, http.MethodDelete, "/api/v1/auth/devices/current", http.StatusBadRequest)
	e.check(t, phone, http.MethodDelete, "/api/v1/auth/devices/current", http.StatusNoContent)
	e.check(t, phone, http.MethodGet, "/api/v1/movies", http.StatusUnauthorized)
	e.check(t, other, http.MethodGet, "/api/v1/movies", http.StatusOK)
	e.check(t, admin, http.MethodGet, "/api/v1/auth/me", http.StatusOK)

	// Three refused codes above and five guesses reach the per-address limit.
	for attempt := 0; attempt < 5; attempt++ {
		e.pair(t, "guess")
	}
	code = e.startPairing(t, admin)
	if blocked := e.pair(t, code); blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("pairing after guesses: %d %s", blocked.Code, blocked.Body.String())
	}
}
