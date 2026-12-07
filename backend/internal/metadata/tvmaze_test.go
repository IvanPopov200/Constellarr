package metadata_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
)

func TestTVmazeEpisodesReadLookupRedirectAndLeaveSpecialsUnnumbered(t *testing.T) {
	var mu sync.Mutex
	var seen []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, time.Now())
		mu.Unlock()
		switch r.URL.Path {
		case "/lookup/shows":
			switch r.URL.Query().Get("imdb") {
			case "tt0944947":
				http.Redirect(w, r, "https://elsewhere.example/shows/82", http.StatusMovedPermanently)
			case "tt3444938":
				http.Redirect(w, r, "/shows/718", http.StatusMovedPermanently)
			case "tt0000002":
				w.WriteHeader(http.StatusTooManyRequests)
			default:
				http.NotFound(w, r)
			}
		case "/shows/82/episodes":
			if r.URL.Query().Get("specials") != "1" {
				t.Errorf("episodes requested without specials: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `[
				{"id":4952,"name":"Pilot","season":1,"number":1,"airdate":"2011-04-17","airtime":"21:00","airstamp":"2011-04-17T21:00:00-04:00","rating":{"average":8.9}},
				{"id":7001,"name":"Inside","season":1,"number":null,"airdate":"2011-04-20"},
				{"id":7002,"name":"Recap","season":2,"number":null,"airdate":""},
				{"id":4953,"name":"Next","season":2,"number":1,"airdate":"2099-01-01","airtime":"","airstamp":"2099-01-01T12:00:00+00:00"},
				{"id":4954,"name":"Duplicate","season":2,"number":1,"airdate":"2099-01-08"}]`)
		case "/shows/718/episodes":
			fmt.Fprint(w, `[{"id":1,"name":"Monday","season":2024,"number":1,"airdate":"2024-01-08"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := metadata.NewTVmaze(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	episodes, err := client.Episodes(context.Background(), "TT0944947")
	if err != nil {
		t.Fatalf("Episodes: %v", err)
	}
	got := []string{}
	for _, episode := range episodes {
		got = append(got, fmt.Sprintf("S%02dE%02d #%d %s %s%s rated=%v", episode.Season, episode.Number, episode.TVmazeID, episode.Title, episode.AirDate, episode.AirsAt, episode.Rating != nil))
	}
	// Specials stay unnumbered for the library to number stably, IMDb ratings are never replaced by TVmaze's, and an airstamp without an airtime is no time.
	want := []string{"S01E01 #4952 Pilot 2011-04-172011-04-18T01:00:00Z rated=false", "S00E00 #7001 Inside 2011-04-20 rated=false", "S00E00 #7002 Recap  rated=false", "S02E01 #4953 Next 2099-01-01 rated=false"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("episodes = %q, want %q", got, want)
	}
	// The show ID is read from the redirect without following it, and the two requests keep TVmaze's pace.
	if len(seen) != 2 || seen[1].Sub(seen[0]) < 450*time.Millisecond {
		t.Fatalf("requests = %d spanning %v, want 2 paced requests", len(seen), seen[len(seen)-1].Sub(seen[0]))
	}

	for imdbID, kind := range map[string]string{"tt0000001": "not found", "tt3444938": "not found", "tt0000002": "rate limited"} {
		_, err = client.Episodes(context.Background(), imdbID)
		var providerErr *metadata.Error
		if !errors.As(err, &providerErr) || providerErr.Kind != kind || providerErr.Source != "TVmaze" {
			t.Fatalf("%s = %v, want a TVmaze %s error", imdbID, err, kind)
		}
	}
	if _, err = client.Episodes(context.Background(), "tt0000002"); !strings.Contains(err.Error(), "TVmaze rate limit reached") {
		t.Fatalf("rate limit error = %v, want TVmaze named", err)
	}
}
