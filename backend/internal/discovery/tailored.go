package discovery

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

const (
	tailoredTTL           = 24 * time.Hour
	tailoredExploreCount  = 6
	tailoredMusicCount    = 6
	tailoredMinActive     = 3
	tailoredRefreshBudget = 90 * time.Second
	jellyfinTasteTimeout  = 4 * time.Second
	watchTonightMaxPool   = 60
	watchTonightPicks     = 3
	maxMoodRunes          = 60
	maxFreePromptRunes    = 200
)

// AIStatus reports whether the server has a usable AI provider without exposing its settings.
func (s *Service) AIStatus(ctx context.Context) AIStatus {
	_, ok, err := s.AI.ConfiguredClient(ctx)
	return AIStatus{Configured: err == nil && ok}
}

func (s *Service) jellyfinTaste(ctx context.Context, actor string) movies.JellyfinTaste {
	jfID := s.userJellyfinID(ctx, actor)
	if jfID == "" {
		return movies.JellyfinTaste{WatchedIMDb: map[string]bool{}, WatchedTMDB: map[string]bool{}, WatchedTitles: map[string]bool{}}
	}
	jfCtx, cancel := context.WithTimeout(ctx, jellyfinTasteTimeout)
	defer cancel()
	taste, _ := s.movies.Store.JellyfinTaste(jfCtx, jfID)
	return taste
}

func (s *Service) beginTailored(key string) bool {
	s.tailoredMu.Lock()
	defer s.tailoredMu.Unlock()
	if s.tailoredBusy[key] {
		return false
	}
	s.tailoredBusy[key] = true
	return true
}

func (s *Service) endTailored(key string) {
	s.tailoredMu.Lock()
	delete(s.tailoredBusy, key)
	s.tailoredMu.Unlock()
}

func (s *Service) tailoredRefreshing(key string) bool {
	s.tailoredMu.Lock()
	defer s.tailoredMu.Unlock()
	return s.tailoredBusy[key]
}

// Dismiss hides one candidate from a stored recommendation and records it so future runs avoid it.
func (s *Service) Dismiss(ctx context.Context, actor, id string, input DismissInput) (Recommendation, error) {
	rec, err := s.Recommendation(ctx, actor, id)
	if err != nil {
		return Recommendation{}, err
	}
	index := 0
	if input.Candidate != nil {
		index = *input.Candidate
	}
	if index < 0 || index >= len(rec.Candidates) {
		return Recommendation{}, fmt.Errorf("%w: candidate does not exist", ErrInvalid)
	}
	candidate := rec.Candidates[index]
	rec.Candidates[index].Dismissed = true
	if err := s.updateRecommendationCandidates(ctx, rec.ID, rec.Candidates); err != nil {
		return Recommendation{}, err
	}
	titleKey := dismissalKey(candidate.Artist, candidate.Title)
	if titleKey != "" {
		label := candidate.Title
		if candidate.Artist != "" {
			label = candidate.Artist + " - " + candidate.Title
		}
		_ = s.recordDismissal(ctx, actor, candidate.MediaType, titleKey, label, candidate.ProviderID)
	}
	return s.Recommendation(ctx, actor, id)
}

func dismissalKey(artist, title string) string {
	if artist != "" {
		return normalizeTitle(artist) + "\x00" + normalizeTitle(title)
	}
	return normalizeTitle(title)
}

type exploreProfile struct {
	signals      []string
	favTitles    []string
	watchedList  []string
	libraryList  []string
	requestList  []string
	topGenres    []string
	avoidTitles  []string
	ownedIMDb    map[string]bool
	ownedTitles  map[string]bool
	watchedIMDb  map[string]bool
	watchedTMDB  map[string]bool
	watchedTitle map[string]bool
	dismissed    map[string]bool
}

