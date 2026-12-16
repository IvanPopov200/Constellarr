package metadata

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

const (
	TMDBAPIURL   = "https://api.themoviedb.org/3"
	TMDBImageURL = "https://image.tmdb.org/t/p/"
	// TMDBMaxAge bounds how long any TMDB answer or image may be kept, per TMDB's API terms.
	TMDBMaxAge      = 180 * 24 * time.Hour
	TMDBListTTL     = 3 * time.Hour
	tmdbDetailTTL   = 2 * 24 * time.Hour
	tmdbIdentityTTL = 30 * 24 * time.Hour
	tmdbImagePrefix = "tmdb-"
	tmdbAppends     = "videos,credits,images,recommendations,similar,keywords,external_ids"
)

var (
	tmdbImageFile  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}\.(jpg|png)$`)
	tmdbImageSizes = map[string]bool{"w92": true, "w154": true, "w185": true, "w300": true, "w342": true, "w500": true, "w780": true, "w1280": true, "original": true}
)

// TMDB reads TMDB through the metadata proxy or with a personal key, keeping answers in SQLite so pages survive outages.
type TMDB struct {
	base    *url.URL
	key     string
	pool    *db.Pool
	http    *http.Client
	fresh   bool
	offline bool
	noStale bool
}

type TMDBTitle struct {
	ID           int     `json:"id"`
	MediaType    string  `json:"media_type,omitempty"`
	Title        string  `json:"title,omitempty"`
	Name         string  `json:"name,omitempty"`
	ReleaseDate  string  `json:"release_date,omitempty"`
	FirstAirDate string  `json:"first_air_date,omitempty"`
	Overview     string  `json:"overview"`
	PosterPath   string  `json:"poster_path"`
	BackdropPath string  `json:"backdrop_path"`
	VoteAverage  float64 `json:"vote_average"`
	VoteCount    int     `json:"vote_count"`
	GenreIDs     []int   `json:"genre_ids,omitempty"`
	Character    string  `json:"character,omitempty"`
	Job          string  `json:"job,omitempty"`
}

// Standard TMDB movie and TV genre IDs so list cards carry genre labels without extra lookups.
var tmdbGenres = map[int]string{
	28: "Action", 12: "Adventure", 16: "Animation", 35: "Comedy", 80: "Crime",
	99: "Documentary", 18: "Drama", 10751: "Family", 14: "Fantasy", 36: "History",
	27: "Horror", 10402: "Music", 9648: "Mystery", 10749: "Romance", 878: "Sci-Fi",
	10770: "TV Movie", 53: "Thriller", 10752: "War", 37: "Western",
	10759: "Action & Adventure", 10762: "Kids", 10763: "News", 10764: "Reality",
	10765: "Sci-Fi & Fantasy", 10766: "Soap", 10767: "Talk", 10768: "War & Politics",
}

// GenreNames maps TMDB genre IDs to deduplicated display names.
func GenreNames(ids []int) []string {
	if len(ids) == 0 {
		return nil
	}
	names := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if name := tmdbGenres[id]; name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

type TMDBPage struct {
	Results []TMDBTitle `json:"results"`
}

type TMDBNamed struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	PosterPath   string `json:"poster_path,omitempty"`
	BackdropPath string `json:"backdrop_path,omitempty"`
}

type TMDBVideo struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Site     string `json:"site"`
	Type     string `json:"type"`
	Official bool   `json:"official"`
}

type TMDBCredit struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Character   string `json:"character,omitempty"`
	Job         string `json:"job,omitempty"`
	Department  string `json:"department,omitempty"`
	ProfilePath string `json:"profile_path"`
}

type TMDBImage struct {
	FilePath string `json:"file_path"`
	Language string `json:"iso_639_1"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

type TMDBSeason struct {
	Number int    `json:"season_number"`
	Name   string `json:"name"`
}

