package auth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql/driver"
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
	errJellyfinNotFound    = errors.New("Jellyfin user not found")
)

type jellyfinHTTPError struct {
	status int
	body   string
}

func (e *jellyfinHTTPError) Error() string {
	return fmt.Sprintf("Jellyfin returned HTTP status %d", e.status)
}

func isHTTPStatus(err error, status int) bool {
	var httpErr *jellyfinHTTPError
	return errors.As(err, &httpErr) && httpErr.status == status
}

// JellyfinServer returns the connected server's URL, API key, and the address people reach it at; an empty URL or key means Jellyfin is not connected.
type JellyfinServer func(context.Context) (url, apiKey, publicURL string, err error)

// JellyfinSaver persists the Jellyfin connection configured during first-run setup.
type JellyfinSaver func(ctx context.Context, url, apiKey, publicURL string) error

// WithJellyfin lets the service mirror Jellyfin users and sign people in with Jellyfin credentials.
func WithJellyfin(server JellyfinServer) Option {
	return func(s *Service) { s.jellyfinServer = server }
}

// WithJellyfinSaver lets first-run setup connect an existing Jellyfin server.
func WithJellyfinSaver(saver JellyfinSaver) Option {
	return func(s *Service) { s.jellyfinSaver = saver }
}

type JellyfinConflict struct {
	UserID       string `json:"userId"`
	Name         string `json:"name"`
	JellyfinID   string `json:"jellyfinId"`
	JellyfinName string `json:"jellyfinName"`
}

type conflictList []JellyfinConflict

func (l *conflictList) Scan(value any) error {
	switch raw := value.(type) {
	case nil:
		*l = nil
		return nil
	case string:
		return json.Unmarshal([]byte(raw), (*[]JellyfinConflict)(l))
	case []byte:
		return json.Unmarshal(raw, (*[]JellyfinConflict)(l))
	}
	return fmt.Errorf("auth: cannot scan %T into a conflict list", value)
}

func (l conflictList) Value() (driver.Value, error) {
	encoded, err := json.Marshal(nonNilConflicts(l))
	return string(encoded), err
}

func nonNilConflicts(values []JellyfinConflict) []JellyfinConflict {
	if values == nil {
		return []JellyfinConflict{}
	}
	return values
}

type JellyfinStatus struct {
	Connected   bool               `json:"connected"`
	DefaultRole string             `json:"defaultRole"`
	SyncedAt    *time.Time         `json:"syncedAt"`
	Error       string             `json:"error"`
	Notes       []string           `json:"notes"`
	Conflicts   []JellyfinConflict `json:"conflicts"`
}

type jellyfinUser struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Policy struct {
		IsDisabled               bool   `json:"IsDisabled"`
		IsAdministrator          bool   `json:"IsAdministrator"`
		AuthenticationProviderId string `json:"AuthenticationProviderId"`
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
	case resp.StatusCode == http.StatusNotFound:
		return errJellyfinNotFound
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return &jellyfinHTTPError{status: resp.StatusCode, body: strings.TrimSpace(string(raw))}
	case out == nil:
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
		return errors.New("Jellyfin returned an unreadable response")
	}
	return nil
}

func (j jellyfin) systemInfo(ctx context.Context) (string, error) {
	var info struct {
		ID string `json:"Id"`
	}
	if err := j.call(ctx, http.MethodGet, "/System/Info", j.key, nil, &info); err != nil {
		return "", err
	}
	if strings.TrimSpace(info.ID) == "" {
		return "", errors.New("Jellyfin did not report a server ID")
	}
	return strings.TrimSpace(info.ID), nil
}

func (j jellyfin) users(ctx context.Context) ([]jellyfinUser, error) {
	var users []jellyfinUser
	err := j.call(ctx, http.MethodGet, "/Users", j.key, nil, &users)
	return users, err
}

func (j jellyfin) getUserRaw(ctx context.Context, id string) (map[string]any, error) {
	var raw map[string]any
	err := j.call(ctx, http.MethodGet, "/Users/"+url.PathEscape(id), j.key, nil, &raw)
	return raw, err
}

