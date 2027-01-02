package downloads

import (
	"context"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const stepImporting = "importing"

// step is what a worker or import is doing with a job now; it stays in memory because a restart begins the step again.
type step struct {
	name string
	// percent is nil until the step can measure its work.
	percent *int
}

func (m *Manager) stepOf(id string) step {
	m.stepsMu.Lock()
	defer m.stepsMu.Unlock()
	return m.steps[id]
}

// setStep records the step and streams it; transfer carries the job's state and transfer figures, which the step leaves as they are.
func (m *Manager) setStep(transfer events.Transfer, name string, done, total int64) {
	next := step{name: name}
	if total > 0 {
		next.percent = new(int(min(100, done*100/total)))
	}
	m.stepsMu.Lock()
	current := m.steps[transfer.ID]
	same := current.name == next.name && (current.percent == nil) == (next.percent == nil) && (next.percent == nil || *current.percent == *next.percent)
	if name == "" {
		delete(m.steps, transfer.ID)
	} else {
		m.steps[transfer.ID] = next
	}
	m.stepsMu.Unlock()
	if same {
		return
	}
	transfer.Topic, transfer.Step, transfer.StepPercent = events.Downloads, next.name, next.percent
	events.Report(transfer)
}

// Importing shows a finished Usenet download as importing, with the share of its bytes copied under the returned context; call done when the import ends.
func (m *Manager) Importing(ctx context.Context, job Job) (_ context.Context, done func()) {
	if job.ID == "" || job.Protocol != "usenet" {
		return ctx, func() {}
	}
	var copied, total int64
	for _, file := range job.Files {
		total += file.Size
	}
	transfer := events.Transfer{ID: job.ID, State: job.Status, Percent: 100}
	m.setStep(transfer, stepImporting, 0, 0)
	return library.WithCopied(ctx, func(n int64) {
		copied += n
		m.setStep(transfer, stepImporting, copied, total)
	}), func() { m.setStep(transfer, "", 0, 0) }
}
