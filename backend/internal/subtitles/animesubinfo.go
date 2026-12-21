package subtitles

import (
	"bytes"
	"cmp"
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

	"github.com/PuerkitoBio/goquery"
)

const (
	providerTypeAnimeSubInfo = "animesubinfo"
	animeSubInfoEndpoint     = "https://animesub.info"
	// animeSubInfoPages bounds the title list pages one episode search reads, one request each.
	animeSubInfoPages = 9
	// animeSubInfoDetails bounds the subtitle pages one search reads for file names, release notes and frame rates.
	animeSubInfoDetails = 3
)

// animeSubInfoInterval paces the public site per endpoint.
var animeSubInfoInterval = time.Second

var (
	animeSubInfoSlug  = `[a-z0-9]+(?:-[a-z0-9]+)*`
	animeSubInfoTitle = regexp.MustCompile(`^/anime/(` + animeSubInfoSlug + `)$`)
	animeSubInfoFile  = regexp.MustCompile(`^/anime/(` + animeSubInfoSlug + `)/napisy/(` + animeSubInfoSlug + `)/pobierz$`)
	animeSubInfoID    = regexp.MustCompile(`^(` + animeSubInfoSlug + `)/(` + animeSubInfoSlug + `)$`)
	animeSubInfoRoute = regexp.MustCompile(`^/(?:szukaj|anime/` + animeSubInfoSlug + `(?:/napisy/` + animeSubInfoSlug + `)?)$`)
	animeSubInfoLabel = regexp.MustCompile(`^(?:Odcinek ([1-9][0-9]{0,4})|Special)(?: |$)`)
	animeSubInfoCount = regexp.MustCompile(`([0-9]{1,9}) pobra`)
	animeSubInfoKind  = regexp.MustCompile(`^(.+?) \(\.([A-Za-z0-9]{2,4})\) · [0-9][0-9.,]* ?[KMG]?B$`)
	animeSubInfoFPS   = regexp.MustCompile(`(?i)\b([1-9][0-9](?:[.,][0-9]{1,3})?) ?fps\b`)
	animeSubInfoVideo = regexp.MustCompile(`(?i)"([^"/\\]{1,200}\.(?:mkv|mp4|avi|m2ts|ts|wmv|ogm))"`)
	animeSubInfoTags  = regexp.MustCompile(`^(?:\s*\[[^\]]*\])+\s*`)
)

// animeSubInfo reads AnimeSub.info's public search, title, subtitle and file pages for Polish anime subtitles.
type animeSubInfo struct {
	id   string
	name string
	api  *keyedAPI
}

type animeSubInfoRow struct {
	slug      string
	number    int
	downloads int
}

// animeSubInfoDetail is what a subtitle page states about its file.
type animeSubInfoDetail struct {
	heading, file, format, release string
	fps                            float64
}

func newAnimeSubInfo(cfg Provider, client *http.Client) (*animeSubInfo, error) {
	api, err := newKeyedAPI("AnimeSub.info", cfg, client, animeSubInfoEndpoint, "", "", animeSubInfoInterval)
	if err != nil {
		return nil, err
	}
	base, _ := url.Parse(api.endpoint)
	api.client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		// A file that answers with a redirect is not served to anonymous visitors; the status handler explains it.
		if animeSubInfoFile.MatchString(strings.TrimPrefix(via[0].URL.Path, base.Path)) {
			return http.ErrUseLastResponse
		}
		route, inside := strings.CutPrefix(next.URL.Path, base.Path)
		if len(via) >= maxProviderRedirects || !inside || next.URL.User != nil || !sameOrigin(via[0].URL, next.URL) || !animeSubInfoRoute.MatchString(route) {
			return fmt.Errorf("%w: refusing an AnimeSub.info redirect away from its search, title and subtitle pages", ErrUnsafe)
		}
		return nil
	}
	api.status = func(route string, response *http.Response) error {
		switch {
		case animeSubInfoFile.MatchString(route) && response.StatusCode >= 300 && response.StatusCode < 400:
			return errors.New("AnimeSub.info redirected instead of sending the subtitle file. Try again later")
		case response.StatusCode == http.StatusNotFound && route != "/szukaj":
			return fmt.Errorf("%w: AnimeSub.info no longer has this subtitle", ErrNotFound)
		}
		return statusOnlyError("AnimeSub.info", response)
	}
	return &animeSubInfo{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *animeSubInfo) ID() string   { return p.id }
func (p *animeSubInfo) Name() string { return p.name }