func (j jellyfin) createUser(ctx context.Context, name, password string) (jellyfinUser, error) {
	var created jellyfinUser
	err := j.call(ctx, http.MethodPost, "/Users/New", j.key, map[string]string{"Name": name, "Password": password}, &created)
	return created, err
}

func (j jellyfin) renameUser(ctx context.Context, jellyfinID, newName string) error {
	raw, err := j.getUserRaw(ctx, jellyfinID)
	if err != nil {
		return err
	}
	if cur, _ := raw["Name"].(string); cur == newName {
		return nil
	}
	raw["Name"] = newName
	err = j.call(ctx, http.MethodPost, "/Users?userId="+url.QueryEscape(jellyfinID), j.key, raw, nil)
	if errors.Is(err, errJellyfinNotFound) || isHTTPStatus(err, http.StatusMethodNotAllowed) {
		// Jellyfin 10.8 accepts the user ID in the path instead of a query parameter.
		err = j.call(ctx, http.MethodPost, "/Users/"+url.PathEscape(jellyfinID), j.key, raw, nil)
	}
	return err
}

func (j jellyfin) setUserPassword(ctx context.Context, jellyfinID, newPassword string) error {
	raw, err := j.getUserRaw(ctx, jellyfinID)
	if err != nil {
		return err
	}
	if policy, ok := raw["Policy"].(map[string]any); ok {
		if provider, _ := policy["AuthenticationProviderId"].(string); provider != "" &&
			provider != "Jellyfin.Server.Implementations.Users.DefaultAuthenticationProvider" &&
			provider != "Emby.Server.Implementations.Users.DefaultAuthenticationProvider" {
			return clientError(http.StatusConflict, "this account's password is managed by an external Jellyfin authentication provider", ErrConflict)
		}
	}
	// ResetPassword must stay false; true clears the user's password in Jellyfin.
	body := map[string]any{"NewPw": newPassword, "ResetPassword": false}
	err = j.call(ctx, http.MethodPost, "/Users/Password?userId="+url.QueryEscape(jellyfinID), j.key, body, nil)
	if errors.Is(err, errJellyfinNotFound) || isHTTPStatus(err, http.StatusMethodNotAllowed) {
		err = j.call(ctx, http.MethodPost, "/Users/"+url.PathEscape(jellyfinID)+"/Password", j.key, body, nil)
	}
	return err
}

func (j jellyfin) setUserDisabled(ctx context.Context, jellyfinID string, disabled bool) error {
	raw, err := j.getUserRaw(ctx, jellyfinID)
	if err != nil {
		return err
	}
	policy, ok := raw["Policy"].(map[string]any)
	if !ok {
		policy = map[string]any{}
	}
	if disabled {
		if isAdmin, _ := policy["IsAdministrator"].(bool); isAdmin {
			return clientError(http.StatusConflict, "Jellyfin does not allow disabling Jellyfin administrators; remove their administrator role in Jellyfin first", ErrConflict)
		}
	}
	policy["IsDisabled"] = disabled
	err = j.call(ctx, http.MethodPost, "/Users/"+url.PathEscape(jellyfinID)+"/Policy", j.key, policy, nil)
	if disabled && errors.Is(err, errJellyfinForbidden) {
		return clientError(http.StatusConflict, "Jellyfin does not allow disabling Jellyfin administrators; remove their administrator role in Jellyfin first", ErrConflict)
	}
	return err
}

func (j jellyfin) deleteUser(ctx context.Context, jellyfinID string) error {
	err := j.call(ctx, http.MethodDelete, "/Users/"+url.PathEscape(jellyfinID), j.key, nil, nil)
	if errors.Is(err, errJellyfinNotFound) {
		return nil
	}
	if errors.Is(err, errJellyfinForbidden) || isHTTPStatus(err, http.StatusBadRequest) || isHTTPStatus(err, http.StatusConflict) || isHTTPStatus(err, http.StatusInternalServerError) {
		return clientError(http.StatusConflict, "Jellyfin refused to delete this user; it may be the last Jellyfin administrator", ErrConflict)
	}
	return err
}

