package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
)

const jellyfinKey = "fixture-api-key"

// fakeJellyfin serves the sanitized /Users fixture and checks the request contract of Jellyfin 10.10.
// Like Jellyfin, it keeps one token per user and device ID, so a new sign-in from the same device ends the previous token.
type fakeJellyfin struct {
	*httptest.Server
	mu          sync.Mutex
	key         string
	serverID    string
	users       []map[string]any
	passwords   map[string]string
	nextID      int
	logouts     int
	tokens      map[string]fakeToken
	issued      int
	quickOff    bool
	quickStarts int
	approved    map[string]string
	// onCreateUser runs right after POST /Users/New inserts a user, outside mu, so tests can inject races.
	onCreateUser func(name, id string)
	// resetPasswordSawTrue records if any Password call sent ResetPassword: true.
	resetPasswordSawTrue bool
	// infoStatus, authStatus, and emptyCreateID let tests inject error and malformed responses.
	infoStatus    int
	authStatus    int
	emptyCreateID bool
	// approving, when set, is signalled as Quick Connect approval starts, which then waits for release.
	approving, release chan struct{}
	// logoutGate, when set, holds every logout until it closes; logoutDown then fails it.
	logoutGate  chan struct{}
	logoutDown  bool
	logoutsHeld atomic.Int32
	// meGate, when set, holds /Users/Me after signalling meIn.
	meGate, meIn chan struct{}
}

type fakeToken struct{ user, device string }

var (
	tokenHeader  = regexp.MustCompile(`Token="([^"]*)"`)
	deviceHeader = regexp.MustCompile(`DeviceId="([^"]*)"`)
)

func headerToken(r *http.Request) string {
	if match := tokenHeader.FindStringSubmatch(r.Header.Get("Authorization")); match != nil {
		return match[1]
	}
	return ""
}

// signIn issues a token for the user on the request's device, ending the user's earlier token there; callers hold mu.
func (f *fakeJellyfin) signIn(w http.ResponseWriter, r *http.Request, user map[string]any) {
	device := deviceHeader.FindStringSubmatch(r.Header.Get("Authorization"))[1]
	for token, held := range f.tokens {
		if held == (fakeToken{user["Id"].(string), device}) {
			delete(f.tokens, token)
		}
	}
	f.issued++
	token := fmt.Sprintf("jellyfin-token-%p-%d", f, f.issued)
	f.tokens[token] = fakeToken{user["Id"].(string), device}
	_ = json.NewEncoder(w).Encode(map[string]any{"User": user, "AccessToken": token, "ServerId": f.serverID})
}

func (f *fakeJellyfin) revokeUserTokens(userID string) {
	for token, held := range f.tokens {
		if held.user == userID {
			delete(f.tokens, token)
		}
	}
}

// device returns the device ID a live token was issued for.
func (f *fakeJellyfin) device(token string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokens[token].device
}

func (f *fakeJellyfin) userByID(id string) map[string]any {
	for _, user := range f.users {
		if user["Id"] == id {
			return user
		}
	}
	return nil
}

func (f *fakeJellyfin) userByName(name string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, user := range f.users {
		if strings.EqualFold(user["Name"].(string), name) {
			return user
		}
	}
	return nil
}

// live reports whether the user holds a working token.
func (f *fakeJellyfin) live(userID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(slices.Collect(maps.Values(f.tokens)), func(held fakeToken) bool { return held.user == userID })
}

// ended waits for revocation, which runs in the background, to end every token of the user.
func (f *fakeJellyfin) ended(userID string) bool {
	return eventually(func() bool { return !f.live(userID) })
}

func eventually(condition func() bool) bool {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if condition() {
			return true
		}
	}
	return condition()
}

