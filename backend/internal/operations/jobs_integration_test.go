package operations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// Scheduled and manual runs are recorded with their errors, pruned per job, and survive a restart.
func TestJobsRecordRunsAndRunOnDemand(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{MonitorInterval: time.Hour})
	busy := errors.New("already syncing")
	release := make(chan struct{})
	service.RegisterJobs(Job{Name: "sample", Title: "Sample job", Interval: time.Minute, Skip: []error{busy},
		Run: func(context.Context) error { <-release; return errors.New("indexer timed out") }})
	reporter.Store(service)
	t.Cleanup(func() { reporter.CompareAndSwap(service, nil) })

	for range jobRunsKept + 5 {
		_ = TrackJob("sample", func() error { return nil })
	}
	_ = TrackJob("sample", func() error { return busy })
	if err := TrackJob("sample", func() error { return errors.New("RSS sync failed") }); err == nil {
		t.Fatal("TrackJob must return the run's error")
	}
	var stored int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM operations_job_runs WHERE job = 'sample'`).Scan(&stored); err != nil || stored != jobRunsKept {
		t.Fatalf("stored runs = %d, %v; want %d", stored, err, jobRunsKept)
	}

	mux := http.NewServeMux()
	service.Register(mux)
	post := func(name string) int {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/operations/jobs/"+name+"/run", nil))
		return response.Code
	}
	if code := post("missing"); code != http.StatusNotFound {
		t.Fatalf("unknown job status = %d", code)
	}
	if code := post("sample"); code != http.StatusAccepted {
		t.Fatalf("run now status = %d", code)
	}
	if code := post("sample"); code != http.StatusConflict {
		t.Fatalf("second run now while running = %d", code)
	}
	if job := findJob(t, mux, "sample"); !job.Running {
		t.Fatalf("job should be running: %+v", job)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for findJob(t, mux, "sample").Running && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	restarted := newTestService(t, pool, Options{MonitorInterval: time.Hour})
	restarted.RegisterJobs(Job{Name: "sample", Title: "Sample job", Interval: time.Minute})
	mux = http.NewServeMux()
	restarted.Register(mux)
	job := findJob(t, mux, "sample")
	if len(job.Runs) != 10 || job.Runs[0].Trigger != "manual" || job.Runs[0].Error != "indexer timed out" || job.Runs[1].Error != "RSS sync failed" || job.Runs[2].Error != "" {
		t.Fatalf("runs after restart = %+v", job.Runs)
	}
	if job.IntervalSeconds != 60 || job.NextRunAt == nil || job.NextRunAt.Sub(job.Runs[0].StartedAt) != time.Minute {
		t.Fatalf("schedule = %d seconds, next %v", job.IntervalSeconds, job.NextRunAt)
	}
	if backups := findJob(t, mux, "backups"); backups.IntervalSeconds != 0 || backups.NextRunAt != nil {
		t.Fatalf("disabled backup schedule = %+v", backups)
	}
}

func findJob(t *testing.T, mux *http.ServeMux, name string) jobView {
	t.Helper()
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/operations/jobs", nil))
	var body struct{ Jobs []jobView }
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("jobs response: %v (%s)", err, response.Body.String())
	}
	for _, job := range body.Jobs {
		if job.Name == name {
			return job
		}
	}
	t.Fatalf("job %q is not listed: %s", name, response.Body.String())
	return jobView{}
}

// A restore refuses new jobs, cancels a running job's uncommitted work and waits for the rest before replacing the database.
func TestRestoreWaitsForRunningJobs(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	var quiesceErr error
	quiesced := make(chan struct{}, 2)
	service := newTestService(t, pool, Options{AllowLiveRestore: true, MonitorInterval: time.Hour,
		Quiesce: func(context.Context) error { quiesced <- struct{}{}; return quiesceErr },
		Resume:  func(context.Context) error { return nil }})
	cancelled, finish := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	t.Cleanup(release)
	service.RegisterJobs(Job{Name: "sync", Title: "Library sync", Run: func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			close(cancelled)
		case <-finish:
		}
		<-finish
		_, err := pool.Exec(context.WithoutCancel(ctx), `INSERT INTO operations_job_runs (job, trigger, started_at, duration_ms) VALUES ('committed', 'manual', ?1, 0)`, time.Now().UTC())
		return err
	}}, Job{Name: "noop", Title: "No-op", Run: func(context.Context) error { return nil }})
	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if err := service.RunJob("sync"); err != nil {
		t.Fatalf("run job: %v", err)
	}

	restored := make(chan error, 1)
	go func() { _, err := service.Restore(ctx, backup.ID, backup.ID); restored <- err }()
	select {
	case <-cancelled:
	case err := <-restored:
		t.Fatalf("restore finished while a job was running: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the restore did not cancel the running job")
	}
	if err := service.RunJob("noop"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a job started during a restore = %v; want a conflict", err)
	}
	select {
	case <-quiesced:
		t.Fatal("automation was quiesced before the running job finished")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-restored; err != nil {
		t.Fatalf("restore: %v", err)
	}
	var committed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM operations_job_runs WHERE job = 'committed'`).Scan(&committed); err != nil || committed != 0 {
		t.Fatalf("the job's write = %d, %v; want it replaced by the restore", committed, err)
	}
	if err := service.RunJob("noop"); err != nil {
		t.Fatalf("a job after the restore: %v", err)
	}

	quiesceErr = errors.New("a worker is stuck")
	if _, err := service.Restore(ctx, backup.ID, backup.ID); err == nil {
		t.Fatal("a restore whose quiesce fails must fail")
	}
	if err := service.RunJob("noop"); err != nil {
		t.Fatalf("a job after a failed restore: %v", err)
	}
}
