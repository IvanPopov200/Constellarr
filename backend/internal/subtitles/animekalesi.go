package subtitles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

const (
	providerTypeAnimeKalesi = "animekalesi"
	animeKalesiEndpoint     = "https://animekalesi.com"
)

// animeKalesiInterval paces the public site per endpoint.
var animeKalesiInterval = time.Second

var (
	animeKalesiSeries  = regexp.MustCompile(`^/anime_tanitim-([1-9][0-9]{0,9})-([a-z0-9]+(?:-[a-z0-9]+)*)\.html$`)
	animeKalesiEpisode = regexp.MustCompile(`^/indir_bolum-([1-9][0-9]{0,9})-([a-z0-9]+(?:-[a-z0-9]+)*-([0-9]{1,5})-bolum)\.html$`)
	animeKalesiID      = regexp.MustCompile(`^([1-9][0-9]{0,9})/([a-z0-9]+(?:-[a-z0-9]+)*-[0-9]{1,5}-bolum)$`)
	animeKalesiLabel   = regexp.MustCompile(`^(.+?)\s+([0-9]{1,5})\.\s*Bölüm$`)
	animeKalesiFile    = regexp.MustCompile(`^/sa-[1-9][0-9]{0,9}-indir$`)
	animeKalesiRoute   = regexp.MustCompile(`^/(?:tum-anime-serileri\.html|bolumler-[1-9][0-9]{0,9}-[a-z0-9-]+\.html|indir_bolum-[1-9][0-9]{0,9}-[a-z0-9-]+\.html)$`)
)

// animeKalesi reads AnimeKalesi's public series list, season lists and episode pages for Turkish anime subtitles.
type animeKalesi struct {
	id   string
	name string
	api  *keyedAPI
}

type animeKalesiRow struct {
	id, slug, label string
	number          int
}

func newAnimeKalesi(cfg Provider, client *http.Client) (*animeKalesi, error) {
	api, err := newKeyedAPI("AnimeKalesi", cfg, client, animeKalesiEndpoint, "", "", animeKalesiInterval)
	if err != nil {
		return nil, err
	}
	base, _ := url.Parse(api.endpoint)
	api.client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		// The file answers with a redirect when the episode page session is missing; the status handler explains it.
		if animeKalesiFile.MatchString(strings.TrimPrefix(via[0].URL.Path, base.Path)) {
			return http.ErrUseLastResponse
		}
		path, inside := strings.CutPrefix(next.URL.Path, base.Path)
		if len(via) >= maxProviderRedirects || !inside || next.URL.User != nil || !sameOrigin(via[0].URL, next.URL) || !animeKalesiRoute.MatchString(path) {
			return fmt.Errorf("%w: refusing an AnimeKalesi redirect away from its series and episode pages", ErrUnsafe)
		}
		return nil
	}
	api.status = func(route string, response *http.Response) error {
		switch {
		case animeKalesiFile.MatchString(route) && response.StatusCode >= 300 && response.StatusCode < 400:
			return errors.New("AnimeKalesi did not hand over the subtitle for this episode page session. Try again later")
		case response.StatusCode == http.StatusNotFound && route != "/tum-anime-serileri.html":
			return fmt.Errorf("%w: AnimeKalesi no longer has this episode", ErrNotFound)
		}
		return statusOnlyError("AnimeKalesi", response)
	}
	return &animeKalesi{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *animeKalesi) ID() string   { return p.id }
func (p *animeKalesi) Name() string { return p.name }

// Search finds the one series named like the title, the wanted episode in its season list and the episode page's
// Turkish subtitle link. The site lists no release, so results are shown for manual download only.
func (p *animeKalesi) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := strings.TrimSpace(query.Query)
	if query.Type != KindEpisode || title == "" || query.Season <= 0 || query.Episode <= 0 ||
		!slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches("tr", want) }) {
		return []Result{}, nil
	}
	series, slugs, err := p.catalog(ctx)
	if err != nil {
		return nil, err
	}
	match, ok := uniqueShow(series, title, query.Year)
	if !ok {
		return []Result{}, nil
	}
	row, ok, err := p.episode(ctx, match.name, match.id+"-"+slugs[match.id], query.Season, query.Episode)
	if err == nil && ok {
		_, err = p.fileRoute(ctx, p.api, row.id, row.slug)
	}
	// A missing season, episode page or button means the site has no subtitle for this episode.
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if err != nil || !ok {
		return []Result{}, nil
	}
	id := row.id + "/" + row.slug
	if len(id) > maxFileIDBytes {
		return []Result{}, nil
	}
	return []Result{{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       id,
		SubtitleID:   row.id,
		Language:     "tr",
		Format:       "srt",
		Release:      truncate(fmt.Sprintf("%s (S%02dE%02d)", row.label, query.Season, query.Episode), maxTextRunes),
		FileName:     truncate(row.slug+".srt", maxTextRunes),
		MatchedBy:    matchTitle,
		verifiedOnly: true,
	}}, nil
}

