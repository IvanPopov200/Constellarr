package subtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

// fakeCatalog serves videos from memory so service tests do not need movie or TV rows.
type fakeCatalog struct {
	videos []Video
}

func (f *fakeCatalog) Videos(ctx context.Context) ([]Video, error) { return f.videos, nil }

func (f *fakeCatalog) Titles(ctx context.Context) (map[string]map[string]bool, error) {
	titles := map[string]map[string]bool{KindMovie: {}, KindEpisode: {}}
	for _, video := range f.videos {
		titles[video.Kind][video.ID] = true
	}
	return titles, nil
}

func (f *fakeCatalog) Video(ctx context.Context, kind, id string) (Video, error) {
	for _, video := range f.videos {
		if video.Kind == kind && video.ID == id {
			return video, nil
		}
	}
	return Video{}, ErrNotFound
}

func testPool(t *testing.T) *db.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := db.Open(ctx, filepath.Join(t.TempDir(), "constellarr.db"))
	if err != nil {
		t.Fatalf("cannot open the test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// migrateTestSchema applies the shared migrations through the downloads manager.
func migrateTestSchema(t *testing.T, pool *db.Pool) {
	t.Helper()
	if _, err := downloads.New(context.Background(), pool, downloads.Config{Directory: t.TempDir()}); err != nil {
		t.Fatalf("downloads.New (migrations): %v", err)
	}
}

type serviceFixture struct {
	service   *Service
	pool      *db.Pool
	catalog   *fakeCatalog
	root      string
	video     Video
	provider  *httptest.Server
	searchHit bool
}

func videoFixture(t *testing.T, root string) Video {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "Movies", "Film (2020)"), 0o755); err != nil {
		t.Fatal(err)
	}
	videoPath := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].mkv"
	if err := os.WriteFile(filepath.Join(root, videoPath), []byte("not a real video"), 0o644); err != nil {
		t.Fatal(err)
	}
	return Video{
		Kind: KindMovie, ID: "movie-1", Title: "Film", Year: 2020, IMDbID: "tt0133093",
		RootID: "movies", Path: videoPath, Size: 17, rootPath: root,
	}
}

// missingVariants counts the variants of one video that are still wanted.
func missingVariants(t *testing.T, service *Service, kind, id string) int {
	t.Helper()
	detail, err := service.Detail(context.Background(), kind, id, 1)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	count := 0
	for _, row := range detail.Wanted {
		if row.Status == "wanted" {
			count++
		}
	}
	return count
}

func newServiceFixture(t *testing.T, handler http.HandlerFunc) *serviceFixture {
	t.Helper()
	pool := testPool(t)
	migrateTestSchema(t, pool)
	root := t.TempDir()
	video := videoFixture(t, root)
	catalog := &fakeCatalog{videos: []Video{video}}
	service, err := New(context.Background(), pool, Options{Catalog: catalog})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	t.Cleanup(service.Close)
	fixture := &serviceFixture{service: service, pool: pool, catalog: catalog, root: root, video: video}
	if handler != nil {
		fixture.provider = httptest.NewServer(handler)
		t.Cleanup(fixture.provider.Close)
	}
	return fixture
}

