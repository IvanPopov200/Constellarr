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

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeSubsRo = "subsro"
	subsRoEndpoint     = "https://api.subs.ro/v1.0"
)

// subsRoInterval paces each key; Subs.ro documents a daily quota per key but no per-second limit.
var subsRoInterval = time.Second

// subsRoLanguages maps the search language values Subs.ro documents to BCP-47; "alt" (any other language) is left out.
var subsRoLanguages = map[string]string{
	"ro": "ro", "en": "en", "ita": "it", "fra": "fr", "ger": "de", "ung": "hu", "gre": "el", "por": "pt", "spa": "es",
}

var imdbTitleID = regexp.MustCompile(`^tt\d{7,10}$`)

// subsRoSeason reads the season from series titles such as "Pluribus - Sezonul 1".
var subsRoSeason = regexp.MustCompile(`(?i)\b(?:sezon(?:ul)?|season)\s*(\d{1,3})\b`)

type subsRo struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubsRo(cfg Provider, client *http.Client) (*subsRo, error) {
	api, err := newKeyedAPI("Subs.ro", cfg, client, subsRoEndpoint, "X-Subs-Api-Key", "", subsRoInterval)
	if err != nil {
		return nil, err
	}
	api.dailyQuota = true
	return &subsRo{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subsRo) ID() string   { return p.id }
func (p *subsRo) Name() string { return p.name }

type subsRoSearch struct {
	Status int `json:"status"`
	Items  []struct {
		ID          flexInt `json:"id"`
		Title       string  `json:"title"`
		Description string  `json:"description"`
		IMDbID      string  `json:"imdbid"`
		Language    string  `json:"language"`
		Type        string  `json:"type"`
	} `json:"items"`
}

// Search lists the title's subtitles by IMDb ID once per offered language.
// Series entries carry no episode fields, so an episode is proven only by a release name in the notes; season packs stay manual.
func (p *subsRo) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	imdb, kind := query.IMDbID, "movie"
	if query.Type == KindEpisode {
		imdb, kind = query.ParentIMDbID, "series"
	}
	imdb = strings.ToLower(strings.TrimSpace(imdb))
	codes := []string{}
	for _, language := range query.Languages {
		base := strings.ToLower(strings.Split(language, "-")[0])
		for code, tag := range subsRoLanguages {
			if tag == base && !slices.Contains(codes, code) {
				codes = append(codes, code)
			}
		}
	}
	if !imdbTitleID.MatchString(imdb) || len(codes) == 0 || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	results := []Result{}
	for _, code := range codes {
		var body subsRoSearch
		if err := p.api.getJSON(ctx, "/search/imdbid/"+imdb, url.Values{"language": {code}}, &body); err != nil {
			return results, fmt.Errorf("search for %s: %w", subsRoLanguages[code], err)
		}
		if body.Status != http.StatusOK {
			return results, fmt.Errorf("Subs.ro search returned status %d", body.Status)
		}
		for _, item := range body.Items {
			if item.ID <= 0 || !strings.EqualFold(item.IMDbID, imdb) || item.Type != kind || !strings.EqualFold(item.Language, code) {
				continue
			}
			release, named, ok := describedRelease(query, item.Description)
			if !ok {
				continue
			}
			result := Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       item.ID.String(),
				SubtitleID:   item.ID.String(),
				Language:     subsRoLanguages[code],
				Release:      release,
				MatchedBy:    matchTitle,
			}
			if query.Type == KindEpisode {
				identity, parsed := library.ParseEpisode(release)
				season, _ := strconv.Atoi(firstGroup(subsRoSeason, item.Title))
				if (!parsed && season == 0) || (season > 0 && season != query.Season) {
					continue
				}
				if parsed && (identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode))) {
					continue
				}
				named = named && parsed && len(identity.Numbers) == 1
			}
			result.verifiedOnly = !named
			if named {
				result.MatchedBy = matchID
			}
			results = append(results, result)
		}
	}
	return results, nil
}

// describedRelease reads a release name from uploader notes; only a dotted release name counts as evidence,
// otherwise the notes are shown as they are. For an episode it drops notes whose releases all name other episodes.
func describedRelease(query SearchQuery, notes string) (release string, named, ok bool) {
	releases := releaseToken.FindAllString(notes, -1)
	if len(releases) == 0 {
		return truncate(strings.Join(strings.Fields(notes), " "), maxTextRunes), false, true
	}
	release, ok = episodeRelease(query, releases)
	return truncate(release, maxTextRunes), true, ok
}

func firstGroup(pattern *regexp.Regexp, text string) string {
	if match := pattern.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

// Download fetches the archive by numeric ID from the configured API; result links are never followed.
func (p *subsRo) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if id, err := strconv.ParseUint(fileID, 10, 63); err != nil || id == 0 {
		return Downloaded{}, fmt.Errorf("%w: a Subs.ro subtitle ID is required", ErrInvalid)
	}
	return p.api.download(ctx, "/subtitle/"+fileID+"/download", nil)
}

// Test reads the key's quota, which Subs.ro reports as anonymous when it does not recognize the key.
func (p *subsRo) Test(ctx context.Context) (string, error) {
	var body struct {
		Quota struct {
			Total     int    `json:"total"`
			Remaining int    `json:"remaining"`
			Type      string `json:"type"`
		} `json:"quota"`
	}
	if err := p.api.getJSON(ctx, "/quota", nil, &body); err != nil {
		return "", err
	}
	if body.Quota.Type != "api_key" {
		return "", fmt.Errorf("%w: Subs.ro did not recognize the API key", ErrNotConfigured)
	}
	return fmt.Sprintf("API key accepted, %d of %d requests left today", body.Quota.Remaining, body.Quota.Total), nil
}
