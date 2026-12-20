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
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeGreekSubs = "greeksubs"
	greekSubsEndpoint     = "https://greeksubs.net"
)

// greekSubsInterval paces the public site per endpoint.
var greekSubsInterval = 2 * time.Second

var (
	greekSubsButton  = regexp.MustCompile(`^downloadMe\('([A-Za-z0-9]{1,32}-[A-Za-z0-9]{1,32})'\)$`)
	greekSubsFile    = regexp.MustCompile(`^(tt\d{7,10})/([A-Za-z0-9]{1,32}-[A-Za-z0-9]{1,32})$`)
	greekSubsView    = regexp.MustCompile(`^/en/view/(tt\d{7,10})(?:/[^/]*)?$`)
	greekSubsEpisode = regexp.MustCompile(`\bSeason (\d{1,3}) (?:Episode|\| Episode) (\d{1,4})$`)
	greekSubsCode    = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	greekEpisodeTag  = regexp.MustCompile(`(?i)\b(?:s\d{1,2}\s*e\d{1,4}|\d{1,2}x\d{1,3})\b`)
)

// greekSubs reads the public title pages of GreekSubs, found by the movie's or the episode's IMDb ID.
type greekSubs struct {
	id   string
	name string
	api  *keyedAPI
}

func newGreekSubs(cfg Provider, client *http.Client) (*greekSubs, error) {
	api, err := newKeyedAPI("GreekSubs", cfg, client, greekSubsEndpoint, "", "", greekSubsInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	// The site answers HTTP 404 for a title it has no page for.
	api.status = func(route string, response *http.Response) error {
		if response.StatusCode == http.StatusNotFound && strings.HasPrefix(route, "/en/view/") {
			return nil
		}
		return statusOnlyError("GreekSubs", response)
	}
	return &greekSubs{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *greekSubs) ID() string   { return p.id }
func (p *greekSubs) Name() string { return p.name }

// Search lists the Greek subtitles on the movie's page, or on the one episode page the series page links for the episode.
func (p *greekSubs) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	imdb := wantedIMDb(query)
	if imdb == "" || !slices.ContainsFunc(query.Languages, func(language string) bool { return languageMatches("el", language) }) {
		return []Result{}, nil
	}
	doc, err := greekSubsPage(ctx, p.api, imdb)
	if err != nil || doc == nil {
		return []Result{}, err
	}
	if query.Type == KindEpisode {
		series := imdb
		if imdb = p.episodePage(doc, query); imdb == "" {
			return []Result{}, nil
		}
		if doc, err = greekSubsPage(ctx, p.api, imdb); err != nil || doc == nil {
			return []Result{}, err
		}
		// The episode page must name exactly this episode and link back to the series.
		heading := greekSubsEpisode.FindStringSubmatch(strings.Join(strings.Fields(doc.Find("h1").First().Text()), " "))
		if heading == nil || atoi(heading[1]) != query.Season || atoi(heading[2]) != query.Episode || !slices.Contains(p.viewLinks(doc), series) {
			return []Result{}, nil
		}
	}
	results := []Result{}
	for _, row := range greekSubsRows(doc) {
		if named, matches := greekEpisode(query, row.release); named && !matches {
			continue
		}
		results = append(results, Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       imdb + "/" + row.id,
			SubtitleID:   row.id,
			Language:     "el",
			Downloads:    row.downloads,
			Release:      truncate(row.release, maxTextRunes),
			MatchedBy:    matchID,
		})
	}
	return results, nil
}

// GreekSubs verifies the episode page separately. GreekSubtitles needs the listing itself to identify it.
func greekEpisode(query SearchQuery, release string) (named, matches bool) {
	identity, named := library.ParseEpisode(release)
	return named, named && query.Type == KindEpisode && identity.Season == query.Season &&
		slices.Equal(identity.Numbers, []int{query.Episode}) && len(greekEpisodeTag.FindAllString(nonAlphanumeric.ReplaceAllString(release, " "), 2)) < 2
}

