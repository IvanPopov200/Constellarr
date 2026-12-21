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
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeSubf2m = "subf2m"
	subf2mEndpoint     = "https://subf2m.co"
	// subf2mCDN is the one file host the default site redirects its downloads to.
	subf2mCDN = "isubcdn.com"
	// subf2mTitles bounds the title pages one search reads, since the site can list the same title more than once.
	subf2mTitles = 3
)

// subf2mInterval paces the public site per endpoint.
var subf2mInterval = time.Second

var (
	subf2mTitle    = regexp.MustCompile(`^/subtitles/([A-Za-z0-9][A-Za-z0-9_-]{0,99})$`)
	subf2mFile     = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_-]{0,99})/([a-z_-]{2,32})/([1-9][0-9]{0,9})$`)
	subf2mDownload = regexp.MustCompile(`^/subtitles/[A-Za-z0-9][A-Za-z0-9_-]{0,99}/[a-z_-]{2,32}/[1-9][0-9]{0,9}/download$`)
	subf2mMovie    = regexp.MustCompile(`^(.+?)\s*\((\d{4})\)$`)
	subf2mSeason   = regexp.MustCompile(`(?i)^(.+?)\s+-\s+(?:([a-z]+)\s+season|season\s+(\d{1,2}))(?:\s*\(\d{4}\))?$`)
)

var subf2mOrdinals = []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth",
	"eleventh", "twelfth", "thirteenth", "fourteenth", "fifteenth", "sixteenth", "seventeenth", "eighteenth", "nineteenth", "twentieth"}

// subf2mLanguages pairs language tags with the site's language paths, spelled as the site spells them.
var subf2mLanguages = []pipocasLanguage{
	{"en", "english"}, {"fa", "farsi_persian"}, {"ar", "arabic"}, {"sq", "albanian"}, {"bn", "bengali"}, {"pt-BR", "brazillian-portuguese"},
	{"bg", "bulgarian"}, {"my", "burmese"}, {"zh", "chinese-bg-code"}, {"hr", "croatian"}, {"cs", "czech"}, {"da", "danish"},
	{"nl", "dutch"}, {"et", "estonian"}, {"fi", "finnish"}, {"fr", "french"}, {"de", "german"}, {"el", "greek"}, {"he", "hebrew"},
	{"hu", "hungarian"}, {"is", "icelandic"}, {"id", "indonesian"}, {"it", "italian"}, {"ja", "japanese"}, {"ko", "korean"},
	{"ku", "kurdish"}, {"lv", "latvian"}, {"lt", "lithuanian"}, {"mk", "macedonian"}, {"ms", "malay"}, {"ml", "malayalam"},
	{"mn", "mongolian"}, {"no", "norwegian"}, {"pl", "polish"}, {"pt-PT", "portuguese"}, {"ro", "romanian"}, {"ru", "russian"},
	{"sr", "serbian"}, {"sk", "slovak"}, {"sl", "slovenian"}, {"es", "spanish"}, {"sv", "swedish"}, {"th", "thai"},
	{"tr", "turkish"}, {"uk", "ukranian"}, {"ur", "urdu"}, {"vi", "vietnamese"},
}

// subf2m reads the public title search and language pages of Subf2m, movie and TV subtitles in many languages.
type subf2m struct {
	id   string
	name string
	api  *keyedAPI
}

type subf2mRow struct {
	file     string
	releases []string
	note     string
}

func newSubf2m(cfg Provider, client *http.Client) (*subf2m, error) {
	api, err := newKeyedAPI("Subf2m", cfg, client, subf2mEndpoint, "", "", subf2mInterval)
	if err != nil {
		return nil, err
	}
	// Only a file download on the default site may leave it, and only for its file host.
	api.client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		cdn := api.endpoint == subf2mEndpoint && subf2mDownload.MatchString(via[0].URL.Path) && next.URL.Scheme == "https" &&
			strings.EqualFold(next.URL.Host, subf2mCDN) && next.URL.User == nil
		if len(via) >= maxProviderRedirects || (!sameOrigin(via[0].URL, next.URL) && !cdn) {
			return fmt.Errorf("%w: refusing a provider redirect to another site", ErrUnsafe)
		}
		return nil
	}
	// A title without subtitles in a language, or a removed subtitle, answers HTTP 404.
	api.status = func(route string, response *http.Response) error {
		if response.StatusCode == http.StatusNotFound && route != "/subtitles/searchbytitle" {
			if subf2mDownload.MatchString(route) || subf2mFile.MatchString(strings.TrimPrefix(route, "/subtitles/")) {
				return fmt.Errorf("%w: Subf2m no longer has this subtitle", ErrNotFound)
			}
			return nil
		}
		return providerStatusError("Subf2m", response)
	}
	return &subf2m{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subf2m) ID() string   { return p.id }
func (p *subf2m) Name() string { return p.name }

// Search finds the movie's title and year, or the series season's title, then reads each wanted language page of the
// first listed title with that language. Only a page whose IMDb link names the wanted title can lead to automatic
// downloads; a page naming another IMDb title is skipped.
func (p *subf2m) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	languages := subf2mWanted(query.Languages)
	if title == "" || len(languages) == 0 || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) {
		return []Result{}, nil
	}
	slugs, err := p.titles(ctx, title, func(label string) bool { return subf2mListed(query, label) })
	if err != nil {
		return nil, err
	}
	want := wantedIMDb(query)
	results, manual, seen := []Result{}, []Result{}, map[string]bool{}
	found := map[string]bool{}
	for _, slug := range slugs {
		for _, language := range languages {
			if found[language.code] {
				continue
			}
			rows, imdb, err := p.rows(ctx, slug, language.site)
			if err != nil {
				return append(results, manual...), err
			}
			if strings.Contains(imdb, " ") || (want != "" && imdb != "" && imdb != want) {
				break
			}
			for _, row := range rows {
				result, ok := p.result(query, row, language.code, want != "" && imdb == want)
				if !ok || seen[row.file] || (query.Verify && result.Forced) {
					continue
				}
				seen[row.file] = true
				found[language.code] = want == "" || imdb == want
				if want != "" && imdb == want {
					results = append(results, result)
				} else {
					manual = append(manual, result)
				}
			}
		}
	}
	// An identified row naming the video's release needs no archive download.
	exact := slices.ContainsFunc(results, func(r Result) bool {
		_, match := scoreRelease(query.Video, r, 0)
		return !r.verifiedOnly && match == matchRelease && hearingAllows(query.hearing, r.HI) &&
			!query.blocked[r.ProviderID+"/"+r.FileID] && !conflicts(query, r.Release, r.FPS)
	})
	if episode {
		results, err = verifyPacks(ctx, p, query, results)
	} else if !exact {
		results, err = verifyMovies(ctx, p.Download, query, results)
	}
	return append(results, manual...), err
}

// subf2mWanted lists the site languages for the wanted tags in their order; a plain "pt" means European Portuguese.
func subf2mWanted(wanted []string) []pipocasLanguage {
	languages := []pipocasLanguage{}
	for _, want := range wanted {
		if strings.EqualFold(want, "pt") {
			want = "pt-PT"
		}
		for _, language := range subf2mLanguages {
			if strings.EqualFold(language.code, want) && !slices.Contains(languages, language) {
				languages = append(languages, language)
			}
		}
	}
	return languages
}

// subf2mListed accepts a listed title of the exact movie title and year, or of the exact series and season, such as
// "Series - First Season (2008)" or "Series - Season 1 (2008)". A season's year is its own, so it is not compared.
func subf2mListed(query SearchQuery, label string) bool {
	season := subf2mSeason.FindStringSubmatch(label)
	if query.Type != KindEpisode {
		movie := subf2mMovie.FindStringSubmatch(label)
		return season == nil && movie != nil && sameName(movie[1], query.Query) && (query.Year <= 0 || atoi(movie[2]) == query.Year)
	}
	if season == nil || !sameName(season[1], query.Query) {
		return false
	}
	number := atoi(season[3])
	if index := slices.Index(subf2mOrdinals, strings.ToLower(season[2])); index >= 0 {
		number = index + 1
	}
	return number == query.Season
}

// result reads a release row. An episode row whose releases name only other seasons, episodes or series is left
// out; one naming only the wanted episode is exact, and any other is a pack only its archive can confirm. A movie
// row whose releases all name episodes is left out, and one without releases needs its archive checked.
func (p *subf2m) result(query SearchQuery, row subf2mRow, language string, identified bool) (Result, bool) {
	releases, exact := []string{}, len(row.releases) > 0
	for _, release := range row.releases {
		identity, parsed := library.ParseEpisode(release)
		if query.Type != KindEpisode {
			if !parsed {
				releases = append(releases, release)
			}
			continue
		}
		if parsed && (episodeReleaseConflict(query, identity) || (identity.Title != "" && !sameName(identity.Title, query.Query))) {
			continue
		}
		releases = append(releases, release)
		exact = exact && parsed && !identity.Pack && slices.Equal(identity.Numbers, []int{query.Episode})
	}
	if len(row.releases) > 0 && len(releases) == 0 {
		return Result{}, false
	}
	exact = exact && len(releases) == len(row.releases)
	release := bestRelease(query.Video, releases)
	if query.Type == KindMovie {
		exact = exact && namesMovie(query, release)
	}
	text := strings.Join(append(releases, row.note), "\n")
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       row.file,
		SubtitleID:   row.file,
		Language:     language,
		HI:           hearingTag.MatchString(text),
		Forced:       legendasForced.MatchString(text),
		Release:      truncate(cmp.Or(release, row.note), maxTextRunes),
		MatchedBy:    matchID,
	}
	if query.Type == KindEpisode && !exact {
		result.FileID += packSuffix
	}
	if !identified || !exact {
		result.MatchedBy, result.verifiedOnly = matchTitle, true
	}
	return result, true
}

// titles reads the search results and returns the accepted title paths in the site's order, at most subf2mTitles.
func (p *subf2m) titles(ctx context.Context, title string, accept func(string) bool) ([]string, error) {
	doc, err := p.page(ctx, "/subtitles/searchbytitle", url.Values{"query": {title}, "l": {""}})
	if err != nil {
		return nil, err
	}
	slugs := []string{}
	doc.Find("li div.title a[href]").EachWithBreak(func(_ int, link *goquery.Selection) bool {
		slug := subf2mTitle.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		if slug != nil && !slices.Contains(slugs, slug[1]) && accept(strings.Join(strings.Fields(link.Text()), " ")) {
			slugs = append(slugs, slug[1])
		}
		return len(slugs) < subf2mTitles
	})
	return slugs, nil
}

// rows reads a title's language page: its IMDb link and each row whose download link is for this title and language.
// The language comes from the link, since a language page can also list other languages.
func (p *subf2m) rows(ctx context.Context, slug, language string) ([]subf2mRow, string, error) {
	doc, err := p.page(ctx, "/subtitles/"+slug+"/"+language, nil)
	if err != nil {
		return nil, "", err
	}
	rows := []subf2mRow{}
	doc.Find("li.item").Each(func(_ int, item *goquery.Selection) {
		file, _ := strings.CutPrefix(sitePath(p.api.endpoint, item.Find("a.download.icon-download[href]").First().AttrOr("href", "")), "/subtitles/")
		parts := subf2mFile.FindStringSubmatch(file)
		if parts == nil || parts[1] != slug || parts[2] != language || len(file)+len(packSuffix) > maxFileIDBytes {
			return
		}
		row := subf2mRow{file: file, note: strings.Join(strings.Fields(item.Find("div.comment-col p").First().Text()), " ")}
		item.Find("ul.scrolllist li").Each(func(_ int, release *goquery.Selection) {
			if text := strings.Join(strings.Fields(release.Text()), " "); text != "" && !slices.Contains(row.releases, text) {
				row.releases = append(row.releases, text)
			}
		})
		rows = append(rows, row)
	})
	return rows, listedIMDb(doc.Find("div.header h2")), nil
}

func (p *subf2m) page(ctx context.Context, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Subf2m returned an unreadable page")
	}
	return doc, nil
}

// Download reads the subtitle page's download link, which must be the page's own download route, and fetches the
// archive. The ID holds only the title, language and number, so a fresh process can rebuild every request.
func (p *subf2m) Download(ctx context.Context, fileID string) (Downloaded, error) {
	file, pack := strings.CutSuffix(fileID, packSuffix)
	parts := subf2mFile.FindStringSubmatch(file)
	if parts == nil || len(fileID) > maxFileIDBytes || !slices.ContainsFunc(subf2mLanguages, func(l pipocasLanguage) bool { return l.site == parts[2] }) {
		return Downloaded{}, fmt.Errorf("%w: a Subf2m subtitle ID is required", ErrInvalid)
	}
	doc, err := p.page(ctx, "/subtitles/"+file, nil)
	if err != nil {
		return Downloaded{}, err
	}
	route := "/subtitles/" + file + "/download"
	if sitePath(p.api.endpoint, doc.Find("a#downloadButton[href]").First().AttrOr("href", "")) != route {
		return Downloaded{}, errors.New("Subf2m listed no download for this subtitle. It may have been removed")
	}
	return siteArchive(ctx, p.api, route, nil, pack)
}

// Test searches a well-known title and checks the site lists it.
func (p *subf2m) Test(ctx context.Context) (string, error) {
	slugs, err := p.titles(ctx, "The Matrix", func(string) bool { return true })
	if err != nil {
		return "", err
	}
	if len(slugs) == 0 {
		return "", errors.New("Subf2m returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
