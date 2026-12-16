package cloud

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"time"
)

const Interval = 5 * time.Minute

type batch struct {
	Report
	ID     string `json:"id"`
	Cursor int64  `json:"-"`
}

func (r Report) allowed(cfg Settings) Report {
	if !cfg.Diagnostics {
		r.Errors = nil
	}
	if !cfg.Analytics {
		r.Platform = nil
	}
	return r
}

// Only fixed categories leave the server. An event message can contain a title, path or URL.
func classify(kind, message string) string {
	message = strings.ToLower(message)
	for _, rule := range []struct{ fragment, code string }{
		{"no space left", "disk_full"}, {"disk full", "disk_full"},
		{"permission denied", "permission_denied"}, {"connection refused", "connection_refused"},
		{"timeout", "timeout"}, {"timed out", "timeout"}, {"deadline exceeded", "timeout"},
		{"authentication failed", "auth_failed"}, {"unauthorized", "auth_failed"},
		{"rate limit", "rate_limited"}, {"too many requests", "rate_limited"},
		{"corrupt archive", "archive_damaged"}, {"checksum", "archive_damaged"},
		{"repair failed", "repair_failed"}, {"not enough recovery", "repair_failed"},
		{"missing article", "no_articles"}, {"article not found", "no_articles"},
	} {
		if strings.Contains(message, rule.fragment) {
			return rule.code
		}
	}
	switch kind {
	case "import_error":
		return "import_failed"
	case "notification_failed":
		return "webhook_failed"
	case "download_failed":
		return "download_failed"
	default:
		return "provider_failure"
	}
}

func (s *Service) collect(ctx context.Context, st *state) (*batch, error) {
	out := &batch{Report: Report{Version: s.version}, Cursor: st.Cursor, ID: secret(16)}
	if st.Diagnostics {
		rows, err := s.pool.Query(ctx, `SELECT id, kind, message FROM operations_events
			WHERE id > ? AND kind IN ('download_failed','import_error','provider_failure','notification_failed')
			ORDER BY id LIMIT 500`, st.Cursor)
		if err != nil {
			return nil, errStore
		}
		defer rows.Close()
		for rows.Next() {
			var kind, message string
			if err := rows.Scan(&out.Cursor, &kind, &message); err != nil {
				return nil, errStore
			}
			code := classify(kind, message)
			if i := slices.IndexFunc(out.Errors, func(f Failure) bool { return f.Code == code }); i >= 0 {
				out.Errors[i].Count++
			} else {
				out.Errors = append(out.Errors, Failure{Code: code, Count: 1})
			}
		}
		if rows.Err() != nil {
			return nil, errStore
		}
	}
	if len(out.Errors) == 0 && (!st.Analytics || st.LastReportAt != nil && time.Since(*st.LastReportAt) < 24*time.Hour) {
		return nil, nil
	}
	if st.Analytics {
		p := &Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='completed'), count(*) FILTER (WHERE status='failed')
			FROM downloads`).Scan(&p.Completed, &p.Failed); err != nil {
			return nil, errStore
		}
		out.Platform = p
	}
	return out, nil
}

func (s *Service) prepare(ctx context.Context) (*state, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.syncSettings(ctx); err != nil {
		return nil, err
	}
	st := *s.current.Load()
	if !st.Enabled || !st.Diagnostics && !st.Analytics {
		return nil, nil
	}
	if st.Queued == nil {
		out, err := s.collect(ctx, &st)
		if err != nil {
			return nil, err
		}
		if out != nil {
			// Persist the exact body and event boundary before sending, so retries use the same id.
			st.Queued, st.Cursor = out, out.Cursor
			if err := s.save(ctx, st, false); err != nil {
				return nil, err
			}
		}
	}
	return s.current.Load(), nil
}

func (s *Service) Sync(ctx context.Context) error {
	if !s.sending.TryLock() {
		return nil
	}
	defer s.sending.Unlock()
	st, err := s.prepare(ctx)
	if err != nil || st == nil {
		return err
	}
	if st.Queued != nil {
		if err := s.request(ctx, st, "POST", "report", st.Queued, nil); err != nil {
			return s.checkRevoked(ctx, st, err)
		}
		next := *st
		now := time.Now().UTC()
		next.Report, next.LastReportAt, next.Queued = &st.Queued.Report, &now, nil
		if len(next.Report.Errors) != 0 {
			next.Diagnoses = nil
		}
		s.mu.Lock()
		if s.current.Load() != st {
			s.mu.Unlock()
			return nil
		}
		err = s.save(ctx, next, false)
		st = s.current.Load()
		s.mu.Unlock()
		if err != nil {
			return err
		}
	}
	if st.AI && st.AIAvailable && st.Diagnostics && st.Report != nil {
		for _, failure := range st.Report.Errors {
			if slices.ContainsFunc(st.Diagnoses, func(d Diagnosis) bool { return d.Code == failure.Code }) {
				continue
			}
			d := Diagnosis{Code: failure.Code}
			var reply struct {
				Advice string `json:"advice"`
			}
			if err := s.request(ctx, st, "POST", "diagnosis", map[string]string{"code": failure.Code}, &reply); err != nil {
				return s.checkRevoked(ctx, st, err)
			}
			d.Advice = strings.TrimSpace(reply.Advice)
			if d.Advice == "" || len(d.Advice) > 4096 {
				return ErrUnavailable
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.current.Load() == st {
				next := *st
				next.Diagnoses = append(slices.Clone(st.Diagnoses), d)
				return s.save(ctx, next, false)
			}
			break
		}
	}
	return nil
}

func (s *Service) checkRevoked(ctx context.Context, st *state, err error) error {
	if errors.Is(err, errRevoked) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.current.Load().Token == st.Token {
			if dbErr := s.save(ctx, state{Status: Status{Decided: true}, Removals: st.Removals}, true); dbErr != nil {
				return dbErr
			}
		}
	}
	return err
}
