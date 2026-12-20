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
	providerTypeGreekSubtitles = "greeksubtitles"
	greekSubtitlesEndpoint     = "https://gr.greek-subtitles.com"
	// The official search links its subtitles to these sites' detail pages and file host.
	greekSubtitlesDetails = "https://www.subtitles.gr"
	greekSubtitlesFiles   = "https://www.greeksubtitles.info"
)

// greekSubtitlesInterval paces the public site per endpoint.
var greekSubtitlesInterval = 2 * time.Second

var (
	greekSubtitlesLink = regexp.MustCompile(`^https?://(?:www\.)?subtitles\.gr/subtitles/([A-Za-z0-9][A-Za-z0-9._-]{0,199})/([1-9][0-9]{0,9})/?$`)
	greekSubtitlesFile = regexp.MustCompile(`^([1-9][0-9]{0,9})/([A-Za-z0-9][A-Za-z0-9._-]{0,199})$`)
	greekSubtitlesFlag = regexp.MustCompile(`(?:^|/)flags/([a-z]{2})\.gif$`)
)

var greekSubtitlesLanguages = map[string]string{"el": "el", "en": "en"}

// greekSubtitles searches the public listing of Greek-subtitles.com by title and year or episode.
type greekSubtitles struct {
	id   string
	name string
	api  *keyedAPI
	// files serves the archives and details the detail pages it names as the download referrer; both are the endpoint unless it is the official one.
	files   *keyedAPI
	details string
}

func newGreekSubtitles(cfg Provider, client *http.Client) (*greekSubtitles, error) {
	api, err := newKeyedAPI("GreekSubtitles", cfg, client, greekSubtitlesEndpoint, "", "", greekSubtitlesInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	files, details := api, api.endpoint
	if api.endpoint == greekSubtitlesEndpoint {
		official := cfg
		official.Settings = map[string]string{"endpoint": greekSubtitlesFiles}
		if files, err = newKeyedAPI("GreekSubtitles", official, client, greekSubtitlesFiles, "", "", greekSubtitlesInterval); err != nil {
			return nil, err
		}
		details = greekSubtitlesDetails
	}
	return &greekSubtitles{id: cfg.ID, name: cfg.Name, api: api, files: files, details: details}, nil
}

func (p *greekSubtitles) ID() string   { return p.id }
func (p *greekSubtitles) Name() string { return p.name }

// Search reads the first result page for the title with the year or episode. Only listings that start with the exact
// title followed by the year or the episode can be downloaded automatically; other listings for it stay manual.
func (p *greekSubtitles) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	languages := requestedSiteLanguages(query.Languages, greekSubtitlesLanguages)
	title := strings.TrimSpace(query.Query)
	terms := title
	if query.Type == KindEpisode {
		terms += fmt.Sprintf(" S%02dE%02d", query.Season, query.Episode)
	} else if query.Year > 0 {
		terms += " " + strconv.Itoa(query.Year)
	}
	if title == "" || len(languages) == 0 || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	doc, err := p.search(ctx, terms)
	if err != nil {
		return nil, err
	}
	results := []Result{}
	doc.Find("td.latest_name").Each(func(_ int, cell *goquery.Selection) {
		link := cell.ChildrenFiltered("a").First()
		parts := greekSubtitlesLink.FindStringSubmatch(link.AttrOr("href", ""))
		flag := greekSubtitlesFlag.FindStringSubmatch(cell.ChildrenFiltered("img").First().AttrOr("src", ""))
		if parts == nil || flag == nil || !slices.Contains(languages, greekSubtitlesLanguages[flag[1]]) || slices.ContainsFunc(results, func(r Result) bool { return r.SubtitleID == parts[2] }) {
			return
		}
		fileID := parts[2] + "/" + parts[1]
		if len(fileID) > maxFileIDBytes {
			return
		}
		listing := strings.Join(strings.Fields(link.Text()), " ")
		exact, ok := greekSubtitlesListing(query, listing)
		if !ok {
			return
		}
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       fileID,
			SubtitleID:   parts[2],
			Language:     greekSubtitlesLanguages[flag[1]],
			Downloads:    atoi(cell.Closest("tr").Find("td.latest_downloads").First().Text()),
			Release:      truncate(listing, maxTextRunes),
			MatchedBy:    matchID,
		}
		if !exact {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	})
	return results, nil
}

