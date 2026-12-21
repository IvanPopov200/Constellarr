package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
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

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const (
	providerTypeTitrari = "titrari"
	titrariEndpoint     = "https://www.titrari.ro"
	titrariFormTTL      = 24 * time.Hour
	// titrariPages bounds the result pages of one episode search; the site lists 20 subtitles a page.
	titrariPages = 2
	// packSuffix marks a download ID listed for a whole season or more, whose archive alone can show the episode.
	packSuffix = ":pack"
)

// titrariInterval paces the public site per endpoint as slowly as it expects of automated clients.
var titrariInterval = 5 * time.Second

var (
	titrariFile      = regexp.MustCompile(`^get\.php\?id=([1-9][0-9]{0,9})$`)
	titrariFlag      = regexp.MustCompile(`(?:^|/)flags/([0-9]{1,2})\.gif$`)
	titrariPageParam = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	titrariRange     = regexp.MustCompile(`^\d+-(\d+)/(\d+)$`)
	titrariField     = regexp.MustCompile(`(Framerate|Numar de discuri|Descarcari):\s*([0-9]+(?:\.[0-9]+)?)`)

	listedEpisodeName = regexp.MustCompile(`(?i)\bs(\d{1,2})\s*e(\d{1,3})\b|\bsezonul\s+(\d{1,2})\s*,?\s*episodul\s+(\d{1,3})\b`)
	listedSeason      = regexp.MustCompile(`(?i)\b(?:sezonul|sezon|season|s)\s*(\d{1,2})\b`)
	listedSeasons     = regexp.MustCompile(`(?i)\bsezoanele\s+(\d{1,2})\s*-\s*(\d{1,2})\b`)
)

// titrariLanguages maps the site's flag numbers, also its language filter values, to language tags.
var titrariLanguages = map[string]string{"1": "ro", "2": "en"}

// titrariForms keeps each site's advanced search page name, which the site changes from time to time.
var titrariForms = struct {
	sync.Mutex
	items map[string]titrariForm
}{items: map[string]titrariForm{}}

type titrariForm struct {
	page string
	at   time.Time
}

// titrari reads the public advanced search of Titrari.ro by IMDb ID.
type titrari struct {
	id   string
	name string
	api  *keyedAPI
}

func newTitrari(cfg Provider, client *http.Client) (*titrari, error) {
	api, err := newKeyedAPI("Titrari", cfg, client, titrariEndpoint, "", "", titrariInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	// The site refuses a fast client with HTTP 404 and a "Too many requests" page.
	api.status = func(_ string, response *http.Response) error {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
		if response.StatusCode == http.StatusNotFound && bytes.Contains(bytes.ToLower(body), []byte("too many requests")) {
			return &limitError{kind: ErrRateLimited, message: "Titrari asked for fewer requests"}
		}
		return statusOnlyError("Titrari", response)
	}
	return &titrari{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *titrari) ID() string   { return p.id }
func (p *titrari) Name() string { return p.name }

// Search lists the subtitles filed under the movie's or the series' IMDb ID, one request for all wanted languages.
func (p *titrari) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	imdb := wantedIMDb(query)
	languages := requestedSiteLanguages(query.Languages, titrariLanguages)
	if imdb == "" || len(languages) == 0 {
		return []Result{}, nil
	}
	form, err := p.form(ctx, false)
	if err != nil {
		return nil, err
	}
	filter := "-1"
	for code, language := range titrariLanguages {
		if len(languages) == 1 && languages[0] == language {
			filter = code
		}
	}
	params := url.Values{"page": {form}, "z7": {""}, "z2": {""}, "z5": {strings.TrimPrefix(imdb, "tt")}, "z3": {"-1"}, "z4": {"-1"}, "z8": {filter}, "z9": {"All"}, "z11": {"0"}, "z6": {"0"}}
	results := []Result{}
	for range titrariPages {
		doc, err := p.page(ctx, "/", params)
		if err != nil {
			return results, err
		}
		doc.Find(`td[rowspan="5"] a[href]`).Each(func(_ int, link *goquery.Selection) {
			id := titrariFile.FindStringSubmatch(link.AttrOr("href", ""))
			if id == nil || slices.ContainsFunc(results, func(r Result) bool { return strings.TrimSuffix(r.FileID, packSuffix) == id[1] }) {
				return
			}
			row := link.Closest("tr")
			flags := []string{}
			row.Find("img").Each(func(_ int, img *goquery.Selection) {
				if flag := titrariFlag.FindStringSubmatch(img.AttrOr("src", "")); flag != nil {
					flags = append(flags, flag[1])
				}
			})
			ids := []string{}
			row.Find(`a[href^="redirect.php?"]`).Each(func(_ int, link *goquery.Selection) {
				target, err := url.Parse(link.AttrOr("href", ""))
				if err != nil {
					return
				}
				if found := imdbLink.FindStringSubmatch(target.Query().Get("url")); found != nil && !slices.Contains(ids, strings.ToLower(found[1])) {
					ids = append(ids, strings.ToLower(found[1]))
				}
			})
			if len(flags) != 1 || !slices.Contains(languages, titrariLanguages[flags[0]]) || !slices.Equal(ids, []string{imdb}) {
				return
			}
			details := row.NextUntil(`tr:has(td[rowspan="5"])`)
			fields := map[string]string{}
			for _, field := range titrariField.FindAllStringSubmatch(details.First().Text(), -1) {
				fields[field[1]] = field[2]
			}
			if query.Type != KindEpisode && atoi(fields["Numar de discuri"]) > 1 {
				return
			}
			fps, _ := strconv.ParseFloat(fields["Framerate"], 64)
			result := Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       id[1],
				SubtitleID:   id[1],
				Language:     titrariLanguages[flags[0]],
				FPS:          fps,
				Downloads:    atoi(fields["Descarcari"]),
				MatchedBy:    matchID,
			}
			title := strings.Join(strings.Fields(row.Find("h1 a").First().Text()), " ")
			if result, ok := listing(query, result, title, noteText(details.Find("td.comment").Last())); ok {
				results = append(results, result)
			}
		})
		next := 0
		doc.Find("td").EachWithBreak(func(_ int, cell *goquery.Selection) bool {
			if pages := titrariRange.FindStringSubmatch(strings.TrimSpace(cell.Text())); pages != nil && atoi(pages[1]) < atoi(pages[2]) {
				next = atoi(pages[1])
			}
			return next == 0
		})
		if query.Type != KindEpisode || next == 0 {
			break
		}
		params.Set("z1", strconv.Itoa(next))
	}
	return verifyPacks(ctx, p, query, results)
}

