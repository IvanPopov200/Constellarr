package migration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
)

// Hold kinds match the automation checks in the movies, tv, and music packages.
const (
	holdMovie  = "movie"
	holdSeries = "series"
	holdArtist = "artist"

	maxPathChecks  = 64
	maxDuplicates  = 50
	pathsBodyBytes = 64 << 10
)

// PathCheck reports what Constellarr can do with one mapped folder before anything is applied.
type PathCheck struct {
	Path     string `json:"path"`
	Visible  bool   `json:"visible"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
	// Hardlinks is true when the folder shares a filesystem with the download folder.
	Hardlinks *bool  `json:"hardlinks,omitempty"`
	Problem   string `json:"problem,omitempty"`
}

type AreaStatus struct {
	Area       string `json:"area"`
	Held       int    `json:"held"`
	WithFiles  int    `json:"withFiles"`
	Missing    int    `json:"missing"`
	Duplicates int    `json:"duplicates"`
}

// StatusView is the verify step: what the migration holds and whether the library folders stayed clean.
type StatusView struct {
	Held       int          `json:"held"`
	Areas      []AreaStatus `json:"areas"`
	Duplicates []string     `json:"duplicates"`
}

type FinishResult struct {
	Released          int    `json:"released"`
	JellyfinRefreshed bool   `json:"jellyfinRefreshed"`
	JellyfinError     string `json:"jellyfinError,omitempty"`
}

func (s *Service) handleStatus(w http.ResponseWriter, r *http.Request) {
	view, err := s.Status(r.Context())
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

// hold keeps a migrated catalog item out of automatic search until Finish releases it.
func (s *Service) hold(ctx context.Context, kind, key string) error {
	if _, err := s.pool.Exec(ctx, `INSERT INTO migration_holds (kind, key) VALUES ($1, $2) ON CONFLICT DO NOTHING`, kind, key); err != nil {
		return errors.New("the item could not be held from automatic search")
	}
	return nil
}

// Finish releases every migration hold and asks Jellyfin for the single library scan the migration skipped.
func (s *Service) Finish(ctx context.Context) (FinishResult, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM migration_holds`)
	if err != nil {
		return FinishResult{}, errors.New("the migration hold could not be released")
	}
	result := FinishResult{Released: int(tag.RowsAffected())}
	if s.movies != nil {
		refreshed, err := s.movies.RefreshJellyfin(ctx)
		result.JellyfinRefreshed = refreshed
		if err != nil {
			result.JellyfinError = sentence(err.Error())
		}
	}
	return result, nil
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
		if downloads := s.downloads.Config().Directory; downloads != "" {
			if a, ok := device(folder); ok {
				if b, ok := device(downloads); ok {
					same := a == b
					check.Hardlinks = &same
				}
			}
		}
	}
	switch {
	case !check.Readable:
		check.Problem = "Constellarr cannot read this folder; check its permissions."
	case !check.Writable:
		check.Problem = "This folder is read-only for Constellarr; existing files still import, but renames, subtitles, and new downloads cannot be saved here."
	case check.Hardlinks != nil && !*check.Hardlinks:
		check.Problem = "This folder is on a different filesystem from the download folder, so new downloads are copied instead of hard-linked."
	}
	return check
}

func device(folder string) (uint64, bool) {
	info, err := os.Stat(folder)
	if err != nil {
		return 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(stat.Dev), true
}

// Status counts held items, their registered files, and any folder holding two copies of the same title.
func (s *Service) Status(ctx context.Context) (StatusView, error) {
	view := StatusView{Areas: []AreaStatus{}, Duplicates: []string{}}
	duplicate := func(root, dir string, names []string) {
		if len(view.Duplicates) < maxDuplicates {
			view.Duplicates = append(view.Duplicates, fmt.Sprintf("%s: %s", filepath.Join(root, dir), strings.Join(names, ", ")))
		}
	}
	if s.movies != nil {
		area, err := s.movieStatus(ctx, duplicate)
		if err != nil {
			return StatusView{}, err
		}
		view.Areas = append(view.Areas, area)
	}
	if s.tv != nil {
		area, err := s.seriesStatus(ctx, duplicate)
		if err != nil {
			return StatusView{}, err
		}
		view.Areas = append(view.Areas, area)
	}
	if s.music != nil {
		area, err := s.musicStatus(ctx)
		if err != nil {
			return StatusView{}, err
		}
		view.Areas = append(view.Areas, area)
	}
	for _, area := range view.Areas {
		view.Held += area.Held
	}
	return view, nil
}

func (s *Service) movieStatus(ctx context.Context, duplicate func(root, dir string, names []string)) (AreaStatus, error) {
	area := AreaStatus{Area: "movies"}
	held, err := movies.HeldByMigration(ctx, s.pool, holdMovie)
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
	checked := map[string]bool{}
	for _, movie := range catalog {
		if !held[movie.Metadata.IMDbID] {
			continue
		}
		area.Held++
		present := 0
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
			if videos, err := library.VideoFiles(root, dir); err == nil && len(videos) > 1 {
				area.Duplicates++
				duplicate(root, dir, baseNames(videos))
			}
		}
		if present > 0 {
			area.WithFiles++
		}
	}
	return area, nil
}

func (s *Service) seriesStatus(ctx context.Context, duplicate func(root, dir string, names []string)) (AreaStatus, error) {
	area := AreaStatus{Area: "tv"}
	held, err := movies.HeldByMigration(ctx, s.pool, holdSeries)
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
	checked := map[string]bool{}
	for _, series := range catalog {
		if !held[series.Metadata.IMDbID] {
			continue
		}
		area.Held++
		episodes, err := s.tv.Store.Episodes(ctx, series.ID)
		if err != nil {
			return area, errors.New("the episode list could not be read")
		}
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
				if names := sameEpisodeVideos(root, dir); len(names) > 0 {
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

func (s *Service) musicStatus(ctx context.Context) (AreaStatus, error) {
	area := AreaStatus{Area: "music"}
	held, err := movies.HeldByMigration(ctx, s.pool, holdArtist)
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

// sameEpisodeVideos returns the videos in one folder that claim an episode another video there also claims.
func sameEpisodeVideos(root, dir string) []string {
	videos, err := library.VideoFiles(root, dir)
	if err != nil || len(videos) < 2 {
		return nil
	}
	byEpisode := map[string][]string{}
	for _, video := range videos {
		identity, ok := library.ParseEpisode(video)
		if !ok {
			continue
		}
		for _, number := range identity.Numbers {
			key := fmt.Sprintf("%d:%d", identity.Season, number)
			byEpisode[key] = append(byEpisode[key], path.Base(video))
		}
	}
	for _, names := range byEpisode {
		if len(names) > 1 {
			return names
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
		if relative == "" || localFileExists(mapping, relative) != nil {
			missing++
			continue
		}
		if !registered[relative] {
			adopt = append(adopt, music.AdoptFile{Path: relative, Format: file.Format, BitrateKbps: file.BitrateKbps, Disc: file.Disc, Number: file.Number})
		}
	}
	if len(adopt) == 0 && missing == len(album.Files) {
		return itemSkipped, "none of the album's files are present at the mapped local path; nothing was changed"
	}
	if len(adopt) > 0 {
		if _, err := s.music.Adopt(ctx, stored.ID, rootID, adopt); err != nil {
			return itemFailed, err.Error()
		}
	}
	message := fmt.Sprintf("%d existing file(s) registered in place", len(album.Files)-missing)
	if missing > 0 {
		message += fmt.Sprintf("; %d file(s) were not found at the mapped local path", missing)
	}
	return itemDone, message
}
