package auth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	jf "github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	JellyfinSyncInterval = 15 * time.Minute
	jellyfinTimeout      = 10 * time.Second
	jellyfinDevice       = "constellarr-server"
)

var (
	errJellyfinUnreachable = errors.New("Jellyfin could not be reached")
	errJellyfinRejected    = errors.New("Jellyfin rejected the credentials")
	errJellyfinForbidden   = errors.New("Jellyfin refused access")
)

// JellyfinServer returns the connected server's URL, API key, and the address people reach it at; an empty URL or key means Jellyfin is not connected.
type JellyfinServer func(context.Context) (url, apiKey, publicURL string, err error)

// WithJellyfin lets the service mirror Jellyfin users and sign people in with Jellyfin credentials.
func WithJellyfin(server JellyfinServer) Option {
	return func(s *Service) { s.jellyfinServer = server }
}

type JellyfinStatus struct {
	Connected   bool       `json:"connected"`
	DefaultRole string     `json:"defaultRole"`
	SyncedAt    *time.Time `json:"syncedAt"`
	Error       string     `json:"error"`
	Notes       []string   `json:"notes"`
}

type jellyfinUser struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Policy struct {
		IsDisabled bool `json:"IsDisabled"`
	} `json:"Policy"`
}

// jellyfin is one configuration snapshot; device names the Jellyfin device a request signs in as.
type jellyfin struct{ url, key, public, device string }

var jellyfinClient = jf.NewClient(
	&http.Client{Timeout: jellyfinTimeout},
	func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
)

func (s *Service) jellyfin(ctx context.Context) (jellyfin, bool) {
	if s.jellyfinServer == nil {
		return jellyfin{}, false
	}
	address, key, public, err := s.jellyfinServer(ctx)
	if err != nil {
		return jellyfin{}, false
	}
	address, key = strings.TrimSpace(address), strings.TrimSpace(key)
	return jellyfin{address, key, strings.TrimSpace(public), jellyfinDevice}, address != "" && key != ""
}

// call sends one request; public plain HTTP and redirects are refused so credentials never leave over an untrusted hop.
func (j jellyfin) call(ctx context.Context, method, path, token string, body, out any) error {
	if err := jf.CheckCredentialURL(j.url); err != nil {
		return err
	}
	path, query, _ := strings.Cut(path, "?")
	endpoint, err := url.JoinPath(j.url, path)
	if err != nil {
		return errJellyfinUnreachable
	}
	if query != "" {
		endpoint += "?" + query
	}
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return errJellyfinUnreachable
	}
	authorization := fmt.Sprintf(`MediaBrowser Client="Constellarr", Device="Constellarr", DeviceId=%q, Version="1.0"`, cmp.Or(j.device, jellyfinDevice))
	if token != "" {
		authorization += `, Token="` + token + `"`
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Type", "application/json")
	resp, err := jellyfinClient.Do(req)
	if err != nil {
		if errors.Is(err, jf.ErrCleartext) {
			return jf.ErrCleartext
		}
		return errJellyfinUnreachable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errJellyfinRejected
	case resp.StatusCode == http.StatusForbidden:
		return errJellyfinForbidden
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("Jellyfin returned HTTP status %d", resp.StatusCode)
	case out == nil:
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
		return errors.New("Jellyfin returned an unreadable response")
	}
	return nil
}

func (j jellyfin) users(ctx context.Context) ([]jellyfinUser, error) {
	var users []jellyfinUser
	err := j.call(ctx, http.MethodGet, "/Users", j.key, nil, &users)
	return users, err
}

func (s *Service) jellyfinStatus(ctx context.Context) (JellyfinStatus, error) {
	_, connected := s.jellyfin(ctx)
	status := JellyfinStatus{Connected: connected}
	if err := s.pool.QueryRow(ctx, `SELECT default_role, synced_at, error, notes FROM auth_jellyfin`).Scan(
		&status.DefaultRole, &status.SyncedAt, &status.Error, (*textList)(&status.Notes)); err != nil {
		return JellyfinStatus{}, dbFailure("load Jellyfin settings", err)
	}
	status.Notes = nonNil(status.Notes)
	return status, nil
}

