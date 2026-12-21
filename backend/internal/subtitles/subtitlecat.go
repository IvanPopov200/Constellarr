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
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeSubtitleCat = "subtitlecat"
	subtitleCatEndpoint     = "https://www.subtitlecat.com"
	// subtitleCatPages bounds the release pages one search reads, one request each.
	subtitleCatPages = 5
)

// subtitleCatInterval paces the public site per endpoint.
var subtitleCatInterval = time.Second

var (
	subtitleCatPage   = regexp.MustCompile(`^/subs/([1-9][0-9]{0,9})/([\p{L}\p{N}][^/\\?#%\x00-\x1f\x7f]{0,123})\.html$`)
	subtitleCatID     = regexp.MustCompile(`^([1-9][0-9]{0,9})/([\p{L}\p{N}][^/\\?#%\x00-\x1f\x7f]{0,123})/([a-z]{2,3}(?:-[A-Za-z0-9]{2,4})?)$`)
	subtitleCatFile   = regexp.MustCompile(`^/subs/[1-9][0-9]{0,9}/`)
	subtitleCatSource = regexp.MustCompile(`(?i)\(translated from ([^)]+)\)`)
	subtitleCatCount  = regexp.MustCompile(`(?i)(\d{1,9})\s+downloads?`)
)

// subtitleCat reads the public search and release pages of SubtitleCat, which machine translates each uploaded
// subtitle into many languages. Only the uploaded language is an original; translations are opt-in and manual.
type subtitleCat struct {
	id          string
	name        string
	api         *keyedAPI
	translation bool
}

type subtitleCatRow struct {
	page, name, release, source string
	exact                       bool
	downloads                   int
}

func newSubtitleCat(cfg Provider, client *http.Client) (*subtitleCat, error) {
	translations := strings.ToLower(strings.TrimSpace(cfg.Settings["machineTranslations"]))
	if translations != "" && translations != "exclude" && translations != "include" {
		return nil, fmt.Errorf("%w: SubtitleCat machine translations must be include or exclude", ErrInvalid)
	}
	api, err := newKeyedAPI("SubtitleCat", cfg, client, subtitleCatEndpoint, "", "", subtitleCatInterval)
	if err != nil {
		return nil, err
	}
	// The site may move a file to another numeric folder, but not change the release or language.
	api.client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		_, original := subtitleCatSplit(sitePath(api.endpoint, via[0].URL.String()))
		_, target := subtitleCatSplit(sitePath(api.endpoint, next.URL.String()))
		if len(via) >= maxProviderRedirects || original == "" || target != original {
			return fmt.Errorf("%w: refusing a redirect away from the requested SubtitleCat release or file", ErrUnsafe)
		}
		return nil
	}
	api.status = func(route string, response *http.Response) error {
		if response.StatusCode == http.StatusNotFound && route != "/index.php" {
			return fmt.Errorf("%w: SubtitleCat no longer has this subtitle", ErrNotFound)
		}
		return providerStatusError("SubtitleCat", response)
	}
	return &subtitleCat{id: cfg.ID, name: cfg.Name, api: api, translation: translations == "include"}, nil
}

func (p *subtitleCat) ID() string   { return p.id }
func (p *subtitleCat) Name() string { return p.name }

// Search reads the listed releases for "Title Year" or "Series S01E02", keeps those naming the wanted title and, by
// default, uploaded in a wanted language, then reads at most subtitleCatPages release pages, best candidates first.
func (p *subtitleCat) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if title == "" || len(query.Languages) == 0 || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) {
		return []Result{}, nil
	}
	terms := title
	if episode {
		terms += fmt.Sprintf(" S%02dE%02d", query.Season, query.Episode)
	} else if query.Year > 0 {
		terms += " " + strconv.Itoa(query.Year)
	}
	rows, err := p.rows(ctx, terms, query)
	if err != nil {
		return nil, err
	}
	uploaded := func(row subtitleCatRow) bool {
		return slices.ContainsFunc(query.Languages, func(want string) bool { return subtitleCatNamed(row.source, want) })
	}
	if !p.translation {
		rows = slices.DeleteFunc(rows, func(row subtitleCatRow) bool { return !uploaded(row) })
	}
	// Releases uploaded in a wanted language come first, exact ones first, then those agreeing most with the video.
	rank := func(row subtitleCatRow) int {
		score, _ := scoreRelease(query.Video, Result{Release: row.release}, 0)
		if row.exact {
			score += 100
		}
		if uploaded(row) {
			score += 200
		}
		return score
	}
	slices.SortStableFunc(rows, func(a, b subtitleCatRow) int { return rank(b) - rank(a) })
	results := []Result{}
	for _, row := range rows[:min(len(rows), subtitleCatPages)] {
		links, err := p.links(ctx, row.page, row.name)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return results, err
		}
		for _, code := range links {
			if result, ok := p.result(query, row, code, links); ok {
				results = append(results, result)
			}
		}
	}
	return results, nil
}

