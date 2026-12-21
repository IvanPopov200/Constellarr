package subtitles

import (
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

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeTsukiHime = "tsukihime"
	tsukiHimeEndpoint     = "https://api.tsukihime.org/v1"
	tsukiHimeStorage      = "https://storage.tsukihime.org"
	// tsukiHimeAnimes bounds the catalog matches one title search lists, tsukiHimeReleases the releases one movie or
	// episode lists, and tsukiHimeDetails the releases read in full.
	tsukiHimeAnimes   = 20
	tsukiHimeReleases = 50
	tsukiHimeDetails  = 3
)

// tsukiHimeInterval paces the public API and its file storage per endpoint.
var tsukiHimeInterval = time.Second

var (
	tsukiHimeAPIRoute   = regexp.MustCompile(`^/(?:animes|torrents)(?:/[0-9]+)*(?:/episodes/[0-9]+)?$`)
	tsukiHimeFile       = regexp.MustCompile(`^/(?:tosho/)?attach/[0-9A-F]{8}/[1-9][0-9]*\.xz$`)
	tsukiHimeAnimeEp    = regexp.MustCompile(`^(.*?)\s+-\s+0*([1-9][0-9]{0,3})(?:v[0-9])?(?:$|[\s\[(])`)
	tsukiHimeSeason     = regexp.MustCompile(`(?i)\s+(?:([1-9][0-9]?)(?:st|nd|rd|th)\s+season|season\s*([1-9][0-9]?)|s([1-9][0-9]?))$`)
	tsukiHimeApostrophe = strings.NewReplacer("'", "", "’", "", "`", "")
	tsukiHimeVideo      = map[string]bool{".mkv": true, ".mp4": true, ".avi": true, ".m2ts": true, ".ts": true, ".webm": true}
	tsukiHimeLatin      = regexp.MustCompile(`(?i)latin|latam|\b419\b`)
	tsukiHimeSpain      = regexp.MustCompile(`(?i)spain|españa|castilian|european`)
)

// tsukiHime reads TsukiHime's public API, which lists anime releases with the subtitle tracks extracted from their
// video files.
type tsukiHime struct {
	id    string
	name  string
	api   *keyedAPI
	files *keyedAPI
}

type tsukiHimeAnime struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	EnglishTitle string `json:"english_title"`
	ReleaseYear  int    `json:"release_year"`
	IsMovie      int    `json:"is_movie"`
}

type tsukiHimeAttachment struct {
	ID   int64 `json:"id"`
	Type int   `json:"type"`
	Info struct {
		Codec  string `json:"codec"`
		Lang   string `json:"lang"`
		Name   string `json:"name"`
		Forced int    `json:"forced"`
		Cached *int   `json:"cached"`
	} `json:"info"`
}

type tsukiHimeFileEntry struct {
	ID          int64                 `json:"id"`
	Filename    string                `json:"filename"`
	Attachments []tsukiHimeAttachment `json:"attachments"`
}

type tsukiHimeRelease struct {
	ID         int64                `json:"id"`
	State      string               `json:"state"`
	Name       string               `json:"name"`
	Sublangs   []string             `json:"sublangs"`
	EpisodeNo  int                  `json:"episode_no"`
	AnimeTosho bool                 `json:"animetosho"`
	Anime      *tsukiHimeAnime      `json:"anime"`
	Files      []tsukiHimeFileEntry `json:"files"`
}

type tsukiHimeCatalog struct {
	Results []tsukiHimeAnime `json:"results"`
}

type tsukiHimeListing struct {
	Results []tsukiHimeRelease `json:"results"`
	Anime   *tsukiHimeAnime    `json:"anime"`
	Episode *struct {
		AnimeID    int64 `json:"anime_id"`
		EpisodeNum int   `json:"episode_num"`
	} `json:"episode"`
}

// tsukiHimeMatch is what one release or file name says about the wanted media.
type tsukiHimeMatch int