// allowTranslation turns on the subtitle translation switch and installs the shared translator.
func (f *serviceFixture) allowTranslation(t *testing.T, translator Translator) {
	t.Helper()
	cfg, err := f.service.Config(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg.AI.Enabled = true
	if _, err := f.service.SetConfig(context.Background(), cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	f.service.SetTranslator(translator)
}

// configureProviders points the service at a local OpenSubtitles-shaped test server.
func (f *serviceFixture) configureProviders(t *testing.T, endpoint string) {
	t.Helper()
	ctx := context.Background()
	cfg, err := f.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = []Provider{{
		ID: "opensubtitles", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles,
		Settings: map[string]string{"endpoint": endpoint, "apiKey": "test-key"}, Enabled: true,
	}}
	cfg.ScanMinutes = 5
	cfg.RetryMinutes = 5
	cfg.ProviderTimeoutSeconds = 10
	if _, err := f.service.SetConfig(ctx, cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
}

func openSubtitlesFixture(t *testing.T, payload string, hits *int) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subtitles":
			*hits++
			if r.Header.Get("Api-Key") != "test-key" {
				t.Errorf("search Api-Key = %q", r.Header.Get("Api-Key"))
			}
			w.Write([]byte(`{"data":[{"attributes":{"subtitle_id":"7","language":"en","download_count":900,"hearing_impaired":false,"foreign_parts_only":false,"format":null,"fps":23.976,"ratings":8.4,"release":"Film.2020.1080p.WEBDL","files":[{"file_id":42,"file_name":"film.2020.en"}]}}]}`))
		case "/download":
			w.Write([]byte(`{"link":"http://` + r.Host + `/files/42.srt","file_name":"film.2020.en.srt","requests":1,"remaining":17,"reset_time_utc":"2026-10-06 00:00:00"}`))
		case "/files/42.srt":
			w.Write([]byte(payload))
		default:
			t.Errorf("unexpected provider path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestServiceScanWantedAndAutoDownload(t *testing.T) {
	hits := 0
	fixture := newServiceFixture(t, nil)
	payload := "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
	fixture.provider = httptest.NewServer(openSubtitlesFixture(t, payload, &hits))
	defer fixture.provider.Close()
	fixture.configureProviders(t, fixture.provider.URL)
	ctx := context.Background()

	summary, err := fixture.service.Scan(ctx)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if summary.Videos != 1 || summary.Sidecars != 0 || summary.Wanted != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	if missing := missingVariants(t, fixture.service, KindMovie, "movie-1"); missing != 1 {
		t.Fatalf("missing variants = %d", missing)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wanted, err := fixture.service.store.DueWanted(ctx, 10)
	if err != nil || len(wanted) != 1 {
		t.Fatalf("due wanted = %+v, %v", wanted, err)
	}
	fixture.service.autoSearchItem(ctx, cfg, wanted[0])
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	job, err := fixture.service.Job(ctx, jobs[0].ID)
	if err != nil || job.Status != "done" {
		t.Fatalf("job = %+v, %v", job, err)
	}
	if hits != 1 {
		t.Fatalf("provider hits = %d", hits)
	}
	sidecar := filepath.Join(fixture.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].en.srt")
	if data, err := os.ReadFile(sidecar); err != nil || string(data) != payload {
		t.Fatalf("installed sidecar = %q, %v", data, err)
	}
	// A rescan confirms the satisfied state and clears the wanted queue.
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if missing := missingVariants(t, fixture.service, KindMovie, "movie-1"); missing != 0 {
		t.Fatalf("missing variants after download = %d", missing)
	}
	due, err := fixture.service.store.DueWanted(ctx, 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("due wanted after download = %+v, %v", due, err)
	}
	// A sibling sidecar appearing rewrites the video, yet the downloaded row keeps its provider and date.
	downloaded := func() (source string, at time.Time) {
		var score int
		var matchedBy string
		if err := fixture.pool.QueryRow(ctx, `SELECT source, updated_at, score, matched_by FROM subtitle_sidecars WHERE rel_path LIKE '%.en.srt'`).Scan(&source, &at, &score, &matchedBy); err != nil {
			t.Fatal(err)
		}
		// Source and resolution agree with the video's file name, enough for an IMDb match to download unattended.
		if score < defaultCutoffScore || matchedBy != matchRelease {
			t.Fatalf("downloaded sidecar match = %d by %q", score, matchedBy)
		}
		return source, at
	}
	source, at := downloaded()
	if source != "provider:opensubtitles" {
		t.Fatalf("downloaded sidecar source = %q", source)
	}
	if err := os.WriteFile(filepath.Join(fixture.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].fr.srt"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if summary, err := fixture.service.Scan(ctx); err != nil || summary.Sidecars != 2 {
			t.Fatalf("rescan = %+v, %v", summary, err)
		}
		if nextSource, nextAt := downloaded(); nextSource != source || !nextAt.Equal(at) {
			t.Fatalf("downloaded sidecar became %q at %s, was %q at %s", nextSource, nextAt, source, at)
		}
	}
	history, err := fixture.service.History(ctx, KindMovie, "movie-1", 20)
	if err != nil || len(history) == 0 || history[0].Action != "downloaded" {
		t.Fatalf("history = %+v, %v", history, err)
	}
	fixture.service.VideosMoved(ctx, KindMovie, []movies.FileMove{{ID: "movie-1", From: fixture.video.Path, To: "Movies/Film (2020)/Film (2020).mkv"}})
	if nextSource, _ := downloaded(); nextSource != source {
		t.Fatalf("renamed sidecar source = %q", nextSource)
	}
}

// Unattended search trusts the file's hash over popularity and declines a subtitle for a different cut.
func TestServiceAutoSearchPrefersHashAndDeclinesOtherCut(t *testing.T) {
	var hashes []string
	hashMatch := true
	fixture := newServiceFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subtitles":
			hashes = append(hashes, r.URL.Query().Get("moviehash"))
			w.Write([]byte(`{"data":[
				{"attributes":{"language":"en","format":"srt","download_count":90000,"ratings":10,"release":"Film.2020.Extended.1080p.WEBDL-GRP","files":[{"file_id":41,"file_name":"film.extended.srt"}]}},
				{"attributes":{"language":"en","format":"srt","download_count":3,"moviehash_match":` + strconv.FormatBool(hashMatch) + `,"files":[{"file_id":42,"file_name":"film.srt"}]}}]}`))
		case "/download":
			w.Write([]byte(`{"link":"http://` + r.Host + `/files/42.srt","file_name":"film.srt","remaining":10}`))
		case "/files/42.srt":
			w.Write([]byte(sampleSRT))
		default:
			t.Errorf("unexpected provider path %s", r.URL.Path)
		}
	})
	fixture.configureProviders(t, fixture.provider.URL)
	ctx := context.Background()
	data := make([]byte, 160<<10)
	data[7] = 1
	if err := os.WriteFile(filepath.Join(fixture.root, fixture.video.Path), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wanted, err := fixture.service.store.DueWanted(ctx, 10)
	if err != nil || len(wanted) != 1 {
		t.Fatalf("due wanted = %+v, %v", wanted, err)
	}

	hashMatch = false
	fixture.service.autoSearchItem(ctx, cfg, wanted[0])
	if jobs, err := fixture.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("a different cut must not download unattended: %+v, %v", jobs, err)
	}
	if rows, _ := fixture.service.store.Wanted(ctx); !strings.Contains(rows[videoKey(KindMovie, "movie-1")][0].Error, "below the cutoff") {
		t.Fatalf("declined search reason = %+v", rows)
	}

	hashMatch = true
	fixture.service.autoSearchItem(ctx, cfg, wanted[0])
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if want := movieHash(bytes.NewReader(data), int64(len(data))); len(hashes) != 2 || hashes[1] != want || want == "" {
		t.Fatalf("searches sent hashes %v, want %s", hashes, want)
	}
	var score int
	var matchedBy string
	if err := fixture.pool.QueryRow(ctx, `SELECT score, matched_by FROM subtitle_sidecars WHERE rel_path LIKE '%.en.srt'`).Scan(&score, &matchedBy); err != nil || score != 100 || matchedBy != matchHash {
		t.Fatalf("hash-matched sidecar = %d by %q, %v", score, matchedBy, err)
	}
}

