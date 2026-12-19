package subtitles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

// Per-video assignments migrate to title selections: movies keep theirs, unmonitored becomes none, a series takes its episodes' majority.
func TestAssignmentsMigrateToTitleSelections(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	if _, err := downloads.MigrateThrough(ctx, pool, 45); err != nil {
		t.Fatalf("migrate through 45: %v", err)
	}
	for _, statement := range []string{
		`INSERT INTO subtitle_profiles (id, data) VALUES ('none', '{"id":"none","name":"French"}')`,
		`INSERT INTO subtitle_config (data) VALUES ('{"defaultProfileId":"none"}')`,
		`INSERT INTO movies (id, data) VALUES ('m-legacy', '{}'), ('m-kept', '{"monitored":true}'), ('m-off', '{}'), ('m-free', '{}')`,
		`INSERT INTO tv_series (id, data) VALUES ('s-major', '{}'), ('s-tie-off', '{}'), ('s-tie', '{}'), ('s-off', '{}'), ('s-free', '{}')`,
		`INSERT INTO tv_episodes (id, series_id, season, number, data) VALUES
			('e1', 's-major', 1, 1, '{}'), ('e2', 's-major', 1, 2, '{}'), ('e3', 's-major', 1, 3, '{}'), ('e4', 's-major', 1, 4, '{}'),
			('e5', 's-tie-off', 1, 1, '{}'), ('e6', 's-tie-off', 1, 2, '{}'),
			('e7', 's-tie', 1, 1, '{}'), ('e8', 's-tie', 1, 2, '{}'),
			('e9', 's-off', 1, 1, '{}'), ('e10', 's-free', 1, 1, '{}')`,
		`INSERT INTO subtitle_assignments (video_kind, video_id, profile_id, monitored) VALUES
			('movie', 'm-legacy', 'none', true), ('movie', 'm-kept', 'polish', true), ('movie', 'm-off', 'polish', false),
			('episode', 'e1', 'polish', true), ('episode', 'e2', 'polish', true), ('episode', 'e3', 'default', true), ('episode', 'e4', 'polish', false),
			('episode', 'e5', 'polish', true), ('episode', 'e6', 'polish', false),
			('episode', 'e7', 'polish', true), ('episode', 'e8', 'default', true),
			('episode', 'e9', 'default', false)`,
		`INSERT INTO subtitle_wanted (video_kind, video_id, language, forced, hi, status) VALUES ('movie', 'm-off', 'pl', false, false, 'ignored')`,
	} {
		if _, err := pool.Exec(ctx, statement); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	if _, err := downloads.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	want := map[string]string{
		"movies/m-kept": "polish", "movies/m-off": "none", "movies/m-free": "<absent>",
		"tv_series/s-major": "polish", "tv_series/s-tie-off": "polish", "tv_series/s-tie": "default",
		"tv_series/s-off": "none", "tv_series/s-free": "<absent>",
	}
	for key, expected := range want {
		table, id := filepath.Split(key)
		var got string
		if err := pool.QueryRow(ctx, `SELECT coalesce(data->>'subtitleProfileId', '<absent>') FROM `+filepath.Clean(table)+` WHERE id = ?1`, id).Scan(&got); err != nil || got != expected {
			t.Errorf("%s selection = %q, %v; want %q", key, got, err, expected)
		}
	}
	var preserved bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM subtitle_profiles p
        JOIN movies m ON m.data->>'subtitleProfileId' = p.id
        JOIN subtitle_config c ON c.data->>'defaultProfileId' = p.id
        WHERE m.id = 'm-legacy' AND p.id <> 'none' AND p.data->>'id' = p.id AND p.data->>'name' = 'French')`).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("legacy profile with reserved id was lost: %v", err)
	}
	var monitored bool
	if err := pool.QueryRow(ctx, `SELECT data->>'monitored' FROM movies WHERE id = 'm-kept'`).Scan(&monitored); err != nil || !monitored {
		t.Fatalf("other movie data must survive: %v, %v", monitored, err)
	}
	var leftovers int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sqlite_schema WHERE name = 'subtitle_assignments')
		+ (SELECT count(*) FROM subtitle_wanted WHERE status = 'ignored')`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("assignments table and ignored rows = %d, %v", leftovers, err)
	}
}

