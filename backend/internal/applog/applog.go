package applog

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxFileSizeMB  = 10
	defaultRetentionFiles = 5
	defaultRetentionDays  = 14
	defaultBufferSize     = 2000
	defaultQueryLimit     = 200
	maxQueryLimit         = 1000
	logFileName           = "constellarr.log"
	redactedValue         = "[redacted]"
)

type Retention struct {
	MaxFileSizeMB  int
	RetentionFiles int
	RetentionDays  int
}

type DiskStats struct {
	Files int
	Bytes int64
}

var (
	querySecretPattern = regexp.MustCompile(`(?i)([?&](?:apikey|api_key|passkey|token|password|passwd|secret|key|auth|access_token)=)[^&\s"'<>]+`)
	urlAuthPattern     = regexp.MustCompile(`(?i)(https?://)([^:@/\s]+):([^@/\s]+)@`)
	authHeaderPattern  = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	sensitiveKeys      = []string{"password", "passwd", "secret", "token", "apikey", "api_key", "passkey", "authorization", "cookie", "credential", "private_key", "privatekey"}
)

type Options struct {
	Dir           string
	Level         slog.Level
	Stderr        io.Writer
	MaxBytes      int64
	MaxFiles      int
	RetentionDays int
	BufferSize    int
}

type Entry struct {
	Time      time.Time         `json:"time"`
	Level     string            `json:"level"`
	Component string            `json:"component,omitempty"`
	Message   string            `json:"message"`
	Attrs     map[string]string `json:"attrs,omitempty"`
}

type Filter struct {
	MinLevel  *slog.Level
	Component string
	Query     string
	Limit     int
}

type Store struct {
	level      slog.LevelVar
	dir        string
	bufferSize int
	stderr     slog.Handler

	mu            sync.Mutex
	maxBytes      int64
	maxFiles      int
	retentionDays int
	file          *os.File
	fileSize      int64
	entries       []Entry
	components    map[string]struct{}
	closed        bool
}

func ParseLevel(raw string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

func LevelName(level slog.Level) string {
	switch {
	case level <= slog.LevelDebug:
		return "debug"
	case level < slog.LevelWarn:
		return "info"
	case level < slog.LevelError:
		return "warn"
	default:
		return "error"
	}
}

func Open(opts Options) (*Store, error) {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = int64(defaultMaxFileSizeMB) << 20
	}
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = defaultRetentionFiles
	}
	if opts.RetentionDays < 0 {
		opts.RetentionDays = 0
	}
	if opts.BufferSize <= 0 {
		opts.BufferSize = defaultBufferSize
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	s := &Store{
		dir:           strings.TrimSpace(opts.Dir),
		maxBytes:      opts.MaxBytes,
		maxFiles:      opts.MaxFiles,
		retentionDays: opts.RetentionDays,
		bufferSize:    opts.BufferSize,
		entries:       make([]Entry, 0, min(opts.BufferSize, 256)),
		components:    map[string]struct{}{},
	}
	s.level.Set(opts.Level)
	s.stderr = slog.NewTextHandler(stderr, &slog.HandlerOptions{
		Level:       &s.level,
		ReplaceAttr: redactAttr,
	})
	if s.dir != "" {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return nil, fmt.Errorf("applog: create log directory: %w", err)
		}
		s.seedFromDisk()
		if err := s.openFileLocked(); err != nil {
			return nil, err
		}
		s.pruneLocked(time.Now())
	}
	return s, nil
}

func (s *Store) Handler() slog.Handler {
	return &storeHandler{store: s}
}

func (s *Store) Logger() *slog.Logger {
	return slog.New(s.Handler())
}

func (s *Store) Level() slog.Level {
	return s.level.Level()
}

func (s *Store) SetLevel(level slog.Level) {
	s.level.Set(level)
}

