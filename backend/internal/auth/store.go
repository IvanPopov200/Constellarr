package auth

import (
	"context"
	"crypto/rand"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

// Sentinels mark expected outcomes; apiError adds the client status and message.
var (
	ErrNotFound      = errors.New("auth: not found")
	ErrConflict      = errors.New("auth: conflict")
	ErrInvalid       = errors.New("auth: invalid input")
	ErrForbidden     = errors.New("auth: forbidden")
	ErrLastAdmin     = errors.New("auth: the last active administrator cannot be removed")
	ErrSetupComplete = errors.New("auth: setup has already been completed")
	// ErrUnauthenticated means the credential was rejected, unlike a lookup that failed.
	ErrUnauthenticated = errors.New("auth: invalid credentials")
)

var (
	errDatabase = errors.New("database operation failed")
)

// apiError carries a client-safe status and message; anything else becomes a 500.
type apiError struct {
	status  int
	message string
	cause   error
	// code is the machine-readable reason a 403 carries.
	code string
}

func (e *apiError) Error() string { return e.message }
func (e *apiError) Unwrap() error { return e.cause }

func clientError(status int, message string, cause error) error {
	return &apiError{status: status, message: message, cause: cause}
}

// User permissions are the union of the grants of its roles.
type User struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Active          bool       `json:"active"`
	Roles           []string   `json:"roles"`
	Permissions     []string   `json:"permissions"`
	CreatedAt       time.Time  `json:"createdAt"`
	LastLoginAt     *time.Time `json:"lastLoginAt"`
	JellyfinID      string     `json:"jellyfinId"`
	JellyfinRemoved bool       `json:"jellyfinRemoved"`
	HasPassword     bool       `json:"hasPassword"`
}

type Role struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
}

// Token hides the secret, which is only returned at creation.
type Token struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Permissions []string   `json:"permissions"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
	Device      bool       `json:"device"`
}

type AuditEntry struct {
	At        time.Time `json:"at"`
	ActorID   string    `json:"actorId"`
	ActorName string    `json:"actorName"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Outcome   string    `json:"outcome"`
}

type querier interface {
	Exec(context.Context, string, ...any) (db.CommandTag, error)
	Query(context.Context, string, ...any) (db.Rows, error)
	QueryRow(context.Context, string, ...any) db.Row
}

// textList stores string sets as JSON arrays.
type textList []string

func (l *textList) Scan(value any) error {
	switch raw := value.(type) {
	case nil:
		*l = nil
		return nil
	case string:
		return json.Unmarshal([]byte(raw), (*[]string)(l))
	case []byte:
		return json.Unmarshal(raw, (*[]string)(l))
	}
	return fmt.Errorf("auth: cannot scan %T into a text list", value)
}

func (l textList) Value() (driver.Value, error) {
	encoded, err := json.Marshal(nonNil(l))
	return string(encoded), err
}

type rowScanner interface {
	Scan(dest ...any) error
}

const (
	userRolesSQL = `(SELECT json_group_array(name) FROM (SELECT r.name FROM auth_user_roles ur
		JOIN auth_roles r ON r.id = ur.role_id WHERE ur.user_id = u.id ORDER BY r.name))`
	userPermissionsSQL = `(SELECT json_group_array(permission) FROM (SELECT DISTINCT rp.permission FROM auth_user_roles ur
		JOIN auth_role_permissions rp ON rp.role_id = ur.role_id WHERE ur.user_id = u.id ORDER BY rp.permission))`
	rolePermissionsSQL = `(SELECT json_group_array(permission) FROM (
		SELECT rp.permission FROM auth_role_permissions rp WHERE rp.role_id = r.id ORDER BY rp.permission))`
	userColumns = `u.id, u.name, u.active, u.created_at, u.last_login_at, ` + userRolesSQL + `, ` + userPermissionsSQL +
		`, coalesce(u.jellyfin_id, ''), u.jellyfin_removed, u.password_hash <> ''`
)

// dbFailure keeps the cause for logs; handlers answer errDatabase with a generic message.
func dbFailure(op string, cause error) error {
	return fmt.Errorf("auth: %s: %w: %w", op, errDatabase, cause)
}

func scanUser(row rowScanner) (User, error) {
	var user User
	if err := row.Scan(&user.ID, &user.Name, &user.Active, &user.CreatedAt, &user.LastLoginAt,
		(*textList)(&user.Roles), (*textList)(&user.Permissions), &user.JellyfinID, &user.JellyfinRemoved, &user.HasPassword); err != nil {
		return User{}, err
	}
	user.Roles = nonNil(user.Roles)
	user.Permissions = orderPermissions(nonNil(user.Permissions))
	return user, nil
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// verifySchema fails fast when the shared downloads migration chain has not created the auth tables.
func (s *Service) verifySchema(ctx context.Context) error {
	var missing bool
	err := s.pool.QueryRow(ctx, `SELECT count(*) < 7 FROM sqlite_schema WHERE type = 'table' AND name IN
		('auth_users', 'auth_roles', 'auth_role_permissions', 'auth_user_roles', 'auth_sessions', 'auth_tokens', 'auth_audit')`).Scan(&missing)
	if err != nil {
		return dbFailure("verify schema", err)
	}
	if missing {
		return errors.New("auth: the auth schema is missing; run the downloads migrations (007_auth.sql) first")
	}
	return nil
}

// seedBuiltinRoles recreates the fixed permission sets of built-in roles.
func seedBuiltinRoles(ctx context.Context, pool *db.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return dbFailure("seed roles", err)
	}
	defer tx.Rollback(ctx)
	for _, role := range builtinRoles {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_roles (id, name, name_key, builtin) VALUES (?1, ?1, ?1, true)
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, name_key = EXCLUDED.name_key, builtin = true`, role.id); err != nil {
			return dbFailure("seed roles", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM auth_role_permissions WHERE role_id = ?1`, role.id); err != nil {
			return dbFailure("seed roles", err)
		}
		for _, permission := range role.permissions {
			if _, err := tx.Exec(ctx, `INSERT INTO auth_role_permissions (role_id, permission) VALUES (?1, ?2)`, role.id, permission); err != nil {
				return dbFailure("seed roles", err)
			}
		}
	}
	return tx.Commit(ctx)
}

