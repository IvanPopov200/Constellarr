package subtitles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
)

const (
	providerTypeNekur = "nekur"
	nekurEndpoint     = "https://subtitri.nekur.net"
)

// nekurInterval paces the public site per endpoint.
var nekurInterval = 2 * time.Second

var (
	nekurDownload = regexp.MustCompile(`^/filmu-subtitri/download/([0-9a-f]{32})$`)
	nekurFile     = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// nekur reads the alphabetical movie lists of Nekur, Latvian movie subtitles.
type nekur struct {
	id   string
	name string
	api  *keyedAPI
}

func newNekur(cfg Provider, client *http.Client) (*nekur, error) {
	api, err := newKeyedAPI("Nekur", cfg, client, nekurEndpoint, "", "", nekurInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	return &nekur{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *nekur) ID() string   { return p.id }
func (p *nekur) Name() string { return p.name }

// Search reads the list for the title's first letter, or /0/ for a digit, as the site's own search form fails.
// Listings name no release, so every result stays manual until verifyMovies finds one in its archive.
func (p *nekur) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	letter := nekurLetter(query.Query)
	if letter == "" || query.Type != KindMovie || !wantsLatvian(query) {
		return []Result{}, nil
	}
	doc, err := p.page(ctx, "/filmu-subtitri/"+letter+"/")
	if err != nil {
		return nil, err
	}
	results, titles := []Result{}, map[string]bool{}
	doc.Find("td.title > a").Each(func(_ int, link *goquery.Selection) {
		id := nekurDownload.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		if id == nil || slices.ContainsFunc(results, func(r Result) bool { return r.FileID == id[1] }) {
			return
		}
		row := link.Closest("tr")
		title := strings.Join(strings.Fields(link.Contents().FilterFunction(func(_ int, node *goquery.Selection) bool { return goquery.NodeName(node) == "#text" }).Text()), " ")
		names := append([]string{title}, strings.Split(link.Find("span.original").Text(), " / ")...)
		year := atoi(strings.Trim(strings.TrimSpace(link.Find(".year").Text()), "()"))
		imdb := listedIMDb(row)
		if !identifiedMovie(query, names, year, imdb) {
			return
		}
		fps, _ := strconv.ParseFloat(strings.TrimSpace(row.Find("td.fps").Text()), 64)
		results = append(results, Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       id[1],
			SubtitleID:   id[1],
			Language:     "lv",
			FPS:          fps,
			Release:      truncate(listedMovie(title, year), maxTextRunes),
			MatchedBy:    matchTitle,
			verifiedOnly: true,
		})
		titles[imdb] = true
	})
	// Without the wanted IMDb ID, differently identified titles of the same name stay manual.
	delete(titles, "")
	if wantedIMDb(query) == "" && len(titles) > 1 {
		return results, nil
	}
	return verifyMovies(ctx, p.Download, query, results)
}

// nekurLetter is the site's list for the title's first letter or digit, or empty for any other first character.
func nekurLetter(title string) string {
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= '0' && r <= '9':
			return "0"
		case r >= 'a' && r <= 'z':
			return string(r)
		case unicode.IsLetter(r):
			return ""
		}
	}
	return ""
}

func (p *nekur) page(ctx context.Context, route string) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, nil, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Nekur returned an unreadable page")
	}
	return doc, nil
}

// Download fetches the archive by its listed hexadecimal ID from the configured site.
func (p *nekur) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !nekurFile.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a Nekur subtitle ID is required", ErrInvalid)
	}
	return siteArchive(ctx, p.api, "/filmu-subtitri/download/"+fileID, nil, false)
}

// Test reads the list for a well-known movie and checks it links subtitles.
func (p *nekur) Test(ctx context.Context) (string, error) {
	doc, err := p.page(ctx, "/filmu-subtitri/t/")
	if err != nil {
		return "", err
	}
	if doc.Find("td.title > a").FilterFunction(func(_ int, link *goquery.Selection) bool {
		return nekurDownload.MatchString(sitePath(p.api.endpoint, link.AttrOr("href", "")))
	}).Length() == 0 {
		return "", errors.New("Nekur returned no subtitle list; check the site URL")
	}
	return "Site reachable", nil
}

func listedMovie(title string, year int) string {
	if year > 0 {
		return fmt.Sprintf("%s (%d)", title, year)
	}
	return title
}

func wantsLatvian(query SearchQuery) bool {
	return slices.ContainsFunc(query.Languages, func(language string) bool { return languageMatches("lv", language) })
}

// identifiedMovie requires a listed IMDb ID to equal the wanted one or, when either side lacks one, an exact listed
// title and the exact year.
func identifiedMovie(query SearchQuery, names []string, year int, imdb string) bool {
	if strings.Contains(imdb, " ") {
		return false
	}
	if want := wantedIMDb(query); want != "" && imdb != "" {
		return want == imdb
	}
	return query.Year > 0 && year == query.Year && slices.ContainsFunc(names, func(name string) bool { return sameName(name, query.Query) })
}

// Keep distinct IDs together so identifiedMovie can reject a conflicting listing even without a library ID.
func listedIMDb(listing *goquery.Selection) string {
	ids := []string{}
	listing.Find(`a[href*="imdb.com/title/"]`).Each(func(_ int, link *goquery.Selection) {
		if found := imdbLink.FindStringSubmatch(link.AttrOr("href", "")); found != nil && !slices.Contains(ids, strings.ToLower(found[1])) {
			ids = append(ids, strings.ToLower(found[1]))
		}
	})
	return strings.Join(ids, " ")
}

// sitePath is the route of a plain link on the configured site, below its path, or empty for any other link.
func sitePath(endpoint, href string) string {
	base, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	link, err := base.Parse(strings.TrimSpace(href))
	if err != nil || !sameOrigin(base, link) || link.User != nil || link.RawQuery != "" || link.Fragment != "" {
		return ""
	}
	route, inside := strings.CutPrefix(link.Path, base.Path)
	if !inside || path.Clean(route) != route {
		return ""
	}
	return route
}