// Add dialogs persist the selection, a series change reconciles every episode at once, and later imports inherit it.
func TestTitleSelectionDrivesWantedLanguages(t *testing.T) {
	for _, name := range []string{"OMDB_URL", "OMDB_API_KEY", "JELLYFIN_URL", "JELLYFIN_API_KEY", "IMPORT_WEBHOOK_URL"} {
		t.Setenv(name, "")
	}
	t.Setenv("TVMAZE_URL", "off")
	ctx := context.Background()
	pool := testPool(t)
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	movieService, err := movies.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("movies.New: %v", err)
	}
	tvService, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatalf("tv.New: %v", err)
	}
	tvRoot := t.TempDir()
	if _, err := tvService.SetConfig(ctx, tv.Config{
		RootFolders: []movies.RootFolder{{ID: "tv", Path: tvRoot}}, FolderTemplate: "{title} ({year})/Season {season}",
		FileTemplate: "{title} - {episodeCode}", ImportMode: library.ModeLink, PollMinutes: 15, SearchHours: 6,
	}); err != nil {
		t.Fatalf("tv SetConfig: %v", err)
	}
	service, err := New(ctx, pool, Options{Movies: movieService, TV: tvService})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	t.Cleanup(service.Close)
	movieService.SetLibraryObserver(service)
	tvService.SetLibraryObserver(service)
	setEmbeddedSubtitles(t, service, false)
	if _, err := service.SaveProfile(ctx, Profile{ID: "french", Name: "French", Languages: []LanguagePreference{{Code: "fr"}}}); err != nil {
		t.Fatal(err)
	}

	if _, err := movieService.Add(ctx, movies.AddInput{Metadata: metadata.Title{Title: "Unknown"}, SubtitleProfileID: "missing"}); !errors.Is(err, movies.ErrInvalid) {
		t.Fatalf("an unknown subtitle profile must be refused: %v", err)
	}
	movie, err := movieService.Add(ctx, movies.AddInput{Metadata: metadata.Title{Title: "Fixture Movie", Year: 2020}, SubtitleProfileID: "french"})
	if err != nil || movie.SubtitleProfileID != "french" {
		t.Fatalf("add movie = %+v, %v", movie, err)
	}
	// A client that predates the field keeps the saved selection.
	if updated, err := movieService.Update(ctx, movie.ID, movies.UpdateInput{Movie: movie}); err != nil || updated.SubtitleProfileID != "french" {
		t.Fatalf("update without a selection = %q, %v", updated.SubtitleProfileID, err)
	}
	if err := service.DeleteProfile(ctx, "french"); !errors.Is(err, ErrConflict) {
		t.Fatalf("deleting a selected profile = %v", err)
	}

	series, err := tvService.Add(ctx, tv.AddInput{
		Metadata:  metadata.Title{IMDbID: "tt1111111", Title: "Fixture Series", Year: 2012, Type: "series"},
		Monitored: true, MonitorMode: "all", RootID: "tv", SubtitleProfileID: "french",
	})
	if err != nil || series.SubtitleProfileID == nil || *series.SubtitleProfileID != "french" {
		t.Fatalf("add series = %+v, %v", series, err)
	}
	importEpisode := func(number int) string {
		t.Helper()
		episode, err := tvService.AddEpisode(ctx, series.ID, tv.Episode{Title: "Episode", Season: 1, Number: number, AirDate: "2012-01-01", Monitored: true})
		if err != nil {
			t.Fatalf("AddEpisode: %v", err)
		}
		source := filepath.Join("incoming", "Fixture Series 2012 S01E0"+string(rune('0'+number))+" 1080p WEB-DL.mkv")
		if err := os.MkdirAll(filepath.Join(tvRoot, "incoming"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tvRoot, source), []byte("synthetic video"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := tvService.Import(ctx, tv.ImportInput{RootID: "tv", Path: filepath.ToSlash(source), SeriesID: series.ID}); err != nil {
			t.Fatalf("Import: %v", err)
		}
		service.scans.Wait()
		return episode.ID
	}
	languages := func(id string) []string {
		t.Helper()
		detail, err := service.Detail(ctx, KindEpisode, id, 1)
		if err != nil {
			t.Fatalf("Detail: %v", err)
		}
		out := []string{detail.Profile}
		for _, row := range detail.Wanted {
			out = append(out, row.Language)
		}
		return out
	}
	first := importEpisode(1)
	if got := languages(first); len(got) != 2 || got[0] != "french" || got[1] != "fr" {
		t.Fatalf("imported episode = %v, want the series profile", got)
	}

	none := movies.NoSubtitles
	if _, err := tvService.Update(ctx, series.ID, tv.Series{Monitored: true, SubtitleProfileID: &none}); err != nil {
		t.Fatalf("turn subtitles off: %v", err)
	}
	if got := languages(first); len(got) != 1 || got[0] != none {
		t.Fatalf("episode after none = %v, want no wanted rows", got)
	}
	second := importEpisode(2)
	if got := languages(second); len(got) != 1 || got[0] != none {
		t.Fatalf("later import = %v, want the series' none", got)
	}

	automatic := ""
	if _, err := tvService.Update(ctx, series.ID, tv.Series{Monitored: true, SubtitleProfileID: &automatic}); err != nil {
		t.Fatalf("back to default: %v", err)
	}
	for _, id := range []string{first, second} {
		if got := languages(id); len(got) != 2 || got[0] != "default" || got[1] != "en" {
			t.Fatalf("episode %s on the default profile = %v", id, got)
		}
	}
	if stored, err := tvService.Store.Get(ctx, series.ID); err != nil || *stored.SubtitleProfileID != "" {
		t.Fatalf("stored series selection = %v, %v", stored.SubtitleProfileID, err)
	}
}