func (s *Service) setupRequired(ctx context.Context) (bool, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users)`).Scan(&exists); err != nil {
		return false, dbFailure("check setup", err)
	}
	return !exists, nil
}

// setup atomically claims first-run setup and returns the initial administrator session.
func (s *Service) setup(ctx context.Context, name, password, clientIP, userAgent string) (User, string, time.Time, error) {
	if err := validName(name); err != nil {
		return User{}, "", time.Time{}, err
	}
	if err := validPassword(password); err != nil {
		return User{}, "", time.Time{}, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	// Immediate write transactions serialize concurrent setup claims.
	defer tx.Rollback(ctx)
	var claimed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users)`).Scan(&claimed); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	if claimed {
		return User{}, "", time.Time{}, clientError(409, "setup has already been completed", ErrSetupComplete)
	}
	id := rand.Text()
	if _, err := tx.Exec(ctx, `INSERT INTO auth_users (id, name, name_key, password_hash, active) VALUES (?1, ?2, ?3, ?4, true)`,
		id, name, strings.ToLower(name), hash); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_user_roles (user_id, role_id) VALUES (?1, ?2)`, id, roleAdmin); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	secret, expires, err := insertSession(ctx, tx, id, clientIP, userAgent)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	if err := insertAudit(ctx, tx, id, name, "setup", name, "success"); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	user, err := s.userByID(ctx, s.pool, id)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	return user, secret, expires, nil
}

// setupJellyfin atomically claims first-run setup with an existing Jellyfin administrator.
func (s *Service) setupJellyfin(ctx context.Context, jellyfinID, name, hash, serverID, clientIP, userAgent string) (User, string, time.Time, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	defer tx.Rollback(ctx)
	var claimed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users)`).Scan(&claimed); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	if claimed {
		return User{}, "", time.Time{}, clientError(409, "setup has already been completed", ErrSetupComplete)
	}
	id := rand.Text()
	if _, err := tx.Exec(ctx, `INSERT INTO auth_users (id, name, name_key, password_hash, active, jellyfin_id) VALUES (?1, ?2, ?3, ?4, true, ?5)`,
		id, name, strings.ToLower(name), hash, jellyfinID); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_user_roles (user_id, role_id) VALUES (?1, ?2)`, id, roleAdmin); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	if serverID != "" {
		if _, err := tx.Exec(ctx, `UPDATE auth_jellyfin SET server_id = ?1`, serverID); err != nil {
			return User{}, "", time.Time{}, dbFailure("setup", err)
		}
	}
	secret, expires, err := insertSession(ctx, tx, id, clientIP, userAgent)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	if err := insertAudit(ctx, tx, id, name, "setup.jellyfin", name, "success"); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, "", time.Time{}, dbFailure("setup", err)
	}
	user, err := s.userByID(ctx, s.pool, id)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	return user, secret, expires, nil
}

func (s *Service) DisplayName(ctx context.Context, id string) string {
	var name string
	if err := s.pool.QueryRow(ctx, `SELECT name FROM auth_users WHERE id = ?1`, id).Scan(&name); err != nil {
		return ""
	}
	return name
}

func (s *Service) userByID(ctx context.Context, q querier, id string) (User, error) {
	user, err := scanUser(q.QueryRow(ctx, `SELECT `+userColumns+` FROM auth_users u WHERE u.id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return User{}, clientError(404, "user not found", ErrNotFound)
	}
	if err != nil {
		return User{}, dbFailure("load user", err)
	}
	return user, nil
}

func (s *Service) accountByName(ctx context.Context, name string) (User, string, error) {
	var (
		user User
		hash string
	)
	err := s.pool.QueryRow(ctx, `SELECT `+userColumns+`, u.password_hash FROM auth_users u WHERE u.name_key = ?1`,
		strings.ToLower(name)).Scan(&user.ID, &user.Name, &user.Active, &user.CreatedAt, &user.LastLoginAt,
		(*textList)(&user.Roles), (*textList)(&user.Permissions), &user.JellyfinID, &user.JellyfinRemoved, &user.HasPassword, &hash)
	if errors.Is(err, db.ErrNoRows) {
		return User{}, "", clientError(404, "account not found", ErrNotFound)
	}
	if err != nil {
		return User{}, "", dbFailure("load account", err)
	}
	user.Roles = nonNil(user.Roles)
	user.Permissions = orderPermissions(nonNil(user.Permissions))
	return user, hash, nil
}

func (s *Service) accountByID(ctx context.Context, id string) (User, string, error) {
	var (
		user User
		hash string
	)
	err := s.pool.QueryRow(ctx, `SELECT `+userColumns+`, u.password_hash FROM auth_users u WHERE u.id = ?1`,
		id).Scan(&user.ID, &user.Name, &user.Active, &user.CreatedAt, &user.LastLoginAt,
		(*textList)(&user.Roles), (*textList)(&user.Permissions), &user.JellyfinID, &user.JellyfinRemoved, &user.HasPassword, &hash)
	if errors.Is(err, db.ErrNoRows) {
		return User{}, "", clientError(404, "account not found", ErrNotFound)
	}
	if err != nil {
		return User{}, "", dbFailure("load account", err)
	}
	user.Roles = nonNil(user.Roles)
	user.Permissions = orderPermissions(nonNil(user.Permissions))
	return user, hash, nil
}

