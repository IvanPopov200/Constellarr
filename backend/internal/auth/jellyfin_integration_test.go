package auth_test

import (
	"context"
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
	users       []map[string]any
	logouts     int
	tokens      map[string]fakeToken
	issued      int
	quickOff    bool
	quickStarts int
	approved    map[string]string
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
	_ = json.NewEncoder(w).Encode(map[string]any{"User": user, "AccessToken": token, "ServerId": user["ServerId"]})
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
	fake := &fakeJellyfin{key: jellyfinKey, tokens: map[string]fakeToken{}, approved: map[string]string{}}
	if err := json.Unmarshal(raw, &fake.users); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /Users", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if !strings.Contains(r.Header.Get("Authorization"), `Token="`+fake.key+`"`) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(fake.users)
	})
	mux.HandleFunc("POST /Users/AuthenticateByName", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Username, Pw string }
		if !strings.Contains(r.Header.Get("Authorization"), `DeviceId="`) || json.NewDecoder(r.Body).Decode(&input) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, user := range fake.users {
			if !strings.EqualFold(user["Name"].(string), input.Username) {
				continue
			}
			if user["Policy"].(map[string]any)["IsDisabled"] == true {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if input.Pw == "jf-"+strings.ToLower(input.Username) {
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

func TestJellyfinSyncMirrorsUsersWithoutTouchingLocalAccounts(t *testing.T) {
	fake := newFakeJellyfin(t)
	e := newEnv(t, fake.option())
	admin, _ := e.setupAdmin(t)
	dave := e.createUser(t, admin, "dave", "dave-lantern-42", []string{"operator"})
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/jellyfin", map[string]string{"defaultRole": "requester"}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("set default role: %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := e.do(t, http.MethodDelete, "/api/v1/roles/requester", nil, admin); recorder.Code == http.StatusNoContent {
		t.Fatal("the default role for Jellyfin users must not be deletable")
	}

	// The background worker syncs on start once an administrator exists.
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
	alice, bob := users["Alice"], users["Bob"]
	if !alice.Active || alice.JellyfinID != "a1000000000000000000000000000001" || alice.HasPassword || !slices.Equal(alice.Roles, []string{"requester"}) {
		t.Fatalf("Alice = %+v", alice)
	}
	if !slices.Equal(bob.Roles, []string{"requester"}) {
		t.Fatalf("Jellyfin administrators must get the default role, got %v", bob.Roles)
	}
	if _, ok := users["Carol"]; ok {
		t.Fatal("disabled Jellyfin users must not be added")
	}
	if got := users["dave"]; got.JellyfinID != "" || !got.HasPassword || !slices.Equal(got.Roles, []string{"operator"}) || len(users) != 4 {
		t.Fatalf("local accounts must stay untouched: dave=%+v, %d accounts", got, len(users))
	}
	if status.Error != "" || status.SyncedAt == nil || len(status.Notes) != 2 || !strings.Contains(status.Notes[0], `"Dave"`) || !strings.Contains(status.Notes[1], `"x"`) {
		t.Fatalf("status = %+v", status)
	}

	recorder := e.do(t, http.MethodPost, "/api/v1/users/"+dave.ID+"/jellyfin", nil, admin)
	if linked := decode[auth.User](t, recorder); recorder.Code != http.StatusOK || linked.JellyfinID != "d4000000000000000000000000000004" || !linked.HasPassword {
		t.Fatalf("link dave: %d %s", recorder.Code, recorder.Body.String())
	}
	adminUser := e.usersByName(t, admin)["admin"]
	if recorder := e.do(t, http.MethodPost, "/api/v1/users/"+adminUser.ID+"/jellyfin", nil, admin); recorder.Code != http.StatusConflict {
		t.Fatalf("the first administrator must stay local: %d %s", recorder.Code, recorder.Body.String())
	}
	if status := e.syncJellyfin(t, admin); len(status.Notes) != 1 {
		t.Fatalf("a linked account must stop producing a note: %v", status.Notes)
	}

	aliceSession := credentials{cookie: sessionCookie(t, e.jellyfinLogin(t, "alice", "jf-alice"))}
	e.check(t, aliceSession, http.MethodGet, "/api/v1/auth/me", http.StatusOK)
	fake.setDisabled("Alice", true)
	fake.edit(func(users []map[string]any) []map[string]any {
		return slices.DeleteFunc(users, func(user map[string]any) bool { return user["Name"] == "Bob" })
	})
	e.syncJellyfin(t, admin)
	users = e.usersByName(t, admin)
	if users["Alice"].Active || users["Bob"].Active || users["Bob"].ID == "" {
		t.Fatalf("disabled and deleted Jellyfin users must be disabled, not removed: %+v %+v", users["Alice"], users["Bob"])
	}
	e.check(t, aliceSession, http.MethodGet, "/api/v1/auth/me", http.StatusUnauthorized)

	fake.setDisabled("Alice", false)
	e.syncJellyfin(t, admin)
	if !e.usersByName(t, admin)["Alice"].Active {
		t.Fatal("re-enabling a user in Jellyfin must enable the account again")
	}
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+alice.ID, map[string]bool{"active": false}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("disable Alice: %d", recorder.Code)
	}
	fake.edit(func(users []map[string]any) []map[string]any {
		users[0]["Name"] = "Alicia"
		return users
	})
	e.syncJellyfin(t, admin)
	if alicia := e.usersByName(t, admin)["Alicia"]; alicia.ID != alice.ID || alicia.Active {
		t.Fatalf("renames must follow Jellyfin and an administrator's disable must stick: %+v", alicia)
	}

	fake.mu.Lock()
	fake.key = "rotated"
	fake.mu.Unlock()
	failed := e.syncJellyfin(t, admin)
	if !strings.Contains(failed.Error, "rejected the API key") || failed.SyncedAt == nil || len(e.usersByName(t, admin)) != 4 {
		t.Fatalf("a failed sync must explain itself and change nothing: %+v", failed)
	}
}

func TestJellyfinSignIn(t *testing.T) {
	fake := newFakeJellyfin(t)
	e := newEnv(t, fake.option())
	if status := decode[map[string]any](t, e.do(t, http.MethodGet, "/api/v1/auth/status", nil, credentials{})); status["jellyfin"] != false {
		t.Fatalf("Jellyfin sign-in must wait for the first local administrator: %v", status)
	}
	if recorder := e.jellyfinLogin(t, "alice", "jf-alice"); recorder.Code != http.StatusBadRequest {
		t.Fatalf("sign-in before setup: %d", recorder.Code)
	}
	admin, _ := e.setupAdmin(t)
	if status := decode[map[string]any](t, e.do(t, http.MethodGet, "/api/v1/auth/status", nil, credentials{})); status["jellyfin"] != true {
		t.Fatalf("status = %v", status)
	}

	for name, want := range map[string]int{"wrong": http.StatusBadRequest, "carol": http.StatusForbidden} {
		recorder := e.jellyfinLogin(t, name, "jf-"+name)
		if recorder.Code != want || sessionCookie(t, recorder) != "" {
			t.Fatalf("%s: %d %s", name, recorder.Code, recorder.Body.String())
		}
	}
	recorder := e.jellyfinLogin(t, "alice", "jf-alice")
	user := decode[auth.User](t, recorder)
	if recorder.Code != http.StatusOK || sessionCookie(t, recorder) == "" || user.Name != "Alice" || user.HasPassword || !slices.Equal(user.Roles, []string{"viewer"}) {
		t.Fatalf("sign-in: %d %s", recorder.Code, recorder.Body.String())
	}
	if !fake.live(user.JellyfinID) || fake.logouts != 1 {
		t.Fatalf("sign-in must end its own Jellyfin session and keep a token for the account's phones, logouts = %d", fake.logouts)
	}
	if again := decode[auth.User](t, e.jellyfinLogin(t, "Alice", "jf-alice")); again.ID != user.ID {
		t.Fatal("a second sign-in must reuse the linked account")
	}
	var stored string
	if err := e.pool.QueryRow(context.Background(), `SELECT password_hash FROM auth_users WHERE id = ?1`, user.ID).Scan(&stored); err != nil || stored != "" {
		t.Fatalf("the Jellyfin password must never be stored: %q %v", stored, err)
	}
	if recorder := e.login(t, "Alice", "jf-alice"); recorder.Code != http.StatusBadRequest {
		t.Fatalf("local sign-in must not accept the Jellyfin password: %d", recorder.Code)
	}

	e.createUser(t, admin, "dave", "dave-lantern-42", []string{"viewer"})
	if recorder := e.jellyfinLogin(t, "dave", "jf-dave"); recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "link") {
		t.Fatalf("an unlinked local name must not be taken over: %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := e.do(t, http.MethodPut, "/api/v1/users/"+user.ID, map[string]bool{"active": false}, admin); recorder.Code != http.StatusOK {
		t.Fatalf("disable: %d", recorder.Code)
	}
	if !fake.ended(user.JellyfinID) {
		t.Fatal("disabling the account must end its Jellyfin token")
	}
	if recorder := e.jellyfinLogin(t, "alice", "jf-alice"); recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "Constellarr account is disabled") {
		t.Fatalf("a disabled account must be refused clearly: %d %s", recorder.Code, recorder.Body.String())
	}

	fake.Close()
	if recorder := e.jellyfinLogin(t, "bob", "jf-bob"); recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "could not be reached") {
		t.Fatalf("unreachable Jellyfin: %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := e.login(t, "admin", adminPassword); recorder.Code != http.StatusOK {
		t.Fatalf("local sign-in must keep working while Jellyfin is down: %d", recorder.Code)
	}
}