const (
	tsukiHimeConflict tsukiHimeMatch = iota - 1
	tsukiHimeSilent
	tsukiHimeTitled
	tsukiHimeExact
)

func newTsukiHime(cfg Provider, client *http.Client) (*tsukiHime, error) {
	api, err := newKeyedAPI("TsukiHime", cfg, client, tsukiHimeEndpoint, "", "", tsukiHimeInterval)
	if err != nil {
		return nil, err
	}
	// The official API serves files from its storage host; a custom API URL must serve them beside its /v1 routes.
	storage := strings.TrimSuffix(api.endpoint, "/v1")
	if strings.EqualFold(api.endpoint, tsukiHimeEndpoint) {
		storage = tsukiHimeStorage
	}
	files, err := newKeyedAPI("TsukiHime", Provider{ID: cfg.ID, Name: cfg.Name, Settings: map[string]string{"endpoint": storage}}, client, storage, "", "", tsukiHimeInterval)
	if err != nil {
		return nil, err
	}
	files.limiter = api.limiter
	api.client.CheckRedirect = guardedRedirects(func(next *http.Request, _ []*http.Request) error {
		target := *next.URL
		target.RawQuery = ""
		if !tsukiHimeAPIRoute.MatchString(sitePath(api.endpoint, target.String())) {
			return fmt.Errorf("%w: refusing a TsukiHime redirect away from its API", ErrUnsafe)
		}
		return nil
	})
	files.client.CheckRedirect = guardedRedirects(func(next *http.Request, _ []*http.Request) error {
		if !tsukiHimeFile.MatchString(sitePath(files.endpoint, next.URL.String())) {
			return fmt.Errorf("%w: refusing a TsukiHime file redirect away from its subtitle storage", ErrUnsafe)
		}
		return nil
	})
	api.status = func(route string, response *http.Response) error {
		switch {
		case response.StatusCode == http.StatusNotFound && strings.HasPrefix(route, "/torrents/"):
			return fmt.Errorf("%w: TsukiHime no longer lists this release", ErrNotFound)
		case response.StatusCode == http.StatusNotFound && strings.HasPrefix(route, "/animes/"):
			// An unknown anime or episode lists nothing.
			return nil
		}
		return statusOnlyError("TsukiHime", response)
	}
	files.status = func(_ string, response *http.Response) error {
		if response.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%w: TsukiHime no longer has this subtitle file", ErrNotFound)
		}
		return statusOnlyError("TsukiHime", response)
	}
	return &tsukiHime{id: cfg.ID, name: cfg.Name, api: api, files: files}, nil
}

func (p *tsukiHime) ID() string   { return p.id }
func (p *tsukiHime) Name() string { return p.name }

// Search finds the one catalog anime for the movie, or for the series and season, lists its completed releases of
// the movie or episode, and reads the best few for the one video file that is the wanted media.
func (p *tsukiHime) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if len([]rune(title)) < 2 || len(query.Languages) == 0 || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) {
		return []Result{}, nil
	}
	anime, ok, err := p.anime(ctx, query)
	if err != nil || !ok {
		return []Result{}, err
	}
	releases, err := p.releases(ctx, query, anime)
	if err != nil {
		return []Result{}, err
	}
	bases := tsukiHimeBases(query.Query, anime.Title, anime.EnglishTitle)
	type candidate struct {
		release tsukiHimeRelease
		rank    int
	}
	var candidates []candidate
	for _, release := range releases {
		name := tsukiHimeReleaseName(release.Name)
		match := tsukiHimeName(query, bases, name, false)
		if release.ID <= 0 || release.State != "completed" || match == tsukiHimeConflict || (episode && release.EpisodeNo != query.Episode) ||
			!slices.ContainsFunc(release.Sublangs, func(code string) bool { return tsukiHimeWanted(query, code) }) {
			continue
		}
		rank, _ := scoreRelease(query.Video, Result{Release: name}, 0)
		candidates = append(candidates, candidate{release, rank + 100*int(match)})
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return b.rank - a.rank })
	results := []Result{}
	for _, candidate := range candidates[:min(len(candidates), tsukiHimeDetails)] {
		detail, err := p.detail(ctx, candidate.release.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return results, err
		}
		if detail.Anime == nil || detail.Anime.ID != anime.ID || (episode && detail.EpisodeNo != query.Episode) {
			continue
		}
		file, release, exact, ok := tsukiHimeMedia(query, bases, detail)
		if !ok {
			continue
		}
		for _, track := range file.Attachments {
			if result, ok := p.result(query, detail.ID, file, track, release, exact); ok && len(results) < maxSearchResults {
				results = append(results, result)
			}
		}
	}
	return results, nil
}

