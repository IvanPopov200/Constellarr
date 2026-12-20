package subtitles

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
)

const (
	providerTypeNapisy24 = "napisy24"
	napisy24Endpoint     = "https://napisy24.pl"
)

// napisy24Interval spaces requests to one site across every provider pointing at it.
var napisy24Interval = 3 * time.Second

var (
	napisy24ID      = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	napisy24Episode = regexp.MustCompile(`^(.+?)\s+(\d{1,3})x(\d{1,4})$`)
)

// napisy24 searches the public website and signs in with the user's account for each download, never in bulk.
type napisy24 struct {
	id       string
	name     string
	endpoint string
	username string
	password string
	client   *http.Client
	limiter  *rate.Limiter
}

func newNapisy24(cfg Provider, client *http.Client) (*napisy24, error) {
	endpoint, err := providerEndpoint(cfg, napisy24Endpoint)
	if err != nil {
		return nil, err
	}
	limiter, _ := accountLimiters.LoadOrStore(providerTypeNapisy24+"\x00"+endpoint, rate.NewLimiter(rate.Every(napisy24Interval), 1))
	guarded := guardedClient(client)
	// Session cookies and the sign-in form must never leave the configured site.
	guarded.CheckRedirect, guarded.Jar = sameOriginRedirects, nil
	return &napisy24{
		id: cfg.ID, name: cfg.Name, endpoint: endpoint, username: strings.TrimSpace(cfg.Settings["username"]), password: cfg.Settings["password"],
		client: guarded, limiter: limiter.(*rate.Limiter),
	}, nil
}

func (p *napisy24) ID() string   { return p.id }
func (p *napisy24) Name() string { return p.name }

// Search posts the site's search form once, only for a search a person started for this title.
// Rows need the exact title, the movie's year or the exact single episode, and an IMDb ID that does not disagree.
func (p *napisy24) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	episode, title := query.Type == KindEpisode, strings.TrimSpace(query.Query)
	languages := slices.DeleteFunc([]string{"pl", "en"}, func(have string) bool {
		return !slices.ContainsFunc(query.Languages, func(want string) bool { return languageMatches(want, have) })
	})
	if len(languages) == 0 || title == "" || (episode && (query.Season <= 0 || query.Episode <= 0)) {
		return []Result{}, nil
	}
	phrase := title
	if episode {
		phrase = fmt.Sprintf("%s S%02dE%02d", title, query.Season, query.Episode)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("search", phrase)
	_ = form.WriteField("send", "Szukaj")
	_ = form.Close()
	doc, err := p.page(ctx, p.client, http.MethodPost, "/szukaj", form.FormDataContentType(), body.Bytes())
	if err != nil {
		return nil, err
	}
	want := strings.ToLower(cmp.Or(query.IMDbID, query.ParentIMDbID))
	results := []Result{}
	doc.Find("div.tbl[data-napis-id]").Each(func(_ int, row *goquery.Selection) {
		id := row.AttrOr("data-napis-id", "")
		if !napisy24ID.MatchString(id) || row.Find(`.infoColumn5 a[href="/download?napisId=`+id+`&typ=sru"]`).Length() == 0 {
			return
		}
		language, ok := strings.CutPrefix(row.Find(".subtitle img.lang").AttrOr("src", ""), "/images/flags/")
		if language = strings.TrimSuffix(language, ".png"); !ok || !slices.Contains(languages, language) {
			return
		}
		imdb := strings.ToLower(strings.TrimSpace(row.Find(".poster").AttrOr("data-imdb", "")))
		if !imdbTitleID.MatchString(imdb) {
			imdb = ""
		}
		// TV rows may identify the episode while the library identifies the series.
		if !episode && imdb != "" && imdbTitleID.MatchString(want) && imdb != want {
			return
		}
		heading := strings.TrimSpace(row.Find(".sub h2").First().Text())
		name := heading
		if parts := napisy24Episode.FindStringSubmatch(heading); parts != nil {
			season, _ := strconv.Atoi(parts[2])
			number, _ := strconv.Atoi(parts[3])
			if !episode || season != query.Season || number != query.Episode {
				return
			}
			name = parts[1]
		} else if episode {
			return
		}
		if !sameName(name, title) {
			return
		}
		info, _ := row.Find(".infoColumn2").First().Html()
		fields := htmlBreak.Split(info, -1)
		value := func(i int) string {
			if i >= len(fields) {
				return ""
			}
			return strings.TrimSpace(htmlTag.ReplaceAllString(fields[i], ""))
		}
		year, _ := strconv.Atoi(value(0))
		fps, _ := strconv.ParseFloat(value(3), 64)
		byID := imdb != "" && imdb == want
		// A movie row needs the movie's year; only an agreeing IMDb ID may stand in for a missing one.
		if !episode && !(year > 0 && year == query.Year) && !(byID && (year == 0 || query.Year == 0)) {
			return
		}
		releases := []string{}
		for _, release := range htmlBreak.Split(row.Find(".sub").AttrOr("data-releases", ""), -1) {
			if release = strings.TrimSpace(release); release != "" {
				releases = append(releases, release)
			}
		}
		result := Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       id,
			SubtitleID:   id,
			Language:     language,
			Format:       string(FormatSRT),
			FPS:          fps,
			HI:           hearingTag.MatchString(strings.Join(releases, " ")),
			Release:      truncate(cmp.Or(bestRelease(query.Video, releases), heading), maxTextRunes),
			MatchedBy:    matchTitle,
			verifiedOnly: !byID,
		}
		if byID {
			result.MatchedBy = matchID
		}
		results = append(results, result)
	})
	return results, nil
}

