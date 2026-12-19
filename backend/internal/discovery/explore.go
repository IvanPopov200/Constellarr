package discovery

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

// ExploreRefreshInterval is how often Explore lists are renewed and old TMDB data is pruned.
const ExploreRefreshInterval = 2 * time.Hour

var regionPattern = regexp.MustCompile(`^[A-Z]{2}$`)

type ExploreCard struct {
	MediaType     string  `json:"mediaType"`
	TMDBID        int     `json:"tmdbId"`
	IMDbID        string  `json:"imdbId,omitempty"`
	Title         string  `json:"title"`
	Year          int     `json:"year,omitempty"`
	Overview      string  `json:"overview"`
	Poster        string   `json:"poster"`
	Backdrop      string   `json:"backdrop"`
	Rating        float64  `json:"rating"`
	Genres        []string `json:"genres,omitempty"`
	LibraryID     string   `json:"libraryId,omitempty"`
	LibraryStatus string  `json:"libraryStatus,omitempty"`
	Progress      *int    `json:"progress,omitempty"`
	RequestID     string  `json:"requestId,omitempty"`
	RequestStatus string  `json:"requestStatus,omitempty"`
	// RequestNote is the reason a declined request gave, or why adding an approved one last failed.
	RequestNote string `json:"requestNote,omitempty"`
	// RequestSeasons are the seasons the caller's request names; none means the whole series.
	RequestSeasons []int `json:"requestSeasons,omitempty"`
}

type ExploreRow struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Cards []ExploreCard `json:"cards"`
}

type Explore struct {
	Rows        []ExploreRow `json:"rows"`
	Region      string       `json:"region"`
	Permissions Permissions  `json:"permissions"`
}

// ExploreInput adds or requests a title; an add follows the library defaults unless it names a profile, folder, or monitoring.
type ExploreInput struct {
	MediaType         string `json:"mediaType"`
	TMDBID            int    `json:"tmdbId"`
	Action            string `json:"action"`
	ProfileID         string `json:"profileId"`
	SubtitleProfileID string `json:"subtitleProfileId"`
	RootID            string `json:"rootId"`
	Monitored         *bool  `json:"monitored"`
	MonitorMode       string `json:"monitorMode"`
	// Search is auto, the default, to search right after adding, or manual to leave choosing a release to the caller.
	Search string `json:"search"`
	// Seasons limits a series request to these seasons.
	Seasons []int `json:"seasons"`
}

type exploreList struct {
	path  string
	query url.Values
}

type exploreRow struct {
	id, title string
	lists     []exploreList
}

// streamingServices lists TMDB watch-provider IDs per service; a service has several IDs across plans and regions.
var streamingServices = []struct{ slug, name, ids string }{
	{"netflix", "Netflix", "8"}, {"prime-video", "Prime Video", "9|119"}, {"disney-plus", "Disney+", "337"},
	{"max", "HBO Max", "1899|384"}, {"apple-tv", "Apple TV+", "350"}, {"hulu", "Hulu", "15"},
	{"paramount-plus", "Paramount+", "531|2303|2616"}, {"peacock", "Peacock", "386|387"},
}

func exploreRows(region string) []exploreRow {
	regional := url.Values{"region": {region}}
	rows := []exploreRow{
		{"trending-week", "Trending this week", []exploreList{{"trending/all/week", nil}}},
		{"trending-day", "Trending today", []exploreList{{"trending/all/day", nil}}},
		{"popular-movies", "Popular movies", []exploreList{{"movie/popular", regional}}},
		{"popular-tv", "Popular TV", []exploreList{{"tv/popular", nil}}},
	}
	for _, service := range streamingServices {
		query := url.Values{"with_watch_providers": {service.ids}, "watch_region": {region}, "sort_by": {"popularity.desc"}}
		rows = append(rows, exploreRow{service.slug, "Top on " + service.name, []exploreList{{"discover/movie", query}, {"discover/tv", query}}})
	}
	return append(rows, exploreRow{"upcoming", "Upcoming movies", []exploreList{{"movie/upcoming", regional}}})
}

