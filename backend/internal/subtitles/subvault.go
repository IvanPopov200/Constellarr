package subtitles

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	providerTypeSubvault = "subvault"
	subvaultEndpoint     = "https://api.subvault.tv"
	// maxSubvaultCandidates bounds the show details one search reads to tell same-named shows apart by year.
	maxSubvaultCandidates = 3
	subvaultShowTTL       = 6 * time.Hour
	maxSubvaultShows      = 1000
)

// subvaultInterval paces every Subvault provider together; the public API documents no limit and answers 429 when pressed.
var subvaultInterval = time.Second

// subvaultFileID accepts a Base62 subtitle ID, a season-pack entry, or one episode of a pack; a whole pack is never fetched.
var subvaultFileID = regexp.MustCompile(`^(?:[0-9A-Za-z]{1,22}|sp_[0-9A-Za-z]{1,22}_(?:entry_[0-9A-Za-z]{1,22}|ep_[0-9]{1,4}))$`)

var subvaultShowID = regexp.MustCompile(`^[0-9A-Za-z]{1,22}$`)

// showQualifier splits names such as "Doctor Who (2005)" or "The Office (US)".
var showQualifier = regexp.MustCompile(`^(.*\S)\s*\(([^()]+)\)$`)

func subvaultStatus(route string, response *http.Response) error {
	status := response.StatusCode
	switch {
	case response.Header.Get("Cf-Mitigated") == "challenge":
		return fmt.Errorf("Subvault answered with a browser challenge (HTTP %d); Constellarr does not bypass it", status)
	case status == http.StatusNotFound && strings.HasPrefix(route, "/subtitles/download/"):
		return errors.New("Subvault no longer has this subtitle (HTTP 404)")
	case status == http.StatusNotFound && (strings.HasPrefix(route, "/shows/search/") || strings.HasPrefix(route, "/media/")):
		return nil
	case (status == http.StatusNotFound || status == http.StatusLocked) && strings.HasPrefix(route, "/subtitles/get/"):
		return nil
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("Subvault refused the request with HTTP %d", status)
	}
	return providerStatusError("Subvault", response)
}

type subvault struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubvault(cfg Provider, client *http.Client) (*subvault, error) {
	api, err := newKeyedAPI("Subvault", cfg, client, subvaultEndpoint, "", "", subvaultInterval)
	if err != nil {
		return nil, err
	}
	api.status = subvaultStatus
	return &subvault{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subvault) ID() string   { return p.id }
func (p *subvault) Name() string { return p.name }

type subvaultSubtitles struct {
	MatchingSubtitles []struct {
		SubtitleID      string `json:"subtitleId"`
		Version         string `json:"version"`
		Release         string `json:"release"`
		Completed       bool   `json:"completed"`
		HearingImpaired bool   `json:"hearingImpaired"`
		DownloadCount   int    `json:"downloadCount"`
	} `json:"matchingSubtitles"`
	Episode struct {
		Season int `json:"season"`
		Number int `json:"number"`
	} `json:"episode"`
}

// Search finds the series by title, then lists the episode's subtitles once per language.
// Subvault has no IMDb lookup, so only a show whose title and series year agree is treated as an ID match.
func (p *subvault) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	languages := []string{}
	for _, language := range query.Languages {
		if tag, ok := NormalizeLanguage(language); ok && !slices.Contains(languages, tag) {
			languages = append(languages, tag)
		}
	}
	if query.Type != KindEpisode || query.Episode <= 0 || query.Season < 0 || len(languages) == 0 {
		return []Result{}, nil
	}
	if utf8.RuneCountInString(strings.TrimSpace(query.Query)) < 3 {
		return []Result{}, nil
	}
	show, err := p.show(ctx, query)
	if err != nil || show.id == "" {
		return []Result{}, err
	}
	results := []Result{}
	for _, language := range languages {
		var body subvaultSubtitles
		route := fmt.Sprintf("/subtitles/get/%s/%d/%d/%s", show.id, query.Season, query.Episode, url.PathEscape(language))
		if err := p.api.getJSON(ctx, route, nil, &body); err != nil {
			return results, fmt.Errorf("search for %s: %w", language, err)
		}
		if body.Episode.Season != query.Season || body.Episode.Number != query.Episode {
			continue
		}
		for _, item := range body.MatchingSubtitles {
			packEpisode := strings.Contains(item.SubtitleID, "_ep_")
			if !item.Completed || !subvaultFileID.MatchString(item.SubtitleID) || (packEpisode && !strings.HasSuffix(item.SubtitleID, "_ep_"+strconv.Itoa(query.Episode))) {
				continue
			}
			result := Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       item.SubtitleID,
				SubtitleID:   item.SubtitleID,
				Language:     language,
				HI:           item.HearingImpaired,
				Downloads:    item.DownloadCount,
				Release:      truncate(strings.TrimSpace(cmp.Or(item.Release, item.Version)), maxTextRunes),
				MatchedBy:    matchTitle,
				verifiedOnly: true,
			}
			if !strings.HasPrefix(item.SubtitleID, "sp_") {
				result.Format = string(FormatSRT)
			}
			// An uncatalogued season pack only may contain the episode.
			if show.strong && !packEpisode {
				result.MatchedBy, result.verifiedOnly = matchID, false
			}
			results = append(results, result)
		}
	}
	return results, nil
}

