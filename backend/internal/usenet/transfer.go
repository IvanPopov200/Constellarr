package usenet

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/javi11/nntppool/v5"
	"golang.org/x/time/rate"
)

const (
	segmentTimeout = 60 * time.Second
	maxAttempts    = 2
)

type serverClient struct {
	host      string
	pool      *nntppool.Client
	tripped   atomic.Bool
	tripErr   atomic.Pointer[error]
	status502 atomic.Int32
}

// trip stores the cause before flipping tripped so concurrent readers never observe a nil cause.
func (c *serverClient) trip(err error) {
	if c.tripErr.CompareAndSwap(nil, &err) {
		logger.Warn("usenet server circuit breaker tripped", "host", c.host, "error", err)
	}
	c.tripped.Store(true)
}

func (c *serverClient) terminal502Error() error {
	switch c.status502.Load() {
	case status502Quota:
		return nntppool.ErrQuotaExceeded
	case status502Generic:
		return nntppool.ErrServiceUnavailable
	default:
		return nil
	}
}

type segmentTask struct {
	file       int
	segIndex   int
	messageID  string
	number     int
	bytes      int64
	par2Volume bool
}

func (task segmentTask) matches(s segment) bool {
	return task.number <= 0 || s.Total == 0 || s.Part == int64(task.number)
}

type segmentResult struct {
	task     segmentTask
	seg      segment
	err      error
	hard     bool
	fatal    bool
	provider bool
}

type partRange struct {
	begin int64
	end   int64
}

type fileState struct {
	index       int
	nzb         *nzbFile
	name        string
	size        int64
	ranges      []partRange
	parts       []segment
	completed   int
	missing     int
	settled     []bool
	settledIdx  int
	partBegin     []int64
	damaged       int64
	knownSize     int64
	par2Protected bool
	monotonicOK   bool
}

func newFileState(index int, nzb *nzbFile) *fileState {
	n := len(nzb.segments)
	partBegin := make([]int64, n)
	monotonic := true
	for i := range n {
		partBegin[i] = -1
		if nzb.segments[i].number != i+1 {
			monotonic = false
		}
	}
	return &fileState{
		index:       index,
		nzb:         nzb,
		settled:     make([]bool, n),
		partBegin:   partBegin,
		monotonicOK: monotonic,
	}
}

func (st *fileState) settle(segIndex int, partBegin int64) {
	if segIndex < 0 || segIndex >= len(st.settled) {
		return
	}
	st.settled[segIndex] = true
	if partBegin >= 0 {
		st.partBegin[segIndex] = partBegin
	}
	for st.settledIdx < len(st.settled) && st.settled[st.settledIdx] {
		st.settledIdx++
	}
}

// damagedSlices returns a provable lower bound on the number of damaged PAR2 slices for this file.
func (st *fileState) damagedSlices(sliceSize int64) int64 {
	if sliceSize <= 0 || st.missing == 0 {
		return 0
	}
	if st.settledIdx == len(st.settled) {
		if st.completed > 0 && st.size > 0 {
			return uncoveredSlices(st.ranges, st.size, sliceSize)
		}
		if st.knownSize > 0 {
			return (st.knownSize + sliceSize - 1) / sliceSize
		}
		return 1
	}
	if !st.monotonicOK || st.completed == 0 {
		return 1
	}
	// Every segment before the highest settled completed part is already resolved, so gaps before its start are final.
	bound := int64(-1)
	for i := st.settledIdx - 1; i >= 0; i-- {
		if st.partBegin[i] >= 0 {
			bound = (st.partBegin[i] / sliceSize) * sliceSize
			break
		}
	}
	if bound <= 0 {
		return 1
	}
	return max(int64(1), uncoveredSlices(st.ranges, bound, sliceSize))
}

// assemblyName prefers the NZB subject name; obfuscated posts vary the yEnc name per part.
func (st *fileState) assemblyName(s segment) string {
	if st.nzb.name != "" {
		return st.nzb.name
	}
	if s.FileName != "" {
		return s.FileName
	}
	return fmt.Sprintf("file-%d.bin", st.index+1)
}