func (s *Service) buildExploreProfile(ctx context.Context, actor string, avoidPrevious []string) exploreProfile {
	p := exploreProfile{
		ownedIMDb:    map[string]bool{},
		ownedTitles:  map[string]bool{},
		watchedIMDb:  map[string]bool{},
		watchedTMDB:  map[string]bool{},
		watchedTitle: map[string]bool{},
		dismissed:    map[string]bool{},
	}
	genreCounts := map[string]int{}
	addGenres := func(genres []string, weight int) {
		for _, g := range genres {
			if name := strings.TrimSpace(g); name != "" {
				genreCounts[name] += weight
			}
		}
	}

	taste := s.jellyfinTaste(ctx, actor)
	if len(taste.Watched) > 0 {
		p.signals = append(p.signals, "Jellyfin watch history")
		p.watchedIMDb = taste.WatchedIMDb
		p.watchedTMDB = taste.WatchedTMDB
		p.watchedTitle = taste.WatchedTitles
		for _, item := range taste.Watched {
			label := titleWithYear(item.Title, item.Year)
			if item.Favorite {
				if len(p.favTitles) < 12 {
					p.favTitles = append(p.favTitles, label)
				}
				addGenres(item.Genres, 3)
			} else {
				if len(p.watchedList) < 18 {
					p.watchedList = append(p.watchedList, label)
				}
				addGenres(item.Genres, 1)
			}
		}
	}

	hasLibrary := false
	if list, err := s.movies.List(ctx); err == nil {
		for _, movie := range list {
			hasLibrary = true
			if id := strings.ToLower(strings.TrimSpace(movie.Metadata.IMDbID)); id != "" {
				p.ownedIMDb[MediaMovie+"\x00"+id] = true
			}
			if key := normalizeTitle(movie.Metadata.Title); key != "" {
				p.ownedTitles[MediaMovie+"\x00"+key] = true
			}
			if len(p.libraryList) < 20 {
				p.libraryList = append(p.libraryList, titleWithYear(movie.Metadata.Title, movie.Metadata.Year))
			}
			addGenres(movie.Metadata.Genres, 1)
		}
	}
	if list, err := s.tv.List(ctx); err == nil {
		for _, show := range list {
			hasLibrary = true
			if id := strings.ToLower(strings.TrimSpace(show.Metadata.IMDbID)); id != "" {
				p.ownedIMDb[MediaTV+"\x00"+id] = true
			}
			if key := normalizeTitle(show.Metadata.Title); key != "" {
				p.ownedTitles[MediaTV+"\x00"+key] = true
			}
			if len(p.libraryList) < 30 {
				p.libraryList = append(p.libraryList, titleWithYear(show.Metadata.Title, show.Metadata.Year))
			}
			addGenres(show.Metadata.Genres, 1)
		}
	}
	if hasLibrary {
		p.signals = append(p.signals, "Your library")
	}

	if reqs, err := s.requestHistory(ctx, actor, historyLimit); err == nil && len(reqs) > 0 {
		p.signals = append(p.signals, "Your requests")
		p.requestList = reqs
	}

	if dismissedTitles, dismissedKeys, err := s.dismissals(ctx, actor, []string{MediaMovie, MediaTV}, 30); err == nil {
		p.dismissed = dismissedKeys
		p.avoidTitles = append(p.avoidTitles, dismissedTitles...)
	}
	p.avoidTitles = append(p.avoidTitles, avoidPrevious...)
	p.topGenres = topRanked(genreCounts, 6)
	return p
}

func (p exploreProfile) exclude(c Candidate) bool {
	if p.dismissed[c.MediaType+"\x00"+dismissalKey(c.Artist, c.Title)] {
		return true
	}
	if c.ProviderID != "" && p.dismissed[c.MediaType+"\x00id:"+strings.ToLower(c.ProviderID)] {
		return true
	}
	if c.ProviderID != "" && p.ownedIMDb[c.MediaType+"\x00"+strings.ToLower(c.ProviderID)] {
		return true
	}
	if p.ownedTitles[c.MediaType+"\x00"+normalizeTitle(c.Title)] {
		return true
	}
	if c.ProviderID != "" && p.watchedIMDb[strings.ToLower(c.ProviderID)] {
		return true
	}
	if c.TMDBID > 0 && p.watchedTMDB[c.MediaType+":"+strconv.Itoa(c.TMDBID)] {
		return true
	}
	if p.watchedTitle[c.MediaType+":"+strings.ToLower(strings.TrimSpace(c.Title))] {
		return true
	}
	return false
}

// TailoredExplore returns the caller's latest Explore picks and kicks off a background refresh when stale.
func (s *Service) TailoredExplore(ctx context.Context, actor string, perms Permissions) (TailoredView, error) {
	status := s.AIStatus(ctx)
	custom := status.Configured
	if !custom {
		pref, err := s.movies.Store.Cloud.Personalization(ctx, actor)
		if err != nil {
			return TailoredView{}, err
		}
		status.Configured = pref.Available && pref.Enabled
	}
	latest, err := s.latestRecommendationForTypes(ctx, actor, []string{"any", MediaMovie, MediaTV})
	if err != nil {
		return TailoredView{}, err
	}
	profile := s.buildExploreProfile(ctx, actor, nil)
	if latest != nil {
		s.filterExploreOwned(latest, profile)
	}
	key := "explore:" + actor
	refreshing := s.tailoredRefreshing(key)
	// A short Cloud result should not trigger another paid request on each event refresh.
	stale := latest == nil || s.now().Sub(latest.CreatedAt) > tailoredTTL || custom && activeCandidateCount(latest, false) < tailoredMinActive
	if status.Configured && stale && len(profile.signals) > 0 && !refreshing && s.beginTailored(key) {
		refreshing = true
		s.workers.Go(func() {
			defer s.endTailored(key)
			bg, cancel := context.WithTimeout(s.baseContext(), tailoredRefreshBudget)
			defer cancel()
			if _, err := s.generateExploreTailored(bg, actor, false); err != nil {
				logger.Warn("background explore recommendations failed", "error", err)
				return
			}
			events.Publish(events.Recommendations, actor)
		})
	}
	return TailoredView{
		Recommendation: latest,
		AIConfigured:   status.Configured,
		Refreshing:     refreshing,
		Signals:        nonNilStrings(profile.signals),
		Permissions:    perms,
	}, nil
}