func (s *Store) SetRetention(r Retention) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.MaxFileSizeMB > 0 {
		s.maxBytes = int64(r.MaxFileSizeMB) << 20
	}
	if r.RetentionFiles > 0 {
		s.maxFiles = r.RetentionFiles
	}
	if r.RetentionDays >= 0 {
		s.retentionDays = r.RetentionDays
	}
	s.pruneLocked(time.Now())
}

func (s *Store) Prune() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(time.Now())
}

func (s *Store) Stats() DiskStats {
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	if dir == "" {
		return DiskStats{}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return DiskStats{}
	}
	var stats DiskStats
	for _, entry := range entries {
		if entry.IsDir() || !isManagedLogFile(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil {
			stats.Files++
			stats.Bytes += info.Size()
		}
	}
	return stats
}

func (s *Store) FilePath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, logFileName)
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

// Query returns matching log entries newest-first along with the sorted set of observed components.
func (s *Store) Query(filter Filter) ([]Entry, []string) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	component := strings.ToLower(strings.TrimSpace(filter.Component))
	query := strings.ToLower(strings.TrimSpace(filter.Query))

	s.mu.Lock()
	defer s.mu.Unlock()

	components := make([]string, 0, len(s.components))
	for name := range s.components {
		components = append(components, name)
	}
	sort.Strings(components)

	out := make([]Entry, 0, min(limit, len(s.entries)))
	for i := len(s.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := s.entries[i]
		if filter.MinLevel != nil {
			lvl, _ := ParseLevel(e.Level)
			if lvl < *filter.MinLevel {
				continue
			}
		}
		if component != "" && !strings.EqualFold(e.Component, component) {
			continue
		}
		if query != "" && !entryMatches(e, query) {
			continue
		}
		out = append(out, cloneEntry(e))
	}
	return out, components
}

// WriteExport writes retained log files (or the in-memory ring when no file is active) as chronological plain text.
func (s *Store) WriteExport(w io.Writer) error {
	s.mu.Lock()
	dir := s.dir
	maxFiles := s.maxFiles
	var fallback []Entry
	if dir == "" {
		fallback = make([]Entry, len(s.entries))
		for i, e := range s.entries {
			fallback[i] = cloneEntry(e)
		}
	}
	s.mu.Unlock()

	if dir == "" {
		for _, e := range fallback {
			if _, err := io.WriteString(w, formatTextLine(e)+"\n"); err != nil {
				return err
			}
		}
		return nil
	}
	paths := make([]string, 0, maxFiles+1)
	for i := maxFiles; i >= 1; i-- {
		paths = append(paths, filepath.Join(dir, fmt.Sprintf("%s.%d", logFileName, i)))
	}
	paths = append(paths, filepath.Join(dir, logFileName))
	for _, path := range paths {
		if err := exportFile(w, path); err != nil {
			return err
		}
	}
	return nil
}

func exportFile(w io.Writer, path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(line), &e) == nil && !e.Time.IsZero() {
			line = formatTextLine(e)
		}
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func formatTextLine(e Entry) string {
	var b strings.Builder
	b.WriteString(e.Time.UTC().Format("2006-01-02T15:04:05.000Z"))
	b.WriteByte(' ')
	b.WriteString(strings.ToUpper(e.Level))
	if e.Component != "" {
		b.WriteString(" [")
		b.WriteString(e.Component)
		b.WriteByte(']')
	}
	b.WriteByte(' ')
	b.WriteString(e.Message)
	if len(e.Attrs) > 0 {
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteByte(' ')
			b.WriteString(k)
			b.WriteByte('=')
			v := e.Attrs[k]
			if strings.ContainsAny(v, " \t\r\n\"") {
				fmt.Fprintf(&b, "%q", v)
			} else {
				b.WriteString(v)
			}
		}
	}
	return b.String()
}

func (s *Store) seedFromDisk() {
	f, err := os.Open(filepath.Join(s.dir, logFileName))
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		var e Entry
		if json.Unmarshal(scanner.Bytes(), &e) == nil && !e.Time.IsZero() {
			s.appendRingLocked(e)
		}
	}
}

