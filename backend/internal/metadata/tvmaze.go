package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultTVmazeURL = "https://api.tvmaze.com"
	maxTVmazeBytes   = 32 << 20
)

// TVmaze allows about 20 calls per 10 seconds from one address; every request, redirects included, waits its turn.
var tvmazePace = struct {
	sync.Mutex
	next    time.Time
	spacing time.Duration
}{spacing: 500 * time.Millisecond}

type pacedTransport struct{}

func (pacedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tvmazePace.Lock()
	start := time.Now()
	if tvmazePace.next.After(start) {
		start = tvmazePace.next
	}
	tvmazePace.next = start.Add(tvmazePace.spacing)
	tvmazePace.Unlock()
	timer := time.NewTimer(time.Until(start))
	defer timer.Stop()
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-timer.C:
	}
	return http.DefaultTransport.RoundTrip(req)
}

// TVmaze supplies complete episode lists, including specials and announced episodes, without an API key.
type TVmaze struct {
	base *url.URL
	http *http.Client
}

func NewTVmaze(baseURL string) (*TVmaze, error) {
	base, err := parseBaseURL(baseURL, DefaultTVmazeURL)
	if err != nil {
		return nil, err
	}
	return &TVmaze{base: base, http: &http.Client{Timeout: requestTimeout, Transport: pacedTransport{}, CheckRedirect: sameOrigin(base)}}, nil
}

type tvmazeEpisode struct {
	Name    string `json:"name"`
	Season  int    `json:"season"`
	Number  *int   `json:"number"`
	Airdate string `json:"airdate"`
	Rating  struct {
		Average *float64 `json:"average"`
	} `json:"rating"`
}

// Episodes finds the show by IMDb ID and returns every episode; a show TVmaze does not know is a "not found" error.
func (t *TVmaze) Episodes(ctx context.Context, imdbID string) ([]Episode, error) {
	id := strings.ToLower(strings.TrimSpace(imdbID))
	if !ValidIMDbID(id) {
		return nil, errors.New("metadata: an IMDb ID must be tt followed by 7 to 12 digits")
	}
	var show struct {
		ID int `json:"id"`
	}
	if err := t.get(ctx, "/lookup/shows", url.Values{"imdb": {id}}, &show); err != nil {
		return nil, err
	}
	if show.ID <= 0 {
		return nil, &Error{Op: "episodes", Kind: "invalid response", Source: "TVmaze"}
	}
	var items []tvmazeEpisode
	if err := t.get(ctx, "/shows/"+strconv.Itoa(show.ID)+"/episodes", url.Values{"specials": {"1"}}, &items); err != nil {
		return nil, err
	}
	episodes := make([]Episode, 0, len(items))
	seen := map[[2]int]bool{}
	specials := 0
	for _, item := range items {
		season, number := item.Season, 0
		if item.Number != nil {
			number = *item.Number
		}
		// TVmaze leaves specials unnumbered inside a regular season; S00 numbers them in air order.
		if number <= 0 {
			specials++
			season, number = 0, specials
		}
		key := [2]int{season, number}
		if season < 0 || season > maxSeasons || number > maxSeasonEpisodes || seen[key] {
			continue
		}
		seen[key] = true
		var rating *float64
		if average := item.Rating.Average; average != nil && *average > 0 && *average <= 10 {
			rating = average
		}
		episodes = append(episodes, Episode{Title: strings.TrimSpace(item.Name), Season: season, Number: number, AirDate: parseDate(item.Airdate), Rating: rating})
	}
	return episodes, nil
}

func (t *TVmaze) get(ctx context.Context, path string, query url.Values, into any) error {
	target := t.base.JoinPath(path)
	target.RawQuery = query.Encode()
	status, body, err := fetch(ctx, t.http, "episodes", *target, maxTVmazeBytes)
	if err == nil && status == http.StatusNotFound {
		err = &Error{Op: "episodes", Kind: "not found", Status: status}
	} else if err == nil {
		err = statusError("episodes", status)
	}
	if providerErr, ok := err.(*Error); ok {
		providerErr.Source = "TVmaze"
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(body, into) != nil {
		return &Error{Op: "episodes", Kind: "invalid response", Source: "TVmaze"}
	}
	return nil
}
