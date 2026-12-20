package subtitles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

const (
	providerTypeSubtitrariNoi = "subtitrarinoi"
	subtitrariNoiEndpoint     = "https://www.subtitrari-noi.ro"
)

// subtitrariNoiInterval paces the public site per endpoint.
var subtitrariNoiInterval = 2 * time.Second

var (
	// subtitrariNoiFile reads the subtitle ID that starts a listed download link; the rest of the link is never followed.
	subtitrariNoiFile    = regexp.MustCompile(`^([1-9][0-9]{0,9})-`)
	subtitrariNoiDetails = regexp.MustCompile(`[?&]id=([1-9][0-9]{0,9})(?:&|$)`)
	subtitrariNoiFlag    = regexp.MustCompile(`(?:^|/)imgs/steag_([a-z]{2})\.gif$`)
	subtitrariNoiCount   = regexp.MustCompile(`Descarcari:\s*([0-9]+)`)
)

// subtitrariNoi reads the public search of Subtitrari-noi.ro by IMDb ID.
type subtitrariNoi struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubtitrariNoi(cfg Provider, client *http.Client) (*subtitrariNoi, error) {
	api, err := newKeyedAPI("Subtitrari-noi", cfg, client, subtitrariNoiEndpoint, "", "", subtitrariNoiInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	// The site answers its search only to the request its own page sends.
	api.headers = http.Header{"X-Requested-With": {"XMLHttpRequest"}, "Referer": {api.endpoint + "/"}}
	return &subtitrariNoi{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subtitrariNoi) ID() string   { return p.id }
func (p *subtitrariNoi) Name() string { return p.name }

// Search lists the Romanian subtitles filed under the movie's or the series' IMDb ID.
func (p *subtitrariNoi) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	imdb := wantedIMDb(query)
	if imdb == "" || !slices.ContainsFunc(query.Languages, func(language string) bool { return languageMatches("ro", language) }) {
		return []Result{}, nil
	}
	doc, err := p.search(ctx, strings.TrimPrefix(imdb, "tt"))
	if err != nil {
		return nil, err
	}
	results := []Result{}
	doc.Find("div#round").Each(func(_ int, item *goquery.Selection) {
		main, side := item.Find("#content-main"), item.Find("#content-right")
		file := subtitrariNoiFile.FindStringSubmatch(side.Find(".buton a").First().AttrOr("href", ""))
		heading := main.Find("a").First()
		if file == nil || slices.ContainsFunc(results, func(r Result) bool { return strings.TrimSuffix(r.FileID, packSuffix) == file[1] }) {
			return
		}
		if details := subtitrariNoiDetails.FindStringSubmatch(heading.AttrOr("href", "")); details == nil || details[1] != file[1] {
			return
		}
		flags, ids := []string{}, []string{}
		main.Find("img").Each(func(_ int, img *goquery.Selection) {
			if flag := subtitrariNoiFlag.FindStringSubmatch(img.AttrOr("src", "")); flag != nil {
				flags = append(flags, flag[1])
			}
		})
		side.Find("a[href]").Each(func(_ int, link *goquery.Selection) {
			if found := imdbLink.FindStringSubmatch(link.AttrOr("href", "")); found != nil && !slices.Contains(ids, strings.ToLower(found[1])) {
				ids = append(ids, strings.ToLower(found[1]))
			}
		})
		if !slices.Equal(flags, []string{"ro"}) || !slices.Equal(ids, []string{imdb}) {
			return
		}
		downloads := subtitrariNoiCount.FindStringSubmatch(side.Text())
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       file[1],
			SubtitleID:   file[1],
			Language:     "ro",
			MatchedBy:    matchID,
		}
		if downloads != nil {
			result.Downloads = atoi(downloads[1])
		}
		// The uploader's note follows the item, right after its #bottom spacer.
		notes := noteText(item.NextUntil("div#round").Filter("#bottom + div").First())
		if result, ok := listing(query, result, strings.Join(strings.Fields(heading.Text()), " "), notes); ok {
			results = append(results, result)
		}
	})
	return verifyPacks(ctx, p, query, results)
}

// search posts the site's own search form for a numeric IMDb ID.
func (p *subtitrariNoi) search(ctx context.Context, imdb string) (*goquery.Document, error) {
	form := url.Values{"search_q": {"1"}, "tip": {"2"}, "an": {"Toti anii"}, "gen": {"Toate"}, "cautare": {imdb}, "query_q": {imdb}}
	data, _, err := p.api.send(ctx, http.MethodPost, "/paginare_filme.php", nil, form, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	if bytes.Contains(data, []byte("Acces direct interzis")) {
		return nil, errors.New("Subtitrari-noi refused the search; check the site URL")
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Subtitrari-noi returned an unreadable page")
	}
	return doc, nil
}

// Download fetches the archive by its numeric ID. The site serves it at /<id>- whatever follows, so the
// listed link, which can embed another address, is never used.
func (p *subtitrariNoi) Download(ctx context.Context, fileID string) (Downloaded, error) {
	id, pack := strings.CutSuffix(fileID, packSuffix)
	if !numericID.MatchString(id) || len(id) > 10 {
		return Downloaded{}, fmt.Errorf("%w: a Subtitrari-noi subtitle ID is required", ErrInvalid)
	}
	return siteArchive(ctx, p.api, "/"+id+"-", nil, pack)
}

// Test searches a well-known movie and checks the site lists it.
func (p *subtitrariNoi) Test(ctx context.Context) (string, error) {
	doc, err := p.search(ctx, "0133093")
	if err != nil {
		return "", err
	}
	if doc.Find("div#round").Length() == 0 {
		return "", errors.New("Subtitrari-noi returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