// form reads the advanced search page name from the home page's link, kept for a day unless fresh is set.
func (p *titrari) form(ctx context.Context, fresh bool) (string, error) {
	titrariForms.Lock()
	cached, ok := titrariForms.items[p.api.endpoint]
	titrariForms.Unlock()
	if ok && !fresh && time.Since(cached.at) < titrariFormTTL {
		return cached.page, nil
	}
	doc, err := p.page(ctx, "/", nil)
	if err != nil {
		return "", err
	}
	page := ""
	doc.Find("a[href]").EachWithBreak(func(_ int, link *goquery.Selection) bool {
		if !strings.Contains(strings.ToLower(strings.Join(strings.Fields(link.Text()), " ")), "cautare avansat") {
			return true
		}
		target, err := url.Parse(link.AttrOr("href", ""))
		if err == nil && target.Scheme == "" && target.Host == "" && strings.TrimPrefix(target.Path, "/") == "index.php" && titrariPageParam.MatchString(target.Query().Get("page")) {
			page = target.Query().Get("page")
		}
		return false
	})
	if page == "" {
		return "", errors.New("Titrari answered without its advanced search link; check the site URL")
	}
	titrariForms.Lock()
	if len(titrariForms.items) >= 16 {
		clear(titrariForms.items)
	}
	titrariForms.items[p.api.endpoint] = titrariForm{page: page, at: time.Now()}
	titrariForms.Unlock()
	return page, nil
}

func (p *titrari) page(ctx context.Context, route string, params url.Values) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, params, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Titrari returned an unreadable page")
	}
	return doc, nil
}

// Download fetches the archive by its numeric ID from the configured site.
func (p *titrari) Download(ctx context.Context, fileID string) (Downloaded, error) {
	id, pack := strings.CutSuffix(fileID, packSuffix)
	if !numericID.MatchString(id) || len(id) > 10 {
		return Downloaded{}, fmt.Errorf("%w: a Titrari subtitle ID is required", ErrInvalid)
	}
	return siteArchive(ctx, p.api, "/get.php", url.Values{"id": {id}}, pack)
}

// Test reads the advanced search link from the home page.
func (p *titrari) Test(ctx context.Context) (string, error) {
	if _, err := p.form(ctx, true); err != nil {
		return "", err
	}
	return "Site reachable", nil
}