// anime searches the catalog for the video's kind and keeps the one anime named for the movie, or the series and
// season. A movie's year must agree when both are known; a title found more than once finds nothing.
func (p *tsukiHime) anime(ctx context.Context, query SearchQuery) (tsukiHimeAnime, bool, error) {
	movie, kind := query.Type == KindMovie, "0"
	if movie {
		kind = "1"
	}
	var listing tsukiHimeCatalog
	if err := p.api.getJSON(ctx, "/animes", url.Values{"q": {strings.TrimSpace(query.Query)}, "limit": {strconv.Itoa(tsukiHimeAnimes)}, "is_movie": {kind}}, &listing); err != nil {
		return tsukiHimeAnime{}, false, err
	}
	var found []tsukiHimeAnime
	for _, anime := range listing.Results {
		if anime.ID > 0 && (anime.IsMovie == 1) == movie && seasonNamed(query, anime.Title, anime.EnglishTitle) &&
			!(movie && query.Year > 0 && anime.ReleaseYear > 0 && anime.ReleaseYear != query.Year) &&
			!slices.ContainsFunc(found, func(a tsukiHimeAnime) bool { return a.ID == anime.ID }) {
			found = append(found, anime)
		}
	}
	// A first season shares its title with remakes; only the series year can tell them apart.
	if len(found) > 1 && !movie && query.Season == 1 && query.Year > 0 {
		found = slices.DeleteFunc(found, func(a tsukiHimeAnime) bool { return a.ReleaseYear != query.Year })
	}
	if len(found) != 1 {
		return tsukiHimeAnime{}, false, nil
	}
	return found[0], true, nil
}

// releases lists the anime's releases of the episode, or of the movie, once the response names the same anime and
// episode.
func (p *tsukiHime) releases(ctx context.Context, query SearchQuery, anime tsukiHimeAnime) ([]tsukiHimeRelease, error) {
	route := "/animes/" + strconv.FormatInt(anime.ID, 10)
	if query.Type == KindEpisode {
		route += "/episodes/" + strconv.Itoa(query.Episode)
	}
	var listing tsukiHimeListing
	if err := p.api.getJSON(ctx, route, url.Values{"limit": {strconv.Itoa(tsukiHimeReleases)}}, &listing); err != nil {
		return nil, err
	}
	if listing.Anime == nil || listing.Anime.ID != anime.ID || (query.Type == KindMovie && listing.Anime.IsMovie != 1) ||
		(query.Type == KindEpisode && (listing.Episode == nil || listing.Episode.AnimeID != anime.ID || listing.Episode.EpisodeNum != query.Episode)) {
		return nil, nil
	}
	return listing.Results, nil
}

