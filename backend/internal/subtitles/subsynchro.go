package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	providerTypeSubSynchro = "subsynchro"
	subSynchroEndpoint     = "https://www.subsynchro.com"
)

// subSynchroInterval paces the public site per endpoint.
var subSynchroInterval = 2 * time.Second

var (
	subSynchroLink = regexp.MustCompile(`^/telecharger-le-fichier-([1-9][0-9]{0,9}-[a-z0-9][a-z0-9_-]{0,110})\.html$`)
	subSynchroFile = regexp.MustCompile(`^([1-9][0-9]{0,9})-[a-z0-9][a-z0-9_-]{0,110}$`)
)

// subSynchro reads the JSON search of SubSynchro, French movie subtitles, by title and year.
type subSynchro struct {
	id    string
	name  string
	api   *keyedAPI
	movie *Video
}

type subSynchroEntry struct {
	ID            flexInt    `json:"id_fichier"`
	Title         string     `json:"titre"`
	OriginalTitle string     `json:"titre_original"`
	Year          flexString `json:"date"`
	Release       string     `json:"release"`
	FileName      string     `json:"filename"`
	Downloads     flexInt    `json:"nb"`
	Link          string     `json:"telechargement"`
}

func newSubSynchro(cfg Provider, client *http.Client) (*subSynchro, error) {
	api, err := newKeyedAPI("SubSynchro", cfg, client, subSynchroEndpoint, "", "", subSynchroInterval)
	if err != nil {
		return nil, err
	}
	// Downloads are served in a cookie session, as a browser gets one.
	api.client.Jar, _ = cookiejar.New(nil)
	api.client.CheckRedirect = sameOriginRedirects
	api.headers = http.Header{"Referer": {api.endpoint + "/"}}
	return &subSynchro{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subSynchro) ID() string   { return p.id }
func (p *subSynchro) Name() string { return p.name }

// Search lists the files of the movie with the exact title, French or original, and year. A listed release that
// starts with the title and the year, or no year, is exact; an archive or another name stays manual until
// verifyMovies finds the file in the archive.
func (p *subSynchro) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title := strings.TrimSpace(query.Query)
	if title == "" || query.Type != KindMovie || query.Year <= 0 || len(requestedSiteLanguages(query.Languages, map[string]string{"fr": "fr"})) == 0 {
		return []Result{}, nil
	}
	entries, err := p.search(ctx, title, query.Year)
	if err != nil {
		return nil, err
	}
	results := []Result{}
	for _, entry := range entries {
		link := subSynchroLink.FindStringSubmatch(sitePath(p.api.endpoint, entry.Link))
		names := append([]string{entry.OriginalTitle, entry.Title}, strings.Split(entry.Title, " - ")...)
		if link == nil || !strings.HasPrefix(link[1], entry.ID.String()+"-") || atoi(entry.Year.String()) != query.Year ||
			!slices.ContainsFunc(names, func(name string) bool { return sameName(name, title) }) ||
			slices.ContainsFunc(results, func(r Result) bool { return r.FileID == link[1] }) {
			continue
		}
		release := cmp.Or(strings.TrimSpace(entry.Release), strings.TrimSuffix(entry.FileName, path.Ext(entry.FileName)))
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       link[1],
			SubtitleID:   entry.ID.String(),
			Language:     "fr",
			Downloads:    int(entry.Downloads),
			Release:      truncate(release, maxTextRunes),
			FileName:     truncate(entry.FileName, maxTextRunes),
			MatchedBy:    matchID,
		}
		if !namesTitle(query, release) || strings.EqualFold(path.Ext(entry.FileName), ".zip") {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	// An exact listing of the video's release needs no archive read.
	if slices.ContainsFunc(results, func(r Result) bool {
		_, match := scoreRelease(query.Video, r, 0)
		return !r.verifiedOnly && match == matchRelease && hearingAllows(query.hearing, r.HI) &&
			!query.blocked[r.ProviderID+"/"+r.FileID] && !conflicts(query, r.Release, r.FPS)
	}) {
		return results, nil
	}
	return verifyMovies(ctx, p.Download, query, results)
}

// namesTitle reports a release that starts with the exact title followed by the year or by a word that is no year.
func namesTitle(query SearchQuery, name string) bool {
	words, title := nameWords(name), nameWords(query.Query)
	if len(title) == 0 || len(words) <= len(title) || !slices.Equal(words[:len(title)], title) {
		return false
	}
	next := words[len(title)]
	return next == strconv.Itoa(query.Year) || !yearToken.MatchString(next)
}

func (p *subSynchro) search(ctx context.Context, title string, year int) ([]subSynchroEntry, error) {
	data, _, err := p.api.get(ctx, "/include/ajax/subMarin.php", url.Values{"title": {title}, "year": {strconv.Itoa(year)}}, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	// A title the site does not know can get an empty body instead of an empty list.
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var body struct {
		Status flexInt           `json:"status"`
		Data   []subSynchroEntry `json:"data"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, errors.New("SubSynchro returned an unreadable response")
	}
	if body.Status != http.StatusOK {
		return nil, nil
	}
	return body.Data, nil
}

// Download requests the listed file page, which answers with the subtitle archive. Some files answer with a blank
// or notice page instead, which is refused and never reused.
func (p *subSynchro) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !subSynchroFile.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a SubSynchro subtitle ID is required", ErrInvalid)
	}
	route := "/telecharger-le-fichier-" + fileID + ".html"
	key := p.api.endpoint + route
	if downloaded, ok := recentDownloads.recall(key); ok {
		return downloaded, nil
	}
	// A queued job has a fresh cookie jar. Reopen the movie listing before requesting its file.
	if p.movie != nil {
		results, err := p.Search(ctx, searchQuery(*p.movie, []string{"fr"}, maxSearchResults))
		if err != nil {
			return Downloaded{}, err
		}
		if !slices.ContainsFunc(results, func(r Result) bool { return r.FileID == fileID }) {
			return Downloaded{}, fmt.Errorf("%w: SubSynchro no longer lists this file for the movie", ErrNotFound)
		}
	}
	data, header, err := p.api.get(ctx, route, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if archiveKind(data) == "" {
		return Downloaded{}, errors.New("SubSynchro returned a page instead of the subtitle archive. The file may be unavailable")
	}
	downloaded := Downloaded{Data: data, FileName: attachmentName(header)}
	recentDownloads.remember(key, downloaded)
	return downloaded, nil
}

// Test searches a well-known movie and checks the site lists files for it.
func (p *subSynchro) Test(ctx context.Context) (string, error) {
	entries, err := p.search(ctx, "Inception", 2010)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", errors.New("SubSynchro returned no subtitles for a well-known movie; check the site URL")
	}
	return "Site reachable", nil
}
