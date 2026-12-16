package discovery_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

func seedJellyfinUser(t *testing.T, env *environment, userID, jellyfinID, jfURL string) {
	t.Helper()
	ctx := context.Background()
	if _, err := env.pool.Exec(ctx, `INSERT INTO auth_users (id, name, name_key, password_hash, jellyfin_id) VALUES (?1, ?2, ?2, 'hash', ?3)`,
		userID, userID, jellyfinID); err != nil {
		t.Fatalf("seed auth_user: %v", err)
	}
	cfg, err := env.movies.Store.Config(ctx)
	if err != nil {
		t.Fatalf("read movie config: %v", err)
	}
	cfg.JellyfinURL = jfURL
	cfg.JellyfinAPIKey = "synthetic-jellyfin-key"
	if _, err := env.movies.Store.SaveConfig(ctx, cfg); err != nil {
		t.Fatalf("save movie config: %v", err)
	}
}

func newJellyfinTasteServer(t *testing.T, playedVideo, favorites, playedMusic string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		filters := r.URL.Query().Get("Filters")
		types := r.URL.Query().Get("IncludeItemTypes")
		switch {
		case filters == "IsFavorite":
			_, _ = w.Write([]byte(favorites))
		case strings.Contains(types, "MusicAlbum") || strings.Contains(types, "Audio"):
			_, _ = w.Write([]byte(playedMusic))
		default:
			_, _ = w.Write([]byte(playedVideo))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAIStatusAndTailoredExplorePersonalizationAndDismiss(t *testing.T) {
	metadataFixture := newOMDbFixture(t)
	metadataFixture.tmdb = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/tmdb/3/search/movie":
			q := strings.ToLower(r.URL.Query().Get("query"))
			switch {
			case strings.Contains(q, "synthetic lookup"):
				_, _ = w.Write([]byte(`{"results":[{"id":501,"title":"Synthetic Lookup","release_date":"2026-05-15","poster_path":"/syn.jpg","backdrop_path":"/syn-bg.jpg","vote_average":8.4,"genre_ids":[878,53]}]}`))
			case strings.Contains(q, "matrix reloaded"):
				_, _ = w.Write([]byte(`{"results":[{"id":604,"title":"The Matrix Reloaded","release_date":"2003-05-15","poster_path":"/mr.jpg","vote_average":7.2,"genre_ids":[28,878]}]}`))
			case strings.Contains(q, "matrix"):
				_, _ = w.Write([]byte(`{"results":[{"id":603,"title":"The Matrix","release_date":"1999-03-31","poster_path":"/m.jpg","vote_average":8.7,"genre_ids":[28,878]}]}`))
			default:
				_, _ = w.Write([]byte(`{"results":[]}`))
			}
		case r.URL.Path == "/tmdb/3/movie/501":
			_, _ = w.Write([]byte(`{"id":501,"imdb_id":"tt1234567","title":"Synthetic Lookup","release_date":"2026-05-15"}`))
		case r.URL.Path == "/tmdb/3/movie/603":
			_, _ = w.Write([]byte(`{"id":603,"imdb_id":"tt0133093","title":"The Matrix","release_date":"1999-03-31"}`))
		case r.URL.Path == "/tmdb/3/movie/604":
			_, _ = w.Write([]byte(`{"id":604,"imdb_id":"tt0234215","title":"The Matrix Reloaded","release_date":"2003-05-15"}`))
		default:
			http.NotFound(w, r)
		}
	}

	env := newEnvironment(t, envOptions{withActor: true, metadata: metadataFixture})
	// Before AI is configured, status reports false and tailored returns cleanly without calling any provider.
	status, raw := env.call(t, http.MethodGet, "/api/v1/ai/status", "", callOptions{user: testUserA, perms: readRecommendations})
	if status != http.StatusOK || decode[discovery.AIStatus](t, raw).Configured {
		t.Fatalf("unconfigured ai status: %d %s", status, raw)
	}

	// Seed a Jellyfin server with watched + favorite items and add one owned movie to the library.
	jf := newJellyfinTasteServer(t,
		`{"Items":[{"Name":"The Matrix","Type":"Movie","ProductionYear":1999,"Genres":["Sci-Fi"],"ProviderIds":{"Imdb":"tt0133093"},"UserData":{"Played":true}}]}`,
		`{"Items":[{"Name":"Blade Runner 2049","Type":"Movie","ProductionYear":2017,"Genres":["Sci-Fi","Drama"],"ProviderIds":{"Imdb":"tt1856101"},"UserData":{"IsFavorite":true}}]}`,
		`{"Items":[]}`,
	)
	seedJellyfinUser(t, env, testUserA, "jf-user-a", jf.URL)
	if _, err := env.movies.Add(context.Background(), movies.AddInput{
		IMDbID: "tt0234215", Metadata: metadata.Title{IMDbID: "tt0234215", Title: "The Matrix Reloaded", Year: 2003, Genres: []string{"Action"}},
	}); err != nil {
		t.Fatalf("add owned movie: %v", err)
	}

	// AI suggests one already-watched (The Matrix), one already-owned (The Matrix Reloaded), and one fresh pick (Synthetic Lookup).
	reply := `{"candidates":[
		{"title":"The Matrix","mediaType":"movie","year":1999,"reason":"Already watched in Jellyfin"},
		{"title":"The Matrix Reloaded","mediaType":"movie","year":2003,"reason":"Already in library"},
		{"title":"Synthetic Lookup","mediaType":"movie","year":2026,"reason":"Matches your love of Blade Runner 2049"}
	]}`
	fixture := newAIFixture(t, reply)
	configureAI(t, env, fixture, "synthetic-ai-secret")

	status, raw = env.call(t, http.MethodGet, "/api/v1/ai/status", "", callOptions{user: testUserA, perms: readRecommendations})
	if status != http.StatusOK || !decode[discovery.AIStatus](t, raw).Configured {
		t.Fatalf("configured ai status: %d %s", status, raw)
	}

	status, raw = env.call(t, http.MethodPost, "/api/v1/explore/tailored/refresh", `{}`, callOptions{user: testUserA, perms: requesterRights})
	if status != http.StatusOK {
		t.Fatalf("POST explore/tailored/refresh: %d %s", status, raw)
	}
	view := decode[discovery.TailoredView](t, raw)
	if !view.AIConfigured || view.Recommendation == nil {
		t.Fatalf("tailored view = %+v", view)
	}
	if len(view.Recommendation.Candidates) != 1 || view.Recommendation.Candidates[0].Title != "Synthetic Lookup" {
		t.Fatalf("expected only fresh pick Synthetic Lookup (owned & watched filtered), got %+v", view.Recommendation.Candidates)
	}
	got := view.Recommendation.Candidates[0]
	if !got.Verified || got.TMDBID != 501 || got.ProviderID != "tt1234567" || got.Rating != 8.4 || got.Poster == "" {
		t.Fatalf("TMDB-enriched candidate = %+v", got)
	}
	status, raw = env.call(t, http.MethodGet, "/api/v1/explore/tailored", "", callOptions{user: testUserA, perms: requesterRights})
	if status != http.StatusOK || decode[discovery.TailoredView](t, raw).Refreshing {
		t.Fatalf("reading a short Explore result triggered another generation: %d %s", status, raw)
	}

	// Verify the prompt carried the user's Jellyfin favorite and watched history.
	prompts, _, _ := fixture.snapshot()
	if len(prompts) == 0 || !strings.Contains(prompts[0], "Blade Runner 2049") || !strings.Contains(prompts[0], "The Matrix") {
		t.Fatalf("prompt missing Jellyfin taste signals: %v", prompts)
	}

	// Dismissing the candidate marks it dismissed and keeps it out of subsequent refreshes.
	recID := view.Recommendation.ID
	status, raw = env.call(t, http.MethodPost, "/api/v1/recommendations/"+recID+"/dismiss", `{"candidate":0}`, callOptions{user: testUserA, perms: readRecommendations})
	if status != http.StatusOK {
		t.Fatalf("POST dismiss: %d %s", status, raw)
	}
	dismissedRec := decode[discovery.Recommendation](t, raw)
	if !dismissedRec.Candidates[0].Dismissed {
		t.Fatalf("expected candidate 0 dismissed, got %+v", dismissedRec.Candidates[0])
	}

	status, raw = env.call(t, http.MethodPost, "/api/v1/explore/tailored/refresh", `{}`, callOptions{user: testUserA, perms: requesterRights})
	if status != http.StatusOK {
		t.Fatalf("second refresh: %d %s", status, raw)
	}
	afterDismiss := decode[discovery.TailoredView](t, raw)
	if len(afterDismiss.Recommendation.Candidates) != 0 {
		t.Fatalf("dismissed title should be filtered out on refresh, got %+v", afterDismiss.Recommendation.Candidates)
	}
}

