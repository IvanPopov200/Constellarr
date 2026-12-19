package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	providerTypeSubsSab   = "subssabbz"
	providerTypeSubsunacs = "subsunacs"
)

// siteInterval keeps each public site to one request every ten seconds, across all providers pointing at it.
var siteInterval = 10 * time.Second

// releaseToken finds a dotted release name such as Film.2020.1080p.WEB-DL-GRP in an uploader's notes.
var releaseToken = regexp.MustCompile(`[\w\[\]()+-]+(?:\.[\w\[\]()+-]+){3,}`)

var htmlTag = regexp.MustCompile(`<[^>]*>`)

var htmlBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
var tooltipFormat = regexp.MustCompile(`(?mi)^[ \t]*Формат:[ \t]*\.?([a-z0-9]+)[ \t]*$`)

// htmlSite is a public subtitle site searched through its windows-1251 HTML form; every selector it needs lives here.
type htmlSite struct {
	name     string
	endpoint string
	search   string
	// languages pairs the BCP-47 base languages the site offers with its search form value.
	languages map[string]string
	form      func(title, year, language string) url.Values
	// check is the search form the Test expects on the home page.
	check     string
	row       string
	link      string
	tooltip   string
	marker    string
	fps       string
	downloads string
	// href captures the download ID from a result link; id validates a stored one.
	href     *regexp.Regexp
	id       *regexp.Regexp
	download func(id string) string
}

var htmlSites = map[string]htmlSite{
	providerTypeSubsSab: {
		name:      "Subs.sab.bz",
		endpoint:  "http://subs.sab.bz",
		search:    "/index.php",
		languages: map[string]string{"bg": "2", "en": "1"},
		form: func(title, year, language string) url.Values {
			return url.Values{"act": {"search"}, "movie": {title}, "select-language": {language}, "yr": {year}, "upldr": {""}, "release": {""}}
		},
		check:     "form#search",
		row:       "tr.subs-row",
		link:      "td.c2field a",
		tooltip:   "onmouseover",
		marker:    "Доп. инфо:",
		fps:       "td:nth-child(8)",
		downloads: "td:nth-child(11)",
		href:      regexp.MustCompile(`[?&]attach_id=(\d{1,18})$`),
		id:        regexp.MustCompile(`^\d{1,18}$`),
		download:  func(id string) string { return "/index.php?act=download&attach_id=" + id },
	},
	providerTypeSubsunacs: {
		name:      "Subsunacs",
		endpoint:  "https://subsunacs.net",
		search:    "/search.php",
		languages: map[string]string{"bg": "0", "en": "1"},
		form: func(title, year, language string) url.Values {
			return url.Values{"m": {title}, "l": {language}, "y": {year}, "c": {""}, "u": {""}, "g": {""}, "t": {"Submit"}, "action": {"   Търси   "}}
		},
		check:     `form[action="search.php"]`,
		row:       "table.resTable tbody tr",
		link:      "td.tdMovie a.tooltip",
		tooltip:   "title",
		marker:    "Инфо:",
		fps:       "td:nth-child(3)",
		downloads: "td:nth-child(7)",
		href:      regexp.MustCompile(`^/subtitles/([A-Za-z0-9_.-]{1,100}-\d{1,18})/$`),
		id:        regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}-\d{1,18}$`),
		download:  func(id string) string { return "/subtitles/" + id + "/" },
	},
}

type htmlProvider struct {
	id       string
	name     string
	site     htmlSite
	endpoint string
	client   *http.Client
	limiter  *rate.Limiter
}

func openHTMLSite(kind string) func(Provider, *http.Client) (provider, error) {
	return func(cfg Provider, client *http.Client) (provider, error) {
		site := htmlSites[kind]
		endpoint, err := providerEndpoint(cfg, site.endpoint)
		if err != nil {
			return nil, err
		}
		limiter, _ := accountLimiters.LoadOrStore(kind+"\x00"+endpoint, rate.NewLimiter(rate.Every(siteInterval), 1))
		return &htmlProvider{id: cfg.ID, name: cfg.Name, site: site, endpoint: endpoint, client: guardedClient(client), limiter: limiter.(*rate.Limiter)}, nil
	}
}

func (p *htmlProvider) ID() string   { return p.id }
func (p *htmlProvider) Name() string { return p.name }

// Search posts the site's form once per offered language: title and year for a movie, "Title 01 02" for an episode.
func (p *htmlProvider) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	languages := []string{}
	for _, language := range query.Languages {
		base := strings.ToLower(strings.Split(language, "-")[0])
		if _, ok := p.site.languages[base]; ok && !slices.Contains(languages, base) {
			languages = append(languages, base)
		}
	}
	if len(languages) == 0 {
		return []Result{}, nil
	}
	title, year := strings.TrimSpace(query.Query), ""
	if title == "" {
		return nil, fmt.Errorf("%w: %s searches need a video title", ErrInvalid, p.site.name)
	}
	if query.Type == KindEpisode && query.Season > 0 && query.Episode > 0 {
		title = fmt.Sprintf("%s %02d %02d", title, query.Season, query.Episode)
	} else if query.Type != KindEpisode && query.Year > 0 {
		year = strconv.Itoa(query.Year)
	}
	results := []Result{}
	for _, language := range languages {
		doc, err := p.page(ctx, p.site.search, p.site.form(title, year, p.site.languages[language]))
		if err != nil {
			return results, fmt.Errorf("search for %s: %w", language, err)
		}
		doc.Find(p.site.row).Each(func(_ int, row *goquery.Selection) {
			link := row.Find(p.site.link).First()
			match := p.site.href.FindStringSubmatch(link.AttrOr("href", ""))
			if match == nil {
				return
			}
			tooltip := tooltipText(link.AttrOr(p.site.tooltip, ""))
			var format Format
			if field := tooltipFormat.FindStringSubmatch(tooltip); field != nil {
				format = sidecarFormats["."+strings.ToLower(field[1])]
				if format == "" {
					return
				}
			}
			title := strings.TrimSpace(link.Text())
			release := cmp.Or(tooltipRelease(tooltip, p.site.marker), title)
			if _, ok := episodeRelease(query, []string{title, release}); !ok {
				return
			}
			fps, _ := strconv.ParseFloat(strings.TrimSpace(row.Find(p.site.fps).Text()), 64)
			downloads, _ := strconv.Atoi(strings.TrimSpace(row.Find(p.site.downloads).Text()))
			results = append(results, Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       match[1],
				SubtitleID:   match[1],
				Language:     language,
				Format:       string(format),
				FPS:          fps,
				Downloads:    downloads,
				Release:      truncate(release, maxTextRunes),
				MatchedBy:    matchTitle,
			})
		})
	}
	return results, nil
}

func tooltipText(tooltip string) string {
	tooltip, _, _ = strings.Cut(strings.ReplaceAll(tooltip, `\'`, "'"), "','")
	return html.UnescapeString(htmlTag.ReplaceAllString(htmlBreak.ReplaceAllString(tooltip, "\n"), ""))
}