func listMedia(path string) string {
	if strings.HasPrefix(path, "tv/") || strings.HasSuffix(path, "/tv") {
		return MediaTV
	}
	if strings.HasPrefix(path, "trending/") {
		return ""
	}
	return MediaMovie
}

type exploreRegions struct {
	mu      sync.Mutex
	regions map[string]bool
	// IMDb IDs of library and requested titles whose TMDB ID is not cached yet.
	unmatched map[string]bool
	wake      chan struct{}
}

func (s *Service) exploreRegion(region string) string {
	region = strings.ToUpper(strings.TrimSpace(region))
	if !regionPattern.MatchString(region) {
		region = "US"
	}
	s.explore.mu.Lock()
	known := s.explore.regions[region]
	if s.explore.regions == nil {
		s.explore.regions = map[string]bool{}
	}
	s.explore.regions[region] = true
	s.explore.mu.Unlock()
	if !known {
		s.wakeExplore()
	}
	return region
}

func (s *Service) wakeExplore() {
	select {
	case s.explore.wake <- struct{}{}:
	default:
	}
}

// Explore answers from cached TMDB lists so the page never waits on TMDB; only a list never fetched is read live.
func (s *Service) Explore(ctx context.Context, actor string, perms Permissions, region string) (Explore, error) {
	client, err := s.movies.TMDB(ctx)
	if err != nil {
		return Explore{}, err
	}
	region = s.exploreRegion(region)
	definitions := exploreRows(region)
	rows := make([]ExploreRow, len(definitions))
	failures := make([]error, len(definitions))
	var wg sync.WaitGroup
	for i, definition := range definitions {
		wg.Go(func() { rows[i], failures[i] = s.exploreRow(ctx, client, definition) })
	}
	wg.Wait()
	view := Explore{Rows: []ExploreRow{}, Region: region, Permissions: perms}
	for _, row := range rows {
		if len(row.Cards) > 0 {
			view.Rows = append(view.Rows, row)
		}
	}
	if len(view.Rows) == 0 {
		if err := errors.Join(failures...); err != nil {
			return Explore{}, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
		}
	}
	refs := make([]metadata.TMDBRef, 0, len(view.Rows)*20)
	for i := range view.Rows {
		for j := range view.Rows[i].Cards {
			card := &view.Rows[i].Cards[j]
			refs = append(refs, metadata.TMDBRef{MediaType: card.MediaType, ID: card.TMDBID})
		}
	}
	cachedIMDb, missing := client.CachedLookups(ctx, refs)
	mark := s.exploreState(ctx, actor)
	for i := range view.Rows {
		for j := range view.Rows[i].Cards {
			card := &view.Rows[i].Cards[j]
			if imdbID := cachedIMDb[metadata.TMDBRef{MediaType: card.MediaType, ID: card.TMDBID}]; imdbID != "" {
				card.IMDbID = imdbID
			}
			mark(card)
		}
	}
	if missing {
		s.wakeExplore()
	}
	return view, nil
}

func (s *Service) exploreRow(ctx context.Context, client *metadata.TMDB, definition exploreRow) (ExploreRow, error) {
	lists := make([][]metadata.TMDBTitle, len(definition.lists))
	errs := make([]error, len(definition.lists))
	var wg sync.WaitGroup
	for i, list := range definition.lists {
		wg.Go(func() {
			titles, err := client.Offline().List(ctx, list.path, list.query)
			if err != nil {
				titles, err = client.List(ctx, list.path, list.query)
			}
			for j := range titles {
				titles[j].MediaType = cmp.Or(titles[j].MediaType, listMedia(list.path))
			}
			lists[i], errs[i] = titles, err
		})
	}
	wg.Wait()
	var failure error
	for _, err := range errs {
		if err != nil {
			failure = err
		}
	}
	row := ExploreRow{ID: definition.id, Title: definition.title, Cards: []ExploreCard{}}
	seen := map[string]bool{}
	for i := 0; i < 20 && len(row.Cards) < 20; i++ {
		for _, titles := range lists {
			if i >= len(titles) || (titles[i].MediaType != MediaMovie && titles[i].MediaType != MediaTV) {
				continue
			}
			card := exploreCard(titles[i])
			if key := card.MediaType + strconv.Itoa(card.TMDBID); !seen[key] {
				seen[key] = true
				row.Cards = append(row.Cards, card)
			}
		}
	}
	return row, failure
}