// tsukiHimeMedia finds the release's one video file with subtitle tracks that is the wanted media. A single video's
// release name counts as evidence too; a name for other media rules the file out. It returns the name to score.
func tsukiHimeMedia(query SearchQuery, bases []string, detail tsukiHimeRelease) (tsukiHimeFileEntry, string, bool, bool) {
	var videos []tsukiHimeFileEntry
	for _, file := range detail.Files {
		if tsukiHimeVideo[strings.ToLower(path.Ext(file.Filename))] {
			videos = append(videos, file)
		}
	}
	var found []tsukiHimeFileEntry
	match := tsukiHimeSilent
	release := tsukiHimeReleaseName(detail.Name)
	for _, file := range videos {
		if !slices.ContainsFunc(file.Attachments, func(a tsukiHimeAttachment) bool { return a.Type == 1 }) {
			continue
		}
		name := animeToshoGroups.ReplaceAllString(tsukiHimeStem(file.Filename), "")
		fileMatch := tsukiHimeName(query, bases, name, true)
		if query.Type == KindMovie && fileMatch < tsukiHimeTitled {
			continue
		}
		if len(videos) == 1 {
			if releaseMatch := tsukiHimeName(query, bases, release, false); releaseMatch == tsukiHimeConflict || fileMatch == tsukiHimeConflict {
				fileMatch = tsukiHimeConflict
			} else {
				fileMatch = max(fileMatch, releaseMatch)
			}
		}
		if fileMatch >= tsukiHimeTitled {
			found, match = append(found, file), fileMatch
		}
	}
	// Two files claiming the same media leave no way to tell which one the video is.
	if len(found) != 1 {
		return tsukiHimeFileEntry{}, "", false, false
	}
	stem := tsukiHimeStem(found[0].Filename)
	if len(videos) > 1 {
		release = animeToshoGroups.ReplaceAllString(stem, "")
	}
	return found[0], release, match == tsukiHimeExact && !conflicts(query, release, 0) && !conflicts(query, stem, 0), true
}

// tsukiHimeName reads a release or file name. It is exact for the movie title and year, or the series title with
// only the wanted episode and season, titled when the title fits without that evidence, silent when it names neither
// and a conflict when it names another title, year, season or episode. An abbreviated title is silent.
func tsukiHimeName(query SearchQuery, bases []string, name string, file bool) tsukiHimeMatch {
	if query.Type == KindMovie {
		match := tsukiHimeSilent
		for _, base := range bases {
			named := query
			named.Query = base
			if exact, ok := subtitleCatIdentity(named, name); exact {
				match = tsukiHimeExact
			} else if ok {
				match = max(match, tsukiHimeTitled)
			}
		}
		_, episodic := library.ParseEpisode(name)
		if match == tsukiHimeSilent && (episodic || (query.Year > 0 && slices.ContainsFunc(yearToken.FindAllString(name, -1), func(year string) bool { return year != strconv.Itoa(query.Year) }))) {
			return tsukiHimeConflict
		}
		return match
	}
	title, season, numbers, ok := tsukiHimeEpisode(name)
	if !ok {
		return tsukiHimeSilent
	}
	// A season pack can contain the episode, but a season-only file may be an extra.
	if (file || len(numbers) > 0) && !slices.Equal(numbers, []int{query.Episode}) || (season != 0 && season != query.Season) {
		return tsukiHimeConflict
	}
	words := tsukiHimeWords(title)
	if !slices.ContainsFunc(bases, func(base string) bool { return slices.Equal(words, tsukiHimeWords(base)) }) {
		if slices.ContainsFunc(bases, func(base string) bool {
			return !slices.ContainsFunc(words, func(word string) bool { return !slices.Contains(tsukiHimeWords(base), word) })
		}) {
			return tsukiHimeSilent
		}
		return tsukiHimeConflict
	}
	if len(numbers) == 0 {
		return tsukiHimeSilent
	}
	if season == query.Season || (season == 0 && query.Season == 1) {
		return tsukiHimeExact
	}
	return tsukiHimeTitled
}

