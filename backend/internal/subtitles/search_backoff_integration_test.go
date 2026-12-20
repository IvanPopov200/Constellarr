package subtitles

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// emptyProvider answers every search with no subtitles and counts the searches.
func emptyProvider(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func setProviders(t *testing.T, service *Service, providers ...Provider) {
	t.Helper()
	ctx := context.Background()
	cfg, err := service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers, cfg.RetryMinutes, cfg.ProviderTimeoutSeconds = providers, 60, 10
	if _, err := service.SetConfig(ctx, cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
}

func openSubtitlesAt(id, endpoint string) Provider {
	return Provider{ID: id, Name: id, Type: providerTypeOpenSubtitles, Enabled: true, Settings: map[string]string{"endpoint": endpoint, "apiKey": "test-key"}}
}

func TestAutoSearchBacksOffAfterEachMiss(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	var hits atomic.Int32
	setProviders(t, fixture.service, openSubtitlesAt("first", emptyProvider(t, &hits).URL))
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	fixture.service.store.now = func() time.Time { return now }
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	row := func() Wanted {
		rows, err := fixture.service.store.Wanted(ctx)
		if err != nil || len(rows[videoKey(KindMovie, "movie-1")]) != 1 {
			t.Fatalf("wanted = %+v, %v", rows, err)
		}
		return rows[videoKey(KindMovie, "movie-1")][0]
	}

	fixture.service.schedule(ctx)
	for i, wait := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
		searched := now
		if got := row(); got.Attempts != i+1 || !got.NextAttemptAt.Equal(searched.Add(wait)) || hits.Load() != int32(i+1) {
			t.Fatalf("after search %d: row = %+v, searches = %d", i+1, got, hits.Load())
		}
		now = searched.Add(wait - time.Minute)
		fixture.service.schedule(ctx)
		if hits.Load() != int32(i+1) {
			t.Fatalf("searched %d again before its %s backoff elapsed", i+1, wait)
		}
		now = searched.Add(wait)
		fixture.service.schedule(ctx)
	}

	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en"}, {Code: "fr"}}}); err != nil {
		t.Fatal(err)
	}
	if got := row(); got.Attempts != 0 || got.NextAttemptAt != nil {
		t.Fatalf("editing the active profile should reset the existing language: %+v", got)
	}
	cfg, _ := fixture.service.store.Config(ctx)
	fixture.service.autoSearchItem(ctx, cfg, row())
	setProviders(t, fixture.service, cfg.Providers[0], Provider{ID: "disabled", Type: providerTypeSubsunacs, Name: "Subsunacs"})
	if got := row(); got.Attempts != 1 || got.NextAttemptAt == nil {
		t.Fatalf("adding a disabled provider reset automatic search backoff: %+v", got)
	}
	setProviders(t, fixture.service, cfg.Providers[0], Provider{
		ID: "manual", Type: providerTypeNapisy24, Name: "Napisy24", Enabled: true,
		Settings: map[string]string{"username": "reader", "password": "test-pass"},
	})
	if got := row(); got.Attempts != 1 || got.NextAttemptAt == nil {
		t.Fatalf("adding a manual-only provider reset automatic search backoff: %+v", got)
	}
	// A newly added automatic provider makes the unfound language due again at once.
	setProviders(t, fixture.service, openSubtitlesAt("first", emptyProvider(t, &hits).URL), openSubtitlesAt("second", emptyProvider(t, &hits).URL))
	if got := row(); got.Attempts != 0 || got.NextAttemptAt != nil {
		t.Fatalf("a new provider should reset the backoff: %+v", got)
	}
}

