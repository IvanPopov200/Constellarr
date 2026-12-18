package downloads

import (
	"context"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

// FakeFreeSpace makes every free-space check see free() until the test ends; call it before New.
func FakeFreeSpace(t *testing.T, free func() int64) {
	real := diskSpace
	diskSpace = func(string) (int64, int64, error) { return free(), 2 << 40, nil }
	t.Cleanup(func() { diskSpace = real })
}

// ReportProgress feeds updates to a job's progress writer, as a running transfer does.
func ReportProgress(m *Manager, id string, updates ...usenet.Progress) {
	p := &progressWriter{manager: m, session: &lockSession{conn: m.pool, ctx: context.Background()}, id: id}
	for _, update := range updates {
		p.report(update)
	}
}

// ClaimNext claims the next queued Usenet job as a coordinator would, returning its ID.
func ClaimNext(ctx context.Context, m *Manager) (string, error) {
	job, _, err := m.claimNext(ctx, m.pool)
	return job.ID, err
}

// SetProviderRetry shortens the first wait after a news server failure until the test ends.
func SetProviderRetry(t *testing.T, wait time.Duration) {
	real := providerRetry
	providerRetry = wait
	t.Cleanup(func() { providerRetry = real })
}