// tsukiHimeEpisode reads an anime name such as "Title 2nd Season - 05" or a scene name such as "Title S02E05": its
// title, its stated season, zero when unstated or -1 for specials or conflicting seasons, and its episode numbers.
func tsukiHimeEpisode(name string) (string, int, []int, bool) {
	var title string
	var season int
	var numbers []int
	if parts := tsukiHimeAnimeEp.FindStringSubmatch(name); parts != nil {
		title, numbers = parts[1], []int{atoi(parts[2])}
	} else if identity, ok := library.ParseEpisode(name); ok && identity.Season >= 0 {
		title, season, numbers = identity.Title, identity.Season, identity.Numbers
		if season == 0 {
			return title, -1, numbers, true
		}
	} else {
		return "", 0, nil, false
	}
	if parts := tsukiHimeSeason.FindStringSubmatch(title); parts != nil {
		stated := atoi(parts[1] + parts[2] + parts[3])
		if season > 0 && season != stated {
			stated = -1
		}
		title, season = strings.TrimSpace(title[:len(title)-len(parts[0])]), stated
	}
	return title, season, numbers, true
}

// tsukiHimeBases lists the movie or series names without any season wording.
func tsukiHimeBases(names ...string) []string {
	var bases []string
	for _, name := range names {
		if base := strings.TrimSpace(tsukiHimeSeason.ReplaceAllString(name, "")); base != "" && !slices.Contains(bases, base) {
			bases = append(bases, base)
		}
	}
	return bases
}

func tsukiHimeWords(text string) []string {
	return nameWords(tsukiHimeApostrophe.Replace(text))
}

func tsukiHimeReleaseName(name string) string {
	if ext := path.Ext(name); tsukiHimeVideo[strings.ToLower(ext)] {
		name = strings.TrimSuffix(name, ext)
	}
	return animeToshoGroups.ReplaceAllString(name, "")
}

func tsukiHimeStem(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	return strings.TrimSuffix(name, path.Ext(name))
}

// tsukiHimeWanted reports a release's subtitle language code naming a wanted language, ignoring regions.
func tsukiHimeWanted(query SearchQuery, code string) bool {
	tag, ok := NormalizeLanguage(code)
	return ok && slices.ContainsFunc(query.Languages, func(want string) bool { return languageBase(tag) == languageBase(want) })
}

// tsukiHimeLanguage keeps the Portuguese, Spanish and Chinese variants a track's code or name states, and drops
// other regions.
func tsukiHimeLanguage(code, name string) (string, bool) {
	tag, ok := NormalizeLanguage(code)
	if !ok {
		return "", false
	}
	base, region, _ := strings.Cut(tag, "-")
	switch base {
	case "pt":
		if region == "BR" || animeToshoBrazil.MatchString(name) {
			return "pt-BR", true
		}
	case "es":
		switch {
		case region == "419" || region == "MX" || tsukiHimeLatin.MatchString(name):
			return "es-419", true
		case region == "ES" || tsukiHimeSpain.MatchString(name):
			return "es-ES", true
		}
	case "zh":
		switch {
		case region == "Hant" || region == "TW" || region == "HK" || strings.Contains(strings.ToLower(name), "traditional"):
			return "zh-Hant", true
		case region == "Hans" || region == "CN" || region == "SG" || strings.Contains(strings.ToLower(name), "simplified"):
			return "zh-Hans", true
		}
	}
	return base, true
}

// result describes one cached subtitle track in a wanted language and text format.
func (p *tsukiHime) result(query SearchQuery, release int64, file tsukiHimeFileEntry, track tsukiHimeAttachment, name string, exact bool) (Result, bool) {
	format, ok := tsukiHimeFormat(track)
	tag, known := tsukiHimeLanguage(track.Info.Lang, track.Info.Name)
	// Some releases mark the English track as Japanese. A conflicting language label needs a person.
	label := strings.Join(strings.Fields(track.Info.Name), " ")
	language, _, _ := strings.Cut(label, "[")
	language, _, _ = strings.Cut(language, "(")
	if named := subDLLanguage("", language); named != "" && languageBase(named) != languageBase(tag) {
		tag, exact = named, false
	}
	id := fmt.Sprintf("%d/%d/%d", release, file.ID, track.ID)
	if !ok || !known || !trackID.MatchString(id) || !slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(tag, want) }) {
		return Result{}, false
	}
	stem := tsukiHimeStem(file.Filename)
	if label != "" {
		stem += " [" + label + "]"
	}
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       id,
		SubtitleID:   id,
		Language:     tag,
		Format:       format,
		HI:           animeToshoHearing.MatchString(label),
		Forced:       track.Info.Forced != 0 || legendasForced.MatchString(label) || animeToshoSigns.MatchString(label),
		Release:      truncate(name, maxTextRunes),
		FileName:     truncate(stem, maxTextRunes-16) + "." + tag + "." + format,
		MatchedBy:    matchID,
	}
	if !exact {
		result.MatchedBy, result.verifiedOnly = matchTitle, true
	}
	return result, true
}

