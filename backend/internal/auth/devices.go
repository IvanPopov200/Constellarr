package auth

import (
	"crypto/rand"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const pairingTTL = 10 * time.Minute

type pairing struct {
	userID  string
	expires time.Time
}

type deviceAccess struct {
	User  User   `json:"user"`
	Token string `json:"token"`
	ID    string `json:"id"`
}

// handleDeviceSignIn lets a phone sign in with the same checks as the browser and receive its own token.
func (s *Service) handleDeviceSignIn(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Method   string `json:"method"`
		Device   string `json:"device"`
	}
	if !decode(w, r, &input) {
		return
	}
	device, ok := deviceName(w, input.Device)
	if !ok {
		return
	}
	var user User
	switch input.Method {
	case "local":
		user, ok = s.checkPassword(w, r, input.Name, input.Password)
	case "jellyfin":
		user, ok = s.checkJellyfin(w, r, input.Name, input.Password)
	default:
		writeError(w, http.StatusBadRequest, "method must be local or jellyfin")
		return
	}
	if ok {
		s.issueDevice(w, r, user, device)
	}
}

func (s *Service) handlePairStart(w http.ResponseWriter, r *http.Request) {
	principal, _ := FromContext(r.Context())
	code, now := rand.Text(), time.Now()
	s.pairMu.Lock()
	// Starting again replaces the account's earlier code, which also bounds the map.
	for key, pending := range s.pairings {
		if pending.userID == principal.UserID || now.After(pending.expires) {
			delete(s.pairings, key)
		}
	}
	s.pairings[code] = pairing{principal.UserID, now.Add(pairingTTL)}
	s.pairMu.Unlock()
	s.auditActor(r, "device.pair.start", principal.Name, "success")
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "expiresAt": now.Add(pairingTTL)})
}

func (s *Service) handlePair(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Code   string `json:"code"`
		Device string `json:"device"`
	}
	if !decode(w, r, &input) {
		return
	}
	device, ok := deviceName(w, input.Device)
	ip := clientIP(r)
	if !ok || s.limited(w, "", ip) {
		return
	}
	s.pairMu.Lock()
	pending, found := s.pairings[input.Code]
	delete(s.pairings, input.Code)
	s.pairMu.Unlock()
	if !found || time.Now().After(pending.expires) {
		s.limiter.fail("", ip)
		s.recordAudit(r.Context(), "", "", "device.pair", "", "failure")
		writeError(w, http.StatusBadRequest, "this pairing code is used, expired, or unknown; show a new code on the server")
		return
	}
	user, err := s.userByID(r.Context(), s.pool, pending.userID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !user.Active {
		writeError(w, http.StatusForbidden, "your Constellarr account is disabled; ask an administrator to enable it")
		return
	}
	s.issueDevice(w, r, user, device)
}

// handleDeviceRevoke lets the app sign out by revoking the token it is using.
func (s *Service) handleDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	principal, _ := FromContext(r.Context())
	if principal.TokenID == "" {
		writeError(w, http.StatusBadRequest, "send the device token as a bearer token")
		return
	}
	if err := s.deleteToken(r.Context(), principal.UserID, principal.TokenID); err != nil {
		s.fail(w, err)
		return
	}
	s.auditActor(r, "device.revoke", principal.TokenID, "success")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) issueDevice(w http.ResponseWriter, r *http.Request, user User, device string) {
	token, secret, err := s.createToken(r.Context(), user.ID, device, nil, nil, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.recordAudit(r.Context(), user.ID, user.Name, "device.create", device, "success")
	writeJSON(w, http.StatusOK, deviceAccess{user, secret, token.ID})
}

func deviceName(w http.ResponseWriter, value string) (string, bool) {
	name := strings.TrimSpace(value)
	if name == "" || utf8.RuneCountInString(name) > nameMaxRunes {
		writeError(w, http.StatusBadRequest, "device names must be 1 to 64 characters")
		return "", false
	}
	return name, true
}