// wantedIMDb is the movie's IMDb ID, or the series' for an episode, or empty when a search cannot use it.
func wantedIMDb(query SearchQuery) string {
	imdb := query.IMDbID
	if query.Type == KindEpisode {
		if query.Season <= 0 || query.Episode <= 0 {
			return ""
		}
		imdb = query.ParentIMDbID
	}
	if imdb = strings.ToLower(strings.TrimSpace(imdb)); !imdbTitleID.MatchString(imdb) {
		return ""
	}
	return imdb
}

// listing completes a result found by IMDb ID from its listed title and notes. A movie or a listing naming only
// the wanted episode keeps the ID match; a season or unclear listing becomes a pack only its archive can confirm.
func listing(query SearchQuery, result Result, title, notes string) (Result, bool) {
	releases := releaseToken.FindAllString(notes, -1)
	if query.Type == KindEpisode {
		exact, pack := listedEpisode(title+"\n"+notes, query.Season, query.Episode)
		if !exact && !pack {
			return result, false
		}
		listed := len(releases)
		releases = slices.DeleteFunc(releases, func(release string) bool {
			_, ok := episodeRelease(query, []string{release})
			return !ok
		})
		if listed > 0 && len(releases) == 0 {
			return result, false
		}
		if !exact {
			result.FileID += packSuffix
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
	}
	best := bestRelease(query.Video, releases)
	result.Release = truncate(strings.Join(strings.Fields(cmp.Or(best, firstNote(notes), title)), " "), maxTextRunes)
	return result, true
}

// listedEpisode reads the seasons and episodes a listing names. It is exact when it names only the wanted episode,
// and a pack when it covers the wanted season, or names no season and no other episode.
func listedEpisode(text string, season, episode int) (exact, pack bool) {
	wanted, other := false, false
	for _, name := range listedEpisodeName.FindAllStringSubmatch(text, -1) {
		if atoi(cmp.Or(name[1], name[3])) == season && atoi(cmp.Or(name[2], name[4])) == episode {
			wanted = true
		} else {
			other = true
		}
	}
	text = listedEpisodeName.ReplaceAllString(text, " ")
	named, covered := false, false
	for _, span := range listedSeasons.FindAllStringSubmatch(text, -1) {
		named, covered = true, covered || (atoi(span[1]) <= season && season <= atoi(span[2]))
	}
	for _, name := range listedSeason.FindAllStringSubmatch(listedSeasons.ReplaceAllString(text, " "), -1) {
		named, covered = true, covered || atoi(name[1]) == season
	}
	exact = wanted && !other && !named
	return exact, !exact && (covered || (!named && (wanted || !other)))
}

// noteText reads an uploader's note with its line breaks.
func noteText(note *goquery.Selection) string {
	markup, _ := note.Html()
	return strings.TrimSpace(html.UnescapeString(htmlTag.ReplaceAllString(htmlBreak.ReplaceAllString(markup, "\n"), "")))
}

// A file named only for the episode inherits the release from its season listing.
func packRelease(name, listing string) string {
	d := quality.Parse(name)
	if d.Group == "" && d.Source == "" && d.Resolution == 0 && d.Edition == "" {
		return listing
	}
	return name
}

// Check season archives only when no available episode listing matches the release.
func verifyPacks(ctx context.Context, p provider, query SearchQuery, results []Result) ([]Result, error) {
	if !query.Verify || query.Type != KindEpisode {
		return results, nil
	}
	type candidate struct {
		result *Result
		score  int
	}
	var packs []candidate
	for i := range results {
		r := &results[i]
		if query.blocked[r.ProviderID+"/"+r.FileID] || query.Video.fpsConflict(r.FPS) {
			continue
		}
		score, match := scoreRelease(query.Video, *r, 0)
		if r.verifiedOnly {
			packs = append(packs, candidate{r, score})
		} else if match == matchRelease && hearingAllows(query.hearing, r.HI) && !conflicts(query, r.Release, r.FPS) {
			return results, nil
		}
	}
	slices.SortStableFunc(packs, func(a, b candidate) int { return b.score - a.score })
	video := Video{Kind: KindEpisode, Season: query.Season, Episode: query.Episode, Path: query.VideoName + ".mkv"}
	for _, pack := range packs[:min(len(packs), maxArchiveChecks)] {
		if ctx.Err() != nil {
			break
		}
		result := pack.result
		downloaded, err := p.Download(ctx, result.FileID)
		if errors.Is(err, ErrRateLimited) {
			return results, err
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			break
		}
		if err != nil {
			continue
		}
		members, _ := archiveMembers(downloaded.Data)
		members = slices.DeleteFunc(members, func(member archiveMember) bool {
			name, track := subtitleParts(video.Path, member.name)
			identity, ok := library.ParseEpisode(name)
			return !ok || identity.Season != query.Season || !slices.Equal(identity.Numbers, []int{query.Episode}) || track.Forced ||
				conflicts(query, packRelease(name, result.Release), result.FPS) || !hearingAllows(query.hearing, track.HI || track.Language == "sdh")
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

// verifyMovies reads at most two identified movie archives in an unattended search. It pins a file named for the
// exact title and year whose release agrees with the video, since the listing's title, year or IMDb ID alone is no
// release evidence.
func verifyMovies(ctx context.Context, download func(context.Context, string) (Downloaded, error), query SearchQuery, results []Result) ([]Result, error) {
	if !query.Verify || query.Type != KindMovie || query.Year <= 0 || query.VideoName == "" {
		return results, nil
	}
	video := Video{Kind: KindMovie, Path: query.VideoName + ".mkv"}
	checked := 0
	for i := range results {
		result := &results[i]
		if checked >= maxArchiveChecks || ctx.Err() != nil {
			break
		}
		if !result.verifiedOnly || query.blocked[result.ProviderID+"/"+result.FileID] || query.Video.fpsConflict(result.FPS) {
			continue
		}
		checked++
		downloaded, err := download(ctx, result.FileID)
		if errors.Is(err, ErrRateLimited) {
			return results, err
		}
		if err != nil {
			continue
		}
		members, _ := archiveMembers(downloaded.Data)
		// A listing's HI marker identifies a lone subtitle even when its filename omits it.
		listedHI := result.HI && len(members) == 1
		members = slices.DeleteFunc(members, func(member archiveMember) bool {
			name, track := subtitleParts(video.Path, member.name)
			_, match := scoreRelease(query.Video, Result{Release: name}, 0)
			return !namesMovie(query, name) || match != matchRelease || track.Forced || conflicts(query, name, result.FPS) ||
				!hearingAllows(query.hearing, listedHI || track.HI || track.Language == "sdh")
		})
		member, err := pickMember(members, video, DownloadRequest{Language: result.Language, HI: query.hearing == HearingPrefer || query.hearing == HearingRequire})
		if err != nil {
			continue
		}
		name, track := subtitleParts(video.Path, member.name)
		result.HI = listedHI || track.HI || track.Language == "sdh"
		result.MatchedBy, result.verifiedOnly, result.member = matchID, false, member.name
		result.FileName, result.Release = truncate(member.name, maxTextRunes), truncate(name, maxTextRunes)
		result.Format = string(sidecarFormats[strings.ToLower(path.Ext(member.name))])
		break
	}
	return results, nil
}

// namesMovie reports a file name that starts with the exact title followed by the year.
func namesMovie(query SearchQuery, name string) bool {
	words, title := nameWords(name), nameWords(query.Query)
	return len(title) > 0 && len(words) > len(title) && slices.Equal(words[:len(title)], title) && words[len(title)] == strconv.Itoa(query.Year)
}

// siteArchive downloads a listed subtitle, reusing one a search just verified. A season listing must come as an
// archive that shows which episode each subtitle is for, so a lone unnamed file is never taken for any episode.
func siteArchive(ctx context.Context, api *keyedAPI, route string, params url.Values, pack bool) (Downloaded, error) {
	key := api.endpoint + route + "?" + params.Encode()
	downloaded, ok := recentDownloads.recall(key)
	if !ok {
		data, header, err := api.get(ctx, route, params, downloadBodyLimit)
		if err != nil {
			return Downloaded{}, err
		}
		if webPage(data, header) {
			return Downloaded{}, fmt.Errorf("%s returned a web page instead of the subtitle. The file may have been removed", api.provider)
		}
		downloaded = Downloaded{Data: data, FileName: attachmentName(header)}
		recentDownloads.remember(key, downloaded)
	}
	if !pack {
		return downloaded, nil
	}
	members, err := archiveMembers(downloaded.Data)
	if err != nil {
		return Downloaded{}, err
	}
	if len(members) == 1 {
		if identity, ok := library.ParseEpisode(strings.TrimSuffix(members[0].name, path.Ext(members[0].name))); !ok || identity.Pack || len(identity.Numbers) == 0 {
			members = nil
		}
	}
	if len(members) == 0 {
		return Downloaded{}, fmt.Errorf("%w: the %s season archive does not say which episode its subtitle is for", ErrInvalid, api.provider)
	}
	return downloaded, nil
}