func TestWatchTonightPicksUnwatchedLibraryAndDropsHallucinations(t *testing.T) {
	metadataFixture := newOMDbFixture(t)
	env := newEnvironment(t, envOptions{withActor: true, metadata: metadataFixture})
	ctx := context.Background()

	// Create two real files on disk so both movies count as available in the library.
	cfg, err := env.movies.Store.Config(ctx)
	if err != nil {
		t.Fatalf("movie config: %v", err)
	}
	root := cfg.RootFolders[0]
	makeFile := func(name string) movies.File {
		rel := name + ".mkv"
		full := filepath.Join(root.Path, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
		return movies.File{RootID: root.ID, Path: rel, Size: 5}
	}

	watchedMovie, err := env.movies.Add(ctx, movies.AddInput{
		IMDbID: "tt0133093", Metadata: metadata.Title{IMDbID: "tt0133093", Title: "The Matrix", Year: 1999, Runtime: 136, Genres: []string{"Sci-Fi"}},
	})
	if err != nil {
		t.Fatalf("add watched movie: %v", err)
	}
	watchedMovie.Files = []movies.File{makeFile("matrix")}
	if _, err := env.movies.Store.Save(ctx, watchedMovie); err != nil {
		t.Fatal(err)
	}

	unwatchedMovie, err := env.movies.Add(ctx, movies.AddInput{
		IMDbID: "tt1234567", Metadata: metadata.Title{IMDbID: "tt1234567", Title: "Synthetic Lookup", Year: 2026, Runtime: 92, Genres: []string{"Thriller"}},
	})
	if err != nil {
		t.Fatalf("add unwatched movie: %v", err)
	}
	unwatchedMovie.Files = []movies.File{makeFile("synthetic")}
	if _, err := env.movies.Store.Save(ctx, unwatchedMovie); err != nil {
		t.Fatal(err)
	}

	jf := newJellyfinTasteServer(t,
		`{"Items":[{"Name":"The Matrix","Type":"Movie","ProductionYear":1999,"ProviderIds":{"Imdb":"tt0133093"},"UserData":{"Played":true}}]}`,
		`{"Items":[]}`,
		`{"Items":[]}`,
	)
	seedJellyfinUser(t, env, testUserA, "jf-user-a", jf.URL)

	// Model returns the real unwatched ID plus a hallucinated ID; only the real ID should survive.
	reply := fmt.Sprintf(`{"picks":[{"id":"m:%s","reason":"Tight 92-minute thriller ready to watch."},{"id":"m:does-not-exist","reason":"Hallucinated"}]}`, unwatchedMovie.ID)
	fixture := newAIFixture(t, reply)
	configureAI(t, env, fixture, "synthetic-ai-secret")

	body, _ := json.Marshal(discovery.WatchTonightInput{Mood: "gripping", MaxMins: 100})
	status, raw := env.call(t, http.MethodPost, "/api/v1/home/watch-tonight", string(body), callOptions{user: testUserA, perms: readRecommendations})
	if status != http.StatusOK {
		t.Fatalf("POST watch-tonight: %d %s", status, raw)
	}
	result := decode[discovery.WatchTonightResult](t, raw)
	if !result.UnwatchedOnly || result.PoolSize != 1 || len(result.Picks) != 1 {
		t.Fatalf("watch-tonight result = %+v", result)
	}
	if result.Picks[0].LibraryID != unwatchedMovie.ID || result.Picks[0].Title != "Synthetic Lookup" {
		t.Fatalf("unexpected pick = %+v", result.Picks[0])
	}
	prompts, _, _ := fixture.snapshot()
	if len(prompts) == 0 || strings.Contains(prompts[0], "The Matrix") || !strings.Contains(prompts[0], "Synthetic Lookup") {
		t.Fatalf("watched movie should not enter unwatched catalog prompt: %v", prompts)
	}
}

func TestMusicTailoredRecommendsVerifiedAlbumsAndExcludesOwned(t *testing.T) {
	musicStub := newStubMusic()
	ownedMBID := "11111111-1111-4111-8111-111111111111"
	freshMBID := "22222222-2222-4222-8222-222222222222"
	musicStub.catalogArtists = []string{"Radiohead"}
	musicStub.catalogAlbums = []discovery.MusicItem{{ID: ownedMBID, Title: "OK Computer", Artist: "Radiohead", Year: 1997}}
	musicStub.items[ownedMBID] = discovery.MusicItem{ID: ownedMBID, Title: "OK Computer", Artist: "Radiohead", Year: 1997}
	musicStub.items[freshMBID] = discovery.MusicItem{ID: freshMBID, Title: "Kid A", Artist: "Radiohead", Year: 2000}

	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t), music: musicStub})
	reply := `{"candidates":[
		{"title":"OK Computer","artist":"Radiohead","mediaType":"music","year":1997,"reason":"Already owned"},
		{"title":"Kid A","artist":"Radiohead","mediaType":"music","year":2000,"reason":"Essential follow-up you are missing"}
	]}`
	fixture := newAIFixture(t, reply)
	configureAI(t, env, fixture, "synthetic-ai-secret")

	status, raw := env.call(t, http.MethodPost, "/api/v1/music/recommendations/refresh", `{}`, callOptions{user: testUserA, perms: librarianRights})
	if status != http.StatusOK {
		t.Fatalf("POST music/recommendations/refresh: %d %s", status, raw)
	}
	view := decode[discovery.TailoredView](t, raw)
	if view.Recommendation == nil || len(view.Recommendation.Candidates) != 1 {
		t.Fatalf("expected 1 fresh music candidate, got %+v", view)
	}
	pick := view.Recommendation.Candidates[0]
	if !pick.Verified || pick.ProviderID != freshMBID || pick.Title != "Kid A" || pick.Artist != "Radiohead" {
		t.Fatalf("music candidate = %+v", pick)
	}
	status, raw = env.call(t, http.MethodGet, "/api/v1/music/recommendations", "", callOptions{user: testUserA, perms: librarianRights})
	if status != http.StatusOK || decode[discovery.TailoredView](t, raw).Refreshing {
		t.Fatalf("reading a short music result triggered another generation: %d %s", status, raw)
	}
	prompts, _, _ := fixture.snapshot()
	if len(prompts) == 0 || !strings.Contains(prompts[0], "Radiohead") || !strings.Contains(prompts[0], "OK Computer") {
		t.Fatalf("music prompt missing library context: %v", prompts)
	}
}

