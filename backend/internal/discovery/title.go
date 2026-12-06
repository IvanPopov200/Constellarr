package discovery

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
)

// TitleView is what TMDB adds to a library title page: artwork, trailers, people, and related titles with their library state.
type TitleView struct {
	TMDBID      int           `json:"tmdbId"`
	Tagline     string        `json:"tagline"`
	Logo        string        `json:"logo"`
	Backdrop    string        `json:"backdrop"`
	Studio      string        `json:"studio"`
	Keywords    []string      `json:"keywords"`
	Trailers    []TitleVideo  `json:"trailers"`
	People      []TitlePerson `json:"people"`
	Rows        []ExploreRow  `json:"rows"`
	Permissions Permissions   `json:"permissions"`
}

type TitleVideo struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type TitlePerson struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Role  string `json:"role"`
	Photo string `json:"photo"`
}

var crewJobs = map[string]bool{"Director": true, "Screenplay": true, "Writer": true, "Novel": true, "Original Music Composer": true}

// Title reads a movie or series by IMDb ID; rows TMDB cannot fill are left out so the page hides them.
func (s *Service) Title(ctx context.Context, actor string, perms Permissions, mediaType, imdbID string) (TitleView, error) {
	imdbID = strings.ToLower(strings.TrimSpace(imdbID))
	if mediaType != MediaMovie && mediaType != MediaTV || !metadata.ValidIMDbID(imdbID) {
		return TitleView{}, fmt.Errorf("%w: choose a movie or series with an IMDb ID", ErrInvalid)
	}
	client, err := s.movies.TMDB(ctx)
	if err != nil {
		return TitleView{}, err
	}
	found, err := client.Find(ctx, imdbID)
	if err != nil {
		return TitleView{}, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
	}
	details, err := client.Details(ctx, mediaType, found.ID)
	if err != nil {
		return TitleView{}, fmt.Errorf("%w: %s", ErrUpstream, sanitize(err.Error()))
	}
	view := TitleView{
		TMDBID: details.ID, Tagline: details.Tagline, Backdrop: metadata.TMDBImageLink("w1280", details.BackdropPath),
		Keywords: []string{}, Trailers: []TitleVideo{}, People: []TitlePerson{}, Rows: []ExploreRow{}, Permissions: perms,
	}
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
	var director, lead metadata.TMDBCredit
	if len(details.Credits.Cast) > 0 {
		lead = details.Credits.Cast[0]
	}
	for _, credit := range details.Credits.Cast[:min(15, len(details.Credits.Cast))] {
		view.People = append(view.People, TitlePerson{credit.ID, credit.Name, credit.Character, metadata.TMDBImageLink("w185", credit.ProfilePath)})
	}
	for _, credit := range details.Credits.Crew {
		if credit.Job == "Director" && director.ID == 0 {
			director = credit
		}
		if crewJobs[credit.Job] && !slices.ContainsFunc(view.People, func(person TitlePerson) bool { return person.ID == credit.ID }) {
			view.People = append(view.People, TitlePerson{credit.ID, credit.Name, strings.ToLower(credit.Job), metadata.TMDBImageLink("w185", credit.ProfilePath)})
		}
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
			if person, err := client.Person(ctx, director.ID); err == nil {
				rows[2] = titleRow("director", "More from "+person.Name, popular(person.Credits.Crew, func(title metadata.TMDBTitle) bool { return title.Job == "Director" }), "", details.ID)
			}
		})
	}
	if lead.ID > 0 {
		wg.Go(func() {
			if person, err := client.Person(ctx, lead.ID); err == nil {
				rows[3] = titleRow("actor", "More with "+person.Name, popular(person.Credits.Cast, func(title metadata.TMDBTitle) bool {
					return !strings.Contains(strings.ToLower(title.Character), "self")
				}), "", details.ID)
			}
		})
	}
	wg.Wait()
	for _, row := range rows {
		if len(row.Cards) > 0 {
			view.Rows = append(view.Rows, row)
		}
	}
	s.markCards(ctx, client, actor, view.Rows)
	return view, nil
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

// markCards resolves each card's IMDb ID, from the cache first, so library and request state can be shown.
func (s *Service) markCards(ctx context.Context, client *metadata.TMDB, actor string, rows []ExploreRow) {
	live, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range rows {
		for j := range rows[i].Cards {
			card := &rows[i].Cards[j]
			wg.Go(func() {
				details, err := client.Offline().Lookup(ctx, card.MediaType, card.TMDBID)
				if err != nil {
					limit <- struct{}{}
					details, err = client.Lookup(live, card.MediaType, card.TMDBID)
					<-limit
				}
				if err == nil {
					card.IMDbID = details.IMDbID
				}
			})
		}
	}
	wg.Wait()
	mark := s.exploreState(ctx, actor)
	for i := range rows {
		for j := range rows[i].Cards {
			mark(&rows[i].Cards[j])
		}
	}
}

func (s *Service) handleTitle(w http.ResponseWriter, r *http.Request) {
	actor, canApprove, ok := s.caller(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	view, err := s.Title(r.Context(), actor, s.permissions(r, canApprove), query.Get("type"), query.Get("imdb"))
	s.respond(w, http.StatusOK, view, err)
}