func (st *fileState) accept(s segment) error {
	name := st.assemblyName(s)
	if st.size == 0 {
		st.name = name
		st.size = s.FileSize
	} else {
		if s.FileSize != st.size {
			return fmt.Errorf("file %q part %d announces %d bytes, want %d", st.name, s.Part, s.FileSize, st.size)
		}
		// Without a subject name the per-part yEnc name is the only identity, so it must stay consistent.
		if st.nzb.name == "" && !strings.EqualFold(name, st.name) {
			return fmt.Errorf("file %q part %d names %q", st.name, s.Part, name)
		}
	}
	i := sort.Search(len(st.ranges), func(i int) bool { return st.ranges[i].begin >= s.PartBegin })
	if i > 0 && st.ranges[i-1].end > s.PartBegin {
		return fmt.Errorf("file %q part %d overlaps part ending at %d", st.name, s.Part, st.ranges[i-1].end)
	}
	if i < len(st.ranges) && s.PartBegin+s.PartSize > st.ranges[i].begin {
		return fmt.Errorf("file %q part %d overlaps part starting at %d", st.name, s.Part, st.ranges[i].begin)
	}
	st.ranges = append(st.ranges, partRange{})
	copy(st.ranges[i+1:], st.ranges[i:])
	st.ranges[i] = partRange{begin: s.PartBegin, end: s.PartBegin + s.PartSize}
	st.parts = append(st.parts, s.meta())
	return nil
}

// coverage only applies when every segment was retrieved.
func (st *fileState) coverage() error {
	if st.missing > 0 {
		return nil
	}
	pos := int64(0)
	for _, r := range st.ranges {
		if r.begin != pos {
			return fmt.Errorf("file %q part coverage breaks at byte %d", st.name, pos)
		}
		pos = r.end
	}
	if pos != st.size {
		return fmt.Errorf("file %q parts cover %d of %d bytes", st.name, pos, st.size)
	}
	return nil
}

