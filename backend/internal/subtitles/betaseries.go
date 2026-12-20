package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeBetaSeries = "betaseries"
	betaSeriesEndpoint     = "https://api.betaseries.com"
	// BetaSeries error codes: 1001 is a missing or wrong API key, 4001 a series or episode it does not know.
	betaSeriesBadKey   = 1001
	betaSeriesNotFound = 4001
)

// betaSeriesInterval paces each key; BetaSeries documents no request limit.
var betaSeriesInterval = time.Second

// betaSeriesFileID is the episode ID and the subtitle ID, so a download can look the subtitle up again.
var betaSeriesFileID = regexp.MustCompile(`^([1-9][0-9]{0,11})-([1-9][0-9]{0,11})$`)

// betaSeriesLanguages maps BetaSeries' original-version and French labels; "VOVF" files carry both and are skipped.
var betaSeriesLanguages = map[string]string{"vo": "en", "vf": "fr"}

// betaSeriesStatus reads the documented HTTP 400 error list; an unknown series or episode is an empty search, not a failure.
func betaSeriesStatus(route string, response *http.Response) error {
	if response.StatusCode != http.StatusBadRequest {
		return statusOnlyError("BetaSeries", response)
	}
	var body struct {
		Errors []struct {
			Code flexInt `json:"code"`
		} `json:"errors"`
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 32<<10))
	if json.Unmarshal(raw, &body) != nil || len(body.Errors) == 0 {
		return errors.New("BetaSeries request failed with HTTP 400")
	}
	switch first := body.Errors[0]; first.Code {
	case betaSeriesBadKey:
		return fmt.Errorf("%w: BetaSeries rejected the API key", ErrNotConfigured)
	case betaSeriesNotFound:
		return nil
	default:
		return fmt.Errorf("BetaSeries error %d", first.Code)
	}
}

type betaSeries struct {
	id   string
	name string
	api  *keyedAPI
}

func newBetaSeries(cfg Provider, client *http.Client) (*betaSeries, error) {
	api, err := newKeyedAPI("BetaSeries", cfg, client, betaSeriesEndpoint, "X-BetaSeries-Key", "", betaSeriesInterval)
	if err != nil {
		return nil, err
	}
	api.status = betaSeriesStatus
	return &betaSeries{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *betaSeries) ID() string   { return p.id }
func (p *betaSeries) Name() string { return p.name }

type betaSeriesSubtitle struct {
	ID       flexInt `json:"id"`
	Language string  `json:"language"`
	Source   string  `json:"source"`
	File     string  `json:"file"`
	URL      string  `json:"url"`
}

type betaSeriesShow struct {
	Show struct {
		ID     flexInt `json:"id"`
		IMDbID string  `json:"imdb_id"`
	} `json:"show"`
}

// Search resolves the series by IMDb ID, then reads the one episode with its subtitles.
func (p *betaSeries) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	imdb := strings.ToLower(strings.TrimSpace(query.ParentIMDbID))
	wanted := slices.ContainsFunc(query.Languages, func(language string) bool {
		return slices.Contains([]string{"en", "fr"}, strings.ToLower(strings.Split(language, "-")[0]))
	})
	if query.Type != KindEpisode || query.Season <= 0 || query.Episode <= 0 || !imdbTitleID.MatchString(imdb) || !wanted {
		return []Result{}, nil
	}
	var show betaSeriesShow
	if err := p.api.getJSON(ctx, "/shows/display", url.Values{"imdb_id": {imdb}, "v": {"3.0"}}, &show); err != nil {
		return nil, err
	}
	if show.Show.ID <= 0 || !strings.EqualFold(show.Show.IMDbID, imdb) {
		return []Result{}, nil
	}
	params := url.Values{"id": {show.Show.ID.String()}, "season": {strconv.Itoa(query.Season)}, "episode": {strconv.Itoa(query.Episode)}, "subtitles": {"1"}, "v": {"3.0"}}
	var body struct {
		Episodes []struct {
			ID        flexInt              `json:"id"`
			Season    flexInt              `json:"season"`
			Episode   flexInt              `json:"episode"`
			Subtitles []betaSeriesSubtitle `json:"subtitles"`
		} `json:"episodes"`
	}
	if err := p.api.getJSON(ctx, "/shows/episodes", params, &body); err != nil {
		return nil, err
	}
	results := []Result{}
	for _, episode := range body.Episodes {
		if episode.ID <= 0 || int(episode.Season) != query.Season || int(episode.Episode) != query.Episode {
			continue
		}
		for _, item := range episode.Subtitles {
			language, ok := betaSeriesLanguages[strings.ToLower(item.Language)]
			if !ok || item.ID <= 0 || strings.EqualFold(item.Source, "seriessub") || !slices.ContainsFunc(query.Languages, func(want string) bool { return strings.EqualFold(strings.Split(want, "-")[0], language) }) {
				continue
			}
			name := strings.TrimSpace(item.File)
			stem, track := subtitleParts(query.VideoName+".mkv", name)
			identity, parsed := library.ParseEpisode(stem)
			if parsed && (identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode))) {
				continue
			}
			// The series is proven by IMDb ID and the episode by the API; a file named for this one episode can also be matched to the release.
			exact := parsed && !identity.Pack && len(identity.Numbers) == 1
			result := Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       episode.ID.String() + "-" + item.ID.String(),
				SubtitleID:   item.ID.String(),
				Language:     language,
				Release:      truncate(stem, maxTextRunes),
				HI:           track.HI || track.Language == "sdh",
				Forced:       track.Forced,
				FileName:     truncate(name, maxTextRunes),
				MatchedBy:    matchTitle,
				verifiedOnly: !exact,
			}
			if format, ok := sidecarFormats[strings.ToLower(path.Ext(name))]; ok {
				result.Format = string(format)
			}
			if exact {
				result.MatchedBy = matchID
			}
			results = append(results, result)
		}
	}
	return results, nil
}

// Download lists the episode's subtitles again for a fresh link, then fetches it from BetaSeries' own site without the API key.
func (p *betaSeries) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := betaSeriesFileID.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a BetaSeries episode and subtitle ID are required", ErrInvalid)
	}
	var body struct {
		Subtitles []betaSeriesSubtitle `json:"subtitles"`
	}
	if err := p.api.getJSON(ctx, "/subtitles/episode", url.Values{"id": {parts[1]}, "v": {"3.0"}}, &body); err != nil {
		return Downloaded{}, err
	}
	for _, item := range body.Subtitles {
		if item.ID.String() != parts[2] || strings.EqualFold(item.Source, "seriessub") || item.URL == "" {
			continue
		}
		downloaded, _, err := p.api.fetchLink(ctx, item.URL)
		if err == nil && strings.TrimSpace(item.File) != "" {
			downloaded.FileName = truncate(strings.TrimSpace(item.File), maxTextRunes)
		}
		return downloaded, err
	}
	return Downloaded{}, fmt.Errorf("%w: BetaSeries no longer lists this subtitle", ErrNotFound)
}

// Test looks up a well-known series; BetaSeries answers error 1001 to a missing or wrong key.
func (p *betaSeries) Test(ctx context.Context) (string, error) {
	var show betaSeriesShow
	if err := p.api.getJSON(ctx, "/shows/display", url.Values{"imdb_id": {"tt0903747"}, "v": {"3.0"}}, &show); err != nil {
		return "", err
	}
	if show.Show.ID <= 0 || !strings.EqualFold(show.Show.IMDbID, "tt0903747") {
		return "", errors.New("BetaSeries did not return the test series; check the API endpoint")
	}
	return "API key accepted", nil
}