func (s *Service) listUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userColumns+` FROM auth_users u ORDER BY unicode_lower(u.name)`)
	if err != nil {
		return nil, dbFailure("list users", err)
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, dbFailure("list users", err)
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, dbFailure("list users", err)
	}
	return users, nil
}

func (s *Service) createUser(ctx context.Context, name, password string, active bool, roleIDs []string) (User, error) {
	if err := validName(name); err != nil {
		return User{}, err
	}
	if err := validPassword(password); err != nil {
		return User{}, err
	}
	roleIDs = normalizeIDs(roleIDs)
	if err := ensureRoles(ctx, s.pool, roleIDs); err != nil {
		return User{}, err
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users WHERE name_key = ?1)`, strings.ToLower(name)).Scan(&exists); err != nil {
		return User{}, dbFailure("create user", err)
	}
	if exists {
		return User{}, clientError(409, "a user with that name already exists", ErrConflict)
	}
	server, connected := s.jellyfin(ctx)
	hash := ""
	if !connected || contains(roleIDs, roleAdmin) {
		var err error
		hash, err = hashPassword(password)
		if err != nil {
			return User{}, err
		}
	}
	var jellyfinID *string
	if connected {
		createdID, err := provisionJellyfinUser(ctx, server, name, password, active, "a Jellyfin user with that name already exists")
		if err != nil {
			return User{}, err
		}
		jellyfinID = &createdID
		defer func() {
			if jellyfinID != nil {
				s.removeUnlinkedJellyfinUser(ctx, server, createdID)
			}
		}()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, dbFailure("create user", err)
	}
	defer tx.Rollback(ctx)
	if err := ensureRoles(ctx, tx, roleIDs); err != nil {
		return User{}, err
	}
	id := rand.Text()
	if _, err := tx.Exec(ctx, `INSERT INTO auth_users (id, name, name_key, password_hash, active, jellyfin_id) VALUES (?1, ?2, ?3, ?4, ?5, ?6)`,
		id, name, strings.ToLower(name), hash, active, jellyfinID); err != nil {
		if db.IsUnique(err) {
			return User{}, clientError(409, "a user with that name already exists", ErrConflict)
		}
		return User{}, dbFailure("create user", err)
	}
	if err := replaceUserRoles(ctx, tx, id, roleIDs); err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, dbFailure("create user", err)
	}
	jellyfinID = nil
	return s.userByID(ctx, s.pool, id)
}

// UserUpdate describes an account change; nil fields keep their current value.
type UserUpdate struct {
	Name   *string
	Active *bool
	Roles  *[]string
}

func (s *Service) updateUser(ctx context.Context, id string, update UserUpdate) (User, error) {
	current, err := s.userByID(ctx, s.pool, id)
	if err != nil {
		return User{}, err
	}
	name := current.Name
	if update.Name != nil {
		if err := validName(*update.Name); err != nil {
			return User{}, err
		}
		name = *update.Name
	}
	roleIDs, err := userRoleIDs(ctx, s.pool, id)
	if err != nil {
		return User{}, err
	}
	if update.Roles != nil {
		roleIDs = normalizeIDs(*update.Roles)
		if err := ensureRoles(ctx, s.pool, roleIDs); err != nil {
			return User{}, err
		}
	}
	active := current.Active
	if update.Active != nil {
		active = *update.Active
	}
	if update.Active != nil && *update.Active && current.JellyfinRemoved {
		return User{}, clientError(409, "this account was removed in Jellyfin and cannot be re-enabled", ErrConflict)
	}
	if err := guardLastAdmin(ctx, s.pool, id, active && contains(roleIDs, roleAdmin)); err != nil {
		return User{}, err
	}
	if strings.ToLower(name) != strings.ToLower(current.Name) {
		var clash bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users WHERE name_key = ?1 AND id <> ?2)`, strings.ToLower(name), id).Scan(&clash); err != nil {
			return User{}, dbFailure("update user", err)
		}
		if clash {
			return User{}, clientError(409, "a user with that name already exists", ErrConflict)
		}
	}
	server, connected := s.jellyfin(ctx)
	renamed, toggled := false, false
	if connected && current.JellyfinID != "" && !current.JellyfinRemoved {
		if name != current.Name {
			if err := server.renameUser(ctx, current.JellyfinID, name); err != nil {
				return User{}, jellyfinOpError(err, "a Jellyfin user with that name already exists")
			}
			renamed = true
		}
		if active != current.Active {
			if err := server.setUserDisabled(ctx, current.JellyfinID, !active); err != nil {
				if renamed {
					_ = server.renameUser(context.WithoutCancel(ctx), current.JellyfinID, current.Name)
				}
				return User{}, jellyfinOpError(err, "")
			}
			toggled = true
		}
	}
	revertJellyfin := func() {
		if toggled {
			_ = server.setUserDisabled(context.WithoutCancel(ctx), current.JellyfinID, !current.Active)
		}
		if renamed {
			_ = server.renameUser(context.WithoutCancel(ctx), current.JellyfinID, current.Name)
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		revertJellyfin()
		return User{}, dbFailure("update user", err)
	}
	defer tx.Rollback(ctx)
	if update.Roles != nil {
		if err := ensureRoles(ctx, tx, roleIDs); err != nil {
			revertJellyfin()
			return User{}, err
		}
	}
	if err := guardLastAdmin(ctx, tx, id, active && contains(roleIDs, roleAdmin)); err != nil {
		revertJellyfin()
		return User{}, err
	}
	// Linked non-admins never keep an offline fallback password hash.
	clearHash := current.JellyfinID != "" && !contains(roleIDs, roleAdmin)
	// An administrator's choice replaces any state the Jellyfin sync set.
	if _, err := tx.Exec(ctx, `UPDATE auth_users SET name = ?2, name_key = ?3, active = ?4, updated_at = ?5,
		jellyfin_disabled = jellyfin_disabled AND ?6,
		password_hash = CASE WHEN ?7 THEN '' ELSE password_hash END
		WHERE id = ?1`,
		id, name, strings.ToLower(name), active, time.Now(), update.Active == nil, clearHash); err != nil {
		revertJellyfin()
		if db.IsUnique(err) {
			return User{}, clientError(409, "a user with that name already exists", ErrConflict)
		}
		return User{}, dbFailure("update user", err)
	}
	if update.Roles != nil {
		if err := replaceUserRoles(ctx, tx, id, roleIDs); err != nil {
			revertJellyfin()
			return User{}, err
		}
	}
	if !active {
		if err := revokeUserCredentials(ctx, tx, id); err != nil {
			revertJellyfin()
			return User{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		revertJellyfin()
		return User{}, dbFailure("update user", err)
	}
	if !active {
		s.endJellyfinTokens()
	}
	return s.userByID(ctx, s.pool, id)
}

func (s *Service) deleteUser(ctx context.Context, id string) error {
	user, err := s.userByID(ctx, s.pool, id)
	if err != nil {
		return err
	}
	if err := guardLastAdmin(ctx, s.pool, id, false); err != nil {
		return err
	}
	if server, connected := s.jellyfin(ctx); connected && user.JellyfinID != "" && !user.JellyfinRemoved {
		if err := server.deleteUser(ctx, user.JellyfinID); err != nil {
			return jellyfinOpError(err, "Jellyfin refused to delete this user")
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbFailure("delete user", err)
	}
	defer tx.Rollback(ctx)
	if err := guardLastAdmin(ctx, tx, id, false); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM auth_users WHERE id = ?1`, id)
	if err != nil {
		return dbFailure("delete user", err)
	}
	if tag.RowsAffected() == 0 {
		return clientError(404, "user not found", ErrNotFound)
	}
	if err := tx.Commit(ctx); err != nil {
		return dbFailure("delete user", err)
	}
	s.endJellyfinTokens()
	return nil
}

// setUserPassword replaces the password (syncing to Jellyfin when connected) and revokes sessions and devices.
func (s *Service) setUserPassword(ctx context.Context, id, password string) error {
	return s.updateUserPassword(ctx, id, password, nil)
}

// updateUserPassword updates a password; when expectedJellyfinID is non-nil it rejects concurrent link changes.
func (s *Service) updateUserPassword(ctx context.Context, id, password string, expectedJellyfinID *string) error {
	if err := validPassword(password); err != nil {
		return err
	}
	user, err := s.userByID(ctx, s.pool, id)
	if err != nil {
		return err
	}
	if expectedJellyfinID != nil && user.JellyfinID != *expectedJellyfinID {
		return clientError(409, "your account's Jellyfin link changed; try again", ErrConflict)
	}
	server, connected := s.jellyfin(ctx)
	newJellyfinID := ""
	if connected {
		if user.JellyfinRemoved {
			return clientError(409, "this account was removed in Jellyfin", ErrConflict)
		}
		if user.JellyfinID != "" {
			if err := server.setUserPassword(ctx, user.JellyfinID, password); err != nil {
				return jellyfinOpError(err, "")
			}
		} else {
			createdID, err := provisionJellyfinUser(ctx, server, user.Name, password, user.Active, "a Jellyfin user with this name already exists; link the account first")
			if err != nil {
				return err
			}
			newJellyfinID = createdID
		}
	}
	linkedID := user.JellyfinID
	if newJellyfinID != "" {
		linkedID = newJellyfinID
	}
	hash := ""
	if contains(user.Roles, roleAdmin) || !connected || linkedID == "" {
		hash, err = hashPassword(password)
		if err != nil {
			if newJellyfinID != "" {
				s.removeUnlinkedJellyfinUser(ctx, server, newJellyfinID)
			}
			return err
		}
	}
	if err := s.savePasswordHash(ctx, id, hash, newJellyfinID, expectedJellyfinID); err != nil {
		if newJellyfinID != "" {
			s.removeUnlinkedJellyfinUser(ctx, server, newJellyfinID)
		}
		return err
	}
	return nil
}

// A sync may have adopted the new account before the local write failed.
func (s *Service) removeUnlinkedJellyfinUser(ctx context.Context, server jellyfin, id string) {
	ctx = context.WithoutCancel(ctx)
	var linked bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users WHERE jellyfin_id = ?1)`, id).Scan(&linked); err == nil && !linked {
		_ = server.deleteUser(ctx, id)
	}
}

func provisionJellyfinUser(ctx context.Context, server jellyfin, name, password string, active bool, conflictMsg string) (string, error) {
	created, err := server.createUser(ctx, name, password)
	if err != nil {
		return "", jellyfinOpError(err, conflictMsg)
	}
	created.ID = strings.TrimSpace(created.ID)
	if created.ID == "" {
		return "", clientError(502, "Jellyfin returned an invalid user ID", errors.New("empty Jellyfin user ID"))
	}
	if !active {
		if err := server.setUserDisabled(ctx, created.ID, true); err != nil {
			_ = server.deleteUser(context.WithoutCancel(ctx), created.ID)
			return "", jellyfinOpError(err, "")
		}
	}
	return created.ID, nil
}

func (s *Service) savePasswordHash(ctx context.Context, id, hash, newJellyfinID string, expectedJellyfinID *string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbFailure("set password", err)
	}
	defer tx.Rollback(ctx)
	var tag db.CommandTag
	switch {
	case newJellyfinID != "" && expectedJellyfinID != nil:
		tag, err = tx.Exec(ctx, `UPDATE auth_users SET password_hash = ?2, jellyfin_id = ?3, jellyfin_disabled = false, jellyfin_removed = false, updated_at = ?4
			WHERE id = ?1 AND coalesce(jellyfin_id, '') = ?5`, id, hash, newJellyfinID, time.Now(), *expectedJellyfinID)
	case newJellyfinID != "":
		tag, err = tx.Exec(ctx, `UPDATE auth_users SET password_hash = ?2, jellyfin_id = ?3, jellyfin_disabled = false, jellyfin_removed = false, updated_at = ?4 WHERE id = ?1`,
			id, hash, newJellyfinID, time.Now())
	case expectedJellyfinID != nil:
		tag, err = tx.Exec(ctx, `UPDATE auth_users SET password_hash = ?2, updated_at = ?3 WHERE id = ?1 AND coalesce(jellyfin_id, '') = ?4`,
			id, hash, time.Now(), *expectedJellyfinID)
	default:
		tag, err = tx.Exec(ctx, `UPDATE auth_users SET password_hash = ?2, updated_at = ?3 WHERE id = ?1`, id, hash, time.Now())
	}
	if err != nil {
		return dbFailure("set password", err)
	}
	if tag.RowsAffected() == 0 {
		if expectedJellyfinID != nil {
			var exists bool
			if qerr := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_users WHERE id = ?1)`, id).Scan(&exists); qerr == nil && exists {
				return clientError(409, "your account's Jellyfin link changed; try again", ErrConflict)
			}
		}
		return clientError(404, "user not found", ErrNotFound)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = ?1`, id); err != nil {
		return dbFailure("set password", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_tokens WHERE user_id = ?1 AND device`, id); err != nil {
		return dbFailure("set password", err)
	}
	if err := retireJellyfinToken(ctx, tx, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return dbFailure("set password", err)
	}
	s.endJellyfinTokens()
	return nil
}

func userRoleIDs(ctx context.Context, q querier, userID string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT role_id FROM auth_user_roles WHERE user_id = ?1 ORDER BY role_id`, userID)
	if err != nil {
		return nil, dbFailure("load user roles", err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, dbFailure("load user roles", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, dbFailure("load user roles", err)
	}
	return ids, nil
}

func ensureRoles(ctx context.Context, q querier, roleIDs []string) error {
	if len(roleIDs) == 0 {
		return nil
	}
	var found int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM auth_roles WHERE id IN (SELECT value FROM json_each(?1))`, textList(roleIDs)).Scan(&found); err != nil {
		return dbFailure("load roles", err)
	}
	if found != len(roleIDs) {
		return clientError(400, "unknown role", ErrInvalid)
	}
	return nil
}

func replaceUserRoles(ctx context.Context, tx db.Tx, userID string, roleIDs []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM auth_user_roles WHERE user_id = ?1`, userID); err != nil {
		return dbFailure("update user roles", err)
	}
	if len(roleIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_user_roles (user_id, role_id) SELECT ?1, value FROM json_each(?2)`, userID, textList(roleIDs)); err != nil {
		return dbFailure("update user roles", err)
	}
	return nil
}

// guardLastAdmin rejects changes that would leave no active administrator.
// Immediate write transactions serialize concurrent guards.
func guardLastAdmin(ctx context.Context, q querier, userID string, nextIsActiveAdmin bool) error {
	var targetIsActiveAdmin bool
	err := q.QueryRow(ctx, `SELECT u.active AND EXISTS (
		SELECT 1 FROM auth_user_roles ur WHERE ur.user_id = u.id AND ur.role_id = ?2)
		FROM auth_users u WHERE u.id = ?1`, userID, roleAdmin).Scan(&targetIsActiveAdmin)
	if errors.Is(err, db.ErrNoRows) {
		return clientError(404, "user not found", ErrNotFound)
	}
	if err != nil {
		return dbFailure("guard administrator", err)
	}
	if !targetIsActiveAdmin || nextIsActiveAdmin {
		return nil
	}
	var activeAdmins int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM auth_users u WHERE u.active AND EXISTS (
		SELECT 1 FROM auth_user_roles ur WHERE ur.user_id = u.id AND ur.role_id = ?1)`, roleAdmin).Scan(&activeAdmins); err != nil {
		return dbFailure("guard administrator", err)
	}
	if activeAdmins <= 1 {
		return clientError(409, "the last active administrator cannot be removed", ErrLastAdmin)
	}
	return nil
}

func revokeUserCredentials(ctx context.Context, tx db.Tx, userID string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = ?1`, userID); err != nil {
		return dbFailure("revoke sessions", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_tokens WHERE user_id = ?1`, userID); err != nil {
		return dbFailure("revoke tokens", err)
	}
	return retireJellyfinToken(ctx, tx, userID)
}

func insertSession(ctx context.Context, tx db.Tx, userID, clientIP, userAgent string) (string, time.Time, error) {
	secret, err := newSecret("")
	if err != nil {
		return "", time.Time{}, err
	}
	expires := time.Now().Add(sessionTTL)
	if _, err := tx.Exec(ctx, `INSERT INTO auth_sessions (id, user_id, token_hash, expires_at, client_ip, user_agent)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6)`, rand.Text(), userID, tokenHash(secret), expires,
		truncateRunes(clientIP, 45), truncateRunes(userAgent, maxUserAgentRunes)); err != nil {
		return "", time.Time{}, dbFailure("create session", err)
	}
	return secret, expires, nil
}

func (s *Service) createUserSession(ctx context.Context, userID, clientIP, userAgent string) (string, time.Time, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", time.Time{}, dbFailure("create session", err)
	}
	defer tx.Rollback(ctx)
	secret, expires, err := insertSession(ctx, tx, userID, clientIP, userAgent)
	if err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_users SET last_login_at = ?2 WHERE id = ?1`, userID, time.Now()); err != nil {
		return "", time.Time{}, dbFailure("create session", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", time.Time{}, dbFailure("create session", err)
	}
	return secret, expires, nil
}

func (s *Service) sessionPrincipal(ctx context.Context, secret string) (Principal, error) {
	var (
		principal Principal
		active    bool
		now       = time.Now()
	)
	err := s.pool.QueryRow(ctx, `SELECT s.id, u.id, u.name, u.active, `+userRolesSQL+`, `+userPermissionsSQL+`
		FROM auth_sessions s JOIN auth_users u ON u.id = s.user_id
		WHERE s.token_hash = ?1 AND s.expires_at > ?2`, tokenHash(secret), now).Scan(
		&principal.SessionID, &principal.UserID, &principal.Name, &active, (*textList)(&principal.Roles), (*textList)(&principal.Permissions))
	if errors.Is(err, db.ErrNoRows) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, dbFailure("load session", err)
	}
	if !active {
		return Principal{}, ErrUnauthenticated
	}
	principal.Roles = nonNil(principal.Roles)
	principal.Permissions = orderPermissions(nonNil(principal.Permissions))
	_, _ = s.pool.Exec(ctx, `UPDATE auth_sessions SET last_seen_at = ?2 WHERE id = ?1 AND last_seen_at < ?3`,
		principal.SessionID, now, now.Add(-5*time.Minute))
	return principal, nil
}

func (s *Service) deleteSession(ctx context.Context, id string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE id = ?1`, id); err != nil {
		return dbFailure("delete session", err)
	}
	return nil
}

