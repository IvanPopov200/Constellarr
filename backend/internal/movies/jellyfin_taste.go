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

type JellyfinTasteItem struct {
	MediaType string
	Title     string
	Artist    string
	Year      int
	Genres    []string
	Favorite  bool
	IMDbID    string
	TMDBID    string
	TVDBID    string
}

// JellyfinTaste summarizes one Jellyfin user's watched video titles, favorites, and listened music.
type JellyfinTaste struct {
	Watched       []JellyfinTasteItem
	Music         []JellyfinTasteItem
	WatchedIMDb   map[string]bool
	WatchedTMDB   map[string]bool
	WatchedTitles map[string]bool
}

type jellyfinTasteEntry struct {
	Name           string            `json:"Name"`
	Type           string            `json:"Type"`
	SeriesName     string            `json:"SeriesName"`
	Album          string            `json:"Album"`
	AlbumArtist    string            `json:"AlbumArtist"`
	Artists        []string          `json:"Artists"`
	ProductionYear int               `json:"ProductionYear"`
	Genres         []string          `json:"Genres"`
	ProviderIDs    map[string]string `json:"ProviderIds"`
	UserData       struct {
		IsFavorite bool `json:"IsFavorite"`
		Played     bool `json:"Played"`
	} `json:"UserData"`
}

// JellyfinTaste reads a Jellyfin user's played items and favorites; it returns empty data when Jellyfin is unconfigured or the user is unlinked.
func (s *Store) JellyfinTaste(ctx context.Context, user string) (JellyfinTaste, error) {
	taste := JellyfinTaste{
		WatchedIMDb:   map[string]bool{},
		WatchedTMDB:   map[string]bool{},
		WatchedTitles: map[string]bool{},
	}
	cfg, err := s.Config(ctx)
	if errors.Is(err, ErrNotFound) || (err == nil && (user == "" || cfg.JellyfinURL == "" || strings.TrimSpace(cfg.JellyfinAPIKey) == "")) {
		return taste, nil
	} else if err != nil {
		return taste, err
	}
	if err := jellyfin.CheckCredentialURL(cfg.JellyfinURL); err != nil {
		return taste, err
	}

	userPath := "/Users/" + url.PathEscape(user) + "/Items"
	var playedVideo, favVideo, playedMusic struct{ Items []jellyfinTasteEntry }
	var errs [3]error
	var wg sync.WaitGroup
	wg.Go(func() {
		q := url.Values{
			"Recursive": {"true"}, "IncludeItemTypes": {"Movie,Series"}, "Filters": {"IsPlayed"},
			"SortBy": {"DatePlayed"}, "SortOrder": {"Descending"}, "Limit": {"60"},
			"Fields": {"Genres,ProviderIds"}, "EnableImages": {"false"}, "EnableTotalRecordCount": {"false"},
		}
		errs[0] = jellyfinRequest(ctx, cfg, http.MethodGet, userPath, q, &playedVideo)
	})
	wg.Go(func() {
		q := url.Values{
			"Recursive": {"true"}, "IncludeItemTypes": {"Movie,Series,MusicArtist,MusicAlbum"}, "Filters": {"IsFavorite"},
			"SortBy": {"SortName"}, "Limit": {"40"},
			"Fields": {"Genres,ProviderIds"}, "EnableImages": {"false"}, "EnableTotalRecordCount": {"false"},
		}
		errs[1] = jellyfinRequest(ctx, cfg, http.MethodGet, userPath, q, &favVideo)
	})
	wg.Go(func() {
		q := url.Values{
			"Recursive": {"true"}, "IncludeItemTypes": {"MusicAlbum,Audio"}, "Filters": {"IsPlayed"},
			"SortBy": {"DatePlayed"}, "SortOrder": {"Descending"}, "Limit": {"40"},
			"Fields": {"Genres"}, "EnableImages": {"false"}, "EnableTotalRecordCount": {"false"},
		}
		errs[2] = jellyfinRequest(ctx, cfg, http.MethodGet, userPath, q, &playedMusic)
	})
	wg.Wait()

	seenVideo := map[string]bool{}
	seenMusic := map[string]bool{}
	addVideo := func(entry jellyfinTasteEntry, forceFav, markWatched bool) {
		mediaType := ""
		switch entry.Type {
		case "Movie":
			mediaType = "movie"
		case "Series":
			mediaType = "tv"
		default:
			return
		}
		title := strings.TrimSpace(entry.Name)
		if title == "" {
			return
		}
		imdb := strings.ToLower(providerID(entry.ProviderIDs, "Imdb"))
		tmdb := providerID(entry.ProviderIDs, "Tmdb")
		tvdb := providerID(entry.ProviderIDs, "Tvdb")
		if markWatched || entry.UserData.Played {
			if imdb != "" {
				taste.WatchedIMDb[imdb] = true
			}
			if tmdb != "" {
				taste.WatchedTMDB[mediaType+":"+tmdb] = true
			}
			taste.WatchedTitles[mediaType+":"+strings.ToLower(title)] = true
		}
		key := mediaType + ":" + strings.ToLower(title)
		if seenVideo[key] {
			return
		}
		seenVideo[key] = true
		taste.Watched = append(taste.Watched, JellyfinTasteItem{
			MediaType: mediaType, Title: title, Year: entry.ProductionYear, Genres: entry.Genres,
			Favorite: forceFav || entry.UserData.IsFavorite, IMDbID: imdb, TMDBID: tmdb, TVDBID: tvdb,
		})
	}
	addMusic := func(entry jellyfinTasteEntry, forceFav bool) {
		var title, artist string
		switch entry.Type {
		case "MusicArtist":
			artist = strings.TrimSpace(entry.Name)
		case "MusicAlbum":
			title = strings.TrimSpace(entry.Name)
			artist = strings.TrimSpace(cmp.Or(entry.AlbumArtist, firstItem(entry.Artists)))
		case "Audio":
			title = strings.TrimSpace(entry.Album)
			artist = strings.TrimSpace(cmp.Or(entry.AlbumArtist, firstItem(entry.Artists)))
		default:
			return
		}
		if title == "" && artist == "" {
			return
		}
		key := strings.ToLower(artist) + "\x00" + strings.ToLower(title)
		if seenMusic[key] {
			return
		}
		seenMusic[key] = true
		taste.Music = append(taste.Music, JellyfinTasteItem{
			MediaType: "music", Title: title, Artist: artist, Year: entry.ProductionYear,
			Genres: entry.Genres, Favorite: forceFav || entry.UserData.IsFavorite,
		})
	}

	// Favorites lead so they stay ahead of older plays when prompts are bounded.
	for _, entry := range favVideo.Items {
		addVideo(entry, true, false)
		addMusic(entry, true)
	}
	for _, entry := range playedVideo.Items {
		addVideo(entry, false, true)
	}
	for _, entry := range playedMusic.Items {
		addMusic(entry, false)
	}

	var problems []error
	for _, err := range errs {
		if err != nil {
			problems = append(problems, errors.New(sanitizeMessage(cfg, err.Error())))
		}
	}
	return taste, errors.Join(problems...)
}

func firstItem(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return items[0]
}