// Search finds the one listed film or TV series named like the title, its rows for the movie or the wanted
// episode and, for the most downloaded few, the subtitle page's file name, release notes and frame rate.
// The site numbers episodes from the series start, so only season 1 maps onto them.
func (p *animeSubInfo) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if title == "" || (episode && (query.Season != 1 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) ||
		!slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches("pl", want) }) {
		return []Result{}, nil
	}
	kind := "Film"
	if episode {
		kind = "Serial TV"
	}
	slug, err := p.find(ctx, title, kind)
	if err != nil || slug == "" {
		return []Result{}, err
	}
	doc, err := p.page(ctx, "/anime/"+slug, nil)
	if err != nil {
		return nil, err
	}
	typ := doc.Find("dt").FilterFunction(func(_ int, dt *goquery.Selection) bool { return animeSubInfoText(dt) == "Typ" }).First().Next()
	name := animeSubInfoText(doc.Find("main h1").First())
	if !sameName(name, title) || animeSubInfoText(typ) != kind {
		return []Result{}, nil
	}
	rows := []animeSubInfoRow{}
	if episode {
		rows, err = p.episodeRows(ctx, slug, doc, query.Episode)
		if err != nil {
			return nil, err
		}
	} else {
		rows = p.rows(doc, slug)
	}
	// A film lists itself as a special or as its only episode.
	rows = slices.DeleteFunc(rows, func(row animeSubInfoRow) bool {
		id := slug + "/" + row.slug
		return (episode && row.number != query.Episode) || (!episode && row.number > 1) || len(id) > maxFileIDBytes || query.blocked[p.id+"/"+id]
	})
	slices.SortStableFunc(rows, func(a, b animeSubInfoRow) int { return b.downloads - a.downloads })
	results := []Result{}
	for i, row := range rows[:min(len(rows), maxSearchResults)] {
		label := name + " Special"
		if row.number > 0 {
			label = fmt.Sprintf("%s Odcinek %d", name, row.number)
		}
		var detail animeSubInfoDetail
		if i < animeSubInfoDetails {
			detail, err = p.detail(ctx, slug, row.slug)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return results, err
			}
			if err != nil || !sameName(detail.heading, label) {
				continue
			}
		}
		results = append(results, p.result(query, slug, row, label, detail))
	}
	return results, nil
}

// result describes one row. Only a subtitle page naming a release of the exact movie title and year, or of the series
// and only the wanted episode, with a cut and frame rate the video agrees with, can download automatically.
func (p *animeSubInfo) result(query SearchQuery, slug string, row animeSubInfoRow, label string, detail animeSubInfoDetail) Result {
	id := slug + "/" + row.slug
	release := cmp.Or(detail.release, strings.TrimSuffix(detail.file, path.Ext(detail.file)), label)
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       id,
		SubtitleID:   id,
		Language:     "pl",
		Format:       detail.format,
		FPS:          detail.fps,
		HI:           hearingTag.MatchString(release),
		Downloads:    row.downloads,
		Release:      truncate(release, maxTextRunes),
		FileName:     truncate(cmp.Or(detail.file, row.slug), maxTextRunes),
		MatchedBy:    matchTitle,
		verifiedOnly: true,
	}
	if detail.release != "" {
		if exact, ok := subtitleCatIdentity(query, animeSubInfoTags.ReplaceAllString(detail.release, "")); ok && exact && !conflicts(query, detail.release, detail.fps) {
			result.MatchedBy, result.verifiedOnly = matchID, false
		}
	}
	return result
}

// find reads the first search page and returns the one listed title of the kind named like the title.
func (p *animeSubInfo) find(ctx context.Context, title, kind string) (string, error) {
	doc, err := p.page(ctx, "/szukaj", url.Values{"q": {title}})
	if err != nil {
		return "", err
	}
	found := []string{}
	doc.Find("main a[href]:has(h2)").Each(func(_ int, link *goquery.Selection) {
		parts := animeSubInfoTitle.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		listed := link.Find("*").Not("h2").FilterFunction(func(_ int, s *goquery.Selection) bool { return animeSubInfoText(s) == kind })
		if parts != nil && listed.Length() > 0 && sameName(animeSubInfoText(link.Find("h2").First()), title) && !slices.Contains(found, parts[1]) {
			found = append(found, parts[1])
		}
	})
	if len(found) != 1 {
		return "", nil
	}
	return found[0], nil
}