func (s *Service) deleteSessionBySecret(ctx context.Context, secret string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE token_hash = ?1`, tokenHash(secret)); err != nil {
		return dbFailure("delete session", err)
	}
	return nil
}

func (s *Service) createToken(ctx context.Context, userID, name string, permissions []string, expiresAt *time.Time, device bool) (Token, string, error) {
	if err := validTokenName(name); err != nil {
		return Token{}, "", err
	}
	user, err := s.userByID(ctx, s.pool, userID)
	if err != nil {
		return Token{}, "", err
	}
	if permissions == nil {
		permissions = user.Permissions
	}
	normalized, err := normalizePermissions(permissions)
	if err != nil {
		return Token{}, "", err
	}
	if err := withinPermissions(normalized, user.Permissions); err != nil {
		return Token{}, "", err
	}
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return Token{}, "", clientError(400, "token expiry must be in the future", ErrInvalid)
	}
	secret, err := newSecret(tokenPrefix)
	if err != nil {
		return Token{}, "", err
	}
	id := rand.Text()
	if _, err := s.pool.Exec(ctx, `INSERT INTO auth_tokens (id, user_id, name, token_hash, permissions, expires_at, device)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`, id, userID, name, tokenHash(secret), textList(normalized), expiresAt, device); err != nil {
		return Token{}, "", dbFailure("create token", err)
	}
	token, err := s.tokenByID(ctx, s.pool, userID, id)
	if err != nil {
		return Token{}, "", err
	}
	return token, secret, nil
}

// withinPermissions rejects token scopes that exceed the owner's current grants.
func withinPermissions(requested, held []string) error {
	granted := make(map[string]bool, len(held))
	for _, permission := range held {
		granted[permission] = true
	}
	for _, permission := range requested {
		if !granted[permission] {
			return clientError(400, "a token cannot exceed your own permissions", ErrInvalid)
		}
	}
	return nil
}

func (s *Service) tokenByID(ctx context.Context, q querier, userID, id string) (Token, error) {
	var token Token
	err := q.QueryRow(ctx, `SELECT id, name, permissions, created_at, expires_at, last_used_at, device
		FROM auth_tokens WHERE id = ?1 AND user_id = ?2`, id, userID).Scan(
		&token.ID, &token.Name, (*textList)(&token.Permissions), &token.CreatedAt, &token.ExpiresAt, &token.LastUsedAt, &token.Device)
	if errors.Is(err, db.ErrNoRows) {
		return Token{}, clientError(404, "token not found", ErrNotFound)
	}
	if err != nil {
		return Token{}, dbFailure("load token", err)
	}
	token.Permissions = orderPermissions(nonNil(token.Permissions))
	return token, nil
}

func (s *Service) listTokens(ctx context.Context, userID string) ([]Token, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, permissions, created_at, expires_at, last_used_at, device
		FROM auth_tokens WHERE user_id = ?1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, dbFailure("list tokens", err)
	}
	defer rows.Close()
	tokens := []Token{}
	for rows.Next() {
		var token Token
		if err := rows.Scan(&token.ID, &token.Name, (*textList)(&token.Permissions), &token.CreatedAt, &token.ExpiresAt, &token.LastUsedAt, &token.Device); err != nil {
			return nil, dbFailure("list tokens", err)
		}
		token.Permissions = orderPermissions(nonNil(token.Permissions))
		tokens = append(tokens, token)
	}
	if err := rows.Err(); err != nil {
		return nil, dbFailure("list tokens", err)
	}
	return tokens, nil
}

func (s *Service) updateToken(ctx context.Context, userID, id string, name *string, permissions *[]string) (Token, error) {
	token, err := s.tokenByID(ctx, s.pool, userID, id)
	if err != nil {
		return Token{}, err
	}
	if name != nil {
		if err := validTokenName(*name); err != nil {
			return Token{}, err
		}
		token.Name = *name
	}
	if permissions != nil {
		user, err := s.userByID(ctx, s.pool, userID)
		if err != nil {
			return Token{}, err
		}
		normalized, err := normalizePermissions(*permissions)
		if err != nil {
			return Token{}, err
		}
		if err := withinPermissions(normalized, user.Permissions); err != nil {
			return Token{}, err
		}
		token.Permissions = normalized
	}
	if _, err := s.pool.Exec(ctx, `UPDATE auth_tokens SET name = ?3, permissions = ?4 WHERE id = ?1 AND user_id = ?2`,
		id, userID, token.Name, textList(token.Permissions)); err != nil {
		return Token{}, dbFailure("update token", err)
	}
	return s.tokenByID(ctx, s.pool, userID, id)
}

// deleteToken also ends the account's Jellyfin playback token when a device signs out, since a lost phone may still hold it; remaining phones get a new one.
func (s *Service) deleteToken(ctx context.Context, userID, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbFailure("delete token", err)
	}
	defer tx.Rollback(ctx)
	var device bool
	err = tx.QueryRow(ctx, `DELETE FROM auth_tokens WHERE id = ?1 AND user_id = ?2 RETURNING device`, id, userID).Scan(&device)
	if errors.Is(err, db.ErrNoRows) {
		return clientError(404, "token not found", ErrNotFound)
	} else if err != nil {
		return dbFailure("delete token", err)
	}
	if device {
		if err := retireJellyfinToken(ctx, tx, userID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return dbFailure("delete token", err)
	}
	s.endJellyfinTokens()
	return nil
}

func (s *Service) tokenPrincipal(ctx context.Context, secret string) (Principal, error) {
	var (
		principal      Principal
		scope          textList
		active, device bool
		now            = time.Now()
	)
	err := s.pool.QueryRow(ctx, `SELECT t.id, u.id, u.name, u.active, t.permissions, t.device, `+userRolesSQL+`, `+userPermissionsSQL+`
		FROM auth_tokens t JOIN auth_users u ON u.id = t.user_id
		WHERE t.token_hash = ?1 AND (t.expires_at IS NULL OR t.expires_at > ?2)`, tokenHash(secret), now).Scan(
		&principal.TokenID, &principal.UserID, &principal.Name, &active, &scope, &device, (*textList)(&principal.Roles), (*textList)(&principal.Permissions))
	if errors.Is(err, db.ErrNoRows) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, dbFailure("load token", err)
	}
	if !active {
		return Principal{}, ErrUnauthenticated
	}
	principal.Roles, principal.Device = nonNil(principal.Roles), device
	// Device tokens carry whatever the account currently holds; other tokens keep their scope.
	if !device {
		principal.Permissions = intersectPermissions(nonNil(principal.Permissions), scope)
	}
	principal.Permissions = orderPermissions(nonNil(principal.Permissions))
	_, _ = s.pool.Exec(ctx, `UPDATE auth_tokens SET last_used_at = ?2 WHERE id = ?1 AND (last_used_at IS NULL OR last_used_at < ?3)`,
		principal.TokenID, now, now.Add(-5*time.Minute))
	return principal, nil
}

func (s *Service) listRoles(ctx context.Context) ([]Role, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.name, r.builtin, `+rolePermissionsSQL+`
		FROM auth_roles r ORDER BY r.builtin DESC, unicode_lower(r.name)`)
	if err != nil {
		return nil, dbFailure("list roles", err)
	}
	defer rows.Close()
	roles := []Role{}
	for rows.Next() {
		var role Role
		if err := rows.Scan(&role.ID, &role.Name, &role.Builtin, (*textList)(&role.Permissions)); err != nil {
			return nil, dbFailure("list roles", err)
		}
		role.Permissions = orderPermissions(nonNil(role.Permissions))
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, dbFailure("list roles", err)
	}
	return roles, nil
}