func (s *Service) setJellyfinDefaultRole(ctx context.Context, role string) (JellyfinStatus, error) {
	if role == "" {
		return JellyfinStatus{}, clientError(400, "choose a default role", ErrInvalid)
	}
	if err := ensureRoles(ctx, s.pool, []string{role}); err != nil {
		return JellyfinStatus{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE auth_jellyfin SET default_role = ?1`, role); err != nil {
		return JellyfinStatus{}, dbFailure("save Jellyfin settings", err)
	}
	return s.jellyfinStatus(ctx)
}

// SyncJellyfin mirrors Jellyfin users and records the outcome; it waits for Jellyfin and for the first local administrator.
func (s *Service) SyncJellyfin(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	server, connected := s.jellyfin(ctx)
	if required, err := s.setupRequired(ctx); !connected || required || err != nil {
		return err
	}
	users, err := server.users(ctx)
	operations.ReportProvider("jellyfin", "Jellyfin", err)
	var notes []string
	if err == nil {
		notes, err = s.applyJellyfinUsers(ctx, users)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		s.pool.Exec(ctx, `UPDATE auth_jellyfin SET error = ?1`, jellyfinProblem(err))
		if errors.Is(err, jf.ErrCleartext) {
			return jf.ErrCleartext
		}
		return errors.New(jellyfinProblem(err))
	}
	s.pool.Exec(ctx, `UPDATE auth_jellyfin SET synced_at = ?1, error = '', notes = ?2`, time.Now(), textList(notes))
	s.endJellyfinTokens()
	return nil
}

func jellyfinProblem(err error) string {
	switch {
	case errors.Is(err, errJellyfinRejected), errors.Is(err, errJellyfinForbidden):
		return "Jellyfin rejected the API key. Check it in Settings → Connections."
	case errors.Is(err, errDatabase):
		return "Jellyfin users could not be saved."
	}
	return err.Error()
}

// applyJellyfinUsers reports per-user problems as notes so one odd account never blocks the rest.
func (s *Service) applyJellyfinUsers(ctx context.Context, users []jellyfinUser) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, dbFailure("sync Jellyfin users", err)
	}
	defer tx.Rollback(ctx)
	notes := []string{}
	note := func(err error) error {
		var failure *apiError
		if errors.As(err, &failure) {
			notes = append(notes, failure.message)
			return nil
		}
		return err
	}
	seen := textList{}
	for _, remote := range users {
		if remote.ID == "" {
			continue
		}
		seen = append(seen, remote.ID)
		if err := note(syncJellyfinUser(ctx, tx, remote)); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT id, name FROM auth_users WHERE jellyfin_id IS NOT NULL AND active
		AND jellyfin_id NOT IN (SELECT value FROM json_each(?1))`, seen)
	if err != nil {
		return nil, dbFailure("sync Jellyfin users", err)
	}
	var removed [][2]string
	for rows.Next() {
		var account [2]string
		if err := rows.Scan(&account[0], &account[1]); err != nil {
			rows.Close()
			return nil, dbFailure("sync Jellyfin users", err)
		}
		removed = append(removed, account)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, dbFailure("sync Jellyfin users", err)
	}
	for _, account := range removed {
		if err := note(disableForJellyfin(ctx, tx, account[0], account[1])); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, dbFailure("sync Jellyfin users", err)
	}
	return notes, nil
}

func syncJellyfinUser(ctx context.Context, tx db.Tx, remote jellyfinUser) error {
	var (
		id, name                          string
		active, disabledHere, hasPassword bool
	)
	err := tx.QueryRow(ctx, `SELECT id, name, active, jellyfin_disabled, password_hash <> '' FROM auth_users WHERE jellyfin_id = ?1`,
		remote.ID).Scan(&id, &name, &active, &disabledHere, &hasPassword)
	if errors.Is(err, db.ErrNoRows) {
		if remote.Policy.IsDisabled {
			return nil
		}
		_, err := insertJellyfinUser(ctx, tx, remote)
		return err
	}
	if err != nil {
		return dbFailure("sync Jellyfin user", err)
	}
	if remote.Policy.IsDisabled {
		if active {
			return disableForJellyfin(ctx, tx, id, name)
		}
		return nil
	}
	if !active && disabledHere {
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET active = true, jellyfin_disabled = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
			return dbFailure("sync Jellyfin user", err)
		}
	}
	// Accounts made from Jellyfin follow renames; linked local accounts keep their own name.
	if hasPassword || remote.Name == name {
		return nil
	}
	if validName(remote.Name) != nil {
		return clientError(400, fmt.Sprintf("Jellyfin user %q keeps the name %q here: names must be 2 to 64 characters.", remote.Name, name), ErrInvalid)
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_users SET name = ?2, name_key = ?3, updated_at = ?4 WHERE id = ?1`,
		id, remote.Name, strings.ToLower(remote.Name), time.Now()); err != nil {
		if db.IsUnique(err) {
			return clientError(409, fmt.Sprintf("Jellyfin user %q keeps the name %q here: another account already uses the new name.", remote.Name, name), ErrConflict)
		}
		return dbFailure("sync Jellyfin user", err)
	}
	return nil
}

// insertJellyfinUser creates an account with the default role and no local password; Jellyfin administrators are not promoted.
func insertJellyfinUser(ctx context.Context, tx db.Tx, remote jellyfinUser) (string, error) {
	if validName(remote.Name) != nil {
		return "", clientError(400, fmt.Sprintf("Jellyfin user %q was not added: names must be 2 to 64 characters.", remote.Name), ErrInvalid)
	}
	id := rand.Text()
	if _, err := tx.Exec(ctx, `INSERT INTO auth_users (id, name, name_key, password_hash, active, jellyfin_id) VALUES (?1, ?2, ?3, '', true, ?4)`,
		id, remote.Name, strings.ToLower(remote.Name), remote.ID); err != nil {
		if db.IsUnique(err) {
			return "", clientError(409, fmt.Sprintf("Jellyfin user %q matches an existing account. Open that account to link it.", remote.Name), ErrConflict)
		}
		return "", dbFailure("add Jellyfin user", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_user_roles (user_id, role_id)
		SELECT ?1, r.id FROM auth_jellyfin j JOIN auth_roles r ON r.id = j.default_role`, id); err != nil {
		return "", dbFailure("add Jellyfin user", err)
	}
	return id, nil
}

