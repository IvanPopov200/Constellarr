package api_test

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

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

func TestTVAPICatalogMonitoringAndCalendar(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	nextAirDate := time.Now().UTC().AddDate(0, 0, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("apikey") != "fixture-key" {
			t.Error("provider key was not forwarded")
			w.WriteHeader(403)
			return
		}
		if r.URL.Query().Get("Season") != "" {
			fmt.Fprintf(w, `{"Title":"Fixture Series","Season":"1","seriesID":"tt1234567","Episodes":[{"Title":"Pilot","Episode":"1","Released":"2020-01-02","imdbID":"tt1234568","imdbRating":"8.2"},{"Title":"Return","Episode":"2","Released":"%s","imdbID":"tt1234569","imdbRating":"N/A"}],"Response":"True"}`, nextAirDate.Format("2006-01-02"))
			return
		}
		fmt.Fprint(w, `{"Title":"Fixture Series","Year":"2020–2030","imdbID":"tt1234567","Type":"series","totalSeasons":"1","Poster":"https://example.com/poster.jpg","Response":"True"}`)
	}))
	defer provider.Close()
	connections, err := movieService.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	connections.MetadataURL, connections.MetadataAPIKey = provider.URL, "fixture-key"
	if _, err := movieService.Store.SaveConfig(ctx, connections); err != nil {
		t.Fatal(err)
	}
	service, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	handler := api.New(pool, api.Services{Downloads: manager, Movies: movieService, TV: service})
	status, raw := request(t, handler, http.MethodPost, "/api/v1/tv", `{"imdbId":"tt1234567","monitored":true,"monitorMode":"all"}`, nil)
	if status != http.StatusCreated {
		t.Fatalf("add series: %d %s", status, raw)
	}
	var series tv.Series
	if err := json.Unmarshal(raw, &series); err != nil {
		t.Fatal(err)
	}
	if series.ID == "" || series.Metadata.Type != "series" || !strings.HasPrefix(series.Metadata.Poster, "/api/v1/movie-poster?") || strings.Contains(string(raw), "fixture-key") {
		t.Fatalf("series response did not preserve identity and private poster contract: %s", raw)
	}
	path := "/api/v1/tv/" + series.ID
	status, raw = request(t, handler, http.MethodPost, path+"/refresh", `{}`, nil)
	if status != http.StatusOK {
		t.Fatalf("refresh series: %d %s", status, raw)
	}
	status, raw = request(t, handler, http.MethodGet, path, "", nil)
	if status != http.StatusOK {
		t.Fatalf("read series: %d %s", status, raw)
	}
	if err := json.Unmarshal(raw, &series); err != nil {
		t.Fatal(err)
	}
	if len(series.Episodes) != 2 || series.Episodes[0].Season != 1 {
		t.Fatalf("episode catalog: %s", raw)
	}
	status, raw = request(t, handler, http.MethodDelete, "/api/v1/movie-profiles/"+series.ProfileID, "", nil)
	if status != http.StatusConflict {
		t.Fatalf("TV profile deletion must conflict: %d %s", status, raw)
	}
	status, raw = request(t, handler, http.MethodGet, "/api/v1/tv/calendar", "", nil)
	var calendar []tv.CalendarEntry
	if status != http.StatusOK || json.Unmarshal(raw, &calendar) != nil || len(calendar) != 1 {
		t.Fatalf("calendar entries: %d %s", status, raw)
	}
	for _, entry := range calendar {
		if entry.SeriesIMDbID != "tt1234567" || !strings.HasPrefix(entry.Poster, "/api/v1/movie-poster?") {
			t.Fatalf("calendar must use the private series poster proxy: %s", raw)
		}
	}
	status, raw = request(t, handler, http.MethodGet, "/api/v1/tv/calendar.ics", "", nil)
	if status != http.StatusOK || !strings.Contains(string(raw), "DTSTART;VALUE=DATE:"+nextAirDate.Format("20060102")) {
		t.Fatalf("air dates should remain dates in calendar: %d %s", status, raw)
	}
	status, raw = request(t, handler, http.MethodPost, path+"/monitor", `{"season":1,"monitored":false}`, nil)
	if status != http.StatusOK {
		t.Fatalf("monitor season: %d %s", status, raw)
	}
	var updated tv.Series
	if err := json.Unmarshal(raw, &updated); err != nil {
		t.Fatal(err)
	}
	for _, episode := range updated.Episodes {
		if episode.Monitored {
			t.Errorf("episode %s still monitored", episode.ID)
		}
	}
	status, raw = request(t, handler, http.MethodDelete, path, "", nil)
	if status != http.StatusOK {
		t.Fatalf("remove series: %d %s", status, raw)
	}
	status, _ = request(t, handler, http.MethodGet, path, "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("deleted series returned %d", status)
	}
}

