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
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeSousTitres = "soustitreseu"
	sousTitresEndpoint     = "https://www.sous-titres.eu"
	// sousTitresPages bounds the title pages one search reads.
	sousTitresPages = 2
)

// sousTitresInterval paces the public site per endpoint.
var sousTitresInterval = 2 * time.Second

var (
	sousTitresPage = regexp.MustCompile(`^/(films|series)/[a-z0-9][a-z0-9_-]{0,99}\.html$`)
	sousTitresLink = regexp.MustCompile(`^/(films|series)/download/([a-z0-9]{6,32})/([^/.][^/]{0,199}\.(?i:zip|rar))$`)
	// A download ID is the folder, token and escaped archive name, a pack mark, and the language of a bilingual listing.
	sousTitresFile   = regexp.MustCompile(`^(films|series)/([a-z0-9]{6,32})/([A-Za-z0-9._~%$&+=@-]{1,100})(` + packSuffix + `)?(?::(fr|en))?$`)
	sousTitresNumber = regexp.MustCompile(`^(\d{1,2})\s*[×x]\s*(\d{1,3})$|^[Ss](\d{1,2})$`)
	sousTitresMarker = regexp.MustCompile(`^(?:(\d{1,2})x(\d{1,3})|s(\d{1,2})(?:e(\d{1,3}))?)$`)
	sousTitresYear   = regexp.MustCompile(`^(.*?)\s*\((\d{4})\)$`)
)

var sousTitresLanguages = map[string]string{"fr": "fr", "en": "en"}

// sousTitres reads the public search and title pages of Sous-Titres.eu, French and English movie and TV subtitles.
type sousTitres struct {
	id   string
	name string
	api  *keyedAPI
}

func newSousTitres(cfg Provider, client *http.Client) (*sousTitres, error) {
	api, err := newKeyedAPI("Sous-Titres.eu", cfg, client, sousTitresEndpoint, "", "", sousTitresInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	return &sousTitres{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *sousTitres) ID() string   { return p.id }
func (p *sousTitres) Name() string { return p.name }

// Search finds the movie by exact title and year, or the series by exact title, and reads its title page. An
// archive named for the title with the year or episode is exact; packs, bilingual archives and other names stay
// manual until verify finds the file in the archive.
func (p *sousTitres) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	languages := requestedSiteLanguages(query.Languages, sousTitresLanguages)
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if title == "" || len(languages) == 0 || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Year <= 0) {
		return []Result{}, nil
	}
	doc, err := p.page(ctx, "/search.html", url.Values{"q": {title}})
	if err != nil {
		return nil, err
	}
	kind, class := "films", "li.film"
	if episode {
		kind, class = "series", "li.serie"
	}
	pages := []string{}
	doc.Find(class + " > h3 > a").Each(func(_ int, link *goquery.Selection) {
		route := p.route("/search.html", link.AttrOr("href", ""))
		name := strings.Join(strings.Fields(link.Contents().FilterFunction(func(_ int, node *goquery.Selection) bool { return goquery.NodeName(node) == "#text" }).Text()), " ")
		year := 0
		if parts := sousTitresYear.FindStringSubmatch(name); parts != nil && !episode {
			name, year = parts[1], atoi(parts[2])
		}
		local := strings.TrimPrefix(strings.TrimSpace(link.Find("span").Text()), "- ")
		named := sameName(name, title) || sameName(local, title)
		if !strings.HasPrefix(route, "/"+kind+"/") || !sousTitresPage.MatchString(route) || !named || (!episode && year != query.Year) || slices.Contains(pages, route) {
			return
		}
		pages = append(pages, route)
	})
	results := []Result{}
	for _, page := range pages[:min(len(pages), sousTitresPages)] {
		doc, err := p.page(ctx, page, nil)
		if err != nil {
			return nil, err
		}
		doc.Find("a.subList[href]").Each(func(_ int, link *goquery.Selection) {
			results = append(results, p.listing(query, languages, page, link, results)...)
		})
	}
	// Same-named titles cannot be told apart, so their listings stay manual.
	if len(pages) > 1 {
		for i := range results {
			results[i].MatchedBy, results[i].verifiedOnly = matchTitle, true
		}
		return results, nil
	}
	return p.verify(ctx, query, results)
}