// disableForJellyfin marks the account so it is enabled again when Jellyfin enables the user.
func disableForJellyfin(ctx context.Context, tx db.Tx, id, name string) error {
	if err := guardLastAdmin(ctx, tx, id, false); err != nil {
		if errors.Is(err, ErrLastAdmin) {
			return clientError(409, fmt.Sprintf("%s is disabled or deleted in Jellyfin but stays enabled as the last administrator.", name), ErrLastAdmin)
		}
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_users SET active = false, jellyfin_disabled = true, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
		return dbFailure("disable Jellyfin user", err)
	}
	return revokeUserCredentials(ctx, tx, id)
}

// linkJellyfin attaches a local account to the Jellyfin user with the same name.
func (s *Service) linkJellyfin(ctx context.Context, id string) (User, error) {
	server, connected := s.jellyfin(ctx)
	if !connected {
		return User{}, clientError(409, "connect Jellyfin in Settings first", ErrInvalid)
	}
	user, err := s.userByID(ctx, s.pool, id)
	if err != nil {
		return User{}, err
	}
	if user.JellyfinID != "" {
		return User{}, clientError(409, "the account is already linked to Jellyfin", ErrConflict)
	}
	var first string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM auth_users ORDER BY created_at, rowid LIMIT 1`).Scan(&first); err != nil {
		return User{}, dbFailure("link Jellyfin user", err)
	}
	if first == id {
		return User{}, clientError(409, "the first administrator stays a local account", ErrForbidden)
	}
	users, err := server.users(ctx)
	if errors.Is(err, jf.ErrCleartext) {
		return User{}, &apiError{status: http.StatusConflict, message: err.Error(), cause: err, code: jf.CleartextCode}
	}
	if err != nil {
		return User{}, clientError(502, jellyfinProblem(err), err)
	}
	for _, remote := range users {
		if !strings.EqualFold(remote.Name, user.Name) || remote.ID == "" {
			continue
		}
		if _, err := s.pool.Exec(ctx, `UPDATE auth_users SET jellyfin_id = ?2, updated_at = ?3 WHERE id = ?1`, id, remote.ID, time.Now()); err != nil {
			if db.IsUnique(err) {
				return User{}, clientError(409, "that Jellyfin user is already linked to another account", ErrConflict)
			}
			return User{}, dbFailure("link Jellyfin user", err)
		}
		return s.userByID(ctx, s.pool, id)
	}
	return User{}, clientError(404, fmt.Sprintf("Jellyfin has no user named %q", user.Name), ErrNotFound)
}

// jellyfinAccount returns the account linked to a signed-in Jellyfin user, creating it on first sign-in.
func (s *Service) jellyfinAccount(ctx context.Context, remote jellyfinUser) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, dbFailure("load Jellyfin account", err)
	}
	defer tx.Rollback(ctx)
	var (
		id                   string
		active, disabledHere bool
	)
	err = tx.QueryRow(ctx, `SELECT id, active, jellyfin_disabled FROM auth_users WHERE jellyfin_id = ?1`, remote.ID).Scan(&id, &active, &disabledHere)
	switch {
	case errors.Is(err, db.ErrNoRows):
		if id, err = insertJellyfinUser(ctx, tx, remote); errors.Is(err, ErrConflict) {
			return User{}, clientError(409, "a Constellarr account with this name already exists; ask an administrator to link it to Jellyfin", ErrConflict)
		} else if errors.Is(err, ErrInvalid) {
			return User{}, clientError(400, "Jellyfin names must be 2 to 64 characters to sign in here", ErrInvalid)
		} else if err != nil {
			return User{}, err
		}
	case err != nil:
		return User{}, dbFailure("load Jellyfin account", err)
	case !active && disabledHere:
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET active = true, jellyfin_disabled = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
			return User{}, dbFailure("load Jellyfin account", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, dbFailure("load Jellyfin account", err)
	}
	return s.userByID(ctx, s.pool, id)
}

func (s *Service) handleJellyfinLogin(w http.ResponseWriter, r *http.Request) {
	var input signIn
	if !decode(w, r, &input) {
		return
	}
	if user, ok := s.checkJellyfin(w, r, input.Name, input.Password); ok {
		s.startSession(w, r, user)
	}
}

// checkJellyfin verifies Jellyfin credentials and writes the error response when sign-in fails.
func (s *Service) checkJellyfin(w http.ResponseWriter, r *http.Request, name, password string) (User, bool) {
	ctx := r.Context()
	name, ip := strings.TrimSpace(name), clientIP(r)
	if s.limited(w, name, ip) {
		return User{}, false
	}
	required, err := s.setupRequired(ctx)
	if err != nil {
		s.fail(w, err)
		return User{}, false
	}
	server, connected := s.jellyfin(ctx)
	if !connected || required || name == "" || len(password) > passwordMaxBytes {
		writeError(w, http.StatusBadRequest, "Jellyfin sign-in is not available")
		return User{}, false
	}
	var result jellyfinSignIn
	err = server.call(ctx, http.MethodPost, "/Users/AuthenticateByName", "", map[string]string{"Username": name, "Pw": password}, &result)
	// Constellarr keeps its own session, so the Jellyfin session ends at once.
	defer server.logout(ctx, result.AccessToken)
	if err == nil && (result.User.ID == "" || result.User.Policy.IsDisabled) {
		err = errJellyfinForbidden
	}
	switch {
	case errors.Is(err, jf.ErrCleartext):
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		return User{}, false
	case errors.Is(err, errJellyfinRejected), errors.Is(err, errJellyfinForbidden):
		s.limiter.fail(name, ip)
		s.recordAudit(ctx, "", name, "login.jellyfin", name, "failure")
		if errors.Is(err, errJellyfinForbidden) {
			forbid(w, "jellyfin_user_disabled", "this Jellyfin account is disabled", "")
		} else {
			writeError(w, http.StatusBadRequest, "the Jellyfin name or password is incorrect")
		}
		return User{}, false
	case err != nil:
		writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later or sign in with a Constellarr account")
		return User{}, false
	}
	user, err := s.jellyfinAccount(ctx, result.User)
	if err != nil {
		s.fail(w, err)
		return User{}, false
	}
	if !user.Active {
		s.recordAudit(ctx, user.ID, user.Name, "login.jellyfin", user.Name, "failure")
		forbid(w, "account_disabled", "your Constellarr account is disabled; ask an administrator to enable it", "")
		return User{}, false
	}
	s.limiter.reset(name, ip)
	s.recordAudit(ctx, user.ID, user.Name, "login.jellyfin", user.Name, "success")
	s.keepSignInToken(ctx, server, user, name, password)
	return user, true
}

func (s *Service) handleJellyfinStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.jellyfinStatus(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Service) handleJellyfinSettings(w http.ResponseWriter, r *http.Request) {
	var input struct {
		DefaultRole string `json:"defaultRole"`
	}
	if !decode(w, r, &input) {
		return
	}
	status, err := s.setJellyfinDefaultRole(r.Context(), strings.TrimSpace(input.DefaultRole))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditActor(r, "users.jellyfin.settings", status.DefaultRole, "success")
	writeJSON(w, http.StatusOK, status)
}

func (s *Service) handleJellyfinSync(w http.ResponseWriter, r *http.Request) {
	if _, connected := s.jellyfin(r.Context()); !connected {
		writeError(w, http.StatusConflict, "connect Jellyfin in Settings first")
		return
	}
	if err := s.SyncJellyfin(r.Context()); errors.Is(err, jf.ErrCleartext) {
		s.auditActor(r, "users.jellyfin.sync", "jellyfin", "failure")
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		return
	}
	status, err := s.jellyfinStatus(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	outcome := "success"
	if status.Error != "" {
		outcome = "failure"
	}
	s.auditActor(r, "users.jellyfin.sync", "jellyfin", outcome)
	writeJSON(w, http.StatusOK, status)
}

func (s *Service) handleJellyfinLink(w http.ResponseWriter, r *http.Request) {
	user, err := s.linkJellyfin(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditActor(r, "user.jellyfin.link", user.Name, "success")
	writeJSON(w, http.StatusOK, user)
}
