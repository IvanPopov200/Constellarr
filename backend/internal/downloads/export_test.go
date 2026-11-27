package downloads

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

// FakeFreeSpace makes every free-space check see free() until the test ends; call it before New.
func FakeFreeSpace(t *testing.T, free func() int64) {
	real := diskSpace
	diskSpace = func(string) (int64, int64, error) { return free(), 2 << 40, nil }
	t.Cleanup(func() { diskSpace = real })
}

// ReportProgress feeds updates to a job's progress writer on conn, as a running transfer does.
func ReportProgress(m *Manager, conn *pgxpool.Conn, id string, updates ...usenet.Progress) {
	p := &progressWriter{manager: m, session: &lockSession{manager: m, conn: conn, ctx: context.Background()}, id: id}
	for _, update := range updates {
		p.report(update)
	}
}
