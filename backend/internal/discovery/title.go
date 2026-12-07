package discovery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"golang.org/x/sync/singleflight"
)

// TitleView is what TMDB adds to a title page: artwork, trailers, and people; related titles load separately.
// Metadata and Card describe the title itself for an Explore title page that has no library entry.
type TitleView struct {
	TMDBID      int            `json:"tmdbId"`
	Metadata    metadata.Title `json:"metadata"`
	Card        ExploreCard    `json:"card"`
	Tagline     string         `json:"tagline"`
	Logo        string         `json:"logo"`
	Backdrop    string         `json:"backdrop"`
	Studio      string         `json:"studio"`
	Keywords    []string       `json:"keywords"`
	Trailers    []TitleVideo   `json:"trailers"`
	People      []TitlePerson  `json:"people"`
	Seasons     []TitleSeason  `json:"seasons"`
	Permissions Permissions    `json:"permissions"`
}

type TitleVideo struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type TitleSeason struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

type TitlePerson struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Role  string `json:"role"`
	Photo string `json:"photo"`
}

var crewJobs = map[string]bool{"Director": true, "Screenplay": true, "Writer": true, "Novel": true, "Original Music Composer": true}

// Title reads a movie or series by TMDB ID, or by IMDb ID when tmdbID is zero.
func (s *Service) Title(ctx context.Context, actor string, perms Permissions, mediaType, imdbID string, tmdbID int) (TitleView, error) {
	imdbID = strings.ToLower(strings.TrimSpace(imdbID))
	if mediaType != MediaMovie && mediaType != MediaTV || tmdbID <= 0 && !metadata.ValidIMDbID(imdbID) {
		return TitleView{}, fmt.Errorf("%w: choose a movie or series with a TMDB or IMDb ID", ErrInvalid)
	}
	client, err := s.movies.TMDB(ctx)
	if err != nil {
		return TitleView{}, err
	}
	opened := ""
	if tmdbID <= 0 {
		opened = imdbID
		found, err := client.Find(ctx, imdbID)
		if err != nil {
			return TitleView{}, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
		}
		if found.MediaType != mediaType {
			return TitleView{}, fmt.Errorf("%w: TMDB lists %s under another media type", ErrNotFound, imdbID)
		}
		tmdbID = found.ID
	}
	details, err := client.Details(ctx, mediaType, tmdbID)
	if err != nil {
		return TitleView{}, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
	}
	view := TitleView{
		TMDBID: details.ID, Metadata: titleMetadata(details), Card: exploreCard(details.TMDBTitle),
		Tagline: details.Tagline, Backdrop: metadata.TMDBImageLink("w1280", details.BackdropPath),
		Keywords: []string{}, Trailers: []TitleVideo{}, People: []TitlePerson{}, Seasons: []TitleSeason{}, Permissions: perms,
	}
	for _, season := range details.SeasonList {
		view.Seasons = append(view.Seasons, TitleSeason{season.Number, season.Name})
	}
	// TMDB sometimes omits the IMDb ID; the ID the page was opened by, or a cached lookup, still links the title to the library.
	view.Card.IMDbID = cmp.Or(details.IMDbID, opened)
	if view.Card.IMDbID == "" {
		view.Card.IMDbID = client.CachedIMDb(ctx, mediaType, details.ID)
	}
	view.Metadata.IMDbID = view.Card.IMDbID
	s.titleState(ctx, actor, &view.Card)
	for _, logo := range details.Images.Logos {
		if strings.HasSuffix(logo.FilePath, ".png") && (logo.Language == "en" || logo.Language == "") {
			view.Logo = metadata.TMDBImageLink("w500", logo.FilePath)
			break
		}
	}
	if studios := slices.Concat(details.Networks, details.Companies); len(studios) > 0 {
		view.Studio = studios[0].Name
	}
	for _, keyword := range append(details.Keywords.Keywords, details.Keywords.Results...) {
		view.Keywords = append(view.Keywords, keyword.Name)
	}
	for _, video := range details.Videos.Results {
		if video.Site == "YouTube" && (video.Type == "Trailer" || video.Type == "Teaser") {
			view.Trailers = append(view.Trailers, TitleVideo{video.Key, video.Name, video.Type})
		}
	}
	// Official trailers lead so the hero plays the best one.
	slices.SortStableFunc(view.Trailers, func(a, b TitleVideo) int { return strings.Compare(b.Type, a.Type) })
	for _, credit := range details.Credits.Cast[:min(15, len(details.Credits.Cast))] {
		view.People = append(view.People, TitlePerson{credit.ID, credit.Name, credit.Character, metadata.TMDBImageLink("w185", credit.ProfilePath)})
	}
	for _, credit := range details.Credits.Crew {
		if crewJobs[credit.Job] && !slices.ContainsFunc(view.People, func(person TitlePerson) bool { return person.ID == credit.ID }) {
			view.People = append(view.People, TitlePerson{credit.ID, credit.Name, strings.ToLower(credit.Job), metadata.TMDBImageLink("w185", credit.ProfilePath)})
		}
	}
	return view, nil
}