// TMDBDetails is a movie or series with the appended trailers, credits, artwork, and related titles.
type TMDBDetails struct {
	TMDBTitle
	IMDbID         string       `json:"imdb_id"`
	Tagline        string       `json:"tagline"`
	Runtime        int          `json:"runtime"`
	EpisodeRunTime []int        `json:"episode_run_time"`
	Seasons        int          `json:"number_of_seasons"`
	SeasonList     []TMDBSeason `json:"seasons"`
	CreatedBy      []TMDBNamed  `json:"created_by"`
	Genres         []TMDBNamed  `json:"genres"`
	Companies      []TMDBNamed  `json:"production_companies"`
	Networks       []TMDBNamed  `json:"networks"`
	Collection     *TMDBNamed   `json:"belongs_to_collection"`
	ExternalIDs    struct {
		IMDbID string `json:"imdb_id"`
	} `json:"external_ids"`
	Videos  struct{ Results []TMDBVideo } `json:"videos"`
	Credits struct {
		Cast []TMDBCredit `json:"cast"`
		Crew []TMDBCredit `json:"crew"`
	} `json:"credits"`
	Images struct {
		Logos     []TMDBImage `json:"logos"`
		Backdrops []TMDBImage `json:"backdrops"`
		Posters   []TMDBImage `json:"posters"`
	} `json:"images"`
	Recommendations TMDBPage `json:"recommendations"`
	Similar         TMDBPage `json:"similar"`
	// Movies list keywords under keywords, series under results.
	Keywords struct {
		Keywords []TMDBNamed `json:"keywords"`
		Results  []TMDBNamed `json:"results"`
	} `json:"keywords"`
}

type TMDBCollection struct {
	TMDBNamed
	Overview string      `json:"overview"`
	Parts    []TMDBTitle `json:"parts"`
}

type TMDBCredits struct {
	Cast []TMDBTitle `json:"cast"`
	Crew []TMDBTitle `json:"crew"`
}

type TMDBReleaseDate struct {
	ReleaseDate string `json:"release_date"`
	Type        int    `json:"type"`
}

type TMDBCountryReleases struct {
	Region       string            `json:"iso_3166_1"`
	ReleaseDates []TMDBReleaseDate `json:"release_dates"`
}

// ReleaseDates holds a movie's earliest theatrical, digital, and physical release dates as YYYY-MM-DD.
type ReleaseDates struct {
	Cinema   string `json:"cinema,omitempty"`
	Digital  string `json:"digital,omitempty"`
	Physical string `json:"physical,omitempty"`
}

func (r ReleaseDates) Any() bool {
	return r.Cinema != "" || r.Digital != "" || r.Physical != ""
}

// TMDBSource picks the API base: TMDB itself with a personal key, otherwise the metadata proxy that serves OMDb.
func TMDBSource(omdbURL, personalKey string) (string, bool) {
	if strings.TrimSpace(personalKey) != "" {
		return TMDBAPIURL, true
	}
	proxy := strings.TrimSpace(omdbURL)
	if OfficialOMDb(proxy) {
		proxy = strings.TrimSpace(os.Getenv("OMDB_PROXY_URL"))
	}
	if proxy == "" || OfficialOMDb(proxy) {
		return "", false
	}
	return strings.TrimSuffix(proxy, "/") + "/tmdb/3", true
}

func OfficialOMDb(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	return raw == "" || host == "omdbapi.com" || strings.HasSuffix(host, ".omdbapi.com")
}

func NewTMDB(pool *db.Pool, baseURL, key string) (*TMDB, error) {
	base, err := parseBaseURL(baseURL, TMDBAPIURL)
	if err != nil {
		return nil, err
	}
	if pool == nil {
		return nil, errors.New("metadata: the TMDB cache needs a database")
	}
	base.Path = strings.TrimSuffix(base.Path, "/") + "/"
	client := &http.Client{Timeout: requestTimeout, CheckRedirect: sameOrigin(base)}
	key = strings.TrimSpace(key)
	// Read access tokens are JWTs and go in a header; v3 keys go in the query.
	if strings.Count(key, ".") == 2 {
		client.Transport = bearer(key)
		key = ""
	}
	return &TMDB{base: base, key: key, pool: pool, http: client}, nil
}

func (c *TMDB) SetTransport(t http.RoundTripper) { c.http.Transport = t }

type bearer string

func (token bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(r)
}

// Fresh returns a client that asks TMDB again even when a cached answer is still current.
func (c *TMDB) Fresh() *TMDB {
	fresh := *c
	fresh.fresh, fresh.offline, fresh.noStale = true, false, false
	return &fresh
}

