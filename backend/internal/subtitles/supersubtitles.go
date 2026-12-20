package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeSuperSubtitles = "supersubtitles"
	superSubtitlesEndpoint     = "https://feliratok.eu"
)

// superSubtitlesInterval paces the public site per endpoint.
var superSubtitlesInterval = 2 * time.Second

var (
	numericID          = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	titledYear         = regexp.MustCompile(`^(.*?)\s*\(((?:19|20)\d{2})\)$`)
	superMovieListing  = regexp.MustCompile(`^(.+?)\s*\(((?:19|20)\d{2})\)\s*\(([^()]*)\)$`)
	superEpisodeName   = regexp.MustCompile(`^.*?(?:\s+-\s+(\d{1,3})x(\d{1,4})|\s+\(Season\s+(\d{1,3})\))?\s+\(([^()]*)\)$`)
	superAlternateName = regexp.MustCompile(`\s*\(([^()]*)\)`)
)

var superSubtitlesLanguages = map[string]string{"Magyar": "hu", "Angol": "en"}

// superSubtitles searches feliratok.eu: series by ID through the site's JSON endpoints and movies through its search page.
type superSubtitles struct {
	id   string
	name string
	api  *keyedAPI
}

func newSuperSubtitles(cfg Provider, client *http.Client) (*superSubtitles, error) {
	api, err := newKeyedAPI("SuperSubtitles", cfg, client, superSubtitlesEndpoint, "", "", superSubtitlesInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	return &superSubtitles{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *superSubtitles) ID() string   { return p.id }
func (p *superSubtitles) Name() string { return p.name }

type showCandidate struct {
	id   string
	name string
}

// uniqueShow returns the one listed show named exactly like the title, using the year only to tell same-named shows apart.
func uniqueShow(candidates []showCandidate, title string, year int) (showCandidate, bool) {
	var match showCandidate
	ambiguous, dated := false, false
	for _, candidate := range candidates {
		name, listed := strings.TrimSpace(candidate.name), 0
		if parts := titledYear.FindStringSubmatch(name); parts != nil {
			name, listed = parts[1], atoi(parts[2])
		}
		if !numericID.MatchString(candidate.id) || !sameName(name, title) || (year > 0 && listed > 0 && listed != year) {
			continue
		}
		exact := year > 0 && listed == year
		if match.id == "" || (exact && !dated) {
			match, dated, ambiguous = candidate, exact, false
		} else if exact == dated && candidate.id != match.id {
			ambiguous = true
		}
	}
	return match, match.id != "" && !ambiguous
}

func requestedSiteLanguages(wanted []string, supported map[string]string) []string {
	return slices.DeleteFunc(slices.Collect(maps.Values(supported)), func(have string) bool {
		return !slices.ContainsFunc(wanted, func(want string) bool { return languageMatches(have, want) })
	})
}

func atoi(text string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(text))
	return n
}

// splitReleases lists the comma-separated releases a listing names.
func splitReleases(text string) []string {
	releases := []string{}
	for _, release := range strings.Split(text, ",") {
		if release = strings.TrimSpace(release); release != "" && !strings.EqualFold(release, "release_na") {
			releases = append(releases, release)
		}
	}
	return releases
}

func (p *superSubtitles) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	languages := requestedSiteLanguages(query.Languages, superSubtitlesLanguages)
	title := strings.TrimSpace(query.Query)
	if len(languages) == 0 || title == "" {
		return []Result{}, nil
	}
	if query.Type == KindEpisode {
		if query.Season <= 0 || query.Episode <= 0 {
			return []Result{}, nil
		}
		return p.episodes(ctx, query, title, languages)
	}
	return p.movies(ctx, query, title, languages)
}

type superEpisodeRow struct {
	Language string     `json:"language"`
	Name     string     `json:"nev"`
	FileName string     `json:"fnev"`
	ID       flexString `json:"felirat"`
	Season   flexInt    `json:"evad"`
	Episode  flexInt    `json:"ep"`
	Pack     flexInt    `json:"evadpakk"`
}

