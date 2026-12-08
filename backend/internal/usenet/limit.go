package usenet

import (
	"bytes"
	"context"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

const limitReadChunk = 16 << 10

type limitedConn struct {
	net.Conn
	limiter      *rate.Limiter
	waitCtx      context.Context
	cancel       context.CancelFunc
	stopClose    func() bool
	closed       atomic.Bool
	debt         int
	payloadDebt  int
	body         bodyTracker
	stallTimeout time.Duration
	// paid counts article payload bytes the limiter let through for the job that owns this connection.
	paid *atomic.Int64

	mu            sync.Mutex
	deadline      time.Time
	deadlineSet   time.Time
	writeDeadline time.Time
	credit        time.Duration
	forced        bool
}

func newLimitedConn(ctx context.Context, conn net.Conn, limiter *rate.Limiter) *limitedConn {
	waitCtx, cancel := context.WithCancel(ctx)
	c := &limitedConn{Conn: conn, limiter: limiter, waitCtx: waitCtx, cancel: cancel, stallTimeout: providerStallTimeout}
	c.stopClose = context.AfterFunc(waitCtx, func() { _ = conn.Close() })
	return c
}

func (c *limitedConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	start := time.Now()
	if err := c.payDebt(); err != nil {
		return 0, err
	}
	c.mu.Lock()
	if c.forced {
		c.mu.Unlock()
		return 0, os.ErrDeadlineExceeded
	}
	// Token waits do not spend the pool's network progress budget.
	if !c.deadline.IsZero() {
		if c.deadlineSet.After(start) {
			start = c.deadlineSet
		}
		c.credit += time.Since(start)
	}
	err := c.Conn.SetReadDeadline(c.readDeadline(time.Now()))
	c.mu.Unlock()
	if err != nil {
		return 0, err
	}
	size := min(len(p), limitReadChunk)
	if limit := c.limiter.Limit(); limit > 0 && limit < rate.Limit(size)/10 {
		size = max(1, int(limit*10))
	}
	if burst := c.limiter.Burst(); burst > 0 {
		size = min(size, burst)
	}
	n, err := c.Conn.Read(p[:size])
	c.debt += n
	if c.paid != nil && n > 0 {
		c.payloadDebt += c.body.observe(p[:n])
	}
	return n, err
}

func (c *limitedConn) payDebt() error {
	for c.debt > 0 {
		if err := c.waitCtx.Err(); err != nil {
			if c.closed.Load() {
				return net.ErrClosed
			}
			return err
		}
		c.mu.Lock()
		forced := c.forced
		c.mu.Unlock()
		if forced {
			return os.ErrDeadlineExceeded
		}
		count := min(c.debt, c.limiter.Burst())
		limit := c.limiter.Limit()
		// Short token payments respond to live rate changes without stale reservations.
		if limit > 0 && limit < rate.Limit(count)*10 {
			count = min(count, max(1, int(limit/10)))
		}
		if count > 0 && limit > 0 && c.limiter.AllowN(time.Now(), count) {
			c.debt -= count
			if c.paid != nil && c.payloadDebt > 0 {
				paid := min(count, c.payloadDebt)
				c.payloadDebt -= paid
				c.paid.Add(int64(paid))
			}
			continue
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-c.waitCtx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return nil
}

func (c *limitedConn) readDeadline(now time.Time) time.Time {
	target := now.Add(c.stallTimeout)
	if !c.deadline.IsZero() {
		if requested := c.deadline.Add(c.credit); requested.Before(target) {
			target = requested
		}
	}
	return target
}

func (c *limitedConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if !t.Equal(c.deadline) {
		c.credit, c.deadlineSet = 0, now
	}
	c.deadline, c.forced = t, !t.IsZero() && !t.After(now)
	if c.forced {
		c.credit = 0
	}
	return c.Conn.SetReadDeadline(c.readDeadline(now))
}

func (c *limitedConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeDeadline = t
	if bound := time.Now().Add(c.stallTimeout); t.IsZero() || bound.Before(t) {
		t = bound
	}
	return c.Conn.SetWriteDeadline(t)
}

func (c *limitedConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	target := time.Now().Add(c.stallTimeout)
	if !c.writeDeadline.IsZero() && c.writeDeadline.Before(target) {
		target = c.writeDeadline
	}
	err := c.Conn.SetWriteDeadline(target)
	c.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

func (c *limitedConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *limitedConn) Close() error {
	c.closed.Store(true)
	c.stopClose()
	c.cancel()
	return c.Conn.Close()
}

const (
	status502Generic int32 = 1
	status502Quota   int32 = 2
)

// bodyTracker counts bytes inside NNTP multi-line 222/220 article bodies and flags post-auth 502 responses before nntppool removes the provider.
type bodyTracker struct {
	needsAuth bool
	ready     bool
	inBody    bool
	in502     bool
	quotaPos  int
	lineLen   int
	lineHead  [4]byte
	status502 *atomic.Int32
}

func (b *bodyTracker) record502(level int32) {
	if b.status502 == nil {
		return
	}
	for {
		cur := b.status502.Load()
		if cur >= level {
			return
		}
		if b.status502.CompareAndSwap(cur, level) {
			return
		}
	}
}

func (b *bodyTracker) observe(data []byte) int {
	payload := 0
	for len(data) > 0 {
		if b.inBody && b.lineLen > 2 {
			if nl := bytes.IndexByte(data, '\n'); nl >= 0 {
				payload += nl + 1
				data = data[nl+1:]
				b.lineLen = 0
				continue
			}
			payload += len(data)
			b.lineLen += len(data)
			return payload
		}
		c := data[0]
		data = data[1:]
		if b.inBody {
			if c == '\n' {
				isTerm := (b.lineLen == 1 && b.lineHead[0] == '.') || (b.lineLen == 2 && b.lineHead[0] == '.' && b.lineHead[1] == '\r')
				b.lineLen = 0
				if isTerm {
					b.inBody = false
					continue
				}
				payload++
				continue
			}
			if b.lineLen < 3 {
				b.lineHead[b.lineLen] = c
			}
			b.lineLen++
			payload++
			continue
		}
		if c == '\n' {
			if b.lineLen >= 3 {
				sep := b.lineLen == 3 || b.lineHead[3] == ' ' || b.lineHead[3] == '\r' || b.lineHead[3] == '\t'
				if sep {
					switch {
					case b.lineHead[0] == '2' && b.lineHead[1] == '2' && (b.lineHead[2] == '2' || b.lineHead[2] == '0'):
						b.inBody = true
					case !b.needsAuth && b.lineHead[0] == '2' && b.lineHead[1] == '0' && (b.lineHead[2] == '0' || b.lineHead[2] == '1'):
						b.ready = true
					case b.needsAuth && b.lineHead[0] == '2' && b.lineHead[1] == '8' && b.lineHead[2] == '1':
						b.ready = true
					case b.ready && b.lineHead[0] == '5' && b.lineHead[1] == '0' && b.lineHead[2] == '2':
						b.record502(status502Generic)
					}
				}
			}
			b.lineLen, b.in502, b.quotaPos = 0, false, 0
			continue
		}
		if b.lineLen < 4 {
			b.lineHead[b.lineLen] = c
			if b.lineLen == 3 && b.ready && b.lineHead[0] == '5' && b.lineHead[1] == '0' && b.lineHead[2] == '2' && (c == ' ' || c == '\t') {
				b.in502 = true
			}
		} else if b.in502 && b.quotaPos < len("quota") {
			lc := c
			if lc >= 'A' && lc <= 'Z' {
				lc += 'a' - 'A'
			}
			if lc == "quota"[b.quotaPos] {
				b.quotaPos++
				if b.quotaPos == len("quota") {
					b.record502(status502Quota)
				}
			} else if lc == 'q' {
				b.quotaPos = 1
			} else {
				b.quotaPos = 0
			}
		}
		b.lineLen++
	}
	return payload
}

type observeConn struct {
	net.Conn
	body bodyTracker
}

func (c *observeConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.body.observe(p[:n])
	}
	return n, err
}

const meterWindow = 5 * time.Second

// meter turns a job's paid bytes into its speed over about the last meterWindow; only the coordinator calls rate.
type meter struct {
	paid    atomic.Int64
	samples []meterSample
}

type meterSample struct {
	at    time.Time
	bytes int64
}

func (m *meter) rate(now time.Time) int64 {
	m.samples = append(m.samples, meterSample{now, m.paid.Load()})
	for len(m.samples) > 2 && now.Sub(m.samples[1].at) >= meterWindow {
		m.samples = m.samples[1:]
	}
	first, last := m.samples[0], m.samples[len(m.samples)-1]
	if elapsed := last.at.Sub(first.at).Seconds(); elapsed > 0 {
		return int64(float64(last.bytes-first.bytes) / elapsed)
	}
	return 0
}