// Live returns a client that asks TMDB directly and surfaces errors instead of falling back to cached copies.
func (c *TMDB) Live() *TMDB {
	live := *c
	live.fresh, live.offline, live.noStale = true, false, true
	return &live
}

// Offline returns a client that answers only from the cache, so page loads never wait on TMDB.
func (c *TMDB) Offline() *TMDB {
	offline := *c
	offline.fresh, offline.offline, offline.noStale = false, true, false
	return &offline
}

// List reads the first page of a TMDB list such as trending/all/week, movie/popular, or discover/tv.
func (c *TMDB) List(ctx context.Context, path string, query url.Values) ([]TMDBTitle, error) {
	var page TMDBPage
	err := c.get(ctx, "list", path, query, TMDBListTTL, &page)
	return page.Results, err
}

// Details reads a movie or series ("movie" or "tv") with trailers, credits, images, keywords, and related titles.
func (c *TMDB) Details(ctx context.Context, mediaType string, id int) (TMDBDetails, error) {
	query := url.Values{"append_to_response": {tmdbAppends}, "include_image_language": {"en,null"}}
	return c.details(ctx, "details", mediaType, id, query, tmdbDetailTTL)
}

// Lookup reads a movie or series without extras, mainly to resolve the IMDb ID the library and requests use.
func (c *TMDB) Lookup(ctx context.Context, mediaType string, id int) (TMDBDetails, error) {
	query := url.Values{}
	if tmdbKind(mediaType) == "tv" {
		query.Set("append_to_response", "external_ids")
	}
	return c.details(ctx, "lookup", mediaType, id, query, tmdbIdentityTTL)
}

func (c *TMDB) details(ctx context.Context, op, mediaType string, id int, query url.Values, ttl time.Duration) (TMDBDetails, error) {
	var details TMDBDetails
	if err := c.get(ctx, op, tmdbKind(mediaType)+"/"+strconv.Itoa(id), query, ttl, &details); err != nil {
		return TMDBDetails{}, err
	}
	details.MediaType = tmdbKind(mediaType)
	details.IMDbID = strings.ToLower(cmp.Or(details.IMDbID, details.ExternalIDs.IMDbID))
	if !ValidIMDbID(details.IMDbID) {
		details.IMDbID = ""
	}
	return details, nil
}

// Find maps an IMDb ID to its TMDB movie or series.
func (c *TMDB) Find(ctx context.Context, imdbID string) (TMDBTitle, error) {
	return c.FindExternal(ctx, "imdb_id", imdbID)
}

// FindExternal maps another site's ID, with a TMDB source such as imdb_id or tvdb_id, to its TMDB movie or series.
func (c *TMDB) FindExternal(ctx context.Context, source, id string) (TMDBTitle, error) {
	var found struct {
		Movies []TMDBTitle `json:"movie_results"`
		Series []TMDBTitle `json:"tv_results"`
	}
	if err := c.get(ctx, "find", "find/"+url.PathEscape(id), url.Values{"external_source": {source}}, tmdbIdentityTTL, &found); err != nil {
		return TMDBTitle{}, err
	}
	for _, title := range found.Movies {
		title.MediaType = "movie"
		return title, nil
	}
	for _, title := range found.Series {
		title.MediaType = "tv"
		return title, nil
	}
	return TMDBTitle{}, &Error{Op: "find", Kind: "not found", Source: "TMDB"}
}

// TMDBRef identifies a cached movie or series lookup by media type and TMDB ID.
type TMDBRef struct {
	MediaType string
	ID        int
}

