package subtitles

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypePrijevodi = "prijevodionline"
	prijevodiEndpoint     = "https://www.prijevodi-online.org/api/v1"
	// prijevodiPages bounds a translation list to 300 rows; a lookup that needs more fails closed.
	prijevodiPages = 3
)

// prijevodiInterval paces each key; the API documents one shared limit for a member's keys and answers 429 with Retry-After.
var prijevodiInterval = time.Second

// prijevodiLanguages maps the site's language codes from GET /languages; "mix" and "??" (unknown) are left out.
var prijevodiLanguages = map[string]string{"hr": "hr", "sr": "sr-Latn", "sr-cyr": "sr-Cyrl", "bs": "bs", "cnr": "cnr", "mk": "mk", "en": "en"}

// prijevodiFileID is the ticket section and the translation ID.
var prijevodiFileID = regexp.MustCompile(`^(movie|series)-([1-9][0-9]{0,9})$`)

type prijevodi struct {
	id   string
	name string
	api  *keyedAPI
}

func newPrijevodi(cfg Provider, client *http.Client) (*prijevodi, error) {
	if key := strings.TrimSpace(cfg.Settings["apiKey"]); key != "" && !strings.HasPrefix(key, "po_") {
		return nil, fmt.Errorf("%w: a Prijevodi-Online API key starts with po_", ErrInvalid)
	}
	api, err := newKeyedAPI("Prijevodi-Online", cfg, client, prijevodiEndpoint, "Authorization", "Bearer ", prijevodiInterval)
	if err != nil {
		return nil, err
	}
	// Do not replay a ticket POST or forward a single-use ticket in a redirect.
	api.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("%w: Prijevodi-Online redirected a signed-in request", ErrUnsafe)
	}
	api.status = func(route string, response *http.Response) error {
		switch {
		// Download bodies are never read, so nothing can echo the ticket.
		case strings.HasSuffix(route, "/download") && response.StatusCode == http.StatusTooManyRequests:
			return statusOnlyError(api.provider, response)
		case strings.HasSuffix(route, "/download"):
			return fmt.Errorf("Prijevodi-Online refused the download ticket with HTTP %d", response.StatusCode)
		case response.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: Prijevodi-Online no longer has this translation", ErrNotFound)
		}
		return providerStatusError(api.provider, response, api.apiKey)
	}
	return &prijevodi{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *prijevodi) ID() string   { return p.id }
func (p *prijevodi) Name() string { return p.name }

type prijevodiTitle struct {
	ID            int    `json:"id"`
	Title         string `json:"title"`
	OriginalTitle string `json:"originalTitle"`
	IMDbID        string `json:"imdbId"`
	ReleaseDate   string `json:"releaseDate"`
	PremiereDate  string `json:"premiereDate"`
}

// prijevodiTranslation is one row of a movie or episode translation list. Access fields are pointers so missing evidence fails closed.
type prijevodiTranslation struct {
	ID                int             `json:"id"`
	MovieID           int             `json:"movieId"`
	EpisodeID         int             `json:"episodeId"`
	SeasonNumber      int             `json:"seasonNumber"`
	EpisodeNumber     int             `json:"episodeNumber"`
	Title             string          `json:"title"`
	Name              string          `json:"name"`
	Description       string          `json:"description"`
	FileName          string          `json:"fileName"`
	FileID            *int            `json:"fileId"`
	LanguageCode      string          `json:"languageCode"`
	HearingImpaired   bool            `json:"hearingImpaired"`
	MachineTranslated bool            `json:"machineTranslated"`
	FPS               flexString      `json:"fps"`
	DownloadCount     int             `json:"downloadCount"`
	Status            string          `json:"status"`
	IsPublished       *bool           `json:"isPublished"`
	IsRevoked         *bool           `json:"isRevoked"`
	IsPurchased       *bool           `json:"isPurchased"`
	BehindTokens      *bool           `json:"behindTokens"`
	Price             json.RawMessage `json:"price"`
}

