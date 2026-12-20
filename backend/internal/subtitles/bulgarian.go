package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const (
	providerTypeSubsSab   = "subssabbz"
	providerTypeSubsunacs = "subsunacs"
	// maxArchiveChecks bounds the archives one unattended search downloads to read their file names.
	maxArchiveChecks   = 2
	maxRecentDownloads = 8
	recentDownloadTTL  = 15 * time.Minute
)

// siteInterval keeps each public site to one request every ten seconds, across all providers pointing at it.
var siteInterval = 10 * time.Second

// releaseToken finds a dotted release name such as Film.2020.1080p.WEB-DL-GRP in an uploader's notes.
var releaseToken = regexp.MustCompile(`[\w\[\]()+-]+(?:\.[\w\[\]()+-]+){3,}`)

var htmlTag = regexp.MustCompile(`<[^>]*>`)

var htmlBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
var imdbLink = regexp.MustCompile(`(?i)^(?:https?:)?//(?:www\.)?imdb\.com/title/(tt\d{7,10})(?:[/?#]|$)`)
var listingYear = regexp.MustCompile(`\((\d{4})\)`)
var nonAlphanumeric = regexp.MustCompile(`[^\p{L}\p{N}]+`)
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
// A row is verified for unattended download by a matching IMDb link, notes naming exactly the video's release,
// or, for a few ambiguous rows when query.Verify is set, an archive member named exactly like the video file.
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
	wantIMDb := query.IMDbID
	if query.Type == KindEpisode {
		wantIMDb = query.ParentIMDbID
	}
	// Generic names such as Film.2020.1080p can belong to any release, so only a named group makes a file name evidence.
	distinctive := query.VideoName != "" && query.Video.Group != ""
	results, unclear := []Result{}, []int{}
	verified := false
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
			imdb := ""
			if found := imdbLink.FindStringSubmatch(row.Find(`a[href*="imdb.com/title/"]`).AttrOr("href", "")); found != nil {
				imdb = strings.ToLower(found[1])
			}
			if imdb != "" && wantIMDb != "" && imdb != strings.ToLower(wantIMDb) {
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
			notes := tooltipNotes(tooltip, p.site.marker)
			if _, ok := episodeRelease(query, []string{title}); !ok {
				return
			}
			releases := releaseToken.FindAllString(notes, -1)
			release, ok := episodeRelease(query, releases)
			if len(releases) == 0 {
				release, ok = episodeRelease(query, []string{cmp.Or(firstNote(notes), title)})
			}
			if !ok {
				return
			}
			fps, _ := strconv.ParseFloat(strings.TrimSpace(row.Find(p.site.fps).Text()), 64)
			downloads, _ := strconv.Atoi(strings.TrimSpace(row.Find(p.site.downloads).Text()))
			result := Result{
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
				verifiedOnly: true,
			}
			exact, pack := listed(query, title, link.Parent().Text())
			if (exact || pack) && !conflicts(query, release, fps) {
				check := query.Verify && distinctive && !query.blocked[p.id+"/"+result.FileID]
				byName := exact && distinctive && len(releases) > 0 && !slices.ContainsFunc(releases, func(name string) bool { return !sameName(name, query.VideoName) })
				if byName || (exact && imdb != "" && wantIMDb != "") {
					result.MatchedBy = matchID
				}
				ambiguous := pack || len(releases) != 1
				if check && byName && query.hearing != HearingRequire {
					verified = true
				} else if check && (ambiguous || byName) && (result.MatchedBy != matchID || query.hearing == HearingRequire) {
					unclear = append(unclear, len(results))
				}
			}
			results = append(results, result)
		})
	}
	// Unattended searches verify a single language at a time.
	for _, i := range unclear[:min(len(unclear), maxArchiveChecks)] {
		if verified || ctx.Err() != nil {
			break
		}
		member, err := p.matchingMember(ctx, query, results[i])
		if errors.Is(err, ErrRateLimited) {
			return results, err
		}
		if member.name != "" {
			name, track := subtitleParts(query.VideoName+".mkv", member.name)
			result := &results[i]
			result.HI = track.HI || track.Language == "sdh"
			result.MatchedBy, result.member, result.FileName = matchID, member.name, truncate(member.name, maxTextRunes)
			result.Release, result.Format = truncate(name, maxTextRunes), string(sidecarFormats[strings.ToLower(path.Ext(member.name))])
			break
		}
	}
	return results, nil
}

