package movies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
)

const (
	providerTimeout   = 10 * time.Second
	webhookTimeout    = 5 * time.Second
	maxWatchlistBytes = 1 << 20
	maxJellyfinBytes  = 64 << 20
	jellyfinPageSize  = 2000
	jellyfinScanTime  = 10 * time.Minute
	// JellyfinIndexInterval is how often the index of Jellyfin items is rebuilt.
	JellyfinIndexInterval = 15 * time.Minute
)

var watchlistIMDbPattern = regexp.MustCompile(`\btt\d{7,12}\b`)

var (
	errJellyfinNotFound     = errors.New("Jellyfin returned HTTP status 404")
	errJellyfinBadRequest   = errors.New("Jellyfin returned HTTP status 400")
	errJellyfinNotConnected = fmt.Errorf("%w: connect Jellyfin in Settings → Connections", ErrConflict)
)

var jellyfinTransport = &jellyfin.Transport{}

func (s *Service) notifyImport(ctx context.Context, cfg Config, movie Movie, paths []string) {
	if s.observer != nil {
		s.observer.VideosImported(ctx, "movie", []string{movie.ID})
	}
	if cfg.JellyfinURL != "" && strings.TrimSpace(cfg.JellyfinAPIKey) != "" {
		if err := jellyfinRefresh(ctx, cfg); err != nil {
			_ = s.Store.Event(ctx, movie.ID, "jellyfin", sanitizeMessage(cfg, "Jellyfin refresh failed: "+err.Error()))
		}
	}
	if cfg.WebhookURL != "" {
		if err := postWebhook(ctx, cfg, movie, paths); err != nil {
			_ = s.Store.Event(ctx, movie.ID, "webhook", sanitizeMessage(cfg, "Webhook failed: "+err.Error()))
		}
	}
}

// JellyfinLink returns the movie's page in the Jellyfin web client, or "" when Jellyfin does not have it.
func (s *Service) JellyfinLink(ctx context.Context, id string) (string, error) {
	movie, err := s.Store.Get(ctx, id)
	if err != nil {
		return "", err
	}
	return s.Store.JellyfinLink(ctx, "Movie", map[string]string{"Imdb": movie.Metadata.IMDbID})
}

// PlaybackItem returns the ID of the Jellyfin item that plays the movie.
func (s *Service) PlaybackItem(ctx context.Context, id string) (string, error) {
	movie, err := s.Store.Get(ctx, id)
	if err != nil {
		return "", err
	}
	return s.Store.JellyfinItem(ctx, "Movie", map[string]string{"Imdb": movie.Metadata.IMDbID})
}

// RefreshJellyfin asks Jellyfin for one library scan; it reports false when Jellyfin is not configured.
func (s *Store) RefreshJellyfin(ctx context.Context) (bool, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return false, err
	}
	if cfg.JellyfinURL == "" || strings.TrimSpace(cfg.JellyfinAPIKey) == "" {
		return false, nil
	}
	if err := jellyfinRefresh(ctx, cfg); err != nil {
		if errors.Is(err, jellyfin.ErrCleartext) {
			return false, err
		}
		return false, errors.New(sanitizeMessage(cfg, err.Error()))
	}
	return true, nil
}

func jellyfinRefresh(ctx context.Context, cfg Config) error {
	jellyfinScanAt.Store(time.Now().UnixNano())
	return jellyfinRequest(ctx, cfg, http.MethodPost, "/Library/Refresh", nil, nil)
}

func jellyfinCheck(ctx context.Context, cfg Config) error {
	return jellyfinRequest(ctx, cfg, http.MethodGet, "/System/Info", nil, nil)
}

type jellyfinIndex struct {
	rebuild sync.Mutex // one listing at a time
	mu      sync.Mutex // guards the fields below and is never held across a request
	server  string
	at      time.Time
	library jellyfinLibrary
}

// jellyfinLibrary is one listing of Jellyfin: video items by provider ID or episode number, and music albums.
type jellyfinLibrary struct {
	items  map[string][]string
	albums []JellyfinAlbum
}

type jellyfinMedia struct {
	ID                                             string `json:"Id"`
	Name, Type, Path, SeriesID, LocationType       string
	Album, AlbumID, AlbumArtist                    string
	ProviderIDs                                    map[string]string `json:"ProviderIds"`
	ParentIndexNumber, IndexNumber, IndexNumberEnd *int
}

// jellyfinScanAt is when Constellarr last asked Jellyfin to scan, so lookups refresh the index while that scan may still add items.
var jellyfinScanAt atomic.Int64

func jellyfinConnected(cfg Config) bool {
	return cfg.JellyfinURL != "" && strings.TrimSpace(cfg.JellyfinAPIKey) != ""
}

