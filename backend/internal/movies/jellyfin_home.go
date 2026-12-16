package movies

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
)

const jellyfinRowLimit = "16"

// JellyfinItem is one card of a person's Continue watching or Next up row; the API fills the library fields.
type JellyfinItem struct {
	ID           string `json:"id"`
	MediaType    string `json:"mediaType"`
	Title        string `json:"title"`
	EpisodeTitle string `json:"episodeTitle,omitempty"`
	// Season and Episode are absent when Jellyfin has no numbering; season 0 holds specials.
	Season      *int    `json:"season,omitempty"`
	Episode     *int    `json:"episode,omitempty"`
	Year        int     `json:"year,omitempty"`
	Progress    float64 `json:"progress,omitempty"`
	MinutesLeft int     `json:"minutesLeft,omitempty"`
	// Image and URL use the public Jellyfin address and stay empty without one.
	Image     string `json:"image"`
	URL       string `json:"url"`
	LibraryID string `json:"libraryId,omitempty"`
	EpisodeID string `json:"episodeId,omitempty"`
	// Provider IDs belong to the movie or, for an episode, its series.
	IMDbID string `json:"-"`
	TMDBID string `json:"-"`
	TVDBID string `json:"-"`
}

type JellyfinRows struct {
	ContinueWatching []JellyfinItem `json:"continueWatching"`
	NextUp           []JellyfinItem `json:"nextUp"`
}

type jellyfinEntry struct {
	ID                    string            `json:"Id"`
	Name                  string            `json:"Name"`
	Type                  string            `json:"Type"`
	SeriesName            string            `json:"SeriesName"`
	SeriesID              string            `json:"SeriesId"`
	SeriesPrimaryImageTag string            `json:"SeriesPrimaryImageTag"`
	ParentIndexNumber     *int              `json:"ParentIndexNumber"`
	IndexNumber           *int              `json:"IndexNumber"`
	ProductionYear        int               `json:"ProductionYear"`
	RunTimeTicks          int64             `json:"RunTimeTicks"`
	ProviderIDs           map[string]string `json:"ProviderIds"`
	ImageTags             map[string]string `json:"ImageTags"`
	UserData              struct {
		PlayedPercentage      float64 `json:"PlayedPercentage"`
		PlaybackPositionTicks int64   `json:"PlaybackPositionTicks"`
	} `json:"UserData"`
}