// result describes one language of a release. The uploaded language, known from the listing and matched by exactly
// one link, is the original; an exact original agreeing with the video's cut can download automatically.
func (p *subtitleCat) result(query SearchQuery, row subtitleCatRow, code string, links []string) (Result, bool) {
	tag, ok := NormalizeLanguage(code)
	if !ok || !slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(tag, want) }) {
		return Result{}, false
	}
	original := subtitleCatNamed(row.source, tag) && !slices.ContainsFunc(links, func(other string) bool {
		canonical, valid := NormalizeLanguage(other)
		return other != code && valid && languageBase(canonical) == languageBase(tag)
	})
	if !original && !p.translation {
		return Result{}, false
	}
	release := row.release
	if !original {
		release += " [machine translated from " + cmp.Or(row.source, "an unknown language") + "]"
	}
	id := row.page + "/" + row.name + "/" + code
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       id,
		SubtitleID:   id,
		Language:     tag,
		Format:       "srt",
		HI:           hearingTag.MatchString(row.release),
		Forced:       legendasForced.MatchString(row.release),
		Downloads:    row.downloads,
		Release:      truncate(release, maxTextRunes),
		FileName:     truncate(row.name+"-"+code+".srt", maxTextRunes),
		MatchedBy:    matchID,
	}
	if len(result.FileID) > maxFileIDBytes {
		return Result{}, false
	}
	if !original || !row.exact || conflicts(query, row.release, 0) {
		result.MatchedBy, result.verifiedOnly = matchTitle, true
	}
	return result, true
}

// subtitleCatNamed reports a listed upload language, an English name such as "English", naming the language tag.
func subtitleCatNamed(source, tag string) bool {
	base, err := language.Parse(languageBase(tag))
	return source != "" && err == nil && strings.EqualFold(display.English.Languages().Name(base), source)
}

func languageBase(tag string) string {
	base, _, _ := strings.Cut(strings.ToLower(tag), "-")
	return base
}

// rows reads the search results, keeping releases that name the wanted title; the site can list unrelated uploads.
func (p *subtitleCat) rows(ctx context.Context, terms string, query SearchQuery) ([]subtitleCatRow, error) {
	doc, err := p.page(ctx, "/index.php", url.Values{"search": {terms}})
	if err != nil {
		return nil, err
	}
	rows := []subtitleCatRow{}
	seen := map[string]bool{}
	doc.Find("table.sub-table tbody tr").Each(func(_ int, tr *goquery.Selection) {
		link := tr.Find("a[href]").First()
		href := strings.TrimSpace(link.AttrOr("href", ""))
		if strings.HasPrefix(href, "subs/") {
			href = p.api.endpoint + "/" + href
		}
		route := sitePath(p.api.endpoint, href)
		parts := subtitleCatPage.FindStringSubmatch(route)
		release := strings.Join(strings.Fields(link.Text()), " ")
		if parts == nil || seen[route] || len(parts[1]+"/"+parts[2]+"/en") > maxFileIDBytes || !sameName(release, parts[2]) {
			return
		}
		exact, ok := subtitleCatIdentity(query, release)
		if !ok {
			return
		}
		seen[route] = true
		row := subtitleCatRow{page: parts[1], name: parts[2], release: release, exact: exact}
		if source := subtitleCatSource.FindStringSubmatch(link.Closest("td").Text()); source != nil {
			row.source = strings.Join(strings.Fields(source[1]), " ")
		}
		if count := subtitleCatCount.FindStringSubmatch(strings.Join(strings.Fields(tr.Text()), " ")); count != nil {
			row.downloads = atoi(count[1])
		}
		rows = append(rows, row)
	})
	return rows, nil
}