// free reports an approved, published, unrevoked translation with a file that this key already bought or that is explicitly free.
// A ticket for anything else would spend tokens.
func (t prijevodiTranslation) free() bool {
	if t.Status != "approved" || t.IsPublished == nil || !*t.IsPublished || t.IsRevoked == nil || *t.IsRevoked || t.FileID == nil || *t.FileID <= 0 {
		return false
	}
	if t.IsPurchased != nil && *t.IsPurchased {
		return true
	}
	price := strings.TrimSpace(string(t.Price))
	return t.BehindTokens != nil && !*t.BehindTokens && (price == "null" || price == "0")
}

type prijevodiList struct {
	Items []prijevodiTranslation `json:"items"`
	Total int                    `json:"total"`
}

// translations reads a bounded translation list for one movie or episode.
func (p *prijevodi) translations(ctx context.Context, section string, titleID int) ([]prijevodiTranslation, error) {
	route, filter := "/translations/movies", "movieId"
	if section == "series" {
		route, filter = "/translations/series", "episodeId"
	}
	items := []prijevodiTranslation{}
	for page := 1; page <= prijevodiPages; page++ {
		var body struct {
			Movies prijevodiList `json:"movieTranslations"`
			Series prijevodiList `json:"translations"`
		}
		params := url.Values{filter: {strconv.Itoa(titleID)}, "page": {strconv.Itoa(page)}, "perPage": {"100"}}
		if err := p.api.getJSON(ctx, route, params, &body); err != nil {
			return nil, err
		}
		list := body.Movies
		if section == "series" {
			list = body.Series
		}
		items = append(items, list.Items...)
		if len(list.Items) == 0 || len(items) >= list.Total {
			break
		}
	}
	return items, nil
}

// locate finds the movie, or the series and then the episode, by IMDb ID or else by exact title and year;
// any other or ambiguous match finds nothing.
func (p *prijevodi) locate(ctx context.Context, query SearchQuery) (string, int, error) {
	imdb, route := strings.ToLower(strings.TrimSpace(query.IMDbID)), "/movies"
	if query.Type == KindEpisode {
		imdb, route = strings.ToLower(strings.TrimSpace(query.ParentIMDbID)), "/series"
	}
	var body struct {
		Movies struct {
			Items []prijevodiTitle `json:"items"`
		} `json:"movies"`
		Series struct {
			Items []prijevodiTitle `json:"items"`
		} `json:"series"`
	}
	if err := p.api.getJSON(ctx, route, url.Values{"search": {query.Query}, "perPage": {"50"}}, &body); err != nil {
		return "", 0, err
	}
	found, byTitle := 0, []int{}
	for _, item := range append(body.Movies.Items, body.Series.Items...) {
		known := strings.ToLower(strings.TrimSpace(item.IMDbID))
		switch {
		case item.ID <= 0 || (known != "" && imdb != "" && known != imdb):
		case known != "" && known == imdb && imdbTitleID.MatchString(imdb):
			found = item.ID
		case (sameName(item.Title, query.Query) || sameName(item.OriginalTitle, query.Query)) && query.Year > 0 &&
			strings.HasPrefix(item.ReleaseDate+item.PremiereDate, strconv.Itoa(query.Year)+"-"):
			byTitle = append(byTitle, item.ID)
		}
	}
	if found == 0 && len(byTitle) == 1 {
		found = byTitle[0]
	}
	if found == 0 || query.Type != KindEpisode {
		return "movie", found, nil
	}
	var episodes struct {
		Episodes struct {
			Items []struct {
				ID            int `json:"id"`
				SeasonNumber  int `json:"seasonNumber"`
				EpisodeNumber int `json:"episodeNumber"`
			} `json:"items"`
		} `json:"episodes"`
	}
	if err := p.api.getJSON(ctx, "/series/"+strconv.Itoa(found)+"/episodes", nil, &episodes); err != nil {
		return "", 0, err
	}
	for _, episode := range episodes.Episodes.Items {
		if episode.ID > 0 && episode.SeasonNumber == query.Season && episode.EpisodeNumber == query.Episode {
			return "series", episode.ID, nil
		}
	}
	return "series", 0, nil
}

