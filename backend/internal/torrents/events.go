package torrents

import (
	"time"

	"github.com/anacrolix/torrent"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

// seedFigures are what a seeding report must change; peers still being discovered do not count.
type seedFigures struct {
	uploaded     int64
	uploading    bool
	peers, seeds int
}

// reportProgress streams a torrent's live numbers; a seeding torrent reports only when its upload or connected swarm changed, at most every seedReportInterval.
func (s *Service) reportProgress(run *jobRun, stats torrent.TorrentStats, bytesDone, uploaded int64) {
	info := run.tor.Info()
	run.mu.Lock()
	if run.paused || run.cancelled || run.completed || info == nil {
		run.mu.Unlock()
		return
	}
	id, status, downRate, upRate := run.job.ID, run.job.Status, int64(run.downRate), int64(run.upRate)
	if status == statusSeeding {
		now := time.Now()
		seen := seedFigures{uploaded, upRate > 0, stats.ActivePeers, stats.ConnectedSeeders}
		if seen == run.seedReported || now.Sub(run.seedReportedAt) < seedReportInterval {
			run.mu.Unlock()
			return
		}
		run.seedReported, run.seedReportedAt = seen, now
	}
	run.mu.Unlock()
	transfer := events.Transfer{Topic: events.Torrents, ID: id, State: status, BytesPerSecond: downRate,
		TorrentFigures: &events.TorrentFigures{UploadBytesPerSecond: upRate, Uploaded: uploaded,
			Peers: stats.ActivePeers + stats.PendingPeers, Seeds: stats.ConnectedSeeders, SeedingSeconds: run.seedSeconds(time.Now())}}
	if total := info.TotalLength(); total > 0 {
		transfer.Percent = float64(bytesDone) * 100 / float64(total)
		if downRate > 0 {
			transfer.RemainingSeconds = max(total-bytesDone, 0) / downRate
		}
	}
	events.Report(transfer)
}
