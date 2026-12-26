package migration

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/music"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

type listedEntry struct {
	inode uint64
	size  int64
	mode  fs.FileMode
	mod   time.Time
}

// libraryListing records every entry below the library roots so any added, renamed, or replaced file shows up.
func libraryListing(t *testing.T, roots ...string) map[string]listedEntry {
	t.Helper()
	listing := map[string]listedEntry{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			listing[name] = listedEntry{inode: info.Sys().(*syscall.Stat_t).Ino, size: info.Size(), mode: info.Mode(), mod: info.ModTime()}
			return nil
		})
		if err != nil {
			t.Fatalf("list %s: %v", root, err)
		}
	}
	return listing
}

func inode(t *testing.T, name string) uint64 {
	t.Helper()
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatalf("stat %s: %v", name, err)
	}
	return info.Sys().(*syscall.Stat_t).Ino
}

func migrationStatus(t *testing.T, env *migrationEnv) StatusView {
	t.Helper()
	status, raw := migrationCall(t, env.handler, http.MethodGet, "/api/v1/migration/status", "")
	if status != http.StatusOK {
		t.Fatalf("status: %d %s", status, raw)
	}
	var view StatusView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func area(view StatusView, name string) AreaStatus {
	for _, entry := range view.Areas {
		if entry.Area == name {
			return entry
		}
	}
	return AreaStatus{}
}

func TestMigrationAdoptsFilesInPlaceAndHoldsAutomationUntilFinished(t *testing.T) {
	env := newMigrationEnv(t, false)
	ctx := context.Background()

	// The library modes that used to relink, rename, and rewrite sidecars must not matter for adoption.
	movieCfg, err := env.movies.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	movieCfg.ImportMode, movieCfg.WriteNFO = "hardlink", true
	movieCfg.JellyfinURL, movieCfg.JellyfinAPIKey = env.connections[len(env.connections)-1].URL, jellyfinKey
	if _, err := env.movies.SetConfig(ctx, movieCfg); err != nil {
		t.Fatal(err)
	}
	tvCfg, err := env.tv.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tvCfg.ImportMode, tvCfg.WriteNFO = "hardlink", true
	if _, err := env.tv.SetConfig(ctx, tvCfg); err != nil {
		t.Fatal(err)
	}
	movieFolder := filepath.Join(env.moviesRoot, "The Dark Knight (2008)")
	writeTestFile(t, filepath.Join(movieFolder, "movie.nfo"), "<movie><title>From Radarr</title></movie>")
	writeTestFile(t, filepath.Join(movieFolder, "The.Dark.Knight.2008.1080p.en.srt"), "1\n00:00:01,000 --> 00:00:02,000\nHi\n")
	writeTestFile(t, filepath.Join(env.tvRoot, "The Office", "tvshow.nfo"), "<tvshow><title>From Sonarr</title></tvshow>")
	movieFile := filepath.Join(movieFolder, "The.Dark.Knight.2008.1080p.mkv")
	originalInode := inode(t, movieFile)
	before := libraryListing(t, env.moviesRoot, env.tvRoot, env.musicRoot)

	view := previewPlan(t, env.handler, env)
	// The source apps' paths do not exist here, so the preview says so before anything is mapped.
	for _, root := range view.Roots {
		if root.Check == nil || root.Check.Visible || !strings.Contains(root.Check.Problem, "cannot see this folder") {
			t.Fatalf("path preflight for %s: %+v", root.Path, root.Check)
		}
	}
	unsupported, _ := json.Marshal(view.Unsupported)
	if !strings.Contains(string(unsupported), "NZBGet still has 1 download") {
		t.Fatalf("a busy download queue must be reported: %s", unsupported)
	}

	calls := env.upstream.Load()
	result := applyPlan(t, env.handler, view.ID, applyInput(env, nil))
	if result.Status != statusApplied || result.Totals.Failed != 0 {
		t.Fatalf("apply: %+v %+v", result.Totals, result.Failures)
	}
	if delta := env.upstream.Load() - calls; delta != 0 {
		t.Fatalf("apply must not refresh Jellyfin or call any source: %d calls", delta)
	}
	if after := libraryListing(t, env.moviesRoot, env.tvRoot, env.musicRoot); !maps.Equal(before, after) {
		for name := range after {
			if _, ok := before[name]; !ok {
				t.Errorf("added: %s", name)
			}
		}
		for name, entry := range before {
			if after[name] != entry {
				t.Errorf("changed or removed: %s", name)
			}
		}
		t.Fatal("the library folders must contain exactly the original entries")
	}

	movie, err := env.movies.Store.FindIMDb(ctx, "tt0468569")
	if err != nil {
		t.Fatal(err)
	}
	if len(movie.Files) != 1 || movie.Files[0].Path != "The Dark Knight (2008)/The.Dark.Knight.2008.1080p.mkv" || movie.Files[0].Quality != "Bluray-1080p" {
		t.Fatalf("the movie file must be registered at its original path with Radarr's quality: %+v", movie.Files)
	}
	if inode(t, filepath.Join(env.moviesRoot, movie.Files[0].Path)) != originalInode {
		t.Fatal("the registered file must be the original inode")
	}
	series, err := env.tv.Store.FindIMDb(ctx, "tt0386676")
	if err != nil {
		t.Fatal(err)
	}
	episodes, err := env.tv.Store.Episodes(ctx, series.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 1 || len(episodes[0].Files) != 1 || episodes[0].Files[0].Path != "The Office/Season 1/The.Office.S01E01.480p.DVDRip.mkv" {
		t.Fatalf("the episode file must be registered at its original path: %+v", episodes)
	}
	album, err := env.music.Store.AlbumByMusicBrainz(ctx, albumMBID)
	if err != nil {
		t.Fatal(err)
	}
	if len(album.Files) != 1 || album.Files[0].Path != "Example Artist/First Album (2019)/01 - Intro.flac" || album.Files[0].Format != "flac" || album.Files[0].Disc != 2 || album.Files[0].Number != 1 {
		t.Fatalf("the Lidarr track file must be registered in place with its per-disc number: %+v", album.Files)
	}

	status := migrationStatus(t, env)
	if status.Held != 4 || area(status, "movies").WithFiles != 1 || area(status, "tv").WithFiles != 1 || area(status, "music").WithFiles != 1 || len(status.Duplicates) != 0 || len(status.Unregistered) != 0 {
		t.Fatalf("verify after a clean migration: %+v", status)
	}
	// Jellyfin versions and extras beside the original are not copies; an unregistered second copy is.
	companions := []string{"The Dark Knight (2008) - 2160p.mkv", "The Dark Knight-behindthescenes.mkv"}
	for _, name := range companions {
		writeTestFile(t, filepath.Join(movieFolder, name), "companion")
	}
	if status := migrationStatus(t, env); area(status, "movies").Duplicates != 0 {
		t.Fatalf("versions and extras must not be reported as duplicates: %+v", status)
	}
	extra := filepath.Join(movieFolder, "The Dark Knight (2008).mkv")
	writeTestFile(t, extra, "second copy")
	if status := migrationStatus(t, env); area(status, "movies").Duplicates != 1 || len(status.Duplicates) != 1 || !strings.HasSuffix(status.Duplicates[0], ": The Dark Knight (2008).mkv") {
		t.Fatalf("a second copy on disk must be reported: %+v", status)
	}
	for _, name := range append(companions, filepath.Base(extra)) {
		if err := os.Remove(filepath.Join(movieFolder, name)); err != nil {
			t.Fatal(err)
		}
	}

	// Held items stay out of automatic search, even when monitored and wanted.
	catalogOnly, err := env.movies.Store.FindIMDb(ctx, "tt0000002")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.movies.Store.Patch(ctx, catalogOnly.ID, map[string]any{"monitored": true}); err != nil {
		t.Fatal(err)
	}
	wanted, err := env.tv.Store.UpsertEpisode(ctx, tv.Episode{SeriesID: series.ID, Season: 1, Number: 2, Title: "Diversity Day", AirDate: "2005-03-29", Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	// Lidarr owned this album; with its file unregistered it is wanted, which is exactly what must never be downloaded again.
	if err := env.music.Store.PatchAlbumData(ctx, album.ID, map[string]any{"files": []any{}}); err != nil {
		t.Fatal(err)
	}
	searched := func() (bool, bool, bool) {
		_, _ = env.movies.Sync(ctx, true)
		_, _ = env.tv.Sync(ctx, true)
		_, _ = env.music.Sync(ctx, true)
		movie, err := env.movies.Store.Get(ctx, catalogOnly.ID)
		if err != nil {
			t.Fatal(err)
		}
		episodes, err := env.tv.Store.Episodes(ctx, series.ID)
		if err != nil {
			t.Fatal(err)
		}
		episodeSearched := false
		for _, episode := range episodes {
			episodeSearched = episodeSearched || (episode.ID == wanted.ID && episode.LastSearchAt != nil)
		}
		stored, err := env.music.Store.Album(ctx, album.ID)
		if err != nil {
			t.Fatal(err)
		}
		return movie.LastSearchAt != nil, episodeSearched, stored.LastSearchAt != nil
	}
	if movieSearched, episodeSearched, albumSearched := searched(); movieSearched || episodeSearched || albumSearched {
		t.Fatalf("held items were searched: movie=%v episode=%v album=%v", movieSearched, episodeSearched, albumSearched)
	}
	if status := migrationStatus(t, env); !slices.Equal(status.Unregistered, []string{"Example Artist - First Album", "Catalog Only (1999)"}) || area(status, "movies").Unregistered != 1 {
		t.Fatalf("files the old apps owned but Constellarr did not register must be listed: %+v", status)
	}

	calls = env.upstream.Load()
	code, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/finish", "{}")
	var finished FinishResult
	if code != http.StatusOK || json.Unmarshal(raw, &finished) != nil || finished.Released != 4 || !finished.JellyfinRefreshed || len(finished.Unmonitored) != 2 {
		t.Fatalf("finish: %d %s", code, raw)
	}
	if delta := env.upstream.Load() - calls; delta != 1 {
		t.Fatalf("finish must refresh Jellyfin exactly once: %d calls", delta)
	}
	// Only the episode nobody owned is searched; owned titles without a registered file are left unmonitored.
	if movieSearched, episodeSearched, albumSearched := searched(); movieSearched || !episodeSearched || albumSearched {
		t.Fatalf("after finish: movie=%v episode=%v album=%v", movieSearched, episodeSearched, albumSearched)
	}
	if status := migrationStatus(t, env); status.Held != 0 {
		t.Fatalf("finish must release every hold: %+v", status)
	}
}

func TestLidarrImportKeepsTheOwnedEditionAndLeavesTheBackCatalogAlone(t *testing.T) {
	env := newMigrationEnv(t, false)
	ctx := context.Background()
	importMusic := func(files bool) {
		t.Helper()
		view := previewPlan(t, env.handler, env)
		result := applyPlan(t, env.handler, view.ID, applyInput(env, func(input *ApplyInput) {
			input.Movies, input.TV, input.Providers, input.Subtitles, input.Torrents, input.TorrentJobs = false, false, false, false, false, false
			input.Files = files
		}))
		if result.Totals.Failed != 0 {
			t.Fatalf("apply: %+v", result.Failures)
		}
		// The monitor loop runs during a migration and must not add albums to an artist that is still held.
		before, _ := env.music.Albums(ctx)
		_, _ = env.music.Sync(ctx, true)
		if after, err := env.music.Albums(ctx); err != nil || len(after) != len(before) {
			t.Fatalf("a held artist was refreshed: %d albums became %d, %v", len(before), len(after), err)
		}
		if code, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/finish", "{}"); code != http.StatusOK {
			t.Fatalf("finish: %d %s", code, raw)
		}
	}
	checkOwned := func(when string) music.Album {
		t.Helper()
		album, err := env.music.AlbumByReleaseGroup(ctx, albumMBID)
		if err != nil {
			t.Fatal(err)
		}
		if len(album.Tracks) != 2 || album.Tracks[1].Title != "Owned Song" || album.Tracks[1].Missing || album.EditionID != ownedEdition || album.ReleaseDate != "2019-05-01" {
			t.Fatalf("%s: want the owned edition's tracks without its DVD and the first release date, got %+v", when, album)
		}
		return album
	}

	importMusic(false)
	if album, err := env.music.AlbumByReleaseGroup(ctx, albumMBID); err != nil || len(album.Files) != 0 || album.EditionID != ownedEdition || album.Tracks[1].Title != "Owned Song" {
		t.Fatalf("an album without files must still use the edition selected in Lidarr: %+v, %v", album, err)
	}
	importMusic(true)
	checkOwned("after the import")
	// A forced pass refreshes the artist and every monitored album, then searches whatever is wanted.
	_, _ = env.music.Sync(ctx, true)
	album := checkOwned("after a refresh")
	old, err := env.music.AlbumByReleaseGroup(ctx, oldAlbumMBID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Monitored || old.LastSearchAt != nil {
		t.Fatalf("an album Lidarr did not list must be neither monitored nor searched: %+v", old)
	}

	// An album Constellarr already had in the default edition follows the files Lidarr has for it.
	if err := env.music.Store.PatchAlbumData(ctx, album.ID, map[string]any{"editionId": "", "files": []any{}}); err != nil {
		t.Fatal(err)
	}
	if other, err := env.music.RefreshAlbum(ctx, album.ID); err != nil || other.Tracks[1].Title != "Default Song" {
		t.Fatalf("default edition: %+v, %v", other.Tracks, err)
	}
	importMusic(true)
	checkOwned("after importing onto an existing album")
}

func TestMigrationPathCheckResumeAndFinishGuard(t *testing.T) {
	env := newMigrationEnv(t, false)
	body, _ := json.Marshal(map[string][]string{"paths": {env.moviesRoot, filepath.Join(env.directory, "absent"), "relative/path"}})
	status, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/paths/check", string(body))
	var checks struct {
		Results []PathCheck `json:"results"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &checks) != nil || len(checks.Results) != 3 {
		t.Fatalf("path check: %d %s", status, raw)
	}
	if ok := checks.Results[0]; !ok.Visible || !ok.Readable || !ok.Writable || ok.Hardlinks == nil || !*ok.Hardlinks || ok.Problem != "" {
		t.Fatalf("a usable folder: %+v", ok)
	}
	if absent := checks.Results[1]; absent.Visible || !strings.Contains(absent.Problem, "cannot see this folder") {
		t.Fatalf("a folder outside the container: %+v", absent)
	}
	if relative := checks.Results[2]; relative.Visible || relative.Problem == "" {
		t.Fatalf("a relative path: %+v", relative)
	}

	// Each apply batch pushes the plan expiry out so a long import never expires midway.
	_, handler := newTestService(t, env, Options{ApplyBatch: 4})
	view := previewPlan(t, handler, env)
	ctx := context.Background()
	if _, err := env.pool.Exec(ctx, `UPDATE migration_plans SET expires_at = ?2 WHERE id = ?1`, view.ID, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	input := applyInput(env, nil)
	encoded, _ := json.Marshal(input)
	if status, raw := migrationCall(t, handler, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", string(encoded)); status != http.StatusOK {
		t.Fatalf("apply: %d %s", status, raw)
	}
	var expires time.Time
	if err := env.pool.QueryRow(ctx, `SELECT expires_at FROM migration_plans WHERE id = ?1`, view.ID).Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if time.Until(expires) < 20*time.Minute {
		t.Fatalf("apply must extend the plan expiry: %v", expires)
	}

	// Finishing between batches would release catalog items before their files are registered.
	status, raw = migrationCall(t, handler, http.MethodPost, "/api/v1/migration/finish", "{}")
	if status != http.StatusConflict || !strings.Contains(string(raw), `"An import still has items left;`) {
		t.Fatalf("finish during an import: %d %s", status, raw)
	}
	// Another tab or device resumes from the server: the plan and the choices, never the credentials.
	status, raw = migrationCall(t, handler, http.MethodGet, "/api/v1/migration/active", "")
	var active ActiveView
	if status != http.StatusOK || json.Unmarshal(raw, &active) != nil || !active.Importing || active.Plan == nil || active.Plan.ID != view.ID || active.Input == nil {
		t.Fatalf("active import: %d %s", status, raw)
	}
	if !maps.Equal(active.Input.MoviesRoots, input.MoviesRoots) || len(active.Input.Connections) != 0 || strings.Contains(string(raw), radarrKey) {
		t.Fatalf("resumed choices: %s", raw)
	}
	applyPlan(t, handler, view.ID, input)
	if status, raw := migrationCall(t, handler, http.MethodPost, "/api/v1/migration/finish", "{}"); status != http.StatusOK {
		t.Fatalf("finish after the import: %d %s", status, raw)
	}
	// A finished migration is never resumed or applied again.
	status, raw = migrationCall(t, handler, http.MethodGet, "/api/v1/migration/active", "")
	if active = (ActiveView{}); status != http.StatusOK || json.Unmarshal(raw, &active) != nil || active.Plan != nil || active.Held != 0 {
		t.Fatalf("active after finishing: %d %s", status, raw)
	}
	if status, raw := migrationCall(t, handler, http.MethodGet, "/api/v1/migration/plans/"+view.ID, ""); status != http.StatusOK || !strings.Contains(string(raw), `"status":"finished"`) {
		t.Fatalf("finished plan: %d %s", status, raw)
	}
	if status, raw := migrationCall(t, handler, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", string(encoded)); status != http.StatusConflict {
		t.Fatalf("apply after finishing: %d %s", status, raw)
	}
	if status, raw := migrationCall(t, handler, http.MethodPost, "/api/v1/migration/finish", "{}"); status != http.StatusConflict {
		t.Fatalf("finish again: %d %s", status, raw)
	}
}