// episodes finds the series ID, then lists the season's subtitles for the episode, falling back to the whole season for packs.
func (p *superSubtitles) episodes(ctx context.Context, query SearchQuery, title string, languages []string) ([]Result, error) {
	var shows []struct {
		Name string     `json:"name"`
		ID   flexString `json:"ID"`
	}
	if err := p.api.getJSON(ctx, "/index.php", url.Values{"action": {"autoname"}, "nyelv": {"0"}, "term": {title}}, &shows); err != nil {
		return nil, err
	}
	candidates := make([]showCandidate, 0, len(shows))
	for _, show := range shows {
		candidates = append(candidates, showCandidate{id: show.ID.String(), name: show.Name})
	}
	show, ok := uniqueShow(candidates, title, query.Year)
	if !ok {
		return []Result{}, nil
	}
	season := strconv.Itoa(query.Season)
	rows, err := p.episodeRows(ctx, url.Values{"action": {"xbmc"}, "sid": {show.id}, "ev": {season}, "rtol": {strconv.Itoa(query.Episode)}})
	if err == nil && len(rows) == 0 {
		// Some season packs are listed only for the whole season.
		rows, err = p.episodeRows(ctx, url.Values{"action": {"xbmc"}, "sid": {show.id}, "ev": {season}})
	}
	if err != nil {
		return nil, err
	}
	results := []Result{}
	releases := map[string][]string{}
	for _, row := range rows {
		id, language := row.ID.String(), superSubtitlesLanguages[strings.TrimSpace(row.Language)]
		pack := row.Pack != 0
		parts := superEpisodeName.FindStringSubmatch(strings.TrimSpace(row.Name))
		if !numericID.MatchString(id) || !slices.Contains(languages, language) || int(row.Season) != query.Season || (!pack && int(row.Episode) != query.Episode) || parts == nil {
			continue
		}
		// The listing name and the file name must not point at another episode or season.
		if (parts[1] != "" && (atoi(parts[1]) != query.Season || atoi(parts[2]) != query.Episode)) || (parts[3] != "" && atoi(parts[3]) != query.Season) {
			continue
		}
		file := strings.TrimSpace(row.FileName)
		if identity, ok := library.ParseEpisode(strings.TrimSuffix(file, path.Ext(file))); ok && (identity.Season != query.Season || (!identity.Pack && !slices.Contains(identity.Numbers, query.Episode))) {
			continue
		}
		if slices.ContainsFunc(results, func(r Result) bool { return r.FileID == id }) {
			releases[id] = append(releases[id], splitReleases(parts[4])...)
			continue
		}
		releases[id] = splitReleases(parts[4])
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       id,
			SubtitleID:   id,
			Language:     language,
			Release:      strings.TrimSpace(row.Name),
			FileName:     truncate(file, maxTextRunes),
			MatchedBy:    matchID,
		}
		// A season pack holds many episodes, so it stays manual.
		if pack {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	for i := range results {
		results[i].Release = truncate(cmp.Or(bestRelease(query.Video, releases[results[i].FileID]), results[i].Release), maxTextRunes)
	}
	return results, nil
}

// episodeRows reads the site's listing, an object keyed by row number or an array, in listed order.
func (p *superSubtitles) episodeRows(ctx context.Context, params url.Values) ([]superEpisodeRow, error) {
	data, _, err := p.api.get(ctx, "/index.php", params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	var list []superEpisodeRow
	if json.Unmarshal(data, &list) == nil {
		return list, nil
	}
	var keyed map[string]superEpisodeRow
	if err := json.Unmarshal(data, &keyed); err != nil {
		if bytes.Equal(bytes.TrimSpace(data), []byte("null")) || len(bytes.TrimSpace(data)) == 0 {
			return nil, nil
		}
		return nil, errors.New("SuperSubtitles returned an unreadable response")
	}
	keys := slices.SortedFunc(maps.Keys(keyed), func(a, b string) int { return cmp.Compare(atoi(a), atoi(b)) })
	for _, key := range keys {
		list = append(list, keyed[key])
	}
	return list, nil
}

// movies reads the first page of the movie search. Rows need the exact original title, and the year when the library has one.
func (p *superSubtitles) movies(ctx context.Context, query SearchQuery, title string, languages []string) ([]Result, error) {
	data, _, err := p.api.get(ctx, "/index.php", url.Values{"search": {title}, "soriSorszam": {""}, "nyelv": {""}, "tab": {"film"}}, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("SuperSubtitles returned an unreadable page")
	}
	results := []Result{}
	doc.Find(`tr[id="vilagit"]`).Each(func(_ int, row *goquery.Selection) {
		language := superSubtitlesLanguages[strings.TrimSpace(row.Find("td.lang small").First().Text())]
		listing := superMovieListing.FindStringSubmatch(strings.Join(strings.Fields(row.Find("div.eredeti").First().Text()), " "))
		if !slices.Contains(languages, language) || listing == nil {
			return
		}
		names := append([]string{listing[1], superAlternateName.ReplaceAllString(listing[1], "")}, superAlternateName.FindAllString(listing[1], -1)...)
		year := atoi(listing[2])
		if !slices.ContainsFunc(names, func(name string) bool { return sameName(strings.Trim(strings.TrimSpace(name), "()"), title) }) || (query.Year > 0 && year != query.Year) {
			return
		}
		link, err := url.Parse(row.Find(`a[href*="action=letolt"]`).Last().AttrOr("href", ""))
		if err != nil || link.Scheme != "" || link.Host != "" || strings.TrimPrefix(link.Path, "/") != "index.php" || link.Query().Get("action") != "letolt" {
			return
		}
		id, file := link.Query().Get("felirat"), strings.TrimSpace(link.Query().Get("fnev"))
		if !numericID.MatchString(id) || slices.ContainsFunc(results, func(r Result) bool { return r.FileID == id }) {
			return
		}
		if _, episode := library.ParseEpisode(strings.TrimSuffix(file, path.Ext(file))); episode {
			return
		}
		releases := splitReleases(listing[3])
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       id,
			SubtitleID:   id,
			Language:     language,
			// Subtitles for a dubbed version only cover the foreign-language lines.
			Forced:    strings.Contains(strings.ToLower(row.Find("div.magyar").Text()), "szinkronoshoz") || strings.Contains(strings.ToLower(file), "forced"),
			Release:   truncate(cmp.Or(bestRelease(query.Video, releases), listing[1]+" ("+listing[2]+")"), maxTextRunes),
			FileName:  truncate(file, maxTextRunes),
			MatchedBy: matchID,
		}
		if query.Year == 0 {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	})
	return results, nil
}

// Download fetches the subtitle or archive by numeric ID from the configured site.
func (p *superSubtitles) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !numericID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a SuperSubtitles subtitle ID is required", ErrInvalid)
	}
	data, header, err := p.api.get(ctx, "/index.php", url.Values{"action": {"letolt"}, "felirat": {fileID}}, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("SuperSubtitles returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// webPage reports a download answered with an HTML page or an empty body.
func webPage(data []byte, header http.Header) bool {
	head := bytes.ToLower(bytes.TrimSpace(data[:min(len(data), 512)]))
	kind, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	return len(head) == 0 || kind == "text/html" || bytes.HasPrefix(head, []byte("<!doctype html")) || bytes.HasPrefix(head, []byte("<html"))
}

// Test looks up a well-known series and checks the site answers with its JSON list.
func (p *superSubtitles) Test(ctx context.Context) (string, error) {
	var shows []json.RawMessage
	if err := p.api.getJSON(ctx, "/index.php", url.Values{"action": {"autoname"}, "nyelv": {"0"}, "term": {"Breaking Bad"}}, &shows); err != nil {
		return "", err
	}
	if len(shows) == 0 {
		return "", errors.New("SuperSubtitles returned no series; check the site URL")
	}
	return "Site reachable", nil
}