func (s *Store) openFileLocked() error {
	path := filepath.Join(s.dir, logFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("applog: open log file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("applog: stat log file: %w", err)
	}
	s.file = f
	s.fileSize = info.Size()
	return nil
}

func (s *Store) record(e Entry) {
	raw, _ := json.Marshal(e)
	raw = append(raw, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendRingLocked(e)
	if s.closed || s.file == nil {
		return
	}
	if s.fileSize+int64(len(raw)) > s.maxBytes && s.fileSize > 0 {
		s.rotateLocked()
	}
	if s.file != nil {
		n, _ := s.file.Write(raw)
		s.fileSize += int64(n)
	}
}

func (s *Store) appendRingLocked(e Entry) {
	if e.Component != "" {
		s.components[e.Component] = struct{}{}
	}
	if len(s.entries) >= s.bufferSize {
		copy(s.entries, s.entries[1:])
		s.entries[len(s.entries)-1] = e
		return
	}
	s.entries = append(s.entries, e)
}

func (s *Store) rotateLocked() {
	_ = s.file.Close()
	s.file = nil
	s.fileSize = 0
	for i := s.maxFiles; i >= 1; i-- {
		dst := filepath.Join(s.dir, fmt.Sprintf("%s.%d", logFileName, i))
		if i == s.maxFiles {
			_ = os.Remove(dst)
		}
		var src string
		if i == 1 {
			src = filepath.Join(s.dir, logFileName)
		} else {
			src = filepath.Join(s.dir, fmt.Sprintf("%s.%d", logFileName, i-1))
		}
		_ = os.Rename(src, dst)
	}
	_ = s.openFileLocked()
	s.pruneLocked(time.Now())
}

func (s *Store) pruneLocked(now time.Time) {
	if s.dir == "" {
		return
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	var cutoff time.Time
	if s.retentionDays > 0 {
		cutoff = now.Add(-time.Duration(s.retentionDays) * 24 * time.Hour)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		idx, ok := rotatedLogIndex(entry.Name())
		if !ok {
			continue
		}
		if idx > s.maxFiles {
			_ = os.Remove(filepath.Join(s.dir, entry.Name()))
			continue
		}
		if !cutoff.IsZero() {
			if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(s.dir, entry.Name()))
			}
		}
	}
}

func isManagedLogFile(name string) bool {
	if name == logFileName {
		return true
	}
	_, ok := rotatedLogIndex(name)
	return ok
}

func rotatedLogIndex(name string) (int, bool) {
	prefix := logFileName + "."
	if !strings.HasPrefix(name, prefix) {
		return 0, false
	}
	suffix := name[len(prefix):]
	if suffix == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < '0' || suffix[i] > '9' {
			return 0, false
		}
		n = n*10 + int(suffix[i]-'0')
	}
	return n, n > 0
}

type storeHandler struct {
	store  *Store
	attrs  []slog.Attr
	groups []string
}

func (h *storeHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.store.level.Level()
}

func (h *storeHandler) Handle(ctx context.Context, r slog.Record) error {
	// Forward to stderr with inherited attrs/groups intact.
	stderr := h.store.stderr
	for _, g := range h.groups {
		stderr = stderr.WithGroup(g)
	}
	if len(h.attrs) > 0 {
		stderr = stderr.WithAttrs(h.attrs)
	}
	_ = stderr.Handle(ctx, r)

	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	entry := Entry{
		Time:    t.UTC(),
		Level:   LevelName(r.Level),
		Message: scrubText(r.Message),
	}
	attrs := map[string]string{}
	prefix := ""
	if len(h.groups) > 0 {
		prefix = strings.Join(h.groups, ".") + "."
	}
	collectAttr := func(a slog.Attr, groupPrefix string) {
		collectAttrs(&entry, attrs, groupPrefix, a)
	}
	for _, a := range h.attrs {
		collectAttr(a, "")
	}
	r.Attrs(func(a slog.Attr) bool {
		collectAttr(a, prefix)
		return true
	})
	if len(attrs) > 0 {
		entry.Attrs = attrs
	}
	h.store.record(entry)
	return nil
}

