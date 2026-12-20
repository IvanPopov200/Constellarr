package subtitles

import (
	"bytes"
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

	"github.com/PuerkitoBio/goquery"
)

const (
	providerTypeTVSubtitles = "tvsubtitles"
	// The site answers on plain HTTP; its HTTPS address times out.
	tvSubtitlesEndpoint   = "http://www.tvsubtitles.net"
	tvSubtitlesCatalogTTL = 12 * time.Hour
	tvSubtitlesPageLimit  = 64 << 10
)

var (
	// tvSubtitlesInterval paces the public site per endpoint.
	tvSubtitlesInterval = 2 * time.Second
	// tvSubtitlesDelay is the wait the site's download page asks for before the file link.
	tvSubtitlesDelay = time.Second
)

var (
	tvSubtitlesShowLink    = regexp.MustCompile(`^/?tvshow-([1-9][0-9]{0,9})-([0-9]{1,3})\.html$`)
	tvSubtitlesEpisodeLink = regexp.MustCompile(`^/?episode-([1-9][0-9]{0,9})\.html$`)
	tvSubtitlesFileLink    = regexp.MustCompile(`^/?subtitle-([1-9][0-9]{0,18})\.html$`)
	tvSubtitlesFlag        = regexp.MustCompile(`(?:^|/)images/flags/([a-z]{2})\.gif$`)
	tvSubtitlesYears       = regexp.MustCompile(`^((?:19|20)\d{2})(?:-\d{4})?$`)
	tvSubtitlesCountry     = regexp.MustCompile(`^(.+?)\s*\((?:US|UK|AU)\)$`)
	tvSubtitlesNumbers     = regexp.MustCompile(`^(\d{1,3})x(\d{1,4})$`)
	tvSubtitlesHeading     = regexp.MustCompile(`^(.+?)\s+(\d{1,3})x(\d{1,4})(?:\s+\(([^()]*)\))?$`)
	tvSubtitlesPart        = regexp.MustCompile(`\bvar\s+(s[1-9])\s*=\s*'([^'\\<>\r\n]{0,200})'\s*;`)
	tvSubtitlesLocation    = regexp.MustCompile(`document\.location\s*=\s*(s[1-9](?:\s*\+\s*s[1-9]){0,8})\s*;`)
	tvSubtitlesArchive     = regexp.MustCompile(`(?i)^/?files/([^/\\?#%\x00-\x1f\x7f]{1,200}\.zip)$`)
)

// tvSubtitlesLanguages maps the site's flag codes, some of them country codes, to language tags.
var tvSubtitlesLanguages = map[string]string{
	"en": "en", "es": "es", "fr": "fr", "de": "de", "br": "pt-BR", "pt": "pt", "ru": "ru", "ua": "uk", "it": "it",
	"gr": "el", "ar": "ar", "hu": "hu", "pl": "pl", "tr": "tr", "nl": "nl", "sv": "sv", "da": "da", "fi": "fi",
	"ko": "ko", "cn": "zh", "jp": "ja", "bg": "bg", "cz": "cs", "ro": "ro",
}

type tvSubtitlesShow struct {
	id   string
	name string
	year int
}

// tvSubtitlesCatalogs keeps each site's show list, a large page, so episode searches only read the season and episode pages.
var tvSubtitlesCatalogs = struct {
	sync.Mutex
	items map[string]tvSubtitlesCatalog
}{items: map[string]tvSubtitlesCatalog{}}

type tvSubtitlesCatalog struct {
	shows []tvSubtitlesShow
	at    time.Time
}

// tvSubtitles reads the public pages of TVsubtitles.net: the show list, a season's episodes and an episode's subtitles.
type tvSubtitles struct {
	id   string
	name string
	api  *keyedAPI
}

