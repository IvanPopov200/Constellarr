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

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

var logger = applog.New("usenet")

const (
	providerAttemptTimeout   = 25 * time.Second
	providerStallTimeout     = 25 * time.Second
	testTimeout              = 30 * time.Second
	fastFailMissingThreshold = 20
	// outageStreak is the least run of unanswered segments that counts as the servers being down.
	outageStreak     = 20
	probeMinSegments = 40
	probeSampleSize  = 24
	MaxConnections   = 100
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
	// IncludePAR2 forces deferred PAR2 recovery volumes to be fetched even when no segments are missing.
	IncludePAR2 bool
	// OnStep hears about the work around the transfer itself; an empty step means articles are being fetched.
	OnStep func(step string, done, total int64)
}

const (
	StepChecking = "checking"
	StepJoining  = "joining"
)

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
	// DeferredPAR2 reports that recovery volumes in the NZB were skipped because no segments failed.
	DeferredPAR2 bool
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
	if server.Username != "" && server.Password == "" {
		return errors.New("usenet: password is required when a username is set")
	}
	tctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	provider := providerFor(server, nil, nil, nil)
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
	if result, ok := loadJoined(dir); ok && !(cfg.IncludePAR2 && result.DeferredPAR2) {
		logger.Info("usenet download already joined", "files", len(result.Files), "missing", result.MissingSegments)
		return result, nil
	}
	ForgetJoined(dir)
	removeStale(dir, files)
	report := cfg.OnStep
	if report == nil {
		report = func(string, int64, int64) {}
	}

	state := &progressState{}
	wanted := make(map[string]struct{})
	hasDataFiles := false
	hasPAR2Index := false
	smallestVol := -1
	var smallestVolBytes int64
	for i := range files {
		var fileBytes int64
		for _, s := range files[i].segments {
			wanted[s.messageID] = struct{}{}
			fileBytes += s.bytes
		}
		if !files[i].par2Volume {
			hasDataFiles = true
			if files[i].par2 {
				hasPAR2Index = true
			}
			continue
		}
		if smallestVol < 0 || fileBytes < smallestVolBytes {
			smallestVol, smallestVolBytes = i, fileBytes
		}
	}
	// Keep one recovery volume in the main batch when there is no standalone PAR2 index so verification still runs.
	verifyVol := -1
	if !cfg.IncludePAR2 && hasDataFiles && !hasPAR2Index && smallestVol >= 0 {
		verifyVol = smallestVol
	}
	cached := loadCachedSegments(ctx, partsDir, wanted, report)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	report("", 0, 0)
	hasExistingPAR2 := dirHasPAR2(dir)
	states := make([]*fileState, len(files))
	var (
		par2MainTasks       []segmentTask
		dataTasks           []segmentTask
		par2MainFiles       []int
		par2Files           []int
		totalNZBSegments    int
		totalPAR2Bytes      int64
		totalDataBytes      int64
		dataCompleted       int
		allNamed            = true
		par2SizesUnreliable bool
	)
	enqueueFile := func(i int, par2Vol bool) []segmentTask {
		var out []segmentTask
		for segIdx, s := range files[i].segments {
			state.totalBytes += s.bytes
			state.totalSegments++
			task := segmentTask{file: i, segIndex: segIdx, messageID: s.messageID, number: s.number, bytes: s.bytes, par2Volume: par2Vol}
			// Verified parts from an earlier run count before the first report, so a resumed job never shows 0%.
			if part, ok := cached[s.messageID]; ok && task.matches(part) && states[i].accept(part) == nil {
				if files[i].par2 && (s.bytes <= 0 || part.PartSize > s.bytes) {
					par2SizesUnreliable = true
				}
				states[i].completed++
				states[i].settle(segIdx, part.PartBegin)
				state.completed++
				state.downloaded += part.PartSize
				if !files[i].par2 {
					dataCompleted++
				}
				continue
			}
			out = append(out, task)
		}
		return out
	}
	for i := range files {
		states[i] = newFileState(i, &files[i])
		if files[i].name == "" {
			allNamed = false
		}
		totalNZBSegments += len(files[i].segments)
		var fileBytes int64
		for _, s := range files[i].segments {
			if files[i].par2 {
				if s.bytes <= 0 {
					par2SizesUnreliable = true
				} else if part, ok := cached[s.messageID]; ok && part.PartSize > s.bytes {
					par2SizesUnreliable = true
				}
			}
			fileBytes += s.bytes
		}
		if files[i].par2 {
			totalPAR2Bytes += fileBytes
		} else {
			totalDataBytes += fileBytes
		}
		if files[i].par2Volume && !cfg.IncludePAR2 && hasDataFiles && i != verifyVol {
			par2Files = append(par2Files, i)
			continue
		}
		tasks := enqueueFile(i, files[i].par2Volume)
		if files[i].par2 {
			par2MainFiles = append(par2MainFiles, i)
			par2MainTasks = append(par2MainTasks, tasks...)
		} else {
			dataTasks = append(dataTasks, tasks...)
		}
	}
	// Only releases provably lacking any .par2 file in the NZB or existing input dir can abort early on missing articles.
	fastFailNoPAR2 := allNamed && !hasPAR2Index && smallestVol < 0 && !hasExistingPAR2 && totalNZBSegments > fastFailMissingThreshold
	startedAt := time.Now()
	logger.Info("usenet download started",
		"files", len(files),
		"segments", state.totalSegments,
		"cached", state.completed,
		"deferred_par2_files", len(par2Files),
		"total_bytes", state.totalBytes,
		"servers", len(servers),
		"include_par2", cfg.IncludePAR2,
		"fast_fail_no_par2", fastFailNoPAR2,
	)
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

	workers := 0
	for _, server := range servers[:primaries] {
		workers += connectionCount(server)
	}
	var (
		hardErr         error
		damagedErr      error
		fatal           error
		missingArticles int
		dataMissing     int
		par2MainDone    int
		par2MainMissing int
		hardFailures    int
		hardStreak      int
		fetched         int
		again           []segmentTask
		lastPass        bool
		notFoundCount   int
		crcErrors       int
		badArticleCount int
		noPAR2Available bool
		budget          par2Budget
		totalDamaged    int64
	)
	for _, i := range par2MainFiles {
		par2MainDone += states[i].completed
	}
	updateDamage := func(st *fileState) {
		if !budget.valid || st.nzb.par2 || !st.par2Protected {
			return
		}
		next := st.damagedSlices(budget.sliceSize)
		if next == st.damaged {
			return
		}
		totalDamaged += next - st.damaged
		st.damaged = next
		if hardErr == nil && !hasExistingPAR2 && totalDamaged > budget.maxRecoveryBlocks {
			fatal = fmt.Errorf("too many missing articles (%d damaged blocks exceed %d available PAR2 repair blocks)", totalDamaged, budget.maxRecoveryBlocks)
			logger.Warn("usenet fast-fail triggered: damage exceeds PAR2 recovery budget",
				"damaged_blocks", totalDamaged, "max_recovery_blocks", budget.maxRecoveryBlocks, "missing", state.missing)
			jobCancel()
		}
	}
	loadPAR2Budget := func() {
		if hasExistingPAR2 || budget.valid || par2SizesUnreliable || totalPAR2Bytes <= 0 {
			return
		}
		var (
			setID     [16]byte
			hasSet    bool
			sliceSize int64
			sizes     map[string]int64
		)
		for _, i := range par2MainFiles {
			meta := inspectPAR2(partsDir, states[i])
			if meta.multiple {
				return
			}
			if meta.hasSet {
				if !hasSet {
					setID, hasSet = meta.setID, true
				} else if meta.setID != setID {
					return
				}
			}
			if meta.sliceSize > 0 && (sliceSize == 0 || meta.sliceSize < sliceSize) {
				sliceSize = meta.sliceSize
			}
			if len(meta.fileSizes) > 0 {
				if sizes == nil {
					sizes = meta.fileSizes
				} else {
					for k, v := range meta.fileSizes {
						sizes[k] = v
					}
				}
			}
		}
		if sliceSize <= 0 || len(sizes) == 0 {
			return
		}
		budget = par2Budget{
			sliceSize:         sliceSize,
			maxRecoveryBlocks: totalPAR2Bytes / (sliceSize + par2RecoveryHeader),
			valid:             true,
		}
		for _, st := range states {
			if st.nzb.par2 {
				continue
			}
			if size, ok := sizes[strings.ToLower(st.nzb.name)]; ok && size > 0 {
				st.par2Protected = true
				st.knownSize = size
				updateDamage(st)
			}
		}
	}
	recordMissing := func(st *fileState, segIndex int) {
		st.missing++
		st.settle(segIndex, -1)
		state.missing++
		missingArticles++
		if st.nzb.par2 {
			par2MainMissing++
		} else {
			dataMissing++
		}
		if (fastFailNoPAR2 || noPAR2Available) && hardErr == nil && missingArticles >= fastFailMissingThreshold {
			fatal = errors.New("too many missing articles on the configured Usenet servers")
			logger.Warn("usenet fast-fail triggered on release without PAR2",
				"missing", missingArticles, "threshold", fastFailMissingThreshold, "total_segments", totalNZBSegments)
			jobCancel()
		} else {
			updateDamage(st)
		}
		emit(onProgress, state.snapshot())
	}

	// Finished segments are too coarse to time a transfer under a low cap, so the speed comes from the bytes the limiter let through.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	runBatch := func(batch []segmentTask) {
		if len(batch) == 0 || jobCtx.Err() != nil {
			return
		}
		taskCh := make(chan segmentTask)
		resultCh := make(chan segmentResult)
		var wg sync.WaitGroup
		// Each primary gets workers for its own connections; a worker asks its own server first, then the rest in priority order.
		for i := range primaries {
			order := append([]*serverClient{clients[i]}, clients[:i]...)
			order = append(order, clients[i+1:]...)
			for range connectionCount(servers[i]) {
				wg.Go(func() { worker(jobCtx, order, cfg.Limiter, partsDir, taskCh, resultCh) })
			}
		}
		go func() {
			defer close(taskCh)
			for _, task := range batch {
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
					return
				}
				res = result
			}
			if fatal != nil {
				continue
			}
			st := states[res.task.file]
			if res.err != nil {
				if errors.Is(res.err, context.Canceled) {
					continue
				}
				if res.fatal {
					fatal = res.err
					if res.host != "" {
						fatal = sanitizeProviderError(res.host+": ", res.err)
					}
					logger.Error("usenet fatal transfer error", "file", st.nzb.name, "part", res.task.number, "error", res.err)
					jobCancel()
					continue
				}
				if res.hard {
					hardFailures++
					hardStreak++
					if hardErr == nil {
						hardErr = res.err
						logger.Warn("usenet hard segment error", "file", st.nzb.name, "part", res.task.number, "message_id", res.task.messageID, "error", res.err)
					} else {
						logger.Debug("usenet hard segment error", "file", st.nzb.name, "part", res.task.number, "message_id", res.task.messageID, "error", res.err)
					}
					switch {
					// A run of failures with nothing arriving in between is an outage, and says nothing about the release.
					case hardStreak >= max(outageStreak, workers):
						fatal = providerErr(hosts, res.err)
						logger.Error("usenet servers stopped answering", "failures", hardStreak, "error", res.err)
						jobCancel()
					case lastPass:
						st.missing++
						st.settle(res.task.segIndex, -1)
						state.missing++
						emit(onProgress, state.snapshot())
					default:
						again = append(again, res.task)
					}
					continue
				}
				hardStreak = 0
				switch {
				case errors.Is(res.err, nntppool.ErrArticleNotFound):
					notFoundCount++
				case errors.Is(res.err, nntppool.ErrCRCMismatch):
					crcErrors++
				default:
					badArticleCount++
				}
				logger.Debug("usenet segment missing", "file", st.nzb.name, "part", res.task.number, "message_id", res.task.messageID, "error", res.err)
				if damagedErr == nil {
					damagedErr = res.err
				}
				recordMissing(st, res.task.segIndex)
				continue
			}
			if err := st.accept(res.seg); err != nil {
				badArticleCount++
				logger.Debug("usenet segment rejected", "file", st.nzb.name, "part", res.task.number, "message_id", res.task.messageID, "error", err)
				if damagedErr == nil {
					damagedErr = err
				}
				recordMissing(st, res.task.segIndex)
				continue
			}
			// If a PAR2 segment exceeds its declared NZB bytes, NZB sizes cannot safely cap recovery blocks.
			if st.nzb.par2 && (res.task.bytes <= 0 || res.seg.PartSize > res.task.bytes) {
				par2SizesUnreliable = true
				budget.valid = false
			}
			hardStreak = 0
			fetched++
			st.completed++
			st.settle(res.task.segIndex, res.seg.PartBegin)
			state.completed++
			state.downloaded += res.seg.PartSize
			if st.nzb.par2 {
				par2MainDone++
			} else {
				dataCompleted++
				updateDamage(st)
			}
			emit(onProgress, state.snapshot())
		}
	}

	// Probe PAR2 index and evenly spaced data segments on large releases so dead NZBs fail in seconds with zero wasted work on healthy ones.
	if len(dataTasks) > probeMinSegments {
		var probeData []segmentTask
		probeData, dataTasks = splitProbeTasks(dataTasks, probeSampleSize)
		runBatch(append(par2MainTasks, probeData...))
		if jobCtx.Err() == nil && fatal == nil {
			if hardErr == nil && dataCompleted == 0 && dataMissing >= fastFailMissingThreshold {
				fatal = errors.New("too many missing articles: release is unavailable on the configured Usenet servers")
				logger.Warn("usenet fast-fail triggered on availability probe",
					"sampled_missing", dataMissing, "total_segments", totalNZBSegments)
				jobCancel()
			} else {
				loadPAR2Budget()
			}
		}
	} else {
		runBatch(par2MainTasks)
		if jobCtx.Err() == nil && fatal == nil {
			loadPAR2Budget()
		}
	}
	// If every PAR2 file in the NZB was in the main batch and none succeeded, no PAR2 recovery exists on the servers.
	if jobCtx.Err() == nil && fatal == nil && hardErr == nil && !hasExistingPAR2 && len(par2Files) == 0 && len(par2MainFiles) > 0 && par2MainDone == 0 && par2MainMissing > 0 {
		noPAR2Available = true
		if missingArticles >= fastFailMissingThreshold {
			fatal = errors.New("too many missing articles on the configured Usenet servers")
			logger.Warn("usenet fast-fail triggered: PAR2 files are also missing",
				"missing", missingArticles, "total_segments", totalNZBSegments)
			jobCancel()
		}
	}
	runBatch(dataTasks)
	// A segment no server answered for gets one more pass before it counts as missing.
	lastPass = true
	if len(again) > 0 && jobCtx.Err() == nil {
		logger.Info("retrying segments no server answered for", "segments", len(again))
		hardErr = nil
		runBatch(again)
	}
	deferredPAR2 := len(par2Files) > 0
	// Skip deferred PAR2 recovery volumes on healthy releases or when no data was downloaded at all.
	if ctx.Err() == nil && fatal == nil && state.missing > 0 && len(par2Files) > 0 && (dataCompleted > 0 || totalPAR2Bytes >= totalDataBytes) {
		var par2Tasks []segmentTask
		for _, i := range par2Files {
			par2Tasks = append(par2Tasks, enqueueFile(i, true)...)
		}
		logger.Info("fetching deferred PAR2 recovery volumes",
			"missing_segments", state.missing, "par2_files", len(par2Files), "par2_segments", len(par2Tasks))
		emit(onProgress, state.snapshot())
		if err := preflight(cfg, state.totalBytes); err != nil {
			return Result{MissingSegments: state.missing}, err
		}
		deferredPAR2 = false
		runBatch(par2Tasks)
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return Result{}, ctxErr
	}
	if fatal != nil {
		return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: %w", fatal)
	}
	if fetched == 0 && hardErr != nil {
		return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: no segments could be downloaded: %w", providerErr(hosts, hardErr))
	}
	if state.completed == 0 {
		if damagedErr != nil {
			return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: no usable segments: %w", damagedErr)
		}
		return Result{MissingSegments: state.missing}, fmt.Errorf("usenet: none of the %d segments could be downloaded", state.totalSegments)
	}

	if err := preflight(cfg, state.totalBytes); err != nil {
		return Result{MissingSegments: state.missing}, err
	}
	result, err := assembleAll(dir, partsDir, states, state, report)
	result.DeferredPAR2 = deferredPAR2
	logAttrs := []any{
		"files", len(result.Files),
		"completed", state.completed,
		"total_segments", state.totalSegments,
		"missing", state.missing,
		"not_found", notFoundCount,
		"crc_errors", crcErrors,
		"bad_articles", badArticleCount,
		"hard_errors", hardFailures,
		"deferred_par2", deferredPAR2,
		"duration_ms", time.Since(startedAt).Milliseconds(),
	}
	if err != nil {
		logger.Warn("usenet assembly failed", append(logAttrs, "error", err)...)
		return result, err
	}
	KeepJoined(dir, result)
	if state.missing > 0 {
		logger.Warn("usenet download finished with missing segments", logAttrs...)
	} else {
		logger.Info("usenet download finished", logAttrs...)
	}
	return result, nil
}