// CachedLookups reads cached IMDb IDs for many TMDB titles in batched SQLite queries.
func (c *TMDB) CachedLookups(ctx context.Context, refs []TMDBRef) (map[TMDBRef]string, bool) {
	found := make(map[TMDBRef]string, len(refs))
	if len(refs) == 0 {
		return found, false
	}
	keys := make([]string, 0, len(refs))
	byKey := make(map[string]TMDBRef, len(refs))
	for _, ref := range refs {
		kind := tmdbKind(ref.MediaType)
		key := kind + "/" + strconv.Itoa(ref.ID) + "?"
		if kind == "tv" {
			key += "append_to_response=external_ids"
		}
		if _, dup := byKey[key]; dup {
			continue
		}
		byKey[key] = ref
		keys = append(keys, key)
	}
	fresh := make(map[string]bool, len(keys))
	const batch = 200
	for start := 0; start < len(keys); start += batch {
		chunk := keys[start:min(start+batch, len(keys))]
		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, key := range chunk {
			placeholders[i] = "?" + strconv.Itoa(i+1)
			args[i] = key
		}
		query := `SELECT key, fetched_at, COALESCE(NULLIF(json_extract(body, '$.imdb_id'), ''), NULLIF(json_extract(body, '$.external_ids.imdb_id'), ''), '')
			FROM tmdb_cache WHERE key IN (` + strings.Join(placeholders, ",") + `)`
		rows, err := c.pool.Query(ctx, query, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var key, imdbID string
			var fetched time.Time
			if rows.Scan(&key, &fetched, &imdbID) == nil && time.Since(fetched) < TMDBMaxAge {
				fresh[key] = true
				imdbID = strings.ToLower(strings.TrimSpace(imdbID))
				if ValidIMDbID(imdbID) {
					found[byKey[key]] = imdbID
				}
			}
		}
		rows.Close()
	}
	return found, len(fresh) < len(keys)
}

// CachedFinds resolves cached IMDb-to-TMDB mappings in batched SQLite queries and reports uncached IDs.
func (c *TMDB) CachedFinds(ctx context.Context, imdbIDs []string) (map[string]TMDBTitle, []string) {
	found := make(map[string]TMDBTitle)
	if len(imdbIDs) == 0 {
		return found, nil
	}
	keys := make([]string, 0, len(imdbIDs))
	byKey := make(map[string]string, len(imdbIDs))
	for _, id := range imdbIDs {
		if !ValidIMDbID(id) {
			continue
		}
		key := "find/" + url.PathEscape(id) + "?external_source=imdb_id"
		if _, dup := byKey[key]; dup {
			continue
		}
		byKey[key] = id
		keys = append(keys, key)
	}
	fresh := make(map[string]bool, len(keys))
	const batch = 200
	for start := 0; start < len(keys); start += batch {
		chunk := keys[start:min(start+batch, len(keys))]
		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, key := range chunk {
			placeholders[i] = "?" + strconv.Itoa(i+1)
			args[i] = key
		}
		query := `SELECT key, fetched_at, COALESCE(json_extract(body, '$.movie_results[0].id'), 0), COALESCE(json_extract(body, '$.tv_results[0].id'), 0)
			FROM tmdb_cache WHERE key IN (` + strings.Join(placeholders, ",") + `)`
		rows, err := c.pool.Query(ctx, query, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var key string
			var fetched time.Time
			var movieID, tvID int
			if rows.Scan(&key, &fetched, &movieID, &tvID) == nil && time.Since(fetched) < TMDBMaxAge {
				fresh[key] = true
				id := byKey[key]
				if movieID > 0 {
					found[id] = TMDBTitle{ID: movieID, MediaType: "movie"}
				} else if tvID > 0 {
					found[id] = TMDBTitle{ID: tvID, MediaType: "tv"}
				}
			}
		}
		rows.Close()
	}
	var unmatched []string
	for _, key := range keys {
		if !fresh[key] {
			unmatched = append(unmatched, byKey[key])
		}
	}
	return found, unmatched
}

// CachedIMDb returns the IMDb ID whose cached Find answer resolves to this TMDB title, or "" when none does.
func (c *TMDB) CachedIMDb(ctx context.Context, mediaType string, id int) string {
	results := "$.movie_results[0].id"
	if tmdbKind(mediaType) == "tv" {
		// Find prefers a movie match, so a series only counts when the answer has none.
		results = "$.tv_results[0].id"
	}
	rows, err := c.pool.Query(ctx, `SELECT key, fetched_at FROM tmdb_cache WHERE key >= 'find/' AND key < 'find0' AND json_extract(body, ?1) = ?2
		AND (?1 = '$.movie_results[0].id' OR COALESCE(json_array_length(body, '$.movie_results'), 0) = 0)`, results, id)
	if err != nil {
		return ""
	}
	defer rows.Close()
	// Rows written elsewhere may carry other zone offsets, so compare instants in Go rather than as SQLite text.
	var key string
	var newest time.Time
	for rows.Next() {
		var candidate string
		var fetched time.Time
		if rows.Scan(&candidate, &fetched) == nil && time.Since(fetched) < TMDBMaxAge && fetched.After(newest) {
			key, newest = candidate, fetched
		}
	}
	if rows.Err() != nil || key == "" {
		return ""
	}
	imdbID, _, _ := strings.Cut(strings.TrimPrefix(key, "find/"), "?")
	if imdbID, err = url.PathUnescape(imdbID); err != nil || !ValidIMDbID(imdbID) {
		return ""
	}
	return imdbID
}