// rows reads a title page's subtitle rows, each labelled with its episode number or as a special.
func (p *animeSubInfo) rows(doc *goquery.Document, slug string) []animeSubInfoRow {
	rows := []animeSubInfoRow{}
	doc.Find("main a[href]").Each(func(_ int, link *goquery.Selection) {
		parts := animeSubInfoFile.FindStringSubmatch(sitePath(p.api.endpoint, link.AttrOr("href", "")))
		if parts == nil || parts[1] != slug || slices.ContainsFunc(rows, func(row animeSubInfoRow) bool { return row.slug == parts[2] }) {
			return
		}
		row := link.Parent()
		for i := 0; i < 4 && row.Length() > 0 && !animeSubInfoLabel.MatchString(animeSubInfoText(row)); i++ {
			row = row.Parent()
		}
		text := animeSubInfoText(row)
		label := animeSubInfoLabel.FindStringSubmatch(text)
		if label == nil || row.Find(`a[href$="/pobierz"]`).Length() != 1 {
			return
		}
		// Rows outside the detail budget must also link to the episode they name.
		prefix := "special-"
		if label[1] != "" {
			prefix = "odc-" + label[1] + "-"
		}
		if !strings.HasPrefix(parts[2], prefix) {
			return
		}
		item := animeSubInfoRow{slug: parts[2], number: atoi(label[1])}
		if count := animeSubInfoCount.FindStringSubmatch(text); count != nil {
			item.downloads = atoi(count[1])
		}
		rows = append(rows, item)
	})
	return rows
}

// episodeRows finds the wanted episode's rows in a title list sorted by episode, searching its pages by halves from
// the first, then reading the neighbouring page when the episode starts or ends a page.
func (p *animeSubInfo) episodeRows(ctx context.Context, slug string, first *goquery.Document, episode int) ([]animeSubInfoRow, error) {
	last := 1
	first.Find("main a[href]").Each(func(_ int, link *goquery.Selection) {
		if page := p.pageNumber(slug, link.AttrOr("href", "")); page > last {
			last = page
		}
	})
	pages := map[int][]animeSubInfoRow{1: p.rows(first, slug)}
	read := func(page int) ([]animeSubInfoRow, error) {
		if rows, ok := pages[page]; ok || len(pages) >= animeSubInfoPages {
			return rows, nil
		}
		doc, err := p.page(ctx, "/anime/"+slug, url.Values{"page": {strconv.Itoa(page)}})
		if err != nil {
			return nil, err
		}
		pages[page] = p.rows(doc, slug)
		return pages[page], nil
	}
	low, high, at := 1, last, 1
	for {
		rows, err := read(at)
		if err != nil {
			return nil, err
		}
		numbers := []int{}
		for _, row := range rows {
			if row.number > 0 {
				numbers = append(numbers, row.number)
			}
		}
		if len(numbers) == 0 {
			return nil, nil
		}
		switch {
		case episode < slices.Min(numbers):
			high = at - 1
		case episode > slices.Max(numbers):
			low = at + 1
		default:
			found := slices.Clone(rows)
			for _, near := range []int{at - 1, at + 1} {
				if near >= 1 && near <= last && (near < at && slices.Min(numbers) == episode || near > at && slices.Max(numbers) == episode) {
					more, err := read(near)
					if err != nil {
						return nil, err
					}
					found = append(found, more...)
				}
			}
			return found, nil
		}
		if low > high || len(pages) >= animeSubInfoPages {
			return nil, nil
		}
		at = (low + high) / 2
	}
}

// pageNumber reads a same-site link to a numbered page of the title list.
func (p *animeSubInfo) pageNumber(slug, href string) int {
	list, err := url.Parse(p.api.endpoint + "/anime/" + slug)
	if err != nil {
		return 0
	}
	link, err := list.Parse(strings.TrimSpace(href))
	if err != nil || !sameOrigin(list, link) || link.User != nil || link.Path != list.Path {
		return 0
	}
	query := link.Query()
	if len(query) != 1 || len(query["page"]) != 1 {
		return 0
	}
	return min(atoi(query.Get("page")), 10000)
}