func newTVSubtitles(cfg Provider, client *http.Client) (*tvSubtitles, error) {
	api, err := newKeyedAPI("TVsubtitles", cfg, client, tvSubtitlesEndpoint, "", "", tvSubtitlesInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	return &tvSubtitles{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *tvSubtitles) ID() string   { return p.id }
func (p *tvSubtitles) Name() string { return p.name }

// Search finds the one show named like the series, then its episode in the season list, and lists the episode's subtitles.
// The show and episode are verified on the pages, so release agreement can make a result automatic.
func (p *tvSubtitles) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := strings.TrimSpace(query.Query)
	languages := requestedSiteLanguages(query.Languages, tvSubtitlesLanguages)
	if query.Type != KindEpisode || title == "" || query.Season <= 0 || query.Episode <= 0 || len(languages) == 0 {
		return []Result{}, nil
	}
	shows, err := p.catalog(ctx, false)
	if err != nil {
		return nil, err
	}
	candidates := make([]showCandidate, 0, len(shows))
	for _, show := range shows {
		name := show.name
		// An unqualified title can refer to either the original or a regional remake.
		if parts := tvSubtitlesCountry.FindStringSubmatch(name); parts != nil && sameName(parts[1], title) {
			if query.Year == 0 || show.year == 0 {
				return []Result{}, nil
			}
			name = parts[1]
		}
		if !titledYear.MatchString(name) && show.year > 0 {
			name += " (" + strconv.Itoa(show.year) + ")"
		}
		candidates = append(candidates, showCandidate{id: show.id, name: name})
	}
	match, ok := uniqueShow(candidates, title, query.Year)
	if !ok {
		return []Result{}, nil
	}
	show := shows[slices.IndexFunc(shows, func(s tvSubtitlesShow) bool { return s.id == match.id })]
	doc, err := p.page(ctx, "/tvshow-"+show.id+"-"+strconv.Itoa(query.Season)+".html")
	if err != nil {
		return nil, err
	}
	episodes := []string{}
	doc.Find("tr").Each(func(_ int, row *goquery.Selection) {
		numbers := tvSubtitlesNumbers.FindStringSubmatch(strings.TrimSpace(row.Children().First().Text()))
		link := tvSubtitlesEpisodeLink.FindStringSubmatch(row.Find("a").First().AttrOr("href", ""))
		if numbers != nil && link != nil && atoi(numbers[1]) == query.Season && atoi(numbers[2]) == query.Episode && !slices.Contains(episodes, link[1]) {
			episodes = append(episodes, link[1])
		}
	})
	if len(episodes) != 1 {
		return []Result{}, nil
	}
	if doc, err = p.page(ctx, "/episode-"+episodes[0]+".html"); err != nil {
		return nil, err
	}
	// The episode page must link back to this show's season and name the show and episode in its heading.
	backLink := doc.Find("a").FilterFunction(func(_ int, link *goquery.Selection) bool {
		parts := tvSubtitlesShowLink.FindStringSubmatch(link.AttrOr("href", ""))
		return parts != nil && parts[1] == show.id && atoi(parts[2]) == query.Season
	})
	if backLink.Length() == 0 || !p.sameEpisode(doc.Find("h2").FilterFunction(func(_ int, h *goquery.Selection) bool {
		return tvSubtitlesHeading.MatchString(strings.TrimSpace(h.Text()))
	}).First().Text(), show.name, query) {
		return []Result{}, nil
	}
	results := []Result{}
	doc.Find("a").Each(func(_ int, link *goquery.Selection) {
		id := tvSubtitlesFileLink.FindStringSubmatch(link.AttrOr("href", ""))
		item := link.Find("div.subtitlen").First()
		if id == nil || item.Length() == 0 || slices.ContainsFunc(results, func(r Result) bool { return r.FileID == id[1] }) {
			return
		}
		heading := item.Find("h5").First()
		flag := tvSubtitlesFlag.FindStringSubmatch(heading.Find("img").First().AttrOr("src", ""))
		if flag == nil || !slices.Contains(languages, tvSubtitlesLanguages[flag[1]]) || !p.sameEpisode(heading.Text(), show.name, query) {
			return
		}
		field := func(name string) string {
			return strings.Join(strings.Fields(item.Find(`p[title="`+name+`"]`).First().Text()), " ")
		}
		listed := tvSubtitlesHeading.FindStringSubmatch(strings.Join(strings.Fields(heading.Text()), " "))[4]
		release := strings.Join(slices.DeleteFunc([]string{field("rip"), field("release")}, func(s string) bool { return s == "" }), "-")
		results = append(results, Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       id[1],
			SubtitleID:   id[1],
			Language:     tvSubtitlesLanguages[flag[1]],
			Downloads:    atoi(field("downloaded")),
			Release:      truncate(cmp.Or(release, listed, fmt.Sprintf("%s %dx%02d", show.name, query.Season, query.Episode)), maxTextRunes),
			MatchedBy:    matchID,
		})
	})
	return results, nil
}

// sameEpisode reports a heading such as "Show 1x07 (HDTV.LOL)" naming the show and exactly the requested episode.
func (p *tvSubtitles) sameEpisode(text, show string, query SearchQuery) bool {
	parts := tvSubtitlesHeading.FindStringSubmatch(strings.Join(strings.Fields(text), " "))
	return parts != nil && sameName(parts[1], show) && atoi(parts[2]) == query.Season && atoi(parts[3]) == query.Episode
}