// JellyfinRows reads a Jellyfin user's resume and next-up items with the server key; it returns no rows when Jellyfin is not connected or the user is empty.
// A failed request leaves the other rows intact and is reported in the error.
func (s *Store) JellyfinRows(ctx context.Context, user string) (JellyfinRows, error) {
	rows := JellyfinRows{ContinueWatching: []JellyfinItem{}, NextUp: []JellyfinItem{}}
	cfg, err := s.Config(ctx)
	if errors.Is(err, ErrNotFound) || (err == nil && (user == "" || cfg.JellyfinURL == "" || strings.TrimSpace(cfg.JellyfinAPIKey) == "")) {
		return rows, nil
	} else if err != nil {
		return rows, err
	}
	if err := jellyfin.CheckCredentialURL(cfg.JellyfinURL); err != nil {
		return rows, err
	}
	var problems []error
	fail := func(err error) {
		if errors.Is(err, jellyfin.ErrCleartext) {
			problems = append(problems, jellyfin.ErrCleartext)
			return
		}
		problems = append(problems, errors.New(sanitizeMessage(cfg, err.Error())))
	}
	query := url.Values{"userId": {user}, "Limit": {jellyfinRowLimit}, "Fields": {"ProviderIds"}, "EnableTotalRecordCount": {"false"}}
	var resume, next struct{ Items []jellyfinEntry }
	resumeQuery := url.Values{"MediaTypes": {"Video"}}
	for key, value := range query {
		resumeQuery[key] = value
	}
	// Episodes carry episode IDs, so each row reads its series' provider IDs in one request; without it they show unmatched.
	series := func(entries []jellyfinEntry) (map[string]map[string]string, error) {
		ids := map[string]map[string]string{}
		var wanted []string
		for _, entry := range entries {
			if _, seen := ids[entry.SeriesID]; entry.Type == "Episode" && entry.SeriesID != "" && !seen {
				ids[entry.SeriesID] = nil
				wanted = append(wanted, entry.SeriesID)
			}
		}
		if len(wanted) == 0 {
			return ids, nil
		}
		var found struct{ Items []jellyfinEntry }
		seriesQuery := url.Values{"Ids": {strings.Join(wanted, ",")}, "Fields": {"ProviderIds"}, "EnableImages": {"false"}, "EnableUserData": {"false"}}
		err := jellyfinRequest(ctx, cfg, http.MethodGet, "/Items", seriesQuery, &found)
		for _, item := range found.Items {
			ids[item.ID] = item.ProviderIDs
		}
		return ids, err
	}
	// Both rows load at once under the same deadline, so a slow row cannot use up the other's time.
	var resumeSeries, nextSeries map[string]map[string]string
	var resumeErrs, nextErrs [2]error
	var wg sync.WaitGroup
	wg.Go(func() {
		resumeErrs[0] = jellyfinRequest(ctx, cfg, http.MethodGet, "/UserItems/Resume", resumeQuery, &resume)
		if errors.Is(resumeErrs[0], errJellyfinNotFound) {
			// Jellyfin before 10.9 serves resume items only under the user's path.
			resumeQuery.Del("userId")
			resumeErrs[0] = jellyfinRequest(ctx, cfg, http.MethodGet, "/Users/"+url.PathEscape(user)+"/Items/Resume", resumeQuery, &resume)
		}
		resumeSeries, resumeErrs[1] = series(resume.Items)
	})
	wg.Go(func() {
		nextErrs[0] = jellyfinRequest(ctx, cfg, http.MethodGet, "/Shows/NextUp", query, &next)
		nextSeries, nextErrs[1] = series(next.Items)
	})
	wg.Wait()
	for _, err := range append(resumeErrs[:], nextErrs[:]...) {
		if err != nil {
			fail(err)
		}
	}
	base := JellyfinPublicBase(cfg)
	convert := func(entries []jellyfinEntry, seriesIDs map[string]map[string]string) []JellyfinItem {
		items := []JellyfinItem{}
		for _, entry := range entries {
			item := JellyfinItem{ID: entry.ID, Title: entry.Name, Year: entry.ProductionYear, URL: jellyfinPage(base, entry.ID)}
			ids := entry.ProviderIDs
			switch entry.Type {
			case "Movie":
				item.MediaType, item.Image = "movie", jellyfinImage(base, entry.ID, entry.ImageTags["Primary"])
			case "Episode":
				item.MediaType, item.Title, item.EpisodeTitle = "tv", cmp.Or(entry.SeriesName, entry.Name), entry.Name
				item.Season, item.Episode, ids = entry.ParentIndexNumber, entry.IndexNumber, seriesIDs[entry.SeriesID]
				item.Image = jellyfinImage(base, entry.SeriesID, entry.SeriesPrimaryImageTag)
			default:
				continue
			}
			item.IMDbID, item.TMDBID, item.TVDBID = providerID(ids, "Imdb"), providerID(ids, "Tmdb"), providerID(ids, "Tvdb")
			if position := entry.UserData.PlaybackPositionTicks; position > 0 && entry.RunTimeTicks > position {
				item.Progress = entry.UserData.PlayedPercentage
				item.MinutesLeft = int((entry.RunTimeTicks - position + 599_999_999) / 600_000_000)
			}
			items = append(items, item)
		}
		return items
	}
	rows.ContinueWatching, rows.NextUp = convert(resume.Items, resumeSeries), convert(next.Items, nextSeries)
	return rows, errors.Join(problems...)
}

func providerID(ids map[string]string, provider string) string {
	for name, id := range ids {
		if strings.EqualFold(name, provider) {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

// Browser-facing links use only the configured public address, without credentials or a query that could carry a key.
func JellyfinPublicBase(cfg Config) string {
	parsed, err := url.Parse(strings.TrimSpace(cfg.JellyfinPublicURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ""
	}
	parsed.User, parsed.RawQuery, parsed.Fragment = nil, "", ""
	return parsed.String()
}

func jellyfinPage(base, id string) string {
	if base == "" || id == "" {
		return ""
	}
	return joinURLPath(base, "/web/") + "#/details?id=" + url.QueryEscape(id)
}

// Jellyfin serves item images without a token, so the browser loads them from the public address.
func jellyfinImage(base, id, tag string) string {
	if base == "" || id == "" || tag == "" {
		return ""
	}
	return joinURLPath(base, "/Items/"+url.PathEscape(id)+"/Images/Primary") + "?fillWidth=384&quality=90&tag=" + url.QueryEscape(tag)
}