// RefreshExploreTailored generates a fresh personalized movie/TV batch for Explore right away.
func (s *Service) RefreshExploreTailored(ctx context.Context, actor string, perms Permissions) (TailoredView, error) {
	rec, err := s.generateExploreTailored(ctx, actor, true)
	if err != nil {
		return TailoredView{}, err
	}
	profile := s.buildExploreProfile(ctx, actor, nil)
	events.Publish(events.Recommendations, actor)
	return TailoredView{
		Recommendation: &rec,
		AIConfigured:   true,
		Refreshing:     false,
		Signals:        nonNilStrings(profile.signals),
		Permissions:    perms,
	}, nil
}

func (s *Service) generateExploreTailored(ctx context.Context, actor string, avoidPrevious bool) (Recommendation, error) {
	client, configured, err := s.AI.ConfiguredClient(ctx)
	if err != nil {
		return Recommendation{}, err
	}
	var previous []string
	if avoidPrevious {
		if prev, _ := s.latestRecommendationForTypes(ctx, actor, []string{"any", MediaMovie, MediaTV}); prev != nil {
			for _, c := range prev.Candidates {
				previous = append(previous, c.Title)
			}
		}
	}
	profile := s.buildExploreProfile(ctx, actor, previous)
	var content, model string
	if configured {
		model = client.Model()
		content, err = client.Complete(ctx, buildExplorePrompt(profile, tailoredExploreCount+4))
	} else if hosted := s.movies.Store.Cloud; hosted != nil {
		model = "Constellarr Cloud"
		content, err = hosted.Recommend(ctx, actor, profile.topGenres, tailoredExploreCount+4)
	} else {
		return Recommendation{}, ErrNotConfigured
	}
	if err != nil {
		return Recommendation{}, err
	}
	parsed, err := parseCandidates(content, tailoredExploreCount+4)
	if err != nil {
		return Recommendation{}, err
	}
	// Drop non-video entries and already-known titles before resolving against TMDB/OMDb.
	filtered := make([]Candidate, 0, len(parsed))
	for _, c := range parsed {
		if (c.MediaType != MediaMovie && c.MediaType != MediaTV) || profile.exclude(c) {
			continue
		}
		filtered = append(filtered, c)
	}
	resolved, warnings := s.resolveExploreCandidates(ctx, filtered)
	kept := make([]Candidate, 0, tailoredExploreCount)
	for _, c := range resolved {
		if !c.Verified || profile.exclude(c) {
			continue
		}
		kept = append(kept, c)
		if len(kept) >= tailoredExploreCount {
			break
		}
	}
	if len(kept) == 0 {
		warnings = append(warnings, "The model did not return fresh verified recommendations.")
	}
	rec := Recommendation{
		ID: rand.Text(), UserID: actor, Model: model, MediaType: "any",
		Input:      RecommendationInput{MediaType: "any", UseHistory: true, Genres: profile.topGenres, Count: tailoredExploreCount},
		Candidates: kept, Warnings: warnings,
	}
	if err := s.insertRecommendation(ctx, rec); err != nil {
		return Recommendation{}, err
	}
	return s.recommendation(ctx, rec.ID)
}

func buildExplorePrompt(profile exploreProfile, count int) string {
	head := "Recommend movies and TV series tailored to this user's taste that they have NOT watched or added yet.\n" +
		"Reply with JSON only, in this exact shape:\n" +
		`{"candidates":[{"title":"Exact Title","mediaType":"movie","year":2020,"reason":"One crisp sentence connecting to their taste"}]}` + "\n" +
		"Only suggest real, released titles. mediaType must be \"movie\" or \"tv\".\n"
	tail := "\nReturn " + strconv.Itoa(count) + " diverse, high-quality candidates. Do not suggest anything in the watched, library, or avoid lists. Reply with JSON only."
	lines := []string{}
	if len(profile.favTitles) > 0 {
		lines = append(lines, "User favorites: "+strings.Join(profile.favTitles, ", ")+".")
	}
	if len(profile.watchedList) > 0 {
		lines = append(lines, "Recently watched: "+strings.Join(profile.watchedList, ", ")+".")
	}
	if len(profile.topGenres) > 0 {
		lines = append(lines, "Top genres: "+strings.Join(profile.topGenres, ", ")+".")
	}
	if len(profile.requestList) > 0 {
		lines = append(lines, "Previously requested: "+strings.Join(profile.requestList, ", ")+".")
	}
	if len(profile.libraryList) > 0 {
		lines = append(lines, "Already in library (do not suggest): "+strings.Join(profile.libraryList, ", ")+".")
	}
	if len(profile.avoidTitles) > 0 {
		lines = append(lines, "Avoid / not interested: "+strings.Join(dedupeStrings(profile.avoidTitles, 25), ", ")+".")
	}
	if len(lines) == 0 {
		lines = append(lines, "No personal history yet; suggest acclaimed modern movies and TV series across varied genres.")
	}
	body := strings.Join(lines, "\n") + "\n"
	budget := maxPromptRunes - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	return head + truncateRunes(body, max(0, budget)) + tail
}