func jellyfinOpError(err error, conflictMsg string) error {
	if err == nil {
		return nil
	}
	var failure *apiError
	if errors.As(err, &failure) {
		return err
	}
	if errors.Is(err, jf.ErrCleartext) {
		return &apiError{status: http.StatusConflict, message: err.Error(), cause: err, code: jf.CleartextCode}
	}
	if errors.Is(err, errJellyfinNotFound) {
		return clientError(http.StatusConflict, "this user no longer exists in Jellyfin", ErrConflict)
	}
	if conflictMsg != "" && (isHTTPStatus(err, http.StatusBadRequest) || isHTTPStatus(err, http.StatusConflict)) {
		return clientError(http.StatusConflict, conflictMsg, ErrConflict)
	}
	return clientError(http.StatusBadGateway, jellyfinProblem(err), err)
}

func (s *Service) jellyfinStatus(ctx context.Context) (JellyfinStatus, error) {
	_, connected := s.jellyfin(ctx)
	status := JellyfinStatus{Connected: connected}
	if err := s.pool.QueryRow(ctx, `SELECT default_role, synced_at, error, notes, conflicts FROM auth_jellyfin`).Scan(
		&status.DefaultRole, &status.SyncedAt, &status.Error, (*textList)(&status.Notes), (*conflictList)(&status.Conflicts)); err != nil {
		return JellyfinStatus{}, dbFailure("load Jellyfin settings", err)
	}
	status.Notes = nonNil(status.Notes)
	status.Conflicts = nonNilConflicts(status.Conflicts)
	return status, nil
}

