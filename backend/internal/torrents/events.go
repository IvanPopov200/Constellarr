package torrents

import (
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

// reportProgress streams a torrent's live numbers; a seeding torrent reports only when its upload or swarm changed, so idle seeds stay quiet.
func (s *Service) reportProgress(run *jobRun, bytesDone, uploaded int64) {
	info := run.tor.Info()
	stats := run.tor.Stats()
	seeding := run.seedSeconds(time.Now())
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.paused || run.cancelled || run.completed || info == nil {
		return
	}
	figures := events.TorrentFigures{UploadBytesPerSecond: int64(run.upRate), Uploaded: uploaded,
		Peers: stats.ActivePeers + stats.PendingPeers, Seeds: stats.ConnectedSeeders}
	if run.job.Status == statusSeeding && figures == run.reported {
		return
	}
	run.reported = figures
	figures.SeedingSeconds = seeding
	transfer := events.Transfer{Topic: events.Torrents, ID: run.job.ID, State: run.job.Status,
		BytesPerSecond: int64(run.downRate), TorrentFigures: &figures}
	if total := info.TotalLength(); total > 0 {
		transfer.Percent = float64(bytesDone) * 100 / float64(total)
		if transfer.BytesPerSecond > 0 {
			transfer.RemainingSeconds = max(total-bytesDone, 0) / transfer.BytesPerSecond
		}
	}
	events.Report(transfer)
}