// resolveExploreCandidates verifies movie/TV picks against TMDB for full artwork and ratings, falling back to OMDb when TMDB is unconfigured.
func (s *Service) resolveExploreCandidates(ctx context.Context, candidates []Candidate) ([]Candidate, []string) {
	client, err := s.movies.TMDB(ctx)
	if err != nil {
		return s.resolveCandidates(ctx, candidates)
	}
	resolved := make([]Candidate, len(candidates))
	copy(resolved, candidates)
	lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range resolved {
		wg.Go(func() {
			c := &resolved[i]
			titles, err := client.List(lookupCtx, "search/"+c.MediaType, url.Values{"query": {c.Title}})
			if err != nil || len(titles) == 0 {
				return
			}
			match, ok := bestTMDBMatch(titles, c.Title, c.Year)
			if !ok {
				return
			}
			c.TMDBID = match.ID
			c.Title = cmp.Or(match.Title, match.Name, c.Title)
			if date := cmp.Or(match.ReleaseDate, match.FirstAirDate); len(date) >= 4 {
				if parsedYear, err := strconv.Atoi(date[:4]); err == nil && parsedYear > 0 {
					c.Year = parsedYear
				}
			}
			c.Poster = metadata.TMDBImageLink("w342", match.PosterPath)
			c.Backdrop = metadata.TMDBImageLink("w780", match.BackdropPath)
			c.Rating = match.VoteAverage
			c.Genres = metadata.GenreNames(match.GenreIDs)
			imdbID := lookupIMDb(lookupCtx, client, c.MediaType, match.ID)
			if metadata.ValidIMDbID(imdbID) {
				c.Verified = true
				c.Provider = "omdb"
				c.ProviderID = strings.ToLower(imdbID)
				c.Verification = "Confirmed by TMDB"
			}
		})
	}
	wg.Wait()
	return resolved, []string{}
}

func bestTMDBMatch(titles []metadata.TMDBTitle, wantTitle string, wantYear int) (metadata.TMDBTitle, bool) {
	want := normalizeTitle(wantTitle)
	var best metadata.TMDBTitle
	bestScore := -1
	for _, item := range titles {
		name := cmp.Or(item.Title, item.Name)
		norm := normalizeTitle(name)
		if norm == "" {
			continue
		}
		score := 0
		if norm == want {
			score += 100
		} else if strings.Contains(norm, want) || strings.Contains(want, norm) {
			score += 40
		} else {
			continue
		}
		itemYear := 0
		if date := cmp.Or(item.ReleaseDate, item.FirstAirDate); len(date) >= 4 {
			itemYear, _ = strconv.Atoi(date[:4])
		}
		diff := yearDiff(itemYear, wantYear)
		if wantYear > 0 && diff == 0 {
			score += 30
		} else if wantYear > 0 && diff <= 1 {
			score += 15
		} else if wantYear > 0 && diff > 3 {
			score -= 30
		}
		if item.PosterPath != "" {
			score += 5
		}
		if score > bestScore {
			best, bestScore = item, score
		}
	}
	return best, bestScore >= 40
}

func (s *Service) filterExploreOwned(rec *Recommendation, profile exploreProfile) {
	for i := range rec.Candidates {
		c := &rec.Candidates[i]
		if c.Dismissed || c.Accepted {
			continue
		}
		if (c.ProviderID != "" && profile.ownedIMDb[c.MediaType+"\x00"+strings.ToLower(c.ProviderID)]) ||
			profile.ownedTitles[c.MediaType+"\x00"+normalizeTitle(c.Title)] {
			c.Accepted = true
		}
	}
}

type musicProfile struct {
	signals       []string
	artists       []string
	ownedAlbums   []string
	jellyfinMusic []string
	requestList   []string
	avoidTitles   []string
	ownedIDs      map[string]bool
	ownedKeys     map[string]bool
	dismissed     map[string]bool
}

func (s *Service) buildMusicProfile(ctx context.Context, actor string, avoidPrevious []string) musicProfile {
	p := musicProfile{
		ownedIDs:  map[string]bool{},
		ownedKeys: map[string]bool{},
		dismissed: map[string]bool{},
	}
	taste := s.jellyfinTaste(ctx, actor)
	if len(taste.Music) > 0 {
		p.signals = append(p.signals, "Jellyfin listening history")
		for _, item := range taste.Music {
			label := strings.TrimSpace(strings.Join(nonEmpty(item.Artist, item.Title), " - "))
			if label != "" && len(p.jellyfinMusic) < 20 {
				p.jellyfinMusic = append(p.jellyfinMusic, label)
			}
		}
	}
	if catalog, ok := s.music.(musicCatalog); ok {
		if artists, albums, err := catalog.Catalog(ctx); err == nil && (len(artists) > 0 || len(albums) > 0) {
			p.signals = append(p.signals, "Your music library")
			p.artists = dedupeStrings(artists, 25)
			for _, album := range albums {
				if album.ID != "" {
					p.ownedIDs[strings.ToLower(album.ID)] = true
				}
				p.ownedKeys[dismissalKey(album.Artist, album.Title)] = true
				p.ownedKeys[normalizeTitle(album.Title)] = true
				if len(p.ownedAlbums) < 25 {
					label := strings.TrimSpace(strings.Join(nonEmpty(album.Artist, album.Title), " - "))
					if label != "" {
						p.ownedAlbums = append(p.ownedAlbums, label)
					}
				}
			}
		}
	}
	if reqs, err := s.requestHistoryByType(ctx, actor, MediaMusic, historyLimit); err == nil && len(reqs) > 0 {
		p.signals = append(p.signals, "Your requests")
		p.requestList = reqs
	}
	if dismissedTitles, dismissedKeys, err := s.dismissals(ctx, actor, []string{MediaMusic}, 30); err == nil {
		p.dismissed = dismissedKeys
		p.avoidTitles = append(p.avoidTitles, dismissedTitles...)
	}
	p.avoidTitles = append(p.avoidTitles, avoidPrevious...)
	return p
}