func newFakeJellyfin(t *testing.T) *fakeJellyfin {
	t.Helper()
	raw, err := os.ReadFile("testdata/jellyfin-users.json")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeJellyfin{
		key:       jellyfinKey,
		serverID:  "00000000000000000000000000000001",
		passwords: map[string]string{},
		tokens:    map[string]fakeToken{},
		approved:  map[string]string{},
	}
	if err := json.Unmarshal(raw, &fake.users); err != nil {
		t.Fatal(err)
	}
	for _, user := range fake.users {
		id := user["Id"].(string)
		name := user["Name"].(string)
		fake.passwords[id] = "jf-" + strings.ToLower(name)
	}
	handleRename := func(w http.ResponseWriter, r *http.Request, id string) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if headerToken(r) != fake.key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		target := fake.userByID(id)
		if target == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		newName, _ := body["Name"].(string)
		if strings.TrimSpace(newName) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, other := range fake.users {
			if other["Id"] != id && strings.EqualFold(other["Name"].(string), newName) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		target["Name"] = newName
		w.WriteHeader(http.StatusNoContent)
	}
	handlePassword := func(w http.ResponseWriter, r *http.Request, id string) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if headerToken(r) != fake.key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		target := fake.userByID(id)
		if target == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			NewPw         string `json:"NewPw"`
			ResetPassword bool   `json:"ResetPassword"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.ResetPassword {
			fake.resetPasswordSawTrue = true
			fake.passwords[id] = ""
		} else {
			fake.passwords[id] = body.NewPw
		}
		fake.revokeUserTokens(id)
		w.WriteHeader(http.StatusNoContent)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /System/Info", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.infoStatus != 0 {
			w.WriteHeader(fake.infoStatus)
			return
		}
		if headerToken(r) != fake.key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Id": fake.serverID, "ServerName": "FakeJellyfin"})
	})
	mux.HandleFunc("GET /Users", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if !strings.Contains(r.Header.Get("Authorization"), `Token="`+fake.key+`"`) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(fake.users)
	})
	mux.HandleFunc("POST /Users/New", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Name     string `json:"Name"`
			Password string `json:"Password"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || strings.TrimSpace(input.Name) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fake.mu.Lock()
		if headerToken(r) != fake.key {
			fake.mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		for _, existing := range fake.users {
			if strings.EqualFold(existing["Name"].(string), input.Name) {
				fake.mu.Unlock()
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		if fake.emptyCreateID {
			fake.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"Name": input.Name, "Id": ""})
			return
		}
		fake.nextID++
		id := fmt.Sprintf("f000000000000000000000000000%04d", fake.nextID)
		created := map[string]any{
			"Name":                  input.Name,
			"ServerId":              fake.serverID,
			"Id":                    id,
			"HasPassword":           input.Password != "",
			"HasConfiguredPassword": input.Password != "",
			"Policy": map[string]any{
				"IsAdministrator":          false,
				"IsHidden":                 true,
				"IsDisabled":               false,
				"AuthenticationProviderId": "Jellyfin.Server.Implementations.Users.DefaultAuthenticationProvider",
			},
		}
		fake.users = append(fake.users, created)
		fake.passwords[id] = input.Password
		hook := fake.onCreateUser
		fake.mu.Unlock()
		if hook != nil {
			hook(input.Name, id)
		}
		_ = json.NewEncoder(w).Encode(created)
	})
	mux.HandleFunc("POST /Users", func(w http.ResponseWriter, r *http.Request) {
		handleRename(w, r, r.URL.Query().Get("userId"))
	})
	mux.HandleFunc("POST /Users/Password", func(w http.ResponseWriter, r *http.Request) {
		handlePassword(w, r, r.URL.Query().Get("userId"))
	})
	mux.HandleFunc("POST /Users/AuthenticateByName", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Username, Pw string }
		if !strings.Contains(r.Header.Get("Authorization"), `DeviceId="`) || json.NewDecoder(r.Body).Decode(&input) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.authStatus != 0 {
			w.WriteHeader(fake.authStatus)
			return
		}
		for _, user := range fake.users {
			if !strings.EqualFold(user["Name"].(string), input.Username) {
				continue
			}
			if user["Policy"].(map[string]any)["IsDisabled"] == true {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if input.Pw == fake.passwords[user["Id"].(string)] {
				fake.signIn(w, r, user)
				return
			}
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
	mux.HandleFunc("POST /Sessions/Logout", func(w http.ResponseWriter, r *http.Request) {
		if fake.logoutGate != nil {
			fake.logoutsHeld.Add(1)
			<-fake.logoutGate
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.logoutDown {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if _, ok := fake.tokens[headerToken(r)]; !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		delete(fake.tokens, headerToken(r))
		fake.logouts++
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /Users/Me", func(w http.ResponseWriter, r *http.Request) {
		if fake.meGate != nil {
			fake.meIn <- struct{}{}
			<-fake.meGate
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if held, ok := fake.tokens[headerToken(r)]; ok {
			_ = json.NewEncoder(w).Encode(fake.userByID(held.user))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
	mux.HandleFunc("GET /Users/{id}", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if headerToken(r) != fake.key {
			w.WriteHeader(http.StatusUnauthorized)
		} else if user := fake.userByID(r.PathValue("id")); user != nil {
			_ = json.NewEncoder(w).Encode(user)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	})
	mux.HandleFunc("POST /Users/{id}", func(w http.ResponseWriter, r *http.Request) {
		handleRename(w, r, r.PathValue("id"))
	})
	mux.HandleFunc("POST /Users/{id}/Password", func(w http.ResponseWriter, r *http.Request) {
		handlePassword(w, r, r.PathValue("id"))
	})
	mux.HandleFunc("POST /Users/{id}/Policy", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if headerToken(r) != fake.key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		target := fake.userByID(r.PathValue("id"))
		if target == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var policy map[string]any
		if json.NewDecoder(r.Body).Decode(&policy) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		curPolicy := target["Policy"].(map[string]any)
		if curPolicy["IsAdministrator"] == true && policy["IsDisabled"] == true {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		target["Policy"] = policy
		if policy["IsDisabled"] == true {
			fake.revokeUserTokens(target["Id"].(string))
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /Users/{id}", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if headerToken(r) != fake.key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		id := r.PathValue("id")
		target := fake.userByID(id)
		if target == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if len(fake.users) <= 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if target["Policy"].(map[string]any)["IsAdministrator"] == true {
			admins := 0
			for _, u := range fake.users {
				if u["Policy"].(map[string]any)["IsAdministrator"] == true {
					admins++
				}
			}
			if admins <= 1 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		fake.users = slices.DeleteFunc(fake.users, func(u map[string]any) bool { return u["Id"] == id })
		delete(fake.passwords, id)
		fake.revokeUserTokens(id)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /QuickConnect/Initiate", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.quickOff || !strings.Contains(r.Header.Get("Authorization"), `DeviceId="`) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fake.quickStarts++
		_ = json.NewEncoder(w).Encode(map[string]any{"Secret": fmt.Sprint("secret-", fake.quickStarts), "Code": fmt.Sprint(100000 + fake.quickStarts)})
	})
	mux.HandleFunc("POST /QuickConnect/Authorize", func(w http.ResponseWriter, r *http.Request) {
		if fake.approving != nil {
			fake.approving <- struct{}{}
			<-fake.release
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		code, _ := strconv.Atoi(r.URL.Query().Get("code"))
		if headerToken(r) != fake.key || fake.userByID(r.URL.Query().Get("userId")) == nil || code <= 100000 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fake.approved[fmt.Sprint("secret-", code-100000)] = r.URL.Query().Get("userId")
		_ = json.NewEncoder(w).Encode(true)
	})
	mux.HandleFunc("POST /Users/AuthenticateWithQuickConnect", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Secret string }
		_ = json.NewDecoder(r.Body).Decode(&input)
		fake.mu.Lock()
		defer fake.mu.Unlock()
		id, ok := fake.approved[input.Secret]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		delete(fake.approved, input.Secret)
		fake.signIn(w, r, fake.userByID(id))
	})
	fake.Server = httptest.NewServer(mux)
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeJellyfin) option() auth.Option {
	return auth.WithJellyfin(func(context.Context) (string, string, string, error) { return f.URL, jellyfinKey, f.URL, nil })
}

func (f *fakeJellyfin) edit(change func(users []map[string]any) []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users = change(f.users)
}

func (f *fakeJellyfin) setDisabled(name string, disabled bool) {
	f.edit(func(users []map[string]any) []map[string]any {
		for _, user := range users {
			if user["Name"] == name {
				user["Policy"].(map[string]any)["IsDisabled"] = disabled
			}
		}
		return users
	})
}

func (e *env) syncJellyfin(t *testing.T, admin credentials) auth.JellyfinStatus {
	t.Helper()
	recorder := e.do(t, http.MethodPost, "/api/v1/users/jellyfin/sync", nil, admin)
	if recorder.Code != http.StatusOK {
		t.Fatalf("sync: status %d, body %s", recorder.Code, recorder.Body.String())
	}
	return decode[auth.JellyfinStatus](t, recorder)
}

func (e *env) usersByName(t *testing.T, admin credentials) map[string]auth.User {
	t.Helper()
	recorder := e.do(t, http.MethodGet, "/api/v1/users", nil, admin)
	users := map[string]auth.User{}
	for _, user := range decode[[]auth.User](t, recorder) {
		users[user.Name] = user
	}
	return users
}

func (e *env) jellyfinLogin(t *testing.T, name, password string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, http.MethodPost, "/api/v1/auth/jellyfin", map[string]string{"name": name, "password": password}, credentials{})
}

// newDeviceToken inserts a device token for userID without touching Jellyfin, matching a paired phone before playback.
func (e *env) newDeviceToken(t *testing.T, userID, device string) credentials {
	t.Helper()
	secret := fmt.Sprintf("ctlr_test_%s_%d", userID, time.Now().UnixNano())
	sum := sha256.Sum256([]byte(secret))
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO auth_tokens (id, user_id, name, token_hash, permissions, device) VALUES (?1, ?2, ?3, ?4, '[]', true)`,
		secret, userID, device, sum[:]); err != nil {
		t.Fatalf("insert device token: %v", err)
	}
	return credentials{bearer: secret}
}

func (e *env) createSessionForTest(t *testing.T, userID string) credentials {
	t.Helper()
	secret := fmt.Sprintf("sess_test_%s_%d", userID, time.Now().UnixNano())
	sum := sha256.Sum256([]byte(secret))
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO auth_sessions (id, user_id, token_hash, expires_at) VALUES (?1, ?2, ?3, ?4)`,
		secret, userID, sum[:], time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	return credentials{cookie: secret}
}

func TestJellyfinSyncConflictsLinkingAndRemovedUsers(t *testing.T) {
	fake := newFakeJellyfin(t)
	// Add a Jellyfin user with an invalid character and one matching the first admin so both cases are exercised.
	fake.edit(func(users []map[string]any) []map[string]any {
		return append(users,
			map[string]any{
				"Name": "bad/name", "ServerId": fake.serverID, "Id": "bad00000000000000000000000000001",
				"Policy": map[string]any{"IsAdministrator": false, "IsDisabled": false},
			},
			map[string]any{
				"Name": "admin", "ServerId": fake.serverID, "Id": "ad000000000000000000000000000001",
				"Policy": map[string]any{"IsAdministrator": true, "IsDisabled": false},
			},
		)
	})
	fake.mu.Lock()
	fake.passwords["ad000000000000000000000000000001"] = "jf-admin"
	fake.mu.Unlock()

	var connected atomic.Bool
	e := newEnv(t, auth.WithJellyfin(func(context.Context) (string, string, string, error) {
		if !connected.Load() {
			return "", "", "", nil
		}
		return fake.URL, jellyfinKey, fake.URL, nil
	}))
	admin, _ := e.setupAdmin(t)
	// Create a pre-existing local account before Jellyfin is connected.
	dave := e.createUser(t, admin, "dave", "dave-lantern-42", []string{"operator"})

	// Connect Jellyfin now.
	connected.Store(true)
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/jellyfin", map[string]string{"defaultRole": "requester"}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("set default role: %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := e.do(t, http.MethodDelete, "/api/v1/roles/requester", nil, admin); recorder.Code == http.StatusNoContent {
		t.Fatal("the default role for Jellyfin users must not be deletable")
	}

	// Background sync imports Jellyfin users on start once connected.
	e.service.Close()
	e.service.Start(context.Background())
	deadline := time.Now().Add(5 * time.Second)
	for e.usersByName(t, admin)["Alice"].ID == "" {
		if time.Now().After(deadline) {
			t.Fatal("the scheduled sync did not add Jellyfin users")
		}
		time.Sleep(20 * time.Millisecond)
	}
	status := e.syncJellyfin(t, admin)
	users := e.usersByName(t, admin)
	alice, bob, short := users["Alice"], users["Bob"], users["x"]
	if !alice.Active || alice.JellyfinID != "a1000000000000000000000000000001" || alice.HasPassword || !slices.Equal(alice.Roles, []string{"requester"}) {
		t.Fatalf("Alice = %+v", alice)
	}
	if !slices.Equal(bob.Roles, []string{"requester"}) {
		t.Fatalf("Jellyfin administrators must get the default role, got %v", bob.Roles)
	}
	if short.ID == "" || short.JellyfinID != "e5000000000000000000000000000005" {
		t.Fatalf("1-character Jellyfin username 'x' must be imported: %+v", short)
	}
	if _, ok := users["Carol"]; ok {
		t.Fatal("disabled Jellyfin users must not be added")
	}
	if got := users["dave"]; got.JellyfinID != "" || !got.HasPassword || !slices.Equal(got.Roles, []string{"operator"}) {
		t.Fatalf("unlinked local account must stay untouched until linked: dave=%+v", got)
	}
	// Conflicts must list both colliding local accounts (dave and admin) while invalid name stays a note only.
	if status.Error != "" || status.SyncedAt == nil || len(status.Conflicts) != 2 {
		t.Fatalf("status = %+v", status)
	}

	// Linking a non-admin clears its local password hash and clears its conflict.
	recorder := e.do(t, http.MethodPost, "/api/v1/users/"+dave.ID+"/jellyfin", nil, admin)
	if linked := decode[auth.User](t, recorder); recorder.Code != http.StatusOK || linked.JellyfinID != "d4000000000000000000000000000004" || linked.HasPassword {
		t.Fatalf("link dave: %d %s", recorder.Code, recorder.Body.String())
	}
	// Linking the first administrator succeeds and keeps its cached hash for offline break-glass.
	adminUser := e.usersByName(t, admin)["admin"]
	recorder = e.do(t, http.MethodPost, "/api/v1/users/"+adminUser.ID+"/jellyfin", nil, admin)
	if linked := decode[auth.User](t, recorder); recorder.Code != http.StatusOK || linked.JellyfinID != "ad000000000000000000000000000001" || !linked.HasPassword {
		t.Fatalf("link first admin: %d %s", recorder.Code, recorder.Body.String())
	}
	afterLink := decode[auth.JellyfinStatus](t, e.do(t, http.MethodGet, "/api/v1/users/jellyfin", nil, admin))
	if len(afterLink.Conflicts) != 0 {
		t.Fatalf("conflicts must clear immediately on link: %+v", afterLink.Conflicts)
	}

	// Deleting a user in Jellyfin marks jellyfinRemoved = true and disables them; re-enabling is refused.
	aliceSession := credentials{cookie: sessionCookie(t, e.login(t, "alice", "jf-alice"))}
	e.check(t, aliceSession, http.MethodGet, "/api/v1/auth/me", http.StatusOK)
	fake.setDisabled("Alice", true)
	fake.edit(func(users []map[string]any) []map[string]any {
		return slices.DeleteFunc(users, func(user map[string]any) bool { return user["Name"] == "Bob" })
	})
	e.syncJellyfin(t, admin)
	users = e.usersByName(t, admin)
	if users["Alice"].Active || users["Alice"].JellyfinRemoved {
		t.Fatalf("disabled Jellyfin user = %+v", users["Alice"])
	}
	if users["Bob"].Active || !users["Bob"].JellyfinRemoved || users["Bob"].ID == "" {
		t.Fatalf("deleted Jellyfin user must be disabled with jellyfinRemoved=true: %+v", users["Bob"])
	}
	e.check(t, aliceSession, http.MethodGet, "/api/v1/auth/me", http.StatusUnauthorized)
	if rec := e.do(t, http.MethodPut, "/api/v1/users/"+bob.ID, map[string]bool{"active": true}, admin); rec.Code != http.StatusConflict {
		t.Fatalf("re-enabling a jellyfinRemoved account must return 409, got %d %s", rec.Code, rec.Body.String())
	}

	// Re-enabling Alice in Jellyfin re-enables her; disabling in Constellarr sticks and renames still follow Jellyfin.
	fake.setDisabled("Alice", false)
	e.syncJellyfin(t, admin)
	if !e.usersByName(t, admin)["Alice"].Active {
		t.Fatal("re-enabling a user in Jellyfin must enable the account again")
	}
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+alice.ID, map[string]bool{"active": false}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("disable Alice: %d %s", recorder.Code, recorder.Body.String())
	}
	fake.edit(func(users []map[string]any) []map[string]any {
		users[0]["Name"] = "Alicia"
		return users
	})
	e.syncJellyfin(t, admin)
	if alicia := e.usersByName(t, admin)["Alicia"]; alicia.ID != alice.ID || alicia.Active {
		t.Fatalf("renames must follow Jellyfin and an administrator's disable must stick: %+v", alicia)
	}
	// Linked accounts with a cached admin hash also follow Jellyfin renames.
	fake.edit(func(users []map[string]any) []map[string]any {
		for _, u := range users {
			if u["Id"] == "ad000000000000000000000000000001" {
				u["Name"] = "SuperAdmin"
			}
		}
		return users
	})
	e.syncJellyfin(t, admin)
	if renamed := e.usersByName(t, admin)["SuperAdmin"]; renamed.ID != adminUser.ID {
		t.Fatalf("linked admin must follow Jellyfin rename: %+v", e.usersByName(t, admin))
	}

	fake.mu.Lock()
	fake.key = "rotated"
	fake.mu.Unlock()
	failed := e.syncJellyfin(t, admin)
	if !strings.Contains(failed.Error, "rejected the API key") || failed.SyncedAt == nil {
		t.Fatalf("a failed sync must explain itself: %+v", failed)
	}
}

func TestUnifiedSignInJITProvisioningAndBreakGlass(t *testing.T) {
	fake := newFakeJellyfin(t)
	var connected atomic.Bool
	connected.Store(true)
	e := newEnv(t, auth.WithJellyfin(func(context.Context) (string, string, string, error) {
		if !connected.Load() {
			return "", "", "", nil
		}
		return fake.URL, jellyfinKey, fake.URL, nil
	}))
	if status := decode[map[string]any](t, e.do(t, http.MethodGet, "/api/v1/auth/status", nil, credentials{})); status["jellyfin"] != false {
		t.Fatalf("Jellyfin sign-in must wait for setup: %v", status)
	}
	if recorder := e.login(t, "alice", "jf-alice"); recorder.Code != http.StatusBadRequest {
		t.Fatalf("sign-in before setup: %d", recorder.Code)
	}

	// Create admin and two pre-existing local accounts while disconnected: one colliding ("dave") and one fresh ("erin").
	connected.Store(false)
	admin, _ := e.setupAdmin(t)
	e.createUser(t, admin, "dave", "dave-lantern-42", []string{"viewer"})
	erin := e.createUser(t, admin, "erin", "erin-lantern-42", []string{"viewer"})
	connected.Store(true)

	if status := decode[map[string]any](t, e.do(t, http.MethodGet, "/api/v1/auth/status", nil, credentials{})); status["jellyfin"] != true {
		t.Fatalf("status = %v", status)
	}
	for name, want := range map[string]int{"wrong": http.StatusBadRequest, "carol": http.StatusForbidden} {
		recorder := e.login(t, name, "jf-"+name)
		if recorder.Code != want || sessionCookie(t, recorder) != "" {
			t.Fatalf("%s: %d %s", name, recorder.Code, recorder.Body.String())
		}
	}

	// Unified /api/v1/auth/login signs in Jellyfin users directly without storing a password hash.
	recorder := e.login(t, "alice", "jf-alice")
	user := decode[auth.User](t, recorder)
	if recorder.Code != http.StatusOK || sessionCookie(t, recorder) == "" || user.Name != "Alice" || user.HasPassword || !slices.Equal(user.Roles, []string{"viewer"}) {
		t.Fatalf("sign-in: %d %s", recorder.Code, recorder.Body.String())
	}
	if !fake.live(user.JellyfinID) || fake.logouts != 1 {
		t.Fatalf("sign-in must end its temporary Jellyfin session and keep a playback token, logouts = %d", fake.logouts)
	}
	// /api/v1/auth/jellyfin stays a working backward-compatible alias.
	if again := decode[auth.User](t, e.jellyfinLogin(t, "Alice", "jf-alice")); again.ID != user.ID {
		t.Fatal("a second sign-in must reuse the linked account")
	}

	// JIT provisioning: pre-existing unlinked local user "erin" signs in with local password and is auto-created in Jellyfin.
	erinRec := e.login(t, "erin", "erin-lantern-42")
	if erinRec.Code != http.StatusOK {
		t.Fatalf("JIT sign-in for erin: %d %s", erinRec.Code, erinRec.Body.String())
	}
	erinAfter := decode[auth.User](t, erinRec)
	if erinAfter.ID != erin.ID || erinAfter.JellyfinID == "" || erinAfter.HasPassword {
		t.Fatalf("JIT provisioned non-admin must be linked with cleared local hash: %+v", erinAfter)
	}
	if fake.userByName("erin") == nil {
		t.Fatal("JIT provisioning must create erin in Jellyfin")
	}

	// JIT provisioning for admin keeps cached break-glass hash.
	adminLogin := e.login(t, "admin", adminPassword)
	if adminLogin.Code != http.StatusOK {
		t.Fatalf("JIT sign-in for admin: %d %s", adminLogin.Code, adminLogin.Body.String())
	}
	adminAfter := decode[auth.User](t, adminLogin)
	if adminAfter.JellyfinID == "" || !adminAfter.HasPassword {
		t.Fatalf("JIT provisioned admin must be linked and keep break-glass hash: %+v", adminAfter)
	}
	// If Jellyfin password changes while Jellyfin is UP, the stale cached hash must NOT be accepted!
	fake.mu.Lock()
	fake.passwords[adminAfter.JellyfinID] = "new-jf-admin-pass"
	fake.mu.Unlock()
	if stale := e.login(t, "admin", adminPassword); stale.Code != http.StatusBadRequest {
		t.Fatalf("stale cached admin hash must never be accepted while Jellyfin is up: %d %s", stale.Code, stale.Body.String())
	}
	// Signing in with the new Jellyfin password refreshes the cached break-glass hash.
	if fresh := e.login(t, "admin", "new-jf-admin-pass"); fresh.Code != http.StatusOK {
		t.Fatalf("new Jellyfin password for admin: %d %s", fresh.Code, fresh.Body.String())
	}

	// Unlinked local name collision: different Jellyfin password returns 409; local password (even when identical to Jellyfin's) still signs in without linking.
	if rec := e.login(t, "dave", "jf-dave"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "link") {
		t.Fatalf("unlinked local name must not be taken over: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.login(t, "dave", "dave-lantern-42"); rec.Code != http.StatusOK {
		t.Fatalf("unlinked colliding local user must not be locked out: %d %s", rec.Code, rec.Body.String())
	}
	fake.mu.Lock()
	fake.passwords[daveJellyfinID] = "dave-lantern-42"
	fake.mu.Unlock()
	if rec := e.login(t, "dave", "dave-lantern-42"); rec.Code != http.StatusOK || decode[auth.User](t, rec).JellyfinID != "" {
		t.Fatalf("unlinked local user with same name and password must sign in locally without auto-linking: %d %s", rec.Code, rec.Body.String())
	}
	// Self password change on an unlinked colliding user must fail loudly instead of succeeding locally.
	daveSession := credentials{cookie: sessionCookie(t, e.login(t, "dave", "dave-lantern-42"))}
	if rec := e.do(t, http.MethodPut, "/api/v1/auth/password", map[string]string{
		"currentPassword": "dave-lantern-42",
		"newPassword":     "dave-updated-99",
	}, daveSession); rec.Code != http.StatusConflict {
		t.Fatalf("self password change with Jellyfin provisioning conflict must return 409: %d %s", rec.Code, rec.Body.String())
	}

	// Non-5xx HTTP errors from a reachable Jellyfin server (e.g. 429) must NOT fall back to the cached admin hash.
	fake.mu.Lock()
	fake.authStatus = http.StatusTooManyRequests
	fake.mu.Unlock()
	if rec := e.login(t, "admin", "new-jf-admin-pass"); rec.Code != http.StatusBadGateway {
		t.Fatalf("reachable Jellyfin 429 must not use admin offline fallback: %d %s", rec.Code, rec.Body.String())
	}
	fake.mu.Lock()
	fake.authStatus = 0
	fake.mu.Unlock()

	// Disabling Alice ends her Jellyfin token and blocks login.
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+user.ID, map[string]bool{"active": false}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", recorder.Code, recorder.Body.String())
	}
	if !fake.ended(user.JellyfinID) {
		t.Fatal("disabling the account must end its Jellyfin token")
	}
	if recorder := e.login(t, "alice", "jf-alice"); recorder.Code != http.StatusForbidden {
		t.Fatalf("disabled account must be refused: %d %s", recorder.Code, recorder.Body.String())
	}

	// Take Jellyfin offline: non-admins get 502; linked admin uses cached break-glass hash!
	fake.Close()
	if rec := e.login(t, "erin", "erin-lantern-42"); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "could not be reached") {
		t.Fatalf("non-admin during Jellyfin outage must get 502: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.login(t, "admin", "wrong-offline-pass"); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong admin password offline must get 400: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.login(t, "admin", "new-jf-admin-pass"); rec.Code != http.StatusOK {
		t.Fatalf("admin break-glass offline login must succeed with refreshed password: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBidirectionalUserLifecycleWithJellyfin(t *testing.T) {
	fake := newFakeJellyfin(t)
	e := newEnv(t, fake.option())
	admin, _ := e.setupAdmin(t)

	// Creating a user in Constellarr auto-creates them in Jellyfin with the same password, and login works immediately.
	fiona := e.createUser(t, admin, "fiona", "fiona-lantern-42", []string{"viewer"})
	if fiona.JellyfinID == "" || fiona.HasPassword {
		t.Fatalf("created non-admin must be linked with no local hash: %+v", fiona)
	}
	if fake.userByName("fiona") == nil {
		t.Fatal("fiona was not created in Jellyfin")
	}
	fionaLogin := e.login(t, "fiona", "fiona-lantern-42")
	if fionaLogin.Code != http.StatusOK {
		t.Fatalf("unified login for newly created user: %d %s", fionaLogin.Code, fionaLogin.Body.String())
	}
	fionaSession := credentials{cookie: sessionCookie(t, fionaLogin)}

	// A name can be reassigned between looking up the linked user and authenticating.
	fake.edit(func(users []map[string]any) []map[string]any {
		fake.userByID(fiona.JellyfinID)["Name"] = "Alice"
		return users
	})
	if rec := e.do(t, http.MethodPut, "/api/v1/auth/password", map[string]string{
		"currentPassword": "jf-alice", "newPassword": "fiona-harbor-99",
	}, fionaSession); rec.Code != http.StatusConflict {
		t.Fatalf("password change with a different Jellyfin identity: %d", rec.Code)
	}
	fake.edit(func(users []map[string]any) []map[string]any {
		fake.userByID(fiona.JellyfinID)["Name"] = "fiona"
		return users
	})

	// Self password change updates Jellyfin (with ResetPassword=false) and signs out old session.
	if rec := e.do(t, http.MethodPut, "/api/v1/auth/password", map[string]string{
		"currentPassword": "wrong-password",
		"newPassword":     "fiona-harbor-99",
	}, fionaSession); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong current password: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(t, http.MethodPut, "/api/v1/auth/password", map[string]string{
		"currentPassword": "fiona-lantern-42",
		"newPassword":     "fiona-harbor-99",
	}, fionaSession); rec.Code != http.StatusNoContent {
		t.Fatalf("self password change: %d %s", rec.Code, rec.Body.String())
	}
	if fake.resetPasswordSawTrue {
		t.Fatal("setUserPassword must NEVER send ResetPassword: true")
	}
	if rec := e.login(t, "fiona", "fiona-lantern-42"); rec.Code != http.StatusBadRequest {
		t.Fatalf("old password must fail after change: %d", rec.Code)
	}
	if rec := e.login(t, "fiona", "fiona-harbor-99"); rec.Code != http.StatusOK {
		t.Fatalf("new password must work after self change: %d %s", rec.Code, rec.Body.String())
	}

	// Rename in Constellarr syncs to Jellyfin.
	if rec := e.do(t, http.MethodPut, "/api/v1/users/"+fiona.ID, map[string]any{"name": "Fiona Renamed"}, admin); rec.Code != http.StatusOK {
		t.Fatalf("rename fiona: %d %s", rec.Code, rec.Body.String())
	}
	if fake.userByName("Fiona Renamed") == nil {
		t.Fatal("rename did not sync to Jellyfin")
	}
	if rec := e.login(t, "Fiona Renamed", "fiona-harbor-99"); rec.Code != http.StatusOK {
		t.Fatalf("login with renamed username: %d %s", rec.Code, rec.Body.String())
	}

	// Disable and re-enable in Constellarr syncs to Jellyfin.
	if rec := e.do(t, http.MethodPut, "/api/v1/users/"+fiona.ID, map[string]any{"active": false}, admin); rec.Code != http.StatusOK {
		t.Fatalf("disable fiona: %d %s", rec.Code, rec.Body.String())
	}
	if fake.userByName("Fiona Renamed")["Policy"].(map[string]any)["IsDisabled"] != true {
		t.Fatal("disable did not sync to Jellyfin")
	}
	if rec := e.do(t, http.MethodPut, "/api/v1/users/"+fiona.ID, map[string]any{"active": true}, admin); rec.Code != http.StatusOK {
		t.Fatalf("re-enable fiona: %d %s", rec.Code, rec.Body.String())
	}
	if fake.userByName("Fiona Renamed")["Policy"].(map[string]any)["IsDisabled"] != false {
		t.Fatal("re-enable did not sync to Jellyfin")
	}

	// Admin password reset syncs to Jellyfin.
	if rec := e.do(t, http.MethodPut, "/api/v1/users/"+fiona.ID+"/password", map[string]string{"password": "fiona-reset-88"}, admin); rec.Code != http.StatusNoContent {
		t.Fatalf("admin password reset: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.login(t, "Fiona Renamed", "fiona-reset-88"); rec.Code != http.StatusOK {
		t.Fatalf("login after admin password reset: %d %s", rec.Code, rec.Body.String())
	}

	// Disabling a Jellyfin administrator (Bob) is refused with 409 and does not disable locally.
	e.syncJellyfin(t, admin)
	bob := e.usersByName(t, admin)["Bob"]
	if rec := e.do(t, http.MethodPut, "/api/v1/users/"+bob.ID, map[string]any{"active": false}, admin); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Jellyfin administrators") {
		t.Fatalf("disabling Jellyfin admin must return 409: %d %s", rec.Code, rec.Body.String())
	}
	if !e.usersByName(t, admin)["Bob"].Active {
		t.Fatal("Bob must stay active locally when Jellyfin refuses disable")
	}

	// External authentication provider refuses password change with 409.
	fake.edit(func(users []map[string]any) []map[string]any {
		for _, u := range users {
			if u["Id"] == fiona.JellyfinID {
				u["Policy"].(map[string]any)["AuthenticationProviderId"] = "Jellyfin.Plugin.LDAP_Auth.LDAPAuthenticationProviderPlugin"
			}
		}
		return users
	})
	if rec := e.do(t, http.MethodPut, "/api/v1/users/"+fiona.ID+"/password", map[string]string{"password": "fiona-ldap-99"}, admin); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "external Jellyfin authentication provider") {
		t.Fatalf("external auth provider password reset must return 409: %d %s", rec.Code, rec.Body.String())
	}

	// Deleting a user in Constellarr deletes them in Jellyfin too.
	if rec := e.do(t, http.MethodDelete, "/api/v1/users/"+fiona.ID, nil, admin); rec.Code != http.StatusNoContent {
		t.Fatalf("delete fiona: %d %s", rec.Code, rec.Body.String())
	}
	if fake.userByName("Fiona Renamed") != nil {
		t.Fatal("deleting fiona in Constellarr did not delete them in Jellyfin")
	}
	// Deleting the last Jellyfin administrator (Bob) is refused with 409 and does not delete locally.
	if rec := e.do(t, http.MethodDelete, "/api/v1/users/"+bob.ID, nil, admin); rec.Code != http.StatusConflict {
		t.Fatalf("deleting last Jellyfin admin must return 409: %d %s", rec.Code, rec.Body.String())
	}
	if e.usersByName(t, admin)["Bob"].ID == "" {
		t.Fatal("Bob must stay in Constellarr when Jellyfin refuses delete")
	}

	// Compensation delete: if local SQLite insert hits a conflict after Jellyfin creates the user, Jellyfin user is rolled back.
	fake.onCreateUser = func(name, _ string) {
		_, _ = e.pool.Exec(context.Background(),
			`INSERT INTO auth_users (id, name, name_key, password_hash, active) VALUES ('race-id', ?1, ?2, '', true)`,
			name, strings.ToLower(name))
	}
	if rec := e.do(t, http.MethodPost, "/api/v1/users", map[string]any{"name": "gwen", "password": "gwen-lantern-42", "roles": []string{"viewer"}}, admin); rec.Code != http.StatusConflict {
		t.Fatalf("raced create must return 409: %d %s", rec.Code, rec.Body.String())
	}
	fake.onCreateUser = nil
	if fake.userByName("gwen") != nil {
		t.Fatal("failed local insert must compensate by deleting the created Jellyfin user")
	}
	fake.onCreateUser = func(name, id string) {
		_, _ = e.pool.Exec(t.Context(), `INSERT INTO auth_users (id, name, name_key, password_hash, active, jellyfin_id)
			VALUES ('synced-user', ?1, ?1, '', true, ?2)`, name, id)
	}
	if rec := e.do(t, http.MethodPost, "/api/v1/users", map[string]any{"name": "robin", "password": "robin-lantern-42", "roles": []string{"viewer"}}, admin); rec.Code != http.StatusConflict {
		t.Fatalf("create during sync: %d", rec.Code)
	}
	fake.onCreateUser = nil
	if fake.userByName("robin") == nil {
		t.Fatal("failed insert deleted a Jellyfin user already adopted by sync")
	}

	// Resetting a disabled, unlinked local account's password provisions it as disabled in Jellyfin.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO auth_users (id, name, name_key, password_hash, active) VALUES ('disabled-local', 'iris', 'iris', 'old-hash', false)`); err != nil {
		t.Fatal(err)
	}
	if rec := e.do(t, http.MethodPut, "/api/v1/users/disabled-local/password", map[string]string{"password": "iris-reset-42"}, admin); rec.Code != http.StatusNoContent {
		t.Fatalf("reset disabled unlinked password: %d %s", rec.Code, rec.Body.String())
	}
	if irisJF := fake.userByName("iris"); irisJF == nil || irisJF["Policy"].(map[string]any)["IsDisabled"] != true {
		t.Fatalf("resetting disabled unlinked user must create disabled Jellyfin account: %+v", irisJF)
	}

	// Malformed Jellyfin creation response with empty ID must fail with 502 and create nothing locally.
	fake.mu.Lock()
	fake.emptyCreateID = true
	fake.mu.Unlock()
	if rec := e.do(t, http.MethodPost, "/api/v1/users", map[string]any{"name": "jules", "password": "jules-lantern-42", "roles": []string{"viewer"}}, admin); rec.Code != http.StatusBadGateway {
		t.Fatalf("empty Jellyfin user ID must return 502: %d %s", rec.Code, rec.Body.String())
	}
	if e.usersByName(t, admin)["jules"].ID != "" {
		t.Fatal("malformed empty Jellyfin ID must not create a local account")
	}
	fake.mu.Lock()
	fake.emptyCreateID = false
	fake.mu.Unlock()

	// Concurrent link while an unlinked user changes their own password must return 409 and roll back the newly created Jellyfin user.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO auth_users (id, name, name_key, password_hash, active) VALUES ('race-pw', 'kara', 'kara', '', true)`); err != nil {
		t.Fatal(err)
	}
	if rec := e.do(t, http.MethodPut, "/api/v1/users/race-pw/password", map[string]string{"password": "kara-lantern-42"}, admin); rec.Code != http.StatusNoContent {
		t.Fatalf("seed kara password: %d %s", rec.Code, rec.Body.String())
	}
	// Unlink kara locally so kara starts unlinked with a valid local hash.
	karaBefore := e.usersByName(t, admin)["kara"]
	if _, err := e.pool.Exec(context.Background(), `UPDATE auth_users SET jellyfin_id = NULL WHERE id = 'race-pw'`); err != nil {
		t.Fatal(err)
	}
	// Delete kara in Jellyfin so POST /Users/New succeeds and triggers onCreateUser, simulating a concurrent link before savePasswordHash.
	fake.edit(func(users []map[string]any) []map[string]any {
		return slices.DeleteFunc(users, func(u map[string]any) bool { return u["Id"] == karaBefore.JellyfinID })
	})
	karaHash, err := e.pool.Exec(context.Background(), `UPDATE auth_users SET password_hash = (SELECT password_hash FROM auth_users WHERE name = 'admin') WHERE id = 'race-pw'`)
	if err != nil || karaHash.RowsAffected() != 1 {
		t.Fatalf("copy hash for kara: %v", err)
	}
	// Sign kara in with adminPassword (will JIT-link unless we block JIT; instead create a session directly).
	karaSession := e.createSessionForTest(t, "race-pw")
	fake.onCreateUser = func(name, _ string) {
		if strings.EqualFold(name, "kara") {
			_, _ = e.pool.Exec(context.Background(), `UPDATE auth_users SET jellyfin_id = 'concurrent-link-id' WHERE id = 'race-pw'`)
		}
	}
	if rec := e.do(t, http.MethodPut, "/api/v1/auth/password", map[string]string{
		"currentPassword": adminPassword,
		"newPassword":     "kara-updated-99",
	}, karaSession); rec.Code != http.StatusConflict {
		t.Fatalf("concurrent link during self password change must return 409: %d %s", rec.Code, rec.Body.String())
	}
	fake.onCreateUser = nil
	if fake.userByName("kara") != nil {
		t.Fatal("conflicted self password change must delete the orphaned Jellyfin user")
	}
	// If a concurrent link adopted the exact newly provisioned Jellyfin ID, cleanup must NOT delete it in Jellyfin.
	if _, err := e.pool.Exec(context.Background(), `UPDATE auth_users SET jellyfin_id = NULL WHERE id = 'race-pw'`); err != nil {
		t.Fatal(err)
	}
	var adoptedID string
	fake.onCreateUser = func(name, id string) {
		if strings.EqualFold(name, "kara") {
			adoptedID = id
			_, _ = e.pool.Exec(context.Background(), `UPDATE auth_users SET jellyfin_id = ?1 WHERE id = 'race-pw'`, id)
		}
	}
	if rec := e.do(t, http.MethodPut, "/api/v1/auth/password", map[string]string{
		"currentPassword": adminPassword,
		"newPassword":     "kara-updated-99",
	}, karaSession); rec.Code != http.StatusConflict {
		t.Fatalf("same-ID concurrent link during self password change must return 409: %d %s", rec.Code, rec.Body.String())
	}
	fake.onCreateUser = nil
	if adoptedID == "" || fake.userByID(adoptedID) == nil {
		t.Fatalf("cleanup must not delete a Jellyfin user already adopted by a concurrent link: adoptedID=%q", adoptedID)
	}

	// Unreachable Jellyfin fails createUser with 502 and leaves no unlinked local user behind.
	fake.Close()
	if rec := e.do(t, http.MethodPost, "/api/v1/users", map[string]any{"name": "henry", "password": "henry-lantern-42", "roles": []string{"viewer"}}, admin); rec.Code != http.StatusBadGateway {
		t.Fatalf("create user while Jellyfin is down must return 502: %d %s", rec.Code, rec.Body.String())
	}
	if e.usersByName(t, admin)["henry"].ID != "" {
		t.Fatal("no unlinked local user may be created when Jellyfin is unreachable")
	}
}

func TestJellyfinServerSwitchClearsBindingsAndRetiresTokens(t *testing.T) {
	first := newFakeJellyfin(t)
	second := newFakeJellyfin(t)
	second.mu.Lock()
	second.serverID = "00000000000000000000000000000002"
	second.users = []map[string]any{
		{
			"Name": "Alice", "ServerId": second.serverID, "Id": "new-alice-id-000000000000000001",
			"Policy": map[string]any{"IsAdministrator": false, "IsDisabled": false},
		},
		{
			"Name": "Zoe", "ServerId": second.serverID, "Id": "new-zoe-id-00000000000000000002",
			"Policy": map[string]any{"IsAdministrator": false, "IsDisabled": false},
		},
	}
	second.passwords = map[string]string{
		"new-alice-id-000000000000000001": "jf-alice-2",
		"new-zoe-id-00000000000000000002": "jf-zoe",
	}
	second.mu.Unlock()

	var current atomic.Pointer[fakeJellyfin]
	current.Store(first)
	e := newEnv(t, jellyfinTarget(&current, ""))
	admin, _ := e.setupAdmin(t)
	e.syncJellyfin(t, admin)

	// Sign Alice in on the first server so she holds an active playback token.
	if rec := e.login(t, "alice", "jf-alice"); rec.Code != http.StatusOK {
		t.Fatalf("alice login: %d %s", rec.Code, rec.Body.String())
	}
	aliceBefore := e.usersByName(t, admin)["Alice"]
	aliceSession := e.createSessionForTest(t, aliceBefore.ID)
	alicePhone := e.newDeviceToken(t, aliceBefore.ID, "phone")
	if aliceBefore.JellyfinID == "" || !first.live(aliceBefore.JellyfinID) {
		t.Fatalf("alice must be linked with a live token on first server: %+v", aliceBefore)
	}

	// If /System/Info fails on the new server, sync must abort before touching existing bindings.
	second.mu.Lock()
	second.infoStatus = http.StatusServiceUnavailable
	second.mu.Unlock()
	current.Store(second)
	failedInfo := e.syncJellyfin(t, admin)
	if failedInfo.Error == "" || e.usersByName(t, admin)["Alice"].JellyfinID != aliceBefore.JellyfinID || !e.usersByName(t, admin)["Alice"].Active {
		t.Fatalf("failed /System/Info must abort sync without touching bindings: status=%+v user=%+v", failedInfo, e.usersByName(t, admin)["Alice"])
	}
	if rec := e.login(t, "Zoe", "jf-zoe"); rec.Code != http.StatusConflict {
		t.Fatalf("sign-in before server verification: %d", rec.Code)
	}
	second.mu.Lock()
	second.infoStatus = 0
	second.mu.Unlock()

	// Switch to a different Jellyfin server (new ServerId) and sync.
	status := e.syncJellyfin(t, admin)
	users := e.usersByName(t, admin)
	if users["Alice"].JellyfinID != "" {
		t.Fatalf("server switch must clear stale Jellyfin bindings: %+v", users["Alice"])
	}
	if users["Zoe"].JellyfinID != "new-zoe-id-00000000000000000002" {
		t.Fatalf("new server's non-colliding user must be imported: %+v", users["Zoe"])
	}
	if len(status.Conflicts) != 1 || status.Conflicts[0].Name != "Alice" || status.Conflicts[0].JellyfinID != "new-alice-id-000000000000000001" {
		t.Fatalf("colliding user after server switch must surface as conflict: %+v", status.Conflicts)
	}
	if !first.ended(aliceBefore.JellyfinID) {
		t.Fatal("server switch must retire and revoke tokens from the old server")
	}
	for _, credential := range []credentials{aliceSession, alicePhone} {
		if rec := e.do(t, http.MethodGet, "/api/v1/auth/me", nil, credential); rec.Code != http.StatusUnauthorized {
			t.Fatalf("old Jellyfin credentials still accepted after switching servers: %d", rec.Code)
		}
	}
}

func TestJellyfinFirstRunSetup(t *testing.T) {
	fake := newFakeJellyfin(t)
	var savedURL, savedKey, savedPublic string
	var mu sync.Mutex
	e := newEnv(t,
		auth.WithJellyfin(func(context.Context) (string, string, string, error) {
			mu.Lock()
			defer mu.Unlock()
			return savedURL, savedKey, savedPublic, nil
		}),
		auth.WithJellyfinSaver(func(_ context.Context, url, apiKey, publicURL string) error {
			mu.Lock()
			defer mu.Unlock()
			savedURL, savedKey, savedPublic = url, apiKey, publicURL
			return nil
		}),
	)

	// Public plain HTTP is rejected with 409 jellyfin_cleartext.
	cleartext := e.do(t, http.MethodPost, "/api/v1/auth/setup/jellyfin", map[string]string{
		"url": "http://jellyfin.example.com:8096", "apiKey": jellyfinKey, "name": "Bob", "password": "jf-bob",
	}, credentials{})
	if cleartext.Code != http.StatusConflict || !strings.Contains(cleartext.Body.String(), "jellyfin_cleartext") {
		t.Fatalf("public HTTP setup must return 409 jellyfin_cleartext: %d %s", cleartext.Code, cleartext.Body.String())
	}

	// Non-administrator Jellyfin user (Alice) is rejected with 403 jellyfin_admin_required.
	nonAdmin := e.do(t, http.MethodPost, "/api/v1/auth/setup/jellyfin", map[string]string{
		"url": fake.URL, "apiKey": jellyfinKey, "name": "Alice", "password": "jf-alice",
	}, credentials{})
	if nonAdmin.Code != http.StatusForbidden || !strings.Contains(nonAdmin.Body.String(), "jellyfin_admin_required") {
		t.Fatalf("non-admin setup must return 403 jellyfin_admin_required: %d %s", nonAdmin.Code, nonAdmin.Body.String())
	}

	// Wrong API key is rejected with 400.
	badKey := e.do(t, http.MethodPost, "/api/v1/auth/setup/jellyfin", map[string]string{
		"url": fake.URL, "apiKey": "wrong-key", "name": "Bob", "password": "jf-bob",
	}, credentials{})
	if badKey.Code != http.StatusBadRequest {
		t.Fatalf("bad API key setup must return 400: %d %s", badKey.Code, badKey.Body.String())
	}

	fake.mu.Lock()
	serverID := fake.serverID
	fake.serverID = ""
	fake.mu.Unlock()
	missingID := e.do(t, http.MethodPost, "/api/v1/auth/setup/jellyfin", map[string]string{
		"url": fake.URL, "apiKey": jellyfinKey, "name": "Bob", "password": "jf-bob",
	}, credentials{})
	if missingID.Code != http.StatusBadGateway || savedURL != "" {
		t.Fatalf("setup without a Jellyfin server ID: %d", missingID.Code)
	}
	fake.mu.Lock()
	fake.serverID = serverID
	fake.mu.Unlock()

	// Jellyfin administrator (Bob) completes setup, saves config, imports other users, and caches break-glass hash.
	ok := e.do(t, http.MethodPost, "/api/v1/auth/setup/jellyfin", map[string]string{
		"url": fake.URL, "apiKey": jellyfinKey, "publicURL": "https://media.example.com", "name": "Bob", "password": "jf-bob",
	}, credentials{})
	if ok.Code != http.StatusCreated || sessionCookie(t, ok) == "" {
		t.Fatalf("Jellyfin admin setup: %d %s", ok.Code, ok.Body.String())
	}
	bob := decode[auth.User](t, ok)
	if bob.Name != "Bob" || bob.JellyfinID != "b2000000000000000000000000000002" || !bob.HasPassword || !slices.Equal(bob.Roles, []string{"admin"}) {
		t.Fatalf("setup admin = %+v", bob)
	}
	if savedURL != fake.URL || savedKey != jellyfinKey || savedPublic != "https://media.example.com" {
		t.Fatalf("saved config = %q %q %q", savedURL, savedKey, savedPublic)
	}
	admin := credentials{cookie: sessionCookie(t, ok)}
	users := e.usersByName(t, admin)
	if users["Alice"].ID == "" || users["Dave"].ID == "" {
		t.Fatalf("other Jellyfin users must be imported immediately on setup: %+v", users)
	}

	// Second setup attempt is rejected with 409.
	again := e.do(t, http.MethodPost, "/api/v1/auth/setup/jellyfin", map[string]string{
		"url": fake.URL, "apiKey": jellyfinKey, "name": "Bob", "password": "jf-bob",
	}, credentials{})
	if again.Code != http.StatusConflict {
		t.Fatalf("second setup must return 409: %d %s", again.Code, again.Body.String())
	}

	// Break-glass offline fallback works immediately for Bob if Jellyfin goes down.
	fake.Close()
	if offline := e.login(t, "Bob", "jf-bob"); offline.Code != http.StatusOK {
		t.Fatalf("offline break-glass login for Jellyfin-setup admin: %d %s", offline.Code, offline.Body.String())
	}
}
