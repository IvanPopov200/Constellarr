package subtitles

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	providerTypeSubX = "subx"
	subXEndpoint     = "https://subx-api.duckdns.org"
)

// subXInterval paces each key; the documented example allows 60 requests a minute.
var subXInterval = time.Second

var subXID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type subX struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubX(cfg Provider, client *http.Client) (*subX, error) {
	api, err := newKeyedAPI("SubX", cfg, client, subXEndpoint, "Authorization", "Bearer ", subXInterval)
	if err != nil {
		return nil, err
	}
	return &subX{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subX) ID() string   { return p.id }
func (p *subX) Name() string { return p.name }

type subXSearch struct {
	Items []struct {
		ID          string `json:"id"`
		VideoType   string `json:"video_type"`
		Title       string `json:"title"`
		Season      int    `json:"season"`
		Episode     int    `json:"episode"`
		IMDbID      string `json:"imdb_id"`
		Description string `json:"description"`
		Downloads   int    `json:"downloads"`
	} `json:"items"`
}

// Search asks for Spanish subtitles by IMDb ID, or by title and year; episodes list the whole season so season packs show up.
// SubX labels no language variant, so results are plain Spanish.
func (p *subX) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	spanish := slices.ContainsFunc(query.Languages, func(language string) bool {
		return strings.EqualFold(strings.Split(language, "-")[0], "es")
	})
	if !spanish || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	params := url.Values{"video_type": {"movie"}, "limit": {"200"}}
	imdb := query.IMDbID
	if query.Type == KindEpisode {
		imdb = query.ParentIMDbID
		params.Set("video_type", "episode")
		params.Set("season", strconv.Itoa(query.Season))
	}
	imdb, title := strings.ToLower(strings.TrimSpace(imdb)), strings.TrimSpace(query.Query)
	switch {
	case imdbTitleID.MatchString(imdb):
		params.Set("imdb_id", imdb)
	case title != "":
		params.Set("title", title)
		imdb = ""
		if query.Year >= 1900 && query.Year <= 2100 {
			params.Set("year", strconv.Itoa(query.Year))
		}
	default:
		return nil, fmt.Errorf("%w: a video title or IMDb ID is needed to search", ErrInvalid)
	}
	var body subXSearch
	if err := p.api.getJSON(ctx, "/api/subtitles/search", params, &body); err != nil {
		return nil, err
	}
	results := []Result{}
	for _, item := range body.Items {
		if !subXID.MatchString(item.ID) || item.VideoType != params.Get("video_type") {
			continue
		}
		if (imdb != "" && !strings.EqualFold(item.IMDbID, imdb)) || (imdb == "" && !sameName(item.Title, title)) {
			continue
		}
		// A season pack has no episode number; it is checked against the archive at download.
		exact := query.Type != KindEpisode || item.Episode == query.Episode
		if query.Type == KindEpisode && (item.Season != query.Season || (item.Episode != 0 && !exact)) {
			continue
		}
		release, named, ok := describedRelease(query, item.Description)
		if !ok {
			continue
		}
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       strings.ToLower(item.ID),
			SubtitleID:   strings.ToLower(item.ID),
			Language:     "es",
			Downloads:    item.Downloads,
			Release:      release,
			MatchedBy:    matchTitle,
			verifiedOnly: imdb == "" || !exact || !named,
		}
		if !result.verifiedOnly {
			result.MatchedBy = matchID
		}
		results = append(results, result)
	}
	return results, nil
}

func (p *subX) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !subXID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a SubX subtitle ID is required", ErrInvalid)
	}
	return p.api.download(ctx, "/api/subtitles/"+fileID+"/download", nil)
}

// Test runs one single-result search: SubX has no key check, and its health route accepts any caller.
func (p *subX) Test(ctx context.Context) (string, error) {
	var body subXSearch
	if err := p.api.getJSON(ctx, "/api/subtitles/search", url.Values{"imdb_id": {"tt0773262"}, "limit": {"1"}}, &body); err != nil {
		return "", err
	}
	if body.Items == nil {
		return "", fmt.Errorf("SubX returned no search result list; check the API endpoint")
	}
	return "API key accepted", nil
}