func (p musicProfile) exclude(c Candidate) bool {
	if p.dismissed[MediaMusic+"\x00"+dismissalKey(c.Artist, c.Title)] || p.dismissed[MediaMusic+"\x00"+normalizeTitle(c.Title)] {
		return true
	}
	if c.ProviderID != "" && (p.dismissed[MediaMusic+"\x00id:"+strings.ToLower(c.ProviderID)] || p.ownedIDs[strings.ToLower(c.ProviderID)]) {
		return true
	}
	if p.ownedKeys[dismissalKey(c.Artist, c.Title)] {
		return true
	}
	return false
}

// TailoredMusic returns personalized MusicBrainz-verified album suggestions and auto-refreshes when stale.
func (s *Service) TailoredMusic(ctx context.Context, actor string, perms Permissions) (TailoredView, error) {
	if !s.typeAvailable(MediaMusic) {
		return TailoredView{Signals: []string{}, Permissions: perms}, nil
	}
	status := s.AIStatus(ctx)
	latest, err := s.latestRecommendationForTypes(ctx, actor, []string{MediaMusic})
	if err != nil {
		return TailoredView{}, err
	}
	profile := s.buildMusicProfile(ctx, actor, nil)
	if latest != nil {
		for i := range latest.Candidates {
			c := &latest.Candidates[i]
			if !c.Dismissed && !c.Accepted && ((c.ProviderID != "" && profile.ownedIDs[strings.ToLower(c.ProviderID)]) || profile.ownedKeys[dismissalKey(c.Artist, c.Title)]) {
				c.Accepted = true
			}
		}
	}
	key := "music:" + actor
	refreshing := s.tailoredRefreshing(key)
	stale := latest == nil || s.now().Sub(latest.CreatedAt) > tailoredTTL || activeCandidateCount(latest, true) < tailoredMinActive
	if status.Configured && stale && len(profile.signals) > 0 && !refreshing && s.beginTailored(key) {
		refreshing = true
		s.workers.Go(func() {
			defer s.endTailored(key)
			bg, cancel := context.WithTimeout(s.baseContext(), tailoredRefreshBudget)
			defer cancel()
			if _, err := s.generateMusicTailored(bg, actor, false); err != nil {
				logger.Warn("background music recommendations failed", "error", err)
				return
			}
			events.Publish(events.Recommendations, actor)
		})
	}
	return TailoredView{
		Recommendation: latest,
		AIConfigured:   status.Configured,
		Refreshing:     refreshing,
		Signals:        nonNilStrings(profile.signals),
		Permissions:    perms,
	}, nil
}

// RefreshMusicTailored generates fresh MusicBrainz-verified album suggestions right away.
func (s *Service) RefreshMusicTailored(ctx context.Context, actor string, perms Permissions) (TailoredView, error) {
	if !s.typeAvailable(MediaMusic) {
		return TailoredView{}, fmt.Errorf("%w: music recommendations are not configured on this server", ErrNotConfigured)
	}
	rec, err := s.generateMusicTailored(ctx, actor, true)
	if err != nil {
		return TailoredView{}, err
	}
	profile := s.buildMusicProfile(ctx, actor, nil)
	events.Publish(events.Recommendations, actor)
	return TailoredView{
		Recommendation: &rec,
		AIConfigured:   true,
		Refreshing:     false,
		Signals:        nonNilStrings(profile.signals),
		Permissions:    perms,
	}, nil
}