// tsukiHimeFormat is a downloadable text subtitle track's format. Fonts, chapters, images and tracks not yet
// extracted to storage are skipped; mirrored tracks leave out the cached flag.
func tsukiHimeFormat(track tsukiHimeAttachment) (string, bool) {
	format := strings.ToLower(track.Info.Codec)
	if format == "webvtt" {
		format = "vtt"
	}
	if track.Type != 1 || track.ID <= 0 || (track.Info.Cached != nil && *track.Info.Cached == 0) || !slices.Contains([]string{"srt", "ass", "ssa", "vtt"}, format) {
		return "", false
	}
	return format, true
}

func (p *tsukiHime) detail(ctx context.Context, id int64) (tsukiHimeRelease, error) {
	var detail tsukiHimeRelease
	if err := p.api.getJSON(ctx, "/torrents/"+strconv.FormatInt(id, 10), nil, &detail); err != nil {
		return tsukiHimeRelease{}, err
	}
	if detail.ID != id || detail.State != "completed" {
		return tsukiHimeRelease{}, fmt.Errorf("%w: TsukiHime no longer lists this release", ErrNotFound)
	}
	return detail, nil
}

// Download rereads the release, which must still list the cached text track on the same file, and fetches its
// compressed subtitle from the fixed storage route for the attachment. The ID holds the release, file and track
// numbers, so a fresh process can rebuild every request.
func (p *tsukiHime) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := trackID.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a TsukiHime subtitle ID is required", ErrInvalid)
	}
	release, _ := strconv.ParseInt(parts[1], 10, 64)
	detail, err := p.detail(ctx, release)
	if err != nil {
		return Downloaded{}, err
	}
	missing := fmt.Errorf("%w: TsukiHime no longer lists this subtitle", ErrNotFound)
	index := slices.IndexFunc(detail.Files, func(file tsukiHimeFileEntry) bool { return strconv.FormatInt(file.ID, 10) == parts[2] })
	if index < 0 {
		return Downloaded{}, missing
	}
	file := detail.Files[index]
	index = slices.IndexFunc(file.Attachments, func(track tsukiHimeAttachment) bool { return strconv.FormatInt(track.ID, 10) == parts[3] })
	if index < 0 {
		return Downloaded{}, missing
	}
	format, ok := tsukiHimeFormat(file.Attachments[index])
	if !ok {
		return Downloaded{}, missing
	}
	id := file.Attachments[index].ID
	route := fmt.Sprintf("/attach/%08X/%d.xz", id, id)
	if detail.AnimeTosho {
		route = "/tosho" + route
	}
	data, _, err := p.files.get(ctx, route, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	if data, err = unpackXZ("TsukiHime", data); err != nil {
		return Downloaded{}, err
	}
	return Downloaded{Data: data, FileName: truncate(tsukiHimeStem(file.Filename), maxTextRunes-4) + "." + format}, nil
}

// Test searches the catalog for a well-known title and needs one listed anime.
func (p *tsukiHime) Test(ctx context.Context) (string, error) {
	var listing tsukiHimeCatalog
	if err := p.api.getJSON(ctx, "/animes", url.Values{"q": {"Naruto"}, "limit": {"1"}}, &listing); err != nil {
		return "", err
	}
	if len(listing.Results) == 0 {
		return "", errors.New("TsukiHime returned no anime; check the API URL")
	}
	return "Catalog reachable", nil
}
