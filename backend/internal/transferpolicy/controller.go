package transferpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

var errDatabase = errors.New("transferpolicy: database operation failed")

// burstBytes is the shared limiter burst; 1 MiB matches torrent read chunks and keeps limit changes responsive.
const burstBytes = 1 << 20

type Controller struct {
	pool    *db.Pool
	limiter *rate.Limiter

	// writeMu serializes persistence so SetPaused cannot overwrite a concurrent Update.
	writeMu sync.Mutex

	mu        sync.Mutex
	cfg       Config
	gen       uint64
	effective Effective
	nextAt    time.Time
	nextGen   uint64
	nextValid bool
	hold      string

	now func() time.Time
}

type querier interface {
	Exec(context.Context, string, ...any) (db.CommandTag, error)
	QueryRow(context.Context, string, ...any) db.Row
}

// New loads the saved policy; downloads migrations must have created the policy table.
func New(ctx context.Context, pool *db.Pool) (*Controller, error) {
	if pool == nil {
		return nil, errors.New("transferpolicy: a database pool is required")
	}
	cfg, err := loadConfig(ctx, pool)
	if err != nil {
		return nil, err
	}
	c := &Controller{
		pool: pool, limiter: rate.NewLimiter(rate.Inf, burstBytes), cfg: cfg, now: time.Now,
	}
	c.refresh(c.now())
	return c, nil
}

func (c *Controller) Snapshot() Snapshot {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked(now)
	eff := c.effective
	if eff.NextChange != nil {
		next := *eff.NextChange
		eff.NextChange = &next
	}
	return Snapshot{Config: cloneConfig(c.cfg), Effective: eff}
}

func (c *Controller) Update(ctx context.Context, cfg Config) (Snapshot, error) {
	next, err := validate(cfg)
	if err != nil {
		return Snapshot{}, err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	stored, err := c.updateStored(ctx, func(current *Config) { *current = next })
	if err != nil {
		return Snapshot{}, err
	}
	c.apply(stored)
	return c.Snapshot(), nil
}

// SetPaused flips only the manual pause flag, leaving the stored schedule intact.
func (c *Controller) SetPaused(ctx context.Context, paused bool) (Snapshot, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	stored, err := c.updateStored(ctx, func(cfg *Config) { cfg.Paused = paused })
	if err != nil {
		return Snapshot{}, err
	}
	c.apply(stored)
	return c.Snapshot(), nil
}

func (c *Controller) Run(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		c.refresh(c.now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Hold pauses transfers for a runtime reason, such as low disk space, until called with an empty reason.
func (c *Controller) Hold(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hold = reason
	c.refreshLocked(c.now())
}

// Limiter returns the process-wide limiter; the pointer is stable and its rate is never zero.
func (c *Controller) Limiter() *rate.Limiter { return c.limiter }

// Allowed reports whether transfers may run at the current clock without waiting for the ticker.
func (c *Controller) Allowed() bool {
	c.mu.Lock()
	cfg, hold := c.cfg, c.hold
	c.mu.Unlock()
	return hold == "" && !decide(cfg, c.now(), nil).paused
}

func (c *Controller) apply(cfg Config) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg, c.gen, c.nextValid = cfg, c.gen+1, false
	c.refreshLocked(now)
}

func (c *Controller) refresh(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked(now)
}

// refreshLocked recomputes the effect and reuses the cached next change until it passes.
func (c *Controller) refreshLocked(now time.Time) {
	if !c.nextValid || c.nextGen != c.gen || (!c.nextAt.IsZero() && !now.Before(c.nextAt)) {
		c.nextAt = time.Time{}
		if next, ok := nextChangeAt(c.cfg, now); ok {
			c.nextAt = next
		}
		c.nextValid, c.nextGen = true, c.gen
	}
	eff := evaluate(c.cfg, now, nil)
	if c.hold != "" {
		eff.Paused, eff.Held, eff.Reason = true, true, c.hold
	}
	if !c.nextAt.IsZero() {
		next := c.nextAt
		eff.NextChange = &next
	}
	if eff.Paused != c.effective.Paused || eff.LimitBytesPerSecond != c.effective.LimitBytesPerSecond {
		applyLimiter(c.limiter, eff)
	}
	// The first evaluation has no earlier state to report a change from; a resolved reason is never empty.
	if c.effective.Reason != "" && (eff.Paused != c.effective.Paused || eff.Reason != c.effective.Reason ||
		eff.LimitBytesPerSecond != c.effective.LimitBytesPerSecond || eff.Held != c.effective.Held) {
		events.Publish(events.Downloads, "")
	}
	c.effective = eff
	trimSavings(c.limiter, time.Now())
}

// trimSavings keeps an idle capped limiter to one second of savings; shrinking the burst instead would panic torrent reads in flight.
func trimSavings(limiter *rate.Limiter, now time.Time) {
	if limit := limiter.Limit(); limit != rate.Inf {
		if excess := int(limiter.TokensAt(now) - float64(limit)); excess > 0 {
			limiter.AllowN(now, excess)
		}
	}
}

// applyLimiter maps the effect onto the shared limiter; a pause keeps the last usable rate.
func applyLimiter(limiter *rate.Limiter, eff Effective) {
	if eff.Paused {
		// The pause is enforced by Allowed() plus stopping or holding runs.
		return
	}
	if eff.LimitBytesPerSecond > 0 {
		now := time.Now()
		limiter.SetLimitAt(now, rate.Limit(eff.LimitBytesPerSecond))
		// A new cap starts empty, so tokens saved up while unlimited or paused cannot pass at line speed.
		limiter.AllowN(now, int(limiter.TokensAt(now)))
		return
	}
	limiter.SetLimit(rate.Inf)
}

func (c *Controller) updateStored(ctx context.Context, mutate func(*Config)) (Config, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return Config{}, dbError("save policy", err)
	}
	// The write transaction serializes policy edits across processes.
	defer tx.Rollback(ctx)
	cfg, err := loadConfig(ctx, tx)
	if err != nil {
		return Config{}, err
	}
	mutate(&cfg)
	cfg = normalize(cfg)
	if err := saveConfig(ctx, tx, cfg); err != nil {
		return Config{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Config{}, dbError("save policy", err)
	}
	return cfg, nil
}

func loadConfig(ctx context.Context, q querier) (Config, error) {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT config FROM download_policy WHERE id`).Scan(&raw)
	if errors.Is(err, db.ErrNoRows) {
		return Default(), nil
	}
	if err != nil {
		return Config{}, dbError("load policy", err)
	}
	cfg := Default()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, errors.New("transferpolicy: saved policy is invalid")
	}
	return normalize(cfg), nil
}

func saveConfig(ctx context.Context, q querier, cfg Config) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return errors.New("transferpolicy: policy could not be encoded")
	}
	_, err = q.Exec(ctx,
		`INSERT INTO download_policy (id, config, updated_at) VALUES (1, ?1, `+db.Now+`)
		 ON CONFLICT (id) DO UPDATE SET config = EXCLUDED.config, updated_at = EXCLUDED.updated_at`, string(raw))
	if err != nil {
		return dbError("save policy", err)
	}
	return nil
}

func dbError(op string, _ error) error {
	return fmt.Errorf("transferpolicy: %s: %w", op, errDatabase)
}

func cloneConfig(cfg Config) Config {
	clone := cfg
	clone.Windows = make([]Window, len(cfg.Windows))
	for i, window := range cfg.Windows {
		clone.Windows[i] = window
		clone.Windows[i].Days = append([]int{}, window.Days...)
	}
	return clone
}