// greekSubtitlesListing keeps a listing that names the title and exactly the wanted year or episode. It is exact
// when the title starts the listing and the year, or the episode after an optional matching year, follows it.
func greekSubtitlesListing(query SearchQuery, listing string) (exact, ok bool) {
	words, title := nameWords(listing), nameWords(query.Query)
	at := -1
	for i := 0; i+len(title) <= len(words) && at < 0; i++ {
		if slices.Equal(words[i:i+len(title)], title) {
			at = i
		}
	}
	episode, matches := greekEpisode(query, listing)
	year := strconv.Itoa(query.Year)
	if at < 0 || len(title) == 0 {
		return false, false
	}
	rest := words[at+len(title):]
	if query.Type != KindEpisode {
		if episode || (query.Year > 0 && !slices.Contains(words, year)) {
			return false, false
		}
		return at == 0 && query.Year > 0 && len(rest) > 0 && rest[0] == year, true
	}
	if !matches {
		return false, false
	}
	if len(rest) > 0 && query.Year > 0 && rest[0] == year {
		rest = rest[1:]
	}
	return at == 0 && len(rest) > 0 && rest[0] == fmt.Sprintf("s%02de%02d", query.Season, query.Episode), true
}

func nameWords(text string) []string {
	return strings.Fields(nonAlphanumeric.ReplaceAllString(strings.ToLower(text), " "))
}

func (p *greekSubtitles) search(ctx context.Context, terms string) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, "/search.php", url.Values{"name": {terms}}, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("GreekSubtitles returned an unreadable page")
	}
	return doc, nil
}

// Download asks the file host for the archive by numeric ID, from the listed detail page as the site's own link does.
// The host answers with a redirect to its /subs/ folder over plain HTTP; only that folder is followed, over HTTPS for an HTTPS site.
func (p *greekSubtitles) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := greekSubtitlesFile.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a GreekSubtitles subtitle ID is required", ErrInvalid)
	}
	session, client := *p.files, *p.files.client
	name := ""
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		first := via[0].URL
		if first.Scheme == "https" && next.URL.Scheme == "http" && strings.EqualFold(first.Host, next.URL.Host) {
			next.URL.Scheme = "https"
		}
		if len(via) >= maxProviderRedirects || !sameOrigin(first, next.URL) || next.URL.User != nil || path.Clean(next.URL.Path) != next.URL.Path || !strings.HasPrefix(next.URL.Path, "/subs/") {
			return fmt.Errorf("%w: refusing a GreekSubtitles redirect outside its file folder", ErrUnsafe)
		}
		name = path.Base(next.URL.Path)
		return nil
	}
	session.client = &client
	session.headers = http.Header{"Referer": {p.details + "/subtitles/" + parts[2] + "/" + parts[1] + "/"}}
	data, header, err := session.get(ctx, "/getp.php", url.Values{"id": {parts[1]}}, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if archiveKind(data) == "" {
		return Downloaded{}, errors.New("GreekSubtitles returned something other than a subtitle archive. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: truncate(cmp.Or(attachmentName(header), name), maxTextRunes)}, nil
}

// Test searches a well-known movie and checks the site lists subtitles for it.
func (p *greekSubtitles) Test(ctx context.Context) (string, error) {
	doc, err := p.search(ctx, "The Matrix 1999")
	if err != nil {
		return "", err
	}
	if doc.Find("td.latest_name a").Length() == 0 {
		return "", errors.New("GreekSubtitles returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
