package downloads

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
)

const TorrentPrefix = "torrent_"

type TorrentSource interface {
	Search(context.Context, string) ([]indexer.Release, error)
	Add(context.Context, string, string) (Job, error)
	Get(context.Context, string) (Job, error)
	Retry(context.Context, string) (Job, error)
	Pause(context.Context, string) (Job, error)
	Resume(context.Context, string) (Job, error)
	Cancel(context.Context, string) (Job, error)
	OutputDirectory(string) (string, error)
}

func (m *Manager) SetTorrents(source TorrentSource) {
	m.configMu.Lock()
	defer m.configMu.Unlock()
	m.torrents = source
}

func (m *Manager) torrentSource() TorrentSource {
	m.configMu.RLock()
	defer m.configMu.RUnlock()
	return m.torrents
}

func (m *Manager) SearchTorrents(ctx context.Context, query string) ([]indexer.Release, error) {
	if source := m.torrentSource(); source != nil {
		return source.Search(ctx, query)
	}
	return nil, ErrNotConfigured
}

// torrentFeed is a torrent source that polls its indexers' RSS feeds.
type torrentFeed interface {
	Feed(context.Context) ([]indexer.Release, error)
}

// torrentRejecter stops a torrent and marks it failed so its release is blocklisted.
type torrentRejecter interface {
	Reject(context.Context, string) (Job, error)
}

// rssMedia adds the torrent indexers' recent releases to the Usenet RSS feed.
func (m *Manager) rssMedia(ctx context.Context, usenet func() ([]indexer.Release, error)) ([]indexer.Release, error) {
	feed, ok := m.torrentSource().(torrentFeed)
	if !ok {
		items, err := usenet()
		return labelProtocol(items, "usenet"), err
	}
	return m.withTorrents(ctx, usenet, func() ([]indexer.Release, error) { return feed.Feed(ctx) })
}

func (m *Manager) searchMedia(ctx context.Context, query string, usenet func() ([]indexer.Release, error)) ([]indexer.Release, error) {
	source := m.torrentSource()
	if source == nil {
		items, err := usenet()
		return m.remember(labelProtocol(items, "usenet")), err
	}
	items, err := m.withTorrents(ctx, usenet, func() ([]indexer.Release, error) { return source.Search(ctx, query) })
	return m.remember(items), err
}

// foundFor stays shorter than the torrent service keeps its results, so a found torrent can still be added.
const foundFor = 10 * time.Minute

type foundRelease struct {
	release indexer.Release
	at      time.Time
}

func (m *Manager) remember(items []indexer.Release) []indexer.Release {
	m.foundMu.Lock()
	defer m.foundMu.Unlock()
	if m.found == nil {
		m.found = map[string]foundRelease{}
	}
	now := time.Now()
	maps.DeleteFunc(m.found, func(_ string, item foundRelease) bool { return now.Sub(item.at) > foundFor })
	for _, item := range items {
		m.found[item.ID] = foundRelease{item, now}
	}
	return items
}

// Found returns a release from a recent movie or TV search, or nil, so grabbing it by hand does not page through every indexer again.
func (m *Manager) Found(id string) *indexer.Release {
	m.foundMu.Lock()
	defer m.foundMu.Unlock()
	if item, ok := m.found[id]; ok && time.Since(item.at) <= foundFor {
		return &item.release
	}
	return nil
}

func (m *Manager) withTorrents(ctx context.Context, usenet, torrents func() ([]indexer.Release, error)) ([]indexer.Release, error) {
	type result struct {
		items []indexer.Release
		err   error
	}
	results := make(chan result, 2)
	go func() { items, err := usenet(); results <- result{labelProtocol(items, "usenet"), err} }()
	go func() { items, err := torrents(); results <- result{labelProtocol(items, "torrent"), err} }()
	items := []indexer.Release{}
	var failures []error
	for range 2 {
		select {
		case result := <-results:
			items = append(items, result.items...)
			if result.err != nil {
				failures = append(failures, result.err)
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if len(failures) == 2 && len(items) == 0 {
		return nil, errors.Join(failures...)
	}
	return items, nil
}

func labelProtocol(items []indexer.Release, protocol string) []indexer.Release {
	for index := range items {
		items[index].Protocol = cmp.Or(items[index].Protocol, protocol)
	}
	return items
}

func (m *Manager) saveTorrent(ctx context.Context, job Job, releaseID string) (Job, error) {
	job.Protocol = "torrent"
	job.ReleaseID = releaseID
	files, err := json.Marshal(job.Files)
	if err != nil {
		return Job{}, err
	}
	_, err = m.pool.Exec(ctx, `INSERT INTO downloads
		(id, release_id, title, nzb, protocol, status, bytes_done, bytes_total, segments_done, segments_total, files, error)
		VALUES (?1,?2,?3,X'','torrent',?4,?5,?6,?7,?8,?9,?10)
		ON CONFLICT (id) DO UPDATE SET status=EXCLUDED.status, bytes_done=EXCLUDED.bytes_done,
		bytes_total=EXCLUDED.bytes_total, segments_done=EXCLUDED.segments_done,
		segments_total=EXCLUDED.segments_total, files=EXCLUDED.files, error=EXCLUDED.error, updated_at=`+db.Now+`
		WHERE downloads.protocol='torrent'`, job.ID, releaseID, job.Title, job.Status, job.BytesDone,
		job.BytesTotal, job.SegmentsDone, job.SegmentsTotal, string(files), job.Error)
	if err != nil {
		return Job{}, dbError("save torrent acquisition", err)
	}
	return m.jobByID(ctx, m.pool, job.ID)
}

func (m *Manager) ImportMode(ctx context.Context, jobID, requested string) (string, error) {
	if jobID == "" {
		return requested, nil
	}
	job, err := m.jobByID(ctx, m.pool, jobID)
	if err != nil {
		return "", err
	}
	if job.Protocol == "torrent" && (requested == "move" || requested == "") {
		return "hardlink", nil
	}
	return requested, nil
}
