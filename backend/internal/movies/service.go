package movies

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

var ErrNotConfigured = downloads.ErrNotConfigured

const (
	releaseIDLimit     = 128
	bulkIDLimit        = 500
	metadataQueryLimit = 256
	metadataPageLimit  = 100
)

func New(ctx context.Context, pool *db.Pool, manager *downloads.Manager) (*Service, error) {
	if pool == nil {
		return nil, errors.New("movies: a database pool is required")
	}
	if manager == nil {
		return nil, errors.New("movies: the download manager is required")
	}
	defaults := defaultConfig(manager.Config().Directory)
	store, err := NewStore(ctx, pool, defaults)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(defaults.RootFolders[0].Path, 0o755); err != nil {
		return nil, errors.New("movies: the default library root could not be created")
	}
	service := &Service{Store: store, Downloads: manager, wake: make(chan struct{}, 1)}
	manager.OnFinished(service.Wake)
	return service, nil
}

func defaultConfig(directory string) Config {
	metadataURL := "https://www.omdbapi.com/"
	metadataKey := strings.TrimSpace(os.Getenv("OMDB_API_KEY"))
	return Config{
		RootFolders:         []RootFolder{{ID: "movies", Path: filepath.Join(directory, "library", "movies")}},
		FolderTemplate:      "{title} ({year}) [imdb-{imdbId}]",
		FileTemplate:        "{title} ({year}) [{quality}]",
		ImportMode:          library.ModeLink,
		WriteNFO:            true,
		PollMinutes:         15,
		SearchHours:         6,
		MinimumAvailability: "released",
		ReleaseRegion:       defaultReleaseRegion,
		RetryFailed:         true,
		MetadataURL:         envValue("OMDB_URL", metadataURL),
		MetadataAPIKey:      metadataKey,
		TMDBAPIKey:          strings.TrimSpace(os.Getenv("TMDB_API_KEY")),
		JellyfinURL:         strings.TrimSpace(os.Getenv("JELLYFIN_URL")),
		JellyfinAPIKey:      strings.TrimSpace(os.Getenv("JELLYFIN_API_KEY")),
		JellyfinPublicURL:   strings.TrimSpace(os.Getenv("JELLYFIN_PUBLIC_URL")),
		WebhookURL:          strings.TrimSpace(os.Getenv("IMPORT_WEBHOOK_URL")),
	}
}