func (s *Service) roleByID(ctx context.Context, q querier, id string) (Role, error) {
	var role Role
	err := q.QueryRow(ctx, `SELECT r.id, r.name, r.builtin, `+rolePermissionsSQL+`
		FROM auth_roles r WHERE r.id = ?1`, id).Scan(&role.ID, &role.Name, &role.Builtin, (*textList)(&role.Permissions))
	if errors.Is(err, db.ErrNoRows) {
		return Role{}, clientError(404, "role not found", ErrNotFound)
	}
	if err != nil {
		return Role{}, dbFailure("load role", err)
	}
	role.Permissions = orderPermissions(nonNil(role.Permissions))
	return role, nil
}

func (s *Service) createRole(ctx context.Context, name string, permissions []string) (Role, error) {
	if err := validRoleName(name); err != nil {
		return Role{}, err
	}
	normalized, err := normalizePermissions(permissions)
	if err != nil {
		return Role{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Role{}, dbFailure("create role", err)
	}
	defer tx.Rollback(ctx)
	id := rand.Text()
	if _, err := tx.Exec(ctx, `INSERT INTO auth_roles (id, name, name_key, builtin) VALUES (?1, ?2, ?3, false)`,
		id, name, strings.ToLower(name)); err != nil {
		if db.IsUnique(err) {
			return Role{}, clientError(409, "a role with that name already exists", ErrConflict)
		}
		return Role{}, dbFailure("create role", err)
	}
	for _, permission := range normalized {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_role_permissions (role_id, permission) VALUES (?1, ?2)`, id, permission); err != nil {
			return Role{}, dbFailure("create role", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Role{}, dbFailure("create role", err)
	}
	return s.roleByID(ctx, s.pool, id)
}

func (s *Service) updateRole(ctx context.Context, id string, name *string, permissions *[]string) (Role, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Role{}, dbFailure("update role", err)
	}
	defer tx.Rollback(ctx)
	role, err := s.roleByID(ctx, tx, id)
	if err != nil {
		return Role{}, err
	}
	if role.Builtin {
		return Role{}, &apiError{status: 403, message: "built-in roles cannot be changed", cause: ErrForbidden, code: "builtin_role"}
	}
	nextName := role.Name
	if name != nil {
		if err := validRoleName(*name); err != nil {
			return Role{}, err
		}
		nextName = *name
	}
	nextPermissions := role.Permissions
	if permissions != nil {
		if nextPermissions, err = normalizePermissions(*permissions); err != nil {
			return Role{}, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_roles SET name = ?2, name_key = ?3, updated_at = ?4 WHERE id = ?1`,
		id, nextName, strings.ToLower(nextName), time.Now()); err != nil {
		if db.IsUnique(err) {
			return Role{}, clientError(409, "a role with that name already exists", ErrConflict)
		}
		return Role{}, dbFailure("update role", err)
	}
	if permissions != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM auth_role_permissions WHERE role_id = ?1`, id); err != nil {
			return Role{}, dbFailure("update role", err)
		}
		for _, permission := range nextPermissions {
			if _, err := tx.Exec(ctx, `INSERT INTO auth_role_permissions (role_id, permission) VALUES (?1, ?2)`, id, permission); err != nil {
				return Role{}, dbFailure("update role", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Role{}, dbFailure("update role", err)
	}
	return s.roleByID(ctx, s.pool, id)
}

func (s *Service) deleteRole(ctx context.Context, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbFailure("delete role", err)
	}
	defer tx.Rollback(ctx)
	role, err := s.roleByID(ctx, tx, id)
	if err != nil {
		return err
	}
	if role.Builtin {
		return &apiError{status: 403, message: "built-in roles cannot be deleted", cause: ErrForbidden, code: "builtin_role"}
	}
	var assigned bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_user_roles WHERE role_id = ?1)`, id).Scan(&assigned); err != nil {
		return dbFailure("delete role", err)
	}
	if assigned {
		return clientError(409, "the role is assigned to users", ErrConflict)
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_jellyfin WHERE default_role = ?1)`, id).Scan(&assigned); err != nil {
		return dbFailure("delete role", err)
	}
	if assigned {
		return clientError(409, "the role is the default for Jellyfin users", ErrConflict)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_roles WHERE id = ?1`, id); err != nil {
		return dbFailure("delete role", err)
	}
	return tx.Commit(ctx)
}

