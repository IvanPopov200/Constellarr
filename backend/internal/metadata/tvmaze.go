package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultTVmazeURL = "https://api.tvmaze.com"
	maxTVmazeBytes   = 32 << 20
)

// TVmaze allows about 20 calls per 10 seconds from one address, so requests leave at least 500 ms apart.
var tvmazePace = struct {
	sync.Mutex
	next    time.Time
	spacing time.Duration
}{spacing: 500 * time.Millisecond}

func waitTVmazeTurn(ctx context.Context) error {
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
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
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
	// The IMDb lookup answers with a redirect whose path carries the show ID, so redirects are read, never followed.
	noRedirects := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &TVmaze{base: base, http: &http.Client{Timeout: requestTimeout, CheckRedirect: noRedirects}}, nil
}

type tvmazeEpisode struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Season   int    `json:"season"`
	Number   *int   `json:"number"`
	Airdate  string `json:"airdate"`
	Airtime  string `json:"airtime"`
	Airstamp string `json:"airstamp"`
}

// Episodes finds the show by IMDb ID and returns every episode; a show TVmaze does not know, or numbers by year, is a "not found" error.
func (t *TVmaze) Episodes(ctx context.Context, imdbID string) ([]Episode, error) {
	id := strings.ToLower(strings.TrimSpace(imdbID))
	if !ValidIMDbID(id) {
		return nil, errors.New("metadata: an IMDb ID must be tt followed by 7 to 12 digits")
	}
	resp, body, err := t.get(ctx, "/lookup/shows", url.Values{"imdb": {id}})
	if err != nil {
		return nil, err
	}
	var show struct {
		ID int `json:"id"`
	}
	if location, err := resp.Location(); err == nil {
		show.ID, _ = strconv.Atoi(path.Base(location.Path))
	} else {
		_ = json.Unmarshal(body, &show)
	}
	if show.ID <= 0 {
		return nil, &Error{Op: "episodes", Kind: "invalid response", Source: "TVmaze"}
	}
	_, body, err = t.get(ctx, "/shows/"+strconv.Itoa(show.ID)+"/episodes", url.Values{"specials": {"1"}})
	if err != nil {
		return nil, err
	}
	var items []tvmazeEpisode
	if json.Unmarshal(body, &items) != nil {
		return nil, &Error{Op: "episodes", Kind: "invalid response", Source: "TVmaze"}
	}
	episodes := make([]Episode, 0, len(items))
	seen := map[[2]int]bool{}
	regular := 0
	for _, item := range items {
		season, number := item.Season, 0
		if item.Number != nil {
			number = *item.Number
		}
		if number <= 0 || season <= 0 {
			season, number = 0, 0
		} else if season > maxSeasons {
			// Seasons numbered by year do not fit SxxEyy numbering, so OMDb's numbering is used instead.
			return nil, &Error{Op: "episodes", Kind: "not found", Source: "TVmaze"}
		}
		key := [2]int{season, number}
		if number > maxSeasonEpisodes || (season > 0 && seen[key]) {
			continue
		}
		seen[key] = true
		if season > 0 {
			regular++
		}
		airsAt := ""
		// Without an airtime TVmaze still sends a placeholder airstamp, so only a listed time counts as known.
		if stamp, err := time.Parse(time.RFC3339, item.Airstamp); err == nil && strings.TrimSpace(item.Airtime) != "" {
			airsAt = stamp.UTC().Format(time.RFC3339)
		}
		episodes = append(episodes, Episode{Title: strings.TrimSpace(item.Name), Season: season, Number: number, AirDate: parseDate(item.Airdate), AirsAt: airsAt, TVmazeID: item.ID})
	}
	if regular == 0 {
		return nil, &Error{Op: "episodes", Kind: "not found", Source: "TVmaze"}
	}
	return episodes, nil
}

// get waits for a TVmaze turn before the timed request starts, so queueing never counts against the timeout.
func (t *TVmaze) get(ctx context.Context, path string, query url.Values) (*http.Response, []byte, error) {
	if err := waitTVmazeTurn(ctx); err != nil {
		return nil, nil, err
	}
	target := t.base.JoinPath(path)
	target.RawQuery = query.Encode()
	resp, body, err := fetch(ctx, t.http, "episodes", *target, maxTVmazeBytes)
	switch {
	case err != nil:
	case resp.StatusCode == http.StatusNotFound:
		err = &Error{Op: "episodes", Kind: "not found", Status: resp.StatusCode}
	case resp.StatusCode < http.StatusMultipleChoices || resp.StatusCode >= http.StatusBadRequest:
		err = statusError("episodes", resp.StatusCode)
	}
	if providerErr, ok := err.(*Error); ok {
		providerErr.Source = "TVmaze"
	}
	report("TVmaze", err)
	if err != nil {
		return nil, nil, err
	}
	return resp, body, nil
}
