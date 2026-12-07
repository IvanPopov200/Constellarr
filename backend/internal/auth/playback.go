package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	jf "github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
)

var (
	errQuickConnectOff     = errors.New("Jellyfin Quick Connect is off")
	errQuickConnectRefused = errors.New("Jellyfin refused the Quick Connect sign-in")
)

type playbackSession struct {
	ServerURL   string `json:"serverURL"`
	UserID      string `json:"userId"`
	AccessToken string `json:"accessToken"`
}

type jellyfinSignIn struct {
	User        jellyfinUser `json:"User"`
	AccessToken string       `json:"AccessToken"`
}

// forUser signs requests in as the account's own Jellyfin device, because Jellyfin tracks playback sessions per device ID.
func (j jellyfin) forUser(jellyfinID string) jellyfin {
	j.device = "constellarr-" + jellyfinID
	return j
}

// playbackLock serializes token issuance for one account without holding up other accounts.
func (s *Service) playbackLock(userID string) func() {
	lock, _ := s.playbackLocks.LoadOrStore(userID, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	return lock.(*sync.Mutex).Unlock
}

// handlePlaybackSession returns the caller's Jellyfin token, obtaining one through Quick Connect when none works.
func (s *Service) handlePlaybackSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principal, _ := FromContext(ctx)
	defer s.playbackLock(principal.UserID)()
	server, jellyfinID, token, ok := s.playbackAccount(w, r)
	if !ok {
		return
	}
	if token != "" {
		var me jellyfinUser
		err := server.call(ctx, http.MethodGet, "/Users/Me", token, nil, &me)
		if err == nil && me.ID == jellyfinID {
			// A disable or unlink may have retired the token while Jellyfin was checking it.
			var held bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_jellyfin_tokens WHERE token = ?1 AND user_id = ?2)`, token, principal.UserID).Scan(&held); err != nil {
				s.fail(w, dbFailure("load Jellyfin token", err))
			} else if !held {
				writeError(w, http.StatusConflict, "your account's Jellyfin access changed while connecting playback")
			} else {
				s.writePlayback(w, server, jellyfinID, token)
			}
			return
		}
		if err != nil && !errors.Is(err, errJellyfinRejected) {
			if errors.Is(err, jf.ErrCleartext) {
				writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
			} else {
				writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later")
			}
			return
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM auth_jellyfin_tokens WHERE token = ?1`, token); err != nil {
			s.fail(w, dbFailure("drop Jellyfin token", err))
			return
		}
	}
	result, err := server.quickConnect(ctx, jellyfinID)
	switch {
	case errors.Is(err, jf.ErrCleartext):
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
	case errors.Is(err, errQuickConnectOff):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Jellyfin Quick Connect is off; send your Jellyfin password once to connect playback", "passwordRequired": true})
	case errors.Is(err, errJellyfinRejected), errors.Is(err, errJellyfinForbidden):
		writeError(w, http.StatusBadGateway, "Jellyfin rejected the API key when approving Quick Connect; an administrator can check it in Settings → Connections")
	case err != nil:
		writeError(w, http.StatusBadGateway, "Jellyfin could not connect playback: "+err.Error())
	default:
		s.keepPlayback(w, r, server, jellyfinID, result)
	}
}