// titleMetadata describes a TMDB title the way the library does, with TMDB's score in place of OMDb's ratings.
func titleMetadata(details metadata.TMDBDetails) metadata.Title {
	card := exploreCard(details.TMDBTitle)
	title := metadata.Title{
		IMDbID: details.IMDbID, Title: card.Title, Year: card.Year, TotalSeasons: details.Seasons,
		Released: cmp.Or(details.ReleaseDate, details.FirstAirDate), Runtime: details.Runtime,
		Directors: []string{}, Cast: []string{}, Genres: []string{}, Poster: card.Poster, Plot: details.Overview,
	}
	if title.Runtime == 0 && len(details.EpisodeRunTime) > 0 {
		title.Runtime = details.EpisodeRunTime[0]
	}
	if details.VoteCount > 0 {
		title.Ratings = []metadata.Rating{{Source: "TMDB", Value: strconv.FormatFloat(details.VoteAverage, 'f', 1, 64)}}
	}
	for _, genre := range details.Genres {
		title.Genres = append(title.Genres, genre.Name)
	}
	// Series list their creators where movies list directors; a creator often directs too.
	for _, creator := range details.CreatedBy {
		title.Directors = append(title.Directors, creator.Name)
	}
	for _, credit := range details.Credits.Crew {
		if credit.Job == "Director" && !slices.Contains(title.Directors, credit.Name) {
			title.Directors = append(title.Directors, credit.Name)
		}
	}
	for _, credit := range details.Credits.Cast[:min(5, len(details.Credits.Cast))] {
		title.Cast = append(title.Cast, credit.Name)
	}
	return title
}

// TitleRows reads the related titles of a TMDB movie or series, which the page loads after its main content because they take more TMDB calls.
func (s *Service) TitleRows(ctx context.Context, actor, mediaType string, tmdbID int) ([]ExploreRow, error) {
	if mediaType != MediaMovie && mediaType != MediaTV || tmdbID <= 0 {
		return nil, fmt.Errorf("%w: choose a movie or series with a TMDB ID", ErrInvalid)
	}
	client, err := s.movies.TMDB(ctx)
	if err != nil {
		return nil, err
	}
	details, err := client.Details(ctx, mediaType, tmdbID)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
	}
	var director metadata.TMDBCredit
	if i := slices.IndexFunc(details.Credits.Crew, func(credit metadata.TMDBCredit) bool { return credit.Job == "Director" }); i >= 0 {
		director = details.Credits.Crew[i]
	}
	var lead metadata.TMDBCredit
	if len(details.Credits.Cast) > 0 {
		lead = details.Credits.Cast[0]
	}
	rows := make([]ExploreRow, 4)
	var wg sync.WaitGroup
	if details.Collection != nil {
		wg.Go(func() {
			if collection, err := client.Collection(ctx, details.Collection.ID); err == nil {
				// Announced titles without a date go last.
				slices.SortStableFunc(collection.Parts, func(a, b metadata.TMDBTitle) int {
					return strings.Compare(cmp.Or(a.ReleaseDate, "9999"), cmp.Or(b.ReleaseDate, "9999"))
				})
				rows[0] = titleRow("collection", collection.Name, collection.Parts, MediaMovie, 0)
			}
		})
	}
	similar := details.Recommendations.Results
	if len(similar) == 0 {
		similar = details.Similar.Results
	}
	rows[1] = titleRow("similar", "More like this", similar, mediaType, details.ID)
	if director.ID > 0 {
		wg.Go(func() {
			if credits, err := client.Credits(ctx, director.ID); err == nil {
				rows[2] = titleRow("director", "More from "+director.Name, popular(credits.Crew, func(title metadata.TMDBTitle) bool { return title.Job == "Director" }), "", details.ID)
			}
		})
	}
	if lead.ID > 0 {
		wg.Go(func() {
			if credits, err := client.Credits(ctx, lead.ID); err == nil {
				rows[3] = titleRow("actor", "More with "+lead.Name, popular(credits.Cast, func(title metadata.TMDBTitle) bool {
					return !strings.Contains(strings.ToLower(title.Character), "self")
				}), "", details.ID)
			}
		})
	}
	wg.Wait()
	rows = slices.DeleteFunc(rows, func(row ExploreRow) bool { return len(row.Cards) == 0 })
	mark := s.exploreState(ctx, actor)
	for i := range rows {
		for j := range rows[i].Cards {
			mark(&rows[i].Cards[j])
		}
	}
	return rows, nil
}

// popular keeps the wanted credits, best known first.
func popular(titles []metadata.TMDBTitle, keep func(metadata.TMDBTitle) bool) []metadata.TMDBTitle {
	titles = slices.DeleteFunc(slices.Clone(titles), func(title metadata.TMDBTitle) bool { return !keep(title) })
	slices.SortStableFunc(titles, func(a, b metadata.TMDBTitle) int { return b.VoteCount - a.VoteCount })
	return titles
}