func (s *Service) generateMusicTailored(ctx context.Context, actor string, avoidPrevious bool) (Recommendation, error) {
	client, err := s.AI.Client(ctx)
	if err != nil {
		return Recommendation{}, err
	}
	var previous []string
	if avoidPrevious {
		if prev, _ := s.latestRecommendationForTypes(ctx, actor, []string{MediaMusic}); prev != nil {
			for _, c := range prev.Candidates {
				previous = append(previous, strings.TrimSpace(strings.Join(nonEmpty(c.Artist, c.Title), " - ")))
			}
		}
	}
	profile := s.buildMusicProfile(ctx, actor, previous)
	prompt := buildMusicPrompt(profile, tailoredMusicCount+4)
	content, err := client.Complete(ctx, prompt)
	if err != nil {
		return Recommendation{}, err
	}
	parsed, err := parseCandidates(content, tailoredMusicCount+4)
	if err != nil {
		return Recommendation{}, err
	}
	kept := make([]Candidate, 0, tailoredMusicCount)
	warnings := []string{}
	for _, candidate := range parsed {
		if candidate.MediaType != MediaMusic || profile.exclude(candidate) {
			continue
		}
		query := strings.TrimSpace(strings.Join(nonEmpty(candidate.Artist, candidate.Title), " "))
		items, err := s.music.Search(ctx, query, 5)
		if err != nil {
			warnings = append(warnings, "The music catalog could not be searched")
			break
		}
		matched, ok := bestMusicMatch(items, candidate.Title, candidate.Artist, candidate.Year)
		if !ok {
			continue
		}
		candidate.Verified = true
		candidate.Provider = MediaMusic
		candidate.ProviderID = matched.ID
		candidate.Title = cmp.Or(matched.Title, candidate.Title)
		candidate.Artist = cmp.Or(matched.Artist, candidate.Artist)
		if matched.Year > 0 {
			candidate.Year = matched.Year
		}
		candidate.Poster = matched.Poster
		candidate.Verification = "Confirmed by MusicBrainz"
		if profile.exclude(candidate) {
			continue
		}
		kept = append(kept, candidate)
		if len(kept) >= tailoredMusicCount {
			break
		}
	}
	if len(kept) == 0 && len(warnings) == 0 {
		warnings = append(warnings, "The model did not return verified album suggestions.")
	}
	rec := Recommendation{
		ID: rand.Text(), UserID: actor, Model: client.Model(), MediaType: MediaMusic,
		Input:      RecommendationInput{MediaType: MediaMusic, UseHistory: true, Count: tailoredMusicCount},
		Candidates: kept, Warnings: warnings,
	}
	if err := s.insertRecommendation(ctx, rec); err != nil {
		return Recommendation{}, err
	}
	return s.recommendation(ctx, rec.ID)
}

func buildMusicPrompt(profile musicProfile, count int) string {
	head := "Recommend studio albums for a personal music library that the user does NOT already own.\n" +
		"Include a mix of essential missing albums by artists they already love and standout albums by closely related artists.\n" +
		"Reply with JSON only, in this exact shape:\n" +
		`{"candidates":[{"title":"Album Title","artist":"Artist Name","mediaType":"music","year":2016,"reason":"One crisp sentence connecting to their taste"}]}` + "\n" +
		"Only suggest real, released studio albums. mediaType must be \"music\".\n"
	tail := "\nReturn " + strconv.Itoa(count) + " album candidates. Do not suggest albums already owned or avoided. Reply with JSON only."
	lines := []string{}
	if len(profile.jellyfinMusic) > 0 {
		lines = append(lines, "Recently played / favorite music: "+strings.Join(profile.jellyfinMusic, ", ")+".")
	}
	if len(profile.artists) > 0 {
		lines = append(lines, "Artists in library: "+strings.Join(profile.artists, ", ")+".")
	}
	if len(profile.ownedAlbums) > 0 {
		lines = append(lines, "Albums already owned (do not suggest): "+strings.Join(profile.ownedAlbums, ", ")+".")
	}
	if len(profile.requestList) > 0 {
		lines = append(lines, "Previously requested albums: "+strings.Join(profile.requestList, ", ")+".")
	}
	if len(profile.avoidTitles) > 0 {
		lines = append(lines, "Avoid / not interested: "+strings.Join(dedupeStrings(profile.avoidTitles, 25), ", ")+".")
	}
	if len(lines) == 0 {
		lines = append(lines, "No music history yet; suggest universally acclaimed landmark albums across diverse genres.")
	}
	body := strings.Join(lines, "\n") + "\n"
	budget := maxPromptRunes - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	return head + truncateRunes(body, max(0, budget)) + tail
}

func bestMusicMatch(items []MusicItem, wantTitle, wantArtist string, wantYear int) (MusicItem, bool) {
	wantT := normalizeTitle(wantTitle)
	wantA := normalizeTitle(wantArtist)
	var best MusicItem
	bestScore := -1
	for _, item := range items {
		if !validMusicID(strings.TrimSpace(item.ID)) {
			continue
		}
		normT := normalizeTitle(item.Title)
		if normT != wantT {
			continue
		}
		score := 100
		if wantA != "" {
			normA := normalizeTitle(item.Artist)
			if normA == wantA {
				score += 50
			} else if strings.Contains(normA, wantA) || strings.Contains(wantA, normA) {
				score += 20
			} else {
				continue
			}
		}
		if wantYear > 0 && yearDiff(item.Year, wantYear) <= 1 {
			score += 10
		}
		if score > bestScore {
			best, bestScore = item, score
		}
	}
	return best, bestScore >= 100
}