// Preferring hearing-impaired subtitles downloads the HI result of two equal matches under its own .hi name, and it satisfies the language.
func TestServiceAutoDownloadKeepsHearingImpairedName(t *testing.T) {
	fixture := newServiceFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subtitles":
			w.Write([]byte(`{"data":[
				{"attributes":{"language":"en","moviehash_match":true,"format":"srt","download_count":9000,"hearing_impaired":false,"release":"Film.2020.1080p.WEBDL","files":[{"file_id":41,"file_name":"film.srt"}]}},
				{"attributes":{"language":"en","moviehash_match":true,"format":"srt","download_count":3,"hearing_impaired":true,"release":"Film.2020.1080p.WEBDL","files":[{"file_id":42,"file_name":"film.sdh.srt"}]}}]}`))
		case "/download":
			w.Write([]byte(`{"link":"http://` + r.Host + `/files/42.srt","file_name":"film.sdh.srt","remaining":10}`))
		case "/files/42.srt":
			w.Write([]byte(sampleSRT))
		default:
			t.Errorf("unexpected provider path %s", r.URL.Path)
		}
	})
	if err := os.Truncate(filepath.Join(fixture.root, fixture.video.Path), 160<<10); err != nil {
		t.Fatal(err)
	}
	fixture.configureProviders(t, fixture.provider.URL)
	ctx := context.Background()
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en", HearingImpaired: HearingPrefer}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wanted, err := fixture.service.store.DueWanted(ctx, 10)
	if err != nil || len(wanted) != 1 || wanted[0].HI {
		t.Fatalf("one plain-keyed English row must be due: %+v, %v", wanted, err)
	}
	fixture.service.autoSearchItem(ctx, cfg, wanted[0])
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if _, err := os.Stat(filepath.Join(fixture.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].en.hi.srt")); err != nil {
		t.Fatalf("the hearing-impaired download must keep its .hi name: %v", err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if missing := missingVariants(t, fixture.service, KindMovie, "movie-1"); missing != 0 {
		t.Fatalf("missing variants after the HI download = %d", missing)
	}
}

// A migration adopts live library folders, so no sidecar may be written there until the user finishes it.
func TestServiceAutoSearchWaitsForMigrationHold(t *testing.T) {
	hits := 0
	fixture := newServiceFixture(t, nil)
	fixture.provider = httptest.NewServer(openSubtitlesFixture(t, "1\n00:00:01,000 --> 00:00:02,000\nHello\n", &hits))
	defer fixture.provider.Close()
	fixture.configureProviders(t, fixture.provider.URL)
	ctx := context.Background()
	if _, err := fixture.service.pool.Exec(ctx, `INSERT INTO migration_holds (kind, key) VALUES ('movie', 'tt0000001')`); err != nil {
		t.Fatal(err)
	}
	fixture.service.schedule(ctx)
	if jobs, err := fixture.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 0 || hits != 0 {
		t.Fatalf("a held migration must pause subtitle searches: jobs = %+v, hits = %d, %v", jobs, hits, err)
	}
	if _, err := fixture.service.pool.Exec(ctx, `DELETE FROM migration_holds`); err != nil {
		t.Fatal(err)
	}
	fixture.service.schedule(ctx)
	if jobs, err := fixture.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 1 {
		t.Fatalf("finishing the migration must resume subtitle searches: jobs = %+v, %v", jobs, err)
	}
}

func TestServiceAutoSearchSkipsUnconfiguredProviders(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(fixture.service.configuredProviders(cfg, "", automaticSearch)) != 0 {
		t.Fatal("the seeded provider must not count as configured without an API key")
	}
	fixture.service.schedule(ctx)
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
}

func TestServiceDownloadFailureRecordsQuotaWithoutSidecar(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subtitles":
			w.Write([]byte(`{"data":[{"attributes":{"subtitle_id":"7","language":"en","format":"srt","files":[{"file_id":42,"file_name":"film.srt"}]}}]}`))
		case "/download":
			w.WriteHeader(http.StatusNotAcceptable)
			w.Write([]byte(`{"message":"You have downloaded your allowed 20 subtitles today"}`))
		}
	}))
	defer provider.Close()
	fixture.configureProviders(t, provider.URL)
	ctx := context.Background()
	now := time.Date(2026, 3, 4, 21, 30, 0, 0, time.UTC)
	fixture.service.store.now = func() time.Time { return now }
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	job, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{
		ProviderID: "opensubtitles", FileID: "42", Language: "en", FileName: "film.srt",
	})
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	fixture.service.execute(ctx, job)
	stored, err := fixture.service.Job(ctx, job.ID)
	if err != nil || stored.Status != "failed" || !strings.Contains(stored.Error, "quota") {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].en.srt")); !os.IsNotExist(err) {
		t.Fatal("a failed download must not leave a sidecar")
	}
	// A quota without a reset time pauses the only provider until the next UTC midnight, and the language waits without an attempt.
	rows, err := fixture.service.store.Wanted(ctx)
	if err != nil || len(rows[videoKey(KindMovie, "movie-1")]) != 1 {
		t.Fatalf("wanted = %+v, %v", rows, err)
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	if row := rows[videoKey(KindMovie, "movie-1")][0]; row.Attempts != 0 || row.NextAttemptAt == nil || !row.NextAttemptAt.Equal(midnight) || !strings.Contains(row.Error, "quota") {
		t.Fatalf("wanted row = %+v", row)
	}
	statuses, err := fixture.service.Providers(ctx)
	if err != nil || len(statuses) != 1 || !strings.Contains(statuses[0].LastError, "quota") || statuses[0].PausedUntil == nil || !statuses[0].PausedUntil.Equal(midnight) || statuses[0].PauseReason != "daily limit reached" {
		t.Fatalf("provider status = %+v, %v", statuses, err)
	}
}

func TestServiceSyncOffsetPublishesWithBackup(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	sidecar := filepath.Join(fixture.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].en.srt")
	if err := os.WriteFile(sidecar, []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	job, err := fixture.service.Sync(ctx, KindMovie, "movie-1", SyncRequest{
		Mode: "offset", Path: "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt", OffsetSeconds: -1,
	})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	fixture.service.execute(ctx, job)
	stored, err := fixture.service.Job(ctx, job.ID)
	if err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	data, err := os.ReadFile(sidecar)
	if err != nil || !strings.Contains(string(data), "00:00:00,000 --> 00:00:02,500") {
		t.Fatalf("synced sidecar = %q, %v", data, err)
	}
	backup, err := os.ReadFile(filepath.Join(fixture.root, ".recycle", "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].en.srt"))
	if err != nil || string(backup) != sampleSRT {
		t.Fatalf("recycled backup = %q, %v", backup, err)
	}
}

func TestServiceSyncAdversarialPaths(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	outside := filepath.Join(fixture.root, "..", "outside.en.srt")
	if err := os.WriteFile(outside, []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(outside) })
	cases := []SyncRequest{
		{Mode: "offset", Path: "../../outside.en.srt", OffsetSeconds: 1},
		{Mode: "offset", Path: "/etc/passwd", OffsetSeconds: 1},
		{Mode: "offset", Path: "Movies/Film (2020)/../other.en.srt", OffsetSeconds: 1},
		{Mode: "reference", Path: "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt", ReferencePath: "../../outside.en.srt"},
	}
	for _, request := range cases {
		if _, err := fixture.service.Sync(ctx, KindMovie, "movie-1", request); err == nil {
			t.Fatalf("adversarial sync %+v must be rejected", request)
		}
	}
	if _, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{
		ProviderID: "opensubtitles", FileID: "42", Language: "../../etc/en",
	}); err == nil {
		t.Fatal("adversarial language must be rejected")
	}
}

func TestServiceTranslateReviewThenApply(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	sidecarRel := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"
	sidecar := filepath.Join(fixture.root, filepath.FromSlash(sidecarRel))
	if err := os.WriteFile(sidecar, []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	translator := &prefixTranslator{language: "de"}
	fixture.service.SetTranslator(translator)
	// The switch in subtitle settings is enforced here too, not only in the page.
	if _, err := fixture.service.Translate(ctx, KindMovie, "movie-1", TranslateRequest{Path: sidecarRel, Language: "de"}); !errors.Is(err, ErrNoTranslator) {
		t.Fatalf("translate with translation turned off = %v, want ErrNoTranslator", err)
	}
	fixture.allowTranslation(t, translator)
	job, err := fixture.service.Translate(ctx, KindMovie, "movie-1", TranslateRequest{Path: sidecarRel, Language: "de"})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	fixture.service.execute(ctx, job)
	stored, err := fixture.service.Job(ctx, job.ID)
	if err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	outputs, err := fixture.service.store.Outputs(ctx, KindMovie, "movie-1")
	if err != nil || len(outputs) != 1 {
		t.Fatalf("outputs = %+v, %v", outputs, err)
	}
	if outputs[0].Language != "de" || !strings.Contains(outputs[0].Payload, "DE:") {
		t.Fatalf("output = %+v", outputs[0])
	}
	// The source sidecar stays byte-identical until the review is applied.
	if data, err := os.ReadFile(sidecar); err != nil || string(data) != sampleSRT {
		t.Fatalf("source sidecar changed before review: %q, %v", data, err)
	}
	saved, err := fixture.service.ApplyOutput(ctx, outputs[0].ID)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if saved.Path != "Movies/Film (2020)/Film (2020) [WEBDL-1080p].de.srt" {
		t.Fatalf("applied path = %q", saved.Path)
	}
	applied, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(saved.Path)))
	if err != nil || !strings.Contains(string(applied), "DE:") || strings.Contains(string(applied), "00:00:01,000 --> 00:00:03,500") == false {
		t.Fatalf("applied output = %q, %v", applied, err)
	}
	if _, err := fixture.service.ApplyOutput(ctx, outputs[0].ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("double apply error = %v", err)
	}
	// Discarding removes the staged payload without touching the library.
	discardJob, err := fixture.service.Translate(ctx, KindMovie, "movie-1", TranslateRequest{Path: sidecarRel, Language: "de"})
	if err != nil {
		t.Fatal(err)
	}
	fixture.service.execute(ctx, discardJob)
	outputs, err = fixture.service.store.Outputs(ctx, KindMovie, "movie-1")
	if err != nil || len(outputs) != 1 {
		t.Fatalf("outputs = %+v, %v", outputs, err)
	}
	if err := fixture.service.DiscardOutput(ctx, outputs[0].ID); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if _, err := fixture.service.Output(ctx, outputs[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("discarded output lookup error = %v", err)
	}
}