// episodePage returns the IMDb ID of the one site link labelled for exactly the wanted season and episode.
func (p *greekSubs) episodePage(doc *goquery.Document, query SearchQuery) string {
	found := []string{}
	doc.Find("a[href]").Each(func(_ int, link *goquery.Selection) {
		id := p.viewLink(link.AttrOr("href", ""))
		label := greekSubsEpisode.FindStringSubmatch(strings.Join(strings.Fields(link.Text()), " "))
		if id != "" && label != nil && atoi(label[1]) == query.Season && atoi(label[2]) == query.Episode && !slices.Contains(found, id) {
			found = append(found, id)
		}
	})
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

func (p *greekSubs) viewLinks(doc *goquery.Document) []string {
	ids := []string{}
	doc.Find("a[href]").Each(func(_ int, link *goquery.Selection) {
		if id := p.viewLink(link.AttrOr("href", "")); id != "" {
			ids = append(ids, id)
		}
	})
	return ids
}

// viewLink reads the IMDb ID of an English title page link on the configured site; season pages and other hosts are ignored.
func (p *greekSubs) viewLink(href string) string {
	base, _ := url.Parse(p.api.endpoint)
	link, err := base.Parse(href)
	if err != nil || !strings.EqualFold(link.Host, base.Host) {
		return ""
	}
	if parts := greekSubsView.FindStringSubmatch(link.Path); parts != nil {
		return parts[1]
	}
	return ""
}

type greekSubsRow struct {
	id        string
	release   string
	downloads int
}

// greekSubsRows reads the Greek rows of a title page's subtitle tables.
func greekSubsRows(doc *goquery.Document) []greekSubsRow {
	rows := []greekSubsRow{}
	doc.Find(`table[id$="Sub"] tr`).Each(func(_ int, row *goquery.Selection) {
		button := greekSubsButton.FindStringSubmatch(strings.TrimSpace(row.Find("button[onclick]").First().AttrOr("onclick", "")))
		if button == nil || row.Find(`img[src*="/resources/lang/"]`).First().AttrOr("alt", "") != "el" || slices.ContainsFunc(rows, func(r greekSubsRow) bool { return r.id == button[1] }) {
			return
		}
		cells := row.Find("button[onclick]").First().Closest("td").NextAllFiltered("td")
		rows = append(rows, greekSubsRow{
			id:        button[1],
			downloads: atoi(strings.ReplaceAll(cells.Eq(0).Text(), ",", "")),
			release:   strings.Join(strings.Fields(cells.Eq(1).Text()), " "),
		})
	})
	return rows
}

// greekSubsPage reads a title page and checks its canonical link names the same IMDb ID; it is nil when the site has no such page.
func greekSubsPage(ctx context.Context, api *keyedAPI, imdb string) (*goquery.Document, error) {
	data, _, err := api.get(ctx, "/en/view/"+imdb, nil, searchBodyLimit)
	if err != nil || data == nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("GreekSubs returned an unreadable page")
	}
	canonical, err := url.Parse(doc.Find(`link[rel="canonical"]`).First().AttrOr("href", ""))
	if err != nil || canonical.Path != "/en/view/"+imdb {
		return nil, nil
	}
	return doc, nil
}

// Download reads the subtitle's title page in a fresh session for its one-use code, then fetches the file the page's
// button would. The code never leaves this request, so stored IDs, history and errors hold only the page and subtitle IDs.
func (p *greekSubs) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := greekSubsFile.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a GreekSubs subtitle ID is required", ErrInvalid)
	}
	session, client := *p.api, *p.api.client
	client.Jar, _ = cookiejar.New(nil)
	session.client = &client
	doc, err := greekSubsPage(ctx, &session, parts[1])
	if err != nil {
		return Downloaded{}, err
	}
	code := ""
	if doc != nil && slices.ContainsFunc(greekSubsRows(doc), func(r greekSubsRow) bool { return r.id == parts[2] }) {
		code = doc.Find("input#secCode").First().AttrOr("value", "")
	}
	if !greekSubsCode.MatchString(code) {
		return Downloaded{}, errors.New("GreekSubs no longer lists this subtitle. It may have been removed")
	}
	// apiKey redacts the one-use code from transport errors.
	session.apiKey = code
	session.headers = http.Header{"Referer": {session.endpoint + "/en/view/" + parts[1]}}
	route := "/dll/" + parts[2] + "/0/" + code
	data, header, err := session.get(ctx, route, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) && len(data) <= searchBodyLimit {
		if fields := greekSubsForm(data); fields != nil {
			session.headers.Set("Referer", session.endpoint+route)
			data, header, err = session.send(ctx, http.MethodPost, route, nil, fields, downloadBodyLimit)
			if err != nil {
				return Downloaded{}, err
			}
		}
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("GreekSubs returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Some downloads ask for a second submission to the same URL.
func greekSubsForm(data []byte) url.Values {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	form := doc.Find("input[name=dll]").First().Closest("form")
	fields := url.Values{}
	for _, key := range []string{"langcode", "uid", "output", "dll"} {
		value, ok := form.Find("input[name=" + key + "]").Attr("value")
		if !ok {
			return nil
		}
		fields.Set(key, value)
	}
	return fields
}

// Test reads a well-known movie's page and checks it carries the download code.
func (p *greekSubs) Test(ctx context.Context) (string, error) {
	doc, err := greekSubsPage(ctx, p.api, "tt0133093")
	if err != nil {
		return "", err
	}
	if doc == nil || !greekSubsCode.MatchString(doc.Find("input#secCode").First().AttrOr("value", "")) {
		return "", errors.New("GreekSubs returned no title page; check the site URL")
	}
	return "Site reachable", nil
}