func TestTVAPIRejectsMalformedAndCrossSiteWrites(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	service, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	handler := api.New(pool, api.Services{Downloads: manager, Movies: movieService, TV: service})
	for _, body := range []string{`{"privateKey":"x"}`, `{} {}`, strings.Repeat(" ", 256<<10) + `{}`} {
		status, raw := request(t, handler, http.MethodPost, "/api/v1/tv", body, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("malformed TV body: %d %s", status, raw)
		}
	}
	status, raw := request(t, handler, http.MethodPost, "/api/v1/tv", `{}`, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if status != http.StatusForbidden {
		t.Fatalf("cross-site TV write: %d %s", status, raw)
	}
}

func TestTVAPIWantedMissingCounts(t *testing.T) {
	ctx := context.Background()
	pool, manager, movieService, _ := movieEnvironment(t, downloads.Config{})
	service, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	handler := api.New(pool, api.Services{Downloads: manager, Movies: movieService, TV: service})

	profile, err := movieService.Store.SaveProfile(ctx, quality.Profile{
		ID:        "upgrade-hd",
		Name:      "Upgrade HD",
		Qualities: []string{"Bluray-1080p", "WEB-1080p"},
		Cutoff:    "Bluray-1080p",
		Upgrade:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	root := cfg.RootFolders[0]
	writeEpisodeFile := func(rel, qualityName string) movies.File {
		t.Helper()
		full := filepath.Join(root.Path, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("video-data"), 0o644); err != nil {
			t.Fatal(err)
		}
		return movies.File{RootID: root.ID, Path: rel, Size: 10, Quality: qualityName}
	}

	past := time.Now().UTC().AddDate(0, 0, -10).Format("2006-01-02")
	future := time.Now().UTC().AddDate(0, 0, 10).Format("2006-01-02")

	unmonitored, err := service.Store.Create(ctx, tv.Series{
		Monitored:   false,
		MonitorMode: "all",
		ProfileID:   profile.ID,
		RootID:      root.ID,
		Metadata:    metadata.Title{IMDbID: "tt7100001", Title: "Unmonitored Show", Year: 2020, Type: "series"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, ep := range []tv.Episode{
		{SeriesID: unmonitored.ID, Season: 1, Number: 1, Title: "Aired Monitored", AirDate: past, Monitored: true},
		{SeriesID: unmonitored.ID, Season: 1, Number: 2, Title: "Aired Unmonitored", AirDate: past, Monitored: false},
		{SeriesID: unmonitored.ID, Season: 1, Number: 3, Title: "Unaired", AirDate: future, Monitored: true},
		{SeriesID: unmonitored.ID, Season: 0, Number: 1, Title: "Aired Special", AirDate: past, Monitored: true},
	} {
		if _, err := service.Store.UpsertEpisode(ctx, ep); err != nil {
			t.Fatal(err)
		}
	}

	monitored, err := service.Store.Create(ctx, tv.Series{
		Monitored:   true,
		MonitorMode: "all",
		ProfileID:   profile.ID,
		RootID:      root.ID,
		Metadata:    metadata.Title{IMDbID: "tt7100002", Title: "Monitored Show", Year: 2021, Type: "series"},
	})
	if err != nil {
		t.Fatal(err)
	}
	upgradeFile := writeEpisodeFile("Monitored/S01E02.mkv", "WEB-1080p")
	cutoffFile := writeEpisodeFile("Monitored/S01E03.mkv", "Bluray-1080p")
	var downloadingEp tv.Episode
	for _, ep := range []tv.Episode{
		{SeriesID: monitored.ID, Season: 1, Number: 1, Title: "Missing Monitored", AirDate: past, Monitored: true},
		{SeriesID: monitored.ID, Season: 1, Number: 2, Title: "Upgrade Candidate", AirDate: past, Monitored: true, Files: []movies.File{upgradeFile}},
		{SeriesID: monitored.ID, Season: 1, Number: 3, Title: "Cutoff Met", AirDate: past, Monitored: true, Files: []movies.File{cutoffFile}},
		{SeriesID: monitored.ID, Season: 1, Number: 4, Title: "Missing Unmonitored", AirDate: past, Monitored: false},
		{SeriesID: monitored.ID, Season: 1, Number: 5, Title: "Unaired Monitored", AirDate: future, Monitored: true},
		{SeriesID: monitored.ID, Season: 1, Number: 6, Title: "Downloading Monitored", AirDate: past, Monitored: true},
		{SeriesID: monitored.ID, Season: 0, Number: 1, Title: "Missing Monitored Special", AirDate: past, Monitored: true},
		{SeriesID: monitored.ID, Season: 0, Number: 2, Title: "Missing Unmonitored Special", AirDate: past, Monitored: false},
	} {
		saved, err := service.Store.UpsertEpisode(ctx, ep)
		if err != nil {
			t.Fatal(err)
		}
		if ep.Season == 1 && ep.Number == 6 {
			downloadingEp = saved
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO downloads (id, release_id, title, nzb) VALUES ('job-s01e06', 'rel-s01e06', 'Monitored.Show.S01E06', x'')`); err != nil {
		t.Fatal(err)
	}
	if err := service.Store.SaveAcquisition(ctx, tv.Acquisition{
		SeriesID:   monitored.ID,
		EpisodeIDs: []string{downloadingEp.ID},
		JobID:      "job-s01e06",
		ReleaseID:  "rel-s01e06",
		Status:     "downloading",
	}); err != nil {
		t.Fatal(err)
	}

	assertCounts := func(label string, got tv.Series, wantWanted, wantWantedMissing, wantMissing, wantUpgrades int) {
		t.Helper()
		if got.Wanted != wantWanted || got.WantedMissing != wantWantedMissing || got.Missing != wantMissing || got.Wanted-got.WantedMissing != wantUpgrades {
			t.Fatalf("%s: wanted=%d wantedMissing=%d missing=%d upgrades=%d; want wanted=%d wantedMissing=%d missing=%d upgrades=%d",
				label, got.Wanted, got.WantedMissing, got.Missing, got.Wanted-got.WantedMissing,
				wantWanted, wantWantedMissing, wantMissing, wantUpgrades)
		}
	}

	status, raw := request(t, handler, http.MethodGet, "/api/v1/tv", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/v1/tv: %d %s", status, raw)
	}
	var list []tv.Series
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	byID := map[string]tv.Series{}
	for _, item := range list {
		byID[item.ID] = item
	}
	assertCounts("list unmonitored", byID[unmonitored.ID], 0, 0, 2, 0)
	assertCounts("list monitored", byID[monitored.ID], 3, 2, 3, 1)

	status, raw = request(t, handler, http.MethodGet, "/api/v1/tv/"+unmonitored.ID, "", nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"wantedMissing":0`) {
		t.Fatalf("GET unmonitored detail: %d %s", status, raw)
	}
	var detail tv.Series
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatal(err)
	}
	assertCounts("detail unmonitored", detail, 0, 0, 2, 0)

	status, raw = request(t, handler, http.MethodGet, "/api/v1/tv/"+monitored.ID, "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET monitored detail: %d %s", status, raw)
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatal(err)
	}
	assertCounts("detail monitored", detail, 3, 2, 3, 1)
}
