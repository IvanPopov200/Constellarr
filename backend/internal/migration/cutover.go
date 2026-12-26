package migration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/holds"
	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const (
	maxPathChecks  = 64
	maxListed      = 50
	pathsBodyBytes = 64 << 10
)

// PathCheck reports what Constellarr can do with one mapped folder before anything is applied.
type PathCheck struct {
	Path     string `json:"path"`
	Visible  bool   `json:"visible"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
	// Hardlinks is true when the folder shares a mount with the download folder, and absent when that cannot be told.
	Hardlinks *bool  `json:"hardlinks,omitempty"`
	Problem   string `json:"problem,omitempty"`
}

type AreaStatus struct {
	Area              string `json:"area"`
	Held              int    `json:"held"`
	WithFiles         int    `json:"withFiles"`
	Missing           int    `json:"missing"`
	Unregistered      int    `json:"unregistered"`
	Duplicates        int    `json:"duplicates"`
	DuplicatesChecked bool   `json:"duplicatesChecked"`
}

// StatusView is the verify step: what the migration holds and whether the library folders stayed clean.
type StatusView struct {
	Held int `json:"held"`
	// Importing is true while a started import still has items left; Finish waits for it.
	Importing  bool         `json:"importing"`
	Areas      []AreaStatus `json:"areas"`
	Duplicates []string     `json:"duplicates"`
	// Unregistered names what the old apps had on disk that Constellarr did not register; Finish leaves it unmonitored.
	Unregistered []string `json:"unregistered"`
}

// ActiveView is cheap enough for every page load: the hold count and the import to resume, if any.
type ActiveView struct {
	Held      int         `json:"held"`
	Importing bool        `json:"importing"`
	Plan      *PlanView   `json:"plan,omitempty"`
	Input     *ApplyInput `json:"input,omitempty"`
}

type FinishResult struct {
	Released          int      `json:"released"`
	Unmonitored       []string `json:"unmonitored"`
	JellyfinRefreshed bool     `json:"jellyfinRefreshed"`
	JellyfinError     string   `json:"jellyfinError,omitempty"`
	JellyfinErrorCode string   `json:"jellyfinErrorCode,omitempty"`
}

// ownedGap is something a source app had on disk that Constellarr never registered; searching for it would add a second copy.
type ownedGap struct {
	area, label string
	unmonitor   func(context.Context) error
}

func (s *Service) handleStatus(w http.ResponseWriter, r *http.Request) {
	view, err := s.Status(r.Context())
	respond(w, http.StatusOK, view, err)
}

func (s *Service) handleActive(w http.ResponseWriter, r *http.Request) {
	view, err := s.Active(r.Context())
	respond(w, http.StatusOK, view, err)
}

func (s *Service) handleFinish(w http.ResponseWriter, r *http.Request) {
	result, err := s.Finish(r.Context())
	respond(w, http.StatusOK, result, err)
}

func (s *Service) handlePaths(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Paths []string `json:"paths"`
	}
	if !decodeBody(w, r, &input, pathsBodyBytes) {
		return
	}
	if len(input.Paths) > maxPathChecks {
		respond(w, 0, nil, fmt.Errorf("%w: check at most %d folders at once", ErrInvalid, maxPathChecks))
		return
	}
	results := make([]*PathCheck, 0, len(input.Paths))
	for _, folder := range input.Paths {
		results = append(results, s.checkPath(strings.TrimSpace(folder)))
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

// hold keeps a migrated catalog item out of automatic search until Finish releases it, remembering what the source owned.
func (s *Service) hold(ctx context.Context, kind, key string, owned []string) error {
	if owned == nil {
		owned = []string{}
	}
	encoded, err := json.Marshal(owned)
	if err != nil {
		return errors.New("the item could not be held from automatic search")
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO migration_holds (kind, key, owned) VALUES (?1, ?2, ?3)
		 ON CONFLICT (kind, key) DO UPDATE SET owned = EXCLUDED.owned`, kind, key, string(encoded)); err != nil {
		return errors.New("the item could not be held from automatic search")
	}
	return nil
}

// unhold drops the hold for an item that could not be created, so verify counts only real catalog items.
func (s *Service) unhold(ctx context.Context, kind, key string) {
	_, _ = s.pool.Exec(ctx, `DELETE FROM migration_holds WHERE kind = ?1 AND key = ?2`, kind, key)
}

