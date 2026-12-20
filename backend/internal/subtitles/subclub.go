package subtitles

import (
	"bytes"
	"context"
	"encoding/base64"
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
	"unicode"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeSubClub = "subclub"
	subClubEndpoint     = "https://www.subclub.eu"
	// subClubArchives bounds the archive file lists one search reads.
	subClubArchives = 4
	// subClubFiles bounds the files taken from one archive list.
	subClubFiles     = 20
	subClubListLimit = 64 << 10
)

// subClubInterval paces the public site per endpoint.
var subClubInterval = 2 * time.Second

var (
	subClubTitle = regexp.MustCompile(`^(.+?)(?:\s+\(Orig: (.+?)\))?\s*\((\d{4})\)(?:\s*\[(\d{1,2})x(\d{1,3})\])?$`)
	subClubID    = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	// A download ID is the archive ID, then a slash and the name of one listed file in it.
	subClubFile = regexp.MustCompile(`^([1-9][0-9]{0,9})(?:/(.+))?$`)
)

// subClub reads the public search and archive file lists of SubClub.eu, Estonian movie and TV subtitles.
type subClub struct {
	id   string
	name string
	api  *keyedAPI
}

type subClubRow struct {
	id, label, imdb       string
	names                 []string
	year, season, episode int
	views                 int
	fps                   float64
	// unclearFPS marks a listing for several frame rates, such as 23.976 & 25.
	unclearFPS bool
}

func newSubClub(cfg Provider, client *http.Client) (*subClub, error) {
	api, err := newKeyedAPI("SubClub.eu", cfg, client, subClubEndpoint, "", "", subClubInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	// Downloads are refused with only the site root as Referer.
	api.headers = http.Header{"Referer": {api.endpoint + "/jutud.php"}}
	return &subClub{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subClub) ID() string   { return p.id }
func (p *subClub) Name() string { return p.name }

// Search finds the movie by IMDb ID or exact title and year, or the exact series episode through the site's
// "Title 01x02" form, then reads the file list of each matching archive. A listed file named for the title and year
// or the episode is exact; other names stay manual. Archives with no file list are verified only unattended.
func (p *subClub) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if title == "" || !slices.ContainsFunc(query.Languages, func(language string) bool { return languageMatches("et", language) }) ||
		(episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) {
		return []Result{}, nil
	}
	search := title
	if episode {
		search = fmt.Sprintf("%s %02dx%02d", title, query.Season, query.Episode)
	}
	rows, next, err := p.rows(ctx, url.Values{"otsing": {search}})
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(row subClubRow) bool { return !subClubMatches(query, row) })
	// A common movie title can list the wanted movie on the second page.
	if len(rows) == 0 && !episode && next != nil {
		if rows, _, err = p.rows(ctx, next); err != nil {
			return nil, err
		}
		rows = slices.DeleteFunc(rows, func(row subClubRow) bool { return !subClubMatches(query, row) })
	}
	// Without the wanted IMDb ID, differently identified titles of the same name stay manual.
	titles := map[string]bool{}
	for _, row := range rows {
		if row.imdb != "" {
			titles[row.imdb] = true
		}
	}
	ambiguous := wantedIMDb(query) == "" && len(titles) > 1
	results, archives := []Result{}, []Result{}
	for _, row := range rows[:min(len(rows), subClubArchives)] {
		files, fallback, err := p.files(ctx, row.id)
		if err != nil {
			return nil, err
		}
		if !fallback {
			results = append(results, p.listed(query, row, files, ambiguous)...)
			continue
		}
		archive := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       row.id,
			SubtitleID:   row.id,
			Language:     "et",
			FPS:          row.fps,
			Downloads:    row.views,
			Release:      truncate(row.label, maxTextRunes),
			MatchedBy:    matchTitle,
			verifiedOnly: true,
		}
		if ambiguous || row.unclearFPS {
			results = append(results, archive)
		} else {
			archives = append(archives, archive)
		}
	}
	// An exact listing of the video's release needs no archive download.
	if slices.ContainsFunc(results, func(r Result) bool {
		_, match := scoreRelease(query.Video, r, 0)
		return !r.verifiedOnly && !r.Forced && match == matchRelease && hearingAllows(query.hearing, r.HI) &&
			!query.blocked[r.ProviderID+"/"+r.FileID] && !conflicts(query, r.Release, r.FPS)
	}) {
		return append(results, archives...), nil
	}
	if episode {
		archives, err = verifyPacks(ctx, p, query, archives)
	} else {
		archives, err = verifyMovies(ctx, p.Download, query, archives)
	}
	return append(results, archives...), err
}