func exploreCard(title metadata.TMDBTitle) ExploreCard {
	date := cmp.Or(title.ReleaseDate, title.FirstAirDate)
	year := 0
	if len(date) >= 4 {
		year, _ = strconv.Atoi(date[:4])
	}
	return ExploreCard{
		MediaType: title.MediaType, TMDBID: title.ID, Title: cmp.Or(title.Title, title.Name), Year: year,
		Overview: title.Overview, Rating: title.VoteAverage, Genres: metadata.GenreNames(title.GenreIDs),
		Poster: metadata.TMDBImageLink("w342", title.PosterPath), Backdrop: metadata.TMDBImageLink("w780", title.BackdropPath),
	}
}

// exploreState returns a marker for cards already in the library, downloading, or requested by this user.
func (s *Service) exploreState(ctx context.Context, actor string) func(*ExploreCard) {
	type entry struct {
		id, status string
		progress   *int
	}
	library := map[string]entry{}
	// Cards carry TMDB IDs, so library and requested titles are matched through cached IMDb lookups instead of a TMDB call per card.
	imdbIDs := map[string]string{}
	toFind := []string{}
	if list, err := s.movies.List(ctx); err == nil {
		for _, movie := range list {
			library[MediaMovie+movie.Metadata.IMDbID] = entry{movie.ID, movie.Status, movie.Progress}
			toFind = append(toFind, movie.Metadata.IMDbID)
		}
	}
	if list, err := s.tv.List(ctx); err == nil {
		for _, series := range list {
			library[MediaTV+series.Metadata.IMDbID] = entry{series.ID, series.Status, nil}
			toFind = append(toFind, series.Metadata.IMDbID)
		}
	}
	requests := map[string]ExploreCard{}
	// Ordered oldest first so each title keeps the caller's latest request.
	rows, err := s.pool.Query(ctx, `SELECT id, media_type, provider_id, status, seasons, `+cardNote+` FROM discovery_requests
		WHERE user_id = ?1 AND status <> 'cancelled' ORDER BY created_at`, actor)
	if err == nil {
		for rows.Next() {
			var mediaType, providerID string
			var request ExploreCard
			if scanCardRequest(rows, &mediaType, &providerID, &request) == nil {
				requests[mediaType+providerID] = request
				toFind = append(toFind, providerID)
			}
		}
		rows.Close()
	}
	if client, err := s.movies.TMDB(ctx); err == nil && len(toFind) > 0 {
		found, unmatched := client.CachedFinds(ctx, toFind)
		for imdbID, title := range found {
			imdbIDs[title.MediaType+strconv.Itoa(title.ID)] = imdbID
		}
		if len(unmatched) > 0 {
			s.explore.mu.Lock()
			for _, id := range unmatched {
				s.explore.unmatched[id] = true
			}
			s.explore.mu.Unlock()
			s.wakeExplore()
		}
	}
	return func(card *ExploreCard) {
		card.IMDbID = cmp.Or(card.IMDbID, imdbIDs[card.MediaType+strconv.Itoa(card.TMDBID)])
		key := card.MediaType + card.IMDbID
		if item, ok := library[key]; ok && card.IMDbID != "" {
			card.LibraryID, card.LibraryStatus, card.Progress = item.id, item.status, item.progress
		}
		if request, ok := requests[key]; ok && card.IMDbID != "" {
			card.RequestID, card.RequestStatus, card.RequestNote, card.RequestSeasons = request.RequestID, request.RequestStatus, request.RequestNote, request.RequestSeasons
		}
	}
}