// titleRow turns TMDB titles into cards, dropping people, repeats, and the title the page shows; only collections are shown whole.
func titleRow(id, title string, titles []metadata.TMDBTitle, mediaType string, current int) ExploreRow {
	row := ExploreRow{ID: id, Title: title, Cards: []ExploreCard{}}
	seen := map[string]bool{}
	for _, item := range titles {
		item.MediaType = cmp.Or(item.MediaType, mediaType)
		key := item.MediaType + fmt.Sprint(item.ID)
		if (item.MediaType != MediaMovie && item.MediaType != MediaTV) || seen[key] || item.ID == current || (len(row.Cards) == 20 && id != "collection") {
			continue
		}
		seen[key] = true
		row.Cards = append(row.Cards, exploreCard(item))
	}
	return row
}

func (s *Service) handleTitle(w http.ResponseWriter, r *http.Request) {
	actor, canApprove, ok := s.caller(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	tmdbID, _ := strconv.Atoi(query.Get("tmdb"))
	view, err := s.Title(r.Context(), actor, s.permissions(r, canApprove), query.Get("type"), query.Get("imdb"), tmdbID)
	s.respond(w, http.StatusOK, view, err)
}

// searchLookupBudget bounds the identity lookups one search may wait for; later searches read them from the cache.
const searchLookupBudget = 5 * time.Second

// identityLookups caps the TMDB identity lookups of all searches together, since TMDB turns bursts away.
var identityLookups = make(chan struct{}, 6)

// identityCalls lets searches that want the same title at once share one lookup.
var identityCalls singleflight.Group

// lookupIMDb resolves a title's IMDb ID, waiting out TMDB rate limits until ctx ends, and returns "" when it cannot.
func lookupIMDb(ctx context.Context, client *metadata.TMDB, mediaType string, id int) string {
	shared := identityCalls.DoChan(mediaType+"/"+strconv.Itoa(id), func() (any, error) {
		select {
		case identityLookups <- struct{}{}:
			defer func() { <-identityLookups }()
		case <-ctx.Done():
			return "", nil
		}
		// A rate-limited lookup keeps its slot while it waits, so fewer lookups reach TMDB until it recovers.
		for wait := 250 * time.Millisecond; ; wait *= 2 {
			details, err := client.Lookup(ctx, mediaType, id)
			if providerErr, ok := errors.AsType[*metadata.Error](err); !ok || providerErr.Kind != "rate limited" {
				return details.IMDbID, nil
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return "", nil
			}
		}
	})
	// A search that joined another's lookup still stops at its own deadline.
	select {
	case result := <-shared:
		return result.Val.(string)
	case <-ctx.Done():
		return ""
	}
}

// ExploreSearch is a TMDB title search, marked with library and request state like Explore rows.
type ExploreSearch struct {
	Cards []ExploreCard `json:"cards"`
}

// Search finds movies, series, or both by name; people in TMDB's mixed results are dropped.
func (s *Service) Search(ctx context.Context, actor, mediaType, query string) (ExploreSearch, error) {
	query = strings.TrimSpace(query)
	if mediaType != "" && mediaType != MediaMovie && mediaType != MediaTV || query == "" || utf8.RuneCountInString(query) > maxQueryRunes {
		return ExploreSearch{}, fmt.Errorf("%w: enter a title up to %d characters and, optionally, the movie or tv type", ErrInvalid, maxQueryRunes)
	}
	client, err := s.movies.TMDB(ctx)
	if err != nil {
		return ExploreSearch{}, err
	}
	titles, err := client.List(ctx, "search/"+cmp.Or(mediaType, "multi"), url.Values{"query": {query}})
	if err != nil {
		return ExploreSearch{}, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
	}
	cards := titleRow("search", "", titles, mediaType, 0).Cards
	// Library and request state match by IMDb ID, so uncached results are looked up now, within a short budget.
	lookups, cancel := context.WithTimeout(ctx, searchLookupBudget)
	defer cancel()
	var wg sync.WaitGroup
	for i := range cards {
		wg.Go(func() {
			if imdbID := lookupIMDb(lookups, client, cards[i].MediaType, cards[i].TMDBID); imdbID != "" {
				cards[i].IMDbID = imdbID
			}
		})
	}
	wg.Wait()
	mark := s.exploreState(ctx, actor)
	for i := range cards {
		mark(&cards[i])
	}
	return ExploreSearch{Cards: cards}, nil
}

func (s *Service) handleSearch(w http.ResponseWriter, r *http.Request) {
	actor, _, ok := s.caller(w, r)
	if !ok {
		return
	}
	results, err := s.Search(r.Context(), actor, r.URL.Query().Get("type"), r.URL.Query().Get("q"))
	s.respond(w, http.StatusOK, results, err)
}

func (s *Service) handleTitleRows(w http.ResponseWriter, r *http.Request) {
	actor, _, ok := s.caller(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	tmdbID, _ := strconv.Atoi(query.Get("tmdb"))
	rows, err := s.TitleRows(r.Context(), actor, query.Get("type"), tmdbID)
	s.respond(w, http.StatusOK, rows, err)
}
