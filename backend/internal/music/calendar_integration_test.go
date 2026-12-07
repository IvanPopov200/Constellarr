package music_test

import (
	"context"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/music"
)

func TestCalendarKeepsImportStageAndPublicReasons(t *testing.T) {
	env := newEnv(t, nil, "Muse", "Absolution")
	ctx := context.Background()
	if _, err := env.service.Store.SaveArtist(ctx, music.Artist{ID: "artist-1", Name: "Muse"}); err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	album := music.Album{ID: "album-1", ArtistID: "artist-1", Title: "Absolution", ReleaseDate: "2030-05-04", Monitored: true,
		Error: "music: the download contains no music files"}
	if _, err := env.service.Store.SaveAlbum(ctx, album); err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}
	day := time.Date(2030, 5, 4, 0, 0, 0, 0, time.UTC)
	entry := func() music.CalendarEntry {
		t.Helper()
		entries, err := env.service.Calendar(ctx, day, day)
		if err != nil || len(entries) != 1 {
			t.Fatalf("calendar = %+v, %v; want the album", entries, err)
		}
		return entries[0]
	}
	if got := entry(); got.Status != "failed" || got.Error != "The download contains no music files" {
		t.Fatalf("failed album = %+v; want its fixed reason", got)
	}

	if _, err := env.pool.Exec(ctx, `INSERT INTO downloads (id, release_id, title, nzb, status, files, media_type)
		VALUES ('job-1', 'rel-1', 'Muse - Absolution', X'00', 'completed', '[]', 'music')`); err != nil {
		t.Fatalf("seed download: %v", err)
	}
	acquisition := music.Acquisition{AlbumID: "album-1", JobID: "job-1", ReleaseID: "rel-1", Attempts: 1, Status: "import-failed",
		Error: "music: the files do not identify one album"}
	if err := env.service.Store.SaveAcquisition(ctx, acquisition); err != nil {
		t.Fatalf("SaveAcquisition: %v", err)
	}
	if got := entry(); got.Status != "import-failed" || got.Error != "The files do not identify one album" {
		t.Fatalf("import-failed album = %+v; want the import stage and its fixed reason", got)
	}
	// Out of retries the acquisition is stored as failed, but the download itself completed.
	acquisition.Attempts, acquisition.Status, acquisition.Error = 3, "failed", "music: rename /srv/private/music/a.flac: permission denied"
	if err := env.service.Store.SaveAcquisition(ctx, acquisition); err != nil {
		t.Fatalf("SaveAcquisition: %v", err)
	}
	if got := entry(); got.Status != "import-failed" || got.Error != "The import failed; the history has the details" {
		t.Fatalf("exhausted import = %+v; want the import fallback without the path", got)
	}
	// A later transfer failure keeps earlier import attempts but is still a download failure.
	acquisition.Attempts, acquisition.Error = 1, "the download failed"
	if err := env.service.Store.SaveAcquisition(ctx, acquisition); err != nil {
		t.Fatalf("SaveAcquisition: %v", err)
	}
	if got := entry(); got.Status != "failed" {
		t.Fatalf("transfer failure after an import attempt = %+v; want the download stage", got)
	}
}