// ExploreAcquire requests or adds one Explore title, resolving its IMDb ID through TMDB first.
func (s *Service) ExploreAcquire(ctx context.Context, actor string, perms Permissions, input ExploreInput) (ExploreCard, error) {
	if input.MediaType != MediaMovie && input.MediaType != MediaTV || input.TMDBID <= 0 {
		return ExploreCard{}, fmt.Errorf("%w: choose a movie or TV title from Explore", ErrInvalid)
	}
	if input.Search != "" && input.Search != "auto" && input.Search != "manual" {
		return ExploreCard{}, fmt.Errorf("%w: search must be auto or manual", ErrInvalid)
	}
	client, err := s.movies.TMDB(ctx)
	if err != nil {
		return ExploreCard{}, err
	}
	details, err := client.Lookup(ctx, input.MediaType, input.TMDBID)
	if err != nil {
		return ExploreCard{}, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
	}
	if details.IMDbID == "" {
		return ExploreCard{}, fmt.Errorf("%w: TMDB does not list an IMDb ID for this title yet, so it cannot be added", ErrInvalid)
	}
	card := exploreCard(details.TMDBTitle)
	card.IMDbID = details.IMDbID
	_, err = s.acquire(ctx, actor, perms, CreateInput{
		MediaType: card.MediaType, Provider: "omdb", ProviderID: card.IMDbID, Title: card.Title, Year: card.Year, Poster: card.Poster, Seasons: input.Seasons,
	}, AcceptInput{
		Action: input.Action, ProfileID: input.ProfileID, SubtitleProfileID: input.SubtitleProfileID, RootID: input.RootID, Monitored: input.Monitored,
		MonitorMode: input.MonitorMode, Manual: input.Search == "manual",
	})
	if err != nil {
		return ExploreCard{}, err
	}
	// Caching the reverse lookup lets other pages match this title right away.
	_, _ = client.Find(ctx, card.IMDbID)
	s.titleState(ctx, actor, &card)
	return card, nil
}

// titleState marks one card whose IMDb ID is known, looking up only that title instead of scanning the libraries.
func (s *Service) titleState(ctx context.Context, actor string, card *ExploreCard) {
	if card.IMDbID == "" {
		return
	}
	if card.MediaType == MediaMovie {
		if found, err := s.movies.Store.FindIMDb(ctx, card.IMDbID); err == nil {
			if movie, err := s.movies.Get(ctx, found.ID); err == nil {
				card.LibraryID, card.LibraryStatus, card.Progress = movie.ID, movie.Status, movie.Progress
			}
		}
	} else if found, err := s.tv.Store.FindIMDb(ctx, card.IMDbID); err == nil {
		if series, err := s.tv.Get(ctx, found.ID); err == nil {
			card.LibraryID, card.LibraryStatus = series.ID, series.Status
		}
	}
	var mediaType, providerID string
	_ = scanCardRequest(s.pool.QueryRow(ctx, `SELECT id, media_type, provider_id, status, seasons, `+cardNote+` FROM discovery_requests
		WHERE user_id = ?1 AND media_type = ?2 AND provider_id = ?3 AND status <> 'cancelled' ORDER BY created_at DESC LIMIT 1`,
		actor, card.MediaType, card.IMDbID), &mediaType, &providerID, card)
}

// cardNote is the decline reason or the last approval failure; other states carry no note.
const cardNote = `CASE status WHEN 'rejected' THEN decision_note WHEN 'approving' THEN coalesce(delivery->>'message', '') ELSE '' END`

// scanCardRequest reads a caller's request onto a card.
func scanCardRequest(row rowScanner, mediaType, providerID *string, card *ExploreCard) error {
	var id, status, note string
	var seasons []byte
	if err := row.Scan(&id, mediaType, providerID, &status, &seasons, &note); err != nil {
		return err
	}
	card.RequestID, card.RequestStatus, card.RequestNote = id, status, note
	return json.Unmarshal(seasons, &card.RequestSeasons)
}