// listing reads one archive link of a title page, one result for each wanted language it is listed in.
func (p *sousTitres) listing(query SearchQuery, languages []string, page string, link *goquery.Selection, found []Result) []Result {
	parts := sousTitresLink.FindStringSubmatch(p.route(page, link.AttrOr("href", "")))
	if parts == nil || !strings.HasPrefix(page, "/"+parts[1]+"/") {
		return nil
	}
	name := parts[3]
	stem := strings.TrimSuffix(name, path.Ext(name))
	exact, pack := namesMovie(query, stem), false
	if query.Type == KindEpisode {
		var ok bool
		if exact, pack, ok = sousTitresEpisode(query, strings.TrimSpace(link.Find(".episodenum").Text()), stem); !ok {
			return nil
		}
	}
	listed := []string{}
	link.Find(".lang img").Each(func(_ int, img *goquery.Selection) {
		if language := sousTitresLanguages[strings.ToLower(strings.TrimSpace(img.AttrOr("alt", "")))]; language != "" && !slices.Contains(listed, language) {
			listed = append(listed, language)
		}
	})
	results := []Result{}
	for _, language := range listed {
		fileID := parts[1] + "/" + parts[2] + "/" + sousTitresEscape(name)
		if pack {
			fileID += packSuffix
		}
		if len(listed) > 1 {
			fileID += ":" + language
		}
		if !slices.Contains(languages, language) || len(fileID) > maxFileIDBytes || !sousTitresFile.MatchString(fileID) ||
			slices.ContainsFunc(found, func(r Result) bool { return r.FileID == fileID }) {
			continue
		}
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       fileID,
			SubtitleID:   parts[2],
			Language:     language,
			Release:      truncate(stem, maxTextRunes),
			FileName:     truncate(name, maxTextRunes),
			MatchedBy:    matchID,
		}
		// A bilingual archive must show which file is in the wanted language.
		if !exact || len(listed) > 1 {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	return results
}

// sousTitresEpisode reads a listing's episode column, 1×07 or S1 for a season. The archive name must continue the
// series title with that same episode or season, which rules out spin-offs such as minisodes listed alongside.
func sousTitresEpisode(query SearchQuery, number, stem string) (exact, pack, ok bool) {
	listed := sousTitresNumber.FindStringSubmatch(number)
	words, title := nameWords(stem), nameWords(query.Query)
	if listed == nil || len(title) == 0 || len(words) <= len(title) || !slices.Equal(words[:len(title)], title) {
		return false, false, false
	}
	named := sousTitresMarker.FindStringSubmatch(words[len(title)])
	if named == nil {
		return false, false, false
	}
	pack = listed[3] != ""
	season, episode := atoi(listed[1]+listed[3]), atoi(listed[2])
	if pack {
		ok = season == query.Season && atoi(named[3]) == season && named[4] == ""
	} else {
		ok = season == query.Season && episode == query.Episode && atoi(named[1]+named[3]) == season && atoi(named[2]+named[4]) == episode
	}
	return ok && !pack, pack, ok
}

// verify reads at most two archives in an unattended search when no exact listing names the video's release.
// It pins a file for the movie or the single episode, tagged with the wanted language when the archive is bilingual.
func (p *sousTitres) verify(ctx context.Context, query SearchQuery, results []Result) ([]Result, error) {
	if !query.Verify || query.VideoName == "" {
		return results, nil
	}
	candidates := []*Result{}
	for i := range results {
		r := &results[i]
		if query.blocked[r.ProviderID+"/"+r.FileID] || conflicts(query, r.Release, r.FPS) {
			continue
		}
		if _, match := scoreRelease(query.Video, *r, 0); match == matchRelease && !r.verifiedOnly && hearingAllows(query.hearing, r.HI) {
			return results, nil
		}
		candidates = append(candidates, r)
	}
	// Episode archives come before season packs, then the closest release names.
	slices.SortStableFunc(candidates, func(a, b *Result) int {
		if ap, bp := strings.Contains(a.FileID, packSuffix), strings.Contains(b.FileID, packSuffix); ap != bp {
			if ap {
				return 1
			}
			return -1
		}
		as, _ := scoreRelease(query.Video, *a, 0)
		bs, _ := scoreRelease(query.Video, *b, 0)
		return bs - as
	})
	video := Video{Kind: query.Type, Season: query.Season, Episode: query.Episode, Path: query.VideoName + ".mkv"}
	for _, result := range candidates[:min(len(candidates), maxArchiveChecks)] {
		if ctx.Err() != nil {
			break
		}
		downloaded, err := p.Download(ctx, result.FileID)
		if errors.Is(err, ErrRateLimited) {
			return results, err
		}
		if err != nil {
			continue
		}
		members, _ := archiveMembers(downloaded.Data)
		members = slices.DeleteFunc(members, func(member archiveMember) bool {
			name, track := subtitleParts(video.Path, member.name)
			if language := downloaded.memberLanguage; language != "" && !languageMatches(track.Language, language) {
				return true
			}
			if query.Type == KindEpisode {
				identity, ok := library.ParseEpisode(name)
				if !ok || identity.Season != query.Season || !slices.Equal(identity.Numbers, []int{query.Episode}) || (identity.Title != "" && !sameName(identity.Title, query.Query)) {
					return true
				}
			} else if !namesMovie(query, name) && !namesMovie(query, result.Release) {
				return true
			}
			return track.Forced || conflicts(query, packRelease(name, result.Release), result.FPS) || !hearingAllows(query.hearing, track.HI || track.Language == "sdh")
		})
		if len(members) == 0 {
			continue
		}
		member, err := pickMember(members, video, DownloadRequest{Language: result.Language, HI: query.hearing == HearingPrefer || query.hearing == HearingRequire})
		if err != nil {
			continue
		}
		name, track := subtitleParts(video.Path, member.name)
		result.HI = track.HI || track.Language == "sdh"
		result.MatchedBy, result.verifiedOnly, result.member = matchID, false, member.name
		result.FileName, result.Release = truncate(member.name, maxTextRunes), truncate(packRelease(name, result.Release), maxTextRunes)
		result.Format = string(sidecarFormats[strings.ToLower(path.Ext(member.name))])
		if _, match := scoreRelease(query.Video, *result, 0); match == matchRelease {
			break
		}
	}
	return results, nil
}

// route resolves a link on a page of the site to its route on the configured site, or empty for any other link.
func (p *sousTitres) route(page, href string) string {
	base, err := url.Parse(p.api.endpoint + page)
	if err != nil {
		return ""
	}
	link, err := base.Parse(strings.TrimSpace(href))
	if err != nil {
		return ""
	}
	return sitePath(p.api.endpoint, link.String())
}

func (p *sousTitres) page(ctx context.Context, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Sous-Titres.eu returned an unreadable page")
	}
	return doc, nil
}

