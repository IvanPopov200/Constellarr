package operations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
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
	damaged, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(service.backupDir(damaged.ID), backupDatabaseName), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.RunJob("sync"); err != nil {
		t.Fatalf("run job: %v", err)
	}
	if _, err := service.Restore(ctx, damaged.ID, damaged.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("restore of a damaged backup = %v; want it rejected", err)
	}
	select {
	case <-cancelled:
		t.Fatal("a rejected backup cancelled the running job")
	default:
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

// A cancelled restore leaves its unfinished job counted, while jobs started afterwards get a live context.
func TestJobsAfterACancelledRestoreStartFresh(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{AllowLiveRestore: true, MonitorInterval: time.Hour,
		Quiesce: func(context.Context) error { return nil }, Resume: func(context.Context) error { return nil }})
	cancelled, finish, started := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	release := sync.OnceFunc(func() { close(finish) })
	t.Cleanup(release)
	service.RegisterJobs(Job{Name: "held", Title: "Held", Run: func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			close(cancelled)
		case <-finish:
		}
		<-finish
		return nil
	}}, Job{Name: "fresh", Title: "Fresh", Run: func(ctx context.Context) error { started <- ctx.Err(); return nil }})
	backup, err := service.CreateBackup(context.Background(), "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if err := service.RunJob("held"); err != nil {
		t.Fatalf("run job: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	restored := make(chan error, 1)
	go func() { _, err := service.Restore(ctx, backup.ID, backup.ID); restored <- err }()
	<-cancelled
	cancel()
	if err := <-restored; err == nil {
		t.Fatal("a cancelled restore must fail")
	}
	if err := service.RunJob("fresh"); err != nil {
		t.Fatalf("a job after the cancelled restore: %v", err)
	}
	if err := <-started; err != nil {
		t.Fatalf("a job after the cancelled restore started with %v", err)
	}
	go func() { _, err := service.Restore(context.Background(), backup.ID, backup.ID); restored <- err }()
	select {
	case err := <-restored:
		t.Fatalf("the next restore did not wait for the job the cancelled one left running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-restored; err != nil {
		t.Fatalf("restore: %v", err)
	}
}

// A backup swapped for another valid snapshot while the restore drains still restores the bytes that were verified.
func TestRestoreAppliesTheBytesItVerified(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	service := newTestService(t, pool, Options{AllowLiveRestore: true, MonitorInterval: time.Hour,
		Quiesce: func(context.Context) error { return nil }, Resume: func(context.Context) error { return nil }})
	if _, err := pool.Exec(ctx, `CREATE TABLE restore_probe (id TEXT PRIMARY KEY); INSERT INTO restore_probe (id) VALUES ('verified')`); err != nil {
		t.Fatal(err)
	}
	verified, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE restore_probe SET id = 'swapped'`); err != nil {
		t.Fatal(err)
	}
	swapped, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	service.RegisterJobs(Job{Name: "swap", Title: "Swap", Run: func(ctx context.Context) error {
		<-ctx.Done()
		return os.Rename(filepath.Join(service.backupDir(swapped.ID), backupDatabaseName), filepath.Join(service.backupDir(verified.ID), backupDatabaseName))
	}})
	if err := service.RunJob("swap"); err != nil {
		t.Fatalf("run job: %v", err)
	}
	if _, err := service.Restore(ctx, verified.ID, verified.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	var probe string
	if err := pool.QueryRow(ctx, `SELECT id FROM restore_probe`).Scan(&probe); err != nil || probe != "verified" {
		t.Fatalf("restored probe = %q, %v; want the verified snapshot", probe, err)
	}
}

// A backup job waiting on a held maintenance lock is cancelled, and the restore gives up within its bound instead of queueing behind it.
func TestRestoreBoundsABackupHoldingItsLocks(t *testing.T) {
	pool := testPool(t, true)
	service := newTestService(t, pool, Options{AllowLiveRestore: true, MonitorInterval: time.Hour,
		Quiesce: func(context.Context) error { return nil }, Resume: func(context.Context) error { return nil }})
	backup, err := service.CreateBackup(context.Background(), "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	unlock, held, err := db.TryLock(context.Background(), pool, "maintenance")
	if err != nil || !held {
		t.Fatalf("hold the maintenance lock: %v", err)
	}
	t.Cleanup(unlock)
	if err := service.RunJob("backups"); err != nil {
		t.Fatalf("run backup job: %v", err)
	}
	for service.backupMu.TryLock() {
		service.backupMu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	restored := make(chan error, 1)
	go func() { _, err := service.Restore(ctx, backup.ID, backup.ID); restored <- err }()
	select {
	case err := <-restored:
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("restore behind a held maintenance lock = %v; want a conflict", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the restore waited past its bound for the backup job")
	}
	if err := service.RunJob("health"); err != nil {
		t.Fatalf("a job after the bounded restore: %v", err)
	}
}

// A restore cancels the service's own update check and alert delivery and waits for them before replacing the database.
func TestRestoreDrainsScheduledWork(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	answer := make(chan struct{})
	held := func() (*httptest.Server, chan struct{}, chan struct{}) {
		requested, cancelled := make(chan struct{}), make(chan struct{})
		seen, gone := sync.OnceFunc(func() { close(requested) }), sync.OnceFunc(func() { close(cancelled) })
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The server only notices a client hang-up once the body is read.
			_, _ = io.Copy(io.Discard, r.Body)
			seen()
			select {
			case <-r.Context().Done():
				gone()
			case <-answer:
				_, _ = w.Write([]byte("[]"))
			}
		}))
		t.Cleanup(server.Close)
		return server, requested, cancelled
	}
	github, checking, checkCancelled := held()
	endpoint, delivering, deliveryCancelled := held()
	t.Cleanup(sync.OnceFunc(func() { close(answer) }))
	service := newTestService(t, pool, Options{AllowLiveRestore: true, MonitorInterval: time.Hour, ReleasesURL: github.URL,
		Quiesce: func(context.Context) error {
			deadline := time.After(5 * time.Second)
			for _, cancelled := range []chan struct{}{checkCancelled, deliveryCancelled} {
				select {
				case <-cancelled:
				case <-deadline:
					t.Error("automation was quiesced while the update check or alert delivery still ran")
				}
			}
			return nil
		},
		Resume: func(context.Context) error { return nil }})
	config := defaultWebhook()
	config.Enabled, config.URL = true, endpoint.URL
	service.webhook = config
	if _, err := pool.Exec(ctx, `INSERT INTO operations_alert_events (id, name, firing, severity) VALUES (1, 'saved-alert', 1, 'warning')`); err != nil {
		t.Fatal(err)
	}
	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	service.Start(ctx)
	service.notify <- alertEvent{id: 1, name: "live-alert", firing: true, severity: "warning"}
	for _, requested := range []chan struct{}{checking, delivering} {
		select {
		case <-requested:
		case <-time.After(5 * time.Second):
			t.Fatal("the update check or alert delivery did not start")
		}
	}
	if _, err := service.Restore(ctx, backup.ID, backup.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	var runs, notified int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations_job_runs WHERE job = 'updates'),
		(SELECT count(*) FROM operations_alert_events WHERE notified_at IS NOT NULL)`).Scan(&runs, &notified); err != nil || runs != 0 || notified != 0 {
		t.Fatalf("restored database has %d update runs and %d notified alerts (%v); want neither", runs, notified, err)
	}
}

// Alerts queued during a restore wait for it: a failed restore delivers them, a committed one drops those naming replaced rows.
func TestQueuedAlertsWaitOutARestore(t *testing.T) {
	pool := testPool(t, true)
	ctx := context.Background()
	delivered := make(chan string, 16)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body alertNotification
		_ = json.NewDecoder(r.Body).Decode(&body)
		delivered <- body.Alert
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(endpoint.Close)
	var service *Service
	var held string
	var quiesceErr error
	queue := func(name string, id int64) {
		service.notify <- alertEvent{id: id, name: name, firing: true, severity: "warning", restores: service.restores.Load()}
	}
	service = newTestService(t, pool, Options{AllowLiveRestore: true, MonitorInterval: time.Hour, ReleasesURL: "http://127.0.0.1:1/",
		Quiesce: func(context.Context) error { queue(held, 1); return quiesceErr },
		Resume:  func(context.Context) error { return nil }})
	config := defaultWebhook()
	config.Enabled, config.URL = true, endpoint.URL
	body, _ := json.Marshal(config)
	if err := service.saveConfigData(ctx, "webhook", body); err != nil {
		t.Fatal(err)
	}
	service.webhook = config
	if _, err := pool.Exec(ctx, `INSERT INTO operations_alert_events (id, name, firing, severity) VALUES (1, 'saved-alert', 1, 'warning')`); err != nil {
		t.Fatal(err)
	}
	backup, err := service.CreateBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	service.Start(ctx)
	await := func(want string) {
		t.Helper()
		for {
			select {
			case name := <-delivered:
				if name == "stale-alert" {
					t.Fatal("an alert whose row a committed restore replaced was delivered")
				}
				if name == want {
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s was not delivered", want)
			}
		}
	}
	notified := func() (notified bool) {
		if err := pool.QueryRow(ctx, `SELECT notified_at IS NOT NULL FROM operations_alert_events WHERE id = 1`).Scan(&notified); err != nil {
			t.Fatal(err)
		}
		return notified
	}

	held, quiesceErr = "kept-alert", errors.New("a worker is stuck")
	if _, err := service.Restore(ctx, backup.ID, backup.ID); err == nil {
		t.Fatal("a restore whose quiesce fails must fail")
	}
	await("kept-alert")
	for deadline := time.Now().Add(5 * time.Second); !notified() && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if !notified() {
		t.Fatal("the alert kept through a failed restore was not recorded as notified")
	}

	held, quiesceErr = "stale-alert", nil
	if _, err := service.Restore(ctx, backup.ID, backup.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	queue("fresh-alert", 0)
	await("fresh-alert")
	if notified() {
		t.Fatal("a pre-restore alert marked the restored row as notified")
	}
}
