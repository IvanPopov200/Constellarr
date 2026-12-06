package usenet

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/javi11/nntppool/v5"
	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	providerAttemptTimeout = 25 * time.Second
	providerStallTimeout   = 25 * time.Second
	testTimeout            = 30 * time.Second
	MaxConnections         = 100
)

// Server is one news server account. Backup accounts get no connections of their own and only serve articles the primaries lack.
type Server struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLS         bool   `json:"tls"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Connections int    `json:"connections"`
	Backup      bool   `json:"backup"`
	Enabled     bool   `json:"enabled"`
}

type Config struct {
	// Servers are in priority order; missing articles fall through them in that order.
	Servers []Server
	// Limiter is shared runtime state and is never persisted in connection settings.
	Limiter *rate.Limiter
	// Preflight runs with the NZB's total size before the transfer and before assembly; an error stops the download.
	Preflight func(totalBytes int64) error
}

type Progress struct {
	DownloadedBytes   int64
	TotalBytes        int64
	CompletedSegments int
	TotalSegments     int
	MissingSegments   int
	// BytesPerSecond is the recent network speed of this transfer.
	BytesPerSecond int64
}

type Result struct {
	Files           []string
	MissingSegments int
}

// tlsRootCAs is set only by tests to trust a local CA.
var tlsRootCAs *x509.CertPool

func tlsConfigFor(host string) *tls.Config {
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: tlsRootCAs}
}

// Test logs in to one server; it ignores the transfer policy so a pause cannot make it wait.
func Test(ctx context.Context, server Server) error {
	if err := server.Validate(); err != nil {
		return err
	}
	tctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	provider := providerFor(server, nil, nil)
	provider.Factory = func(ctx context.Context) (net.Conn, error) {
		conn, err := dial(ctx, server)
		if err == nil {
			// nntppool reads the greeting with no deadline, and a TLS port sent plain text never speaks, so the test's end closes the socket.
			context.AfterFunc(tctx, func() { _ = conn.Close() })
		}
		return conn, err
	}
	var err error
	if res := nntppool.TestProvider(tctx, provider); res.Err != nil && tctx.Err() != nil {
		err = fmt.Errorf("usenet: %s: the server did not answer (check the TLS setting and port)", server.Host)
	} else if res.Err != nil {
		err = fmt.Errorf("usenet: %s: %w", server.Host, sanitizeProviderError("", res.Err))
	}
	operations.ReportProvider("usenet", cmp.Or(server.Name, server.Host), err)
	return err
}

func Download(ctx context.Context, nzb []byte, dir string, cfg Config, onProgress func(Progress)) (Result, error) {
	files, err := parseNZB(nzb)
	if err != nil {
		return Result{}, fmt.Errorf("usenet: %w", err)
	}
	servers, primaries, err := cfg.active()
	if err != nil {
		return Result{}, err
	}
	hosts := make([]string, len(servers))
	for i, server := range servers {
		hosts[i] = server.Host
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{}, fmt.Errorf("usenet: create download dir: %w", err)
	}
	partsDir := filepath.Join(dir, cacheDirName)
	if err := os.MkdirAll(partsDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("usenet: create cache dir: %w", err)
	}

	state := &progressState{}
	wanted := make(map[string]struct{})
	for i := range files {
		for _, s := range files[i].segments {
			wanted[s.messageID] = struct{}{}
		}
	}
	cached := loadCachedSegments(partsDir, wanted)
	states := make([]*fileState, len(files))
	var tasks []segmentTask
	for i := range files {
		states[i] = &fileState{index: i, nzb: &files[i]}
		for _, s := range files[i].segments {
			state.totalBytes += s.bytes
			state.totalSegments++
			task := segmentTask{file: i, messageID: s.messageID, number: s.number}
			// Verified parts from an earlier run count before the first report, so a resumed job never shows 0%.
			if part, ok := cached[s.messageID]; ok && task.matches(part) && states[i].accept(part) == nil {
				state.completed++
				state.downloaded += part.PartSize
				continue
			}
			tasks = append(tasks, task)
		}
	}
	emit(onProgress, state.snapshot())
	if err := preflight(cfg, state.totalBytes); err != nil {
		return Result{}, err
	}

	jobCtx, jobCancel := context.WithCancel(ctx)
	defer jobCancel()
	speed := &meter{}
	clients, err := newClients(jobCtx, servers, cfg.Limiter, &speed.paid)
	if err != nil {
		return Result{}, err
	}
	defer closeClients(clients)

	taskCh := make(chan segmentTask)
	resultCh := make(chan segmentResult)
	var wg sync.WaitGroup
	// Each primary gets workers for its own connections; a worker asks its own server first, then the rest in priority order.
	for i := range primaries {
		order := append([]*nntppool.Client{clients[i]}, clients[:i]...)
		order = append(order, clients[i+1:]...)
		for range connectionCount(servers[i]) {
			wg.Go(func() { worker(jobCtx, order, cfg.Limiter, partsDir, taskCh, resultCh) })
		}
	}
	go func() {
		defer close(taskCh)
		for _, task := range tasks {
			select {
			case taskCh <- task:
			case <-jobCtx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(resultCh)
	}()

	var (
		hardErr    error
		damagedErr error
		fatal      error
	)
	// Finished segments are too coarse to time a transfer under a low cap, so the speed comes from the bytes the limiter let through.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
transfer:
	for {
		var res segmentResult
		select {
		case <-ticker.C:
			if bytes := speed.rate(time.Now()); bytes != state.speed {
				state.speed = bytes
				emit(onProgress, state.snapshot())
			}
			continue
		case result, ok := <-resultCh:
			if !ok {
				break transfer
			}
			res = result
		}
		st := states[res.task.file]
		if res.err != nil {
			if res.hard {
				if hardErr == nil {
					hardErr = res.err
				}
			} else if damagedErr == nil {
				damagedErr = res.err
			}
			if res.fatal && fatal == nil {
				fatal = res.err
				jobCancel()
			}
			st.missing++
			state.missing++
			emit(onProgress, state.snapshot())
			continue
		}
		if err := st.accept(res.seg); err != nil {
			if damagedErr == nil {
				damagedErr = err
			}
			st.missing++
			state.missing++
			emit(onProgress, state.snapshot())
			continue
		}
		state.completed++
		state.downloaded += res.seg.PartSize
		emit(onProgress, state.snapshot())
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return Result{}, ctxErr
	}
	if fatal != nil {
		return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: %w", fatal)
	}
	if state.completed == 0 {
		if hardErr != nil {
			return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: no segments could be downloaded: %w", providerErr(hosts, hardErr))
		}
		if damagedErr != nil {
			return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: no usable segments: %w", damagedErr)
		}
		return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: none of the %d segments could be downloaded", state.totalSegments)
	}

	if err := preflight(cfg, state.totalBytes); err != nil {
		return Result{MissingSegments: state.missing}, err
	}
	result, err := assembleAll(dir, partsDir, states, state)
	if err != nil {
		return result, err
	}
	if hardErr != nil {
		return result, fmt.Errorf("usenet: %d of %d segments failed: %w", state.missing, state.totalSegments, providerErr(hosts, hardErr))
	}
	return result, nil
}

func preflight(cfg Config, totalBytes int64) error {
	if cfg.Preflight == nil {
		return nil
	}
	return cfg.Preflight(totalBytes)
}

func assembleAll(dir, partsDir string, states []*fileState, state *progressState) (Result, error) {
	names := make(map[string]int, len(states))
	var (
		result  Result
		failed  []string
		reasons []string
	)
	for _, st := range states {
		if st.size == 0 {
			continue
		}
		key := strings.ToLower(st.name)
		if prev, dup := names[key]; dup {
			return result, fmt.Errorf("usenet: files %d and %d both assemble to %q", prev+1, st.index+1, st.name)
		}
		names[key] = st.index
		path, err := assembleFile(dir, partsDir, st)
		if errors.Is(err, syscall.ENOSPC) {
			return result, fmt.Errorf("usenet: assemble %q: %w", st.name, err)
		}
		if err != nil {
			failed = append(failed, st.name)
			reasons = append(reasons, err.Error())
			continue
		}
		result.Files = append(result.Files, path)
	}
	result.MissingSegments = state.missing
	if len(failed) > 0 {
		return result, fmt.Errorf("usenet: %d file(s) failed to assemble (%s): %s", len(failed), strings.Join(failed, ", "), strings.Join(reasons, "; "))
	}
	return result, nil
}

// newClients gives each server its own lazy single-provider pool so priority order is enforced here.
func newClients(ctx context.Context, servers []Server, limiter *rate.Limiter, paid *atomic.Int64) ([]*nntppool.Client, error) {
	clients := make([]*nntppool.Client, 0, len(servers))
	for _, server := range servers {
		client, err := nntppool.NewClient(ctx, []nntppool.Provider{providerFor(server, limiter, paid)}, nntppool.WithStatProbe(false))
		if err != nil {
			closeClients(clients)
			return nil, fmt.Errorf("usenet: %w", err)
		}
		clients = append(clients, client)
	}
	return clients, nil
}

func closeClients(clients []*nntppool.Client) {
	for _, client := range clients {
		_ = client.Close()
	}
}

func providerFor(server Server, limiter *rate.Limiter, paid *atomic.Int64) nntppool.Provider {
	provider := nntppool.Provider{
		Name:           server.Host,
		Host:           net.JoinHostPort(server.Host, strconv.Itoa(server.Port)),
		Auth:           nntppool.Auth{Username: server.Username, Password: server.Password},
		Connections:    connectionCount(server),
		SkipPing:       true,
		AttemptTimeout: providerAttemptTimeout,
		StallTimeout:   providerStallTimeout,
		UserAgent:      "Constellarr",
	}
	if server.TLS {
		provider.TLSConfig = tlsConfigFor(server.Host)
	}
	if limiter != nil {
		// Queue and token waits use no short wall-clock budget; socket stalls remain bounded.
		provider.AttemptTimeout = 365 * 24 * time.Hour
		provider.Factory = dialFactory(server, limiter, paid)
	}
	return provider
}

// dialFactory returns a dialer, verified-TLS when enabled, that routes reads through the shared transfer limiter and counts them in paid.
func dialFactory(server Server, limiter *rate.Limiter, paid *atomic.Int64) nntppool.ConnFactory {
	return func(ctx context.Context) (net.Conn, error) {
		conn, err := dial(ctx, server)
		operations.ReportProvider("usenet", cmp.Or(server.Name, server.Host), err)
		if err != nil {
			return nil, err
		}
		limited := newLimitedConn(ctx, conn, limiter)
		limited.paid = paid
		return limited, nil
	}
}

// dial connects with verified TLS when enabled, bounding dial and handshake so a silent server cannot pin a slot forever.
func dial(ctx context.Context, server Server) (net.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, providerAttemptTimeout)
	defer cancel()
	raw, err := (&net.Dialer{Timeout: providerAttemptTimeout}).DialContext(dialCtx, "tcp", net.JoinHostPort(server.Host, strconv.Itoa(server.Port)))
	if err != nil || !server.TLS {
		return raw, err
	}
	conn := tls.Client(raw, tlsConfigFor(server.Host))
	if err := conn.HandshakeContext(dialCtx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return conn, nil
}

func connectionCount(server Server) int {
	return min(max(server.Connections, 1), MaxConnections)
}

// active returns the enabled servers, primaries first, each group in priority order, and how many are primaries.
func (c Config) active() ([]Server, int, error) {
	var primaries, backups []Server
	for _, server := range c.Servers {
		if !server.Enabled {
			continue
		}
		if err := server.Validate(); err != nil {
			return nil, 0, err
		}
		if server.Backup {
			backups = append(backups, server)
		} else {
			primaries = append(primaries, server)
		}
	}
	if len(primaries) == 0 && len(backups) > 0 {
		return nil, 0, errors.New("usenet: every enabled server is a backup; turn one into a primary server")
	}
	if len(primaries) == 0 {
		return nil, 0, errors.New("usenet: no news server is enabled")
	}
	return append(primaries, backups...), len(primaries), nil
}

func (s Server) Validate() error {
	if _, err := ValidateHost(s.Host); err != nil {
		return err
	}
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("usenet: port %d is out of range", s.Port)
	}
	if s.Connections < 1 || s.Connections > MaxConnections {
		return fmt.Errorf("usenet: connections must be between 1 and %d", MaxConnections)
	}
	if s.Username != "" && s.Password == "" {
		return errors.New("usenet: password is required when a username is set")
	}
	return nil
}

func ValidateHost(host string) (string, error) {
	if strings.TrimSpace(host) == "" {
		return "", errors.New("usenet: host is required")
	}
	clean := cleanHost(host)
	if clean == "" {
		return "", errors.New("usenet: invalid host; enter a bare hostname")
	}
	return clean, nil
}

func cleanHost(host string) string {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	if strings.ContainsAny(host, "/@ \t\r\n") {
		return ""
	}
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return ""
	}
	return host
}

type progressState struct {
	downloaded    int64
	totalBytes    int64
	completed     int
	totalSegments int
	missing       int
	speed         int64
}

func (p *progressState) snapshot() Progress {
	return Progress{
		DownloadedBytes:   p.downloaded,
		TotalBytes:        p.totalBytes,
		CompletedSegments: p.completed,
		TotalSegments:     p.totalSegments,
		MissingSegments:   p.missing,
		BytesPerSecond:    p.speed,
	}
}

// emit runs on the coordinator goroutine only, so callbacks are serial.
func emit(onProgress func(Progress), p Progress) {
	if onProgress != nil {
		onProgress(p)
	}
}