func insertAudit(ctx context.Context, q querier, actorID, actorName, action, target, outcome string) error {
	_, err := q.Exec(ctx, `INSERT INTO auth_audit (actor_id, actor_name, action, target, outcome) VALUES (?1, ?2, ?3, ?4, ?5)`,
		truncateRunes(actorID, 64), truncateRunes(actorName, 64), truncateRunes(action, 64), truncateRunes(target, 128), truncateRunes(outcome, 32))
	return err
}

// recordAudit writes an audit row even when the request context is already canceled.
func (s *Service) recordAudit(ctx context.Context, actorID, actorName, action, target, outcome string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	if err := insertAudit(ctx, s.pool, actorID, actorName, action, target, outcome); err != nil {
		logger.Warn("auth: audit write failed", "error", err)
	}
}

func (s *Service) listAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit < 1 || limit > maxAuditLimit {
		limit = defaultAuditLimit
	}
	rows, err := s.pool.Query(ctx, `SELECT at, actor_id, actor_name, action, target, outcome
		FROM auth_audit ORDER BY id DESC LIMIT ?1`, limit)
	if err != nil {
		return nil, dbFailure("list audit", err)
	}
	defer rows.Close()
	entries := []AuditEntry{}
	for rows.Next() {
		var entry AuditEntry
		if err := rows.Scan(&entry.At, &entry.ActorID, &entry.ActorName, &entry.Action, &entry.Target, &entry.Outcome); err != nil {
			return nil, dbFailure("list audit", err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, dbFailure("list audit", err)
	}
	return entries, nil
}

// Cleanup drops expired sessions and long-expired tokens.
func (s *Service) Cleanup(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	now := time.Now()
	if _, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE expires_at < ?1`, now); err != nil && ctx.Err() == nil {
		logger.Warn("auth: session cleanup failed", "error", dbFailure("cleanup sessions", err))
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM auth_tokens WHERE expires_at IS NOT NULL AND expires_at < ?1`, now.AddDate(0, 0, -30)); err != nil && ctx.Err() == nil {
		logger.Warn("auth: token cleanup failed", "error", dbFailure("cleanup tokens", err))
	}
	s.limiter.purge()
}

func normalizeIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	normalized := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		normalized = append(normalized, id)
	}
	return normalized
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func validName(name string) error {
	if name != strings.TrimSpace(name) || utf8.RuneCountInString(name) < nameMinRunes || utf8.RuneCountInString(name) > nameMaxRunes {
		return clientError(400, "names must be 1 to 64 characters without leading or trailing spaces", ErrInvalid)
	}
	for _, r := range name {
		if !(unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '_' || r == ' ' || r == '-' || r == '\'' || r == '.' || r == '@' || r == '+') {
			return clientError(400, "names can only contain letters, numbers, spaces, and - ' . _ @ +", ErrInvalid)
		}
	}
	return nil
}

func validRoleName(name string) error {
	if name != strings.TrimSpace(name) || utf8.RuneCountInString(name) < roleNameMinRunes || utf8.RuneCountInString(name) > nameMaxRunes {
		return clientError(400, "role names must be 2 to 64 characters", ErrInvalid)
	}
	for _, character := range name {
		if unicode.IsControl(character) {
			return clientError(400, "role names cannot contain control characters", ErrInvalid)
		}
	}
	return nil
}

func validTokenName(name string) error {
	if name != strings.TrimSpace(name) || name == "" || utf8.RuneCountInString(name) > nameMaxRunes {
		return clientError(400, "token names must be 1 to 64 characters", ErrInvalid)
	}
	return nil
}
