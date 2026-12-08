package operations

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"
)

// jobRunsKept bounds the stored history of each job.
const jobRunsKept = 50

// Job is one scheduled background task that System Jobs lists and an administrator can run now.
type Job struct {
	Name     string
	Title    string
	Detail   string
	Interval time.Duration
	Run      func(context.Context) error
	// Skip lists errors meaning another pass already held the work; such passes are not recorded.
	Skip []error
}

type JobRun struct {
	Trigger    string    `json:"trigger"`
	StartedAt  time.Time `json:"startedAt"`
	DurationMS int64     `json:"durationMs"`
	Error      string    `json:"error,omitempty"`
}

type jobView struct {
	Name            string     `json:"name"`
	Title           string     `json:"title"`
	Detail          string     `json:"detail"`
	IntervalSeconds int64      `json:"intervalSeconds"`
	Running         bool       `json:"running"`
	NextRunAt       *time.Time `json:"nextRunAt,omitempty"`
	Runs            []JobRun   `json:"runs"`
}

// RegisterJobs adds jobs that run outside this package; the service registers its own backup and health jobs.
func (s *Service) RegisterJobs(jobs ...Job) {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	s.jobs = append(s.jobs, jobs...)
}

// TrackJob runs one scheduled pass of a registered job and records its outcome.
func TrackJob(name string, run func() error) error {
	if s := reporter.Load(); s != nil {
		return s.track(name, "scheduled", run)
	}
	return run()
}

func (s *Service) job(name string) (Job, bool) {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	index := slices.IndexFunc(s.jobs, func(job Job) bool { return job.Name == name })
	if index < 0 {
		return Job{}, false
	}
	return s.jobs[index], true
}

func (s *Service) track(name, trigger string, run func() error) error {
	job, _ := s.job(name)
	s.jobsMu.Lock()
	s.running[name]++
	s.jobsMu.Unlock()
	started := time.Now()
	err := run()
	duration := time.Since(started)
	s.jobsMu.Lock()
	s.running[name]--
	s.jobsMu.Unlock()
	if errors.Is(err, context.Canceled) || slices.ContainsFunc(job.Skip, func(skip error) bool { return errors.Is(err, skip) }) {
		return err
	}
	if err != nil {
		s.logger.Warn("background job failed", "job", name, "trigger", trigger, "duration_ms", duration.Milliseconds(), "error", err)
	} else if trigger == "manual" {
		s.logger.Info("background job finished", "job", name, "trigger", trigger, "duration_ms", duration.Milliseconds())
	} else {
		s.logger.Debug("background job finished", "job", name, "trigger", trigger, "duration_ms", duration.Milliseconds())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	message := ""
	if err != nil {
		message = truncate(err.Error(), 1000)
	}
	if _, dbErr := s.pool.Exec(ctx, `INSERT INTO operations_job_runs (job, trigger, started_at, duration_ms, error) VALUES (?1, ?2, ?3, ?4, ?5)`,
		name, trigger, started.UTC(), duration.Milliseconds(), message); dbErr != nil {
		s.logger.Debug("operations: job run could not be recorded", "job", name)
		return err
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM operations_job_runs WHERE job = ?1 AND id <= (
		SELECT id FROM operations_job_runs WHERE job = ?1 ORDER BY id DESC LIMIT 1 OFFSET ?2)`, name, jobRunsKept)
	return err
}

// RunJob starts one pass of a job now in the background.
func (s *Service) RunJob(name string) error {
	job, ok := s.job(name)
	if !ok {
		return ErrNotFound
	}
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	if s.maintenance.Load() {
		return s.maintenanceConflict("run jobs after it finishes")
	}
	if s.running[name] > 0 {
		return ConflictError(job.Title + " is already running")
	}
	s.running[name]++
	ctx := s.startWorkLocked()
	s.workers.Go(func() {
		defer s.finishWork()
		defer func() {
			s.jobsMu.Lock()
			s.running[name]--
			s.jobsMu.Unlock()
		}()
		_ = s.track(name, "manual", func() error { return job.Run(ctx) })
	})
	return nil
}

// pass runs one pass of the service's own background work unless a restore is running, which cancels and waits for it.
func (s *Service) pass(run func(context.Context)) bool {
	s.jobsMu.Lock()
	if s.maintenance.Load() {
		s.jobsMu.Unlock()
		return false
	}
	ctx := s.startWorkLocked()
	s.jobsMu.Unlock()
	defer s.finishWork()
	run(ctx)
	return true
}

// startWorkLocked counts one pass of work under the current batch context; a drained batch is replaced, never rejoined.
func (s *Service) startWorkLocked() context.Context {
	if s.work == 0 {
		s.workIdle = make(chan struct{})
	}
	if s.workCtx == nil || s.workCtx.Err() != nil {
		s.workCtx, s.stopWork = context.WithCancel(s.runCtx)
	}
	s.work++
	return s.workCtx
}

func (s *Service) finishWork() {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	if s.work--; s.work == 0 {
		close(s.workIdle)
	}
}

// drainWork cancels what running work has not committed and waits up to ctx for it to end, final writes included.
func (s *Service) drainWork(ctx context.Context) error {
	s.jobsMu.Lock()
	active, idle := s.work > 0, s.workIdle
	if active {
		s.stopWork()
	}
	s.jobsMu.Unlock()
	if !active {
		return nil
	}
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) jobViews(ctx context.Context) ([]jobView, error) {
	rows, err := s.pool.Query(ctx, `SELECT job, trigger, started_at, duration_ms, error FROM (
		SELECT *, row_number() OVER (PARTITION BY job ORDER BY id DESC) AS position FROM operations_job_runs) WHERE position <= 10 ORDER BY id DESC`)
	if err != nil {
		return nil, dbError("list job runs", err)
	}
	defer rows.Close()
	runs := map[string][]JobRun{}
	for rows.Next() {
		var name string
		var run JobRun
		if err := rows.Scan(&name, &run.Trigger, &run.StartedAt, &run.DurationMS, &run.Error); err != nil {
			return nil, dbError("list job runs", err)
		}
		runs[name] = append(runs[name], run)
	}
	if err := rows.Err(); err != nil {
		return nil, dbError("list job runs", err)
	}
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	views := make([]jobView, 0, len(s.jobs))
	for _, job := range s.jobs {
		view := jobView{Name: job.Name, Title: job.Title, Detail: job.Detail, Running: s.running[job.Name] > 0, Runs: runs[job.Name]}
		if view.Runs == nil {
			view.Runs = []JobRun{}
		}
		interval := job.Interval
		if job.Name == "backups" {
			config := s.backupConfigSnapshot()
			interval = time.Duration(config.IntervalHours) * time.Hour
			if !config.ScheduleEnabled {
				interval = 0
			}
		}
		view.IntervalSeconds = int64(interval.Seconds())
		if len(view.Runs) > 0 && interval > 0 {
			next := view.Runs[0].StartedAt.Add(interval)
			if next.Before(time.Now()) {
				next = time.Now()
			}
			view.NextRunAt = &next
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *Service) handleJobs(w http.ResponseWriter, r *http.Request) {
	views, err := s.jobViews(r.Context())
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Jobs []jobView `json:"jobs"`
	}{views})
}

func (s *Service) handleRunJob(w http.ResponseWriter, r *http.Request) {
	if err := s.RunJob(r.PathValue("name")); err != nil {
		s.respondError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
