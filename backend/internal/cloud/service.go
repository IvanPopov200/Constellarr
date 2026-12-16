package cloud

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

var (
	ErrInvalid     = errors.New("Cloud requires a configured HTTPS endpoint and agreement to the current policy")
	ErrUnavailable = errors.New("Constellarr Cloud is unavailable. Check your connection or try again later")
	errRateLimit   = errors.New("Cloud request limit reached. Try again later")
	errRevoked     = errors.New("Cloud access was revoked. Review your Cloud settings")
	errStore       = errors.New("Cloud settings could not be saved or loaded")
)

type state struct {
	Status
	Token    string
	Cursor   int64
	Queued   *batch
	LastSync time.Time
	Version  string
	Removals map[string]string
}

type Service struct {
	pool              *db.Pool
	endpoint, version string
	current           atomic.Pointer[state]
	mu                sync.Mutex
	sending           sync.Mutex
}

func endpoint() string {
	raw := strings.TrimSpace(os.Getenv("CONSTELLARR_CLOUD_URL"))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("OMDB_PROXY_URL"))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return ""
	}
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/")
}

func New(ctx context.Context, pool *db.Pool, version string) (*Service, error) {
	var raw []byte
	var st state
	if err := pool.QueryRow(ctx, "SELECT data FROM cloud_settings WHERE id").Scan(&raw); err != nil || json.Unmarshal(raw, &st) != nil {
		return nil, errStore
	}
	if ok, _ := regexp.MatchString(`^[a-zA-Z0-9._+-]{1,64}$`, version); !ok {
		version = "dev"
	}
	s := &Service{pool: pool, endpoint: endpoint(), version: version}
	// Only the explicitly configured endpoint can receive a credential, including for deletion.
	changed := st.Token != "" && (st.Endpoint != s.endpoint || st.Enabled && st.Policy != Policy)
	if changed || st.Removals[s.endpoint] != "" {
		removals := st.Removals
		if removals == nil {
			removals = make(map[string]string)
		}
		if st.Token != "" {
			removals[st.Endpoint] = st.Token
		}
		st = state{Token: removals[s.endpoint], Removals: removals}
		delete(removals, s.endpoint)
		st.Endpoint, st.PendingRemoval = s.endpoint, st.Token != ""
		st.Decided = st.PendingRemoval
		if err := s.save(ctx, st, true); err != nil {
			return nil, err
		}
	}
	s.current.Store(&st)
	return s, nil
}

func (s *Service) Status() Status {
	st := s.current.Load()
	status := st.Status
	for host := range st.Removals {
		status.PreviousEndpoints = append(status.PreviousEndpoints, host)
	}
	status.Endpoint = s.endpoint
	status.Available = s.endpoint != ""
	return status
}

func (s *Service) save(ctx context.Context, st state, clearViewers bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errStore
	}
	defer tx.Rollback(ctx)
	if clearViewers {
		if _, err := tx.Exec(ctx, "DELETE FROM cloud_personalization"); err != nil {
			return errStore
		}
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return errStore
	}
	if _, err = tx.Exec(ctx, "UPDATE cloud_settings SET data=? WHERE id", string(raw)); err != nil || tx.Commit(ctx) != nil {
		return errStore
	}
	s.current.Store(&st)
	return nil
}

func secret(size int) string {
	buf := make([]byte, size)
	rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (s *Service) Configure(ctx context.Context, cfg Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.current.Load()
	if cfg.Enabled && (s.endpoint == "" || cfg.Policy != Policy || prev.PendingRemoval) {
		return ErrInvalid
	}
	st := state{Status: Status{Decided: true, Endpoint: s.endpoint}, Token: prev.Token, Removals: prev.Removals}
	if cfg.Enabled {
		st.Settings, st.PendingSync = cfg, true
		st.AcceptedAt = prev.AcceptedAt
		if prev.Settings != cfg || st.AcceptedAt == nil {
			now := time.Now().UTC()
			st.AcceptedAt = &now
		}
		if prev.Report != nil {
			report := prev.Report.allowed(cfg)
			if report.Platform != nil || len(report.Errors) > 0 {
				st.LastReportAt, st.Report = prev.LastReportAt, &report
			}
		}
		if prev.Queued != nil {
			queued := *prev.Queued
			queued.Report = queued.Report.allowed(cfg)
			if queued.Platform != nil || len(queued.Errors) > 0 {
				st.Queued = &queued
			}
		}
		if st.Token == "" {
			st.Token = secret(32)
		}
		if cfg.Diagnostics {
			if prev.Diagnostics {
				st.Cursor = prev.Cursor
				if cfg.AI {
					st.Diagnoses = prev.Diagnoses
				}
			} else if err := s.pool.QueryRow(ctx, "SELECT coalesce(max(id),0) FROM operations_events").Scan(&st.Cursor); err != nil {
				return errStore
			}
		}
	} else {
		st.PendingRemoval = st.Token != ""
	}
	// Withdrawal takes effect locally even when the hosted service is offline.
	if err := s.save(ctx, st, !st.AI); err != nil {
		return err
	}
	if err := s.syncSettings(ctx); !errors.Is(err, ErrUnavailable) && !errors.Is(err, errRateLimit) {
		return err
	}
	return nil
}

func (s *Service) syncSettings(ctx context.Context) error {
	current := s.current.Load()
	st := *current
	refresh := st.Enabled && (st.Version != s.version || st.AI && time.Since(st.LastSync) >= 24*time.Hour)
	if !st.PendingSync && !st.PendingRemoval && !refresh {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if st.PendingRemoval {
		if err := s.request(ctx, current, "DELETE", "installation", nil, nil); err != nil && !errors.Is(err, errRevoked) {
			return err
		}
		st.Token, st.PendingRemoval = "", false
	} else {
		body := map[string]any{"policy": Policy, "version": s.version, "diagnostics": st.Diagnostics, "analytics": st.Analytics, "ai": st.AI}
		var reply struct {
			AIAvailable bool `json:"aiAvailable"`
		}
		if err := s.request(ctx, current, "PUT", "installation", body, &reply); err != nil {
			if errors.Is(err, errRevoked) {
				return s.save(ctx, state{Status: Status{Decided: true}, Removals: st.Removals}, true)
			}
			return err
		}
		st.AIAvailable, st.PendingSync = reply.AIAvailable, false
		st.Version, st.LastSync = s.version, time.Now().UTC()
	}
	return s.save(ctx, st, false)
}

var client = &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (s *Service) request(ctx context.Context, st *state, method, path string, input, output any) error {
	var body bytes.Buffer
	if input != nil {
		if err := json.NewEncoder(&body).Encode(input); err != nil {
			return ErrInvalid
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint+"/v1/"+path, &body)
	if err != nil || s.endpoint == "" || st.Token == "" || st != s.current.Load() || st.Endpoint != s.endpoint {
		return ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+st.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errRevoked
	case resp.StatusCode == http.StatusTooManyRequests:
		return errRateLimit
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return ErrUnavailable
	}
	if output != nil && json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(output) != nil {
		return ErrUnavailable
	}
	return nil
}