func assembleFile(dir, partsDir string, st *fileState) (string, error) {
	out := filepath.Join(dir, st.name)
	if filepath.Dir(out) != filepath.Clean(dir) {
		return "", fmt.Errorf("unsafe output name %q", st.name)
	}
	if err := st.coverage(); err != nil {
		return "", err
	}
	tmp := filepath.Join(partsDir, "out-"+hashed(st.name)+".tmp")
	// Read-write so a complete file can be re-read for CRC verification.
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	done := false
	defer func() {
		if !done {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	for _, part := range st.parts {
		cs, ok := readSegment(partsDir, part.MessageID)
		if !ok {
			return "", fmt.Errorf("cached part %s for %q is unreadable", part.MessageID, st.name)
		}
		if _, err := f.WriteAt(cs.Data, cs.PartBegin); err != nil {
			return "", err
		}
	}
	if err := f.Truncate(st.size); err != nil {
		return "", err
	}
	if st.missing == 0 {
		if err := verifyParts(f, st); err != nil {
			return "", err
		}
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, out); err != nil {
		return "", err
	}
	done = true
	return out, nil
}

func verifyParts(f *os.File, st *fileState) error {
	buf := make([]byte, 64<<10)
	for _, part := range st.parts {
		if !part.HasCRC {
			continue
		}
		h := crc32.NewIEEE()
		if _, err := io.CopyBuffer(h, io.NewSectionReader(f, part.PartBegin, part.PartSize), buf); err != nil {
			return err
		}
		if h.Sum32() != part.CRC {
			return fmt.Errorf("assembled part %d of %q failed its CRC", part.Part, st.name)
		}
	}
	return nil
}

func worker(ctx context.Context, clients []*serverClient, limiter *rate.Limiter, partsDir string, tasks <-chan segmentTask, results chan<- segmentResult) {
	for task := range tasks {
		if ctx.Err() != nil {
			return
		}
		res := fetchSegment(ctx, clients, limiter, task)
		if res.err != nil {
			results <- res
			if res.fatal {
				return
			}
			continue
		}
		if err := writeSegment(partsDir, res.seg); err != nil {
			results <- segmentResult{task: task, err: fmt.Errorf("cache write failed: %w", err), hard: true, fatal: true}
			return
		}
		results <- segmentResult{task: task, seg: res.seg.meta()}
	}
}

// A shared limiter may wait indefinitely; socket stalls remain bounded by limitedConn.
func segmentContext(ctx context.Context, limiter *rate.Limiter) (context.Context, context.CancelFunc) {
	if limiter == nil {
		return context.WithTimeout(ctx, segmentTimeout)
	}
	return context.WithCancel(ctx)
}

// fetchSegment tries each configured host with a real BODY before concluding the article is missing.
func fetchSegment(ctx context.Context, clients []*serverClient, limiter *rate.Limiter, task segmentTask) segmentResult {
	actx, cancel := segmentContext(ctx, limiter)
	defer cancel()
	var hardErr, damagedErr, tripErr, lastErr error
	allTripped := len(clients) > 0
	for _, client := range clients {
		if client.tripped.Load() {
			if p := client.tripErr.Load(); p != nil && tripErr == nil {
				tripErr = *p
			}
			continue
		}
		if actx.Err() != nil {
			return segmentResult{task: task, err: actx.Err(), hard: true}
		}
		s, err := fetchFromHost(actx, client.pool, task)
		if err == nil {
			return segmentResult{task: task, seg: s}
		}
		// Check wire-observed 502 and concurrent breaker state before classifying generic pool errors from torn-down slots.
		if termErr := client.terminal502Error(); termErr != nil {
			client.trip(termErr)
			if tripErr == nil || errors.Is(termErr, nntppool.ErrQuotaExceeded) {
				tripErr = termErr
			}
			continue
		}
		if client.tripped.Load() {
			if p := client.tripErr.Load(); p != nil && tripErr == nil {
				tripErr = *p
			}
			continue
		}
		lastErr = err
		if serverFatalError(err) {
			client.trip(err)
			if tripErr == nil {
				tripErr = err
			}
			continue
		}
		allTripped = false
		if hardError(err) {
			hardErr = err
		} else if damagedErr == nil {
			damagedErr = err
		}
	}
	if allTripped && tripErr != nil {
		return segmentResult{task: task, err: tripErr, hard: true, fatal: true, provider: true}
	}
	if hardErr != nil {
		return segmentResult{task: task, err: hardErr, hard: true}
	}
	if damagedErr != nil {
		return segmentResult{task: task, err: damagedErr}
	}
	if lastErr == nil {
		lastErr = errors.New("usenet: no provider hosts are configured")
	}
	return segmentResult{task: task, err: lastErr}
}

func fetchFromHost(ctx context.Context, client *nntppool.Client, task segmentTask) (segment, error) {
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		s, err := fetchOnce(ctx, client, task.messageID)
		if err == nil && !task.matches(s) {
			err = fmt.Errorf("%w: expected part %d, received part %d", errBadArticle, task.number, s.Part)
		}
		if err == nil {
			return s, nil
		}
		lastErr = err
		if !retryable(err) {
			break
		}
	}
	return segment{}, lastErr
}

// errBadArticle counts as a missing segment, not a job failure.
var errBadArticle = errors.New("unusable yEnc article")

func fetchOnce(ctx context.Context, client *nntppool.Client, messageID string) (segment, error) {
	body, err := client.Fetch(ctx, nntppool.Req{MessageID: messageID})
	if err != nil {
		return segment{}, err
	}
	if body.Encoding != nntppool.EncodingYEnc {
		return segment{}, fmt.Errorf("%w: body is not yEnc", errBadArticle)
	}
	meta := body.YEnc
	s := segment{
		MessageID: messageID,
		FileName:  baseName(meta.FileName),
		FileSize:  meta.FileSize,
		Part:      meta.Part,
		Total:     meta.Total,
		PartBegin: meta.PartBegin,
		PartSize:  meta.PartSize,
		CRC:       body.CRC,
		HasCRC:    body.ExpectedCRC != 0,
		Data:      body.Bytes,
	}
	if !s.valid() {
		return segment{}, fmt.Errorf("%w: metadata or length out of bounds", errBadArticle)
	}
	return s, nil
}

func serverFatalError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, nntppool.ErrAuthRejected) || errors.Is(err, nntppool.ErrAuthRequired) ||
		errors.Is(err, nntppool.ErrQuotaExceeded) || errors.Is(err, nntppool.ErrServiceUnavailable) {
		return true
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "quota") {
		return true
	}
	// nntppool returns an unexported authResponseError on AUTHINFO rejections and matches 502/400 as ErrMaxConnections;
	// only real connection-limit replies are transient, while auth/account rejections trip the server immediately.
	if strings.Contains(msg, "nntp auth: unexpected response") {
		return !errors.Is(err, nntppool.ErrMaxConnections) || !isAuthConnectionLimit(msg)
	}
	return false
}

func isAuthConnectionLimit(msg string) bool {
	for _, word := range []string{"authentication", "login", "password", "username", "credential", "expired", "denied", "invalid", "disabled", "suspended"} {
		if strings.Contains(msg, word) {
			return false
		}
	}
	for _, word := range []string{"connection", "too many", "limit", "concurrent", "slot"} {
		if strings.Contains(msg, word) {
			return true
		}
	}
	return false
}

func retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return !errors.Is(err, nntppool.ErrArticleNotFound) &&
		!errors.Is(err, nntppool.ErrNoMessageID) &&
		!serverFatalError(err)
}

// hardError reports failures worth surfacing as a job error.
func hardError(err error) bool {
	if err == nil {
		return false
	}
	return !errors.Is(err, nntppool.ErrArticleNotFound) &&
		!errors.Is(err, nntppool.ErrCRCMismatch) &&
		!errors.Is(err, errBadArticle) &&
		!errors.Is(err, context.Canceled)
}