func expectRecommendationChange(t *testing.T, client *events.Client) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case event := <-client.Events:
			if event.Topic == events.Recommendations {
				if event.Data != (events.Item{ID: testUserA}) {
					t.Fatalf("wrong recommendation owner: %+v", event.Data)
				}
				return
			}
		case <-timeout:
			t.Fatal("refresh did not signal completion")
		}
	}
}

func TestFailedAutomaticRefreshBacksOffButAllowsManualRetry(t *testing.T) {
	stub := newStubMusic()
	stub.catalogArtists = []string{"Example Artist"}
	env := newEnvironment(t, envOptions{withActor: true, music: stub})
	fixture := newAIFixture(t, "")
	configureAI(t, env, fixture, "synthetic-ai-secret")
	fixture.set("", http.StatusServiceUnavailable)
	const path = "/api/v1/music/recommendations"
	opts := callOptions{user: testUserA, perms: librarianRights}
	changes := events.Subscribe()
	defer changes.Close()
	for _, want := range []bool{true, false} {
		status, raw := env.call(t, http.MethodGet, path, "", opts)
		if status != http.StatusOK || decode[discovery.TailoredView](t, raw).Refreshing != want {
			t.Fatalf("expected refreshing=%t, got %d %s", want, status, raw)
		}
		if want {
			expectRecommendationChange(t, changes)
		}
	}
	if status, raw := env.call(t, http.MethodPost, path+"/refresh", "{}", opts); status == http.StatusOK {
		t.Fatalf("expected failed manual retry, got %d %s", status, raw)
	}
	expectRecommendationChange(t, changes)
	fixture.set(`{"candidates":[{"title":"Test Album","artist":"Example Artist","mediaType":"music","year":2024}]}`, 0)
	if status, raw := env.call(t, http.MethodPost, path+"/refresh", "{}", opts); status != http.StatusOK {
		t.Fatalf("manual retry: %d %s", status, raw)
	}
	expectRecommendationChange(t, changes)
}

func TestBackgroundRefreshSignalsReadyPicks(t *testing.T) {
	stub := newStubMusic()
	stub.catalogArtists = []string{"Example Artist"}
	env := newEnvironment(t, envOptions{withActor: true, music: stub})
	fixture := newAIFixture(t, `{"candidates":[{"title":"Test Album","artist":"Example Artist","mediaType":"music","year":2024}]}`)
	configureAI(t, env, fixture, "synthetic-ai-secret")
	changes := events.Subscribe()
	defer changes.Close()
	load := func() discovery.TailoredView {
		status, raw := env.call(t, http.MethodGet, "/api/v1/music/recommendations", "", callOptions{user: testUserA, perms: librarianRights})
		if status != http.StatusOK {
			t.Fatalf("music recommendations: %d %s", status, raw)
		}
		return decode[discovery.TailoredView](t, raw)
	}
	if !load().Refreshing {
		t.Fatal("expected a background refresh")
	}
	expectRecommendationChange(t, changes)
	if view := load(); view.Refreshing || view.Recommendation == nil {
		t.Fatalf("refresh had not settled when the event arrived: %+v", view)
	}
}