// handlePlaybackPassword obtains the caller's Jellyfin token with their Jellyfin password when Quick Connect is off.
func (s *Service) handlePlaybackPassword(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	ctx, ip := r.Context(), clientIP(r)
	principal, _ := FromContext(ctx)
	defer s.playbackLock(principal.UserID)()
	server, jellyfinID, _, ok := s.playbackAccount(w, r)
	if !ok || tooMany(w, s.playbackLimiter, principal.UserID, ip) {
		return
	}
	if input.Password == "" || len(input.Password) > passwordMaxBytes {
		writeError(w, http.StatusBadRequest, "enter your Jellyfin password")
		return
	}
	var remote jellyfinUser
	if err := server.call(ctx, http.MethodGet, "/Users/"+url.PathEscape(jellyfinID), server.key, nil, &remote); err != nil {
		if errors.Is(err, jf.ErrCleartext) {
			writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		} else {
			writeError(w, http.StatusBadGateway, "Jellyfin could not look up your linked user: "+jellyfinProblem(err))
		}
		return
	}
	var result jellyfinSignIn
	err := server.call(ctx, http.MethodPost, "/Users/AuthenticateByName", "", map[string]string{"Username": remote.Name, "Pw": input.Password}, &result)
	switch {
	case errors.Is(err, jf.ErrCleartext):
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
	case errors.Is(err, errJellyfinRejected), errors.Is(err, errJellyfinForbidden):
		s.playbackLimiter.fail(principal.UserID, ip)
		s.auditActor(r, "playback.jellyfin", principal.Name, "failure")
		if errors.Is(err, errJellyfinForbidden) {
			forbid(w, "jellyfin_user_disabled", "your Jellyfin user is disabled", "")
		} else {
			writeError(w, http.StatusBadRequest, "the Jellyfin password is incorrect")
		}
	case err != nil:
		writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later")
	default:
		s.playbackLimiter.reset(principal.UserID, ip)
		s.keepPlayback(w, r, server, jellyfinID, result)
	}
}