// RefreshExplore renews cached lists for every region viewed since startup, resolves their IMDb IDs, and matches unmatched library titles.
func (s *Service) RefreshExplore(ctx context.Context, fresh bool) error {
	client, err := s.movies.TMDB(ctx)
	if errors.Is(err, movies.ErrNotConfigured) {
		return nil
	}
	if err != nil {
		return err
	}
	s.explore.mu.Lock()
	regions := make([]string, 0, len(s.explore.regions))
	for region := range s.explore.regions {
		regions = append(regions, region)
	}
	unmatched := s.explore.unmatched
	s.explore.unmatched = map[string]bool{}
	s.explore.mu.Unlock()
	for imdbID := range unmatched {
		if _, err := client.Find(ctx, imdbID); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	lists := client
	if fresh {
		lists = client.Fresh()
	}
	for _, region := range regions {
		for _, definition := range exploreRows(region) {
			row, _ := s.exploreRow(ctx, lists, definition)
			for _, card := range row.Cards {
				if _, err := client.Lookup(ctx, card.MediaType, card.TMDBID); err != nil && ctx.Err() != nil {
					return ctx.Err()
				}
			}
		}
	}
	return nil
}

// PruneTMDB drops cached TMDB answers and posters older than metadata.TMDBMaxAge.
func (s *Service) PruneTMDB(ctx context.Context) error {
	return metadata.PruneTMDB(ctx, s.pool, filepath.Join(s.movies.Downloads.Config().Directory, "posters"))
}

func (s *Service) runExplore(ctx context.Context) {
	ticker := time.NewTicker(ExploreRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = operations.TrackJob("explore", func() error { return s.RefreshExplore(ctx, true) })
			if err := operations.TrackJob("tmdb-prune", func() error { return s.PruneTMDB(ctx) }); err != nil && ctx.Err() == nil {
				logger.Warn("old TMDB data could not be pruned", "error", err)
			}
		case <-s.explore.wake:
			_ = s.RefreshExplore(ctx, false)
		}
	}
}

func (s *Service) handleExplore(w http.ResponseWriter, r *http.Request) {
	actor, canApprove, ok := s.caller(w, r)
	if !ok {
		return
	}
	view, err := s.Explore(r.Context(), actor, s.permissions(r, canApprove), r.URL.Query().Get("region"))
	s.respond(w, http.StatusOK, view, err)
}

func (s *Service) handleExploreAcquire(w http.ResponseWriter, r *http.Request) {
	actor, canApprove, ok := s.caller(w, r)
	if !ok {
		return
	}
	var input ExploreInput
	if !decodeBody(w, r, &input, true, "Explore") {
		return
	}
	card, err := s.ExploreAcquire(r.Context(), actor, s.permissions(r, canApprove), input)
	s.respond(w, http.StatusOK, card, err)
}

// AddOptions carries only the profile and root folder choices an adder needs, without the settings behind them.
type AddOptions struct {
	Profiles         []AddProfile        `json:"profiles"`
	SubtitleProfiles []AddProfile        `json:"subtitleProfiles"`
	MovieRoots       []movies.RootFolder `json:"movieRoots"`
	TVRoots          []movies.RootFolder `json:"tvRoots"`
}

type AddProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Service) AddOptions(ctx context.Context) (AddOptions, error) {
	profiles, err := s.movies.Store.Profiles(ctx)
	if err != nil {
		return AddOptions{}, err
	}
	movieConfig, err := s.movies.Store.Config(ctx)
	if err != nil {
		return AddOptions{}, err
	}
	tvConfig, err := s.tv.Store.Config(ctx)
	if err != nil {
		return AddOptions{}, err
	}
	options := AddOptions{Profiles: []AddProfile{}, MovieRoots: append([]movies.RootFolder{}, movieConfig.RootFolders...), TVRoots: append([]movies.RootFolder{}, tvConfig.RootFolders...)}
	for _, profile := range profiles {
		options.Profiles = append(options.Profiles, AddProfile{ID: profile.ID, Name: profile.Name})
	}
	rows, err := s.pool.Query(ctx, `SELECT id, coalesce(data->>'name', id) FROM subtitle_profiles ORDER BY id`)
	if err != nil {
		return AddOptions{}, err
	}
	defer rows.Close()
	options.SubtitleProfiles = []AddProfile{}
	for rows.Next() {
		var profile AddProfile
		if err := rows.Scan(&profile.ID, &profile.Name); err != nil {
			return AddOptions{}, err
		}
		options.SubtitleProfiles = append(options.SubtitleProfiles, profile)
	}
	return options, rows.Err()
}

func (s *Service) handleAddOptions(w http.ResponseWriter, r *http.Request) {
	options, err := s.AddOptions(r.Context())
	s.respond(w, http.StatusOK, options, err)
}