type subvaultShow struct {
	id     string
	strong bool
	at     time.Time
}

// subvaultShows remembers resolved series so each episode search spends requests only on subtitles.
var subvaultShows = struct {
	sync.Mutex
	items map[string]subvaultShow
}{items: map[string]subvaultShow{}}

// show picks the one Subvault series named like the video's series, ignoring a qualifier, that lists the season.
// A year that agrees, from a "(2005)" qualifier or the show's details, makes it strong; a lone unqualified name with no known year is weak; anything else finds none.
func (p *subvault) show(ctx context.Context, query SearchQuery) (subvaultShow, error) {
	key := strings.Join([]string{p.api.endpoint, strings.ToLower(strings.TrimSpace(query.Query)), strconv.Itoa(query.Year), strconv.Itoa(query.Season)}, "\x00")
	subvaultShows.Lock()
	cached, ok := subvaultShows.items[key]
	subvaultShows.Unlock()
	if ok && time.Since(cached.at) < subvaultShowTTL {
		return cached, nil
	}
	var body struct {
		Shows []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Seasons []int  `json:"seasons"`
		} `json:"shows"`
	}
	if err := p.api.getJSON(ctx, "/shows/search/"+url.PathEscape(strings.TrimSpace(query.Query)), nil, &body); err != nil {
		return subvaultShow{}, err
	}
	type candidate struct {
		id        string
		qualified bool
		year      int
	}
	candidates := []candidate{}
	for _, show := range body.Shows {
		name, qualifier := show.Name, ""
		if parts := showQualifier.FindStringSubmatch(show.Name); parts != nil {
			name, qualifier = parts[1], parts[2]
		}
		if subvaultShowID.MatchString(show.ID) && (sameName(name, query.Query) || sameName(show.Name, query.Query)) && slices.Contains(show.Seasons, query.Season) {
			year, _ := strconv.Atoi(qualifier)
			candidates = append(candidates, candidate{id: show.ID, qualified: qualifier != "", year: year})
		}
	}
	found := subvaultShow{at: time.Now()}
	lookups := 0
	for _, c := range candidates {
		if c.year == 0 {
			lookups++
		}
	}
	if query.Year > 0 && lookups <= maxSubvaultCandidates {
		matching := []string{}
		for i := range candidates {
			if candidates[i].year == 0 {
				year, err := p.releaseYear(ctx, candidates[i].id)
				if err != nil {
					return subvaultShow{}, err
				}
				candidates[i].year = year
			}
			if candidates[i].year == query.Year {
				matching = append(matching, candidates[i].id)
			}
		}
		if len(matching) == 1 {
			found.id, found.strong = matching[0], true
		}
	}
	if found.id == "" && len(candidates) == 1 && !candidates[0].qualified && candidates[0].year == 0 {
		found.id = candidates[0].id
	}
	subvaultShows.Lock()
	if len(subvaultShows.items) >= maxSubvaultShows {
		clear(subvaultShows.items)
	}
	subvaultShows.items[key] = found
	subvaultShows.Unlock()
	return found, nil
}

// releaseYear reads the first-air year Subvault lists for a show, or 0 when it has none.
func (p *subvault) releaseYear(ctx context.Context, id string) (int, error) {
	var body struct {
		Details *struct {
			ReleaseYear int `json:"releaseYear"`
		} `json:"details"`
	}
	if err := p.api.getJSON(ctx, "/media/"+id+"/details", nil, &body); err != nil || body.Details == nil {
		return 0, err
	}
	return body.Details.ReleaseYear, nil
}

func (p *subvault) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !subvaultFileID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a Subvault subtitle ID is required", ErrInvalid)
	}
	return p.api.download(ctx, "/subtitles/download/"+fileID, nil)
}

// Test reads the API version, which needs no account and searches nothing.
func (p *subvault) Test(ctx context.Context) (string, error) {
	var body struct {
		Version string `json:"applicationVersion"`
	}
	if err := p.api.getJSON(ctx, "/application/info", nil, &body); err != nil {
		return "", err
	}
	if body.Version == "" {
		return "", errors.New("Subvault answered without its version; the API may have changed")
	}
	return "Subvault API " + truncate(body.Version, 20) + " reachable; no account needed", nil
}
