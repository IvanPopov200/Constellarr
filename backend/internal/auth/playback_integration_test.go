package auth_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
)

type playbackResponse struct {
	ServerURL        string `json:"serverURL"`
	UserID           string `json:"userId"`
	AccessToken      string `json:"accessToken"`
	Error            string `json:"error"`
	PasswordRequired bool   `json:"passwordRequired"`
}

func (e *env) playback(t *testing.T, creds credentials, password string, want int) playbackResponse {
	t.Helper()
	method, body := http.MethodGet, any(nil)
	if password != "" {
		method, body = http.MethodPost, map[string]string{"password": password}
	}
	recorder := e.do(t, method, "/api/v1/playback/session", body, creds)
	if recorder.Code != want {
		t.Fatalf("%s playback session: %d, want %d (%s)", method, recorder.Code, want, recorder.Body.String())
	}
	if want == http.StatusOK && recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("a playback session carries a token and must not be cached")
	}
	return decode[playbackResponse](t, recorder)
}

func TestPlaybackSessionHandsJellyfinTokensToDevices(t *testing.T) {
	fake := newFakeJellyfin(t)
	public := "https://media.example.com/jellyfin/"
	e := newEnv(t, fake.option(), auth.WithJellyfinPublicURL(func(context.Context) string { return public }))
	admin, _ := e.setupAdmin(t)
	dave := e.createUser(t, admin, "dave", "dave-lantern-42", []string{"viewer"})
	_, adminPhone := e.device(t, e.deviceSignIn(t, "local", "admin", adminPassword))
	_, phone := e.device(t, e.deviceSignIn(t, "local", "dave", "dave-lantern-42"))

	if got := e.playback(t, phone, "", http.StatusConflict); !strings.Contains(got.Error, "not linked") {
		t.Fatalf("an unlinked account must explain itself: %+v", got)
	}
	e.check(t, admin, http.MethodPost, "/api/v1/users/"+dave.ID+"/jellyfin", http.StatusOK)
	if got := e.playback(t, admin, "", http.StatusForbidden); got.AccessToken != "" {
		t.Fatal("the web app must never receive a Jellyfin token")
	}

	// A local account gets its token through Quick Connect approved with the API key.
	first := e.playback(t, phone, "", http.StatusOK)
	if first.ServerURL != "https://media.example.com/jellyfin" || first.UserID != "d4000000000000000000000000000004" || first.AccessToken == "" || !fake.live(first.UserID) {
		t.Fatalf("session = %+v", first)
	}
	if again := e.playback(t, phone, "", http.StatusOK); again.AccessToken != first.AccessToken || fake.quickStarts != 1 {
		t.Fatalf("a working token must be reused: %+v after %d Quick Connect requests", again, fake.quickStarts)
	}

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

	// Unlinking ends the token in Jellyfin.
	e.check(t, admin, http.MethodDelete, "/api/v1/users/"+dave.ID+"/jellyfin", http.StatusOK)
	if fake.live(second.UserID) {
		t.Fatal("unlinking must end the Jellyfin token")
	}
	e.playback(t, phone, "", http.StatusConflict)
	e.playback(t, adminPhone, "", http.StatusConflict)

	// A Jellyfin sign-in on the phone keeps that token; deleting the account ends it.
	access, alicePhone := e.device(t, e.deviceSignIn(t, "jellyfin", "alice", "jf-alice"))
	if e.check(t, admin, http.MethodDelete, "/api/v1/users/"+access.User.ID+"/jellyfin", http.StatusConflict); e.playback(t, alicePhone, "", http.StatusOK).AccessToken == "" || fake.quickStarts != 1 {
		t.Fatal("the sign-in token must serve playback without Quick Connect")
	}
	e.check(t, admin, http.MethodDelete, "/api/v1/users/"+access.User.ID, http.StatusNoContent)
	var pending int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM auth_jellyfin_tokens`).Scan(&pending); err != nil || pending != 0 || fake.live(access.User.JellyfinID) {
		t.Fatalf("deleting the account must end its Jellyfin token: %d rows left, %v", pending, err)
	}
}