type slowTranslator struct{}

func (slowTranslator) Translate(ctx context.Context, req TranslationRequest) (TranslationReply, error) {
	select {
	case <-time.After(time.Minute):
		return TranslationReply{Language: req.Language, Cues: req.Cues}, nil
	case <-ctx.Done():
		return TranslationReply{}, ctx.Err()
	}
}

func TestServiceLongTranslationProgressAndCompletion(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	fixture.allowTranslation(t, slowTranslator{})
	sidecar := strings.TrimSuffix(fixture.video.Path, ".mkv") + ".en.srt"
	data := strings.Repeat(sampleSRT+"\r\n", defaultChunkCues)
	if err := os.WriteFile(filepath.Join(fixture.root, sidecar), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"done", "cancelled"} {
		job, err := fixture.service.Translate(t.Context(), KindMovie, fixture.video.ID, TranslateRequest{Path: sidecar, Language: "de"})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go fixture.service.execute(ctx, job)
			time.Sleep(90 * time.Second)
			stored, err := fixture.service.Job(ctx, job.ID)
			if err != nil || stored.Status != "running" || stored.Progress != 50 {
				t.Fatalf("after the first chunk, job = %+v, %v", stored, err)
			}
			if status == "cancelled" {
				cancel()
			}
			time.Sleep(time.Minute)
		})
		stored, err := fixture.service.Job(t.Context(), job.ID)
		if err != nil || stored.Status != status || stored.Progress != 100 {
			t.Fatalf("want %s, job = %+v, %v", status, stored, err)
		}
	}
}

