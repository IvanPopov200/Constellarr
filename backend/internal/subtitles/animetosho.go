package subtitles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ulikunitz/xz"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeAnimeTosho = "animetosho"
	animeToshoEndpoint     = "https://feed.animetosho.net"
	animeToshoStorage      = "https://storage.animetosho.net"
	// animeToshoFeedLimit bounds the releases one feed search lists, and animeToshoDetails the releases read in full.
	animeToshoFeedLimit = 25
	animeToshoDetails   = 3
	// animeToshoDictCap bounds the memory a compressed subtitle's dictionary may claim.
	animeToshoDictCap = 16 << 20
)

// animeToshoInterval paces the public feed and its file storage per endpoint.
var animeToshoInterval = time.Second

var (
	animeToshoID      = regexp.MustCompile(`^([1-9][0-9]{0,11})/([1-9][0-9]{0,11})/([1-9][0-9]{0,11})$`)
	animeToshoFile    = regexp.MustCompile(`^/attachments/[0-9a-f]{1,8}/[0-9a-f]{1,8}\.xz$`)
	animeToshoGroups  = regexp.MustCompile(`^(?:\s*\[[^\]]*\])+\s*`)
	animeToshoHearing = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:cc|sdh|hearing[ ._-]?impaired)(?:[^\p{L}]|$)`)
	animeToshoSigns   = regexp.MustCompile(`(?i)\bsigns\b(?:\s*(?:&|and|/|\+)\s*songs|\W*$|\s+only\b)`)
	animeToshoBrazil  = regexp.MustCompile(`(?i)\bbr\b|brazil`)
)

// animeTosho reads AnimeTosho's public JSON feed, which lists anime releases with the subtitle tracks extracted
// from their video files.
type animeTosho struct {
	id    string
	name  string
	api   *keyedAPI
	files *keyedAPI
}

type animeToshoEntry struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	Title  string `json:"title"`
}

type animeToshoAttachment struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
	URL  string `json:"url"`
	Info struct {
		Code     string `json:"language_code"`
		Language string `json:"language"`
		Name     string `json:"name"`
		Forced   bool   `json:"forced"`
		Format   string `json:"format"`
	} `json:"info"`
}

type animeToshoFileEntry struct {
	ID          int64                  `json:"id"`
	Filename    string                 `json:"filename"`
	Attachments []animeToshoAttachment `json:"attachments"`
}

type animeToshoDetail struct {
	ID          int64                  `json:"id"`
	Status      string                 `json:"status"`
	Files       []animeToshoFileEntry  `json:"files"`
	Attachments []animeToshoAttachment `json:"attachments"`
}

type animeToshoCandidate struct {
	entry animeToshoEntry
	rank  int
}

func newAnimeTosho(cfg Provider, client *http.Client) (*animeTosho, error) {
	api, err := newKeyedAPI("AnimeTosho", cfg, client, animeToshoEndpoint, "", "", animeToshoInterval)
	if err != nil {
		return nil, err
	}
	// The official feed links files on its storage host; a custom endpoint must serve them itself.
	storage := api.endpoint
	if strings.EqualFold(storage, animeToshoEndpoint) {
		storage = animeToshoStorage
	}
	files, err := newKeyedAPI("AnimeTosho", Provider{ID: cfg.ID, Name: cfg.Name, Settings: map[string]string{"endpoint": storage}}, client, storage, "", "", animeToshoInterval)
	if err != nil {
		return nil, err
	}
	files.limiter = api.limiter
	api.client.CheckRedirect = guardedRedirects(func(next *http.Request, _ []*http.Request) error {
		target := *next.URL
		target.RawQuery = ""
		if route := sitePath(api.endpoint, target.String()); route != "/feed/json" && route != "/json" {
			return fmt.Errorf("%w: refusing an AnimeTosho redirect away from its feed", ErrUnsafe)
		}
		return nil
	})
	files.client.CheckRedirect = guardedRedirects(func(next *http.Request, _ []*http.Request) error {
		if !animeToshoFile.MatchString(sitePath(files.endpoint, next.URL.String())) {
			return fmt.Errorf("%w: refusing an AnimeTosho file redirect away from its subtitle storage", ErrUnsafe)
		}
		return nil
	})
	api.status = func(route string, response *http.Response) error {
		if response.StatusCode == http.StatusNotFound && route == "/json" {
			return fmt.Errorf("%w: AnimeTosho no longer lists this release", ErrNotFound)
		}
		return providerStatusError("AnimeTosho", response)
	}
	files.status = func(_ string, response *http.Response) error {
		if response.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%w: AnimeTosho no longer has this subtitle file", ErrNotFound)
		}
		return statusOnlyError("AnimeTosho", response)
	}
	return &animeTosho{id: cfg.ID, name: cfg.Name, api: api, files: files}, nil
}

func (p *animeTosho) ID() string   { return p.id }
func (p *animeTosho) Name() string { return p.name }

// Search lists completed releases named like the movie or the series and episode, falling back to the series title
// for season packs, then reads the best few releases for the one video file that is exactly the wanted media.
func (p *animeTosho) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	title, episode := strings.TrimSpace(query.Query), query.Type == KindEpisode
	if title == "" || len(query.Languages) == 0 || (episode && (query.Season <= 0 || query.Episode <= 0)) || (!episode && query.Type != KindMovie) {
		return []Result{}, nil
	}
	terms := []string{title}
	if episode {
		terms = []string{fmt.Sprintf("%s S%02dE%02d", title, query.Season, query.Episode), title}
	}
	results := []Result{}
	read := map[int64]bool{}
	for _, term := range terms {
		entries, err := p.feed(ctx, term, animeToshoFeedLimit)
		if err != nil {
			return results, err
		}
		var candidates []animeToshoCandidate
		for _, entry := range entries {
			if rank, ok := animeToshoRelevant(query, entry); ok {
				candidates = append(candidates, animeToshoCandidate{entry, rank})
			}
		}
		slices.SortStableFunc(candidates, func(a, b animeToshoCandidate) int { return b.rank - a.rank })
		for _, candidate := range candidates {
			id := candidate.entry.ID
			if read[id] || len(read) >= animeToshoDetails {
				continue
			}
			read[id] = true
			detail, err := p.detail(ctx, id)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return results, err
			}
			file, exact, ok := animeToshoMedia(query, detail)
			if !ok {
				continue
			}
			for _, attachment := range animeToshoTracks(detail, file) {
				if result, ok := p.result(query, detail.ID, file, attachment, exact); ok {
					results = append(results, result)
				}
			}
		}
		if len(read) >= animeToshoDetails || slices.ContainsFunc(results, func(r Result) bool {
			return !r.Forced && hearingAllows(query.hearing, r.HI) && !query.blocked[p.id+"/"+r.FileID]
		}) {
			break
		}
	}
	return results, nil
}

// animeToshoRelevant keeps a completed release named for the movie, or for the series and a season or episode that can
// hold the wanted one. Rank by agreement with the video, keeping feed order for ties.
func animeToshoRelevant(query SearchQuery, entry animeToshoEntry) (int, bool) {
	if entry.Status != "complete" || entry.ID <= 0 {
		return 0, false
	}
	name := animeToshoGroups.ReplaceAllString(entry.Title, "")
	rank, _ := scoreRelease(query.Video, Result{Release: name}, 0)
	if query.Type == KindMovie {
		exact, ok := subtitleCatIdentity(query, name)
		if exact {
			rank += 100
		}
		return rank, ok
	}
	identity, parsed := library.ParseEpisode(name)
	if !parsed || !sameName(identity.Title, query.Query) || episodeReleaseConflict(query, identity) {
		return 0, false
	}
	return rank, true
}

// animeToshoMedia finds the release's one video file that is the wanted movie or episode. It is exact for the series
// and only that episode, or the movie title with its year, without a conflicting cut.
func animeToshoMedia(query SearchQuery, detail animeToshoDetail) (animeToshoFileEntry, bool, bool) {
	var found []animeToshoFileEntry
	exact := false
	for _, file := range detail.Files {
		name := animeToshoGroups.ReplaceAllString(path.Base(strings.ReplaceAll(file.Filename, "\\", "/")), "")
		match, ok := subtitleCatIdentity(query, name)
		if ok && (query.Type == KindMovie || match) {
			found, exact = append(found, file), match && !conflicts(query, name, 0)
		}
	}
	// Two files claiming the same media leave no way to tell which one the video is.
	if len(found) != 1 {
		return animeToshoFileEntry{}, false, false
	}
	return found[0], exact, true
}

// animeToshoTracks lists a file's subtitle tracks; the feed lists a single-file release's tracks on the release.
func animeToshoTracks(detail animeToshoDetail, file animeToshoFileEntry) []animeToshoAttachment {
	tracks := file.Attachments
	if len(detail.Files) == 1 {
		tracks = append(slices.Clip(tracks), detail.Attachments...)
	}
	return slices.DeleteFunc(slices.Clone(tracks), func(track animeToshoAttachment) bool { return track.Type != "subtitle" || track.ID <= 0 })
}

// result describes one subtitle track in a wanted language. Tracks without a stated language are skipped.
func (p *animeTosho) result(query SearchQuery, release int64, file animeToshoFileEntry, track animeToshoAttachment, exact bool) (Result, bool) {
	tag, ok := NormalizeLanguage(track.Info.Code)
	if !ok {
		return Result{}, false
	}
	label := strings.TrimSpace(track.Info.Language + " " + track.Info.Name)
	if tag == "pt" && animeToshoBrazil.MatchString(label) {
		tag = "pt-BR"
	}
	format := strings.ToLower(track.Info.Format)
	if format == "webvtt" {
		format = "vtt"
	}
	if !slices.Contains([]string{"srt", "ass", "ssa", "vtt"}, format) || !slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(tag, want) }) {
		return Result{}, false
	}
	id := fmt.Sprintf("%d/%d/%d", release, file.ID, track.ID)
	stem := strings.TrimSuffix(path.Base(strings.ReplaceAll(file.Filename, "\\", "/")), path.Ext(file.Filename))
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       id,
		SubtitleID:   id,
		Language:     tag,
		Format:       format,
		HI:           animeToshoHearing.MatchString(label),
		Forced:       track.Info.Forced || legendasForced.MatchString(label) || animeToshoSigns.MatchString(track.Info.Language) || animeToshoSigns.MatchString(track.Info.Name),
		Release:      truncate(stem, maxTextRunes),
		FileName:     truncate(stem+"."+tag+"."+format, maxTextRunes),
		MatchedBy:    matchID,
	}
	if !animeToshoID.MatchString(id) || file.ID <= 0 || p.fileRoute(track.URL) == "" {
		return Result{}, false
	}
	if !exact {
		result.MatchedBy, result.verifiedOnly = matchTitle, true
	}
	return result, true
}

func (p *animeTosho) feed(ctx context.Context, terms string, limit int) ([]animeToshoEntry, error) {
	var entries []animeToshoEntry
	err := p.api.getJSON(ctx, "/feed/json", url.Values{"q": {terms}, "limit": {strconv.Itoa(limit)}}, &entries)
	return entries, err
}

func (p *animeTosho) detail(ctx context.Context, id int64) (animeToshoDetail, error) {
	var detail animeToshoDetail
	if err := p.api.getJSON(ctx, "/json", url.Values{"show": {"torrent"}, "id": {strconv.FormatInt(id, 10)}}, &detail); err != nil {
		return animeToshoDetail{}, err
	}
	if detail.ID != id || detail.Status != "complete" {
		return animeToshoDetail{}, fmt.Errorf("%w: AnimeTosho no longer lists this release", ErrNotFound)
	}
	return detail, nil
}

// Download rereads the release, which must still list the track for the same file, and fetches its compressed
// subtitle from the approved storage. The ID holds the release, file and track numbers, so a fresh process can
// rebuild every request.
func (p *animeTosho) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := animeToshoID.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: an AnimeTosho subtitle ID is required", ErrInvalid)
	}
	release, _ := strconv.ParseInt(parts[1], 10, 64)
	detail, err := p.detail(ctx, release)
	if err != nil {
		return Downloaded{}, err
	}
	index := slices.IndexFunc(detail.Files, func(file animeToshoFileEntry) bool { return strconv.FormatInt(file.ID, 10) == parts[2] })
	if index < 0 {
		return Downloaded{}, fmt.Errorf("%w: AnimeTosho no longer lists this subtitle", ErrNotFound)
	}
	file := detail.Files[index]
	tracks := animeToshoTracks(detail, file)
	index = slices.IndexFunc(tracks, func(track animeToshoAttachment) bool { return strconv.FormatInt(track.ID, 10) == parts[3] })
	if index < 0 {
		return Downloaded{}, fmt.Errorf("%w: AnimeTosho no longer lists this subtitle", ErrNotFound)
	}
	route := p.fileRoute(tracks[index].URL)
	if route == "" {
		return Downloaded{}, fmt.Errorf("%w: AnimeTosho returned a subtitle link outside its subtitle storage", ErrUnsafe)
	}
	data, _, err := p.files.get(ctx, route, nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	data, err = animeToshoUnpack(data)
	if err != nil {
		return Downloaded{}, err
	}
	stem := strings.TrimSuffix(path.Base(strings.ReplaceAll(file.Filename, "\\", "/")), path.Ext(file.Filename))
	return Downloaded{Data: data, FileName: truncate(stem+"."+strings.ToLower(tracks[index].Info.Format), maxTextRunes)}, nil
}

// fileRoute is a subtitle link's route on the approved storage, without the file name query that only labels it,
// or empty for any other link.
func (p *animeTosho) fileRoute(link string) string {
	target, err := url.Parse(link)
	if err != nil {
		return ""
	}
	target.RawQuery, target.ForceQuery, target.Fragment = "", false, ""
	if route := sitePath(p.files.endpoint, target.String()); animeToshoFile.MatchString(route) {
		return route
	}
	return ""
}

// animeToshoUnpack decompresses one XZ stream with a bounded dictionary and output.
func animeToshoUnpack(data []byte) ([]byte, error) {
	reader, err := xz.ReaderConfig{DictCap: animeToshoDictCap, SingleStream: true}.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("AnimeTosho returned a subtitle file that is not XZ compressed")
	}
	out, err := io.ReadAll(io.LimitReader(reader, maxSubtitleBytes+1))
	if err != nil {
		return nil, errors.New("AnimeTosho returned a damaged or oversized compressed subtitle")
	}
	if len(out) > maxSubtitleBytes {
		return nil, fmt.Errorf("%w: AnimeTosho subtitle exceeds %d bytes", ErrInvalid, maxSubtitleBytes)
	}
	return out, nil
}

// Test searches the feed for a well-known title and needs one listed release.
func (p *animeTosho) Test(ctx context.Context) (string, error) {
	entries, err := p.feed(ctx, "Naruto", 1)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", errors.New("AnimeTosho returned no releases; check the API URL")
	}
	return "Feed reachable", nil
}
