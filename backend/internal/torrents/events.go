package torrents

import "github.com/IvanPopov200/Constellarr/backend/internal/events"

// reportProgress streams a downloading torrent's live numbers; seeding, stopped and metadata-less runs stay quiet.
func (s *Service) reportProgress(run *jobRun, bytesDone int64) {
	info := run.tor.Info()
	run.mu.Lock()
	id, status, rate := run.job.ID, run.job.Status, int64(run.downRate)
	quiet := run.paused || run.cancelled || run.completed || status == statusSeeding || info == nil
	run.mu.Unlock()
	if quiet {
		return
	}
	transfer := events.Transfer{Topic: events.Torrents, ID: id, State: status, BytesPerSecond: rate}
	if total := info.TotalLength(); total > 0 {
		transfer.Percent = float64(bytesDone) * 100 / float64(total)
		if rate > 0 {
			transfer.RemainingSeconds = max(total-bytesDone, 0) / rate
		}
	}
	events.Report(transfer)
}
