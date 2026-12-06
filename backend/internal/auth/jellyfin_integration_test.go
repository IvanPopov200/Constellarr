package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
)

const jellyfinKey = "fixture-api-key"

// fakeJellyfin serves the sanitized /Users fixture and checks the request contract of Jellyfin 10.10.
type fakeJellyfin struct {
	*httptest.Server
	mu    sync.Mutex
	key   string
	users []map[string]any
}

func newFakeJellyfin(t *testing.T) *fakeJellyfin {
	t.Helper()
	raw, err := os.ReadFile("testdata/jellyfin-users.json")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeJellyfin{key: jellyfinKey}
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
	fake.Server = httptest.NewServer(mux)
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeJellyfin) option() auth.Option {
	return auth.WithJellyfin(func(context.Context) (string, string, error) { return f.URL, jellyfinKey, nil })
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

	fake.setDisabled("Alice", true)
	fake.edit(func(users []map[string]any) []map[string]any {
		return slices.DeleteFunc(users, func(user map[string]any) bool { return user["Name"] == "Bob" })
	})
	e.syncJellyfin(t, admin)
	users = e.usersByName(t, admin)
	if users["Alice"].Active || users["Bob"].Active || users["Bob"].ID == "" {
		t.Fatalf("disabled and deleted Jellyfin users must be disabled, not removed: %+v %+v", users["Alice"], users["Bob"])
	}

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