func jellyfinKey(scope, provider, id any) string {
	return strings.ToLower(fmt.Sprintf("%v|%v|%v", scope, provider, strings.TrimSpace(fmt.Sprint(id))))
}

// RefreshJellyfinIndex rebuilds the index of Jellyfin items by provider ID; it does nothing while Jellyfin is not connected.
func (s *Store) RefreshJellyfinIndex(ctx context.Context) error {
	cfg, err := s.Config(ctx)
	if errors.Is(err, ErrNotFound) || (err == nil && !jellyfinConnected(cfg)) {
		return nil
	} else if err != nil {
		return err
	}
	s.jellyfin.rebuild.Lock()
	defer s.jellyfin.rebuild.Unlock()
	return s.indexJellyfin(ctx, cfg)
}

// jellyfinPages lists matching Jellyfin items page by page until the list ends or each returns false.
func jellyfinPages(ctx context.Context, cfg Config, filter url.Values, each func(jellyfinMedia) bool) error {
	query := url.Values{"Recursive": {"true"}, "Fields": {"Path,ProviderIds"}, "SortBy": {"DateCreated,SortName"},
		"EnableImages": {"false"}, "EnableUserData": {"false"}, "Limit": {strconv.Itoa(jellyfinPageSize)}}
	maps.Copy(query, filter)
	for start := 0; ; start += jellyfinPageSize {
		query.Set("StartIndex", strconv.Itoa(start))
		var page struct {
			Items            []jellyfinMedia
			TotalRecordCount int
		}
		if err := jellyfinRequest(ctx, cfg, http.MethodGet, "/Items", query, &page); err != nil {
			if errors.Is(err, jellyfin.ErrCleartext) || errors.Is(err, errJellyfinBadRequest) {
				return err
			}
			return errors.New(sanitizeMessage(cfg, err.Error()))
		}
		for _, item := range page.Items {
			if item.ID != "" && item.LocationType != "Virtual" && !each(item) {
				return nil
			}
		}
		if len(page.Items) < jellyfinPageSize || start+len(page.Items) >= page.TotalRecordCount {
			return nil
		}
	}
}

// indexJellyfin lists Jellyfin without holding the index, then swaps the new index in; callers hold rebuild.
func (s *Store) indexJellyfin(ctx context.Context, cfg Config) error {
	library := jellyfinLibrary{items: map[string][]string{}}
	add := func(key, id string) {
		if !slices.Contains(library.items[key], id) {
			library.items[key] = append(library.items[key], id)
		}
	}
	err := jellyfinPages(ctx, cfg, url.Values{"IncludeItemTypes": {"Movie,Series,Episode,MusicAlbum"}}, func(item jellyfinMedia) bool {
		switch {
		case item.Type == "MusicAlbum":
			library.albums = append(library.albums, JellyfinAlbum{ID: item.ID, Path: item.Path, Artist: item.AlbumArtist,
				ReleaseGroup: providerID(item.ProviderIDs, "MusicBrainzReleaseGroup")})
		case item.Type != "Episode":
			for provider, id := range item.ProviderIDs {
				if strings.TrimSpace(id) != "" {
					add(jellyfinKey(item.Type, provider, id), item.ID)
				}
			}
		case item.SeriesID != "" && item.ParentIndexNumber != nil && item.IndexNumber != nil:
			// A file holding several episodes plays for each of them.
			first, last := *item.IndexNumber, *item.IndexNumber
			if item.IndexNumberEnd != nil {
				last = min(max(first, *item.IndexNumberEnd), first+20)
			}
			for number := first; number <= last; number++ {
				add(jellyfinKey(item.SeriesID, *item.ParentIndexNumber, number), item.ID)
			}
		}
		return true
	})
	if err != nil {
		return err
	}
	s.jellyfin.mu.Lock()
	defer s.jellyfin.mu.Unlock()
	s.jellyfin.library, s.jellyfin.server, s.jellyfin.at = library, cfg.JellyfinURL+"\n"+cfg.JellyfinAPIKey, time.Now()
	return nil
}