// bestRelease picks the listed release that agrees most with the video, keeping the site's order on ties.
func bestRelease(video videoRelease, releases []string) string {
	best, top := "", -1
	for _, release := range releases {
		if score, _ := scoreRelease(video, Result{Release: release}, 0); score > top {
			best, top = release, score
		}
	}
	return best
}

// Download signs in with a fresh session, then fetches the SubRip file by its numeric ID from the configured site.
func (p *napisy24) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !napisy24ID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a Napisy24 subtitle ID is required", ErrInvalid)
	}
	client, err := p.login(ctx)
	if err != nil {
		return Downloaded{}, err
	}
	data, header, err := p.fetch(ctx, client, http.MethodGet, "/download?napisId="+fileID+"&typ=sru", "", nil, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	head := bytes.ToLower(bytes.TrimSpace(data[:min(len(data), 512)]))
	if kind, _, _ := mime.ParseMediaType(header.Get("Content-Type")); kind == "text/html" || bytes.HasPrefix(head, []byte("<!doctype html")) || bytes.HasPrefix(head, []byte("<html")) {
		return Downloaded{}, errors.New("Napisy24 returned a web page instead of the subtitle. The file may have been removed")
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// Test signs in with a fresh session.
func (p *napisy24) Test(ctx context.Context) (string, error) {
	if _, err := p.login(ctx); err != nil {
		return "", err
	}
	return "Signed in to Napisy24 for individual downloads", nil
}

// login submits the home page's sign-in form in a new cookie jar and returns a client holding that session only.
func (p *napisy24) login(ctx context.Context) (*http.Client, error) {
	base, _ := url.Parse(p.endpoint)
	host := base.Hostname()
	if ip := net.ParseIP(host); base.Scheme != "https" && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%w: Napisy24 sign-in needs an HTTPS site URL", ErrNotConfigured)
	}
	if p.username == "" || p.password == "" {
		return nil, fmt.Errorf("%w: add the Napisy24 username and password", ErrNotConfigured)
	}
	jar, _ := cookiejar.New(nil)
	client := *p.client
	client.Jar = jar
	doc, err := p.page(ctx, &client, http.MethodGet, "/", "", nil)
	if err != nil {
		return nil, err
	}
	form := doc.Find("form#login-form").First()
	if form.Length() == 0 || form.Find(`input[name="passwd"]`).Length() == 0 {
		return nil, errors.New("Napisy24 answered without its sign-in form. The site may have changed")
	}
	if action, err := base.Parse(form.AttrOr("action", "")); err != nil || action.User != nil || !sameOrigin(base, action) || action.Path != base.Path+"/cb-login" {
		return nil, fmt.Errorf("%w: Napisy24's sign-in form points outside the configured site", ErrUnsafe)
	}
	values := url.Values{}
	form.Find(`input[type="hidden"][name]`).Each(func(_ int, input *goquery.Selection) {
		values.Set(input.AttrOr("name", ""), input.AttrOr("value", ""))
	})
	values.Set("username", p.username)
	values.Set("passwd", p.password)
	if doc, err = p.page(ctx, &client, http.MethodPost, "/cb-login", "application/x-www-form-urlencoded", []byte(values.Encode())); err != nil {
		return nil, err
	}
	// A page can answer 200 with the form again, so only a logout control without a password field proves the session.
	if doc.Find(`input[name="passwd"]`).Length() > 0 || doc.Find(`input[name="op2"][value="logout"]`).Length() == 0 {
		return nil, fmt.Errorf("%w: Napisy24 did not accept the username or password", ErrNotConfigured)
	}
	return &client, nil
}

func (p *napisy24) page(ctx context.Context, client *http.Client, method, route, contentType string, body []byte) (*goquery.Document, error) {
	data, _, err := p.fetch(ctx, client, method, route, contentType, body, searchBodyLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Napisy24 returned an unreadable page")
	}
	return doc, nil
}

// fetch sends one paced request to a fixed route on the configured site and reports the outcome.
func (p *napisy24) fetch(ctx context.Context, client *http.Client, method, route, contentType string, body []byte, limit int) ([]byte, http.Header, error) {
	data, header, err := p.attempt(ctx, client, method, route, contentType, body, limit)
	operations.ReportProvider("subtitles", p.name, err)
	return data, header, err
}

func (p *napisy24) attempt(ctx context.Context, client *http.Client, method, route, contentType string, body []byte, limit int) ([]byte, http.Header, error) {
	if err := p.limiter.Wait(ctx); err != nil {
		return nil, nil, fmt.Errorf("Napisy24 request waited for its rate limit: %w", cmp.Or(ctx.Err(), context.DeadlineExceeded))
	}
	request, err := http.NewRequestWithContext(ctx, method, p.endpoint+route, bytes.NewReader(body))
	if err != nil {
		return nil, nil, errors.New("Napisy24 request could not be built")
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Referer", p.endpoint+"/")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, ErrUnsafe) {
			return nil, nil, fmt.Errorf("%w: Napisy24 redirected outside the configured site", ErrUnsafe)
		}
		return nil, nil, sanitizeProviderError(ctx, "Napisy24 request failed", err, p.password)
	}
	defer response.Body.Close()
	switch {
	case response.Header.Get("Cf-Mitigated") == "challenge":
		return nil, nil, fmt.Errorf("Napisy24 requires a browser challenge (HTTP %d)", response.StatusCode)
	case response.StatusCode == http.StatusOK:
	case response.StatusCode == http.StatusTooManyRequests:
		return nil, nil, statusOnlyError("Napisy24", response)
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return nil, nil, fmt.Errorf("%w: Napisy24 refused the request (HTTP %d). Downloads need a signed-in account", ErrNotConfigured, response.StatusCode)
	case response.StatusCode == http.StatusNotFound && strings.HasPrefix(route, "/download"):
		return nil, nil, fmt.Errorf("%w: Napisy24 no longer has this subtitle", ErrNotFound)
	default:
		return nil, nil, fmt.Errorf("Napisy24 request failed with HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil {
		return nil, nil, sanitizeProviderError(ctx, "Napisy24 request failed", err, p.password)
	}
	if len(data) > limit {
		return nil, nil, fmt.Errorf("%w: Napisy24 response exceeds %d bytes", ErrInvalid, limit)
	}
	return data, response.Header, nil
}