// Search lists only translations this key can download without spending tokens. The title is verified by
// IMDb ID or exact title and year, and the episode by the site, so release agreement can make a result automatic.
func (p *prijevodi) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	wanted := slices.ContainsFunc(query.Languages, func(language string) bool {
		return slices.Contains([]string{"hr", "sr", "bs", "cnr", "mk", "en"}, strings.ToLower(strings.Split(language, "-")[0]))
	})
	if !wanted || strings.TrimSpace(query.Query) == "" || (query.Type == KindEpisode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	section, titleID, err := p.locate(ctx, query)
	if err != nil || titleID == 0 {
		return []Result{}, err
	}
	items, err := p.translations(ctx, section, titleID)
	if err != nil {
		return nil, err
	}
	results := []Result{}
	for _, item := range items {
		language, ok := prijevodiLanguages[item.LanguageCode]
		own := item.MovieID == titleID
		if section == "series" {
			own = item.EpisodeID == titleID && item.SeasonNumber == query.Season && item.EpisodeNumber == query.Episode
		}
		if !ok || !own || item.ID <= 0 || !item.free() || !slices.ContainsFunc(query.Languages, func(want string) bool {
			return languageMatches(language, want)
		}) {
			continue
		}
		// Movie rows name the release in title; episode rows in name, with more releases in the description.
		notes := strings.TrimSuffix(strings.TrimSuffix(item.Title, ".zip"), ".rar")
		if section == "series" {
			notes = item.Name + "\n" + item.Description
		}
		release, _, ok := describedRelease(query, notes)
		identity, parsed := library.ParseEpisode(release)
		if !ok || (parsed && (section == "movie" || identity.Season != query.Season || !slices.Contains(identity.Numbers, query.Episode))) {
			continue
		}
		fps, _ := strconv.ParseFloat(item.FPS.String(), 64)
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       section + "-" + strconv.Itoa(item.ID),
			SubtitleID:   strconv.Itoa(item.ID),
			Language:     language,
			HI:           item.HearingImpaired,
			FPS:          fps,
			Downloads:    item.DownloadCount,
			Release:      release,
			FileName:     truncate(item.FileName, maxTextRunes),
			MatchedBy:    matchID,
		}
		if item.MachineTranslated {
			result.MatchedBy, result.verifiedOnly = matchTitle, true
		}
		results = append(results, result)
	}
	return results, nil
}