// jellyfinItems returns the index, waiting for a rebuild only when the current one belongs to another server; a due rebuild runs in the background.
func (s *Store) jellyfinItems(ctx context.Context, cfg Config) (jellyfinLibrary, error) {
	index := &s.jellyfin
	snapshot := func() (jellyfinLibrary, bool, bool) {
		index.mu.Lock()
		defer index.mu.Unlock()
		age, scanned := time.Since(index.at), time.Unix(0, jellyfinScanAt.Load()).Add(jellyfinScanTime)
		return index.library, index.server == cfg.JellyfinURL+"\n"+cfg.JellyfinAPIKey, age > JellyfinIndexInterval || (index.at.Before(scanned) && age > time.Minute)
	}
	library, usable, due := snapshot()
	if usable {
		// A failed background refresh keeps serving the previous index of the same server.
		if due && index.rebuild.TryLock() {
			// A rebuild may have finished between the snapshot and the lock.
			if _, _, due = snapshot(); due {
				go func() {
					defer index.rebuild.Unlock()
					_ = s.indexJellyfin(context.WithoutCancel(ctx), cfg)
				}()
			} else {
				index.rebuild.Unlock()
			}
		}
		return library, nil
	}
	index.rebuild.Lock()
	defer index.rebuild.Unlock()
	if library, usable, _ = snapshot(); usable {
		return library, nil
	}
	if err := s.indexJellyfin(ctx, cfg); err != nil {
		return jellyfinLibrary{}, err
	}
	library, _, _ = snapshot()
	return library, nil
}

// jellyfinLookup finds an item ("Movie" or "Series") by provider ID, or the episode of a matching series when season and number are given.
func (s *Store) jellyfinLookup(ctx context.Context, itemType string, providerIDs map[string]string, episode ...int) (Config, string, error) {
	cfg, err := s.Config(ctx)
	if errors.Is(err, ErrNotFound) || (err == nil && !jellyfinConnected(cfg)) {
		return Config{}, "", nil
	} else if err != nil {
		return Config{}, "", err
	}
	library, err := s.jellyfinItems(ctx, cfg)
	if err != nil {
		return Config{}, "", err
	}
	for provider, id := range providerIDs {
		if strings.TrimSpace(id) == "" {
			continue
		}
		// Jellyfin may hold the same title twice, for example in two libraries, so every match is tried.
		for _, found := range library.items[jellyfinKey(itemType, provider, id)] {
			if len(episode) != 2 {
				return cfg, found, nil
			}
			if episodes := library.items[jellyfinKey(found, episode[0], episode[1])]; len(episodes) > 0 {
				return cfg, episodes[0], nil
			}
		}
	}
	return cfg, "", nil
}

// JellyfinItem returns the ID of the Jellyfin item that plays a movie, a series, or with season and number one of its episodes.
func (s *Store) JellyfinItem(ctx context.Context, itemType string, providerIDs map[string]string, episode ...int) (string, error) {
	cfg, id, err := s.jellyfinLookup(ctx, itemType, providerIDs, episode...)
	switch {
	case err != nil:
		return "", err
	case !jellyfinConnected(cfg):
		return "", errJellyfinNotConnected
	case id == "":
		return "", fmt.Errorf("%w: Jellyfin does not have this title yet", ErrNotFound)
	}
	return id, nil
}

// JellyfinLink returns the public Jellyfin web page of the item ("Movie" or "Series") sharing a provider ID, or "" when Jellyfin is not connected, has no public address, or lacks it.
func (s *Store) JellyfinLink(ctx context.Context, itemType string, providerIDs map[string]string) (string, error) {
	cfg, id, err := s.jellyfinLookup(ctx, itemType, providerIDs)
	if err != nil || id == "" || JellyfinPublicBase(cfg) == "" {
		return "", err
	}
	return jellyfinPage(JellyfinPublicBase(cfg), id), nil
}

func jellyfinRequest(ctx context.Context, cfg Config, method, endpoint string, query url.Values, out any) error {
	if err := jellyfin.CheckCredentialURL(cfg.JellyfinURL); err != nil {
		return err
	}
	requestCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	target, err := url.Parse(joinURLPath(cfg.JellyfinURL, endpoint))
	if err != nil {
		return errors.New("Jellyfin URL is not usable")
	}
	values := target.Query()
	for key, value := range query {
		values[key] = value
	}
	target.RawQuery = values.Encode()
	req, err := http.NewRequestWithContext(requestCtx, method, target.String(), nil)
	if err != nil {
		return errors.New("Jellyfin URL is not usable")
	}
	req.Header.Set("Authorization", `MediaBrowser Token="`+cfg.JellyfinAPIKey+`"`)
	client := &http.Client{
		Timeout:       providerTimeout,
		Transport:     jellyfinTransport,
		CheckRedirect: jellyfin.CheckRedirect(sameOriginRedirect(cfg.JellyfinURL)),
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, jellyfin.ErrCleartext) {
			return jellyfin.ErrCleartext
		}
		if requestCtx.Err() != nil {
			return errors.New("Jellyfin request timed out")
		}
		return errors.New("Jellyfin could not be reached")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices:
		if out != nil && json.NewDecoder(io.LimitReader(resp.Body, maxJellyfinBytes)).Decode(out) != nil {
			return errors.New("Jellyfin returned an unreadable response")
		}
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errors.New("Jellyfin rejected the API key")
	case resp.StatusCode == http.StatusNotFound:
		return errJellyfinNotFound
	case resp.StatusCode == http.StatusBadRequest:
		return errJellyfinBadRequest
	default:
		return fmt.Errorf("Jellyfin returned HTTP status %d", resp.StatusCode)
	}
}

