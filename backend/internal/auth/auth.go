package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	sessionCookie     = "constellarr_session"
	sessionTTL        = 30 * 24 * time.Hour
	tokenPrefix       = "ctlr_"
	auditTimeout      = 3 * time.Second
	CleanupInterval   = time.Hour
	defaultAuditLimit = 50
	maxAuditLimit     = 200
	nameMinRunes      = 1
	roleNameMinRunes  = 2
	nameMaxRunes      = 64
	maxUserAgentRunes = 256
)

var logger = applog.New("auth")

type Service struct {
	pool          *db.Pool
	limiter       *loginLimiter
	secureCookies bool
	dummyHash     string

	jellyfinServer  JellyfinServer
	jellyfinSaver   JellyfinSaver
	syncMu          sync.Mutex
	playbackLocks   sync.Map
	playbackLimiter *loginLimiter
	revokeWake      chan struct{}

	pairMu   sync.Mutex
	pairings map[string]pairing

	backgroundMu     sync.Mutex
	backgroundCancel context.CancelFunc
	backgroundDone   chan struct{}

	warnMu         sync.Mutex
	warnUntil      time.Time
	warnSuppressed int
}

type Option func(*Service)

// WithSecureCookies marks session cookies Secure when a trusted proxy terminates TLS.
func WithSecureCookies(secure bool) Option {
	return func(s *Service) { s.secureCookies = secure }
}

// New verifies the migrated auth schema, seeds built-in roles, and prepares the limiter.
func New(ctx context.Context, pool *db.Pool, options ...Option) (*Service, error) {
	if pool == nil {
		return nil, errors.New("auth: a database pool is required")
	}
	service := &Service{pool: pool, limiter: newLoginLimiter(), playbackLimiter: newLoginLimiter(), revokeWake: make(chan struct{}, 1), pairings: map[string]pairing{}, secureCookies: envFlag("AUTH_SECURE_COOKIES")}
	for _, option := range options {
		option(service)
	}
	if err := service.verifySchema(ctx); err != nil {
		return nil, err
	}
	if err := seedBuiltinRoles(ctx, pool); err != nil {
		return nil, err
	}
	// Unknown accounts are verified against a dummy hash so login timing stays uniform.
	hash, err := hashPassword("constellarr-timing-equalizer")
	if err != nil {
		return nil, err
	}
	service.dummyHash = hash
	return service, nil
}

func envFlag(name string) bool {
	value := strings.TrimSpace(os.Getenv(name))
	return strings.EqualFold(value, "true") || value == "1"
}

type Principal struct {
	UserID      string
	Name        string
	Roles       []string
	Permissions []string
	SessionID   string
	TokenID     string
	Device      bool
}

func (p Principal) Can(permission string) bool {
	for _, held := range p.Permissions {
		if held == permission {
			return true
		}
	}
	return false
}

func (p Principal) IsAdmin() bool {
	return contains(p.Roles, roleAdmin)
}

func (p Principal) sessionCredential() bool {
	return p.SessionID != "" && p.TokenID == ""
}

type principalKey struct{}

func FromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	return principal, ok
}

func UserID(ctx context.Context) (string, bool) {
	principal, ok := FromContext(ctx)
	if !ok || principal.UserID == "" {
		return "", false
	}
	return principal.UserID, true
}

func Can(ctx context.Context, permission string) bool {
	principal, ok := FromContext(ctx)
	return ok && principal.Can(permission)
}

// warnCredentialCheck logs at most once a minute, whatever the cause, so polling clients cannot flood the log during an outage.
func (s *Service) warnCredentialCheck(err error) {
	s.warnMu.Lock()
	defer s.warnMu.Unlock()
	if time.Now().Before(s.warnUntil) {
		s.warnSuppressed++
		return
	}
	logger.Warn("auth: credential check failed", "error", err, "suppressed_since_last", s.warnSuppressed)
	s.warnUntil, s.warnSuppressed = time.Now().Add(time.Minute), 0
}

func withPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, principal)
}

// Middleware authenticates API and metrics requests and enforces the route map.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !protectedPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		principal, err := Principal{}, ErrUnauthenticated
		if credentialsPresent(r) {
			principal, err = s.authenticate(r.Context(), r)
		}
		if publicRoute(r.Method, r.URL.Path) {
			if err == nil {
				r = r.WithContext(withPrincipal(r.Context(), principal))
			}
			next.ServeHTTP(w, r)
			return
		}
		if errors.Is(err, ErrUnauthenticated) {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		// Clients sign out on 401, so a lookup that could not run must not look like a rejected credential.
		if err != nil {
			s.warnCredentialCheck(err)
			w.Header().Set("Retry-After", "5")
			writeError(w, http.StatusServiceUnavailable, "the server could not check your sign-in; try again shortly")
			return
		}
		match, pathKnown, methodKnown := routePermission(r.Method, r.URL.Path)
		if !pathKnown {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if !methodKnown {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if match.sessionOnly && !principal.sessionCredential() {
			forbid(w, "session_required", "sign in to use this endpoint", "")
			return
		}
		if match.adminOnly && !principal.IsAdmin() {
			forbid(w, "admin_required", "only administrators can use this endpoint", "")
			return
		}
		for _, needed := range []string{match.permission, match.requires} {
			if needed != "" && !principal.Can(needed) {
				forbid(w, "permission_denied", "permission denied", needed)
				return
			}
		}
		ctx := withPrincipal(r.Context(), principal)
		if match.selfAudited || !mutating(r.Method) {
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r.WithContext(ctx))
		if recorder.status != 0 {
			s.recordAudit(ctx, principal.UserID, principal.Name, r.Method, match.pattern, strconv.Itoa(recorder.status))
		}
	})
}

