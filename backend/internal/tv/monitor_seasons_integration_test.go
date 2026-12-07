package tv_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

// Approving seasons reads the provider outside the series lock and within a budget: a season that fails or hangs is
// left to later refreshes while the others load, and series edits go ahead meanwhile.
func TestMonitorSeasonsLoadsEachSeasonWithinABudget(t *testing.T) {
	ctx := context.Background()
	tv.SetApprovalLoadBudget(t, time.Second)
	seasons := map[int][]tvOMDbEpisode{}
	for season := 1; season <= 4; season++ {
		seasons[season] = []tvOMDbEpisode{{number: 1, title: "Part one", airDate: "2020-01-01", imdb: "tt540000" + string(rune('0'+season))}}
	}
	omdb := tvOMDbServer(t, map[string]tvOMDbSeries{"tt5400000": {id: "tt5400000", title: "Split Show", year: 2020, total: 4, seasons: seasons}})
	target, err := url.Parse(omdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var env *tvTestEnv
	var seriesID string
	edited := make(chan error, 1)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("Season") {
		case "2":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case "4":
			// The series stays editable while the provider holds this call open.
			editCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			_, err := env.service.Update(editCtx, seriesID, tv.Series{Monitored: true, Tags: []string{"edited"}})
			cancel()
			edited <- err
			<-r.Context().Done()
		default:
			proxy.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(front.Close)
	env = tvNewTestEnv(t, "", front.URL)
	series, err := env.service.Add(ctx, tv.AddInput{IMDbID: "tt5400000", Monitored: true, MonitorMode: "none"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	seriesID = series.ID
	started := time.Now()
	if _, err := env.service.MonitorSeasons(ctx, series.ID, []int{2, 3, 4}); err != nil {
		t.Fatalf("MonitorSeasons: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("MonitorSeasons took %v; want it bounded by the budget", elapsed)
	}
	select {
	case err := <-edited:
		if err != nil {
			t.Fatalf("series edit during the provider call: %v", err)
		}
	default:
		t.Fatal("the provider was never asked for season 4")
	}
	_, loaded, err := env.service.GetSeasons(ctx, series.ID, []int{2, 3, 4})
	if err != nil || !slices.Equal(loaded, []int{3}) {
		t.Fatalf("loaded seasons = %v, %v; want only season 3", loaded, err)
	}
	got, err := env.service.Get(ctx, series.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !slices.Equal(got.MonitoredSeasons, []int{2, 3, 4}) || !slices.Equal(got.Tags, []string{"edited"}) {
		t.Fatalf("series = seasons %v, tags %v; want seasons 2-4 approved and the edit kept", got.MonitoredSeasons, got.Tags)
	}
}