// Download confirms with the site that this exact translation is still published, approved, unrevoked and free
// or already bought, then requests one ticket and spends it once. Paid translations are never downloaded.
func (p *prijevodi) Download(ctx context.Context, fileID string) (Downloaded, error) {
	parts := prijevodiFileID.FindStringSubmatch(fileID)
	if parts == nil {
		return Downloaded{}, fmt.Errorf("%w: a Prijevodi-Online translation ID is required", ErrInvalid)
	}
	section, id := parts[1], parts[2]
	route := "/translations/movies/" + id
	if section == "series" {
		route = "/translations/series/" + id
	}
	var detail struct {
		Translation prijevodiTranslation `json:"translation"`
	}
	if err := p.api.getJSON(ctx, route, nil, &detail); err != nil {
		return Downloaded{}, err
	}
	titleID := detail.Translation.MovieID
	if section == "series" {
		titleID = detail.Translation.EpisodeID
	}
	if strconv.Itoa(detail.Translation.ID) != id || titleID <= 0 {
		return Downloaded{}, fmt.Errorf("%w: Prijevodi-Online no longer has this translation", ErrNotFound)
	}
	items, err := p.translations(ctx, section, titleID)
	if err != nil {
		return Downloaded{}, err
	}
	i := slices.IndexFunc(items, func(item prijevodiTranslation) bool { return strconv.Itoa(item.ID) == id })
	if i < 0 {
		return Downloaded{}, fmt.Errorf("%w: Prijevodi-Online no longer lists this translation", ErrNotFound)
	}
	item := items[i]
	if _, ok := prijevodiLanguages[item.LanguageCode]; !ok || !item.free() || (section == "movie" && item.MovieID != titleID) || (section == "series" && item.EpisodeID != titleID) {
		return Downloaded{}, fmt.Errorf("%w: Prijevodi-Online offers this translation only for tokens or no longer publishes it; Constellarr downloads only free and already bought translations", ErrConflict)
	}
	var ticket struct {
		Download struct {
			Outcome     string  `json:"outcome"`
			TokensSpent float64 `json:"tokensSpent"`
			Ticket      string  `json:"ticket"`
			Refusal     struct {
				Reason     string `json:"reason"`
				RetryAfter int    `json:"retryAfterSeconds"`
				ResetsAt   string `json:"resetsAt"`
			} `json:"refusal"`
		} `json:"download"`
	}
	numeric, _ := strconv.Atoi(id)
	payload := map[string]any{"section": section, "translationIds": []int{numeric}}
	if err := p.api.sendJSON(ctx, http.MethodPost, "/downloads/ticket", nil, payload, &ticket); err != nil {
		return Downloaded{}, err
	}
	outcome := ticket.Download
	if outcome.TokensSpent > 0 {
		return Downloaded{}, &limitError{kind: ErrQuota, message: "Prijevodi-Online unexpectedly charged tokens for a free or previously purchased subtitle. Check the account before resuming downloads."}
	}
	if outcome.Outcome != "ticket" || outcome.Ticket == "" {
		return Downloaded{}, prijevodiRefusal(outcome.Refusal.Reason, outcome.Refusal.RetryAfter, outcome.Refusal.ResetsAt)
	}
	downloaded, err := p.api.download(ctx, route+"/download", url.Values{"ticket": {outcome.Ticket}})
	if err != nil {
		return Downloaded{}, err
	}
	downloaded.FileName = cmp.Or(downloaded.FileName, truncate(item.FileName, maxTextRunes))
	if language := prijevodiLanguages[item.LanguageCode]; strings.HasPrefix(language, "sr-") {
		downloaded.scriptLanguage = language
	}
	return downloaded, nil
}

// prijevodiRefusal explains a refused ticket; a cooldown or daily cap pauses the provider until it lifts.
func prijevodiRefusal(reason string, retryAfter int, resetsAt string) error {
	switch reason {
	case "cooldown":
		return &limitError{kind: ErrRateLimited, message: "Prijevodi-Online download cooldown", wait: time.Duration(max(retryAfter, 1)) * time.Second}
	case "daily_cap":
		reset, _ := time.Parse(time.RFC3339, resetsAt)
		return &limitError{kind: ErrQuota, message: "Prijevodi-Online daily download limit reached", reset: reset}
	case "movie_cap":
		return errors.New("Prijevodi-Online refused another download of this movie for now")
	case "consent_required", "captcha_required":
		return errors.New("Prijevodi-Online asks for a browser check before this download, which Constellarr does not bypass")
	case "blocked", "temporarily_blocked":
		return fmt.Errorf("%w: Prijevodi-Online has blocked downloads for this account or address", ErrNotConfigured)
	}
	return errors.New("Prijevodi-Online refused the download")
}

// Test confirms the key signs in as a member; the public catalog answers anonymous requests too.
func (p *prijevodi) Test(ctx context.Context) (string, error) {
	var body struct {
		User struct {
			ID          int      `json:"id"`
			IsAnonymous *bool    `json:"isAnonymous"`
			Permissions []string `json:"permissions"`
		} `json:"user"`
	}
	if err := p.api.getJSON(ctx, "/auth/me", nil, &body); err != nil {
		return "", err
	}
	if body.User.ID <= 0 || body.User.IsAnonymous == nil || *body.User.IsAnonymous {
		return "", fmt.Errorf("%w: Prijevodi-Online did not accept the API key", ErrNotConfigured)
	}
	if !slices.ContainsFunc(body.User.Permissions, func(permission string) bool { return strings.HasSuffix(permission, ".translations.download") }) {
		return "", fmt.Errorf("%w: the Prijevodi-Online API key has no download permission", ErrNotConfigured)
	}
	return "API key accepted; only free and already bought translations are downloaded", nil
}