// importing reports a started plan that is still applying or has items left; an abandoned one stops counting when it expires.
func (s *Service) importing(ctx context.Context) (bool, error) {
	var busy bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM migration_plans p WHERE p.expires_at > ?3 AND json_type(p.data, '$.input') IS NOT NULL
		   AND (p.status = ?1 OR EXISTS (SELECT 1 FROM migration_plan_items i WHERE i.plan_id = p.id AND i.status = ?2)))`,
		statusApplying, itemPending, s.now()).Scan(&busy)
	if err != nil {
		return false, errors.New("the import progress could not be read")
	}
	return busy, nil
}

// Active returns the hold count and the most recent started import so any tab or device can resume it.
func (s *Service) Active(ctx context.Context) (ActiveView, error) {
	var view ActiveView
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM migration_holds`).Scan(&view.Held); err != nil {
		return view, errors.New("the migration hold could not be read")
	}
	importing, err := s.importing(ctx)
	if err != nil {
		return view, err
	}
	view.Importing = importing
	var id string
	err = s.pool.QueryRow(ctx,
		`SELECT id FROM migration_plans WHERE expires_at > ?2 AND json_type(data, '$.input') IS NOT NULL AND status <> ?1
		 ORDER BY updated_at DESC LIMIT 1`, statusFinished, s.now()).Scan(&id)
	if errors.Is(err, db.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return view, errors.New("the import progress could not be read")
	}
	plan, err := s.load(ctx, id)
	if err != nil {
		return view, err
	}
	planView, err := s.view(ctx, plan)
	if err != nil {
		return view, err
	}
	view.Plan, view.Input = &planView, plan.Input
	return view, nil
}

// Finish unmonitors what the old apps owned but Constellarr did not register, releases every hold, and asks Jellyfin for one scan.
func (s *Service) Finish(ctx context.Context) (FinishResult, error) {
	importing, err := s.importing(ctx)
	if err != nil {
		return FinishResult{}, err
	}
	if importing {
		return FinishResult{}, fmt.Errorf("%w: an import still has items left; continue it from the Apply step first, or wait %d minutes after its last batch for it to expire", ErrConflict, int(s.ttl.Minutes()))
	}
	var open bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM migration_holds) OR EXISTS (SELECT 1 FROM migration_plans WHERE json_type(data, '$.input') IS NOT NULL AND status <> ?1)`, statusFinished).Scan(&open); err != nil {
		return FinishResult{}, errors.New("the migration hold could not be read")
	}
	if !open {
		return FinishResult{}, fmt.Errorf("%w: there is no migration to finish; connect your apps to start one", ErrConflict)
	}
	gaps, err := s.ownedGaps(ctx)
	if err != nil {
		return FinishResult{}, err
	}
	result := FinishResult{Unmonitored: []string{}}
	for _, gap := range gaps {
		if err := gap.unmonitor(ctx); err != nil {
			return FinishResult{}, fmt.Errorf("%s could not be unmonitored, so the migration hold stays in place", gap.label)
		}
		result.Unmonitored = append(result.Unmonitored, gap.label)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return FinishResult{}, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM migration_holds`)
	if err != nil {
		return FinishResult{}, errors.New("the migration hold could not be released")
	}
	result.Released = int(tag.RowsAffected())
	if _, err := tx.Exec(ctx, `UPDATE migration_plans SET status = ?1, updated_at = ?2 WHERE json_type(data, '$.input') IS NOT NULL AND status <> ?1`,
		statusFinished, s.now()); err != nil {
		return FinishResult{}, errors.New("the migration could not be marked finished")
	}
	if _, err := tx.Exec(ctx, `UPDATE onboarding SET step = 'complete' WHERE id AND step = 'migration'`); err != nil {
		return FinishResult{}, errors.New("setup progress could not be saved")
	}
	if err := tx.Commit(ctx); err != nil {
		return FinishResult{}, errors.New("the migration could not be marked finished")
	}
	if s.movies != nil {
		refreshed, err := s.movies.Store.RefreshJellyfin(ctx)
		result.JellyfinRefreshed = refreshed
		if err != nil {
			result.JellyfinError = sentence(err.Error())
			if errors.Is(err, jellyfin.ErrCleartext) {
				result.JellyfinErrorCode = jellyfin.CleartextCode
			}
		}
	}
	return result, nil
}