// WatchTonight picks 3 available titles from the user's own library (preferring unwatched in Jellyfin) for a mood or prompt.
func (s *Service) WatchTonight(ctx context.Context, actor string, input WatchTonightInput) (WatchTonightResult, error) {
	mediaType := strings.ToLower(strings.TrimSpace(input.MediaType))
	if mediaType == "" {
		mediaType = "any"
	}
	if mediaType != "any" && mediaType != MediaMovie && mediaType != MediaTV {
		return WatchTonightResult{}, fmt.Errorf("%w: mediaType must be any, movie, or tv", ErrInvalid)
	}
	mood, err := plainText(input.Mood, maxMoodRunes, false)
	if err != nil {
		return WatchTonightResult{}, err
	}
	freePrompt, err := plainText(input.Prompt, maxFreePromptRunes, false)
	if err != nil {
		return WatchTonightResult{}, err
	}
	client, err := s.AI.Client(ctx)
	if err != nil {
		return WatchTonightResult{}, err
	}

	type libraryEntry struct {
		key     string
		pick    WatchTonightPick
		plot    string
		imdbID  string
		watched bool
	}

	taste := s.jellyfinTaste(ctx, actor)
	all := []libraryEntry{}
	unwatched := []libraryEntry{}

	if mediaType == "any" || mediaType == MediaMovie {
		if list, err := s.movies.List(ctx); err == nil {
			for _, movie := range list {
				if !hasPresentMovieFile(movie) {
					continue
				}
				if input.MaxMins > 0 && movie.Metadata.Runtime > 0 && movie.Metadata.Runtime > input.MaxMins {
					continue
				}
				imdb := strings.ToLower(strings.TrimSpace(movie.Metadata.IMDbID))
				watched := (imdb != "" && taste.WatchedIMDb[imdb]) || taste.WatchedTitles[MediaMovie+":"+strings.ToLower(strings.TrimSpace(movie.Metadata.Title))]
				entry := libraryEntry{
					key:    "m:" + movie.ID,
					imdbID: imdb,
					plot:   truncateRunes(strings.TrimSpace(movie.Metadata.Plot), 110),
					watched: watched,
					pick: WatchTonightPick{
						LibraryID: movie.ID, MediaType: MediaMovie, Title: movie.Metadata.Title,
						Year: movie.Metadata.Year, Runtime: movie.Metadata.Runtime, Rating: movie.Metadata.Rating,
						Genres: movie.Metadata.Genres, Poster: movie.Metadata.Poster,
					},
				}
				all = append(all, entry)
				if !watched {
					unwatched = append(unwatched, entry)
				}
			}
		}
	}
	if mediaType == "any" || mediaType == MediaTV {
		if list, err := s.tv.List(ctx); err == nil {
			for _, show := range list {
				if show.Downloaded <= 0 {
					continue
				}
				if input.MaxMins > 0 && show.Metadata.Runtime > 0 && show.Metadata.Runtime > input.MaxMins {
					continue
				}
				imdb := strings.ToLower(strings.TrimSpace(show.Metadata.IMDbID))
				watched := (imdb != "" && taste.WatchedIMDb[imdb]) || taste.WatchedTitles[MediaTV+":"+strings.ToLower(strings.TrimSpace(show.Metadata.Title))]
				entry := libraryEntry{
					key:     "t:" + show.ID,
					imdbID:  imdb,
					plot:    truncateRunes(strings.TrimSpace(show.Metadata.Plot), 110),
					watched: watched,
					pick: WatchTonightPick{
						LibraryID: show.ID, MediaType: MediaTV, Title: show.Metadata.Title,
						Year: show.Metadata.Year, Runtime: show.Metadata.Runtime, Rating: show.Metadata.Rating,
						Genres: show.Metadata.Genres, Poster: show.Metadata.Poster,
					},
				}
				all = append(all, entry)
				if !watched {
					unwatched = append(unwatched, entry)
				}
			}
		}
	}

	if len(all) == 0 {
		return WatchTonightResult{Picks: []WatchTonightPick{}, Model: client.Model()}, nil
	}

	hasWatchedData := len(taste.WatchedIMDb) > 0 || len(taste.WatchedTitles) > 0
	pool := all
	unwatchedOnly := false
	if hasWatchedData && len(unwatched) > 0 {
		pool = unwatched
		unwatchedOnly = true
	}

	// Sort newest/highest-rated with a time-seeded rotation when the library exceeds the prompt cap.
	if len(pool) > watchTonightMaxPool {
		shift := int(s.now().UnixNano()/1_000_000) % len(pool)
		if shift < 0 {
			shift = -shift
		}
		rotated := make([]libraryEntry, 0, watchTonightMaxPool)
		for i := 0; i < watchTonightMaxPool; i++ {
			rotated = append(rotated, pool[(shift+i)%len(pool)])
		}
		pool = rotated
	}

	byKey := make(map[string]WatchTonightPick, len(pool))
	catalogLines := make([]string, 0, len(pool))
	for _, entry := range pool {
		byKey[entry.key] = entry.pick
		parts := []string{entry.pick.Title}
		if entry.pick.Year > 0 {
			parts = append(parts, "("+strconv.Itoa(entry.pick.Year)+")")
		}
		meta := []string{entry.pick.MediaType}
		if entry.pick.Runtime > 0 {
			meta = append(meta, strconv.Itoa(entry.pick.Runtime)+"m")
		}
		if len(entry.pick.Genres) > 0 {
			meta = append(meta, strings.Join(entry.pick.Genres[:min(3, len(entry.pick.Genres))], "/"))
		}
		line := "- [" + entry.key + "] " + strings.Join(parts, " ") + " | " + strings.Join(meta, ", ")
		if entry.plot != "" {
			line += " | " + entry.plot
		}
		catalogLines = append(catalogLines, line)
	}

	head := "Pick up to " + strconv.Itoa(min(watchTonightPicks, len(pool))) + " titles from ONLY the user's library list below for tonight's watch.\n" +
		"Reply with JSON only in this exact shape:\n" +
		`{"picks":[{"id":"m:123","reason":"One short, inviting sentence on why it fits tonight"}]}` + "\n" +
		"Every id MUST exactly match a bracketed [id] from the catalog below. Never invent titles.\n"
	prefLines := []string{}
	if mood != "" {
		prefLines = append(prefLines, "Mood: "+mood+".")
	}
	if freePrompt != "" {
		prefLines = append(prefLines, "User request: "+freePrompt+".")
	}
	if input.MaxMins > 0 {
		prefLines = append(prefLines, "Prefer something under "+strconv.Itoa(input.MaxMins)+" minutes.")
	}
	if len(taste.Watched) > 0 {
		favs := []string{}
		for _, item := range taste.Watched {
			if item.Favorite && len(favs) < 8 {
				favs = append(favs, item.Title)
			}
		}
		if len(favs) > 0 {
			prefLines = append(prefLines, "User favorites for taste context: "+strings.Join(favs, ", ")+".")
		}
	}
	tail := "\nReturn JSON only."
	body := ""
	if len(prefLines) > 0 {
		body += strings.Join(prefLines, "\n") + "\n"
	}
	body += "Catalog:\n" + strings.Join(catalogLines, "\n") + "\n"
	budget := maxPromptRunes - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	content, err := client.Complete(ctx, head+truncateRunes(body, max(0, budget))+tail)
	if err != nil {
		return WatchTonightResult{}, err
	}

	payload := extractJSON(content)
	if payload == "" {
		return WatchTonightResult{}, fmt.Errorf("%w: the AI provider returned an unusable watch list", ErrUpstream)
	}
	var doc struct {
		Picks []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"picks"`
	}
	if err := json.Unmarshal([]byte(payload), &doc); err != nil {
		return WatchTonightResult{}, fmt.Errorf("%w: the AI provider returned an unusable watch list", ErrUpstream)
	}
	picks := make([]WatchTonightPick, 0, watchTonightPicks)
	seen := map[string]bool{}
	for _, raw := range doc.Picks {
		id := strings.TrimSpace(strings.Trim(raw.ID, "[]"))
		pick, ok := byKey[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		reason, _ := plainText(raw.Reason, reasonRunes, false)
		pick.Reason = reason
		picks = append(picks, pick)
		if len(picks) >= watchTonightPicks {
			break
		}
	}
	return WatchTonightResult{
		Picks:         picks,
		Model:         client.Model(),
		UnwatchedOnly: unwatchedOnly,
		PoolSize:      len(pool),
	}, nil
}

func hasPresentMovieFile(movie movies.Movie) bool {
	for _, file := range movie.Files {
		if !file.Missing {
			return true
		}
	}
	return false
}

func (s *Service) requestHistoryByType(ctx context.Context, actor, mediaType string, limit int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT title FROM discovery_requests
		WHERE user_id = ?1 AND media_type = ?2 AND status IN ('pending', 'approving', 'approved', 'available')
		ORDER BY created_at DESC LIMIT ?3`, actor, mediaType, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	titles := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return nil, err
		}
		key := strings.ToLower(strings.TrimSpace(title))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		titles = append(titles, title)
	}
	return titles, rows.Err()
}

