package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// WithJellyfinPublicURL gives the Jellyfin address phones use when it differs from the server URL.
func WithJellyfinPublicURL(address func(context.Context) string) Option {
	return func(s *Service) { s.jellyfinPublicURL = address }
}

type playbackSession struct {
	ServerURL   string `json:"serverURL"`
	UserID      string `json:"userId"`
	AccessToken string `json:"accessToken"`
}

type jellyfinSignIn struct {
	User        jellyfinUser `json:"User"`
	AccessToken string       `json:"AccessToken"`
}

// handlePlaybackSession returns the caller's Jellyfin token, obtaining one through Quick Connect when none works.
func (s *Service) handlePlaybackSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.playbackMu.Lock()
	defer s.playbackMu.Unlock()
	server, jellyfinID, token, ok := s.playbackAccount(w, r)
	if !ok {
		return
	}
	if token != "" {
		var me jellyfinUser
		err := server.call(ctx, http.MethodGet, "/Users/Me", token, nil, &me)
		if err == nil && me.ID == jellyfinID {
			s.writePlayback(w, r, server, jellyfinID, token)
			return
		}
		if err != nil && !errors.Is(err, errJellyfinRejected) {
			writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later")
			return
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM auth_jellyfin_tokens WHERE token = ?1`, token); err != nil {
			s.fail(w, dbFailure("drop Jellyfin token", err))
			return
		}
	}
	result, err := server.quickConnect(ctx, jellyfinID)
	switch {
	case errors.Is(err, errJellyfinRejected), errors.Is(err, errJellyfinForbidden):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Jellyfin Quick Connect is off; send your Jellyfin password once to connect playback", "passwordRequired": true})
	case err != nil:
		writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later")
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
	s.playbackMu.Lock()
	defer s.playbackMu.Unlock()
	server, jellyfinID, _, ok := s.playbackAccount(w, r)
	if !ok || s.limited(w, principal.Name, ip) {
		return
	}
	if input.Password == "" || len(input.Password) > passwordMaxBytes {
		writeError(w, http.StatusBadRequest, "enter your Jellyfin password")
		return
	}
	var remote jellyfinUser
	err := server.call(ctx, http.MethodGet, "/Users/"+url.PathEscape(jellyfinID), server.key, nil, &remote)
	var result jellyfinSignIn
	if err == nil {
		err = server.call(ctx, http.MethodPost, "/Users/AuthenticateByName", "", map[string]string{"Username": remote.Name, "Pw": input.Password}, &result)
	}
	switch {
	case errors.Is(err, errJellyfinRejected), errors.Is(err, errJellyfinForbidden):
		s.limiter.fail(principal.Name, ip)
		s.auditActor(r, "playback.jellyfin", principal.Name, "failure")
		writeError(w, http.StatusBadRequest, "the Jellyfin password is incorrect")
	case err != nil:
		writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later")
	default:
		s.limiter.reset(principal.Name, ip)
		s.keepPlayback(w, r, server, jellyfinID, result)
	}
}

// playbackAccount loads the caller's linked Jellyfin user and stored token, writing the reason when playback is unavailable.
func (s *Service) playbackAccount(w http.ResponseWriter, r *http.Request) (jellyfin, string, string, bool) {
	ctx := r.Context()
	principal, _ := FromContext(ctx)
	if !principal.Device {
		writeError(w, http.StatusForbidden, "Jellyfin playback access is only given to the phone app")
		return jellyfin{}, "", "", false
	}
	server, connected := s.jellyfin(ctx)
	if !connected {
		writeError(w, http.StatusConflict, "Jellyfin is not connected; an administrator can connect it in Settings → Connections")
		return jellyfin{}, "", "", false
	}
	var jellyfinID, token string
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(u.jellyfin_id, ''), coalesce(t.token, '') FROM auth_users u
		LEFT JOIN auth_jellyfin_tokens t ON t.user_id = u.id WHERE u.id = ?1`, principal.UserID).Scan(&jellyfinID, &token); err != nil {
		s.fail(w, dbFailure("load Jellyfin token", err))
		return jellyfin{}, "", "", false
	}
	if jellyfinID == "" {
		writeError(w, http.StatusConflict, "your account is not linked to a Jellyfin user; an administrator can link it in Users & Access")
		return jellyfin{}, "", "", false
	}
	return server, jellyfinID, token, true
}