// detail reads a subtitle page, which must link its own file. A release is the video file its notes name; a frame
// rate counts only when the notes state exactly one.
func (p *animeSubInfo) detail(ctx context.Context, slug, row string) (animeSubInfoDetail, error) {
	route := "/anime/" + slug + "/napisy/" + row
	doc, err := p.page(ctx, route, nil)
	if err != nil {
		return animeSubInfoDetail{}, err
	}
	links := doc.Find("main a[href]").FilterFunction(func(_ int, a *goquery.Selection) bool {
		return sitePath(p.api.endpoint, a.AttrOr("href", "")) == route+"/pobierz"
	})
	if links.Length() == 0 {
		return animeSubInfoDetail{}, fmt.Errorf("%w: AnimeSub.info no longer links this subtitle file", ErrNotFound)
	}
	detail := animeSubInfoDetail{heading: animeSubInfoText(doc.Find("main h1").First())}
	doc.Find("main p").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		kind := animeSubInfoKind.FindStringSubmatch(animeSubInfoText(s))
		if kind == nil {
			return true
		}
		// MicroDVD files are converted to SubRip on download.
		detail.format = strings.ToLower(kind[2])
		if strings.HasPrefix(kind[1], "MicroDVD") {
			detail.format = "srt"
		}
		if names := s.SiblingsFiltered("p"); names.Length() == 1 && !strings.ContainsAny(animeSubInfoText(names), `/\`) {
			detail.file = animeSubInfoText(names)
		}
		return false
	})
	notes := strings.Join(doc.Find("main p").FilterFunction(func(_ int, s *goquery.Selection) bool {
		return animeSubInfoText(s.PrevAll().Last()) == "Opis"
	}).Map(func(_ int, s *goquery.Selection) string { return animeSubInfoText(s) }), " ")
	if rates := animeSubInfoDistinct(animeSubInfoFPS.FindAllStringSubmatch(notes, -1)); len(rates) == 1 {
		detail.fps, _ = strconv.ParseFloat(strings.ReplaceAll(rates[0], ",", "."), 64)
	}
	if videos := animeSubInfoDistinct(animeSubInfoVideo.FindAllStringSubmatch(notes, -1)); len(videos) == 1 {
		detail.release = strings.TrimSuffix(videos[0], path.Ext(videos[0]))
	}
	return detail, nil
}

func animeSubInfoDistinct(matches [][]string) []string {
	values := []string{}
	for _, match := range matches {
		if !slices.Contains(values, match[1]) {
			values = append(values, match[1])
		}
	}
	return values
}

// Download rereads the subtitle page, which must still link the file, and fetches it. Frame-counted MicroDVD files
// become SubRip using the frame rate the page states. The ID holds the title and subtitle slugs, so a fresh process
// can rebuild both requests.
func (p *animeSubInfo) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := animeSubInfoID.FindStringSubmatch(fileID)
	if parts == nil || len(fileID) > maxFileIDBytes {
		return Downloaded{}, fmt.Errorf("%w: an AnimeSub.info subtitle ID is required", ErrInvalid)
	}
	detail, err := p.detail(ctx, parts[1], parts[2])
	if err != nil {
		return Downloaded{}, err
	}
	data, header, err := p.api.get(ctx, "/anime/"+parts[1]+"/napisy/"+parts[2]+"/pobierz", nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("AnimeSub.info returned a web page instead of the subtitle. The file may have been removed")
	}
	name := cmp.Or(attachmentName(header), detail.file, parts[2]+".srt")
	if archiveKind(data) != "" {
		return Downloaded{Data: data, FileName: truncate(name, maxTextRunes)}, nil
	}
	text, err := DecodeSubtitle(data, "pl")
	if err != nil {
		return Downloaded{}, err
	}
	converted, err := microDVDToSRT(text, detail.fps)
	switch {
	case errors.Is(err, errNoFrameRate):
		return Downloaded{}, fmt.Errorf("%w: this AnimeSub.info subtitle counts video frames and its page states no single frame rate", ErrInvalid)
	case err != nil:
		return Downloaded{}, fmt.Errorf("%w: AnimeSub.info returned a MicroDVD subtitle that could not be converted", ErrInvalid)
	case converted != nil:
		text, name = converted, strings.TrimSuffix(name, path.Ext(name))+".srt"
	}
	return Downloaded{Data: text, FileName: truncate(name, maxTextRunes)}, nil
}

// Test searches a well-known title and needs one listed title.
func (p *animeSubInfo) Test(ctx context.Context) (string, error) {
	doc, err := p.page(ctx, "/szukaj", url.Values{"q": {"Naruto"}})
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(doc.Find("main a[href]:has(h2)").Map(func(_ int, a *goquery.Selection) string {
		return sitePath(p.api.endpoint, a.AttrOr("href", ""))
	}), animeSubInfoTitle.MatchString) {
		return "", errors.New("AnimeSub.info returned no search results; check the site URL")
	}
	return "Site reachable", nil
}

func (p *animeSubInfo) page(ctx context.Context, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("AnimeSub.info returned an unreadable page")
	}
	return doc, nil
}

func animeSubInfoText(s *goquery.Selection) string {
	return strings.Join(strings.Fields(s.Text()), " ")
}
