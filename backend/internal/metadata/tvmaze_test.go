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

func TestTVmazeEpisodesFollowLookupAndNumberSpecials(t *testing.T) {
	var mu sync.Mutex
	var seen []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, time.Now())
		mu.Unlock()
		switch r.URL.Path {
		case "/lookup/shows":
			if r.URL.Query().Get("imdb") != "tt0944947" {
				http.NotFound(w, r)
				return
			}
			http.Redirect(w, r, "/shows/82", http.StatusMovedPermanently)
		case "/shows/82":
			fmt.Fprint(w, `{"id":82,"name":"Fixture"}`)
		case "/shows/82/episodes":
			if r.URL.Query().Get("specials") != "1" {
				t.Errorf("episodes requested without specials: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `[
				{"name":"Pilot","season":1,"number":1,"type":"regular","airdate":"2011-04-17","rating":{"average":8.9}},
				{"name":"Inside","season":1,"number":null,"type":"significant_special","airdate":"2011-04-20","rating":{"average":null}},
				{"name":"Recap","season":2,"number":null,"type":"insignificant_special","airdate":"","rating":{"average":null}},
				{"name":"Next","season":2,"number":1,"type":"regular","airdate":"2099-01-01","rating":{"average":null}},
				{"name":"Duplicate","season":2,"number":1,"type":"regular","airdate":"2099-01-08","rating":{"average":null}}]`)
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
		got = append(got, fmt.Sprintf("S%02dE%02d %s %s %v", episode.Season, episode.Number, episode.Title, episode.AirDate, episode.Rating != nil))
	}
	want := []string{"S01E01 Pilot 2011-04-17 true", "S00E01 Inside 2011-04-20 false", "S00E02 Recap  false", "S02E01 Next 2099-01-01 false"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("episodes = %q, want %q", got, want)
	}
	// Three requests, redirect included, stay at TVmaze's two-per-second pace.
	if len(seen) != 3 || seen[2].Sub(seen[0]) < 900*time.Millisecond {
		t.Fatalf("requests = %d spanning %v, want 3 paced requests", len(seen), seen[len(seen)-1].Sub(seen[0]))
	}

	_, err = client.Episodes(context.Background(), "tt0000001")
	var providerErr *metadata.Error
	if !errors.As(err, &providerErr) || providerErr.Kind != "not found" || !strings.Contains(err.Error(), "title was not found") {
		t.Fatalf("unknown show = %v, want a not found error", err)
	}
}

func TestTVmazeRejectsCrossOriginRedirects(t *testing.T) {
	other := serve(t, `{"id":1}`, http.StatusOK)
	server := httptest.NewServer(http.RedirectHandler(other.URL+"/shows/1", http.StatusMovedPermanently))
	defer server.Close()
	client, err := metadata.NewTVmaze(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Episodes(context.Background(), "tt0944947")
	var providerErr *metadata.Error
	if !errors.As(err, &providerErr) || providerErr.Kind != "cross-origin redirect" {
		t.Fatalf("got %v, want a cross-origin redirect error", err)
	}
}
