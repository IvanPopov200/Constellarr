package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeYify = "yifysubtitles"
	yifyEndpoint     = "https://yifysubtitles.ch"
)

// yifyInterval paces the public site per endpoint.
var yifyInterval = 2 * time.Second

var (
	yifyFile     = regexp.MustCompile(`^(tt\d{7,10})/([a-z0-9][a-z0-9-]{0,90}-yify-[1-9][0-9]{0,9})$`)
	yifyDetail   = regexp.MustCompile(`^/subtitles/([a-z0-9][a-z0-9-]{0,90}-yify-[1-9][0-9]{0,9})$`)
	yifyLanguage = map[string]string{"brazillian_portuguese": "pt-BR", "portuguese": "pt-PT"}
)

// yify reads the public movie pages of YIFY Subtitles, found by IMDb ID.
type yify struct {
	id   string
	name string
	api  *keyedAPI
}

func newYify(cfg Provider, client *http.Client) (*yify, error) {
	api, err := newKeyedAPI("YIFY Subtitles", cfg, client, yifyEndpoint, "", "", yifyInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	api.status = func(route string, response *http.Response) error {
		switch status := response.StatusCode; {
		case response.Header.Get("Cf-Mitigated") == "challenge":
			return fmt.Errorf("YIFY Subtitles answered with a browser challenge (HTTP %d); Constellarr does not bypass it", status)
		case status == http.StatusNotFound && strings.HasPrefix(route, "/movie-imdb/"):
			// The site answers HTTP 404 for a movie it has no page for.
			return nil
		case status == http.StatusNotFound:
			return fmt.Errorf("%w: YIFY Subtitles no longer has this subtitle", ErrNotFound)
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			return fmt.Errorf("YIFY Subtitles refused the request with HTTP %d", status)
		}
		return statusOnlyError("YIFY Subtitles", response)
	}
	return &yify{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *yify) ID() string   { return p.id }
func (p *yify) Name() string { return p.name }

// Search lists the wanted languages on the movie's page. A row is exact when its best release names the title and
// year; otherwise an unattended search may confirm it from a file named for them in its archive.
func (p *yify) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	imdb := wantedIMDb(query)
	if query.Type != KindMovie || imdb == "" {
		return []Result{}, nil
	}
	doc, err := p.page(ctx, "/movie-imdb/"+imdb, p.api.endpoint+"/")
	if err != nil || doc == nil {
		return []Result{}, err
	}
	if listed := listedIMDb(doc.Selection); listed != imdb {
		if listed == "" {
			return []Result{}, errors.New("YIFY Subtitles returned a page without its movie's IMDb link")
		}
		return []Result{}, nil
	}
	results, seen := []Result{}, map[string]bool{}
	doc.Find("table.other-subs tbody tr").Each(func(_ int, row *goquery.Selection) {
		link := row.Find(`a[href*="/subtitles/"]`).First()
		slug := yifyDetail.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		language := yifyLanguageTag(row.Find(".sub-lang").First().Text())
		if slug == nil || seen[slug[1]] || language == "" || !slices.ContainsFunc(query.Languages, func(want string) bool {
			return languageMatches(language, want) || languageMatches(want, language)
		}) {
			return
		}
		hi := row.Find("span.hi-subtitle").Length() > 0
		if query.Verify && !hearingAllows(query.hearing, hi) {
			return
		}
		releases := yifyReleases(link)
		if len(releases) == 0 {
			return
		}
		seen[slug[1]] = true
		release := bestRelease(query.Video, releases)
		exact, matchedBy := namesMovie(query, release), matchTitle
		if exact {
			matchedBy = matchID
		}
		results = append(results, Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       imdb + "/" + slug[1],
			SubtitleID:   slug[1],
			Language:     language,
			HI:           hi,
			Rating:       float64(atoi(row.Find("td.rating-cell").First().Text())),
			Release:      truncate(release, maxTextRunes),
			MatchedBy:    matchedBy,
			verifiedOnly: !exact,
		})
	})
	exact := slices.ContainsFunc(results, func(r Result) bool {
		_, match := scoreRelease(query.Video, r, 0)
		return !r.verifiedOnly && match == matchRelease &&
			!query.blocked[r.ProviderID+"/"+r.FileID] && !conflicts(query, r.Release, r.FPS)
	})
	if !exact {
		results, err = verifyMovies(ctx, p.Download, query, results)
	}
	return results, err
}

// yifyLanguageTag maps a listed language name, such as "Farsi/Persian", to a tag; plain Portuguese is European.
func yifyLanguageTag(name string) string {
	key := strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "_")
	return cmp.Or(yifyLanguage[key], subsourceLanguage(key))
}

// yifyReleases keeps only movie releases from the link's list of names.
func yifyReleases(link *goquery.Selection) []string {
	link = link.Clone()
	link.Find("span.text-muted").Remove()
	link.Find("br").ReplaceWithHtml("\n")
	var releases []string
	for _, line := range strings.Split(link.Text(), "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if _, episode := library.ParseEpisode(line); !episode && line != "" && !slices.Contains(releases, line) {
			releases = append(releases, line)
		}
	}
	return releases
}

// page reads one site page with the Referer a browser would send; it is nil when the site has no such movie.
func (p *yify) page(ctx context.Context, route, referer string) (*goquery.Document, error) {
	api := *p.api
	api.headers = http.Header{"Accept": {"text/html,application/xhtml+xml"}, "Referer": {referer}}
	data, _, err := api.get(ctx, route, nil, searchBodyLimit)
	if err != nil || data == nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("YIFY Subtitles returned an unreadable page")
	}
	return doc, nil
}

// Download reads the subtitle's page, reached from its movie page, and fetches the ZIP archive its download button names.
func (p *yify) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := yifyFile.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a YIFY Subtitles subtitle ID is required", ErrInvalid)
	}
	route := "/subtitle/" + parts[2] + ".zip"
	if downloaded, ok := recentDownloads.recall(p.api.endpoint + route + "?"); ok {
		return downloaded, nil
	}
	detail := "/subtitles/" + parts[2]
	doc, err := p.page(ctx, detail, p.api.endpoint+"/movie-imdb/"+parts[1])
	if err != nil {
		return Downloaded{}, err
	}
	if sitePath(p.api.endpoint, doc.Find("a.download-subtitle[href]").First().AttrOr("href", "")) != route {
		return Downloaded{}, errors.New("YIFY Subtitles listed no download for this subtitle. It may have been removed")
	}
	api := *p.api
	api.headers = http.Header{"Referer": {p.api.endpoint + detail}}
	return siteArchive(ctx, &api, route, nil, false)
}

// Test reads a well-known movie's page and checks it lists subtitles.
func (p *yify) Test(ctx context.Context) (string, error) {
	doc, err := p.page(ctx, "/movie-imdb/tt0133093", p.api.endpoint+"/")
	if err != nil {
		return "", err
	}
	if doc == nil || listedIMDb(doc.Selection) != "tt0133093" || doc.Find(`table.other-subs a[href*="/subtitles/"]`).Length() == 0 {
		return "", errors.New("YIFY Subtitles returned no movie page; check the site URL")
	}
	return "Site reachable", nil
}
