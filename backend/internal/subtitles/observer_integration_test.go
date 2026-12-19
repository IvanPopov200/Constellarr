package subtitles

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

// Library changes reach subtitles at once: imports search, saves announce, renames and removals update rows, all without a scan.
func TestLibraryChangesReachSubtitlesWithoutScan(t *testing.T) {
	failingProbe(t)
	ctx := context.Background()
	pool := testPool(t)
	t.Setenv("OMDB_API_KEY", "")
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	movieService, err := movies.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("movies.New: %v", err)
	}
	movieCfg, err := movieService.Store.Config(ctx)
	if err != nil || len(movieCfg.RootFolders) == 0 {
		t.Fatalf("movie roots = %+v, %v", movieCfg.RootFolders, err)
	}
	root := movieCfg.RootFolders[0]
	movie, err := movieService.Add(ctx, movies.AddInput{Metadata: metadata.Title{Title: "Fixture Movie", Year: 2020, IMDbID: "tt0000002"}, Monitored: true})
	if err != nil {
		t.Fatalf("add movie: %v", err)
	}
	const source = "incoming/Fixture.Movie.2020.WEBDL-1080p.mkv"
	if err := os.MkdirAll(filepath.Join(root.Path, "incoming"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root.Path, filepath.FromSlash(source)), []byte("synthetic video"), 0o644); err != nil {
		t.Fatal(err)
	}

	service, err := New(ctx, pool, Options{Movies: movieService})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	t.Cleanup(service.Close)
	movieService.SetLibraryObserver(service)
	var searches atomic.Int32
	provider := openSubtitlesFixture(t, "1\n00:00:01,000 --> 00:00:02,000\nHello\n", new(int))
	providerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/subtitles" {
			searches.Add(1)
		}
		provider(w, r)
	}))
	t.Cleanup(providerServer.Close)
	(&serviceFixture{service: service}).configureProviders(t, providerServer.URL)

	if _, err := movieService.Import(ctx, movies.ImportInput{RootID: root.ID, Path: source, MovieID: movie.ID}); err != nil {
		t.Fatalf("import: %v", err)
	}
	service.scans.Wait()
	jobs, err := service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" || searches.Load() != 1 {
		t.Fatalf("import must queue a search at once: jobs = %+v, searches = %d, %v", jobs, searches.Load(), err)
	}
	if service.lastScan.Load() != 0 {
		t.Fatal("the import-triggered search must not run a library scan")
	}

	// A running migration hold still blocks the import-triggered search.
	if _, err := pool.Exec(ctx, `INSERT INTO migration_holds (kind, key) VALUES ('movie', 'tt0000001')`); err != nil {
		t.Fatal(err)
	}
	service.VideosImported(ctx, KindMovie, []string{movie.ID})
	service.scans.Wait()
	if searches.Load() != 1 {
		t.Fatalf("a migration hold must block automatic searches: searches = %d", searches.Load())
	}
	if _, err := pool.Exec(ctx, `DELETE FROM migration_holds`); err != nil {
		t.Fatal(err)
	}

	var refreshes atomic.Int32
	jellyfin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/Library/Refresh" {
			refreshes.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(jellyfin.Close)
	movieCfg.JellyfinURL, movieCfg.JellyfinAPIKey = jellyfin.URL, "synthetic-jellyfin-key"
	movieCfg.FileTemplate = "{title} {year}"
	if _, err := movieService.Store.SaveConfig(ctx, movieCfg); err != nil {
		t.Fatalf("save movie config: %v", err)
	}
	service.execute(ctx, jobs[0])
	service.scans.Wait()
	if job, err := service.Job(ctx, jobs[0].ID); err != nil || job.Status != "done" {
		t.Fatalf("download job = %+v, %v", job, err)
	}
	if refreshes.Load() != 1 {
		t.Fatalf("Jellyfin refreshes after saving a subtitle = %d, want 1", refreshes.Load())
	}
	history, err := movieService.Store.History(ctx, movie.ID)
	if err != nil || !slices.ContainsFunc(history, func(entry movies.History) bool {
		return entry.Type == "subtitle-saved" && strings.Contains(entry.Message, ".en.srt")
	}) {
		t.Fatalf("movie history = %+v, %v", history, err)
	}

	sidecarRow := func() (rel, source string) {
		if err := pool.QueryRow(ctx, `SELECT rel_path, source FROM subtitle_sidecars WHERE video_kind = 'movie' AND video_id = ?1`, movie.ID).Scan(&rel, &source); err != nil {
			t.Fatal(err)
		}
		return rel, source
	}
	before, _ := sidecarRow()
	renamed, err := movieService.Rename(ctx, movie.ID, false)
	if err != nil || len(renamed.Files) != 1 || renamed.Files[0].From == renamed.Files[0].To {
		t.Fatalf("rename = %+v, %v", renamed, err)
	}
	want := strings.TrimSuffix(renamed.Files[0].To, filepath.Ext(renamed.Files[0].To)) + ".en.srt"
	if rel, source := sidecarRow(); rel != want || source != "provider:opensubtitles" {
		t.Fatalf("sidecar row after rename = %q (%s), was %q, want %q", rel, source, before, want)
	}
	if _, err := os.Stat(filepath.Join(root.Path, filepath.FromSlash(want))); err != nil {
		t.Fatalf("renamed sidecar on disk: %v", err)
	}

	if err := movieService.Remove(ctx, movie.ID, false); err != nil {
		t.Fatalf("remove movie: %v", err)
	}
	for _, table := range []string{"subtitle_sidecars", "subtitle_wanted", "subtitle_tracks"} {
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE video_kind = 'movie' AND video_id = ?1`, movie.ID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s rows after removal = %d, %v", table, count, err)
		}
	}
}

type importCatalog struct {
	*fakeCatalog
	afterRead func()
}

func (c importCatalog) Video(ctx context.Context, kind, id string) (Video, error) {
	video, err := c.fakeCatalog.Video(ctx, kind, id)
	if err == nil {
		c.afterRead()
	}
	return video, err
}

func TestImportDoesNotRecreateRemovedSubtitleState(t *testing.T) {
	failingProbe(t)
	f := newServiceFixture(t, nil)
	f.service.catalog = importCatalog{f.catalog, func() {
		f.catalog.videos = nil
		f.service.VideosRemoved(t.Context(), f.video.Kind, []string{f.video.ID})
	}}
	f.service.VideosImported(t.Context(), f.video.Kind, []string{f.video.ID})
	f.service.scans.Wait()
	if tracked, err := f.service.store.TrackedVideos(t.Context()); err != nil || len(tracked) != 0 {
		t.Fatalf("subtitle state after removal = %v, %v", tracked, err)
	}
}

func TestImportFinishesPendingScanDuringProbe(t *testing.T) {
	calls := failingProbe(t)
	f := newServiceFixture(t, nil)
	ctx, v := t.Context(), f.video
	// A concurrent scan exhausted its probe budget and published a pending row.
	pending := false
	f.service.catalog = importCatalog{f.catalog, func() {
		if _, err := os.Stat(calls); err == nil && !pending {
			pending = true
			if err := f.service.store.ReplaceWanted(ctx, v.Kind, v.ID, []Wanted{{Language: "en", Status: "pending"}}); err != nil {
				t.Fatal(err)
			}
		}
	}}
	if err := f.service.reconcileVideo(ctx, v.Kind, v.ID); err != nil {
		t.Fatal(err)
	}
	due, err := f.service.store.DueWanted(ctx, 10)
	if err != nil || !pending || len(due) != 1 || due[0].Language != "en" {
		t.Fatalf("due after import with concurrent scan = %+v, %v", due, err)
	}
}