func (h *storeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := &storeHandler{
		store:  h.store,
		attrs:  slices.Clone(h.attrs),
		groups: slices.Clone(h.groups),
	}
	prefix := ""
	if len(h.groups) > 0 {
		prefix = strings.Join(h.groups, ".") + "."
	}
	for _, a := range attrs {
		if prefix != "" && a.Key != "" {
			a.Key = prefix + a.Key
		}
		next.attrs = append(next.attrs, a)
	}
	return next
}

func (h *storeHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &storeHandler{
		store:  h.store,
		attrs:  slices.Clone(h.attrs),
		groups: append(slices.Clone(h.groups), name),
	}
}

func collectAttrs(entry *Entry, dst map[string]string, prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		subPrefix := prefix
		if a.Key != "" {
			subPrefix += a.Key + "."
		}
		for _, sub := range a.Value.Group() {
			collectAttrs(entry, dst, subPrefix, sub)
		}
		return
	}
	key := prefix + a.Key
	if key == "component" {
		if v := strings.TrimSpace(a.Value.String()); v != "" {
			entry.Component = v
			return
		}
	}
	redacted := redactAttr(nil, slog.Attr{Key: key, Value: a.Value})
	dst[redacted.Key] = formatValue(redacted.Value)
}

func formatValue(v slog.Value) string {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339)
	default:
		return scrubText(fmt.Sprint(v.Any()))
	}
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if isSensitiveKey(a.Key) {
		return slog.String(a.Key, redactedValue)
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, scrubText(v.String()))
	case slog.KindAny:
		if err, ok := v.Any().(error); ok && err != nil {
			return slog.String(a.Key, scrubText(err.Error()))
		}
	}
	return a
}

func isSensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, needle := range sensitiveKeys {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func scrubText(s string) string {
	s = querySecretPattern.ReplaceAllString(s, "${1}"+redactedValue)
	s = urlAuthPattern.ReplaceAllString(s, "${1}"+redactedValue+":"+redactedValue+"@")
	s = authHeaderPattern.ReplaceAllString(s, "${1} "+redactedValue)
	return s
}

func entryMatches(e Entry, query string) bool {
	if strings.Contains(strings.ToLower(e.Message), query) || strings.Contains(strings.ToLower(e.Component), query) {
		return true
	}
	for k, v := range e.Attrs {
		if strings.Contains(strings.ToLower(k), query) || strings.Contains(strings.ToLower(v), query) {
			return true
		}
	}
	return false
}

func cloneEntry(e Entry) Entry {
	if len(e.Attrs) == 0 {
		return e
	}
	copied := make(map[string]string, len(e.Attrs))
	for k, v := range e.Attrs {
		copied[k] = v
	}
	e.Attrs = copied
	return e
}

// New returns a component-tagged logger that dynamically delegates to slog.Default() so tests and runtime reconfigures apply.
func New(component string) *slog.Logger {
	return slog.New(&componentHandler{component: component})
}

type componentHandler struct {
	component string
	attrs     []slog.Attr
	groups    []string
}

func (h *componentHandler) target() slog.Handler {
	base := slog.Default().Handler().WithAttrs([]slog.Attr{slog.String("component", h.component)})
	for _, g := range h.groups {
		base = base.WithGroup(g)
	}
	if len(h.attrs) > 0 {
		base = base.WithAttrs(h.attrs)
	}
	return base
}

func (h *componentHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return slog.Default().Handler().Enabled(ctx, level)
}

func (h *componentHandler) Handle(ctx context.Context, r slog.Record) error {
	return h.target().Handle(ctx, r)
}

func (h *componentHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &componentHandler{
		component: h.component,
		attrs:     append(slices.Clone(h.attrs), attrs...),
		groups:    slices.Clone(h.groups),
	}
}

func (h *componentHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &componentHandler{
		component: h.component,
		attrs:     slices.Clone(h.attrs),
		groups:    append(slices.Clone(h.groups), name),
	}
}
