package movies_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

func TestMovieReleaseDatesFetchRegionSwitchAndFailurePreservation(t *testing.T) {
	ctx := context.Background()
	var tmdbStatus atomic.Int32
	tmdbStatus.Store(http.StatusOK)

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/tmdb/3/") {
			if status := int(tmdbStatus.Load()); status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			switch strings.TrimPrefix(r.URL.Path, "/tmdb/3/") {
			case "find/tt1234567":
				fmt.Fprint(w, `{"movie_results":[{"id":603,"title":"Synthetic Release"}]}`)
			case "movie/603/release_dates":
				fmt.Fprint(w, `{"id":603,"results":[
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
				]}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		fmt.Fprint(w, `{"Title":"Synthetic Release","Year":"2026","Released":"05 Jun 2026","Type":"movie","imdbID":"tt1234567","Response":"True"}`)
	}))
	t.Cleanup(provider.Close)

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

	// Clearing the TMDB cache and failing TMDB on refresh must keep previously stored release dates.
	if _, err := env.pool.Exec(ctx, `DELETE FROM tmdb_cache`); err != nil {
		t.Fatalf("clear tmdb_cache: %v", err)
	}
	tmdbStatus.Store(http.StatusBadGateway)
	kept, err := env.service.Refresh(ctx, added.ID)
	if err != nil {
		t.Fatalf("Refresh during TMDB outage: %v", err)
	}
	if kept.ReleaseDates != wantGB {
		t.Fatalf("releaseDates after TMDB outage = %+v, want preserved %+v", kept.ReleaseDates, wantGB)
	}
	tmdbStatus.Store(http.StatusNotFound)
	kept, err = env.service.Refresh(ctx, added.ID)
	if err != nil {
		t.Fatalf("Refresh during TMDB 404: %v", err)
	}
	if kept.ReleaseDates != wantGB {
		t.Fatalf("releaseDates after TMDB 404 = %+v, want preserved %+v", kept.ReleaseDates, wantGB)
	}

	// Invalid region codes are rejected; empty defaults back to US.
	bad := env.config(t)
	bad.ReleaseRegion = "USA"
	if _, err := env.service.SetConfig(ctx, bad); !errors.Is(err, movies.ErrInvalid) {
		t.Fatalf("SetConfig USA error = %v, want ErrInvalid", err)
	}
	bad.ReleaseRegion = "1A"
	if _, err := env.service.SetConfig(ctx, bad); !errors.Is(err, movies.ErrInvalid) {
		t.Fatalf("SetConfig 1A error = %v, want ErrInvalid", err)
	}
	bad.ReleaseRegion = ""
	reset, err := env.service.SetConfig(ctx, bad)
	if err != nil || reset.ReleaseRegion != "US" {
		t.Fatalf("SetConfig empty releaseRegion = %q, %v; want US", reset.ReleaseRegion, err)
	}
}
