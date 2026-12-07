// Package migration runs the guided import of an existing media stack into Constellarr.
package migration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/subtitles"
	"github.com/IvanPopov200/Constellarr/backend/internal/torrents"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

var (
	ErrInvalid  = errors.New("invalid migration request")
	ErrNotFound = errors.New("the migration plan was not found")
	ErrExpired  = errors.New("the migration plan expired; run a new preview")
	ErrConflict = errors.New("the migration plan is being applied")
	ErrUnready  = errors.New("library services are not available")

	// sentinels keep their HTTP status through sanitizing and are trimmed from client text.
	sentinels = []error{
		ErrInvalid, ErrNotFound, ErrExpired, ErrConflict, ErrUnready,
		downloads.ErrInvalid, downloads.ErrNotFound, downloads.ErrConflict, downloads.ErrNotConfigured,
		movies.ErrInvalid, movies.ErrNotFound, movies.ErrConflict,
		tv.ErrInvalid, tv.ErrNotFound, tv.ErrConflict,
		music.ErrInvalid, music.ErrNotFound, music.ErrConflict,
		subtitles.ErrInvalid, subtitles.ErrNotFound, subtitles.ErrConflict,
		torrents.ErrInvalid, torrents.ErrNotFound, torrents.ErrConflict,
		library.ErrSource, library.ErrUnsafe,
		jellyfin.ErrCleartext,
	}
)

var packagePrefix = regexp.MustCompile(`^(migration|movies|tv|music|metadata|library|subtitles|torrents|downloads): `)

const (
	defaultPlanTTL = 30 * time.Minute
	// Starting items stops after this, leaving a MusicBrainz lookup's 30 s retry budget inside the 60 s write timeout.
	defaultApplyBudget = 25 * time.Second
	defaultApplyBatch  = 25
	defaultRetries     = 2
	defaultRetryDelay  = 300 * time.Millisecond
	defaultCallTimeout = 20 * time.Second
	// Catalog listings can be large; every upstream response stays within a finite bound.
	defaultResponseBytes = 32 << 20
	maxConnections       = 12
	maxReasonRunes       = 300
)

// Options wires the shared services the migration imports into. Only the pool is required.
type Options struct {
	Movies           *movies.Service
	TV               *tv.Service
	Music            *music.Service
	Subtitles        *subtitles.Service
	Torrents         *torrents.Service
	Downloads        *downloads.Manager
	PlanTTL          time.Duration
	ApplyBudget      time.Duration
	ApplyBatch       int
	HTTPClient       *http.Client
	Retries          int
	RetryDelay       time.Duration
	CallTimeout      time.Duration
	MaxResponseBytes int64
	Now              func() time.Time
}

type Service struct {
	pool      *db.Pool
	movies    *movies.Service
	tv        *tv.Service
	music     *music.Service
	subtitles *subtitles.Service
	torrents  *torrents.Service
	downloads *downloads.Manager

	client       *http.Client
	http         *http.Client
	jellyfinHTTP *http.Client
	retries      int
	retryDelay  time.Duration
	callTimeout time.Duration
	maxResponse int64
	ttl         time.Duration
	budget      time.Duration
	batch       int
	now         func() time.Time

	secrets secretStore
	applies [64]sync.Mutex

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func New(ctx context.Context, pool *db.Pool, options Options) (*Service, error) {
	if pool == nil {
		return nil, errors.New("migration: a database pool is required")
	}
	s := &Service{
		pool: pool, movies: options.Movies, tv: options.TV, music: options.Music,
		subtitles: options.Subtitles, torrents: options.Torrents, downloads: options.Downloads,
		client: options.HTTPClient, retries: options.Retries, retryDelay: options.RetryDelay,
		callTimeout: options.CallTimeout, maxResponse: options.MaxResponseBytes,
		ttl: options.PlanTTL, budget: options.ApplyBudget, batch: options.ApplyBatch,
		now: options.Now,
	}
	s.withDefaults()
	// The downloads migrations own these tables; a clear failure beats a mid-wizard surprise.
	if _, err := pool.Exec(ctx, `SELECT 1 FROM migration_plans LIMIT 0`); err != nil {
		return nil, errors.New("migration: schema is missing; start the downloads service first")
	}
	return s, nil
}

func (s *Service) withDefaults() {
	if s.client == nil {
		s.client = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 8}}
	}
	// Preserve caller transport settings while enforcing credential-safe redirects.
	guarded := *s.client
	guarded.CheckRedirect = checkRedirect
	s.http = &guarded
	s.jellyfinHTTP = jellyfin.NewClient(s.client, checkRedirect)
	if s.retries == 0 {
		s.retries = defaultRetries
	}
	if s.retryDelay == 0 {
		s.retryDelay = defaultRetryDelay
	}
	if s.callTimeout == 0 {
		s.callTimeout = defaultCallTimeout
	}
	if s.maxResponse == 0 {
		s.maxResponse = defaultResponseBytes
	}
	if s.ttl == 0 {
		s.ttl = defaultPlanTTL
	}
	if s.budget == 0 {
		s.budget = defaultApplyBudget
	}
	if s.batch == 0 {
		s.batch = defaultApplyBatch
	}
	if s.now == nil {
		s.now = time.Now
	}
}

