package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestSubX(t *testing.T, handler http.HandlerFunc) *subX {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newSubX(Provider{ID: "subx", Name: "SubX", Type: providerTypeSubX,
		Settings: map[string]string{"endpoint": server.URL, "apiKey": "x-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubXSearchesMoviesAndEpisodesAndDownloads(t *testing.T) {
	var queries []string
	provider := newTestSubX(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer x-"+t.Name() {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/api/subtitles/search":
			queries = append(queries, r.URL.Query().Encode())
			if r.URL.Query().Get("video_type") == "episode" {
				serveFixture(t, w, "subx/search_episode.json")
			} else {
				serveFixture(t, w, "subx/search_movie.json")
			}
		case "/api/subtitles/1c7a3d2f-9b5e-4a2f-8d4c-3e6f7a8b9c01/download":
			w.Header().Set("Content-Disposition", `attachment; filename="Show.S02E03.1080p.WEB-DL-GRP.srt"`)
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()

	if none, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en", "pt"}}); err != nil || len(none) != 0 || len(queries) != 0 {
		t.Fatalf("a search without Spanish must not reach SubX: %+v, %v", none, err)
	}
	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"es-419"}})
	if err != nil || len(movie) != 2 || queries[0] != "imdb_id=tt0133093&limit=200&video_type=movie" {
		t.Fatalf("movie search = %+v, %v, %v", movie, err, queries)
	}
	if got := movie[0]; got.Language != "es" || got.Release != "Film.2020.1080p.WEB-DL-GRP" || got.MatchedBy != matchID || got.verifiedOnly || got.Downloads != 120 {
		t.Fatalf("named movie result = %+v", got)
	}
	if got := movie[1]; got.Release != "Sirve para la versión BluRay" || got.MatchedBy != matchTitle || !got.verifiedOnly {
		t.Fatalf("unnamed movie result = %+v", got)
	}
	title, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"es"}})
	if err != nil || len(title) != 2 || queries[1] != "limit=200&title=Film&video_type=movie&year=2020" || title[0].MatchedBy != matchTitle || !title[0].verifiedOnly {
		t.Fatalf("title search = %+v, %v, %v", title, err, queries)
	}

	// The labelled episode is proven; the season pack stays manual; other episodes and seasons are dropped.
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"es"}})
	if err != nil || len(episode) != 2 || queries[2] != "imdb_id=tt0903747&limit=200&season=2&video_type=episode" ||
		episode[0].MatchedBy != matchID || episode[0].verifiedOnly || episode[1].MatchedBy != matchTitle || !episode[1].verifiedOnly {
		t.Fatalf("episode search = %+v, %v, %v", episode, err, queries)
	}

	downloaded, err := provider.Download(ctx, episode[0].FileID)
	if err != nil || downloaded.FileName != "Show.S02E03.1080p.WEB-DL-GRP.srt" || string(downloaded.Data) != testSRT {
		t.Fatalf("download = %+v, %v", downloaded.FileName, err)
	}
	for _, id := range []string{"../etc", "1", "https://elsewhere.example/x"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q must be refused before any request: %v", id, err)
		}
	}
}

func TestSubXMapsKeyAndRateLimitErrors(t *testing.T) {
	status, body := http.StatusUnauthorized, `{"detail":"Invalid authentication credentials"}`
	provider := newTestSubX(t, func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "45")
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
	ctx := context.Background()
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "Invalid authentication credentials") {
		t.Fatalf("rejected key = %v", err)
	}
	status, body = http.StatusTooManyRequests, `{"detail":"Rate limit exceeded"}`
	var limit *limitError
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"es"}}); !errors.Is(err, ErrRateLimited) || !errors.As(err, &limit) || limit.wait != 45*time.Second {
		t.Fatalf("rate limit = %v", err)
	}
	status, body = http.StatusOK, `{"detail":"Unexpected service"}`
	if _, err := provider.Test(ctx); err == nil {
		t.Fatal("an unrelated endpoint must not confirm the key")
	}
	body = `{"items":[],"total":0}`
	if message, err := provider.Test(ctx); err != nil || message != "API key accepted" {
		t.Fatalf("test = %q, %v", message, err)
	}
}