// subClubMatches requires a movie's listed IMDb ID to equal the wanted one or, without one, the exact title and year.
// An episode needs the exact series title and episode, and no conflicting series IMDb ID.
func subClubMatches(query SearchQuery, row subClubRow) bool {
	if query.Type != KindEpisode {
		return row.season == 0 && row.episode == 0 && identifiedMovie(query, row.names, row.year, row.imdb)
	}
	want := wantedIMDb(query)
	return row.season == query.Season && row.episode == query.Episode && !strings.Contains(row.imdb, " ") &&
		(want == "" || row.imdb == "" || want == row.imdb) && slices.ContainsFunc(row.names, func(name string) bool { return sameName(name, query.Query) })
}

// listed turns an archive's file list into results, leaving out files tagged for another language or episode.
func (p *subClub) listed(query SearchQuery, row subClubRow, files []string, ambiguous bool) []Result {
	results := []Result{}
	for _, name := range files {
		stem, track := subtitleParts("", name)
		if track.Language != "" && track.Language != "sdh" && !languageMatches(track.Language, "et") {
			if track.Language != "dv" && len(track.Language) != 3 {
				continue
			}
			// Release tokens such as DV and WEB can also parse as language codes.
			stem = strings.TrimSuffix(name, path.Ext(name))
		}
		exact := namesMovie(query, stem)
		if query.Type == KindEpisode {
			identity, ok := library.ParseEpisode(stem)
			if ok && (identity.Season != query.Season || !slices.Equal(identity.Numbers, []int{query.Episode}) || (identity.Title != "" && !sameName(identity.Title, query.Query))) {
				continue
			}
			exact = ok
		}
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       row.id + "/" + name,
			SubtitleID:   row.id,
			Language:     "et",
			Format:       string(sidecarFormats[strings.ToLower(path.Ext(name))]),
			Forced:       track.Forced,
			HI:           track.HI || track.Language == "sdh",
			FPS:          row.fps,
			Downloads:    row.views,
			Release:      truncate(stem, maxTextRunes),
			FileName:     truncate(name, maxTextRunes),
			MatchedBy:    matchID,
		}
		if !exact || ambiguous || row.unclearFPS {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	return results
}

// rows reads one page of search result rows: the archive link and title in the second column, the IMDb link in the
// fourth, views in the fifth and the frame rate in the seventh. It also returns the query of the page's next link.
func (p *subClub) rows(ctx context.Context, params url.Values) ([]subClubRow, url.Values, error) {
	doc, err := p.page(ctx, "/jutud.php", params, searchBodyLimit)
	if err != nil {
		return nil, nil, err
	}
	rows := []subClubRow{}
	doc.Find("table#tale_list > tbody > tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.ChildrenFiltered("td")
		if cells.Length() < 7 {
			return
		}
		var row subClubRow
		cells.Eq(1).Find("a.sc_link[href]").EachWithBreak(func(_ int, link *goquery.Selection) bool {
			id, name := p.downLink("/jutud.php", link.AttrOr("href", ""))
			if id == "" || name != "" {
				return true
			}
			label := strings.Join(strings.Fields(link.Text()), " ")
			if parts := subClubTitle.FindStringSubmatch(label); parts != nil {
				row = subClubRow{id: id, label: label, names: parts[1:3], year: atoi(parts[3]), season: atoi(parts[4]), episode: atoi(parts[5])}
			}
			return false
		})
		if row.id == "" || slices.ContainsFunc(rows, func(r subClubRow) bool { return r.id == row.id }) {
			return
		}
		// The site lists tt0000000 for a title it has no IMDb entry for.
		if row.imdb = listedIMDb(cells.Eq(3)); row.imdb == "tt0000000" {
			row.imdb = ""
		}
		row.views = atoi(strings.TrimSpace(cells.Eq(4).Text()))
		if fps := strings.TrimSpace(cells.Eq(6).Text()); fps != "" {
			value, err := strconv.ParseFloat(strings.ReplaceAll(fps, ",", "."), 64)
			if err == nil && value >= 1 && value <= 240 {
				row.fps = value
			} else {
				row.unclearFPS = true
			}
		}
		rows = append(rows, row)
	})
	// Only the second page of the same search is followed.
	base, _ := url.Parse(p.api.endpoint + "/jutud.php")
	link, err := base.Parse(strings.TrimSpace(doc.Find(`a[rel="next"][href]`).First().AttrOr("href", "")))
	if err != nil {
		return rows, nil, nil
	}
	next := link.Query()
	link.RawQuery = ""
	if sitePath(p.api.endpoint, link.String()) != "/jutud.php" || next.Get("otsing") != params.Get("otsing") || next.Get("page") != "2" {
		return rows, nil, nil
	}
	return rows, url.Values{"otsing": {next.Get("otsing")}, "tp": {"nimi"}, "page": {"2"}}, nil
}