// PurgeInterval is how often expired import plans are removed.
const PurgeInterval = 5 * time.Minute

// Start removes expired plans and their held credentials until the context is canceled.
func (s *Service) Start(ctx context.Context) {
	ctx, s.cancel = context.WithCancel(ctx)
	purge := func() error { s.Purge(ctx); return nil }
	_ = operations.TrackJob("import-plans", purge)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(PurgeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = operations.TrackJob("import-plans", purge)
			}
		}
	}()
}

func (s *Service) Close() {
	if s.cancel == nil {
		return
	}
	s.cancel()
	s.wg.Wait()
	s.cancel = nil
}

// Purge removes expired import plans and their held credentials.
func (s *Service) Purge(ctx context.Context) {
	s.secrets.purge(s.now())
	_, _ = s.pool.Exec(ctx, `DELETE FROM migration_plans WHERE expires_at <= ?1`, s.now().Add(-time.Hour))
}

// applyLock serializes apply calls for one plan inside this process; the database claim covers other processes.
func (s *Service) applyLock(planID string) *sync.Mutex {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(planID))
	return &s.applies[hash.Sum32()%uint32(len(s.applies))]
}

func respond(w http.ResponseWriter, status int, body any, err error) {
	if err == nil {
		writeJSON(w, status, body)
		return
	}
	if errors.Is(err, jellyfin.ErrCleartext) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": jellyfin.ErrCleartext.Error(), "code": jellyfin.CleartextCode})
		return
	}
	status = http.StatusBadGateway
	switch {
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrExpired):
		status = http.StatusGone
	case errors.Is(err, ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, ErrUnready):
		status = http.StatusServiceUnavailable
	case errors.Is(err, ErrInvalid), errors.Is(err, downloads.ErrInvalid), errors.Is(err, movies.ErrInvalid),
		errors.Is(err, tv.ErrInvalid), errors.Is(err, music.ErrInvalid), errors.Is(err, subtitles.ErrInvalid),
		errors.Is(err, torrents.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, movies.ErrNotFound), errors.Is(err, tv.ErrNotFound), errors.Is(err, downloads.ErrNotFound),
		errors.Is(err, music.ErrNotFound), errors.Is(err, subtitles.ErrNotFound), errors.Is(err, torrents.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, movies.ErrConflict), errors.Is(err, tv.ErrConflict), errors.Is(err, downloads.ErrConflict),
		errors.Is(err, music.ErrConflict), errors.Is(err, subtitles.ErrConflict), errors.Is(err, torrents.ErrConflict):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]string{"error": sentence(trimSentinels(err.Error()))})
}

// trimSentinels drops the "invalid migration request: " and "movies: " style prefixes that error wrapping adds.
func trimSentinels(message string) string {
	for {
		trimmed := packagePrefix.ReplaceAllString(message, "")
		for _, sentinel := range sentinels {
			trimmed = strings.TrimPrefix(trimmed, sentinel.Error()+": ")
		}
		if trimmed == message || trimmed == "" {
			return message
		}
		message = trimmed
	}
}

// sentence capitalizes a message and ends it with a period for display.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return text
	}
	first, size := utf8.DecodeRuneInString(text)
	text = string(unicode.ToUpper(first)) + text[size:]
	if !strings.HasSuffix(text, ".") && !strings.HasSuffix(text, "?") {
		text += "."
	}
	return text
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError keeps messages from reaching clients as HTML or with credentials attached.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// decodeBody reads one bounded JSON document and rejects unknown fields and trailing data.
func decodeBody(w http.ResponseWriter, r *http.Request, body any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid migration request")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "send one migration request")
		return false
	}
	return true
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return fmt.Sprintf("%s…", string(runes[:limit]))
}