// sousTitresEscape escapes an archive name as one path segment; a colon would read as an ID mark.
func sousTitresEscape(name string) string {
	return strings.ReplaceAll(url.PathEscape(name), ":", "%3A")
}

// Download rebuilds the archive route from the folder, token and archive name of the ID, on the configured site.
func (p *sousTitres) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := sousTitresFile.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a Sous-Titres.eu subtitle ID is required", ErrInvalid)
	}
	name, err := url.PathUnescape(parts[3])
	if err != nil || sousTitresEscape(name) != parts[3] || !sousTitresLink.MatchString("/"+parts[1]+"/download/"+parts[2]+"/"+name) {
		return Downloaded{}, fmt.Errorf("%w: a Sous-Titres.eu subtitle ID is required", ErrInvalid)
	}
	downloaded, err := siteArchive(ctx, p.api, "/"+parts[1]+"/download/"+parts[2]+"/"+parts[3], nil, parts[4] != "")
	if err != nil {
		return Downloaded{}, err
	}
	downloaded.memberLanguage = parts[5]
	if downloaded.memberLanguage != "" && archiveKind(downloaded.Data) == "" {
		return Downloaded{}, fmt.Errorf("%w: expected a bilingual subtitle archive", ErrInvalid)
	}
	return downloaded, nil
}

// Test searches a well-known title and checks the site lists it.
func (p *sousTitres) Test(ctx context.Context) (string, error) {
	doc, err := p.page(ctx, "/search.html", url.Values{"q": {"The Matrix"}})
	if err != nil {
		return "", err
	}
	if doc.Find("li.film > h3 > a, li.serie > h3 > a").Length() == 0 {
		return "", errors.New("Sous-Titres.eu returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