func envValue(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func (s *Service) List(ctx context.Context) ([]Movie, error) {
	movies, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	return s.decorate(ctx, movies)
}

func (s *Service) decorate(ctx context.Context, movies []Movie) ([]Movie, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	profiles, err := s.Store.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	acquisitions, err := s.Store.Acquisitions(ctx)
	if err != nil {
		return nil, err
	}
	byProfile := make(map[string]quality.Profile, len(profiles))
	for _, profile := range profiles {
		byProfile[profile.ID] = profile
	}
	byMovie := make(map[string][]Acquisition)
	for _, acquisition := range acquisitions {
		byMovie[acquisition.MovieID] = append(byMovie[acquisition.MovieID], acquisition)
	}
	for i := range movies {
		profile, ok := byProfile[movies[i].ProfileID]
		s.applyState(ctx, cfg, profile, ok, byMovie[movies[i].ID], &movies[i])
	}
	return movies, nil
}

func (s *Service) decorated(ctx context.Context, movie Movie) (Movie, error) {
	movies, err := s.decorate(ctx, []Movie{movie})
	if err != nil {
		return Movie{}, err
	}
	return movies[0], nil
}

func (s *Service) applyState(ctx context.Context, cfg Config, profile quality.Profile, hasProfile bool, acquisitions []Acquisition, movie *Movie) {
	files, present := annotateFiles(cfg, movie.Files)
	movie.Files = files
	movie.Error = ""
	movie.JobID = ""
	movie.JobProtocol = ""
	movie.Progress, movie.Step, movie.StepPercent = nil, "", nil
	latest := latestAcquisition(acquisitions)
	switch {
	case latest != nil && latest.Status != "import-failed" && latest.Status != "imported":
		movie.JobID = latest.JobID
		job, err := s.Downloads.Get(ctx, latest.JobID)
		movie.JobProtocol = job.Protocol
		movie.Step, movie.StepPercent = job.Step, job.StepPercent
		switch {
		// A failed download stays failed until it is retried from the queue.
		case latest.Status == "failed" && (err != nil || job.Status == "completed" || job.Status == "failed" || job.Status == "cancelled"):
			movie.Status = "failed"
			movie.Error = truncate(latest.Error, maxTextRunes)
		case err == nil && job.Status == "completed":
			movie.Status = "importing"
		case err == nil && (job.Status == "paused" || job.Status == "cancelled"):
			movie.Status = job.Status
		case err == nil && job.Status == "failed":
			movie.Status = "failed"
			movie.Error = truncate(firstNonEmpty(latest.Error, job.Error, "download failed"), maxTextRunes)
		default:
			movie.Status = "downloading"
			if err == nil && job.Status == "downloading" && job.Step == "" {
				movie.Progress = new(transferPercent(job))
			}
		}
	case latest != nil && latest.Status == "import-failed":
		movie.Status = "import-failed"
		movie.Error = truncate(latest.Error, maxTextRunes)
	case len(present) > 0:
		if !movie.Monitored || !hasProfile || !profile.Upgrade || quality.Satisfied(profile, *bestCurrent(profile, present)) {
			movie.Status = "available"
		} else {
			movie.Status = "cutoff-unmet"
		}
	case !movie.Monitored:
		movie.Status = "unmonitored"
	case availabilityReached(*movie, cfg):
		movie.Status = "wanted"
	default:
		movie.Status = "missing"
	}
}

func transferPercent(job downloads.Job) int {
	switch {
	case job.BytesTotal > 0:
		return int(min(100, job.BytesDone*100/job.BytesTotal))
	case job.SegmentsTotal > 0:
		return min(100, job.SegmentsDone*100/job.SegmentsTotal)
	}
	return 0
}

func latestAcquisition(acquisitions []Acquisition) *Acquisition {
	var fallback *Acquisition
	for i := range acquisitions {
		status := acquisitions[i].Status
		if status == "superseded" {
			continue
		}
		if fallback == nil {
			fallback = &acquisitions[i]
		}
		// An active replacement outranks an older failure even if both share the same timestamp.
		if status == "queued" || status == "downloading" || status == "paused" || status == "importing" || status == "" {
			return &acquisitions[i]
		}
	}
	return fallback
}

func annotateFiles(cfg Config, files []File) ([]File, []File) {
	annotated := make([]File, len(files))
	copy(annotated, files)
	present := make([]File, 0, len(files))
	for i := range annotated {
		if !filePresent(cfg, annotated[i]) {
			annotated[i].Missing = true
			continue
		}
		annotated[i].Missing = false
		present = append(present, annotated[i])
	}
	return annotated, present
}

func presentFiles(cfg Config, files []File) []File {
	present := make([]File, 0, len(files))
	for _, file := range files {
		if filePresent(cfg, file) {
			present = append(present, file)
		}
	}
	return present
}

func filePresent(cfg Config, file File) bool {
	root, ok := rootByID(cfg, file.RootID)
	if !ok {
		return false
	}
	handle, err := library.Open(root.Path, file.Path)
	if err != nil {
		return false
	}
	info, err := handle.Stat()
	handle.Close()
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func bestCurrent(profile quality.Profile, files []File) *quality.Current {
	var best *quality.Current
	rank := func(id string) int {
		if index := slices.Index(profile.Qualities, id); index >= 0 {
			return index
		}
		if index := slices.Index(quality.Qualities, id); index >= 0 {
			return len(profile.Qualities) + index
		}
		return len(profile.Qualities) + len(quality.Qualities)
	}
	for _, file := range files {
		candidate := quality.Current{Quality: file.Quality, Score: file.Score}
		if best != nil {
			candidateResolution, bestResolution := quality.Parse(file.Quality).Resolution, quality.Parse(best.Quality).Resolution
			if !slices.Contains(profile.Qualities, best.Quality) && bestResolution > candidateResolution {
				continue
			}
			if (slices.Contains(profile.Qualities, file.Quality) || candidateResolution <= bestResolution) &&
				(rank(file.Quality) > rank(best.Quality) || (rank(file.Quality) == rank(best.Quality) && file.Score <= best.Score)) {
				continue
			}
		}
		best = &candidate
	}
	return best
}

func availabilityReached(movie Movie, cfg Config) bool {
	if cfg.MinimumAvailability == "announced" {
		return true
	}
	if date, ok := parseReleasedDate(movie.Metadata.Released); ok {
		now := time.Now().UTC()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return !date.After(today)
	}
	return movie.Metadata.Year > 0 && movie.Metadata.Year < time.Now().UTC().Year()
}

func parseReleasedDate(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	for _, layout := range releasedLayouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

func rootByID(cfg Config, id string) (RootFolder, bool) {
	for _, root := range cfg.RootFolders {
		if root.ID == id {
			return root, true
		}
	}
	return RootFolder{}, false
}

func (s *Service) chooseRoot(cfg Config, id string) (RootFolder, error) {
	if id = strings.TrimSpace(id); id != "" {
		if root, ok := rootByID(cfg, id); ok {
			return root, nil
		}
		return RootFolder{}, fmt.Errorf("%w: root folder does not exist", ErrInvalid)
	}
	if len(cfg.RootFolders) == 0 {
		return RootFolder{}, fmt.Errorf("%w: add a root folder in movie configuration first", ErrInvalid)
	}
	return cfg.RootFolders[0], nil
}

func (s *Service) chooseProfile(ctx context.Context, id string) (quality.Profile, error) {
	if id = strings.TrimSpace(id); id != "" {
		return s.requireProfileByID(ctx, id)
	}
	profiles, err := s.Store.Profiles(ctx)
	if err != nil {
		return quality.Profile{}, err
	}
	if len(profiles) == 0 {
		return quality.Profile{}, fmt.Errorf("%w: create a quality profile first", ErrInvalid)
	}
	return profiles[0], nil
}

func (s *Service) requireProfileByID(ctx context.Context, id string) (quality.Profile, error) {
	profile, err := s.Store.Profile(ctx, strings.TrimSpace(id))
	if errors.Is(err, ErrNotFound) {
		return quality.Profile{}, fmt.Errorf("%w: quality profile does not exist", ErrInvalid)
	}
	if err != nil {
		return quality.Profile{}, err
	}
	return profile, nil
}

func (s *Service) requireProfile(ctx context.Context, movie Movie) (quality.Profile, error) {
	if movie.ProfileID == "" {
		return s.chooseProfile(ctx, "")
	}
	return s.requireProfileByID(ctx, movie.ProfileID)
}

// TMDB returns a client for the saved settings: a personal key calls TMDB directly, otherwise requests go through the metadata proxy.
func (s *Service) TMDB(ctx context.Context) (*metadata.TMDB, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := cfg.TMDBSource()
	if !ok {
		return nil, fmt.Errorf("%w: TMDB needs the Constellarr metadata proxy or a personal TMDB key in Settings › Connections", ErrNotConfigured)
	}
	return cfg.TMDBClient(s.Store.pool, base)
}

func (s *Service) metadataConfigured(cfg Config) bool {
	return cfg.HasMetadata()
}

func (s *Service) metadataClient(ctx context.Context) (*metadata.Client, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	if !s.metadataConfigured(cfg) {
		return nil, fmt.Errorf("movies: OMDb API key is not configured: %w", ErrNotConfigured)
	}
	client, err := cfg.MetadataClient()
	if err != nil {
		return nil, fmt.Errorf("movies: %w", err)
	}
	return client, nil
}

// lookup answers from the shared cache unless fresh, so adding a title just shown in search or a poster costs no request.
func (s *Service) lookup(ctx context.Context, cfg Config, imdbID string, fresh bool) (metadata.Title, error) {
	client, err := cfg.MetadataClient()
	if err != nil {
		return metadata.Title{}, fmt.Errorf("movies: %w", err)
	}
	if fresh {
		client = client.Fresh()
	}
	title, err := client.Lookup(ctx, imdbID)
	if err != nil {
		return metadata.Title{}, fmt.Errorf("movies: %w", err)
	}
	if title.IMDbID == "" {
		title.IMDbID = imdbID
	}
	return title, nil
}

// fetchReleaseDates reads TMDB release dates for the configured region.
func (s *Service) fetchReleaseDates(ctx context.Context, cfg Config, imdbID string, fresh bool) (metadata.ReleaseDates, error) {
	base, ok := cfg.TMDBSource()
	if !ok {
		return metadata.ReleaseDates{}, ErrNotConfigured
	}
	client, err := cfg.TMDBClient(s.Store.pool, base)
	if err != nil {
		return metadata.ReleaseDates{}, fmt.Errorf("movies: %w", err)
	}
	found, err := client.Find(ctx, imdbID)
	if err != nil {
		return metadata.ReleaseDates{}, fmt.Errorf("movies: %w", err)
	}
	if found.MediaType != "movie" || found.ID <= 0 {
		return metadata.ReleaseDates{}, fmt.Errorf("movies: %w", &metadata.Error{Op: "find", Kind: "not found", Source: "TMDB"})
	}
	if fresh {
		client = client.Live()
	}
	dates, err := client.ReleaseDates(ctx, found.ID, cfg.ReleaseRegion)
	if err != nil {
		return metadata.ReleaseDates{}, fmt.Errorf("movies: %w", err)
	}
	return dates, nil
}

func (s *Service) Add(ctx context.Context, input AddInput) (Movie, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return Movie{}, err
	}
	root, err := s.chooseRoot(cfg, input.RootID)
	if err != nil {
		return Movie{}, err
	}
	profile, err := s.chooseProfile(ctx, input.ProfileID)
	if err != nil {
		return Movie{}, err
	}
	subtitleProfileID, err := s.Store.SubtitleProfile(ctx, input.SubtitleProfileID)
	if err != nil {
		return Movie{}, err
	}
	imdbID := strings.ToLower(strings.TrimSpace(input.IMDbID))
	if imdbID == "" {
		imdbID = strings.ToLower(strings.TrimSpace(input.Metadata.IMDbID))
	}
	if imdbID != "" && !metadata.ValidIMDbID(imdbID) {
		return Movie{}, fmt.Errorf("%w: IMDb ID must look like tt1234567", ErrInvalid)
	}
	if imdbID != "" {
		existing, err := s.Store.FindIMDb(ctx, imdbID)
		if err == nil {
			return s.decorated(ctx, existing)
		}
		if !errors.Is(err, ErrNotFound) {
			return Movie{}, err
		}
	}
	movie := Movie{
		ID:                rand.Text(),
		Metadata:          input.Metadata,
		Monitored:         input.Monitored,
		AutoDownload:      input.Monitored,
		ProfileID:         profile.ID,
		RootID:            root.ID,
		Tags:              normalizeList(input.Tags),
		SubtitleProfileID: subtitleProfileID,
		Collection:        strings.TrimSpace(input.Collection),
		Files:             []File{},
	}
	if input.AutoDownload != nil {
		movie.AutoDownload = *input.AutoDownload
	}
	looked := false
	switch {
	case imdbID != "" && s.metadataConfigured(cfg):
		title, err := s.lookup(ctx, cfg, imdbID, false)
		if err != nil {
			return Movie{}, err
		}
		movie.Metadata, looked = title, true
	case imdbID != "":
		// Without a provider the IMDb ID is only a manual claim next to real title data.
		if strings.TrimSpace(input.Metadata.Title) == "" {
			return Movie{}, fmt.Errorf("movies: OMDb API key is not configured: %w", ErrNotConfigured)
		}
		movie.Metadata.IMDbID = imdbID
		movie.Metadata.Rating = nil
		movie.Metadata.Votes = 0
	default:
		if strings.TrimSpace(movie.Metadata.Title) == "" {
			return Movie{}, fmt.Errorf("%w: provide an IMDb ID or a movie title", ErrInvalid)
		}
		movie.Metadata.IMDbID = ""
		movie.Metadata.Rating = nil
		movie.Metadata.Votes = 0
	}
	if imdbID != "" {
		if dates, err := s.fetchReleaseDates(ctx, cfg, imdbID, false); err == nil {
			movie.ReleaseDates = dates
		}
	}
	saved, err := s.Store.Save(ctx, movie)
	if err != nil {
		return Movie{}, err
	}
	if saved.ID != movie.ID {
		// A concurrent add already owns this IMDb identity.
		return s.decorated(ctx, saved)
	}
	_ = s.Store.Event(ctx, saved.ID, "added", truncate("Added "+movieLabel(saved), maxTextRunes))
	if looked || movie.ReleaseDates.Any() {
		_ = s.recordTask(ctx, "metadata:"+saved.ID)
	}
	return s.decorated(ctx, saved)
}

func movieLabel(movie Movie) string {
	label := strings.TrimSpace(movie.Metadata.Title)
	if movie.Metadata.Year > 0 {
		label += fmt.Sprintf(" (%d)", movie.Metadata.Year)
	}
	if label == "" {
		label = movie.ID
	}
	return label
}

func (s *Service) Update(ctx context.Context, id string, input UpdateInput) (Movie, error) {
	fields := map[string]any{
		"monitored":  input.Monitored,
		"tags":       normalizeList(input.Tags),
		"collection": strings.TrimSpace(input.Collection),
	}
	if input.AutoDownload != nil {
		fields["autoDownload"] = *input.AutoDownload
	}
	if profileID := strings.TrimSpace(input.ProfileID); profileID != "" {
		if _, err := s.requireProfileByID(ctx, profileID); err != nil {
			return Movie{}, err
		}
		fields["profileId"] = profileID
	}
	if rootID := strings.TrimSpace(input.RootID); rootID != "" {
		cfg, err := s.Store.Config(ctx)
		if err != nil {
			return Movie{}, err
		}
		if _, ok := rootByID(cfg, rootID); !ok {
			return Movie{}, fmt.Errorf("%w: root folder does not exist", ErrInvalid)
		}
		fields["rootId"] = rootID
	}
	subtitlesChanged := false
	if input.SubtitleProfileID != nil {
		subtitleProfileID, err := s.Store.SubtitleProfile(ctx, *input.SubtitleProfileID)
		if err != nil {
			return Movie{}, err
		}
		current, err := s.Store.Get(ctx, id)
		if err != nil {
			return Movie{}, err
		}
		fields["subtitleProfileId"], subtitlesChanged = subtitleProfileID, subtitleProfileID != current.SubtitleProfileID
	}
	saved, err := s.Store.Patch(ctx, id, fields)
	if err != nil {
		return Movie{}, err
	}
	if subtitlesChanged && s.observer != nil {
		s.observer.SubtitleProfileChanged(ctx, "movie", []string{saved.ID})
	}
	return s.decorated(ctx, saved)
}

func (s *Service) Remove(ctx context.Context, id string, deleteFiles bool) error {
	return s.withMovieLock(ctx, id, func(ctx context.Context) error {
		movie, err := s.Store.Get(ctx, id)
		if err != nil {
			return err
		}
		cfg, err := s.Store.Config(ctx)
		if err != nil {
			return err
		}
		if err := s.Downloads.CancelFor(ctx, "movie", id); err != nil {
			return err
		}
		if deleteFiles {
			if err := s.eraseFiles(ctx, cfg, movie.Files); err != nil {
				return err
			}
		}
		if err := s.Store.Delete(ctx, id); err != nil {
			return err
		}
		if s.observer != nil {
			s.observer.VideosRemoved(ctx, "movie", []string{id})
		}
		return nil
	})
}

// DeleteFile permanently deletes one file with its subtitles and stops monitoring the movie, so nothing downloads it again on its own.
func (s *Service) DeleteFile(ctx context.Context, id, rootID, path string) (Movie, error) {
	var saved Movie
	err := s.withMovieLock(ctx, id, func(ctx context.Context) error {
		movie, err := s.Store.Get(ctx, id)
		if err != nil {
			return err
		}
		cfg, err := s.Store.Config(ctx)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(movie.Files, func(file File) bool { return file.RootID == rootID && file.Path == path })
		if index < 0 {
			return ErrNotFound
		}
		if _, ok := rootByID(cfg, rootID); !ok {
			return fmt.Errorf("%w: the root folder of this file is no longer configured", ErrConflict)
		}
		if err := s.eraseFiles(ctx, cfg, movie.Files[index:index+1]); err != nil {
			return err
		}
		files := slices.Delete(slices.Clone(movie.Files), index, index+1)
		if saved, err = s.Store.Patch(ctx, id, map[string]any{"files": files, "monitored": false}); err != nil {
			return err
		}
		if len(files) == 0 {
			// The release that brought the file can be downloaded again on purpose.
			if _, err := s.Store.pool.Exec(ctx, `UPDATE movie_acquisitions SET status = 'superseded' WHERE movie_id = ?1 AND status = 'imported'`, id); err != nil {
				return dbError("release the deleted download", err)
			}
		}
		_ = s.Store.Event(ctx, id, "file-deleted", truncate("Deleted "+path, maxTextRunes))
		return nil
	})
	if err != nil {
		return Movie{}, err
	}
	if s.observer != nil {
		if len(saved.Files) == 0 {
			s.observer.VideosRemoved(ctx, "movie", []string{id})
		} else {
			s.observer.VideosImported(ctx, "movie", []string{id})
		}
	}
	if _, err := s.Store.RefreshJellyfin(ctx); err != nil {
		_ = s.Store.Event(ctx, id, "jellyfin", truncate("Jellyfin refresh failed: "+err.Error(), maxTextRunes))
	}
	return s.decorated(ctx, saved)
}

// eraseFiles permanently deletes the files and the subtitles beside them.
func (s *Service) eraseFiles(ctx context.Context, cfg Config, files []File) error {
	for _, file := range files {
		root, ok := rootByID(cfg, file.RootID)
		if !ok {
			continue
		}
		sidecars, err := library.SubtitleSidecars(root.Path, file.Path)
		if err != nil {
			return err
		}
		for _, owned := range append(sidecars, library.File{Path: file.Path}) {
			if err := library.Remove(root.Path, owned.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	s.forgetJournalFiles(ctx, cfg, files)
	return nil
}

func (s *Service) forgetJournalFiles(ctx context.Context, cfg Config, files []File) {
	for _, file := range files {
		root, ok := rootByID(cfg, file.RootID)
		if !ok {
			continue
		}
		_, _ = s.Store.pool.Exec(ctx,
			`DELETE FROM download_library_files WHERE ready AND root_path = ?1 AND path = ?2`,
			root.Path, file.Path)
	}
}

func (s *Service) Bulk(ctx context.Context, input BulkInput) ([]Movie, error) {
	ids := normalizeList(input.IDs)
	if len(ids) == 0 || len(ids) > bulkIDLimit {
		return nil, fmt.Errorf("%w: provide between 1 and %d movie IDs", ErrInvalid, bulkIDLimit)
	}
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	profileID := ""
	if input.ProfileID != nil {
		profileID = strings.TrimSpace(*input.ProfileID)
		if profileID == "" {
			return nil, fmt.Errorf("%w: a quality profile is required", ErrInvalid)
		}
		if _, err := s.requireProfileByID(ctx, profileID); err != nil {
			return nil, err
		}
	}
	rootID := ""
	if input.RootID != nil {
		rootID = strings.TrimSpace(*input.RootID)
		if _, ok := rootByID(cfg, rootID); !ok {
			return nil, fmt.Errorf("%w: root folder does not exist", ErrInvalid)
		}
	}
	subtitleProfileID := ""
	if input.SubtitleProfileID != nil {
		if subtitleProfileID, err = s.Store.SubtitleProfile(ctx, *input.SubtitleProfileID); err != nil {
			return nil, err
		}
	}
	// Validate every ID before writing so a missing movie cannot leave a partial batch behind.
	for _, id := range ids {
		if _, err := s.Store.Get(ctx, id); err != nil {
			return nil, fmt.Errorf("movies: %w: %s", err, id)
		}
	}
	fields := map[string]any{}
	if input.Monitored != nil {
		fields["monitored"] = *input.Monitored
	}
	if input.AutoDownload != nil {
		fields["autoDownload"] = *input.AutoDownload
	}
	if input.ProfileID != nil {
		fields["profileId"] = profileID
	}
	if input.RootID != nil {
		fields["rootId"] = rootID
	}
	if input.SubtitleProfileID != nil {
		fields["subtitleProfileId"] = subtitleProfileID
	}
	if input.Tags != nil {
		fields["tags"] = normalizeList(*input.Tags)
	}
	if input.Collection != nil {
		fields["collection"] = strings.TrimSpace(*input.Collection)
	}
	tx, err := s.Store.pool.Begin(ctx)
	if err != nil {
		return nil, errors.New("movies: bulk update could not start")
	}
	defer tx.Rollback(ctx)
	movies := make([]Movie, 0, len(ids))
	for _, id := range ids {
		movie, err := patchMovie(ctx, tx, id, fields)
		if err != nil {
			return nil, fmt.Errorf("movies: %w: %s", err, id)
		}
		movies = append(movies, movie)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("movies: bulk update failed")
	}
	if input.SubtitleProfileID != nil && s.observer != nil {
		s.observer.SubtitleProfileChanged(ctx, "movie", ids)
	}
	return s.decorate(ctx, movies)
}

func (s *Service) Discover(ctx context.Context, q string, page int) ([]metadata.Title, error) {
	query := strings.TrimSpace(q)
	if query == "" || utf8.RuneCountInString(query) > metadataQueryLimit {
		return nil, fmt.Errorf("%w: enter a movie title up to %d characters", ErrInvalid, metadataQueryLimit)
	}
	if page < 1 || page > metadataPageLimit {
		return nil, fmt.Errorf("%w: search page must be between 1 and %d", ErrInvalid, metadataPageLimit)
	}
	client, err := s.metadataClient(ctx)
	if err != nil {
		return nil, err
	}
	titles, err := client.Search(ctx, query, page)
	if err != nil {
		return nil, fmt.Errorf("movies: %w", err)
	}
	if titles == nil {
		titles = []metadata.Title{}
	}
	return titles, nil
}

func (s *Service) Search(ctx context.Context, id string) ([]Release, error) {
	movie, err := s.Store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	profile, err := s.requireProfile(ctx, movie)
	if err != nil {
		return nil, err
	}
	releases, err := s.Downloads.SearchMovie(ctx, movie.Metadata.IMDbID, movie.Metadata.Title, movie.Metadata.Year)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	blocked, err := s.blockedReleases(ctx, movie.ID)
	if err != nil {
		return nil, err
	}
	acquisitions, err := s.acquisitionsFor(ctx, movie.ID)
	if err != nil {
		return nil, err
	}
	current := bestCurrent(profile, presentFiles(cfg, movie.Files))
	pending := pendingAcquisition(acquisitions)
	results := make([]Release, 0, len(releases))
	for _, release := range releases {
		item := Release{Release: release, Decision: quality.Evaluate(profile, release.Title, release.Size, current)}
		reasons := make([]string, 0, 2)
		matches := releaseMatches(movie, release)
		if !matches {
			reasons = append(reasons, "release does not match this movie")
		}
		downloadable := downloads.Downloadable(release)
		if !downloadable {
			reasons = append(reasons, "release cannot be downloaded: its ID, title, or protocol is unusable")
		}
		if blocked[release.ID] {
			reasons = append(reasons, "release is blocked")
		}
		if reason := duplicateReason(acquisitions, release.ID); reason != "" {
			reasons = append(reasons, reason)
		} else if pending != nil {
			reasons = append(reasons, "a download for this movie is already in progress")
		}
		if len(reasons) > 0 {
			item.Decision.Allowed = false
			item.Decision.Reasons = append(item.Decision.Reasons, reasons...)
		}
		item.Overridable = !item.Decision.Allowed && matches && downloadable && acquisitionConflict(acquisitions, release.ID, true) == nil
		results = append(results, item)
	}
	sortReleases(results)
	return results, nil
}

func (s *Service) acquisitionsFor(ctx context.Context, movieID string) ([]Acquisition, error) {
	acquisitions, _, err := s.acquisitionsWithUnsyncedFailures(ctx, movieID)
	return acquisitions, err
}

func (s *Service) acquisitionsWithUnsyncedFailures(ctx context.Context, movieID string) ([]Acquisition, []Acquisition, error) {
	all, err := s.Store.Acquisitions(ctx)
	if err != nil {
		return nil, nil, err
	}
	acquisitions := make([]Acquisition, 0, 2)
	var unsyncedFailed []Acquisition
	for _, acquisition := range all {
		if acquisition.MovieID != movieID {
			continue
		}
		// Reflect a download that just failed before SyncDownloads has persisted the acquisition status.
		if acquisition.Status == "queued" || acquisition.Status == "downloading" || acquisition.Status == "" {
			if job, err := s.Downloads.Get(ctx, acquisition.JobID); err == nil && job.Status == "failed" {
				acquisition.Status = "failed"
				acquisition.Error = firstNonEmpty(job.Error, "the download failed")
				unsyncedFailed = append(unsyncedFailed, acquisition)
			}
		}
		acquisitions = append(acquisitions, acquisition)
	}
	return acquisitions, unsyncedFailed, nil
}

func duplicateReason(acquisitions []Acquisition, releaseID string) string {
	for _, acquisition := range acquisitions {
		if acquisition.ReleaseID != releaseID {
			continue
		}
		switch acquisition.Status {
		case "failed":
			return "release previously failed"
		case "import-failed":
			return "release was already downloaded; its import is retrying"
		case "imported":
			return "release is already imported"
		case "superseded", "cancelled":
			// An abandoned release can be grabbed again on purpose.
			continue
		default:
			return "release is already downloading"
		}
	}
	return ""
}

// acquisitionConflict reports why grab refuses the release because of this movie's other downloads.
func acquisitionConflict(acquisitions []Acquisition, releaseID string, override bool) error {
	for _, acquisition := range acquisitions {
		if acquisition.ReleaseID == releaseID {
			continue
		}
		switch acquisition.Status {
		case "queued", "downloading", "paused", "importing", "":
			return fmt.Errorf("%w: another release for this movie is already being processed", ErrConflict)
		case "import-failed":
			if !override {
				return fmt.Errorf("%w: another release for this movie is already being processed", ErrConflict)
			}
		}
	}
	for _, acquisition := range acquisitions {
		if acquisition.ReleaseID != releaseID {
			continue
		}
		switch acquisition.Status {
		case "superseded", "cancelled":
			continue
		case "failed":
			if override {
				continue
			}
		}
		return fmt.Errorf("%w: this release is already being processed", ErrConflict)
	}
	return nil
}

func pendingAcquisition(acquisitions []Acquisition) *Acquisition {
	for i := range acquisitions {
		switch acquisitions[i].Status {
		case "queued", "downloading", "paused", "importing", "import-failed", "":
			return &acquisitions[i]
		}
	}
	return nil
}

func scanTitleKey(title string) string {
	fields := strings.Fields(title)
	kept := make([]string, 0, len(fields))
	for _, field := range fields {
		switch strings.ToLower(strings.Trim(field, ".-_")) {
		case "imdb", "imdbid":
			continue
		}
		kept = append(kept, field)
	}
	return NormalizeTitle(strings.Join(kept, " "))
}

func (s *Service) blockedReleases(ctx context.Context, movieID string) (map[string]bool, error) {
	rows, err := s.Store.pool.Query(ctx, `SELECT release_id FROM movie_blocklist WHERE movie_id = ?1`, movieID)
	if err != nil {
		return nil, errors.New("movies: blocked releases could not be loaded")
	}
	defer rows.Close()
	blocked := map[string]bool{}
	for rows.Next() {
		var releaseID string
		if err := rows.Scan(&releaseID); err != nil {
			return nil, errors.New("movies: blocked releases could not be loaded")
		}
		blocked[releaseID] = true
	}
	return blocked, rows.Err()
}

func releaseMatches(movie Movie, release indexer.Release) bool {
	return rssMatches(movie, release)
}

func findRelease(releases []indexer.Release, releaseID string) (indexer.Release, bool) {
	for i := range releases {
		if releases[i].ID == releaseID {
			return releases[i], true
		}
	}
	return indexer.Release{}, false
}

func sortReleases(releases []Release) {
	sort.SliceStable(releases, func(i, j int) bool {
		a, b := releases[i].Decision, releases[j].Decision
		if (a.Rank < 0) != (b.Rank < 0) {
			return b.Rank < 0
		}
		if a.Rank != b.Rank {
			return a.Rank < b.Rank
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return releases[i].Published.After(releases[j].Published)
	})
}

func (s *Service) Grab(ctx context.Context, id, releaseID string, override bool) (downloads.Job, error) {
	return s.grab(ctx, id, releaseID, override, true, s.Downloads.Found(strings.TrimSpace(releaseID)))
}

// grab checks the release against a fresh search unless known came from one just made; feedFallback also accepts it from the RSS feed, for grabs that came from there.
func (s *Service) grab(ctx context.Context, id, releaseID string, override, feedFallback bool, known *indexer.Release) (downloads.Job, error) {
	releaseID = strings.TrimSpace(releaseID)
	if releaseID == "" || len(releaseID) > releaseIDLimit {
		return downloads.Job{}, fmt.Errorf("%w: a release ID is required", ErrInvalid)
	}
	var job downloads.Job
	err := s.withMovieLock(ctx, id, func(ctx context.Context) error {
		movie, err := s.Store.Get(ctx, id)
		if err != nil {
			return err
		}
		profile, err := s.requireProfile(ctx, movie)
		if err != nil {
			return err
		}
		cfg, err := s.Store.Config(ctx)
		if err != nil {
			return err
		}
		var releases []indexer.Release
		if known != nil {
			releases = []indexer.Release{*known}
		} else if releases, err = s.Downloads.SearchMovie(ctx, movie.Metadata.IMDbID, movie.Metadata.Title, movie.Metadata.Year); err != nil {
			return err
		}
		chosen, found := findRelease(releases, releaseID)
		if !found && feedFallback {
			// Scheduler RSS grabs may not appear in a per-movie search; the feed is still fresh evidence.
			if feed, err := s.Downloads.RSS(ctx); err == nil {
				chosen, found = findRelease(feed, releaseID)
			}
		}
		if !found {
			return fmt.Errorf("%w: release does not appear in a fresh search", ErrInvalid)
		}
		if !releaseMatches(movie, chosen) {
			return fmt.Errorf("%w: release does not match this movie", ErrInvalid)
		}
		if !downloads.Downloadable(chosen) {
			return fmt.Errorf("%w: release cannot be downloaded: its ID, title, or protocol is unusable", ErrInvalid)
		}
		decision := quality.Evaluate(profile, chosen.Title, chosen.Size, bestCurrent(profile, presentFiles(cfg, movie.Files)))
		blocked, err := s.Store.Blocked(ctx, movie.ID, releaseID)
		if err != nil {
			return err
		}
		acquisitions, unsyncedFailed, err := s.acquisitionsWithUnsyncedFailures(ctx, movie.ID)
		if err != nil {
			return err
		}
		if err := acquisitionConflict(acquisitions, releaseID, override); err != nil {
			return err
		}
		var abandoned []Acquisition
		for _, acquisition := range acquisitions {
			if acquisition.ReleaseID != releaseID && acquisition.Status == "import-failed" {
				abandoned = append(abandoned, acquisition)
			}
		}
		if blocked && !override {
			return fmt.Errorf("%w: this release is blocked", ErrConflict)
		}
		if !decision.Allowed && !override {
			return fmt.Errorf("%w: %s", ErrConflict, strings.Join(decision.Reasons, "; "))
		}
		// Persist any unsynced failure and blocklist it before saving the replacement so SyncDownloads does not overwrite ordering later.
		for _, acquisition := range unsyncedFailed {
			if acquisition.ReleaseID == releaseID {
				continue
			}
			if err := s.failAcquisition(ctx, cfg, movie.ID, acquisition, acquisition.Error); err != nil {
				return err
			}
		}
		// Abandon stuck imports before the replacement so the scheduler cannot import them later.
		for _, acquisition := range abandoned {
			if err := s.Store.SaveAcquisition(ctx, Acquisition{
				MovieID: movie.ID, JobID: acquisition.JobID, ReleaseID: acquisition.ReleaseID,
				Title: acquisition.Title, Decision: acquisition.Decision, Override: acquisition.Override, Status: "superseded",
				Error: "superseded by a newer release grab",
			}); err != nil {
				return err
			}
		}
		// From the download's commit on, its retry and library link finish within one bound even if the client went away.
		ctx, done := downloads.Grabbing(ctx)
		defer done()
		job, err = s.Downloads.Add(ctx, releaseID, chosen.Title)
		if err != nil {
			return err
		}
		downloads.Committed(ctx)
		if job.Status == "failed" || job.Status == "cancelled" {
			if job.Status == "failed" && !override {
				if downloads.ShouldFallback(job.Error) {
					return fmt.Errorf("%w: %w", ErrConflict, downloads.ErrPreviouslyFailed)
				}
				return fmt.Errorf("%w: %s", ErrConflict, downloads.ErrPreviouslyFailed)
			}
			job, err = s.Downloads.Retry(ctx, job.ID)
			if err != nil {
				return err
			}
		}
		if err := s.Store.SaveAcquisition(ctx, Acquisition{
			MovieID: movie.ID, JobID: job.ID, ReleaseID: releaseID, Title: chosen.Title,
			Decision: decision, Override: override, Status: "queued",
		}); err != nil {
			return err
		}
		_ = s.Store.Event(ctx, movie.ID, "grabbed", truncate("Grabbed "+chosen.Title, maxTextRunes))
		return nil
	})
	if err != nil {
		return downloads.Job{}, err
	}
	return job, nil
}

func (s *Service) withMovieLock(ctx context.Context, movieID string, fn func(context.Context) error) error {
	release, held, err := db.TryLock(ctx, s.Store.pool, "movie:"+movieID)
	if err != nil {
		return errors.New("movies: movie operation cannot acquire its lock")
	}
	if !held {
		return fmt.Errorf("%w: another operation for this movie is already running", ErrConflict)
	}
	defer release()
	return fn(ctx)
}

func (s *Service) Refresh(ctx context.Context, id string) (Movie, error) {
	return s.refresh(ctx, id, false)
}

func (s *Service) refresh(ctx context.Context, id string, skipOMDb bool) (Movie, error) {
	movie, err := s.Store.Get(ctx, id)
	if err != nil {
		return Movie{}, err
	}
	if movie.Metadata.IMDbID == "" {
		return Movie{}, fmt.Errorf("%w: this movie has no IMDb ID to refresh", ErrInvalid)
	}
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return Movie{}, err
	}
	omdbConfigured := s.metadataConfigured(cfg) && !skipOMDb
	_, tmdbConfigured := cfg.TMDBSource()
	if !omdbConfigured && !tmdbConfigured {
		return Movie{}, fmt.Errorf("movies: OMDb API key is not configured: %w", ErrNotConfigured)
	}
	fields := map[string]any{}
	var omdbErr, tmdbErr error
	if omdbConfigured {
		title, err := s.lookup(ctx, cfg, movie.Metadata.IMDbID, true)
		if err != nil {
			omdbErr = err
		} else {
			fields["metadata"] = title
		}
	}
	if tmdbConfigured {
		dates, err := s.fetchReleaseDates(ctx, cfg, movie.Metadata.IMDbID, true)
		if err != nil {
			tmdbErr = err
		} else {
			fields["releaseDates"] = dates
		}
	}
	if len(fields) == 0 {
		if omdbErr != nil {
			return Movie{}, omdbErr
		}
		return Movie{}, tmdbErr
	}
	saved, err := s.Store.Patch(ctx, id, fields)
	if err != nil {
		return Movie{}, err
	}
	source := "OMDb"
	if _, ok := fields["metadata"]; !ok {
		source = "TMDB"
	}
	_ = s.Store.Event(ctx, saved.ID, "refreshed", truncate("Metadata refreshed from "+source, maxTextRunes))
	return s.decorated(ctx, saved)
}

func (s *Service) Rename(ctx context.Context, id string, preview bool) (RenameResult, error) {
	if preview {
		movie, err := s.Store.Get(ctx, id)
		if err != nil {
			return RenameResult{}, err
		}
		cfg, err := s.Store.Config(ctx)
		if err != nil {
			return RenameResult{}, err
		}
		result, err := s.renameFiles(ctx, cfg, movie, false)
		return result, err
	}
	var result RenameResult
	err := s.withMovieLock(ctx, id, func(ctx context.Context) error {
		movie, err := s.Store.Get(ctx, id)
		if err != nil {
			return err
		}
		cfg, err := s.Store.Config(ctx)
		if err != nil {
			return err
		}
		result, err = s.renameFiles(ctx, cfg, movie, true)
		return err
	})
	if err != nil {
		return result, err
	}
	if len(result.Files) > 0 {
		result.Applied = true
		_ = s.Store.Event(ctx, id, "renamed", truncate("Renamed "+strconv.Itoa(len(result.Files))+" file(s)", maxTextRunes))
	}
	return result, nil
}

type movieRename struct {
	root string
	from string
	to   string
}

func (s *Service) renameFiles(ctx context.Context, cfg Config, movie Movie, apply bool) (RenameResult, error) {
	result := RenameResult{Files: make([]RenameFile, 0, len(movie.Files))}
	files := append([]File{}, movie.Files...)
	var moved []movieRename
	restore := func(cause error) (RenameResult, error) {
		for i := len(moved) - 1; i >= 0; i-- {
			item := moved[i]
			if err := library.MoveWithSubtitles(item.root, item.to, item.from); err != nil {
				cause = errors.Join(cause, fmt.Errorf("movies: restore renamed file: %w", err))
			}
		}
		return result, cause
	}
	if len(files) == 0 {
		return result, nil
	}
	for _, root := range cfg.RootFolders {
		if err := ctx.Err(); err != nil {
			return restore(err)
		}
		present := make([]File, 0, len(files))
		for _, file := range files {
			if file.RootID == root.ID && filePresent(cfg, file) {
				present = append(present, file)
			}
		}
		if len(present) == 0 {
			continue
		}
		sources := make([]library.Source, 0, len(present))
		// Multipart siblings share one release quality, so the first stored quality renders the group.
		qualityName := ""
		for _, file := range present {
			sources = append(sources, library.Source{Name: file.Path})
			if qualityName == "" {
				qualityName = file.Quality
			}
		}
		sort.Slice(sources, func(i, j int) bool { return sources[i].Name < sources[j].Name })
		opts := s.importOptions(cfg, movie, root, root.Path, qualityName)
		opts.Mode = library.ModeMove
		var outputs []library.File
		if apply {
			published, err := library.Import(ctx, opts, sources)
			if err != nil {
				return restore(fmt.Errorf("movies: rename: %w", err))
			}
			if len(published) != len(sources) {
				return restore(errors.New("movies: rename published an unexpected file set"))
			}
			outputs = published
		} else {
			planned, err := library.Preview(opts, sources)
			if err != nil {
				return restore(fmt.Errorf("movies: rename: %w", err))
			}
			if len(planned) != len(sources) {
				return restore(errors.New("movies: rename plan does not match the source files"))
			}
			outputs = planned
		}
		for i, source := range sources {
			result.Files = append(result.Files, RenameFile{From: source.Name, To: outputs[i].Path})
			if !apply || source.Name == outputs[i].Path {
				continue
			}
			moved = append(moved, movieRename{root.Path, source.Name, outputs[i].Path})
			for j := range files {
				if files[j].RootID == root.ID && files[j].Path == source.Name {
					files[j].Path = outputs[i].Path
					files[j].Size = outputs[i].Size
					break
				}
			}
		}
	}
	if apply && len(moved) > 0 {
		if err := s.commitRename(ctx, movie.ID, files, moved); err != nil {
			return restore(err)
		}
		if s.observer != nil {
			moves := make([]FileMove, 0, len(moved))
			for _, item := range moved {
				moves = append(moves, FileMove{ID: movie.ID, From: item.from, To: item.to})
			}
			s.observer.VideosMoved(ctx, "movie", moves)
		}
	}
	return result, nil
}

func (s *Service) commitRename(ctx context.Context, id string, files []File, moved []movieRename) error {
	fields := map[string]any{"files": files, "error": ""}
	body, err := encode(fields)
	if err != nil {
		return err
	}
	tx, err := s.Store.pool.Begin(ctx)
	if err != nil {
		return dbError("begin rename", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE movies SET data = json_overlay(data, ?2), updated_at = ?3 WHERE id = ?1`, id, string(body), time.Now().UTC())
	if err != nil {
		return dbError("save renamed files", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	for _, item := range moved {
		if _, err := tx.Exec(ctx,
			`UPDATE download_library_files SET path = ?3 WHERE ready AND root_path = ?1 AND path = ?2`,
			item.root, item.from, item.to); err != nil {
			return dbError("update rename journal", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("commit rename", err)
	}
	return nil
}

func (s *Service) Import(ctx context.Context, input ImportInput) (Movie, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return Movie{}, err
	}
	sourceRoot, ok := rootByID(cfg, strings.TrimSpace(input.RootID))
	if !ok {
		return Movie{}, fmt.Errorf("%w: source root folder does not exist", ErrInvalid)
	}
	path := strings.TrimSpace(input.Path)
	if _, episodic := library.ParseEpisode(path); episodic {
		return Movie{}, fmt.Errorf("%w: import episode files from TV Shows", ErrInvalid)
	}
	if path == "" || len(path) > maxPathBytes {
		return Movie{}, fmt.Errorf("%w: a movie file path is required", ErrInvalid)
	}
	info, err := statBelow(sourceRoot.Path, path)
	if err != nil {
		return Movie{}, fmt.Errorf("%w: the movie file is not available below the source root", ErrInvalid)
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return Movie{}, fmt.Errorf("%w: the movie file is not usable", ErrInvalid)
	}
	size := info.Size()
	movie, err := s.matchImportMovie(ctx, cfg, input, sourceRoot, path)
	if err != nil {
		return Movie{}, err
	}
	var saved Movie
	err = s.withMovieLock(ctx, movie.ID, func(ctx context.Context) error {
		// Re-read under the lock so files imported meanwhile are merged instead of overwritten.
		fresh, err := s.Store.Get(ctx, movie.ID)
		if err != nil {
			return err
		}
		catalog := CatalogFiles{}
		for _, file := range presentFiles(cfg, fresh.Files) {
			if root, ok := rootByID(cfg, file.RootID); ok {
				catalog.Add(root.Path, file.Path, fresh.ID)
			}
		}
		if _, held := catalog.Owner(ctx, sourceRoot.Path, path, size, true); held {
			return fmt.Errorf("%w: this file is already in the catalog", ErrConflict)
		}
		var importErr error
		saved, importErr = s.importSources(ctx, cfg, fresh, sourceRoot.Path, []library.Source{{Name: path}}, "", "")
		return importErr
	})
	if err != nil {
		return Movie{}, err
	}
	return saved, nil
}

func (s *Service) matchImportMovie(ctx context.Context, cfg Config, input ImportInput, sourceRoot RootFolder, path string) (Movie, error) {
	if movieID := strings.TrimSpace(input.MovieID); movieID != "" {
		return s.Store.Get(ctx, movieID)
	}
	imdbID := strings.ToLower(strings.TrimSpace(input.IMDbID))
	if imdbID != "" {
		if !metadata.ValidIMDbID(imdbID) {
			return Movie{}, fmt.Errorf("%w: IMDb ID must look like tt1234567", ErrInvalid)
		}
		if movie, err := s.Store.FindIMDb(ctx, imdbID); err == nil {
			return movie, nil
		} else if !errors.Is(err, ErrNotFound) {
			return Movie{}, err
		}
		return s.Add(ctx, AddInput{IMDbID: imdbID, RootID: sourceRoot.ID})
	}
	candidate, err := matchCandidate(ctx, sourceRoot, path)
	if err != nil {
		return Movie{}, err
	}
	if candidate == nil {
		return Movie{}, fmt.Errorf("%w: select a movie for this file", ErrInvalid)
	}
	if candidate.IMDbID != "" {
		if movie, err := s.Store.FindIMDb(ctx, strings.ToLower(candidate.IMDbID)); err == nil {
			return movie, nil
		} else if !errors.Is(err, ErrNotFound) {
			return Movie{}, err
		}
	}
	if movie, err := s.matchCatalogTitle(ctx, candidate.Title, candidate.Year); err != nil {
		return Movie{}, err
	} else if movie != nil {
		return *movie, nil
	}
	return Movie{}, fmt.Errorf("%w: select a movie for this file", ErrInvalid)
}

func matchCandidate(ctx context.Context, sourceRoot RootFolder, path string) (*library.Candidate, error) {
	candidates, err := library.Scan(ctx, sourceRoot.Path)
	if err != nil {
		return nil, fmt.Errorf("movies: scan source root: %w", err)
	}
	group := importGroup(path)
	for i := range candidates {
		if strings.EqualFold(candidates[i].Path, path) || importGroup(candidates[i].Path) == group {
			return &candidates[i], nil
		}
	}
	return nil, nil
}

func (s *Service) matchCatalogTitle(ctx context.Context, title string, year int) (*Movie, error) {
	key := scanTitleKey(title)
	if key == "" || year <= 0 {
		return nil, nil
	}
	movies, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	var matched *Movie
	for i := range movies {
		if NormalizeTitle(movies[i].Metadata.Title) != key || movies[i].Metadata.Year != year {
			continue
		}
		if matched != nil {
			return nil, nil // ambiguous identities stay unmatched
		}
		matched = &movies[i]
	}
	return matched, nil
}

// Calendar lists movies released between from and to inclusive; a zero to leaves the range open.
func (s *Service) Calendar(ctx context.Context, from, to time.Time) ([]Movie, error) {
	movies, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	type dated struct {
		movie Movie
		date  time.Time
	}
	upcoming := make([]dated, 0, len(movies))
	for _, movie := range movies {
		date, ok := parseReleasedDate(movie.Metadata.Released)
		if !ok || date.Before(from) || (!to.IsZero() && date.After(to)) {
			continue
		}
		upcoming = append(upcoming, dated{movie: movie, date: date})
	}
	sort.SliceStable(upcoming, func(i, j int) bool {
		if !upcoming[i].date.Equal(upcoming[j].date) {
			return upcoming[i].date.Before(upcoming[j].date)
		}
		return upcoming[i].movie.ID < upcoming[j].movie.ID
	})
	calendar := make([]Movie, 0, len(upcoming))
	for _, item := range upcoming {
		calendar = append(calendar, item.movie)
	}
	return calendar, nil
}

func (s *Service) Scan(ctx context.Context, rootID string) ([]Candidate, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	root, ok := rootByID(cfg, strings.TrimSpace(rootID))
	if !ok {
		return nil, fmt.Errorf("%w: root folder does not exist", ErrInvalid)
	}
	candidates, err := library.Scan(ctx, root.Path)
	if err != nil {
		return nil, fmt.Errorf("movies: scan library root: %w", err)
	}
	movies, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	byIMDb := map[string]string{}
	byTitleYear := map[string][]string{}
	byPath := map[string]string{}
	catalog := CatalogFiles{}
	for _, movie := range movies {
		if movie.Metadata.IMDbID != "" {
			byIMDb[strings.ToLower(movie.Metadata.IMDbID)] = movie.ID
		}
		if movie.Metadata.Title != "" && movie.Metadata.Year > 0 {
			key := NormalizeTitle(movie.Metadata.Title) + strconv.Itoa(movie.Metadata.Year)
			byTitleYear[key] = append(byTitleYear[key], movie.ID)
		}
		for _, file := range movie.Files {
			if file.RootID == root.ID {
				byPath[file.Path] = movie.ID
				catalog.Add(root.Path, file.Path, movie.ID)
			}
		}
	}
	results := make([]Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if _, episodic := library.ParseEpisode(candidate.Path); episodic {
			continue
		}
		item := Candidate{Candidate: candidate}
		if candidate.IMDbID != "" {
			item.MatchedMovieID = byIMDb[strings.ToLower(candidate.IMDbID)]
		}
		if item.MatchedMovieID == "" && candidate.Title != "" && candidate.Year > 0 {
			key := scanTitleKey(candidate.Title) + strconv.Itoa(candidate.Year)
			if ids := byTitleYear[key]; len(ids) == 1 {
				item.MatchedMovieID = ids[0]
			}
		}
		owner, ok := byPath[candidate.Path]
		if !ok {
			owner, ok = catalog.Owner(ctx, root.Path, candidate.Path, candidate.Size, false)
		}
		if ok {
			item.MatchedMovieID = owner
			item.InLibrary = true
		}
		results = append(results, item)
	}
	return results, nil
}

func (s *Service) OpenFile(ctx context.Context, id, path string) (*os.File, error) {
	movie, err := s.Store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	want := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	for _, file := range movie.Files {
		if filepath.ToSlash(filepath.Clean(file.Path)) != want {
			continue
		}
		root, ok := rootByID(cfg, file.RootID)
		if !ok {
			break
		}
		handle, err := library.Open(root.Path, file.Path)
		if err != nil {
			break
		}
		return handle, nil
	}
	return nil, ErrNotFound
}

func (s *Service) ConfigView(ctx context.Context) (Config, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return Config{}, err
	}
	return configView(cfg), nil
}

func configView(cfg Config) Config {
	metadataConfigured := cfg.HasMetadata()
	jellyfinConfigured := cfg.JellyfinURL != "" && strings.TrimSpace(cfg.JellyfinAPIKey) != ""
	cfg.MetadataPausedUntil = nil
	if until := metadata.PausedUntil(cfg.omdbBase(), cfg.MetadataAPIKey); metadataConfigured && !until.IsZero() {
		cfg.MetadataPausedUntil = &until
	}
	_, cfg.TMDBConfigured = cfg.TMDBSource()
	cfg.MetadataKeyConfigured = strings.TrimSpace(cfg.MetadataAPIKey) != ""
	cfg.TMDBKeyConfigured = cfg.TMDBAPIKey != ""
	cfg.MetadataAPIKey = ""
	cfg.TMDBAPIKey = ""
	cfg.JellyfinAPIKey = ""
	cfg.MetadataConfigured = metadataConfigured
	cfg.JellyfinConfigured = jellyfinConfigured
	return cfg
}

func (s *Service) SetConfig(ctx context.Context, input Config) (Config, error) {
	current, err := s.Store.Config(ctx)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Config{}, err
	}
	input = normalizeConfigInput(input)
	if err := validateConfig(input); err != nil {
		return Config{}, err
	}
	if err := s.checkRootChanges(ctx, current, input); err != nil {
		return Config{}, err
	}
	if err := ensureRoots(input.RootFolders); err != nil {
		return Config{}, err
	}
	saved, err := s.Store.SaveConfig(ctx, input)
	if err != nil {
		return Config{}, err
	}
	if s.onJellyfinChange != nil && saved.JellyfinURL != "" && strings.TrimSpace(saved.JellyfinAPIKey) != "" &&
		(saved.JellyfinURL != current.JellyfinURL || saved.JellyfinAPIKey != current.JellyfinAPIKey) {
		syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		s.onJellyfinChange(syncCtx)
	}
	return configView(saved), nil
}

func normalizeConfigInput(cfg Config) Config {
	cfg.RootFolders = normalizeRoots(cfg.RootFolders)
	cfg.FolderTemplate = strings.TrimSpace(cfg.FolderTemplate)
	cfg.FileTemplate = strings.TrimSpace(cfg.FileTemplate)
	cfg.ImportMode = strings.ToLower(strings.TrimSpace(cfg.ImportMode))
	cfg.MinimumAvailability = strings.TrimSpace(cfg.MinimumAvailability)
	cfg.ReleaseRegion = normalizeReleaseRegion(cfg.ReleaseRegion)
	cfg.MetadataURL = strings.TrimSpace(cfg.MetadataURL)
	cfg.JellyfinURL = strings.TrimSpace(cfg.JellyfinURL)
	cfg.JellyfinPublicURL = strings.TrimSpace(cfg.JellyfinPublicURL)
	cfg.WebhookURL = strings.TrimSpace(cfg.WebhookURL)
	cfg.MetadataPausedUntil = nil
	return cfg
}

func (s *Service) checkRootChanges(ctx context.Context, current, next Config) error {
	kept := make(map[string]string, len(next.RootFolders))
	for _, root := range next.RootFolders {
		kept[strings.TrimSpace(root.ID)] = strings.TrimSpace(root.Path)
	}
	changed := make(map[string]string)
	for _, root := range current.RootFolders {
		if path, ok := kept[root.ID]; ok && path == root.Path {
			continue
		}
		changed[root.ID] = root.Path
	}
	if len(changed) == 0 {
		return nil
	}
	movies, err := s.Store.List(ctx)
	if err != nil {
		return err
	}
	for _, movie := range movies {
		for _, file := range movie.Files {
			if path, ok := changed[file.RootID]; ok {
				return fmt.Errorf("%w: movie folder %q is used by existing movie files", ErrConflict, path)
			}
		}
	}
	for _, path := range changed {
		var imported bool
		if err := s.Store.pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM download_library_files WHERE ready AND root_path = ?1)`, path).Scan(&imported); err != nil {
			return errors.New("movies: root folder usage could not be checked")
		}
		if imported {
			return fmt.Errorf("%w: movie folder %q contains imported download files", ErrConflict, path)
		}
	}
	return nil
}

func ensureRoots(roots []RootFolder) error {
	for _, root := range roots {
		path := strings.TrimSpace(root.Path)
		if path == "" {
			continue
		}
		if err := os.MkdirAll(path, 0o755); err != nil {
			return fmt.Errorf("%w: movie folder %q could not be created; check that the server can write there", ErrInvalid, path)
		}
	}
	return nil
}