func TestRaisingCutoffMakesPreviouslyMissingLanguageDue(t *testing.T) {
	ctx := context.Background()
	s := newServiceFixture(t, nil).service
	profile := Profile{ID: "default", Languages: []LanguagePreference{{Code: "en"}, {Code: "fr"}}, Cutoff: 1}
	if _, err := s.SaveProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	fr := Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "fr"}
	if err := s.store.MarkWantedAttempt(ctx, fr, "wanted", "no result", time.Now().Add(7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Upload(ctx, KindMovie, "movie-1", UploadRequest{FileName: "film.en.srt", Data: []byte(sampleSRT), Language: "en"}); err != nil {
		t.Fatal(err)
	}
	profile.Cutoff = 2
	if _, err := s.SaveProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if due, err := s.store.DueWanted(ctx, 10); err != nil || len(due) != 1 || due[0].Language != "fr" || due[0].Attempts != 0 || due[0].LastAttemptAt != nil || due[0].NextAttemptAt != nil {
		t.Fatalf("expected French to be due without its old backoff: %+v, %v", due, err)
	}
}

func TestQuotaPausesProviderAcrossRestart(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	start := time.Date(2026, 5, 1, 21, 0, 0, 0, time.UTC)
	now := start
	clock := func() time.Time { return now }
	var limited, other atomic.Int32
	quota := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limited.Add(1)
		w.WriteHeader(http.StatusNotAcceptable)
		w.Write([]byte(`{"message":"You have downloaded your allowed 20 subtitles","reset_time_utc":"2026-05-02T02:00:00.000Z"}`))
	}))
	t.Cleanup(quota.Close)
	setProviders(t, fixture.service, openSubtitlesAt("limited", quota.URL), openSubtitlesAt("other", emptyProvider(t, &other).URL))
	fixture.service.store.now = clock
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	fixture.service.schedule(ctx)
	if limited.Load() != 1 || other.Load() != 1 {
		t.Fatalf("first search: limited %d, other %d", limited.Load(), other.Load())
	}
	reset := time.Date(2026, 5, 2, 2, 0, 0, 0, time.UTC)
	statuses, err := fixture.service.Providers(ctx)
	if err != nil || statuses[0].PausedUntil == nil || !statuses[0].PausedUntil.Equal(reset) || statuses[0].PauseReason != "daily limit reached" || statuses[1].PausedUntil != nil {
		t.Fatalf("statuses = %+v, %v", statuses, err)
	}

	// The other provider keeps searching on the usual backoff while the limited one gets nothing.
	now = start.Add(time.Hour)
	fixture.service.schedule(ctx)
	if limited.Load() != 1 || other.Load() != 2 {
		t.Fatalf("while paused: limited %d, other %d", limited.Load(), other.Load())
	}

	// A restarted service reads the pause back.
	fixture.service.Close()
	restarted, err := New(ctx, fixture.pool, Options{Catalog: fixture.catalog})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	restarted.store.now = clock
	now = start.Add(4*time.Hour + time.Minute)
	restarted.schedule(ctx)
	if limited.Load() != 1 || other.Load() != 2 {
		t.Fatalf("after restart, before reset: limited %d, other %d", limited.Load(), other.Load())
	}
	if _, err := restarted.store.pool.Exec(ctx, `UPDATE subtitle_wanted SET next_attempt_at = NULL`); err != nil {
		t.Fatal(err)
	}
	restarted.schedule(ctx)
	if limited.Load() != 1 || other.Load() != 3 {
		t.Fatalf("after restart, due item: limited %d, other %d", limited.Load(), other.Load())
	}
	now = reset
	if _, err := restarted.store.pool.Exec(ctx, `UPDATE subtitle_wanted SET next_attempt_at = NULL`); err != nil {
		t.Fatal(err)
	}
	restarted.schedule(ctx)
	if limited.Load() != 2 {
		t.Fatalf("the provider should be asked again at its reset time: %d", limited.Load())
	}
}

func TestOnlyProviderPausedDefersWithoutAttempts(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	now := time.Date(2026, 5, 1, 21, 0, 0, 0, time.UTC)
	fixture.service.store.now = func() time.Time { return now }
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	setProviders(t, fixture.service, openSubtitlesAt("only", server.URL))
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	fixture.service.schedule(ctx)
	rows, err := fixture.service.store.Wanted(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if row := rows[videoKey(KindMovie, "movie-1")][0]; row.Attempts != 0 || !row.NextAttemptAt.Equal(now.Add(30*time.Second)) {
		t.Fatalf("a rate-limited search should wait for the provider without counting: %+v", row)
	}
	fixture.service.schedule(ctx)
	if hits.Load() != 1 {
		t.Fatalf("searches while paused = %d", hits.Load())
	}
}

func TestQuotaRetryAfterPreservesExistingDownload(t *testing.T) {
	f := newBlocklistFixture(t)
	ctx := context.Background()
	f.autoSearch(t)
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f.service.store.now = func() time.Time { return now }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "1800")
		w.WriteHeader(http.StatusNotAcceptable)
	}))
	defer server.Close()
	setProviders(t, f.service, openSubtitlesAt("opensubtitles", server.URL))
	if _, err := f.service.Search(ctx, KindMovie, f.video.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.service.providerPauses(ctx)["opensubtitles"].Until; !got.Equal(now.Add(30 * time.Minute)) {
		t.Errorf("quota retry time = %v", got)
	}
	if _, err := f.service.TryAnother(ctx, KindMovie, f.video.ID, f.row(t).Path); err == nil || f.installed(t) != "File 42" {
		t.Fatalf("Try another must keep the file while all providers are paused: %v", err)
	}
}

func TestDueWantedTakesNewestImportFirst(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	videos := []Video{}
	for i, id := range []string{"old", "newest", "unknown", "middle"} {
		video := fixture.video
		video.ID, video.Path = id, "Movies/Film (2020)/"+id+".mkv"
		if err := os.WriteFile(filepath.Join(fixture.root, filepath.FromSlash(video.Path)), []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
		if id != "unknown" {
			video.importedAt = base.Add(time.Duration([]int{1, 9, 0, 5}[i]) * time.Hour)
		}
		videos = append(videos, video)
	}
	fixture.catalog.videos = videos
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	// Later scans and attempts must not reorder the queue.
	if err := fixture.service.store.MarkWantedAttempt(ctx, Wanted{Kind: KindMovie, VideoID: "old", Language: "en"}, "wanted", "", base); err != nil {
		t.Fatal(err)
	}
	due, err := fixture.service.store.DueWanted(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	order := []string{}
	for _, item := range due {
		order = append(order, item.VideoID)
	}
	if want := []string{"newest", "middle", "old", "unknown"}; !slices.Equal(order, want) {
		t.Fatalf("due order = %v, want %v", order, want)
	}
	videos[0].importedAt = base.Add(24 * time.Hour)
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if due, err := fixture.service.store.DueWanted(ctx, 1); err != nil || len(due) != 1 || due[0].VideoID != "old" || due[0].Attempts != 0 {
		t.Fatalf("replacement discovered on scan should be first with fresh attempts: %+v, %v", due, err)
	}
}