func activeCandidateCount(rec *Recommendation, music bool) int {
	if rec == nil {
		return 0
	}
	count := 0
	for _, c := range rec.Candidates {
		if !c.Verified || c.Accepted || c.Dismissed {
			continue
		}
		if music && c.MediaType != MediaMusic {
			continue
		}
		if !music && c.MediaType == MediaMusic {
			continue
		}
		count++
	}
	return count
}

func titleWithYear(title string, year int) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}
	if year > 0 {
		return title + " (" + strconv.Itoa(year) + ")"
	}
	return title
}

func topRanked(counts map[string]int, limit int) []string {
	type pair struct {
		name  string
		count int
	}
	pairs := make([]pair, 0, len(counts))
	for name, count := range counts {
		pairs = append(pairs, pair{name, count})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].count != pairs[j].count {
			return pairs[i].count > pairs[j].count
		}
		return pairs[i].name < pairs[j].name
	})
	out := make([]string, 0, min(limit, len(pairs)))
	for i := 0; i < len(pairs) && i < limit; i++ {
		out = append(out, pairs[i].name)
	}
	return out
}

func dedupeStrings(items []string, limit int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, min(limit, len(items)))
	for _, raw := range items {
		value := strings.TrimSpace(raw)
		key := strings.ToLower(value)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, value)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func nonEmpty(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return slices.Clone(values)
}