// catalog reads the site's full series list, with each series' slug by its number.
func (p *animeKalesi) catalog(ctx context.Context) ([]showCandidate, map[string]string, error) {
	doc, err := p.page(ctx, p.api, "/tum-anime-serileri.html", nil)
	if err != nil {
		return nil, nil, err
	}
	series, slugs := []showCandidate{}, map[string]string{}
	doc.Find("ul.namelist li a[href]").Each(func(_ int, link *goquery.Selection) {
		parts := animeKalesiSeries.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		if name := strings.Join(strings.Fields(link.Text()), " "); parts != nil && name != "" && slugs[parts[1]] == "" {
			series, slugs[parts[1]] = append(series, showCandidate{id: parts[1], name: name}), parts[2]
		}
	})
	if len(series) == 0 {
		return nil, nil, errors.New("AnimeKalesi returned no series list; check the site URL")
	}
	return series, slugs, nil
}

// episode reads the series' season list, which must be headed for that season and list consecutively numbered
// episodes of this series. The site numbers episodes across seasons, so the wanted one is the season's nth entry.
func (p *animeKalesi) episode(ctx context.Context, name, page string, season, episode int) (animeKalesiRow, bool, error) {
	var params url.Values
	if season > 1 {
		params = url.Values{"sezon": {strconv.Itoa(season)}}
	}
	doc, err := p.page(ctx, p.api, "/bolumler-"+page+".html", params)
	if err != nil {
		return animeKalesiRow{}, false, err
	}
	heading := doc.Find("h1").First().Text()
	selector := fmt.Sprintf("div#elList ul#sezon%d", season)
	if season == 1 && sameName(heading, name+" Bölümleri") {
		selector = "div#elList ul.rows:not([id])"
	} else if !sameName(heading, fmt.Sprintf("%s %d. Sezon Bölümleri", name, season)) {
		return animeKalesiRow{}, false, nil
	}
	items := doc.Find(selector).ChildrenFiltered("li:not(.adrow)")
	rows := []animeKalesiRow{}
	seen := map[string]bool{}
	_, slug, _ := strings.Cut(page, "-")
	items.Each(func(_ int, item *goquery.Selection) {
		link := item.Find("a[href]").First()
		parts := animeKalesiEpisode.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		label := strings.Join(strings.Fields(link.Text()), " ")
		named := animeKalesiLabel.FindStringSubmatch(label)
		if parts != nil && named != nil && !seen[parts[1]] && sameName(named[1], name) &&
			parts[2] == slug+"-"+parts[3]+"-bolum" && atoi(named[2]) == atoi(parts[3]) {
			seen[parts[1]] = true
			rows = append(rows, animeKalesiRow{id: parts[1], slug: parts[2], label: label, number: atoi(parts[3])})
		}
	})
	// Dropping an unreadable first row would shift every later season-relative number.
	if len(rows) != items.Length() || episode > len(rows) {
		return animeKalesiRow{}, false, nil
	}
	slices.SortFunc(rows, func(a, b animeKalesiRow) int { return a.number - b.number })
	for i, row := range rows {
		if row.number != rows[0].number+i {
			return animeKalesiRow{}, false, nil
		}
	}
	if season == 1 && rows[0].number != 1 {
		return animeKalesiRow{}, false, nil
	}
	return rows[episode-1], true, nil
}

// fileRoute reads an episode page and returns its Turkish subtitle route, which must belong to the same episode.
func (p *animeKalesi) fileRoute(ctx context.Context, api *keyedAPI, id, slug string) (string, error) {
	doc, err := p.page(ctx, api, "/indir_bolum-"+id+"-"+slug+".html", nil)
	if err != nil {
		return "", err
	}
	route := sitePath(api.endpoint, doc.Find("div#main article div.card.epcard a.btn.green[data-alt-penceresi]").First().AttrOr("href", ""))
	if route != "/sa-"+id+"-indir" {
		return "", fmt.Errorf("%w: AnimeKalesi no longer lists a Turkish subtitle for this episode", ErrNotFound)
	}
	return route, nil
}

func (p *animeKalesi) page(ctx context.Context, api *keyedAPI, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("AnimeKalesi returned an unreadable page")
	}
	return doc, nil
}

// Download opens the episode page in a fresh cookie session, as the site requires, and fetches its Turkish subtitle
// with the page as Referer. The ID holds the episode number and slug, so a fresh process can rebuild both requests.
func (p *animeKalesi) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := animeKalesiID.FindStringSubmatch(fileID)
	if parts == nil || len(fileID) > maxFileIDBytes {
		return Downloaded{}, fmt.Errorf("%w: an AnimeKalesi subtitle ID is required", ErrInvalid)
	}
	session, client := *p.api, *p.api.client
	client.Jar, _ = cookiejar.New(nil)
	session.client = &client
	route, err := p.fileRoute(ctx, &session, parts[1], parts[2])
	if err != nil {
		return Downloaded{}, err
	}
	session.headers = http.Header{"Referer": {session.endpoint + "/indir_bolum-" + parts[1] + "-" + parts[2] + ".html"}}
	data, header, err := session.get(ctx, route, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("AnimeKalesi returned a web page instead of the subtitle. The file may have been removed")
	}
	name := attachmentName(header)
	if name == "" {
		name = parts[2] + ".srt"
	}
	return Downloaded{Data: data, FileName: name}, nil
}

// Test reads the series list and needs at least one series.
func (p *animeKalesi) Test(ctx context.Context) (string, error) {
	if _, _, err := p.catalog(ctx); err != nil {
		return "", err
	}
	return "Site reachable", nil
}