// subtitleCatIdentity accepts a release naming the movie's title, with its year when one follows, or the series and
// the wanted episode. It is exact only for the title and year, or the series and that single episode.
func subtitleCatIdentity(query SearchQuery, release string) (exact, ok bool) {
	identity, parsed := library.ParseEpisode(release)
	if query.Type == KindEpisode {
		if !parsed || !sameName(identity.Title, query.Query) || episodeReleaseConflict(query, identity) {
			return false, false
		}
		return !identity.Pack && slices.Equal(identity.Numbers, []int{query.Episode}), true
	}
	words, title := nameWords(release), nameWords(query.Query)
	if parsed || len(title) == 0 || len(words) < len(title) || !slices.Equal(words[:len(title)], title) {
		return false, false
	}
	tail := words[len(title):]
	if query.Year <= 0 || len(tail) == 0 {
		return false, true
	}
	year := strconv.Itoa(query.Year)
	if tail[0] == year {
		return true, true
	}
	// A sequel can have a number after the title or a different year after its subtitle.
	return false, atoi(tail[0]) == 0 && !slices.ContainsFunc(tail, func(word string) bool {
		return word != year && yearToken.MatchString(word)
	})
}

// links reads a release page and returns the language codes whose download link is this release's file route.
// The file's numeric folder can differ from the page's, even for the uploaded language.
func (p *subtitleCat) links(ctx context.Context, page, name string) ([]string, error) {
	doc, err := p.page(ctx, "/subs/"+page+"/"+url.PathEscape(name)+".html", nil)
	if err != nil {
		return nil, err
	}
	codes := []string{}
	doc.Find("div.sub-single a[id^='download_']").Each(func(_ int, link *goquery.Selection) {
		code := strings.TrimPrefix(link.AttrOr("id", ""), "download_")
		_, file := subtitleCatSplit(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		if subtitleCatID.MatchString(page+"/"+name+"/"+code) && file == name+"-"+code+".srt" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	})
	return codes, nil
}

func (p *subtitleCat) page(ctx context.Context, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("SubtitleCat returned an unreadable page")
	}
	return doc, nil
}

// Download rereads the release page, whose link for the ID's language must be that release's file route on the
// configured site, and fetches the subtitle. The ID holds the page number, release name and language, so a fresh
// process can rebuild every request.
func (p *subtitleCat) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := subtitleCatID.FindStringSubmatch(fileID)
	if parts == nil || len(fileID) > maxFileIDBytes {
		return Downloaded{}, fmt.Errorf("%w: a SubtitleCat subtitle ID is required", ErrInvalid)
	}
	doc, err := p.page(ctx, "/subs/"+parts[1]+"/"+url.PathEscape(parts[2])+".html", nil)
	if err != nil {
		return Downloaded{}, err
	}
	folder, file := subtitleCatSplit(sitePath(p.api.endpoint, doc.Find("div.sub-single a#download_"+parts[3]+"[href]").First().AttrOr("href", "")))
	if file != parts[2]+"-"+parts[3]+".srt" {
		return Downloaded{}, fmt.Errorf("%w: SubtitleCat no longer lists this subtitle", ErrNotFound)
	}
	data, header, err := p.api.get(ctx, folder+url.PathEscape(file), nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("SubtitleCat returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: truncate(file, maxTextRunes)}, nil
}

// subtitleCatSplit splits a file route into its numeric folder and the file name, or returns empty strings.
func subtitleCatSplit(route string) (folder, file string) {
	folder = subtitleCatFile.FindString(route)
	if folder == "" {
		return "", ""
	}
	return folder, route[len(folder):]
}

// Test searches a well-known title and needs one listed release.
func (p *subtitleCat) Test(ctx context.Context) (string, error) {
	rows, err := p.rows(ctx, "The Matrix 1999", SearchQuery{Type: KindMovie, Query: "The Matrix", Year: 1999})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", errors.New("SubtitleCat returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
