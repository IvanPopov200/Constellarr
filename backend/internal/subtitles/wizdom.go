package subtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeWizdom = "wizdom"
	wizdomEndpoint     = "https://wizdom.xyz"
)

// wizdomInterval paces the keyless API per endpoint.
var wizdomInterval = time.Second

type wizdom struct {
	id   string
	name string
	api  *keyedAPI
}

func newWizdom(cfg Provider, client *http.Client) (*wizdom, error) {
	api, err := newKeyedAPI("Wizdom", cfg, client, wizdomEndpoint, "", "", wizdomInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	// A title without subtitles answers HTTP 404 or 500.
	api.status = func(route string, response *http.Response) error {
		if strings.HasPrefix(route, "/api/releases/") && (response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusInternalServerError) {
			return nil
		}
		return statusOnlyError("Wizdom", response)
	}
	return &wizdom{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *wizdom) ID() string   { return p.id }
func (p *wizdom) Name() string { return p.name }

type wizdomRelease struct {
	ID         flexInt `json:"id"`
	Version    string  `json:"version"`
	Resolution string  `json:"resolution"`
	Format     string  `json:"format"`
	Codec      string  `json:"video_codec"`
	Group      string  `json:"release_group"`
}

// releases reads the subtitles listed for an IMDb ID; episodes descend by season and episode through objects or arrays indexed by number.
func (p *wizdom) releases(ctx context.Context, imdb string, keys ...int) ([]wizdomRelease, error) {
	var body struct {
		IMDb string          `json:"imdb"`
		Subs json.RawMessage `json:"subs"`
	}
	if err := p.api.getJSON(ctx, "/api/releases/"+imdb, nil, &body); err != nil || body.Subs == nil {
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(body.IMDb), imdb) {
		return nil, errors.New("Wizdom answered for another title")
	}
	raw := body.Subs
	for _, key := range keys {
		var byKey map[string]json.RawMessage
		var byIndex []json.RawMessage
		switch {
		case json.Unmarshal(raw, &byKey) == nil:
			raw = byKey[strconv.Itoa(key)]
		case json.Unmarshal(raw, &byIndex) == nil && key < len(byIndex):
			raw = byIndex[key]
		default:
			return nil, nil
		}
		if raw == nil {
			return nil, nil
		}
	}
	var releases []wizdomRelease
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &releases) != nil {
		return nil, nil
	}
	return releases, nil
}

// Search lists Hebrew subtitles by the movie's or series' IMDb ID. Episode results download unattended only when their release names the episode.
func (p *wizdom) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	hebrew := slices.ContainsFunc(query.Languages, func(language string) bool { return strings.EqualFold(strings.Split(language, "-")[0], "he") })
	imdb, keys := strings.ToLower(strings.TrimSpace(query.IMDbID)), []int(nil)
	if query.Type == KindEpisode {
		imdb, keys = strings.ToLower(strings.TrimSpace(query.ParentIMDbID)), []int{query.Season, query.Episode}
	}
	if !hebrew || !imdbTitleID.MatchString(imdb) || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	releases, err := p.releases(ctx, imdb, keys...)
	if err != nil {
		return nil, err
	}
	results := []Result{}
	for _, item := range releases {
		release := strings.TrimSpace(item.Version)
		if release == "" {
			release = strings.Join(strings.Fields(strings.Join([]string{item.Resolution, item.Format, item.Codec, item.Group}, " ")), ".")
		}
		if item.ID <= 0 || slices.ContainsFunc(results, func(r Result) bool { return r.FileID == item.ID.String() }) {
			continue
		}
		strong := true
		if query.Type == KindEpisode {
			identity, ok := library.ParseEpisode(release)
			if ok && (identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode))) {
				continue
			}
			strong = ok && !identity.Pack && len(identity.Numbers) == 1
		} else if conflictingYear(release, query.Query, query.Year) {
			continue
		}
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       item.ID.String(),
			SubtitleID:   item.ID.String(),
			Language:     "he",
			Release:      truncate(release, maxTextRunes),
			MatchedBy:    matchID,
		}
		if !strong {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	return results, nil
}

// Download fetches the ZIP by numeric ID from the configured site.
func (p *wizdom) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if id, err := strconv.ParseUint(fileID, 10, 63); err != nil || id == 0 {
		return Downloaded{}, fmt.Errorf("%w: a Wizdom subtitle ID is required", ErrInvalid)
	}
	downloaded, err := p.api.download(ctx, "/api/files/sub/"+fileID, nil)
	if err != nil {
		return Downloaded{}, err
	}
	// A removed subtitle comes back as an empty body, a page or JSON rather than a file.
	if trimmed := bytes.TrimSpace(downloaded.Data); archiveKind(downloaded.Data) == "" && (len(trimmed) == 0 || trimmed[0] == '<' || trimmed[0] == '{') {
		return Downloaded{}, errors.New("Wizdom returned no subtitle file; the subtitle may have been removed")
	}
	return downloaded, nil
}

// Test lists the subtitles of a well-known movie and checks the answer names it.
func (p *wizdom) Test(ctx context.Context) (string, error) {
	releases, err := p.releases(ctx, "tt0133093")
	if err != nil {
		return "", err
	}
	if releases == nil {
		return "", errors.New("Wizdom returned no subtitle list; check the site URL")
	}
	return "API reachable", nil
}