// ownedGaps compares what each held item's source owned with the files Constellarr registered for it.
func (s *Service) ownedGaps(ctx context.Context) ([]ownedGap, error) {
	rows, err := s.pool.Query(ctx, `SELECT kind, key, owned FROM migration_holds WHERE json_array_length(owned) > 0 ORDER BY kind, key`)
	if err != nil {
		return nil, errors.New("the migration hold could not be read")
	}
	type held struct {
		Kind, Key string
		Owned     []string
	}
	var entries []held
	for rows.Next() {
		var entry held
		var owned string
		if err := rows.Scan(&entry.Kind, &entry.Key, &owned); err != nil || json.Unmarshal([]byte(owned), &entry.Owned) != nil {
			rows.Close()
			return nil, errors.New("the migration hold could not be read")
		}
		entries = append(entries, entry)
	}
	rows.Close()
	if rows.Err() != nil {
		return nil, errors.New("the migration hold could not be read")
	}
	var gaps []ownedGap
	for _, entry := range entries {
		var found []ownedGap
		switch {
		case entry.Kind == holds.Movie && s.movies != nil:
			found, err = s.movieGaps(ctx, entry.Key)
		case entry.Kind == holds.Series && s.tv != nil:
			found, err = s.seriesGaps(ctx, entry.Key, entry.Owned)
		case entry.Kind == holds.Artist && s.music != nil:
			found, err = s.albumGaps(ctx, entry.Key, entry.Owned)
		}
		if err != nil {
			return nil, err
		}
		gaps = append(gaps, found...)
	}
	return gaps, nil
}

func (s *Service) movieGaps(ctx context.Context, imdbID string) ([]ownedGap, error) {
	movie, err := s.movies.Store.FindIMDb(ctx, imdbID)
	if errors.Is(err, movies.ErrNotFound) || (err == nil && (!movie.Monitored || len(movie.Files) > 0)) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("the movie catalog could not be read")
	}
	return []ownedGap{{area: "movies", label: movieLabel(movie.Metadata.Title, movie.Metadata.Year), unmonitor: func(ctx context.Context) error {
		_, err := s.movies.Store.Patch(ctx, movie.ID, map[string]any{"monitored": false})
		return err
	}}}, nil
}