// Require enforces a permission for handlers outside the central route map.
func (s *Service) Require(permission string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := FromContext(r.Context())
			if !ok {
				writeError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			if permission != "" && !principal.Can(permission) {
				forbid(w, "permission_denied", "permission denied", permission)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Audit records an event for the request actor; other services call it after mutations.
func (s *Service) Audit(ctx context.Context, action, target, outcome string) {
	principal, _ := FromContext(ctx)
	s.recordAudit(ctx, principal.UserID, principal.Name, action, target, outcome)
}

func (s *Service) Start(ctx context.Context) {
	s.backgroundMu.Lock()
	defer s.backgroundMu.Unlock()
	if s.backgroundCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.backgroundCancel = cancel
	s.backgroundDone = done
	// Tokens queued before a restart or restore are tried even when Jellyfin is no longer connected.
	s.endJellyfinTokens()
	go func() {
		defer close(done)
		cleanup := time.NewTicker(CleanupInterval)
		defer cleanup.Stop()
		jellyfinSync := time.NewTicker(JellyfinSyncInterval)
		defer jellyfinSync.Stop()
		syncUsers := func() { _ = operations.TrackJob("jellyfin-users", func() error { return s.SyncJellyfin(ctx) }) }
		syncUsers()
		for {
			select {
			case <-ctx.Done():
				return
			case <-cleanup.C:
				_ = operations.TrackJob("sessions", func() error { s.Cleanup(ctx); return nil })
			case <-jellyfinSync.C:
				syncUsers()
			case <-s.revokeWake:
				s.revokeJellyfinTokens(ctx)
			}
		}
	}()
}

// Close is safe to call without Start.
func (s *Service) Close() {
	s.backgroundMu.Lock()
	cancel, done := s.backgroundCancel, s.backgroundDone
	s.backgroundCancel, s.backgroundDone = nil, nil
	s.backgroundMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

func protectedPath(path string) bool {
	return path == "/metrics" || strings.HasPrefix(path, "/metrics/") ||
		path == "/api" || strings.HasPrefix(path, "/api/")
}

// publicRoute lists the only routes reachable without a session or token.
func publicRoute(method, path string) bool {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet:
		return path == "/api/v1/auth/status"
	case http.MethodPost:
		switch path {
		case "/api/v1/auth/setup", "/api/v1/auth/setup/jellyfin", "/api/v1/auth/login", "/api/v1/auth/jellyfin", "/api/v1/auth/logout", "/api/v1/auth/devices", "/api/v1/auth/devices/pair":
			return true
		}
	}
	return false
}

func credentialsPresent(r *http.Request) bool {
	if r.Header.Get("Authorization") != "" {
		return true
	}
	cookie, err := r.Cookie(sessionCookie)
	return err == nil && cookie.Value != ""
}

// authenticate returns ErrUnauthenticated for rejected credentials and another error when the lookup itself failed.
func (s *Service) authenticate(ctx context.Context, r *http.Request) (Principal, error) {
	if header := r.Header.Get("Authorization"); header != "" {
		secret, ok := bearerToken(header)
		if !ok {
			return Principal{}, ErrUnauthenticated
		}
		return s.tokenPrincipal(ctx, secret)
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return Principal{}, ErrUnauthenticated
	}
	return s.sessionPrincipal(ctx, cookie.Value)
}

// Authenticate re-checks the request's session or token and returns its current permissions.
func (s *Service) Authenticate(r *http.Request) (Principal, error) {
	return s.authenticate(r.Context(), r)
}

func bearerToken(header string) (string, bool) {
	scheme, value, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 512 {
		return "", false
	}
	return value, true
}

func mutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// statusRecorder captures the response status and keeps streaming interfaces usable.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (recorder *statusRecorder) WriteHeader(status int) {
	if recorder.status == 0 {
		recorder.status = status
	}
	recorder.ResponseWriter.WriteHeader(status)
}

func (recorder *statusRecorder) Write(data []byte) (int, error) {
	if recorder.status == 0 {
		recorder.status = http.StatusOK
	}
	return recorder.ResponseWriter.Write(data)
}

func (recorder *statusRecorder) Flush() {
	if flusher, ok := recorder.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// ReadFrom keeps sendfile-style copies available for file downloads.
func (recorder *statusRecorder) ReadFrom(source io.Reader) (int64, error) {
	if recorder.status == 0 {
		recorder.status = http.StatusOK
	}
	if reader, ok := recorder.ResponseWriter.(io.ReaderFrom); ok {
		return reader.ReadFrom(source)
	}
	return io.Copy(recorder.ResponseWriter, source)
}

func (recorder *statusRecorder) Unwrap() http.ResponseWriter {
	return recorder.ResponseWriter
}

func (s *Service) setSessionCookie(w http.ResponseWriter, r *http.Request, secret string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    secret,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secure(r),
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
	})
}

func (s *Service) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secure(r),
		MaxAge:   -1,
	})
}

// direct TLS or explicit configuration only; forwarded headers are never trusted.
func (s *Service) secure(r *http.Request) bool {
	return s.secureCookies || r.TLS != nil
}
