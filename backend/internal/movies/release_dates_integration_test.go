package movies_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

func newReleaseDatesProvider(t *testing.T, tmdbStatus *atomic.Int32) *httptest.Server {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/tmdb/3/") {
			if status := int(tmdbStatus.Load()); status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			switch strings.TrimPrefix(r.URL.Path, "/tmdb/3/") {
			case "find/tt1234567":
				fmt.Fprint(w, `{"movie_results":[{"id":603,"title":"Synthetic Release"}]}`)
			case "movie/603":
				if r.URL.Query().Get("append_to_response") != "release_dates" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				fmt.Fprint(w, `{"id":603,"release_dates":{"results":[
					{"iso_3166_1":"US","release_dates":[
						{"type":3,"release_date":"2026-06-05T00:00:00.000Z"},
						{"type":4,"release_date":"2026-07-20T00:00:00.000Z"}
					]},
					{"iso_3166_1":"GB","release_dates":[
						{"type":3,"release_date":"2026-06-12T00:00:00.000Z"},
						{"type":5,"release_date":"2026-09-10T00:00:00.000Z"}
					]},
					{"iso_3166_1":"DE","release_dates":[
						{"type":5,"release_date":"2026-08-25T00:00:00.000Z"}
					]}
				]}}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		fmt.Fprint(w, `{"Title":"Synthetic Release","Year":"2026","Released":"05 Jun 2026","Type":"movie","imdbID":"tt1234567","Response":"True"}`)
	}))
	t.Cleanup(provider.Close)
	return provider
}

func TestMovieReleaseDatesFetchRegionSwitchAndFailurePreservation(t *testing.T) {
	ctx := context.Background()
	var tmdbStatus atomic.Int32
	tmdbStatus.Store(http.StatusOK)
	provider := newReleaseDatesProvider(t, &tmdbStatus)

	env := newTestEnv(t, "")
	cfg := env.config(t)
	if cfg.ReleaseRegion != "US" {
		t.Fatalf("default releaseRegion = %q, want US", cfg.ReleaseRegion)
	}
	cfg.MetadataURL, cfg.MetadataAPIKey = provider.URL, "omdb-secret"
	env.saveConfig(t, cfg)

	added, err := env.service.Add(ctx, movies.AddInput{IMDbID: "tt1234567", Monitored: true, RootID: env.rootID})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	wantUS := metadata.ReleaseDates{Cinema: "2026-06-05", Digital: "2026-07-20", Physical: "2026-08-25"}
	if added.ReleaseDates != wantUS {
		t.Fatalf("Add releaseDates = %+v, want %+v", added.ReleaseDates, wantUS)
	}

	// Changing releaseRegion updates existing movies on their next refresh, normalizing lowercase input.
	cfg.ReleaseRegion = "gb"
	savedCfg, err := env.service.SetConfig(ctx, cfg)
	if err != nil || savedCfg.ReleaseRegion != "GB" {
		t.Fatalf("SetConfig gb = %q, %v; want GB", savedCfg.ReleaseRegion, err)
	}
	refreshed, err := env.service.Refresh(ctx, added.ID)
	if err != nil {
		t.Fatalf("Refresh after region change: %v", err)
	}
	wantGB := metadata.ReleaseDates{Cinema: "2026-06-12", Digital: "2026-07-20", Physical: "2026-09-10"}
	if refreshed.ReleaseDates != wantGB {
		t.Fatalf("Refresh GB releaseDates = %+v, want %+v", refreshed.ReleaseDates, wantGB)
	}

	// With a warm TMDB cache and a new region, a 502 outage must not overwrite stored dates from stale cache.
	cfg.ReleaseRegion = "DE"
	env.saveConfig(t, cfg)
	tmdbStatus.Store(http.StatusBadGateway)
	kept, err := env.service.Refresh(ctx, added.ID)
	if err != nil {
		t.Fatalf("Refresh during warm-cache TMDB outage: %v", err)
	}
	if kept.ReleaseDates != wantGB {
		t.Fatalf("releaseDates after warm-cache TMDB outage = %+v, want preserved %+v", kept.ReleaseDates, wantGB)
	}
	tmdbStatus.Store(http.StatusNotFound)
	kept, err = env.service.Refresh(ctx, added.ID)
	if err != nil {
		t.Fatalf("Refresh during TMDB 404: %v", err)
	}
	if kept.ReleaseDates != wantGB {
		t.Fatalf("releaseDates after TMDB 404 = %+v, want preserved %+v", kept.ReleaseDates, wantGB)
	}
}

func TestMovieReleaseDatesWithoutOMDb(t *testing.T) {
	ctx := context.Background()
	var tmdbStatus atomic.Int32
	tmdbStatus.Store(http.StatusOK)
	provider := newReleaseDatesProvider(t, &tmdbStatus)
	t.Setenv("OMDB_PROXY_URL", provider.URL)

	env := newTestEnv(t, "")
	cfg := env.config(t)
	cfg.MetadataURL, cfg.MetadataAPIKey = "https://www.omdbapi.com/", ""
	env.saveConfig(t, cfg)
	view, err := env.service.ConfigView(ctx)
	if err != nil || view.MetadataConfigured || !view.TMDBConfigured {
		t.Fatalf("ConfigView = metadata:%v tmdb:%v err:%v; want OMDb off and TMDB on", view.MetadataConfigured, view.TMDBConfigured, err)
	}

	added, err := env.service.Add(ctx, movies.AddInput{
		IMDbID:    "tt1234567",
		Metadata:  metadata.Title{Title: "Manual TMDB Release", Year: 2026},
		Monitored: true,
		RootID:    env.rootID,
	})
	if err != nil {
		t.Fatalf("manual Add without OMDb: %v", err)
	}
	wantUS := metadata.ReleaseDates{Cinema: "2026-06-05", Digital: "2026-07-20", Physical: "2026-08-25"}
	if added.ReleaseDates != wantUS {
		t.Fatalf("Add releaseDates = %+v, want %+v", added.ReleaseDates, wantUS)
	}

	cfg.ReleaseRegion = "GB"
	env.saveConfig(t, cfg)
	refreshed, err := env.service.Refresh(ctx, added.ID)
	if err != nil {
		t.Fatalf("Refresh without OMDb: %v", err)
	}
	wantGB := metadata.ReleaseDates{Cinema: "2026-06-12", Digital: "2026-07-20", Physical: "2026-09-10"}
	if refreshed.ReleaseDates != wantGB || refreshed.Metadata.Title != "Manual TMDB Release" {
		t.Fatalf("Refresh without OMDb = %+v, want dates %+v and preserved title", refreshed, wantGB)
	}

	cfg.ReleaseRegion = "DE"
	env.saveConfig(t, cfg)
	tmdbStatus.Store(http.StatusBadGateway)
	if _, err := env.service.Refresh(ctx, added.ID); err == nil {
		t.Fatal("Refresh without OMDb during 502 outage succeeded; want error")
	}
	stored, err := env.service.Store.Get(ctx, added.ID)
	if err != nil || stored.ReleaseDates != wantGB {
		t.Fatalf("stored releaseDates after failed TMDB-only refresh = %+v, %v; want preserved %+v", stored.ReleaseDates, err, wantGB)
	}
}