func (s *Service) seriesGaps(ctx context.Context, imdbID string, owned []string) ([]ownedGap, error) {
	series, err := s.tv.Store.FindIMDb(ctx, imdbID)
	if errors.Is(err, tv.ErrNotFound) || (err == nil && !series.Monitored) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("the TV catalog could not be read")
	}
	label := movieLabel(series.Metadata.Title, series.Metadata.Year)
	if slices.Contains(owned, "*") {
		return []ownedGap{{area: "tv", label: label + ": episodes could not be read from Sonarr", unmonitor: func(ctx context.Context) error {
			_, err := s.tv.Store.Patch(ctx, series.ID, map[string]any{"monitored": false})
			return err
		}}}, nil
	}
	episodes, err := s.tv.Store.Episodes(ctx, series.ID)
	if err != nil {
		return nil, errors.New("the episode list could not be read")
	}
	var ids, names []string
	for _, episode := range episodes {
		if episode.Monitored && len(episode.Files) == 0 && slices.Contains(owned, fmt.Sprintf("%d:%d", episode.Season, episode.Number)) {
			ids = append(ids, episode.ID)
			names = append(names, fmt.Sprintf("S%02dE%02d", episode.Season, episode.Number))
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return []ownedGap{{area: "tv", label: label + ": " + strings.Join(names, ", "), unmonitor: func(ctx context.Context) error {
		_, err := s.tv.Monitor(ctx, series.ID, tv.MonitorInput{EpisodeIDs: ids, Monitored: false})
		return err
	}}}, nil
}

func (s *Service) albumGaps(ctx context.Context, artistMBID string, owned []string) ([]ownedGap, error) {
	artist, err := s.music.Store.ArtistByMusicBrainz(ctx, artistMBID)
	if errors.Is(err, music.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("the music catalog could not be read")
	}
	var gaps []ownedGap
	for _, mbid := range owned {
		album, err := s.music.Store.AlbumByMusicBrainz(ctx, mbid)
		if errors.Is(err, music.ErrNotFound) || (err == nil && (!album.Monitored || len(album.Files) > 0)) {
			continue
		}
		if err != nil {
			return nil, errors.New("the music catalog could not be read")
		}
		gaps = append(gaps, ownedGap{area: "music", label: artist.Name + " - " + album.Title, unmonitor: func(ctx context.Context) error {
			_, err := s.music.MonitorAlbum(ctx, album.ID, music.AlbumMonitorInput{Monitored: false})
			return err
		}})
	}
	return gaps, nil
}

// checkPath never writes: writability comes from access(2) so a watched library sees no test files.
func (s *Service) checkPath(folder string) *PathCheck {
	check := &PathCheck{Path: folder}
	if folder == "" || !filepath.IsAbs(folder) {
		check.Problem = "Enter an absolute folder path on this server."
		return check
	}
	info, err := os.Stat(folder)
	if err != nil || !info.IsDir() {
		check.Problem = "Constellarr cannot see this folder; mount it into the Constellarr container."
		return check
	}
	check.Visible = true
	check.Readable = localDirectory(folder) == nil
	check.Writable = syscall.Access(folder, 0x2) == nil
	if s.downloads != nil {
		if same, known := sameMount(folder, s.downloads.Config().Directory); known {
			check.Hardlinks = &same
		}
	}
	switch {
	case !check.Readable:
		check.Problem = "Constellarr cannot read this folder; check its permissions."
	case !check.Writable:
		check.Problem = "This folder is read-only for Constellarr; existing files still import, but renames, subtitles, and new downloads cannot be saved here."
	case check.Hardlinks != nil && !*check.Hardlinks:
		check.Problem = "This folder is not on the same mount as the download folder, so new downloads are copied instead of hard-linked; mount one parent folder that holds both."
	}
	return check
}

// Status counts held items, their registered files, unregistered source files, and folders Jellyfin may show twice.
func (s *Service) Status(ctx context.Context) (StatusView, error) {
	view := StatusView{Areas: []AreaStatus{}, Duplicates: []string{}, Unregistered: []string{}}
	importing, err := s.importing(ctx)
	if err != nil {
		return StatusView{}, err
	}
	view.Importing = importing
	duplicate := func(root, dir string, names []string) {
		if len(view.Duplicates) < maxListed {
			view.Duplicates = append(view.Duplicates, fmt.Sprintf("%s: %s", filepath.Join(root, dir), strings.Join(names, ", ")))
		}
	}
	gaps, err := s.ownedGaps(ctx)
	if err != nil {
		return StatusView{}, err
	}
	unregistered := map[string]int{}
	for _, gap := range gaps {
		unregistered[gap.area]++
		if len(view.Unregistered) < maxListed {
			view.Unregistered = append(view.Unregistered, gap.label)
		}
	}
	areas := []struct {
		ready bool
		read  func(context.Context, func(root, dir string, names []string)) (AreaStatus, error)
	}{{s.movies != nil, s.movieStatus}, {s.tv != nil, s.seriesStatus}, {s.music != nil, s.musicStatus}}
	for _, entry := range areas {
		if !entry.ready {
			continue
		}
		area, err := entry.read(ctx, duplicate)
		if err != nil {
			return StatusView{}, err
		}
		area.Unregistered = unregistered[area.Area]
		view.Held += area.Held
		view.Areas = append(view.Areas, area)
	}
	return view, nil
}

func (s *Service) movieStatus(ctx context.Context, duplicate func(root, dir string, names []string)) (AreaStatus, error) {
	area := AreaStatus{Area: "movies", DuplicatesChecked: true}
	held, err := holds.Held(ctx, s.pool, holds.Movie)
	if err != nil || len(held) == 0 {
		return area, err
	}
	cfg, err := s.movies.Store.Config(ctx)
	if err != nil {
		return area, errors.New("the movie configuration could not be read")
	}
	catalog, err := s.movies.Store.List(ctx)
	if err != nil {
		return area, errors.New("the movie catalog could not be read")
	}
	roots := rootPaths(cfg.RootFolders)
	for _, movie := range catalog {
		if !held[movie.Metadata.IMDbID] {
			continue
		}
		area.Held++
		registered := map[string]bool{}
		for _, file := range movie.Files {
			registered[roots[file.RootID]+"|"+file.Path] = true
		}
		present := 0
		checked := map[string]bool{}
		for _, file := range movie.Files {
			root := roots[file.RootID]
			if _, err := library.Adopt(root, file.Path); err != nil {
				area.Missing++
				continue
			}
			present++
			dir := path.Dir(file.Path)
			if checked[root+"|"+dir] {
				continue
			}
			checked[root+"|"+dir] = true
			if names := extraCopies(root, dir, registered); len(names) > 0 {
				area.Duplicates++
				duplicate(root, dir, names)
			}
		}
		if present > 0 {
			area.WithFiles++
		}
	}
	return area, nil
}

func (s *Service) seriesStatus(ctx context.Context, duplicate func(root, dir string, names []string)) (AreaStatus, error) {
	area := AreaStatus{Area: "tv", DuplicatesChecked: true}
	held, err := holds.Held(ctx, s.pool, holds.Series)
	if err != nil || len(held) == 0 {
		return area, err
	}
	cfg, err := s.tv.Config(ctx)
	if err != nil {
		return area, errors.New("the TV configuration could not be read")
	}
	catalog, err := s.tv.Store.List(ctx)
	if err != nil {
		return area, errors.New("the TV catalog could not be read")
	}
	roots := rootPaths(cfg.RootFolders)
	for _, series := range catalog {
		if !held[series.Metadata.IMDbID] {
			continue
		}
		area.Held++
		episodes, err := s.tv.Store.Episodes(ctx, series.ID)
		if err != nil {
			return area, errors.New("the episode list could not be read")
		}
		registered := map[string]bool{}
		for _, episode := range episodes {
			for _, file := range episode.Files {
				registered[roots[file.RootID]+"|"+file.Path] = true
			}
		}
		checked := map[string]bool{}
		for _, episode := range episodes {
			present := false
			for _, file := range episode.Files {
				root := roots[file.RootID]
				if _, err := library.Adopt(root, file.Path); err != nil {
					area.Missing++
					continue
				}
				present = true
				dir := path.Dir(file.Path)
				if checked[root+"|"+dir] {
					continue
				}
				checked[root+"|"+dir] = true
				if names := sameEpisodeVideos(root, dir, registered); len(names) > 0 {
					area.Duplicates++
					duplicate(root, dir, names)
				}
			}
			if present {
				area.WithFiles++
			}
		}
	}
	return area, nil
}

// musicStatus leaves duplicates unchecked: tracks have no reliable second-copy signal.
func (s *Service) musicStatus(ctx context.Context, _ func(root, dir string, names []string)) (AreaStatus, error) {
	area := AreaStatus{Area: "music"}
	held, err := holds.Held(ctx, s.pool, holds.Artist)
	if err != nil || len(held) == 0 {
		return area, err
	}
	artists, err := s.music.Artists(ctx)
	if err != nil {
		return area, errors.New("the music catalog could not be read")
	}
	for _, artist := range artists {
		if !held[artist.MusicBrainzID] {
			continue
		}
		area.Held++
		for _, album := range artist.Albums {
			present := false
			for _, file := range album.Files {
				if file.Missing {
					area.Missing++
				} else {
					present = true
				}
			}
			if present {
				area.WithFiles++
			}
		}
	}
	return area, nil
}

var (
	// Jellyfin stacks cd1/part1 files and lists -featurette style files as extras, so neither is a second copy.
	stackedPart = regexp.MustCompile(`(?i)[ ._\-\[(](cd|dvd|part|pt|dis[ck])[ ._-]*\d+`)
	extraSuffix = regexp.MustCompile(`(?i)-(behindthescenes|deleted|deletedscene|featurette|interview|scene|short|extra|clip|other|trailer|sample)$`)
)

func jellyfinCompanion(video string) bool {
	stem := strings.TrimSuffix(path.Base(video), path.Ext(video))
	return stackedPart.MatchString(stem) || extraSuffix.MatchString(stem)
}

// extraCopies lists unregistered videos beside a registered movie, skipping Jellyfin versions ("Folder - 2160p"), parts and extras.
func extraCopies(root, dir string, registered map[string]bool) []string {
	videos, err := library.VideoFiles(root, dir)
	if err != nil {
		return nil
	}
	var extra []string
	for _, video := range videos {
		if registered[root+"|"+video] || jellyfinCompanion(video) || strings.HasPrefix(path.Base(video), path.Base(dir)+" - ") {
			continue
		}
		extra = append(extra, path.Base(video))
	}
	return extra
}

// sameEpisodeVideos returns videos in one folder that claim an episode another video there also claims, when one is unregistered.
func sameEpisodeVideos(root, dir string, registered map[string]bool) []string {
	videos, err := library.VideoFiles(root, dir)
	if err != nil || len(videos) < 2 {
		return nil
	}
	byEpisode := map[string][]string{}
	for _, video := range videos {
		identity, ok := library.ParseEpisode(video)
		if !ok || jellyfinCompanion(video) {
			continue
		}
		for _, number := range identity.Numbers {
			key := fmt.Sprintf("%d:%d", identity.Season, number)
			byEpisode[key] = append(byEpisode[key], video)
		}
	}
	for _, claimed := range byEpisode {
		if len(claimed) > 1 && slices.ContainsFunc(claimed, func(video string) bool { return !registered[root+"|"+video] }) {
			return baseNames(claimed)
		}
	}
	return nil
}

func rootPaths(folders []movies.RootFolder) map[string]string {
	roots := make(map[string]string, len(folders))
	for _, folder := range folders {
		roots[folder.ID] = folder.Path
	}
	return roots
}

func baseNames(paths []string) []string {
	names := make([]string, len(paths))
	for i, name := range paths {
		names[i] = path.Base(name)
	}
	return names
}

// applyAlbumFiles registers Lidarr's track files for one album where they already are.
func (s *Service) applyAlbumFiles(ctx context.Context, plan *Plan, item PlanItem, resolver *resolver) (string, string) {
	if !resolver.input.Music || !resolver.input.Files {
		return itemSkipped, "existing music file import was not requested"
	}
	if s.music == nil {
		return itemFailed, ErrUnready.Error()
	}
	parts := splitTarget(item.Target, 2)
	if len(parts) != 2 {
		return itemFailed, "the album files item is invalid"
	}
	artistID, err := parseID(parts[0])
	albumID, albumErr := parseID(parts[1])
	if err != nil || albumErr != nil {
		return itemFailed, "the album files item is invalid"
	}
	artist, ok := plan.artist(artistID)
	if !ok {
		return itemFailed, "the artist is not part of this plan"
	}
	var album *MusicAlbumPlan
	for i := range artist.Albums {
		if artist.Albums[i].ID == albumID {
			album = &artist.Albums[i]
		}
	}
	if album == nil {
		return itemFailed, "the album is not part of this plan"
	}
	rootID, reason, skip := resolver.root(MediaMusic, artist.RootPath)
	if reason != "" {
		return itemStatus(skip), reason
	}
	stored, err := s.music.Store.AlbumByMusicBrainz(ctx, album.MusicBrainzID)
	if err != nil {
		return itemSkipped, "the album is not imported yet"
	}
	registered := map[string]bool{}
	for _, file := range stored.Files {
		if file.RootID == rootID {
			registered[file.Path] = true
		}
	}
	mapping := resolver.input.MusicRoots[artist.RootPath]
	var adopt []music.AdoptFile
	missing := 0
	for _, file := range album.Files {
		relative := cleanRelativePath(file.Path)
		// One unusable track (absent, empty, or a symlink) must not keep the rest of the album out.
		if _, err := library.Adopt(mapping, relative); relative == "" || err != nil {
			missing++
			continue
		}
		if !registered[relative] {
			adopt = append(adopt, music.AdoptFile{Path: relative, Format: file.Format, BitrateKbps: file.BitrateKbps, Disc: file.Disc, Number: file.Number})
		}
	}
	if len(adopt) == 0 && missing == len(album.Files) {
		return itemSkipped, "none of the album's files are usable at the mapped local path; nothing was changed"
	}
	// The files carry the disc and track numbers of Lidarr's edition, so an album already here follows it too.
	if album.EditionID != "" && stored.EditionID != album.EditionID {
		if _, err := s.music.UseEdition(ctx, stored.ID, album.EditionID); err != nil {
			return itemFailed, err.Error()
		}
	}
	if len(adopt) > 0 {
		if _, err := s.music.Adopt(ctx, stored.ID, rootID, adopt); err != nil {
			return itemFailed, err.Error()
		}
	}
	message := fmt.Sprintf("%d existing file(s) registered in place", len(album.Files)-missing)
	if missing > 0 {
		message += fmt.Sprintf("; %d file(s) were missing or unusable at the mapped local path", missing)
	}
	return itemDone, message
}