// playbackAccount loads the caller's linked Jellyfin user and token for the connected server, writing the reason when playback is unavailable.
func (s *Service) playbackAccount(w http.ResponseWriter, r *http.Request) (jellyfin, string, string, bool) {
	ctx := r.Context()
	principal, _ := FromContext(ctx)
	if !principal.Device {
		forbid(w, "device_token_required", "Jellyfin playback access is only given to the phone app", "")
		return jellyfin{}, "", "", false
	}
	server, connected := s.jellyfin(ctx)
	if !connected {
		writeError(w, http.StatusConflict, "Jellyfin is not connected; an administrator can connect it in Settings → Connections")
		return jellyfin{}, "", "", false
	}
	if err := jf.CheckCredentialURL(server.url); errors.Is(err, jf.ErrCleartext) {
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		return jellyfin{}, "", "", false
	}
	// Like every client-facing Jellyfin address, playback uses only the public URL.
	if server.public == "" {
		writeError(w, http.StatusConflict, "Jellyfin has no public URL; an administrator can set the address phones reach in Settings → Connections")
		return jellyfin{}, "", "", false
	}
	if err := jf.CheckCredentialURL(server.public); errors.Is(err, jf.ErrCleartext) {
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, "Jellyfin public URL uses unencrypted HTTP on a public address; configure HTTPS in Settings → Connections")
		return jellyfin{}, "", "", false
	}
	var jellyfinID, token, issuer string
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(u.jellyfin_id, ''), coalesce(t.token, ''), coalesce(t.server, '') FROM auth_users u
		LEFT JOIN auth_jellyfin_tokens t ON t.user_id = u.id WHERE u.id = ?1`, principal.UserID).Scan(&jellyfinID, &token, &issuer); err != nil {
		s.fail(w, dbFailure("load Jellyfin token", err))
		return jellyfin{}, "", "", false
	}
	if jellyfinID == "" {
		writeError(w, http.StatusConflict, "your account is not linked to a Jellyfin user; an administrator can link it in Users & Access")
		return jellyfin{}, "", "", false
	}
	// A token from a previously connected server is ended there and replaced.
	if token != "" && issuer != server.url {
		if err := retireJellyfinToken(ctx, s.pool, principal.UserID); err != nil {
			s.fail(w, err)
			return jellyfin{}, "", "", false
		}
		s.endJellyfinTokens()
		token = ""
	}
	return server.forUser(jellyfinID), jellyfinID, token, true
}

// keepPlayback stores a new token and returns the session, or ends the token when the account may no longer hold it.
func (s *Service) keepPlayback(w http.ResponseWriter, r *http.Request, server jellyfin, jellyfinID string, result jellyfinSignIn) {
	ctx := r.Context()
	principal, _ := FromContext(ctx)
	if result.User.ID != jellyfinID || result.AccessToken == "" {
		server.logout(ctx, result.AccessToken)
		writeError(w, http.StatusBadGateway, "Jellyfin signed in a different user; ask an administrator to check the account link")
		return
	}
	kept, err := s.keepJellyfinToken(ctx, principal.UserID, jellyfinID, server.url, result.AccessToken)
	switch {
	case err != nil:
		server.logout(ctx, result.AccessToken)
		s.fail(w, err)
	case !kept:
		s.endJellyfinTokens()
		writeError(w, http.StatusConflict, "your account's Jellyfin access changed while connecting playback")
	default:
		s.auditActor(r, "playback.jellyfin", principal.Name, "success")
		s.writePlayback(w, server, jellyfinID, result.AccessToken)
	}
}

func (s *Service) writePlayback(w http.ResponseWriter, server jellyfin, jellyfinID, token string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, playbackSession{strings.TrimRight(server.public, "/"), jellyfinID, token})
}

// quickConnect signs the Jellyfin user in by approving a Quick Connect request with the server's API key.
func (j jellyfin) quickConnect(ctx context.Context, jellyfinID string) (jellyfinSignIn, error) {
	var request struct{ Secret, Code string }
	var result jellyfinSignIn
	if err := j.call(ctx, http.MethodPost, "/QuickConnect/Initiate", "", nil, &request); errors.Is(err, errJellyfinRejected) || errors.Is(err, errJellyfinForbidden) {
		return result, errQuickConnectOff
	} else if err != nil {
		return result, err
	}
	approve := "/QuickConnect/Authorize?" + url.Values{"code": {request.Code}, "userId": {jellyfinID}}.Encode()
	if err := j.call(ctx, http.MethodPost, approve, j.key, nil, nil); err != nil {
		return result, err
	}
	err := j.call(ctx, http.MethodPost, "/Users/AuthenticateWithQuickConnect", "", map[string]string{"Secret": request.Secret}, &result)
	if errors.Is(err, errJellyfinRejected) || errors.Is(err, errJellyfinForbidden) {
		return result, errQuickConnectRefused
	}
	return result, err
}

// logout ends a Jellyfin token; a token Jellyfin no longer knows counts as ended.
func (j jellyfin) logout(ctx context.Context, token string) bool {
	if token == "" {
		return true
	}
	err := j.call(context.WithoutCancel(ctx), http.MethodPost, "/Sessions/Logout", token, nil, nil)
	return err == nil || errors.Is(err, errJellyfinRejected)
}

// keepSignInToken signs in again as the account's own device so its phones can play without Quick Connect; it skips accounts that already hold a token.
func (s *Service) keepSignInToken(ctx context.Context, server jellyfin, user User, name, password string) {
	defer s.playbackLock(user.ID)()
	var held bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_jellyfin_tokens WHERE user_id = ?1 AND server = ?2)`, user.ID, server.url).Scan(&held); err != nil || held {
		return
	}
	device := server.forUser(user.JellyfinID)
	var result jellyfinSignIn
	if device.call(ctx, http.MethodPost, "/Users/AuthenticateByName", "", map[string]string{"Username": name, "Pw": password}, &result) != nil {
		return
	}
	if result.User.ID != user.JellyfinID {
		device.logout(ctx, result.AccessToken)
	} else if kept, err := s.keepJellyfinToken(ctx, user.ID, user.JellyfinID, server.url, result.AccessToken); err != nil {
		device.logout(ctx, result.AccessToken)
	} else if !kept {
		s.endJellyfinTokens()
	}
}

