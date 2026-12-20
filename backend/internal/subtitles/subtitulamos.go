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
)

const (
	providerTypeSubtitulamos = "subtitulamos"
	subtitulamosEndpoint     = "https://www.subtitulamos.tv"
)

// subtitulamosInterval paces the public site per endpoint.
var subtitulamosInterval = time.Second

var (
	subtitulamosEpisodeLink = regexp.MustCompile(`^/episodes/[1-9][0-9]{0,9}(?:/[a-z0-9-]{0,200})?$`)
	subtitulamosNumbers     = regexp.MustCompile(`^\((\d{1,3})x(\d{1,4})\)$`)
	subtitulamosDownload    = regexp.MustCompile(`^/subtitles/([1-9][0-9]{0,18})/download$`)
)

var subtitulamosLanguages = map[string]string{"English": "en", "Español (España)": "es-ES", "Español (Latinoamérica)": "es-419"}

// subtitulamos reads the public episode pages of subtitulamos.tv, reached from the show's page through its season and episode links.
type subtitulamos struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubtitulamos(cfg Provider, client *http.Client) (*subtitulamos, error) {
	api, err := newKeyedAPI("Subtitulamos", cfg, client, subtitulamosEndpoint, "", "", subtitulamosInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	return &subtitulamos{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subtitulamos) ID() string   { return p.id }
func (p *subtitulamos) Name() string { return p.name }

type subtitulamosShow struct {
	ID   flexInt `json:"show_id"`
	Name string  `json:"show_name"`
}

// Search finds the one show named like the series, walks to the episode and lists its finished subtitles.
// The show and episode are verified on the page, so release agreement can make a result automatic.
func (p *subtitulamos) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := strings.TrimSpace(query.Query)
	languages := requestedSiteLanguages(query.Languages, subtitulamosLanguages)
	if query.Type != KindEpisode || title == "" || query.Season <= 0 || query.Episode <= 0 || len(languages) == 0 {
		return []Result{}, nil
	}
	var shows []subtitulamosShow
	if err := p.api.getJSON(ctx, "/search/query", url.Values{"q": {title}}, &shows); err != nil {
		return nil, err
	}
	candidates := make([]showCandidate, 0, len(shows))
	for _, show := range shows {
		candidates = append(candidates, showCandidate{id: show.ID.String(), name: show.Name})
	}
	show, ok := uniqueShow(candidates, title, query.Year)
	if !ok {
		return []Result{}, nil
	}
	doc, err := p.page(ctx, "/shows/"+show.id)
	if err != nil {
		return nil, err
	}
	for _, step := range []struct {
		choices string
		number  int
	}{{"#season-choices a", query.Season}, {"#episode-choices a", query.Episode}} {
		choice := doc.Find(step.choices).FilterFunction(func(_ int, link *goquery.Selection) bool {
			return strings.TrimSpace(link.Text()) == strconv.Itoa(step.number)
		}).First()
		if choice.Length() == 0 {
			return []Result{}, nil
		}
		if choice.HasClass("selected") {
			continue
		}
		href := choice.AttrOr("href", "")
		if !subtitulamosEpisodeLink.MatchString(href) {
			return nil, fmt.Errorf("%w: Subtitulamos linked outside its episode pages", ErrUnsafe)
		}
		if doc, err = p.page(ctx, href); err != nil {
			return nil, err
		}
	}
	numbers := subtitulamosNumbers.FindStringSubmatch(strings.TrimSpace(doc.Find("#episode-numbers").First().Text()))
	if numbers == nil || atoi(numbers[1]) != query.Season || atoi(numbers[2]) != query.Episode || !sameName(doc.Find("#show-name h1").First().Text(), show.name) {
		return []Result{}, nil
	}
	results := []Result{}
	doc.Find("div.language-container").Each(func(_ int, group *goquery.Selection) {
		language, ok := subtitulamosLanguages[strings.TrimSpace(group.Find(".language-name").First().Text())]
		if !ok || !slices.Contains(languages, language) {
			return
		}
		group.Find("div.version-container").Each(func(_ int, version *goquery.Selection) {
			links := version.Find(`a[href$="/download"]`)
			download := subtitulamosDownload.FindStringSubmatch(links.AttrOr("href", ""))
			// An unfinished translation has no download link or a progress bar short of 100%.
			if links.Length() != 1 || download == nil || (version.Find(".progress").Length() > 0 && !version.Find(".progress").HasClass("progress_100")) ||
				slices.ContainsFunc(results, func(r Result) bool { return r.FileID == download[1] }) {
				return
			}
			name := strings.Join(strings.Fields(version.ChildrenFiltered("p").Eq(1).Text()), " ")
			// A version lists release groups separated by slashes, such as "WEBRip NTG/ION10".
			releases := []string{}
			prefix := ""
			for _, part := range strings.Split(name, "/") {
				if fields := strings.Fields(part); len(fields) > 0 {
					if len(fields) > 1 {
						prefix = strings.Join(fields[:len(fields)-1], ".")
					}
					group := fields[len(fields)-1]
					if strings.Contains(group, "-") {
						releases = append(releases, strings.Join(fields, "."))
					} else {
						releases = append(releases, prefix+"-"+group)
					}
				}
			}
			release := bestRelease(query.Video, releases)
			if _, by := scoreRelease(query.Video, Result{Release: release}, 0); by != matchRelease {
				release = name
			}
			results = append(results, Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       download[1],
				SubtitleID:   download[1],
				Language:     language,
				Format:       string(FormatSRT),
				Release:      truncate(cmp.Or(release, show.name), maxTextRunes),
				MatchedBy:    matchID,
			})
		})
	})
	return results, nil
}

func (p *subtitulamos) page(ctx context.Context, route string) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, nil, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Subtitulamos returned an unreadable page")
	}
	return doc, nil
}

// Download fetches the SubRip file by numeric ID from the configured site.
func (p *subtitulamos) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !numericID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a Subtitulamos subtitle ID is required", ErrInvalid)
	}
	data, header, err := p.api.get(ctx, "/subtitles/"+fileID+"/download", nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) {
		return Downloaded{}, errors.New("Subtitulamos returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Test searches for a well-known show and checks the site answers with its JSON list.
func (p *subtitulamos) Test(ctx context.Context) (string, error) {
	var shows []subtitulamosShow
	if err := p.api.getJSON(ctx, "/search/query", url.Values{"q": {"The Last Ship"}}, &shows); err != nil {
		return "", err
	}
	if len(shows) == 0 {
		return "", errors.New("Subtitulamos returned no shows; check the site URL")
	}
	return "Site reachable", nil
}