func (s *Service) jellyfinSynced(ctx context.Context) bool {
	var synced bool
	return s.pool.QueryRow(ctx, `SELECT synced_at IS NOT NULL FROM auth_jellyfin`).Scan(&synced) == nil && synced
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

// SyncJellyfin mirrors Jellyfin users and records the outcome; it waits for Jellyfin and for the first administrator.
func (s *Service) SyncJellyfin(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	server, connected := s.jellyfin(ctx)
	if required, err := s.setupRequired(ctx); !connected || required || err != nil {
		return err
	}
	serverID, err := server.systemInfo(ctx)
	var users []jellyfinUser
	if err == nil {
		users, err = server.users(ctx)
	}
	operations.ReportProvider("jellyfin", "Jellyfin", err)
	var (
		notes     []string
		conflicts []JellyfinConflict
	)
	if err == nil {
		notes, conflicts, err = s.applyJellyfinUsers(ctx, serverID, users)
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
	s.pool.Exec(ctx, `UPDATE auth_jellyfin SET synced_at = ?1, error = '', notes = ?2, conflicts = ?3`,
		time.Now(), textList(notes), conflictList(conflicts))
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
func (s *Service) applyJellyfinUsers(ctx context.Context, serverID string, users []jellyfinUser) ([]string, []JellyfinConflict, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, dbFailure("sync Jellyfin users", err)
	}
	defer tx.Rollback(ctx)
	var storedServerID string
	if err := tx.QueryRow(ctx, `SELECT server_id FROM auth_jellyfin`).Scan(&storedServerID); err != nil {
		return nil, nil, dbFailure("sync Jellyfin users", err)
	}
	if storedServerID != "" && storedServerID != serverID {
		// Accounts that relied entirely on the old server must authenticate again.
		const previousUsers = `SELECT id FROM auth_users WHERE jellyfin_id IS NOT NULL AND password_hash = ''`
		if _, err := tx.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id IN (`+previousUsers+`)`); err != nil {
			return nil, nil, dbFailure("revoke Jellyfin sessions", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM auth_tokens WHERE user_id IN (`+previousUsers+`)`); err != nil {
			return nil, nil, dbFailure("revoke Jellyfin credentials", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_id = NULL, jellyfin_disabled = false, jellyfin_removed = false`); err != nil {
			return nil, nil, dbFailure("reset Jellyfin bindings", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_jellyfin_tokens SET user_id = NULL`); err != nil {
			return nil, nil, dbFailure("retire Jellyfin tokens", err)
		}
	}
	if storedServerID != serverID {
		if _, err := tx.Exec(ctx, `UPDATE auth_jellyfin SET server_id = ?1`, serverID); err != nil {
			return nil, nil, dbFailure("save Jellyfin server", err)
		}
	}
	notes := []string{}
	conflicts := []JellyfinConflict{}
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
		conflict, err := syncJellyfinUser(ctx, tx, remote)
		if conflict != nil {
			conflicts = append(conflicts, *conflict)
		}
		if err := note(err); err != nil {
			return nil, nil, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT id, name, active, jellyfin_removed FROM auth_users WHERE jellyfin_id IS NOT NULL
		AND jellyfin_id NOT IN (SELECT value FROM json_each(?1))`, seen)
	if err != nil {
		return nil, nil, dbFailure("sync Jellyfin users", err)
	}
	type missingAccount struct {
		id, name            string
		active, removedHere bool
	}
	var removed []missingAccount
	for rows.Next() {
		var account missingAccount
		if err := rows.Scan(&account.id, &account.name, &account.active, &account.removedHere); err != nil {
			rows.Close()
			return nil, nil, dbFailure("sync Jellyfin users", err)
		}
		removed = append(removed, account)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, dbFailure("sync Jellyfin users", err)
	}
	for _, account := range removed {
		if account.active {
			if err := note(disableForJellyfin(ctx, tx, account.id, account.name, true)); err != nil {
				return nil, nil, err
			}
		} else if !account.removedHere {
			if _, err := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_removed = true, updated_at = ?2 WHERE id = ?1`, account.id, time.Now()); err != nil {
				return nil, nil, dbFailure("mark removed Jellyfin user", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, dbFailure("sync Jellyfin users", err)
	}
	return notes, conflicts, nil
}

func syncJellyfinUser(ctx context.Context, tx db.Tx, remote jellyfinUser) (*JellyfinConflict, error) {
	var (
		id, name                          string
		active, disabledHere, removedHere bool
	)
	err := tx.QueryRow(ctx, `SELECT id, name, active, jellyfin_disabled, jellyfin_removed FROM auth_users WHERE jellyfin_id = ?1`,
		remote.ID).Scan(&id, &name, &active, &disabledHere, &removedHere)
	if errors.Is(err, db.ErrNoRows) {
		if remote.Policy.IsDisabled {
			return nil, nil
		}
		_, err := insertJellyfinUser(ctx, tx, remote)
		if errors.Is(err, ErrConflict) {
			var existingID, existingName string
			if qerr := tx.QueryRow(ctx, `SELECT id, name FROM auth_users WHERE name_key = ?1 AND jellyfin_id IS NULL`, strings.ToLower(remote.Name)).Scan(&existingID, &existingName); qerr == nil {
				return &JellyfinConflict{UserID: existingID, Name: existingName, JellyfinID: remote.ID, JellyfinName: remote.Name}, nil
			}
		}
		return nil, err
	}
	if err != nil {
		return nil, dbFailure("sync Jellyfin user", err)
	}
	if remote.Policy.IsDisabled {
		if active {
			if err := disableForJellyfin(ctx, tx, id, name, false); err != nil {
				return nil, err
			}
		} else if removedHere {
			if _, err := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_removed = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
				return nil, dbFailure("sync Jellyfin user", err)
			}
		}
	} else if !active && disabledHere {
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET active = true, jellyfin_disabled = false, jellyfin_removed = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
			return nil, dbFailure("sync Jellyfin user", err)
		}
	} else if removedHere {
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_removed = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
			return nil, dbFailure("sync Jellyfin user", err)
		}
	}
	if remote.Name == name {
		return nil, nil
	}
	if validName(remote.Name) != nil {
		return nil, clientError(400, fmt.Sprintf("Jellyfin user %q keeps the name %q here: the name contains unsupported characters or length.", remote.Name, name), ErrInvalid)
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_users SET name = ?2, name_key = ?3, updated_at = ?4 WHERE id = ?1`,
		id, remote.Name, strings.ToLower(remote.Name), time.Now()); err != nil {
		if db.IsUnique(err) {
			return nil, clientError(409, fmt.Sprintf("Jellyfin user %q keeps the name %q here: another account already uses the new name.", remote.Name, name), ErrConflict)
		}
		return nil, dbFailure("sync Jellyfin user", err)
	}
	return nil, nil
}

// insertJellyfinUser creates an account with the default role and no local password; Jellyfin administrators are not promoted.
func insertJellyfinUser(ctx context.Context, tx db.Tx, remote jellyfinUser) (string, error) {
	if validName(remote.Name) != nil {
		return "", clientError(400, fmt.Sprintf("Jellyfin user %q was not added: the name contains unsupported characters or length.", remote.Name), ErrInvalid)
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
func disableForJellyfin(ctx context.Context, tx db.Tx, id, name string, removed bool) error {
	if err := guardLastAdmin(ctx, tx, id, false); err != nil {
		if errors.Is(err, ErrLastAdmin) {
			if removed {
				if _, uerr := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_removed = true, updated_at = ?2 WHERE id = ?1`, id, time.Now()); uerr != nil {
					return dbFailure("mark removed Jellyfin user", uerr)
				}
			}
			return clientError(409, fmt.Sprintf("%s is disabled or deleted in Jellyfin but stays enabled as the last administrator.", name), ErrLastAdmin)
		}
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_users SET active = false, jellyfin_disabled = true, jellyfin_removed = ?2, updated_at = ?3 WHERE id = ?1`, id, removed, time.Now()); err != nil {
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
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return User{}, dbFailure("link Jellyfin user", err)
		}
		defer tx.Rollback(ctx)
		clearHash := !contains(user.Roles, roleAdmin)
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_id = ?2, jellyfin_disabled = false, jellyfin_removed = false,
			password_hash = CASE WHEN ?3 THEN '' ELSE password_hash END, updated_at = ?4 WHERE id = ?1`,
			id, remote.ID, clearHash, time.Now()); err != nil {
			if db.IsUnique(err) {
				return User{}, clientError(409, "that Jellyfin user is already linked to another account", ErrConflict)
			}
			return User{}, dbFailure("link Jellyfin user", err)
		}
		var current conflictList
		if err := tx.QueryRow(ctx, `SELECT conflicts FROM auth_jellyfin`).Scan(&current); err != nil {
			return User{}, dbFailure("link Jellyfin user", err)
		}
		remaining := make(conflictList, 0, len(current))
		for _, conflict := range current {
			if conflict.UserID != id && conflict.JellyfinID != remote.ID {
				remaining = append(remaining, conflict)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_jellyfin SET conflicts = ?1`, remaining); err != nil {
			return User{}, dbFailure("link Jellyfin user", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return User{}, dbFailure("link Jellyfin user", err)
		}
		return s.userByID(ctx, s.pool, id)
	}
	return User{}, clientError(404, fmt.Sprintf("Jellyfin has no user named %q", user.Name), ErrNotFound)
}

// jellyfinAccount returns the account linked to a signed-in Jellyfin user, creating it on first sign-in.
func (s *Service) jellyfinAccount(ctx context.Context, remote jellyfinUser, serverID string) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, dbFailure("load Jellyfin account", err)
	}
	defer tx.Rollback(ctx)
	var syncedID string
	if err := tx.QueryRow(ctx, `SELECT server_id FROM auth_jellyfin`).Scan(&syncedID); err != nil {
		return User{}, dbFailure("load Jellyfin server", err)
	}
	if syncedID != "" && serverID != syncedID {
		return User{}, clientError(409, "sync users from the new Jellyfin server before signing in", ErrInvalid)
	}
	var (
		id                                string
		active, disabledHere, removedHere bool
	)
	err = tx.QueryRow(ctx, `SELECT id, active, jellyfin_disabled, jellyfin_removed FROM auth_users WHERE jellyfin_id = ?1`, remote.ID).Scan(&id, &active, &disabledHere, &removedHere)
	switch {
	case errors.Is(err, db.ErrNoRows):
		if id, err = insertJellyfinUser(ctx, tx, remote); errors.Is(err, ErrConflict) {
			return User{}, clientError(409, "a Constellarr account with this name already exists; ask an administrator to link it to Jellyfin", ErrConflict)
		} else if errors.Is(err, ErrInvalid) {
			return User{}, clientError(400, "this Jellyfin username cannot be used to sign in here", ErrInvalid)
		} else if err != nil {
			return User{}, err
		}
	case err != nil:
		return User{}, dbFailure("load Jellyfin account", err)
	case !active && disabledHere:
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET active = true, jellyfin_disabled = false, jellyfin_removed = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
			return User{}, dbFailure("load Jellyfin account", err)
		}
	case removedHere:
		if _, err := tx.Exec(ctx, `UPDATE auth_users SET jellyfin_removed = false, updated_at = ?2 WHERE id = ?1`, id, time.Now()); err != nil {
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
	if user, ok := s.checkCredentials(w, r, input.Name, input.Password); ok {
		s.startSession(w, r, user)
	}
}

// checkCredentials verifies sign-in against Jellyfin when connected (with JIT provisioning for unlinked accounts and offline admin fallback), or locally when disconnected.
func (s *Service) checkCredentials(w http.ResponseWriter, r *http.Request, name, password string) (User, bool) {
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
	if required {
		writeError(w, http.StatusBadRequest, "sign-in is not available until setup is complete")
		return User{}, false
	}
	if name == "" || len(password) > passwordMaxBytes {
		verifyPassword("", s.dummyHash)
		s.limiter.fail(name, ip)
		s.recordAudit(ctx, "", name, "login", name, "failure")
		writeError(w, http.StatusBadRequest, "the name or password is incorrect")
		return User{}, false
	}
	server, connected := s.jellyfin(ctx)
	if !connected {
		user, hash, err := s.accountByName(ctx, name)
		valid := err == nil && password != "" && verifyPassword(password, hash)
		if err != nil || hash == "" || password == "" {
			verifyPassword(password, s.dummyHash)
		}
		if !valid || !user.Active {
			s.limiter.fail(name, ip)
			s.recordAudit(ctx, "", name, "login", name, "failure")
			writeError(w, http.StatusBadRequest, "the name or password is incorrect")
			return User{}, false
		}
		s.limiter.reset(name, ip)
		s.recordAudit(ctx, user.ID, user.Name, "login", user.Name, "success")
		return user, true
	}

	var result jellyfinSignIn
	err = server.call(ctx, http.MethodPost, "/Users/AuthenticateByName", "", map[string]string{"Username": name, "Pw": password}, &result)
	// Constellarr keeps its own session, so the temporary Jellyfin sign-in session ends at once.
	defer server.logout(ctx, result.AccessToken)
	if err == nil && (result.User.ID == "" || result.User.Policy.IsDisabled) {
		err = errJellyfinForbidden
	}
	switch {
	case err == nil:
		user, err := s.jellyfinAccount(ctx, result.User, result.ServerID)
		if errors.Is(err, ErrConflict) {
			// An unlinked local account sharing both name and password can still sign in locally to resolve the link.
			localUser, hash, lerr := s.accountByName(ctx, name)
			if lerr == nil && localUser.Active && localUser.JellyfinID == "" && hash != "" && password != "" && verifyPassword(password, hash) {
				s.limiter.reset(name, ip)
				s.recordAudit(ctx, localUser.ID, localUser.Name, "login", localUser.Name, "success")
				return localUser, true
			}
		}
		if err != nil {
			s.fail(w, err)
			return User{}, false
		}
		if !user.Active {
			s.recordAudit(ctx, user.ID, user.Name, "login", user.Name, "failure")
			forbid(w, "account_disabled", "your Constellarr account is disabled; ask an administrator to enable it", "")
			return User{}, false
		}
		if contains(user.Roles, roleAdmin) && password != "" {
			if hash, herr := hashPassword(password); herr == nil {
				_, _ = s.pool.Exec(ctx, `UPDATE auth_users SET password_hash = ?2 WHERE id = ?1`, user.ID, hash)
				user.HasPassword = true
			}
		}
		s.limiter.reset(name, ip)
		s.recordAudit(ctx, user.ID, user.Name, "login", user.Name, "success")
		s.keepSignInToken(ctx, server, user, name, password)
		return user, true

	case errors.Is(err, jf.ErrCleartext):
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		return User{}, false

	case errors.Is(err, errJellyfinForbidden):
		s.limiter.fail(name, ip)
		s.recordAudit(ctx, "", name, "login", name, "failure")
		forbid(w, "jellyfin_user_disabled", "this Jellyfin account is disabled", "")
		return User{}, false

	case errors.Is(err, errJellyfinRejected):
		localUser, hash, lerr := s.accountByName(ctx, name)
		// Unlinked local accounts created before Jellyfin was connected are provisioned in Jellyfin on next sign-in.
		if lerr == nil && localUser.Active && localUser.JellyfinID == "" && hash != "" && password != "" && verifyPassword(password, hash) {
			if created, cerr := server.createUser(ctx, localUser.Name, password); cerr == nil && created.ID != "" {
				clearHash := !contains(localUser.Roles, roleAdmin)
				if _, uerr := s.pool.Exec(ctx, `UPDATE auth_users SET jellyfin_id = ?2, jellyfin_disabled = false, jellyfin_removed = false,
					password_hash = CASE WHEN ?3 THEN '' ELSE password_hash END, updated_at = ?4 WHERE id = ?1`,
					localUser.ID, created.ID, clearHash, time.Now()); uerr == nil {
					if reloaded, rerr := s.userByID(ctx, s.pool, localUser.ID); rerr == nil {
						localUser = reloaded
					}
					s.keepSignInToken(ctx, server, localUser, localUser.Name, password)
				}
			}
			s.limiter.reset(name, ip)
			s.recordAudit(ctx, localUser.ID, localUser.Name, "login", localUser.Name, "success")
			return localUser, true
		}
		if lerr != nil || !localUser.Active || localUser.JellyfinID != "" || hash == "" || password == "" {
			verifyPassword(password, s.dummyHash)
		}
		s.limiter.fail(name, ip)
		s.recordAudit(ctx, "", name, "login", name, "failure")
		writeError(w, http.StatusBadRequest, "the name or password is incorrect")
		return User{}, false

	case isJellyfinUnavailable(err):
		// Administrators with a cached hash can still sign in while Jellyfin is unreachable.
		localUser, hash, lerr := s.accountByName(ctx, name)
		isAdminWithHash := lerr == nil && contains(localUser.Roles, roleAdmin) && hash != ""
		if isAdminWithHash && localUser.Active && password != "" && verifyPassword(password, hash) {
			s.limiter.reset(name, ip)
			s.recordAudit(ctx, localUser.ID, localUser.Name, "login.offline", localUser.Name, "success")
			return localUser, true
		}
		if !isAdminWithHash || !localUser.Active || password == "" {
			verifyPassword(password, s.dummyHash)
		}
		if isAdminWithHash {
			s.limiter.fail(name, ip)
			s.recordAudit(ctx, "", name, "login.offline", name, "failure")
			writeError(w, http.StatusBadRequest, "the name or password is incorrect")
			return User{}, false
		}
		writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later")
		return User{}, false

	default:
		writeError(w, http.StatusBadGateway, "Jellyfin could not complete sign-in; try again later")
		return User{}, false
	}
}

func isJellyfinUnavailable(err error) bool {
	if errors.Is(err, errJellyfinUnreachable) {
		return true
	}
	var httpErr *jellyfinHTTPError
	return errors.As(err, &httpErr) && httpErr.status >= 500
}

func (s *Service) handleJellyfinSetup(w http.ResponseWriter, r *http.Request) {
	var input jellyfinSetup
	if !decode(w, r, &input) {
		return
	}
	ctx := r.Context()
	input.URL = strings.TrimSpace(input.URL)
	input.APIKey = strings.TrimSpace(input.APIKey)
	input.PublicURL = strings.TrimSpace(input.PublicURL)
	input.Name = strings.TrimSpace(input.Name)
	required, err := s.setupRequired(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !required {
		s.fail(w, clientError(http.StatusConflict, "setup has already been completed", ErrSetupComplete))
		return
	}
	if s.jellyfinSaver == nil {
		writeError(w, http.StatusConflict, "Jellyfin setup is not available")
		return
	}
	if input.URL == "" || input.APIKey == "" || input.Name == "" || len(input.Password) > passwordMaxBytes {
		writeError(w, http.StatusBadRequest, "enter the Jellyfin URL, API key, and administrator credentials")
		return
	}
	if err := jf.CheckCredentialURL(input.URL); errors.Is(err, jf.ErrCleartext) {
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		return
	} else if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.PublicURL != "" {
		if parsed, err := url.Parse(input.PublicURL); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			writeError(w, http.StatusBadRequest, "public URL must be a valid http or https URL")
			return
		}
	}
	ip := clientIP(r)
	if s.limited(w, input.Name, ip) {
		return
	}
	server := jellyfin{url: input.URL, key: input.APIKey, public: input.PublicURL, device: jellyfinDevice}
	serverID, err := server.systemInfo(ctx)
	switch {
	case errors.Is(err, jf.ErrCleartext):
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		return
	case errors.Is(err, errJellyfinRejected), errors.Is(err, errJellyfinForbidden):
		writeError(w, http.StatusBadRequest, "Jellyfin rejected the API key")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; check the server URL")
		return
	}
	var result jellyfinSignIn
	err = server.call(ctx, http.MethodPost, "/Users/AuthenticateByName", "", map[string]string{"Username": input.Name, "Pw": input.Password}, &result)
	defer server.logout(ctx, result.AccessToken)
	if err == nil && (result.User.ID == "" || result.User.Policy.IsDisabled) {
		err = errJellyfinForbidden
	}
	switch {
	case errors.Is(err, jf.ErrCleartext):
		writeCodedError(w, http.StatusConflict, jf.CleartextCode, err.Error())
		return
	case errors.Is(err, errJellyfinRejected):
		s.limiter.fail(input.Name, ip)
		writeError(w, http.StatusBadRequest, "the Jellyfin name or password is incorrect")
		return
	case errors.Is(err, errJellyfinForbidden):
		s.limiter.fail(input.Name, ip)
		forbid(w, "jellyfin_user_disabled", "this Jellyfin account is disabled", "")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "Jellyfin could not be reached; try again later")
		return
	}
	if !result.User.Policy.IsAdministrator {
		forbid(w, "jellyfin_admin_required", "sign in with a Jellyfin administrator account to set up Constellarr", "")
		return
	}
	if err := validName(result.User.Name); err != nil {
		s.fail(w, err)
		return
	}
	hash := ""
	if input.Password != "" {
		hash, err = hashPassword(input.Password)
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	user, secret, expires, err := s.setupJellyfin(ctx, result.User.ID, result.User.Name, hash, serverID, ip, r.UserAgent())
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.jellyfinSaver(ctx, input.URL, input.APIKey, input.PublicURL); err != nil {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM auth_users WHERE id = ?1`, user.ID)
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE auth_jellyfin SET server_id = ''`)
		var failure *apiError
		if errors.As(err, &failure) {
			s.fail(w, err)
		} else {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.limiter.reset(input.Name, ip)
	if !s.jellyfinSynced(ctx) {
		_ = s.SyncJellyfin(ctx)
	}
	s.keepSignInToken(ctx, server, user, result.User.Name, input.Password)
	s.setSessionCookie(w, r, secret, expires)
	writeJSON(w, http.StatusCreated, user)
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