// keepJellyfinToken stores a token only while the account is active and linked to the Jellyfin user that received it, else queues it for revocation so a disable or unlink during issuance wins.
func (s *Service) keepJellyfinToken(ctx context.Context, userID, jellyfinID, server, token string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, dbFailure("keep Jellyfin token", err)
	}
	defer tx.Rollback(ctx)
	var allowed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users WHERE id = ?1 AND active AND jellyfin_id = ?2)`, userID, jellyfinID).Scan(&allowed); err != nil {
		return false, dbFailure("keep Jellyfin token", err)
	}
	if allowed {
		if err := retireJellyfinToken(ctx, tx, userID); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_jellyfin_tokens (token, server, user_id) VALUES (?1, ?2, CASE WHEN ?4 THEN ?3 END)
		ON CONFLICT (token) DO UPDATE SET user_id = EXCLUDED.user_id`, token, server, userID, allowed); err != nil {
		return false, dbFailure("keep Jellyfin token", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, dbFailure("keep Jellyfin token", err)
	}
	return allowed, nil
}

func retireJellyfinToken(ctx context.Context, q querier, userID string) error {
	if _, err := q.Exec(ctx, `UPDATE auth_jellyfin_tokens SET user_id = NULL WHERE user_id = ?1`, userID); err != nil {
		return dbFailure("retire Jellyfin token", err)
	}
	return nil
}

// endJellyfinTokens asks the background worker to revoke retired tokens, so requests never wait on Jellyfin for it.
func (s *Service) endJellyfinTokens() {
	select {
	case s.revokeWake <- struct{}{}:
	default:
	}
}

// revokeJellyfinTokens ends, on the server that issued them, the tokens no account holds; the Jellyfin user sync retries the ones that fail.
func (s *Service) revokeJellyfinTokens(ctx context.Context) {
	current, _ := s.jellyfin(ctx)
	rows, err := s.pool.Query(ctx, `SELECT token, server FROM auth_jellyfin_tokens WHERE user_id IS NULL`)
	if err != nil {
		return
	}
	var pending [][2]string
	for rows.Next() {
		var token, server string
		if rows.Scan(&token, &server) == nil {
			pending = append(pending, [2]string{token, server})
		}
	}
	rows.Close()
	for _, entry := range pending {
		if ctx.Err() != nil {
			return
		}
		err := (jellyfin{url: entry[1]}).call(ctx, http.MethodPost, "/Sessions/Logout", entry[0], nil, nil)
		switch {
		case ctx.Err() != nil:
			return
		// A server Constellarr no longer connects to (or refuses as public cleartext) is dropped without retrying.
		case err == nil || errors.Is(err, errJellyfinRejected) || errors.Is(err, jf.ErrCleartext) || entry[1] != current.url:
			_, _ = s.pool.Exec(ctx, `DELETE FROM auth_jellyfin_tokens WHERE token = ?1 AND user_id IS NULL`, entry[0])
		case errors.Is(err, errJellyfinUnreachable):
			return
		}
	}
}

// unlinkJellyfin detaches a local account from its Jellyfin user and ends its Jellyfin token.
func (s *Service) unlinkJellyfin(ctx context.Context, id string) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, dbFailure("unlink Jellyfin user", err)
	}
	defer tx.Rollback(ctx)
	user, err := s.userByID(ctx, tx, id)
	switch {
	case err != nil:
		return User{}, err
	case user.JellyfinID == "":
		return User{}, clientError(409, "the account is not linked to Jellyfin", ErrConflict)
	case !user.HasPassword:
		return User{}, clientError(409, "accounts made from Jellyfin stay linked; disable or delete the account instead", ErrConflict)
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_id = NULL, jellyfin_disabled = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
		return User{}, dbFailure("unlink Jellyfin user", err)
	}
	if err := retireJellyfinToken(ctx, tx, id); err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, dbFailure("unlink Jellyfin user", err)
	}
	s.endJellyfinTokens()
	return s.userByID(ctx, s.pool, id)
}

func (s *Service) handleJellyfinUnlink(w http.ResponseWriter, r *http.Request) {
	user, err := s.unlinkJellyfin(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditActor(r, "user.jellyfin.unlink", user.Name, "success")
	writeJSON(w, http.StatusOK, user)
}