// tooltipRelease reads the uploader's notes after marker, preferring a dotted release name over the first line.
func tooltipRelease(text, marker string) string {
	index := strings.LastIndex(text, marker)
	if index < 0 {
		return ""
	}
	text = text[index+len(marker):]
	if token := releaseToken.FindString(text); token != "" {
		return token
	}
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasSuffix(line, ":") {
			return line
		}
	}
	return ""
}

func (p *htmlProvider) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !p.site.id.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a %s subtitle ID is required", ErrInvalid, p.site.name)
	}
	data, header, err := p.fetch(ctx, p.site.download(fileID), nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if kind, _, _ := mime.ParseMediaType(header.Get("Content-Type")); kind == "text/html" {
		return Downloaded{}, fmt.Errorf("%s returned a web page instead of the subtitle; the file may have been removed", p.site.name)
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Test loads the home page and checks the search form is still there.
func (p *htmlProvider) Test(ctx context.Context) (string, error) {
	doc, err := p.page(ctx, "/", nil)
	if err != nil {
		return "", err
	}
	if doc.Find(p.site.check).Length() == 0 {
		return "", fmt.Errorf("%s answered without its search form; the site may have changed", p.site.name)
	}
	return "Search page reachable; no account needed", nil
}

func (p *htmlProvider) page(ctx context.Context, route string, form url.Values) (*goquery.Document, error) {
	data, _, err := p.fetch(ctx, route, form, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	decoded, err := charmap.Windows1251.NewDecoder().Bytes(data)
	if err != nil {
		return nil, fmt.Errorf("%s returned an unreadable page", p.site.name)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(decoded))
	if err != nil {
		return nil, fmt.Errorf("%s returned an unreadable page", p.site.name)
	}
	return doc, nil
}

// fetch sends one paced request, a windows-1251 form POST when form is set, and reports the outcome.
func (p *htmlProvider) fetch(ctx context.Context, route string, form url.Values, limit int) ([]byte, http.Header, error) {
	data, header, err := p.attempt(ctx, route, form, limit)
	operations.ReportProvider("subtitles", p.name, err)
	return data, header, err
}

func (p *htmlProvider) attempt(ctx context.Context, route string, form url.Values, limit int) ([]byte, http.Header, error) {
	if err := p.limiter.Wait(ctx); err != nil {
		return nil, nil, fmt.Errorf("%s request waited for its rate limit: %w", p.site.name, cmp.Or(ctx.Err(), context.DeadlineExceeded))
	}
	method, body := http.MethodGet, io.Reader(nil)
	if form != nil {
		encoder := encoding.ReplaceUnsupported(charmap.Windows1251.NewEncoder())
		encoded := url.Values{}
		for key, values := range form {
			for _, value := range values {
				value, _ = encoder.String(value)
				encoded.Add(key, value)
			}
		}
		method, body = http.MethodPost, strings.NewReader(encoded.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, p.endpoint+route, body)
	if err != nil {
		return nil, nil, fmt.Errorf("%s request could not be built", p.site.name)
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Referer", p.endpoint+"/")
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	response, err := p.client.Do(request)
	if err != nil {
		return nil, nil, sanitizeProviderError(ctx, p.site.name+" request failed", err)
	}
	defer response.Body.Close()
	switch {
	case response.Header.Get("Cf-Mitigated") == "challenge":
		return nil, nil, fmt.Errorf("%s answered with a browser challenge (HTTP %d); Constellarr does not bypass it", p.site.name, response.StatusCode)
	case response.StatusCode == http.StatusOK:
	case response.StatusCode == http.StatusTooManyRequests:
		return nil, nil, providerStatusError(p.site.name, response)
	default:
		return nil, nil, fmt.Errorf("%s request failed with HTTP %d", p.site.name, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil {
		return nil, nil, sanitizeProviderError(ctx, p.site.name+" request failed", err)
	}
	if len(data) > limit {
		return nil, nil, fmt.Errorf("%w: %s response exceeds %d bytes", ErrInvalid, p.site.name, limit)
	}
	return data, response.Header, nil
}