type webhookPayload struct {
	Event   string   `json:"event"`
	MovieID string   `json:"movieId"`
	Title   string   `json:"title"`
	Year    int      `json:"year"`
	IMDbID  string   `json:"imdbId,omitempty"`
	Quality string   `json:"quality,omitempty"`
	Files   []string `json:"files"`
}

func postWebhook(ctx context.Context, cfg Config, movie Movie, paths []string) error {
	payload := webhookPayload{
		Event:   "movie.imported",
		MovieID: movie.ID,
		Title:   movie.Metadata.Title,
		Year:    movie.Metadata.Year,
		IMDbID:  movie.Metadata.IMDbID,
		Quality: bestFileQuality(movie.Files),
		Files:   paths,
	}
	return sendWebhook(ctx, cfg, payload)
}

func NotifyImport(ctx context.Context, cfg Config, payload any) []error {
	var failures []error
	if cfg.JellyfinURL != "" && strings.TrimSpace(cfg.JellyfinAPIKey) != "" {
		if err := jellyfinRefresh(ctx, cfg); err != nil {
			failures = append(failures, err)
		}
	}
	if cfg.WebhookURL != "" {
		if err := sendWebhook(ctx, cfg, payload); err != nil {
			failures = append(failures, err)
		}
	}
	return failures
}

func sendWebhook(ctx context.Context, cfg Config, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("webhook payload could not be encoded")
	}
	requestCtx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("webhook URL is not usable")
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: webhookTimeout, CheckRedirect: sameOriginRedirect(cfg.WebhookURL)}
	resp, err := client.Do(req)
	if err != nil {
		if requestCtx.Err() != nil {
			return errors.New("webhook request timed out")
		}
		return errors.New("webhook could not be reached")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("webhook returned HTTP status %d", resp.StatusCode)
	}
	return nil
}

func bestFileQuality(files []File) string {
	best, found := File{}, false
	for _, file := range files {
		if !found || file.Score >= best.Score {
			best, found = file, true
		}
	}
	if !found {
		return ""
	}
	return best.Quality
}

func joinURLPath(baseURL, suffix string) string {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return strings.TrimSuffix(baseURL, "/") + suffix
	}
	parsed.Path = strings.TrimSuffix(parsed.Path, "/") + suffix
	return parsed.String()
}

func sameOriginRedirect(baseURL string) func(*http.Request, []*http.Request) error {
	origin, err := url.Parse(strings.TrimSpace(baseURL))
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if err != nil || !strings.EqualFold(req.URL.Scheme, origin.Scheme) || !strings.EqualFold(req.URL.Host, origin.Host) {
			return errors.New("redirect left the configured origin")
		}
		return nil
	}
}

func (s *Service) TestConnections(ctx context.Context) (ConnectionTests, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return ConnectionTests{}, err
	}
	tests := ConnectionTests{}
	if !s.metadataConfigured(cfg) {
		tests.Metadata.Error = "OMDb API key is not configured"
	} else if client, err := cfg.MetadataClient(); err != nil {
		tests.Metadata.Error = sanitizeMessage(cfg, err.Error())
	} else {
		checkCtx, cancel := context.WithTimeout(ctx, providerTimeout)
		defer cancel()
		if err := client.Test(checkCtx); err != nil {
			tests.Metadata.Error = sanitizeMessage(cfg, err.Error())
		} else {
			tests.Metadata.OK = true
		}
	}
	if client, err := s.TMDB(ctx); err != nil {
		tests.TMDB.Error = sanitizeMessage(cfg, err.Error())
	} else if err := client.Test(ctx); err != nil {
		tests.TMDB.Error = sanitizeMessage(cfg, err.Error())
	} else {
		tests.TMDB.OK = true
	}
	if cfg.JellyfinURL == "" || strings.TrimSpace(cfg.JellyfinAPIKey) == "" {
		tests.Jellyfin.Error = "Jellyfin URL and API key are not configured"
	} else if err := jellyfinCheck(ctx, cfg); err != nil {
		tests.Jellyfin.Error = sanitizeMessage(cfg, err.Error())
		if errors.Is(err, jellyfin.ErrCleartext) {
			tests.Jellyfin.Code = jellyfin.CleartextCode
		}
	} else {
		tests.Jellyfin.OK = true
	}
	return tests, nil
}