func TestServiceTranslateFailsClosedWhenTranslatorRejects(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	sidecarRel := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"
	sidecar := filepath.Join(fixture.root, filepath.FromSlash(sidecarRel))
	if err := os.WriteFile(sidecar, []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.allowTranslation(t, brokenTranslator{})
	job, err := fixture.service.Translate(ctx, KindMovie, "movie-1", TranslateRequest{Path: sidecarRel, Language: "de"})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	fixture.service.execute(ctx, job)
	stored, err := fixture.service.Job(ctx, job.ID)
	if err != nil || stored.Status != "failed" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	outputs, err := fixture.service.store.Outputs(ctx, KindMovie, "movie-1")
	if err != nil || len(outputs) != 0 {
		t.Fatalf("failed translation left outputs: %+v, %v", outputs, err)
	}
	if data, err := os.ReadFile(sidecar); err != nil || string(data) != sampleSRT {
		t.Fatalf("sidecar changed after failure: %q, %v", data, err)
	}
}

func TestServiceJobCancelPreventsExecution(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	sidecarRel := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"
	if err := os.WriteFile(filepath.Join(fixture.root, filepath.FromSlash(sidecarRel)), []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	job, err := fixture.service.Sync(ctx, KindMovie, "movie-1", SyncRequest{Mode: "offset", Path: sidecarRel, OffsetSeconds: 5})
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.service.CancelJob(ctx, job.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	fixture.service.execute(ctx, job)
	stored, err := fixture.service.Job(ctx, job.ID)
	if err != nil || stored.Status != "cancelled" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(sidecarRel))); err != nil || string(data) != sampleSRT {
		t.Fatalf("cancelled job changed the sidecar: %q, %v", data, err)
	}
	// Cancelling a finished job is a conflict, not a silent success.
	if err := fixture.service.CancelJob(ctx, job.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancel finished job error = %v", err)
	}
}

func TestServiceStartRecoversJobsAndRunsThem(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	sidecarRel := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"
	if err := os.WriteFile(filepath.Join(fixture.root, filepath.FromSlash(sidecarRel)), []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	job, err := fixture.service.Sync(ctx, KindMovie, "movie-1", SyncRequest{Mode: "offset", Path: sidecarRel, OffsetSeconds: 2})
	if err != nil {
		t.Fatal(err)
	}
	fixture.service.Start(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		stored, err := fixture.service.Job(ctx, job.ID)
		if err == nil && stored.Status == "done" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	stored, err := fixture.service.Job(ctx, job.ID)
	if err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
}

// prefixTranslator prefixes every cue with its language so tests can assert on payloads.
type prefixTranslator struct{ language string }

func (p *prefixTranslator) Translate(ctx context.Context, req TranslationRequest) (TranslationReply, error) {
	if err := ctx.Err(); err != nil {
		return TranslationReply{}, err
	}
	reply := TranslationReply{Language: p.language, Tokens: 5}
	for _, cue := range req.Cues {
		reply.Cues = append(reply.Cues, Cue{ID: cue.ID, Text: "DE:" + cue.Text})
	}
	return reply, nil
}

type brokenTranslator struct{}

func (brokenTranslator) Translate(ctx context.Context, req TranslationRequest) (TranslationReply, error) {
	return TranslationReply{Language: "de", Cues: []Cue{{ID: "missing", Text: "x"}}}, nil
}

type unconfiguredTranslator struct{}

func (unconfiguredTranslator) Translate(ctx context.Context, req TranslationRequest) (TranslationReply, error) {
	return TranslationReply{}, ErrNotConfigured
}

func TestServiceTranslateReportsInjectedTranslatorUnconfigured(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	sidecarRel := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"
	if err := os.WriteFile(filepath.Join(fixture.root, filepath.FromSlash(sidecarRel)), []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.allowTranslation(t, unconfiguredTranslator{})
	job, err := fixture.service.Translate(ctx, KindMovie, "movie-1", TranslateRequest{Path: sidecarRel, Language: "de"})
	if err != nil {
		t.Fatalf("translate must queue with an injected translator: %v", err)
	}
	fixture.service.execute(ctx, job)
	stored, err := fixture.service.Job(ctx, job.ID)
	if err != nil || stored.Status != "failed" || !strings.Contains(stored.Error, "Connections") {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if outputs, err := fixture.service.store.Outputs(ctx, KindMovie, "movie-1"); err != nil || len(outputs) != 0 {
		t.Fatalf("outputs = %+v, %v", outputs, err)
	}
}

func TestServiceConfigRedactsSecrets(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	cfg, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = []Provider{{
		ID: "opensubtitles", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles,
		Settings: map[string]string{"username": "user", "password": "hunter2", "apiKey": "top-secret"}, Enabled: true,
	}}
	// Translation uses the shared AI provider, so allowing it needs no endpoint here and a legacy key sent anyway is dropped.
	cfg.AI = AIConfig{Enabled: true, BaseURL: "https://ai.example/v1", APIKey: "ai-secret", Model: "m"}
	if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
		t.Fatalf("allow translation without a subtitle AI endpoint: %v", err)
	}
	view, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "top-secret") || strings.Contains(string(raw), "ai-secret") || strings.Contains(string(raw), "hunter2") {
		t.Fatalf("secrets leaked in the config view: %s", raw)
	}
	if len(view.Providers[0].SecretsSet) != 2 || view.Providers[0].Settings["endpoint"] != openSubtitlesEndpoint || !view.AI.Enabled {
		t.Fatalf("configured flags were not reported: %s", raw)
	}
	// A blank secret on save keeps the stored credential.
	next, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SetConfig(ctx, next); err != nil {
		t.Fatal(err)
	}
	stored, err := fixture.service.store.Config(ctx)
	if err != nil || stored.Providers[0].Settings["apiKey"] != "top-secret" || stored.AI.APIKey != "" {
		t.Fatalf("stored secrets = %+v, %v", stored, err)
	}
	if _, err := NewOpenAITranslator(AIConfig{Enabled: true, BaseURL: "https://ai.example/v1", Model: "m"}); err != nil {
		t.Fatalf("translator without a key must build: %v", err)
	}
}

func TestServiceProfilesFollowTitleSelection(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	profile, err := fixture.service.SaveProfile(ctx, Profile{
		ID: "polish", Name: "Polish", Languages: []LanguagePreference{{Code: "pl"}, {Code: "en", Forced: true, HearingImpaired: HearingPrefer}},
	})
	if err != nil {
		t.Fatalf("save profile: %v", err)
	}
	if profile.Cutoff != 2 {
		t.Fatalf("profile = %+v", profile)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "none", Languages: []LanguagePreference{{Code: "en"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the reserved none id must be refused: %v", err)
	}
	fixture.catalog.videos[0].profileID = "polish"
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	// One English subtitle and a forced one, preferring hearing-impaired cues, plus the plain Polish one are wanted.
	if detail, err := fixture.service.Detail(ctx, KindMovie, "movie-1", 10); err != nil || len(detail.Wanted) != 3 || detail.Profile != "polish" {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	if missing := missingVariants(t, fixture.service, KindMovie, "movie-1"); missing != 3 {
		t.Fatalf("missing variants = %d", missing)
	}

	// Turning subtitles off clears the wanted rows at once, without a scan.
	fixture.catalog.videos[0].profileID = movies.NoSubtitles
	fixture.service.SubtitleProfileChanged(ctx, KindMovie, []string{"movie-1", "missing-file"})
	if off, err := fixture.service.Detail(ctx, KindMovie, "movie-1", 10); err != nil || len(off.Wanted) != 0 || off.Profile != movies.NoSubtitles {
		t.Fatalf("detail with subtitles off = %+v, %v", off, err)
	}
	if _, err := fixture.service.Search(ctx, KindMovie, "movie-1", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("searching a title with subtitles off needs explicit languages: %v", err)
	}
	fixture.catalog.videos[0].profileID = ""
	fixture.service.SubtitleProfileChanged(ctx, KindMovie, []string{"movie-1"})
	detail, err := fixture.service.Detail(ctx, KindMovie, "movie-1", 10)
	if err != nil || detail.Profile != "default" || len(detail.Wanted) != 1 || detail.Wanted[0].Language != "en" {
		t.Fatalf("detail on the default profile = %+v, %v", detail, err)
	}
	if err := fixture.service.DeleteProfile(ctx, "polish"); err != nil {
		t.Fatalf("delete profile: %v", err)
	}

	// Blank ids are generated on the server in the form it accepts back.
	generated, err := fixture.service.SaveProfile(ctx, Profile{Name: "Generated", Languages: []LanguagePreference{{Code: "de"}}})
	if err != nil || !profileIDPattern.MatchString(generated.ID) {
		t.Fatalf("generated profile = %+v, %v", generated, err)
	}
	if again, err := fixture.service.SaveProfile(ctx, generated); err != nil || again.ID != generated.ID {
		t.Fatalf("resaved profile = %+v, %v", again, err)
	}
	cfg, err := fixture.service.SetConfig(ctx, Config{Providers: []Provider{{Name: "Second", Type: providerTypeOpenSubtitles, Settings: map[string]string{"endpoint": "https://subtitles.invalid/api/v1"}}}})
	if err != nil || len(cfg.Providers) != 1 || !profileIDPattern.MatchString(cfg.Providers[0].ID) {
		t.Fatalf("generated provider = %+v, %v", cfg.Providers, err)
	}
	if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
		t.Fatalf("resaved provider: %v", err)
	}
}

// gatedCatalog lets tests observe and hold a scan inside the catalog read.
type gatedCatalog struct {
	release   chan struct{}
	entered   chan struct{}
	ignoreCtx bool
	sawCancel atomic.Bool
	once      sync.Once
}

func newGatedCatalog(ignoreCtx bool) *gatedCatalog {
	return &gatedCatalog{release: make(chan struct{}), entered: make(chan struct{}), ignoreCtx: ignoreCtx}
}

func (g *gatedCatalog) Videos(ctx context.Context) ([]Video, error) {
	g.once.Do(func() { close(g.entered) })
	if g.ignoreCtx {
		<-g.release
		return nil, nil
	}
	select {
	case <-g.release:
		return nil, nil
	case <-ctx.Done():
		g.sawCancel.Store(true)
		return nil, ctx.Err()
	}
}

func (g *gatedCatalog) Titles(ctx context.Context) (map[string]map[string]bool, error) {
	return nil, nil
}

func (g *gatedCatalog) Video(ctx context.Context, kind, id string) (Video, error) {
	return Video{}, ErrNotFound
}

func TestLegacyZeroStreamIndexConfigStillExtracts(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	// Reproduces a config row seeded before the default existed.
	if _, err := fixture.pool.Exec(ctx,
		`UPDATE subtitle_config SET data = json_set(data, '$.sync.maxEmbeddedStreamIndex', 0)`); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil || cfg.Sync.MaxEmbeddedStreamIndex != 64 {
		t.Fatalf("legacy config bound = %d, %v", cfg.Sync.MaxEmbeddedStreamIndex, err)
	}
	job, err := fixture.service.Extract(ctx, KindMovie, "movie-1", ExtractRequest{StreamIndex: 4})
	if err != nil || job.Kind != "extract" {
		t.Fatalf("extract with a legacy zero bound: %+v, %v", job, err)
	}
	if _, err := fixture.service.Extract(ctx, KindMovie, "movie-1", ExtractRequest{StreamIndex: 65}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("out-of-range stream error = %v", err)
	}
}

func TestCloseDrainsTrackedScan(t *testing.T) {
	pool := testPool(t)
	migrateTestSchema(t, pool)
	catalog := newGatedCatalog(true)
	service, err := New(context.Background(), pool, Options{Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.launchScan(); err != nil {
		t.Fatalf("launch scan: %v", err)
	}
	select {
	case <-catalog.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the scan never reached the catalog")
	}
	closed := make(chan struct{})
	go func() {
		service.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a tracked scan was still running")
	case <-time.After(200 * time.Millisecond):
	}
	close(catalog.release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not drain the tracked scan")
	}
	if err := service.launchScan(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("post-close scan admission = %v", err)
	}
}

func TestCloseCancelsInFlightScan(t *testing.T) {
	pool := testPool(t)
	migrateTestSchema(t, pool)
	catalog := newGatedCatalog(false)
	service, err := New(context.Background(), pool, Options{Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	service.Start(context.Background())
	if err := service.launchScan(); err != nil {
		t.Fatalf("launch scan: %v", err)
	}
	select {
	case <-catalog.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the scan never reached the catalog")
	}
	done := make(chan struct{})
	go func() {
		service.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not cancel the in-flight scan")
	}
	if !catalog.sawCancel.Load() {
		t.Fatal("the scan context was not cancelled by Close")
	}
}

// buildSubtitleFixtureVideo writes a small MKV with plain eng, eng SDH, and forced kor subtitle tracks.
func buildSubtitleFixtureVideo(t *testing.T, target string) {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	dir := t.TempDir()
	cue := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("1\n00:00:00,500 --> 00:00:02,000\nLine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	command := exec.Command(ffmpeg, "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=128x72:d=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-i", cue("plain.srt"), "-i", cue("sdh.srt"), "-i", cue("forced.srt"),
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-map", "3:s", "-map", "4:s",
		"-c:v", "mpeg4", "-c:a", "aac", "-c:s", "srt",
		"-metadata:s:a:0", "language=fra",
		"-metadata:s:s:0", "language=eng",
		"-metadata:s:s:1", "language=eng", "-metadata:s:s:1", "title=SDH",
		"-metadata:s:s:2", "language=kor", "-disposition:s:2", "+forced",
		"-shortest", target)
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot build the fixture: %v %s", err, output)
	}
}

// catalogFixture creates a real movie catalog entry whose file carries embedded subtitle variants.
func catalogFixture(t *testing.T, pool *db.Pool) (*movies.Service, movies.Movie, string) {
	t.Helper()
	ctx := context.Background()
	t.Setenv("OMDB_API_KEY", "")
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	movieService, err := movies.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("movies.New: %v", err)
	}
	cfg, err := movieService.ConfigView(ctx)
	if err != nil || len(cfg.RootFolders) == 0 {
		t.Fatalf("movie roots = %+v, %v", cfg.RootFolders, err)
	}
	root := cfg.RootFolders[0]
	rel := "Fixture Movie (2020)/Fixture Movie (2020) [WEBDL-1080p].mkv"
	absolute := filepath.Join(root.Path, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
		t.Fatal(err)
	}
	buildSubtitleFixtureVideo(t, absolute)
	info, err := os.Stat(absolute)
	if err != nil {
		t.Fatal(err)
	}
	movie, err := movieService.Add(ctx, movies.AddInput{
		Metadata: metadata.Title{Title: "Fixture Movie", Year: 2020}, Monitored: true,
	})
	if err != nil {
		t.Fatalf("add movie: %v", err)
	}
	if _, err := movieService.Store.Patch(ctx, movie.ID, map[string]any{"files": []movies.File{{
		RootID: root.ID, Path: rel, Size: info.Size(), Quality: "WEBDL-1080p", ImportedAt: time.Now().UTC(),
	}}}); err != nil {
		t.Fatalf("attach movie file: %v", err)
	}
	return movieService, movie, root.Path
}

// Removing a title forgets its subtitle state on the next scan, while titles that merely lost access keep theirs.
func TestScanForgetsRemovedTitlesOnly(t *testing.T) {
	failingProbe(t)
	ctx := context.Background()
	pool := testPool(t)
	t.Setenv("OMDB_API_KEY", "")
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	movieService, err := movies.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("movies.New: %v", err)
	}
	cfg, err := movieService.ConfigView(ctx)
	if err != nil || len(cfg.RootFolders) == 0 {
		t.Fatalf("movie roots = %+v, %v", cfg.RootFolders, err)
	}
	root := cfg.RootFolders[0]
	add := func(title string) movies.Movie {
		rel := title + "/" + title + ".mkv"
		for _, name := range []string{rel, title + "/" + title + ".en.srt"} {
			if err := os.MkdirAll(filepath.Join(root.Path, title), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root.Path, filepath.FromSlash(name)), []byte("synthetic"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		movie, err := movieService.Add(ctx, movies.AddInput{Metadata: metadata.Title{Title: title, Year: 2020}, Monitored: true})
		if err != nil {
			t.Fatalf("add movie: %v", err)
		}
		if _, err := movieService.Store.Patch(ctx, movie.ID, map[string]any{"files": []movies.File{{
			RootID: root.ID, Path: rel, Size: 9, Quality: "WEBDL-1080p", ImportedAt: time.Now().UTC(),
		}}}); err != nil {
			t.Fatalf("attach movie file: %v", err)
		}
		return movie
	}
	removed, locked, fileless := add("Removed"), add("Locked"), add("Fileless")
	service, err := New(ctx, pool, Options{Movies: movieService})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	t.Cleanup(service.Close)
	profile, err := service.SaveProfile(ctx, Profile{Name: "Two languages", Languages: []LanguagePreference{{Code: "en"}, {Code: "fr"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, movie := range []movies.Movie{removed, locked, fileless} {
		if _, err := movieService.Store.Patch(ctx, movie.ID, map[string]any{"subtitleProfileId": profile.ID}); err != nil {
			t.Fatal(err)
		}
		if _, err := service.store.SaveOutput(ctx, Output{VideoKind: KindMovie, VideoID: movie.ID, Language: "fr", Format: "srt", Payload: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if summary, err := service.Scan(ctx); err != nil || summary.Videos != 3 || summary.Sidecars != 3 {
		t.Fatalf("first scan = %+v, %v", summary, err)
	}
	tables := []string{"subtitle_sidecars", "subtitle_wanted", "subtitle_outputs", "subtitle_tracks"}
	counts := func(id string) []int {
		out := make([]int, len(tables))
		for i, table := range tables {
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE video_kind = 'movie' AND video_id = ?1`, id).Scan(&out[i]); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	before := map[string][]int{}
	for _, movie := range []movies.Movie{removed, locked, fileless} {
		if before[movie.ID] = counts(movie.ID); slices.Contains(before[movie.ID], 0) {
			t.Fatalf("%s state before removal = %v", movie.Metadata.Title, before[movie.ID])
		}
	}

	if err := movieService.Remove(ctx, removed.ID, false); err != nil {
		t.Fatalf("remove movie: %v", err)
	}
	if _, err := movieService.Store.Patch(ctx, fileless.ID, map[string]any{"files": []movies.File{}}); err != nil {
		t.Fatal(err)
	}
	lockedDir := filepath.Join(root.Path, "Locked")
	if err := os.Chmod(lockedDir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(lockedDir, 0o755) })
	if _, err := service.Scan(ctx); err != nil {
		t.Fatalf("scan after removal: %v", err)
	}
	if got := counts(removed.ID); !slices.Equal(got, []int{0, 0, 0, 0}) {
		t.Fatalf("removed movie state = %v", got)
	}
	if _, err := os.Stat(filepath.Join(root.Path, "Removed", "Removed.en.srt")); err != nil {
		t.Fatalf("the removed movie's sidecar was touched: %v", err)
	}
	for _, movie := range []movies.Movie{locked, fileless} {
		if got := counts(movie.ID); !slices.Equal(got, before[movie.ID]) {
			t.Fatalf("%s state = %v, want %v", movie.Metadata.Title, got, before[movie.ID])
		}
	}
}

func TestCatalogExtractionSatisfiesWanted(t *testing.T) {
	pool := testPool(t)
	movieService, movie, root := catalogFixture(t, pool)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Movies: movieService})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	t.Cleanup(service.Close)
	// The fixture's embedded English track would satisfy the profile on its own.
	setEmbeddedSubtitles(t, service, false)
	summary, err := service.Scan(ctx)
	if err != nil || summary.Videos != 1 || summary.Wanted != 1 {
		t.Fatalf("scan = %+v, %v", summary, err)
	}
	if page, err := service.Wanted(ctx, KindMovie, 50, 0); err != nil || page.Total != 1 || page.Items[0].Video.Title != "Fixture Movie" || page.Items[0].Video.Year != 2020 || len(page.Items[0].Wanted) != 1 {
		t.Fatalf("wanted titles = %+v, %v", page, err)
	}
	streams, err := service.Streams(ctx, KindMovie, movie.ID)
	if err != nil {
		t.Fatalf("streams: %v", err)
	}
	sdhIndex, forcedIndex := -1, -1
	for _, stream := range streams {
		if stream.Type != "subtitle" {
			continue
		}
		if stream.Language == "eng" && stream.HI && !stream.Forced {
			sdhIndex = stream.Index
		}
		if stream.Language == "kor" && stream.Forced {
			forcedIndex = stream.Index
		}
	}
	if sdhIndex < 0 || forcedIndex < 0 {
		t.Fatalf("fixture streams = %+v", streams)
	}

	// Preview keeps the stream variant through review and apply.
	job, err := service.Extract(ctx, KindMovie, movie.ID, ExtractRequest{StreamIndex: sdhIndex, Preview: true})
	if err != nil {
		t.Fatalf("extract queue: %v", err)
	}
	service.execute(ctx, job)
	stored, err := service.Job(ctx, job.ID)
	if err != nil || stored.Status != "done" {
		t.Fatalf("extract job = %+v, %v", stored, err)
	}
	outputs, err := service.store.Outputs(ctx, KindMovie, movie.ID)
	if err != nil || len(outputs) != 1 {
		t.Fatalf("outputs = %+v, %v", outputs, err)
	}
	if outputs[0].Language != "en" || !outputs[0].HI || outputs[0].Forced {
		t.Fatalf("staged output lost the stream variant: %+v", outputs[0])
	}
	sidecar, err := service.ApplyOutput(ctx, outputs[0].ID)
	if err != nil || !strings.HasSuffix(sidecar.Path, ".en.hi.srt") {
		t.Fatalf("applied sidecar = %+v, %v", sidecar, err)
	}

	// Applying a reviewed output satisfies wanted variants immediately without waiting for a scan.
	if page, err := service.Wanted(ctx, "", 50, 0); err != nil || page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("wanted immediately after ApplyOutput = %+v, %v", page, err)
	}

	// A follow-up scan preserves the satisfied state.
	if _, err := service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if page, err := service.Wanted(ctx, KindMovie, 50, 0); err != nil || page.Total != 0 {
		t.Fatalf("wanted after extraction = %+v, %v", page, err)
	}

	// A forced stream publishes directly with its canonical language and flag.
	direct, err := service.Extract(ctx, KindMovie, movie.ID, ExtractRequest{StreamIndex: forcedIndex})
	if err != nil {
		t.Fatalf("forced extract queue: %v", err)
	}
	service.execute(ctx, direct)
	if job, err := service.Job(ctx, direct.ID); err != nil || job.Status != "done" {
		t.Fatalf("forced extract job = %+v, %v", job, err)
	}
	forcedPath := filepath.Join(root, "Fixture Movie (2020)", "Fixture Movie (2020) [WEBDL-1080p].ko.forced.srt")
	if _, err := os.Stat(forcedPath); err != nil {
		t.Fatalf("forced sidecar missing: %v", err)
	}
}

func setEmbeddedSubtitles(t *testing.T, service *Service, on bool) {
	t.Helper()
	cfg, err := service.Config(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg.EmbeddedSubtitles = on
	if _, err := service.SetConfig(context.Background(), cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
}

func TestEmbeddedTracksSatisfyWantedAndProbeOnce(t *testing.T) {
	realProbe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is not installed")
	}
	realFFmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	pool := testPool(t)
	movieService, movie, root := catalogFixture(t, pool)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Movies: movieService})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	t.Cleanup(service.Close)

	// A counting ffprobe beside the configured ffmpeg records every probe.
	helpers := t.TempDir()
	calls := filepath.Join(helpers, "calls")
	if err := os.Symlink(realFFmpeg, filepath.Join(helpers, "ffmpeg")); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho >> '" + calls + "'\nexec '" + realProbe + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(helpers, "ffprobe"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	probes := func() int {
		data, _ := os.ReadFile(calls)
		return strings.Count(string(data), "\n")
	}
	cfg, err := service.Config(ctx)
	if err != nil || !cfg.EmbeddedSubtitles {
		t.Fatalf("embedded subtitles default = %+v, %v", cfg.EmbeddedSubtitles, err)
	}
	cfg.Sync.FFmpegPath = helpers
	if _, err := service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	wantedStatus := func() string {
		rows, err := service.store.Wanted(ctx)
		if err != nil || len(rows[videoKey(KindMovie, movie.ID)]) != 1 {
			t.Fatalf("wanted rows = %+v, %v", rows, err)
		}
		return rows[videoKey(KindMovie, movie.ID)][0].Status
	}

	if summary, err := service.Scan(ctx); err != nil || summary.Wanted != 0 || summary.Sidecars != 0 {
		t.Fatalf("scan = %+v, %v", summary, err)
	}
	if status := wantedStatus(); status != "satisfied" || probes() != 1 {
		t.Fatalf("English = %q after %d probes", status, probes())
	}
	for range 2 {
		streams, err := service.Streams(ctx, KindMovie, movie.ID)
		if err != nil || !slices.ContainsFunc(streams, func(s Stream) bool { return s.Type == "subtitle" && s.Language == "eng" }) {
			t.Fatalf("streams = %+v, %v", streams, err)
		}
	}
	if _, err := service.Scan(ctx); err != nil || probes() != 1 {
		t.Fatalf("stored tracks were probed again: %d probes, %v", probes(), err)
	}

	setEmbeddedSubtitles(t, service, false)
	if summary, err := service.Scan(ctx); err != nil || summary.Wanted != 1 || wantedStatus() != "wanted" {
		t.Fatalf("scan with embedded tracks ignored = %+v, %v", summary, err)
	}
	setEmbeddedSubtitles(t, service, true)
	if _, err := service.Scan(ctx); err != nil || wantedStatus() != "satisfied" || probes() != 1 {
		t.Fatalf("scan with embedded tracks counted again = %q, %d probes, %v", wantedStatus(), probes(), err)
	}

	// Trailing bytes change the size, which forces one new probe.
	file, err := os.OpenFile(filepath.Join(root, "Fixture Movie (2020)", "Fixture Movie (2020) [WEBDL-1080p].mkv"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(make([]byte, 64)); err != nil {
		t.Fatal(err)
	}
	file.Close()
	for range 2 {
		if _, err := service.Streams(ctx, KindMovie, movie.ID); err != nil {
			t.Fatalf("streams after change: %v", err)
		}
	}
	if probes() != 2 {
		t.Fatalf("probes after size change = %d, want 2", probes())
	}

	// Audio exclusion is independent of whether embedded subtitles count.
	setEmbeddedSubtitles(t, service, false)
	profile := Profile{ID: "default", SkipAudioLanguages: true, Languages: []LanguagePreference{{Code: "fr"}, {Code: "en"}}}
	if _, err := service.SaveProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	if summary, err := service.Scan(ctx); err != nil || summary.Wanted != 1 || probes() != 2 {
		t.Fatalf("French audio must leave only English wanted: %+v, %v", summary, err)
	}
	if err := service.reconcileWanted(ctx, KindMovie, movie.ID); err != nil || wantedStatus() != "wanted" {
		t.Fatalf("audio exclusion after reconciliation: %v", err)
	}
}

func failingProbe(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	t.Setenv("PATH", dir)
	t.Setenv("PROBE_CALLS", calls)
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho x >> \"$PROBE_CALLS\"\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return calls
}

func TestScanLeavesRoomForOtherWritersAndSkipsUnchangedVideos(t *testing.T) {
	ctx := context.Background()
	// Without ffprobe the scan behaves as before: no embedded tracks and no errors.
	t.Setenv("PATH", "")
	fixture := newServiceFixture(t, nil)
	season := filepath.Join(fixture.root, "Shows", "Show", "Season 01")
	if err := os.MkdirAll(season, 0o755); err != nil {
		t.Fatal(err)
	}
	videos := []Video{}
	for i := range 400 {
		name := "Show - S01E" + strconv.Itoa(1000+i)
		for _, file := range []string{name + ".mkv", name + ".en.srt"} {
			if err := os.WriteFile(filepath.Join(season, file), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		videos = append(videos, Video{Kind: KindEpisode, ID: "episode-" + strconv.Itoa(i), RootID: "tv",
			Path: "Shows/Show/Season 01/" + name + ".mkv", rootPath: fixture.root})
	}
	fixture.catalog.videos = videos
	if _, err := fixture.pool.Exec(ctx, `CREATE TABLE neighbour_writes (n integer)`); err != nil {
		t.Fatal(err)
	}

	// The neighbour gives up after 200ms of waiting, far less than the production busy timeout.
	writer, err := fixture.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(ctx, `PRAGMA busy_timeout = 200`); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var writes, refusals atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			if _, err := writer.Exec(ctx, `INSERT INTO neighbour_writes (n) VALUES (1)`); err != nil {
				refusals.Add(1)
			} else {
				writes.Add(1)
			}
			time.Sleep(2 * time.Millisecond)
		}
	})
	summary, err := fixture.service.Scan(ctx)
	close(done)
	wg.Wait()
	if _, err := writer.Exec(ctx, `PRAGMA busy_timeout = 10000`); err != nil {
		t.Fatal(err)
	}
	writer.Release()
	if err != nil || summary.Videos != 400 || summary.Sidecars != 400 || summary.Wanted != 0 {
		t.Fatalf("first scan = %+v, %v", summary, err)
	}
	if refusals.Load() != 0 || writes.Load() == 0 {
		t.Fatalf("neighbour writes = %d, refused = %d", writes.Load(), refusals.Load())
	}
	var rows int
	if err := fixture.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_sidecars`).Scan(&rows); err != nil || rows != 400 {
		t.Fatalf("stored sidecars = %d, %v", rows, err)
	}

	// data_version changes on this connection only when another connection commits.
	watch, err := fixture.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Release()
	version := func() (v int64) {
		if err := watch.QueryRow(ctx, `PRAGMA data_version`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := version()
	started := time.Now()
	if summary, err := fixture.service.Scan(ctx); err != nil || summary.Sidecars != 400 {
		t.Fatalf("unchanged scan = %+v, %v", summary, err)
	}
	if after := version(); after != before {
		t.Fatalf("an unchanged library was written (data_version %d -> %d)", before, after)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("unchanged scan took %s", elapsed)
	}

	// A changed sidecar is rewritten without losing the provider that supplied it.
	if _, err := fixture.pool.Exec(ctx, `UPDATE subtitle_sidecars SET source = 'provider:opensubtitles' WHERE video_id = 'episode-7'`); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(season, "Show - S01E1007.en.srt"), []byte("longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var source string
	var size int64
	if err := fixture.pool.QueryRow(ctx, `SELECT source, size FROM subtitle_sidecars WHERE video_id = 'episode-7'`).Scan(&source, &size); err != nil ||
		source != "provider:opensubtitles" || size != 6 {
		t.Fatalf("changed sidecar = %q %d, %v", source, size, err)
	}

	// With ffprobe each pass probes at most 50 files, and files that failed wait instead of being probed again.
	probed := func() (n int) {
		if err := fixture.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_tracks WHERE error <> ''`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if probed() != 0 {
		t.Fatalf("tracks were stored without ffprobe")
	}
	if streams, err := fixture.service.Streams(ctx, KindEpisode, videos[0].ID); err != nil || len(streams) != 0 {
		t.Fatalf("streams without ffprobe = %+v, %v", streams, err)
	}
	// Episode 51 has no sidecar and must wait until the second batch before a provider can be searched.
	if err := os.Remove(filepath.Join(season, "Show - S01E1050.en.srt")); err != nil {
		t.Fatal(err)
	}
	calls := failingProbe(t)
	for pass, want := range []int{50, 100} {
		if _, err := fixture.service.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		if due, err := fixture.service.store.DueWanted(ctx, 10); err != nil || len(due) != pass || (pass == 1 && due[0].VideoID != videos[50].ID) {
			t.Fatalf("due after %d probes = %+v, %v", want, due, err)
		}
		if _, err := fixture.service.Streams(ctx, KindEpisode, videos[0].ID); err == nil {
			t.Fatal("expected the stored probe failure")
		}
		if data, err := os.ReadFile(calls); err != nil || strings.Count(string(data), "x") != want {
			t.Fatalf("expected %d probe calls, got %q, %v", want, data, err)
		}
		if got := probed(); got != want {
			t.Fatalf("failed probes stored = %d, want %d", got, want)
		}
	}
}
