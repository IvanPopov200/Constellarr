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
)

const (
	providerTypeSubtitriID = "subtitriid"
	subtitriIDEndpoint     = "https://subtitri.do.am"
	// subtitriIDDetails bounds the title pages one search reads.
	subtitriIDDetails = 3
)

// subtitriIDInterval paces the public site per endpoint.
var subtitriIDInterval = 2 * time.Second

// subtitriIDEntry reads a title page route; its last number is the entry ID the download link repeats.
var subtitriIDEntry = regexp.MustCompile(`^/load/((?:[A-Za-z0-9][A-Za-z0-9_.-]{0,59}/){0,2}\d{1,4}-\d{1,4}-\d{1,4}-([1-9]\d{0,9}))$`)

// subtitriID reads the public site search of subtitri.id.lv, Latvian movie subtitles, and its title pages.
type subtitriID struct {
	id   string
	name string
	api  *keyedAPI
}

type subtitriIDPage struct {
	names []string
	year  int
	imdb  string
	// file is the download route, empty unless it repeats the page's entry ID.
	file string
}

func newSubtitriID(cfg Provider, client *http.Client) (*subtitriID, error) {
	api, err := newKeyedAPI("subtitri.id.lv", cfg, client, subtitriIDEndpoint, "", "", subtitriIDInterval)
	if err != nil {
		return nil, err
	}
	// The site sets a cookie through a same-site redirect before it answers.
	api.client.Jar, _ = cookiejar.New(nil)
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	return &subtitriID{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subtitriID) ID() string   { return p.id }
func (p *subtitriID) Name() string { return p.name }

// Search reads the site search for the title and the pages of up to three entries named exactly like it. Listings
// name no release, so every result stays manual until verifyMovies finds one in its archive.
func (p *subtitriID) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := strings.TrimSpace(query.Query)
	if title == "" || query.Type != KindMovie || !wantsLatvian(query) {
		return []Result{}, nil
	}
	doc, err := p.page(ctx, "/search/", url.Values{"q": {title}})
	if err != nil {
		return nil, err
	}
	entries := []string{}
	doc.Find(".eBlock .eTitle > a").Each(func(_ int, link *goquery.Selection) {
		entry := subtitriIDEntry.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		named := slices.ContainsFunc(strings.Split(link.Text(), " / "), func(name string) bool { return sameName(name, title) })
		if entry != nil && named && len(entry[1]) <= maxFileIDBytes && !slices.Contains(entries, entry[1]) {
			entries = append(entries, entry[1])
		}
	})
	results, titles := []Result{}, map[string]bool{}
	files := map[string]string{}
	for _, entry := range entries[:min(len(entries), subtitriIDDetails)] {
		page, err := p.titlePage(ctx, entry)
		if err != nil {
			return results, err
		}
		if !identifiedMovie(query, page.names, page.year, page.imdb) || page.file == "" {
			continue
		}
		results = append(results, Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       entry,
			SubtitleID:   subtitriIDEntry.FindStringSubmatch("/load/" + entry)[2],
			Language:     "lv",
			Release:      truncate(listedMovie(page.names[len(page.names)-1], page.year), maxTextRunes),
			MatchedBy:    matchTitle,
			verifiedOnly: true,
		})
		titles[page.imdb] = true
		files[entry] = page.file
	}
	delete(titles, "")
	if wantedIMDb(query) == "" && len(titles) > 1 {
		return results, nil
	}
	return verifyMovies(ctx, func(ctx context.Context, id string) (Downloaded, error) {
		return p.download(ctx, id, files[id])
	}, query, results)
}

// titlePage reads an entry's names, year, IMDb link and download route.
func (p *subtitriID) titlePage(ctx context.Context, entry string) (subtitriIDPage, error) {
	doc, err := p.page(ctx, "/load/"+entry, nil)
	if err != nil {
		return subtitriIDPage{}, err
	}
	page := subtitriIDPage{
		year: atoi(strings.TrimSpace(doc.Find("#film-page-year").First().Text())),
		imdb: listedIMDb(doc.Find("#actors-page")),
	}
	for name := range strings.SplitSeq(doc.Find(".main-header").First().Text(), " / ") {
		page.names = append(page.names, strings.Join(strings.Fields(name), " "))
	}
	file := fmt.Sprintf("/load/0-0-0-%s-20", subtitriIDEntry.FindStringSubmatch("/load/" + entry)[2])
	if doc.Find("a.hvr").FilterFunction(func(_ int, link *goquery.Selection) bool {
		return sitePath(p.api.endpoint, link.AttrOr("href", "")) == file
	}).Length() > 0 {
		page.file = file
	}
	return page, nil
}

func (p *subtitriID) page(ctx context.Context, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("subtitri.id.lv returned an unreadable page")
	}
	return doc, nil
}

// Download reads the entry's page, which must still link the archive, and fetches the archive in the same cookie
// session with the page as Referer, as the site's button does. The download ID is the page route alone.
func (p *subtitriID) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if len(fileID) > maxFileIDBytes || subtitriIDEntry.FindStringSubmatch("/load/"+fileID) == nil {
		return Downloaded{}, fmt.Errorf("%w: a subtitri.id.lv subtitle ID is required", ErrInvalid)
	}
	return p.download(ctx, fileID, "")
}

func (p *subtitriID) download(ctx context.Context, fileID, file string) (Downloaded, error) {
	key := p.api.endpoint + "/load/" + fileID
	if downloaded, ok := recentDownloads.recall(key); ok {
		return downloaded, nil
	}
	if file == "" {
		page, err := p.titlePage(ctx, fileID)
		if err != nil {
			return Downloaded{}, err
		}
		if page.file == "" {
			return Downloaded{}, errors.New("subtitri.id.lv no longer links this subtitle. It may have been removed")
		}
		file = page.file
	}
	session := *p.api
	session.headers = http.Header{"Referer": {key}}
	data, header, err := session.get(ctx, file, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("subtitri.id.lv returned a web page instead of the subtitle. The file may have been removed")
	}
	downloaded := Downloaded{Data: data, FileName: attachmentName(header)}
	recentDownloads.remember(key, downloaded)
	return downloaded, nil
}

// Test searches a well-known movie and checks the site lists entries for it.
func (p *subtitriID) Test(ctx context.Context) (string, error) {
	doc, err := p.page(ctx, "/search/", url.Values{"q": {"The Matrix"}})
	if err != nil {
		return "", err
	}
	if doc.Find(".eBlock .eTitle > a").Length() == 0 {
		return "", errors.New("subtitri.id.lv returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
