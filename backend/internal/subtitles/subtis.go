package subtitles

import (
	"cmp"
	"context"
	"encoding/json"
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
)

const (
	providerTypeSubtis = "subtis"
	subtisEndpoint     = "https://api.subt.is/v1"
)

// subtisInterval paces the keyless API per endpoint; a search makes up to four lookups.
var subtisInterval = 500 * time.Millisecond

type subtis struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubtis(cfg Provider, client *http.Client) (*subtis, error) {
	api, err := newKeyedAPI("Subtis", cfg, client, subtisEndpoint, "", "", subtisInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	api.status = func(route string, response *http.Response) error {
		switch response.StatusCode {
		case http.StatusNotFound:
			message, _, _ := readProviderMessage(response)
			if strings.Contains(strings.ToLower(message), "subtitle not found") {
				return nil
			}
		case http.StatusBadRequest:
			// The alternative lookup needs a year and resolution even for renamed library files.
			message, _, _ := readProviderMessage(response)
			if strings.HasPrefix(route, "/subtitle/file/alternative/") && strings.HasPrefix(message, "File name is not valid") {
				return nil
			}
		}
		return statusOnlyError("Subtis", response)
	}
	return &subtis{id: cfg.ID, name: cfg.Name, api: api}, nil
}

// sameOriginRedirects keeps keyless API requests on the configured origin.
func sameOriginRedirects(next *http.Request, via []*http.Request) error {
	if len(via) >= maxProviderRedirects || !sameOrigin(via[0].URL, next.URL) {
		return fmt.Errorf("%w: refusing a provider redirect to another site", ErrUnsafe)
	}
	return nil
}

func (p *subtis) ID() string   { return p.id }
func (p *subtis) Name() string { return p.name }

type subtisHit struct {
	Title struct {
		Name   string `json:"title_name"`
		Year   int    `json:"year"`
		IMDbID string `json:"imdb_id"`
		Type   string `json:"type"`
	} `json:"title"`
	Subtitle struct {
		ID           flexInt `json:"id"`
		Valid        *bool   `json:"is_valid"`
		VideoFile    string  `json:"title_file_name"`
		SubtitleFile string  `json:"subtitle_file_name"`
	} `json:"subtitle"`
}

// Search tries the file hash, size, name and then the fuzzy alternative lookup, keeping the first answer that fits the movie.
// Only a hash answer is certain; a size or name answer needs the IMDb ID and the exact file name to download unattended.
func (p *subtis) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	spanish := slices.ContainsFunc(query.Languages, func(language string) bool { return strings.EqualFold(strings.Split(language, "-")[0], "es") })
	name := path.Base(query.fileName)
	if query.Type != KindMovie || !spanish || name == "." || name == "/" || name == ".." {
		return []Result{}, nil
	}
	for _, step := range [][2]string{
		{"hash", "/subtitle/find/file/hash/" + query.MovieHash},
		{"bytes", "/subtitle/find/file/bytes/" + strconv.FormatInt(query.fileSize, 10)},
		{"name", "/subtitle/find/file/name/" + url.PathEscape(name)},
		{"alternative", "/subtitle/file/alternative/" + url.PathEscape(name)},
	} {
		if (step[0] == "hash" && !hashPattern.MatchString(query.MovieHash)) || (step[0] == "bytes" && query.fileSize <= 0) {
			continue
		}
		data, _, err := p.api.get(ctx, step[1], nil, searchBodyLimit)
		if err != nil {
			return nil, err
		}
		if data == nil {
			continue
		}
		var hit subtisHit
		if err := json.Unmarshal(data, &hit); err != nil {
			return nil, errors.New("Subtis returned an unreadable response")
		}
		if result, ok := p.result(query, step[0], hit); ok {
			return []Result{result}, nil
		}
	}
	return []Result{}, nil
}

var hashPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// result rejects invalid answers and answers whose title, IMDb ID or file names point at another movie.
func (p *subtis) result(query SearchQuery, method string, hit subtisHit) (Result, bool) {
	title, sub := hit.Title, hit.Subtitle
	known, wanted := strings.TrimSpace(title.IMDbID), strings.TrimSpace(query.IMDbID)
	verified := known != "" && wanted != "" && numericIMDb(known) == numericIMDb(wanted)
	if sub.ID <= 0 || (sub.Valid != nil && !*sub.Valid) || (title.Type != "" && title.Type != "movie") || (known != "" && wanted != "" && !verified) {
		return Result{}, false
	}
	if !verified && !(sameName(title.Name, query.Query) && (title.Year == 0 || query.Year == 0 || title.Year == query.Year)) {
		return Result{}, false
	}
	year := cmp.Or(title.Year, query.Year)
	if conflictingYear(sub.VideoFile, title.Name, year) || conflictingYear(sub.SubtitleFile, title.Name, year) {
		return Result{}, false
	}
	release := strings.TrimSuffix(sub.VideoFile, path.Ext(sub.VideoFile))
	result := Result{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       sub.ID.String(),
		SubtitleID:   sub.ID.String(),
		Language:     "es",
		Format:       strings.TrimPrefix(strings.ToLower(path.Ext(sub.SubtitleFile)), "."),
		Release:      truncate(release, maxTextRunes),
		FileName:     truncate(sub.SubtitleFile, maxTextRunes),
		MatchedBy:    matchTitle,
		verifiedOnly: true,
	}
	switch {
	case method == "hash":
		result.MatchedBy, result.verifiedOnly = matchHash, false
	case method != "alternative" && verified && sameName(release, query.VideoName):
		result.MatchedBy, result.verifiedOnly = matchID, false
	}
	return result, true
}

// A number in the movie title can look like a release year even when the file spells the title differently.
func conflictingYear(name, title string, year int) bool {
	if year <= 0 {
		return false
	}
	title = normalName(title)
	rest, titled := strings.CutPrefix(normalName(name)+" ", title+" ")
	conflict := false
	for _, field := range strings.Fields(rest) {
		if len(field) != 4 {
			continue
		}
		n, _ := strconv.Atoi(field)
		if n == year {
			return false
		}
		if n >= 1900 && n <= 2099 && (titled || !slices.Contains(strings.Fields(title), field)) {
			conflict = true
		}
	}
	return conflict
}

// Download asks the configured API for the subtitle by numeric ID; the official API may redirect only into its storage bucket.
func (p *subtis) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if id, err := strconv.ParseUint(fileID, 10, 63); err != nil || id == 0 {
		return Downloaded{}, fmt.Errorf("%w: a Subtis subtitle ID is required", ErrInvalid)
	}
	downloaded, _, err := p.api.fetchLink(ctx, p.api.endpoint+"/subtitle/link/"+fileID)
	return downloaded, err
}

// Test looks up an all-zero hash, which Subtis answers with its JSON not-found message.
func (p *subtis) Test(ctx context.Context) (string, error) {
	data, _, err := p.api.get(ctx, "/subtitle/find/file/hash/0000000000000000", nil, searchBodyLimit)
	if err != nil {
		return "", err
	}
	var hit subtisHit
	if data != nil && (json.Unmarshal(data, &hit) != nil || hit.Subtitle.ID <= 0) {
		return "", errors.New("Subtis returned an unexpected response; check the API endpoint")
	}
	return "API reachable", nil
}
