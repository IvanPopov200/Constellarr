package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/torrents"
)

type torrentSource struct{ service *torrents.Service }

func (s torrentSource) Search(ctx context.Context, query string) ([]indexer.Release, error) {
	response, err := s.service.MediaSearch(ctx, query)
	if err != nil {
		return nil, torrentError(err)
	}
	if len(response.Results) == 0 && len(response.Errors) > 0 {
		failure := response.Errors[0]
		return nil, fmt.Errorf("%s: %s", failure.Source, failure.Error)
	}
	return releases(response.Results), nil
}

// Feed joins the indexer RSS poll so automatic grabs also see recent torrent releases.
func (s torrentSource) Feed(ctx context.Context) ([]indexer.Release, error) {
	results, err := s.service.Feed(ctx)
	return releases(results), torrentError(err)
}

func releases(results []torrents.SearchResult) []indexer.Release {
	items := make([]indexer.Release, 0, len(results))
	for _, result := range results {
		items = append(items, indexer.Release{
			ID:    downloads.TorrentPrefix + result.SourceID + "_" + result.ID,
			Title: result.Title, Size: result.Size, Published: result.Published,
			Protocol: "torrent", Source: result.Source, Seeders: result.Seeders,
		})
	}
	return items
}

func (s torrentSource) Add(ctx context.Context, releaseID, title string) (downloads.Job, error) {
	sourceID, resultID, ok := strings.Cut(strings.TrimPrefix(releaseID, downloads.TorrentPrefix), "_")
	if !ok {
		return downloads.Job{}, downloads.ErrInvalid
	}
	job, err := s.service.AddFromResult(ctx, sourceID, resultID, title)
	if err != nil {
		return downloads.Job{}, torrentError(err)
	}
	return s.Get(ctx, job.ID)
}

func (s torrentSource) Get(ctx context.Context, id string) (downloads.Job, error) {
	job, err := s.service.DownloadJob(ctx, id)
	return job, torrentError(err)
}

func (s torrentSource) Retry(ctx context.Context, id string) (downloads.Job, error) {
	if _, err := s.service.Resume(ctx, id); err != nil {
		return downloads.Job{}, torrentError(err)
	}
	return s.Get(ctx, id)
}

func (s torrentSource) Pause(ctx context.Context, id string) (downloads.Job, error) {
	if _, err := s.service.Pause(ctx, id); err != nil {
		return downloads.Job{}, torrentError(err)
	}
	return s.Get(ctx, id)
}

func (s torrentSource) Resume(ctx context.Context, id string) (downloads.Job, error) {
	return s.Retry(ctx, id)
}

func (s torrentSource) Cancel(ctx context.Context, id string) (downloads.Job, error) {
	if _, err := s.service.Cancel(ctx, id); err != nil {
		return downloads.Job{}, torrentError(err)
	}
	return s.Get(ctx, id)
}

func (s torrentSource) Reject(ctx context.Context, id string) (downloads.Job, error) {
	if _, err := s.service.Reject(ctx, id); err != nil {
		return downloads.Job{}, torrentError(err)
	}
	return s.Get(ctx, id)
}

func (s torrentSource) OutputDirectory(id string) (string, error) {
	path, err := s.service.OutputDirectory(id)
	return path, torrentError(err)
}

type releaseUnavailableError struct{ err error }

func (e releaseUnavailableError) Error() string        { return e.err.Error() }
func (e releaseUnavailableError) Unwrap() error        { return e.err }
func (e releaseUnavailableError) Is(target error) bool { return target == downloads.ErrReleaseUnavailable }

func torrentError(err error) error {
	switch {
	case errors.Is(err, torrents.ErrReleaseUnavailable):
		return releaseUnavailableError{err: err}
	case errors.Is(err, torrents.ErrNotFound):
		return downloads.ErrNotFound
	case errors.Is(err, torrents.ErrConflict):
		return downloads.ErrConflict
	case errors.Is(err, torrents.ErrNotConfigured):
		return downloads.ErrNotConfigured
	case errors.Is(err, torrents.ErrInvalid):
		return fmt.Errorf("%w: %s", downloads.ErrInvalid, err)
	}
	return err
}
