package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

func TestDownloadQueueLinksJobsAndRecordsFailures(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	tvService, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tvService.Close)
	musicService, err := music.New(ctx, pool, manager)
	if err != nil {
		t.Fatal(err)
	}
	handler := api.New(pool, api.Services{Downloads: manager, Movies: movieService, TV: tvService})

	for _, id := range []string{"job-movie", "job-tv", "job-music", "job-plain"} {
		if _, err := pool.Exec(ctx, `INSERT INTO downloads (id, release_id, title, nzb) VALUES ($1, $1, $2, ''::bytea)`, id, "Release."+id); err != nil {
			t.Fatal(err)
		}
	}
	movie, err := movieService.Store.Save(ctx, movies.Movie{Monitored: true, Metadata: metadata.Title{
		IMDbID: "tt0100001", Title: "Fixture Film", Year: 2001, Type: "movie", Poster: "https://example.com/film.jpg",
	}})
	if err != nil {
		t.Fatal(err)
	}
	series, err := tvService.Store.Create(ctx, tv.Series{Monitored: true, MonitorMode: "all", Metadata: metadata.Title{
		IMDbID: "tt0100002", Title: "Fixture Show", Year: 2020, Type: "series",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if status, raw := request(t, handler, http.MethodGet, "/api/v1/tv/"+series.ID, "", nil); status != http.StatusOK || !strings.Contains(string(raw), `"episodes":[]`) {
		t.Fatalf("series without episodes = %d %s; want an empty episode list", status, raw)
	}
	episode, err := tvService.Store.UpsertEpisode(ctx, tv.Episode{SeriesID: series.ID, Season: 1, Number: 2, Title: "Two", Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	artist, err := musicService.Store.SaveArtistWithAlbums(ctx, music.Artist{ID: "artist-1", Name: "Fixture Band"},
		[]music.Album{{ID: "album-1", Title: "Fixture Album", MusicBrainzID: "0b6b4ba0-d36f-47bd-b4ea-6a5b91842d29"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := movieService.Store.SaveAcquisition(ctx, movies.Acquisition{MovieID: movie.ID, JobID: "job-movie", ReleaseID: "job-movie", Status: "queued"}); err != nil {
		t.Fatal(err)
	}
	if err := tvService.Store.SaveAcquisition(ctx, tv.Acquisition{SeriesID: series.ID, EpisodeIDs: []string{episode.ID}, JobID: "job-tv", ReleaseID: "job-tv", Status: "queued"}); err != nil {
		t.Fatal(err)
	}
	if err := musicService.Store.SaveAcquisition(ctx, music.Acquisition{AlbumID: "album-1", JobID: "job-music", ReleaseID: "job-music", Status: "queued"}); err != nil {
		t.Fatal(err)
	}

	status, raw := request(t, handler, http.MethodGet, "/api/v1/downloads", "", nil)
	var jobs []downloads.Job
	if status != http.StatusOK || json.Unmarshal(raw, &jobs) != nil || len(jobs) != 4 {
		t.Fatalf("list = %d %s", status, raw)
	}
	links := map[string]*downloads.Link{}
	for _, job := range jobs {
		links[job.ID] = job.Link
	}
	if link := links["job-movie"]; link == nil || link.MediaType != "movie" || link.LibraryID != movie.ID || link.Title != "Fixture Film" || link.Year != 2001 ||
		link.Poster != "/api/v1/movie-poster?imdbId=tt0100001" {
		t.Fatalf("movie link = %+v", link)
	}
	if link := links["job-tv"]; link == nil || link.MediaType != "tv" || link.LibraryID != series.ID || link.Poster != "" ||
		!slices.Equal(link.Episodes, []downloads.Episode{{Season: 1, Episode: 2}}) {
		t.Fatalf("tv link = %+v", link)
	}
	if link := links["job-music"]; link == nil || link.MediaType != "music" || link.LibraryID != "album-1" || link.Artist != "Fixture Band" ||
		link.Poster != "/api/v1/music/albums/album-1/cover" {
		t.Fatalf("music link = %+v", link)
	}
	if links["job-plain"] != nil || strings.Contains(string(raw), `"link":null`) {
		t.Fatalf("an unlinked job must carry no link: %s", raw)
	}
	if status, raw := request(t, handler, http.MethodGet, "/api/v1/downloads?protocol=nzb", "", nil); status != http.StatusBadRequest || !strings.Contains(string(raw), `"Protocol must be usenet or torrent"`) {
		t.Fatalf("unknown protocol = %d %s", status, raw)
	}

	// A failed transfer lands in the item's own history: the movie, the episode, and the album with its artist.
	if _, err := pool.Exec(ctx, `UPDATE downloads SET status = 'failed', error = 'articles are missing'`); err != nil {
		t.Fatal(err)
	}
	for name, sync := range map[string]func(context.Context) (int, error){"movies": movieService.SyncDownloads, "tv": tvService.SyncDownloads, "music": musicService.SyncDownloads} {
		if _, err := sync(ctx); err != nil {
			t.Fatalf("%s sync: %v", name, err)
		}
	}
	movieHistory, err := movieService.Store.History(ctx, movie.ID)
	if err != nil || !slices.ContainsFunc(movieHistory, func(entry movies.History) bool {
		return entry.Type == "download-failed" && entry.Message == "Download failed: articles are missing"
	}) {
		t.Fatalf("movie history = %+v, %v", movieHistory, err)
	}
	seriesHistory, err := tvService.Store.History(ctx, series.ID)
	if err != nil || !slices.ContainsFunc(seriesHistory, func(entry tv.History) bool {
		return entry.Type == "download-failed" && entry.EpisodeID == episode.ID
	}) {
		t.Fatalf("series history = %+v, %v", seriesHistory, err)
	}
	artistHistory, err := musicService.Store.ArtistHistory(ctx, artist.ID)
	if err != nil || !slices.ContainsFunc(artistHistory, func(entry music.History) bool {
		return entry.Type == "download-failed" && entry.AlbumID == "album-1" && entry.Message == "Download failed: articles are missing"
	}) {
		t.Fatalf("artist history = %+v, %v", artistHistory, err)
	}
}