func splitProbeTasks(tasks []segmentTask, count int) (probe, rest []segmentTask) {
	n := len(tasks)
	if count <= 0 || count >= n {
		return tasks, nil
	}
	picked := make([]bool, n)
	probe = make([]segmentTask, 0, count)
	for i := range count {
		idx := i * (n - 1) / (count - 1)
		if !picked[idx] {
			picked[idx] = true
			probe = append(probe, tasks[idx])
		}
	}
	rest = make([]segmentTask, 0, n-len(probe))
	for i, task := range tasks {
		if !picked[i] {
			rest = append(rest, task)
		}
	}
	return probe, rest
}

// removeStale deletes what an earlier run left under names this one does not write, such as volumes PAR2 renamed, so they are not verified and extracted beside this run's copies.
func removeStale(dir string, files []nzbFile) {
	written := make(map[string]bool, len(files))
	for i := range files {
		written[strings.ToLower(files[i].name)] = true
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if entry.Type().IsRegular() && !written[name] && !strings.HasSuffix(name, ".par2") {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func dirHasPAR2(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".par2") {
			return true
		}
	}
	return false
}

func preflight(cfg Config, totalBytes int64) error {
	if cfg.Preflight == nil {
		return nil
	}
	return cfg.Preflight(totalBytes)
}

func assembleAll(dir, partsDir string, states []*fileState, state *progressState, report func(step string, done, total int64)) (Result, error) {
	names := make(map[string]int, len(states))
	// Every part is written once, and read back once when its file is complete.
	var handled, total int64
	for _, st := range states {
		for _, part := range st.parts {
			total += part.PartSize
			if st.missing == 0 {
				total += part.PartSize
			}
		}
	}
	report(StepJoining, 0, total)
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
		path, err := assembleFile(dir, partsDir, st, func(n int64) {
			handled += n
			report(StepJoining, handled, total)
		})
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
func newClients(ctx context.Context, servers []Server, limiter *rate.Limiter, paid *atomic.Int64) ([]*serverClient, error) {
	clients := make([]*serverClient, 0, len(servers))
	for _, server := range servers {
		sc := &serverClient{host: server.Host, name: cmp.Or(server.Name, server.Host), backup: server.Backup}
		pool, err := nntppool.NewClient(ctx, []nntppool.Provider{providerFor(server, limiter, paid, &sc.status502)}, nntppool.WithStatProbe(false))
		if err != nil {
			closeClients(clients)
			return nil, fmt.Errorf("usenet: %w", err)
		}
		sc.pool = pool
		clients = append(clients, sc)
	}
	return clients, nil
}

func closeClients(clients []*serverClient) {
	for _, client := range clients {
		_ = client.pool.Close()
	}
}

func providerFor(server Server, limiter *rate.Limiter, paid *atomic.Int64, status502 *atomic.Int32) nntppool.Provider {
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
		provider.Factory = dialFactory(server, limiter, paid, status502)
	} else if status502 != nil {
		provider.Factory = observeFactory(server, status502)
	}
	return provider
}

// dialFactory returns a dialer, verified-TLS when enabled, that routes reads through the shared transfer limiter and counts them in paid.
func dialFactory(server Server, limiter *rate.Limiter, paid *atomic.Int64, status502 *atomic.Int32) nntppool.ConnFactory {
	return func(ctx context.Context) (net.Conn, error) {
		conn, err := dial(ctx, server)
		operations.ReportProvider("usenet", cmp.Or(server.Name, server.Host), err)
		if err != nil {
			return nil, err
		}
		limited := newLimitedConn(ctx, conn, limiter)
		limited.paid = paid
		limited.body.needsAuth = server.Username != ""
		limited.body.status502 = status502
		return limited, nil
	}
}

func observeFactory(server Server, status502 *atomic.Int32) nntppool.ConnFactory {
	return func(ctx context.Context) (net.Conn, error) {
		conn, err := dial(ctx, server)
		if err != nil {
			return nil, err
		}
		return &observeConn{Conn: conn, body: bodyTracker{needsAuth: server.Username != "", status502: status502}}, nil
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
	if s.Enabled && s.Username != "" && s.Password == "" {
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