func (c *TMDB) Collection(ctx context.Context, id int) (TMDBCollection, error) {
	var collection TMDBCollection
	err := c.get(ctx, "collection", "collection/"+strconv.Itoa(id), nil, 7*24*time.Hour, &collection)
	return collection, err
}

// Credits reads every movie and series a person appears in or worked on.
func (c *TMDB) Credits(ctx context.Context, personID int) (TMDBCredits, error) {
	var credits TMDBCredits
	err := c.get(ctx, "person", "person/"+strconv.Itoa(personID)+"/combined_credits", nil, 7*24*time.Hour, &credits)
	return credits, err
}

type tmdbReleaseDatesEnvelope struct {
	Results []TMDBCountryReleases
}

func (e *tmdbReleaseDatesEnvelope) UnmarshalJSON(data []byte) error {
	var raw struct {
		ReleaseDates *struct {
			Results []TMDBCountryReleases `json:"results"`
		} `json:"release_dates"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.ReleaseDates == nil || raw.ReleaseDates.Results == nil {
		return errors.New("missing release_dates.results")
	}
	e.Results = raw.ReleaseDates.Results
	return nil
}

// ReleaseDates reads a movie's theatrical, digital, and physical dates for region, falling back worldwide per type.
func (c *TMDB) ReleaseDates(ctx context.Context, id int, region string) (ReleaseDates, error) {
	var payload tmdbReleaseDatesEnvelope
	query := url.Values{"append_to_response": {"release_dates"}}
	if err := c.get(ctx, "release dates", "movie/"+strconv.Itoa(id), query, tmdbDetailTTL, &payload); err != nil {
		return ReleaseDates{}, err
	}
	return pickReleaseDates(payload.Results, region), nil
}

func pickReleaseDates(results []TMDBCountryReleases, region string) ReleaseDates {
	region = strings.ToUpper(strings.TrimSpace(region))
	if region == "" {
		region = "US"
	}
	var regional, global ReleaseDates
	record := func(target *ReleaseDates, kind int, day string) {
		var slot *string
		switch kind {
		case 3:
			slot = &target.Cinema
		case 4:
			slot = &target.Digital
		case 5:
			slot = &target.Physical
		default:
			return
		}
		if *slot == "" || day < *slot {
			*slot = day
		}
	}
	for _, country := range results {
		match := strings.EqualFold(strings.TrimSpace(country.Region), region)
		for _, item := range country.ReleaseDates {
			day, ok := tmdbReleaseDay(item.ReleaseDate)
			if !ok {
				continue
			}
			record(&global, item.Type, day)
			if match {
				record(&regional, item.Type, day)
			}
		}
	}
	return ReleaseDates{
		Cinema:   cmp.Or(regional.Cinema, global.Cinema),
		Digital:  cmp.Or(regional.Digital, global.Digital),
		Physical: cmp.Or(regional.Physical, global.Physical),
	}
}

func tmdbReleaseDay(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return parsed.UTC().Format(time.DateOnly), true
	}
	if len(raw) >= len(time.DateOnly) {
		if parsed, err := time.Parse(time.DateOnly, raw[:len(time.DateOnly)]); err == nil {
			return parsed.Format(time.DateOnly), true
		}
	}
	return "", false
}

// Test reaches TMDB without the cache.
func (c *TMDB) Test(ctx context.Context) error {
	_, err := c.fetch(ctx, "test", "movie/603", url.Values{})
	return err
}

func tmdbKind(mediaType string) string {
	if mediaType == "tv" || mediaType == "series" {
		return "tv"
	}
	return "movie"
}

// get answers from a cached copy younger than ttl, then from TMDB, then from any copy younger than TMDBMaxAge.
func (c *TMDB) get(ctx context.Context, op, path string, query url.Values, ttl time.Duration, out any) (err error) {
	key := path + "?" + query.Encode()
	var body string
	var fetched time.Time
	cacheErr := c.pool.QueryRow(ctx, `SELECT body, fetched_at FROM tmdb_cache WHERE key = ?1`, key).Scan(&body, &fetched)
	cached := cacheErr == nil && time.Since(fetched) < TMDBMaxAge
	if cached && (c.offline || (!c.fresh && time.Since(fetched) < ttl)) {
		return json.Unmarshal([]byte(body), out)
	}
	if c.offline {
		return &Error{Op: op, Kind: "unavailable", Retry: true, Source: "TMDB"}
	}
	fresh, err := c.fetch(ctx, op, path, query)
	if err == nil {
		if err = json.Unmarshal(fresh, out); err != nil {
			return &Error{Op: op, Kind: "invalid response", Source: "TMDB"}
		}
		_, _ = c.pool.Exec(ctx, `INSERT INTO tmdb_cache (key, body, fetched_at) VALUES (?1, ?2, ?3)
			ON CONFLICT (key) DO UPDATE SET body = EXCLUDED.body, fetched_at = EXCLUDED.fetched_at`, key, string(fresh), time.Now())
		return nil
	}
	if providerErr, ok := errors.AsType[*Error](err); cached && ok && !c.noStale && providerErr.Kind != "not found" {
		return json.Unmarshal([]byte(body), out)
	}
	return err
}

func (c *TMDB) fetch(ctx context.Context, op, path string, query url.Values) (body []byte, err error) {
	defer func() { report("TMDB", err) }()
	target := *c.base.JoinPath(path)
	params := url.Values{}
	for name, values := range query {
		params[name] = values
	}
	if c.key != "" {
		params.Set("api_key", c.key)
	}
	target.RawQuery = params.Encode()
	resp, body, err := fetch(ctx, c.http, op, target, maxResponseBytes)
	if err != nil {
		if providerErr, ok := errors.AsType[*Error](err); ok {
			providerErr.Source = "TMDB"
		}
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, &Error{Op: op, Kind: "not found", Status: resp.StatusCode, Source: "TMDB"}
	}
	if err := statusError(op, resp.StatusCode); err != nil {
		err.(*Error).Source = "TMDB"
		return nil, err
	}
	if !json.Valid(body) {
		return nil, &Error{Op: op, Kind: "invalid response", Source: "TMDB"}
	}
	return body, nil
}

// TMDBImageLink links TMDB artwork through Constellarr's local image cache; size is a TMDB size such as w342.
func TMDBImageLink(size, path string) string {
	file := strings.TrimPrefix(path, "/")
	if !tmdbImageSizes[size] || !tmdbImageFile.MatchString(file) {
		return ""
	}
	return "/api/v1/tmdb-image/" + size + "/" + file
}

// TMDBImageSource returns the CDN address and cache file name for an image route, or false for anything else.
func TMDBImageSource(size, file string) (url.URL, string, bool) {
	if !tmdbImageSizes[size] || !tmdbImageFile.MatchString(file) {
		return url.URL{}, "", false
	}
	source, err := url.Parse(strings.TrimSuffix(cmp.Or(os.Getenv("TMDB_IMAGE_URL"), TMDBImageURL), "/") + "/" + size + "/" + file)
	if err != nil {
		return url.URL{}, "", false
	}
	return *source, tmdbImagePrefix + size + "-" + file, true
}

// PruneTMDB drops cached TMDB answers and images older than TMDBMaxAge.
func PruneTMDB(ctx context.Context, pool *db.Pool, imageDir string) error {
	cutoff := time.Now().Add(-TMDBMaxAge)
	if _, err := pool.Exec(ctx, `DELETE FROM tmdb_cache WHERE fetched_at < ?1`, cutoff); err != nil {
		return err
	}
	entries, err := os.ReadDir(imageDir)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && strings.HasPrefix(entry.Name(), tmdbImagePrefix) && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(imageDir, entry.Name()))
		}
	}
	return nil
}