// listed reports whether a row names the searched title with its year, or its season and episode; a season pack can only be checked by its archive.
func listed(query SearchQuery, title, cell string) (exact, pack bool) {
	name := title
	if query.Type == KindEpisode {
		identity, ok := library.ParseEpisode(title)
		index := strings.LastIndex(title, " - ")
		if !ok || index < 0 || identity.Season != query.Season || query.Episode == 0 {
			return false, false
		}
		name = title[:index]
		exact, pack = len(identity.Numbers) == 1 && identity.Numbers[0] == query.Episode, identity.Pack
	} else {
		year := listingYear.FindStringSubmatch(cell)
		exact = query.Year > 0 && year != nil && year[1] == strconv.Itoa(query.Year)
	}
	if !slices.ContainsFunc(strings.Split(name, " / "), func(part string) bool { return sameName(part, query.Query) }) {
		return false, false
	}
	return exact, pack
}

// conflicts reports a release or frame rate whose timing cannot fit the video, such as another cut.
func conflicts(query SearchQuery, release string, fps float64) bool {
	return quality.Parse(release).Edition != query.Video.Edition || (query.Video.FPS > 0 && fps > 0 && math.Abs(query.Video.FPS-fps) > 0.05)
}

func sameName(a, b string) bool {
	a, b = strings.TrimSpace(nonAlphanumeric.ReplaceAllString(strings.ToLower(a), " ")), strings.TrimSpace(nonAlphanumeric.ReplaceAllString(strings.ToLower(b), " "))
	return a != "" && a == b
}

// matchingMember downloads a listed archive and returns its usable member named exactly like the video file, if any.
func (p *htmlProvider) matchingMember(ctx context.Context, query SearchQuery, result Result) (archiveMember, error) {
	downloaded, err := p.Download(ctx, result.FileID)
	if err != nil {
		return archiveMember{}, err
	}
	members, err := archiveMembers(downloaded.Data)
	if err != nil {
		return archiveMember{}, nil
	}
	video := Video{Kind: query.Type, Season: query.Season, Episode: query.Episode, Path: query.VideoName + ".mkv"}
	members = slices.DeleteFunc(members, func(member archiveMember) bool {
		name, track := subtitleParts(video.Path, member.name)
		return !sameName(name, query.VideoName) || conflicts(query, name, result.FPS) ||
			!hearingAllows(query.hearing, track.HI || track.Language == "sdh")
	})
	return pickMember(members, video, DownloadRequest{Language: result.Language, HI: query.hearing == HearingPrefer || query.hearing == HearingRequire})
}

func tooltipText(tooltip string) string {
	tooltip, _, _ = strings.Cut(strings.ReplaceAll(tooltip, `\'`, "'"), "','")
	return html.UnescapeString(htmlTag.ReplaceAllString(htmlBreak.ReplaceAllString(tooltip, "\n"), ""))
}

// tooltipNotes returns the uploader's notes after marker.
func tooltipNotes(text, marker string) string {
	index := strings.LastIndex(text, marker)
	if index < 0 {
		return ""
	}
	return text[index+len(marker):]
}

func firstNote(notes string) string {
	for line := range strings.Lines(notes) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasSuffix(line, ":") {
			return line
		}
	}
	return ""
}

// Download reuses an archive a search fetched in the last few minutes, so the queued download costs no second request.
func (p *htmlProvider) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !p.site.id.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a %s subtitle ID is required", ErrInvalid, p.site.name)
	}
	key := p.endpoint + p.site.download(fileID)
	if downloaded, ok := recentDownloads.recall(key); ok {
		return downloaded, nil
	}
	data, header, err := p.fetch(ctx, p.site.download(fileID), nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if kind, _, _ := mime.ParseMediaType(header.Get("Content-Type")); kind == "text/html" {
		return Downloaded{}, fmt.Errorf("%s returned a web page instead of the subtitle; the file may have been removed", p.site.name)
	}
	downloaded := Downloaded{Data: data, FileName: attachmentName(header)}
	recentDownloads.remember(key, downloaded)
	return downloaded, nil
}

type recentDownload struct {
	key        string
	at         time.Time
	downloaded Downloaded
}

// downloadCache keeps the last few site downloads for a short time.
type downloadCache struct {
	mu    sync.Mutex
	items []recentDownload
}

var recentDownloads = &downloadCache{}

func (c *downloadCache) recall(key string) (Downloaded, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, item := range c.items {
		if item.key == key && time.Since(item.at) < recentDownloadTTL {
			return item.downloaded, true
		}
	}
	return Downloaded{}, false
}

func (c *downloadCache) remember(key string, downloaded Downloaded) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = append(slices.DeleteFunc(c.items, func(item recentDownload) bool {
		return item.key == key || time.Since(item.at) >= recentDownloadTTL
	}), recentDownload{key: key, at: time.Now(), downloaded: downloaded})
	c.items = slices.Delete(c.items, 0, max(0, len(c.items)-maxRecentDownloads))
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