// files reads the names of the subtitle files an archive lists, each linked for direct download from the same archive.
func (p *subClub) files(ctx context.Context, id string) ([]string, bool, error) {
	doc, err := p.page(ctx, "/subtitles_archivecontent.php", url.Values{"id": {id}}, subClubListLimit)
	if err != nil {
		return nil, false, err
	}
	files := []string{}
	listed, supported := false, false
	doc.Find("a[href]").Each(func(_ int, link *goquery.Selection) {
		archive, name := p.downLink("/subtitles_archivecontent.php", link.AttrOr("href", ""))
		if archive != id || name == "" {
			return
		}
		listed = true
		if sidecarFormats[strings.ToLower(path.Ext(name))] == "" {
			return
		}
		supported = true
		if subClubName(name) && len(id)+1+len(name) <= maxFileIDBytes && len(files) < subClubFiles && !slices.Contains(files, name) {
			files = append(files, name)
		}
	})
	// An empty list or a supported file without a usable direct link needs the archive.
	return files, len(files) == 0 && (!listed || supported), nil
}

// downLink reads a same-site down.php link as its archive ID and, for one file of the archive, the file name.
func (p *subClub) downLink(page, href string) (id, name string) {
	base, err := url.Parse(p.api.endpoint + page)
	if err != nil {
		return "", ""
	}
	link, err := base.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", ""
	}
	params, err := url.ParseQuery(link.RawQuery)
	link.RawQuery = ""
	if err != nil || sitePath(p.api.endpoint, link.String()) != "/down.php" || len(params["id"]) != 1 || !subClubID.MatchString(params.Get("id")) {
		return "", ""
	}
	switch encoded := params["filename"]; {
	case len(params) == 1:
		return params.Get("id"), ""
	case len(params) == 2 && len(encoded) == 1:
		decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(encoded[0], " ", "+"))
		if err != nil || len(decoded) == 0 {
			return "", ""
		}
		return params.Get("id"), string(decoded)
	}
	return "", ""
}

// subClubName accepts a plain subtitle file name, never a path.
func subClubName(name string) bool {
	return name != "" && len(name) <= maxFileIDBytes && utf8.ValidString(name) && !strings.HasPrefix(name, ".") &&
		!strings.ContainsAny(name, `/\`) && strings.IndexFunc(name, unicode.IsControl) < 0 && sidecarFormats[strings.ToLower(path.Ext(name))] != ""
}

func (p *subClub) page(ctx context.Context, route string, params url.Values, limit int) (*goquery.Document, error) {
	data, _, err := p.api.get(ctx, route, params, limit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("SubClub.eu returned an unreadable page")
	}
	return doc, nil
}

// Download fetches one listed file of an archive, or the whole archive for an ID without a file name, rebuilding
// the route on the configured site from the ID alone.
func (p *subClub) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := subClubFile.FindStringSubmatch(fileID)
	if parts == nil || len(fileID) > maxFileIDBytes || (parts[2] != "" && !subClubName(parts[2])) {
		return Downloaded{}, fmt.Errorf("%w: a SubClub.eu subtitle ID is required", ErrInvalid)
	}
	route := "/down.php?id=" + parts[1]
	key := p.api.endpoint + route
	if parts[2] == "" {
		if cached, ok := recentDownloads.recall(key); ok {
			return cached, nil
		}
	} else {
		route += "&filename=" + url.QueryEscape(base64.StdEncoding.EncodeToString([]byte(parts[2])))
	}
	data, header, err := p.api.get(ctx, route, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if webPage(data, header) || bytes.Equal(bytes.TrimSpace(data), []byte("Faili ei leitud.")) {
		return Downloaded{}, errors.New("SubClub.eu no longer has this subtitle. It may have been removed")
	}
	download := Downloaded{Data: data, FileName: parts[2]}
	if parts[2] == "" {
		download.FileName = attachmentName(header)
		recentDownloads.remember(key, download)
	}
	return download, nil
}

// Test searches a well-known title and checks the site lists it.
func (p *subClub) Test(ctx context.Context) (string, error) {
	rows, _, err := p.rows(ctx, url.Values{"otsing": {"The Matrix"}})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", errors.New("SubClub.eu returned no search results; check the site URL")
	}
	return "Site reachable", nil
}
