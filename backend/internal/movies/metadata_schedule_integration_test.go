package movies_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

func TestScheduledMetadataRefreshSparesTheOMDbQuota(t *testing.T) {
	ctx := context.Background()
	recent := time.Now().UTC().AddDate(0, 0, -10).Format(time.DateOnly)
	released := map[string]string{"tt0111161": "1994-10-14", "tt7000010": recent}
	var mu sync.Mutex
	lookups := map[string]int{}
	omdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("i")
		mu.Lock()
		lookups[id]++
		mu.Unlock()
		fmt.Fprintf(w, `{"Title":"Film %s","Year":"2000","Released":%q,"Type":"movie","imdbID":%q,"Response":"True"}`, id, released[id], id)
	}))
	t.Cleanup(omdb.Close)
	env := newTestEnv(t, "")
	cfg := env.config(t)
	cfg.MetadataURL, cfg.MetadataAPIKey = omdb.URL, "omdb-secret"
	env.saveConfig(t, cfg)
	for id := range released {
		if _, err := env.service.Add(ctx, movies.AddInput{IMDbID: id, RootID: env.rootID}); err != nil {
			t.Fatalf("Add %s: %v", id, err)
		}
	}
	count := func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return lookups[id]
	}
	age := func(days int) {
		t.Helper()
		if _, err := env.pool.Exec(ctx, `UPDATE movie_automation SET last_run = now() - make_interval(days => $1) WHERE name LIKE 'metadata:%'`, days); err != nil {
			t.Fatal(err)
		}
		if _, err := env.service.Sync(ctx, false); err != nil {
			t.Fatalf("Sync: %v", err)
		}
	}

	// The lookup made while adding counts as the first refresh.
	age(0)
	if count("tt0111161") != 1 || count("tt7000010") != 1 {
		t.Fatalf("lookups after add = %v, want one each", lookups)
	}
	// Recent releases refresh daily; settled ones wait about a week.
	age(2)
	if count("tt0111161") != 1 || count("tt7000010") != 2 {
		t.Fatalf("lookups after two days = %v, want only the recent movie refreshed", lookups)
	}
	age(10)
	if count("tt0111161") != 2 {
		t.Fatalf("lookups after ten days = %v, want the settled movie refreshed", lookups)
	}
}