func (s *Service) SyncWatchlist(ctx context.Context, id string) (int, error) {
	lists, err := s.Store.Watchlists(ctx)
	if err != nil {
		return 0, err
	}
	id = strings.TrimSpace(id)
	var list *Watchlist
	for i := range lists {
		if lists[i].ID == id {
			list = &lists[i]
			break
		}
	}
	if list == nil {
		return 0, ErrNotFound
	}
	ids, err := s.watchlistIDs(ctx, *list)
	if err != nil {
		s.saveWatchlistState(ctx, *list, sanitizeMessage(Config{}, err.Error()))
		return 0, err
	}
	added := 0
	problems := make([]string, 0, 2)
	for _, imdbID := range ids {
		if _, err := s.Store.FindIMDb(ctx, imdbID); err == nil {
			continue
		} else if !errors.Is(err, ErrNotFound) {
			problems = append(problems, imdbID+": "+err.Error())
			continue
		}
		autoDownload := list.Monitor && list.AutoDownload
		if _, err := s.Add(ctx, AddInput{
			IMDbID: imdbID, Monitored: list.Monitor, AutoDownload: &autoDownload, ProfileID: list.ProfileID, RootID: list.RootID,
		}); err != nil {
			problems = append(problems, imdbID+": "+sanitizeMessage(Config{}, err.Error()))
			continue
		}
		added++
	}
	if len(problems) > 0 {
		message := sanitizeMessage(Config{}, strings.Join(problems, "; "))
		s.saveWatchlistState(ctx, *list, message)
		if added == 0 {
			return 0, errors.New("movies: " + message)
		}
		return added, nil
	}
	s.saveWatchlistState(ctx, *list, "")
	return added, nil
}

func (s *Service) watchlistIDs(ctx context.Context, list Watchlist) ([]string, error) {
	if len(list.IMDbIDs) > 0 {
		return normalizeList(list.IMDbIDs), nil
	}
	if strings.TrimSpace(list.URL) == "" {
		return nil, errors.New("movies: the watchlist has no IMDb IDs or URL")
	}
	return fetchWatchlistIDs(ctx, list.URL)
}

func (s *Service) saveWatchlistState(ctx context.Context, list Watchlist, message string) {
	now := time.Now().UTC()
	list.LastSyncAt = &now
	list.Error = message
	_, _ = s.Store.SaveWatchlist(ctx, list)
}

func fetchWatchlistIDs(ctx context.Context, rawURL string) ([]string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("movies: the watchlist URL must be an HTTP(S) URL without credentials")
	}
	requestCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, errors.New("movies: the watchlist URL is not usable")
	}
	req.Header.Set("Accept", "application/json, text/csv, text/plain")
	client := &http.Client{Timeout: providerTimeout, CheckRedirect: sameOriginRedirect(rawURL)}
	resp, err := client.Do(req)
	if err != nil {
		if requestCtx.Err() != nil {
			return nil, errors.New("movies: the watchlist request timed out")
		}
		return nil, errors.New("movies: the watchlist could not be fetched")
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("movies: the watchlist returned HTTP status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWatchlistBytes+1))
	if err != nil {
		return nil, errors.New("movies: the watchlist could not be read")
	}
	if len(body) > maxWatchlistBytes {
		return nil, errors.New("movies: the watchlist is too large")
	}
	return parseWatchlistIDs(body)
}

func parseWatchlistIDs(body []byte) ([]string, error) {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return nil, errors.New("movies: the watchlist is empty")
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype") || strings.Contains(lower, "</body>") {
		return nil, errors.New("movies: the watchlist URL returned HTML; provide CSV, JSON, or IMDb ID lines")
	}
	seen := map[string]bool{}
	ids := make([]string, 0, 8)
	for _, match := range watchlistIMDbPattern.FindAllString(lower, -1) {
		if !metadata.ValidIMDbID(match) || seen[match] {
			continue
		}
		seen[match] = true
		ids = append(ids, match)
	}
	if len(ids) == 0 {
		return nil, errors.New("movies: the watchlist contains no IMDb IDs")
	}
	return ids, nil
}

func sanitizeMessage(cfg Config, message string) string {
	message = strings.TrimSpace(message)
	for _, secret := range []string{cfg.MetadataAPIKey, cfg.TMDBAPIKey, cfg.JellyfinAPIKey} {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	if message == "" {
		message = "operation failed"
	}
	return truncate(message, maxTextRunes)
}