// catalog returns the site's show list, read again after the cache expires or when fresh is set.
func (p *tvSubtitles) catalog(ctx context.Context, fresh bool) ([]tvSubtitlesShow, error) {
	tvSubtitlesCatalogs.Lock()
	cached, ok := tvSubtitlesCatalogs.items[p.api.endpoint]
	tvSubtitlesCatalogs.Unlock()
	if ok && !fresh && time.Since(cached.at) < tvSubtitlesCatalogTTL {
		return cached.shows, nil
	}
	doc, err := p.page(ctx, "/tvshows.html")
	if err != nil {
		return nil, err
	}
	shows := []tvSubtitlesShow{}
	doc.Find("tr").Each(func(_ int, row *goquery.Selection) {
		cells := row.ChildrenFiltered("td")
		link := cells.ChildrenFiltered(`a[href*="tvshow-"]`).First()
		parts := tvSubtitlesShowLink.FindStringSubmatch(link.AttrOr("href", ""))
		name := strings.Join(strings.Fields(link.Text()), " ")
		if parts == nil || name == "" {
			return
		}
		show := tvSubtitlesShow{id: parts[1], name: name}
		if years := tvSubtitlesYears.FindStringSubmatch(strings.TrimSpace(cells.Last().Text())); years != nil {
			show.year = atoi(years[1])
		}
		shows = append(shows, show)
	})
	if len(shows) == 0 {
		return nil, errors.New("TVsubtitles returned no show list; check the site URL")
	}
	tvSubtitlesCatalogs.Lock()
	if len(tvSubtitlesCatalogs.items) >= 16 {
		clear(tvSubtitlesCatalogs.items)
	}
	tvSubtitlesCatalogs.items[p.api.endpoint] = tvSubtitlesCatalog{shows: shows, at: time.Now()}
	tvSubtitlesCatalogs.Unlock()
	return shows, nil
}

func (p *tvSubtitles) page(ctx context.Context, route string) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, nil, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("TVsubtitles returned an unreadable page")
	}
	return doc, nil
}

// Download reads the subtitle's download page, waits as it asks, and fetches the ZIP archive it names under /files/ on the same site.
// The page builds the link from quoted string parts; only that literal form is read and no script runs.
func (p *tvSubtitles) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !numericID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a TVsubtitles subtitle ID is required", ErrInvalid)
	}
	data, _, err := p.api.get(ctx, "/download-"+fileID+".html", nil, tvSubtitlesPageLimit)
	if err != nil {
		return Downloaded{}, err
	}
	name, err := tvSubtitlesFileName(string(data))
	if err != nil {
		return Downloaded{}, err
	}
	select {
	case <-time.After(tvSubtitlesDelay):
	case <-ctx.Done():
		return Downloaded{}, ctx.Err()
	}
	data, header, err := p.api.get(ctx, "/files/"+url.PathEscape(name), nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) || !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return Downloaded{}, errors.New("TVsubtitles returned something other than a ZIP archive. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: truncate(name, maxTextRunes)}, nil
}

// tvSubtitlesFileName joins the quoted parts the download page assigns to its location and accepts only a ZIP file under files/.
func tvSubtitlesFileName(page string) (string, error) {
	locations := tvSubtitlesLocation.FindAllStringSubmatch(page, -1)
	if len(locations) != 1 {
		return "", errors.New("TVsubtitles returned a download page without its file link. The subtitle may have been removed")
	}
	parts := map[string][]string{}
	for _, part := range tvSubtitlesPart.FindAllStringSubmatch(page, -1) {
		parts[part[1]] = append(parts[part[1]], part[2])
	}
	var link strings.Builder
	for _, name := range strings.Split(locations[0][1], "+") {
		values := parts[strings.TrimSpace(name)]
		if len(values) != 1 {
			return "", errors.New("TVsubtitles returned a download page with an unreadable file link")
		}
		link.WriteString(values[0])
	}
	archive := tvSubtitlesArchive.FindStringSubmatch(link.String())
	if archive == nil || strings.TrimSpace(archive[1]) != archive[1] || strings.HasPrefix(archive[1], ".") {
		return "", fmt.Errorf("%w: TVsubtitles linked to a file outside its archive folder", ErrUnsafe)
	}
	return archive[1], nil
}

// Test reads the show list and checks it names shows.
func (p *tvSubtitles) Test(ctx context.Context) (string, error) {
	if _, err := p.catalog(ctx, true); err != nil {
		return "", err
	}
	return "Site reachable", nil
}