// keepPlayback stores a new token for the account and returns the session, or ends the token in Jellyfin when it cannot be kept.
func (s *Service) keepPlayback(w http.ResponseWriter, r *http.Request, server jellyfin, jellyfinID string, result jellyfinSignIn) {
	principal, _ := FromContext(r.Context())
	if result.User.ID != jellyfinID || result.AccessToken == "" {
		server.logout(r.Context(), result.AccessToken)
		writeError(w, http.StatusBadGateway, "Jellyfin signed in a different user; ask an administrator to check the account link")
		return
	}
	if err := s.keepJellyfinToken(r.Context(), principal.UserID, result.AccessToken); err != nil {
		server.logout(r.Context(), result.AccessToken)
		s.fail(w, err)
		return
	}
	s.auditActor(r, "playback.jellyfin", principal.Name, "success")
	s.writePlayback(w, r, server, jellyfinID, result.AccessToken)
}

func (s *Service) writePlayback(w http.ResponseWriter, r *http.Request, server jellyfin, jellyfinID, token string) {
	address := server.url
	if s.jellyfinPublicURL != nil {
		if public := strings.TrimSpace(s.jellyfinPublicURL(r.Context())); public != "" {
			address = public
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, playbackSession{strings.TrimRight(address, "/"), jellyfinID, token})
}

// quickConnect signs the Jellyfin user in by approving a Quick Connect request with the server's API key.
func (j jellyfin) quickConnect(ctx context.Context, jellyfinID string) (jellyfinSignIn, error) {
	var request struct{ Secret, Code string }
	var result jellyfinSignIn
	if err := j.call(ctx, http.MethodPost, "/QuickConnect/Initiate", "", nil, &request); err != nil {
		return result, err
	}
	approve := "/QuickConnect/Authorize?" + url.Values{"code": {request.Code}, "userId": {jellyfinID}}.Encode()
	if err := j.call(ctx, http.MethodPost, approve, j.key, nil, nil); err != nil {
		return result, err
	}
	err := j.call(ctx, http.MethodPost, "/Users/AuthenticateWithQuickConnect", "", map[string]string{"Secret": request.Secret}, &result)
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

// keepJellyfinToken stores the account's token; Jellyfin already ended the one it replaces, which waits for cleanup.
func (s *Service) keepJellyfinToken(ctx context.Context, userID, token string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbFailure("keep Jellyfin token", err)
	}
	defer tx.Rollback(ctx)
	if err := retireJellyfinToken(ctx, tx, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_jellyfin_tokens (token, user_id) VALUES (?1, ?2)
		ON CONFLICT (token) DO UPDATE SET user_id = EXCLUDED.user_id`, token, userID); err != nil {
		return dbFailure("keep Jellyfin token", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return dbFailure("keep Jellyfin token", err)
	}
	return nil
}

func retireJellyfinToken(ctx context.Context, q querier, userID string) error {
	if _, err := q.Exec(ctx, `UPDATE auth_jellyfin_tokens SET user_id = NULL WHERE user_id = ?1`, userID); err != nil {
		return dbFailure("retire Jellyfin token", err)
	}
	return nil
}

// revokeJellyfinTokens ends the tokens no account holds any more; the Jellyfin user sync retries the ones that fail.
func (s *Service) revokeJellyfinTokens(ctx context.Context) {
	server, connected := s.jellyfin(ctx)
	if !connected {
		return
	}
	rows, err := s.pool.Query(ctx, `SELECT token FROM auth_jellyfin_tokens WHERE user_id IS NULL`)
	if err != nil {
		return
	}
	var tokens []string
	for rows.Next() {
		var token string
		if rows.Scan(&token) == nil {
			tokens = append(tokens, token)
		}
	}
	rows.Close()
	for _, token := range tokens {
		if server.logout(ctx, token) {
			_, _ = s.pool.Exec(ctx, `DELETE FROM auth_jellyfin_tokens WHERE token = ?1 AND user_id IS NULL`, token)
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
	s.revokeJellyfinTokens(ctx)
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
