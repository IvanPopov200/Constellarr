package subtitles

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const germanProvider = "1\n00:00:01,000 --> 00:00:02,000\nHallo vom Anbieter\n"

// autoTranslateFixture wants German for videos that only have an English subtitle, against a provider that finds nothing until told to.
type autoTranslateFixture struct {
	*serviceFixture
	now        time.Time
	found      atomic.Bool
	translated atomic.Int32
}

type countingTranslator struct {
	prefixTranslator
	calls *atomic.Int32
}

func (c countingTranslator) Translate(ctx context.Context, req TranslationRequest) (TranslationReply, error) {
	c.calls.Add(1)
	return c.prefixTranslator.Translate(ctx, req)
}

func newAutoTranslateFixture(t *testing.T, autoTranslate bool, dailyLimit int, ids ...string) *autoTranslateFixture {
	t.Helper()
	f := &autoTranslateFixture{serviceFixture: newServiceFixture(t, nil), now: time.Now().UTC().Truncate(24 * time.Hour)}
	ctx := context.Background()
	f.service.store.now = func() time.Time { return f.now }
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/subtitles" && !f.found.Load():
			w.Write([]byte(`{"data":[]}`))
		case r.URL.Path == "/subtitles":
			w.Write([]byte(`{"data":[{"attributes":{"subtitle_id":"9","language":"de","download_count":10,"release":"","files":[{"file_id":77,"file_name":"film.de"}]}}]}`))
		case r.URL.Path == "/download":
			w.Write([]byte(`{"link":"http://` + r.Host + `/files/77.srt","file_name":"film.2020.de.srt","remaining":10}`))
		default:
			w.Write([]byte(germanProvider))
		}
	}))
	t.Cleanup(provider.Close)
	setProviders(t, f.service, openSubtitlesAt("opensubtitles", provider.URL))
	if _, err := f.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "de"}}}); err != nil {
		t.Fatal(err)
	}
	videos := []Video{}
	for _, id := range ids {
		video := f.video
		video.ID, video.Path = id, "Movies/"+id+"/Film (2020) [WEBDL-1080p].mkv"
		if err := os.MkdirAll(filepath.Join(f.root, "Movies", id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.root, filepath.FromSlash(video.Path)), []byte("video "+id), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.root, "Movies", id, "Film (2020) [WEBDL-1080p].en.srt"), []byte(sampleSRT), 0o644); err != nil {
			t.Fatal(err)
		}
		videos = append(videos, video)
	}
	f.catalog.videos = videos
	f.service.SetTranslator(countingTranslator{prefixTranslator{language: "de"}, &f.translated})
	cfg, err := f.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AI.Enabled, cfg.AI.AutoTranslate, cfg.AI.AutoDailyLimit = true, autoTranslate, dailyLimit
	// The provider's only result matches by title, which automatic searches alone never download.
	cfg.CutoffScore = 30
	if _, err := f.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	return f
}

// search makes every open variant due and runs one scheduler pass.
func (f *autoTranslateFixture) search(t *testing.T, service *Service) {
	t.Helper()
	ctx := context.Background()
	f.now = f.now.Add(time.Minute)
	if _, err := f.pool.Exec(ctx, `UPDATE subtitle_wanted SET next_attempt_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if err := service.schedule(ctx); err != nil {
		t.Fatal(err)
	}
}

func (f *autoTranslateFixture) runJobs(t *testing.T) {
	t.Helper()
	jobs, err := f.service.store.Jobs(context.Background(), 50, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range jobs {
		f.service.execute(context.Background(), job)
	}
}

func (f *autoTranslateFixture) autoJobs(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM subtitle_jobs WHERE kind = 'translate' AND payload->>'$.automatic'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (f *autoTranslateFixture) germanRow(t *testing.T, id string) Wanted {
	t.Helper()
	rows, err := f.service.store.Wanted(context.Background())
	if err != nil || len(rows[videoKey(KindMovie, id)]) != 1 {
		t.Fatalf("wanted = %+v, %v", rows, err)
	}
	return rows[videoKey(KindMovie, id)][0]
}

func TestAutoTranslateAfterThreeEmptySearchesUntilAProviderHasOne(t *testing.T) {
	f := newAutoTranslateFixture(t, false, 0, "film")
	ctx := context.Background()
	german := filepath.Join(f.root, "Movies", "film", "Film (2020) [WEBDL-1080p].de.srt")

	for range 4 {
		f.search(t, f.service)
	}
	if f.autoJobs(t) != 0 || f.translated.Load() != 0 {
		t.Fatalf("nothing may be translated with the setting off: %d jobs", f.autoJobs(t))
	}

	cfg, _ := f.service.Config(ctx)
	cfg.AI.AutoTranslate = true
	if _, err := f.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE subtitle_wanted SET attempts = 0`); err != nil {
		t.Fatal(err)
	}
	f.search(t, f.service)
	f.search(t, f.service)
	if f.autoJobs(t) != 0 {
		t.Fatal("translated before the third empty search")
	}
	f.search(t, f.service)
	if f.autoJobs(t) != 1 || !strings.Contains(f.germanRow(t, "film").Error, "machine translation from en") {
		t.Fatalf("third empty search: %d jobs, row %+v", f.autoJobs(t), f.germanRow(t, "film"))
	}

	// A restart before the job runs must not queue the same translation again.
	restarted, err := New(ctx, f.pool, Options{Catalog: f.catalog})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	restarted.store.now = f.service.store.now
	restarted.SetTranslator(countingTranslator{prefixTranslator{language: "de"}, &f.translated})
	f.search(t, restarted)
	if f.autoJobs(t) != 1 {
		t.Fatalf("restart queued a duplicate translation: %d", f.autoJobs(t))
	}

	f.runJobs(t)
	if data, err := os.ReadFile(german); err != nil || !strings.Contains(string(data), "DE:Bye") {
		t.Fatalf("machine translation = %q, %v", data, err)
	}
	detail, err := f.service.Detail(ctx, KindMovie, "film", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Outputs) != 0 || missingVariants(t, f.service, KindMovie, "film") != 0 || f.germanRow(t, "film").Status != sourceTranslated {
		t.Fatalf("an automatic translation is saved without review and counts as present: %+v", detail)
	}
	if !slices.ContainsFunc(detail.Sidecars, func(item Sidecar) bool { return item.Source == sourceTranslated && item.Language == "de" }) {
		t.Fatalf("sidecars = %+v", detail.Sidecars)
	}
	// Scans keep telling the machine translation apart from a file on disk.
	if _, err := f.service.Scan(ctx); err != nil || f.germanRow(t, "film").Status != sourceTranslated {
		t.Fatalf("after scan: %+v, %v", f.germanRow(t, "film"), err)
	}

	// Searching continues, and a title-only provider match replaces the translation.
	f.search(t, f.service)
	if f.autoJobs(t) != 1 {
		t.Fatal("a present translation must not be translated again")
	}
	f.found.Store(true)
	f.search(t, f.service)
	f.runJobs(t)
	if data, err := os.ReadFile(german); err != nil || string(data) != germanProvider {
		t.Fatalf("provider subtitle should replace the machine translation: %q, %v", data, err)
	}
	if row := f.germanRow(t, "film"); row.Status != "satisfied" {
		t.Fatalf("row after replacement = %+v", row)
	}
	// The replaced translation is recycled, not deleted.
	recycled := false
	filepath.WalkDir(f.root, func(name string, entry fs.DirEntry, err error) error {
		data, _ := os.ReadFile(name)
		recycled = recycled || (err == nil && !entry.IsDir() && strings.Contains(string(data), "DE:Bye"))
		return nil
	})
	if !recycled {
		t.Fatal("the machine translation should stay in the recycle folder")
	}
}

func TestAutoTranslationKeepsEditedFile(t *testing.T) {
	f := newAutoTranslateFixture(t, true, 0, "film")
	ctx := context.Background()
	for range 3 {
		f.search(t, f.service)
	}
	f.runJobs(t)
	german := filepath.Join(f.root, "Movies", "film", "Film (2020) [WEBDL-1080p].de.srt")
	edited := sampleSRT + "\r\n3\r\n00:02:00,000 --> 00:02:01,000\r\nMein Text\r\n"
	if err := os.WriteFile(german, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if row := f.germanRow(t, "film"); row.Status != "satisfied" {
		t.Fatalf("an edited translation is the person's file: %+v", row)
	}
	f.found.Store(true)
	f.search(t, f.service)
	f.runJobs(t)
	if data, _ := os.ReadFile(german); string(data) != edited {
		t.Fatalf("edited translation was replaced: %q", data)
	}
}

func TestAutoTranslationFollowsReplacementImport(t *testing.T) {
	f := newAutoTranslateFixture(t, true, 0, "film")
	ctx := context.Background()
	for range 3 {
		f.search(t, f.service)
	}
	f.runJobs(t)
	video := f.catalog.videos[0]
	if err := f.service.DeleteSidecarFile(ctx, KindMovie, video.ID, strings.TrimSuffix(video.Path, ".mkv")+".de.srt"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.search(t, f.service)
	}
	if f.autoJobs(t) != 1 {
		t.Fatal("a deleted translation was queued again for the same file")
	}
	if err := os.WriteFile(filepath.Join(f.root, video.Path), []byte("a new video release"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.service.reconcileVideo(ctx, video.Kind, video.ID); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.search(t, f.service)
	}
	f.runJobs(t)
	if f.translated.Load() != 2 || f.germanRow(t, video.ID).Status != sourceTranslated {
		t.Fatal("a completed job for a previous import blocked the new video")
	}
}

func TestAutoTranslationDailyLimit(t *testing.T) {
	f := newAutoTranslateFixture(t, true, 1, "first", "second")
	for range 3 {
		f.search(t, f.service)
	}
	if f.autoJobs(t) != 1 || !strings.Contains(f.germanRow(t, "second").Error, "daily limit of 1") && !strings.Contains(f.germanRow(t, "first").Error, "daily limit of 1") {
		t.Fatalf("limit: %d jobs, rows %+v %+v", f.autoJobs(t), f.germanRow(t, "first"), f.germanRow(t, "second"))
	}
	f.runJobs(t)
	f.search(t, f.service)
	if f.autoJobs(t) != 1 {
		t.Fatalf("the daily limit must hold until the next UTC day: %d jobs", f.autoJobs(t))
	}
	f.now = f.now.Add(24 * time.Hour)
	f.search(t, f.service)
	if f.autoJobs(t) != 2 {
		t.Fatalf("the next day should translate the other title: %d jobs", f.autoJobs(t))
	}
	f.runJobs(t)
	if missingVariants(t, f.service, KindMovie, "first")+missingVariants(t, f.service, KindMovie, "second") != 0 {
		t.Fatal("both titles should have a machine translation")
	}
}

func TestTranslationSourcePrefersProfileLanguagesThenEnglish(t *testing.T) {
	f := newAutoTranslateFixture(t, true, 0, "film")
	ctx := context.Background()
	if _, err := f.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "de"}, {Code: "fr"}}}); err != nil {
		t.Fatal(err)
	}
	video, _ := f.catalog.Video(ctx, KindMovie, "film")
	info, err := videoFileInfo(video)
	if err != nil {
		t.Fatal(err)
	}
	record := trackRecord{Kind: KindMovie, VideoID: "film", Path: sidecarAbsPath(video, video.Path), Size: info.Size(), ModTime: info.ModTime().UnixNano(), ProbedAt: time.Now()}
	record.Streams = []Stream{{Index: 2, Type: "subtitle", Codec: "hdmv_pgs_subtitle", Language: "fre"}}
	if err := f.service.store.SaveTracks(ctx, record); err != nil {
		t.Fatal(err)
	}
	cfg, _ := f.service.store.Config(ctx)
	german := LanguagePreference{Code: "de", HearingImpaired: HearingAny}
	if source, ok := f.service.translationSource(ctx, cfg, video, german); !ok || source.language != "en" || source.stream != nil {
		t.Fatalf("image tracks cannot be translated, so English is next: %+v", source)
	}
	record.Streams = append(record.Streams, Stream{Index: 3, Type: "subtitle", Codec: "subrip", Language: "fre"})
	if err := f.service.store.SaveTracks(ctx, record); err != nil {
		t.Fatal(err)
	}
	if source, ok := f.service.translationSource(ctx, cfg, video, german); !ok || source.language != "fr" || source.stream == nil || *source.stream != 3 {
		t.Fatalf("the profile's French text track comes before English: %+v", source)
	}
}

func TestSkippedAutoTranslationIsQueuedAgainLater(t *testing.T) {
	f := newAutoTranslateFixture(t, true, 0, "film")
	ctx := context.Background()
	setAuto := func(on bool) {
		cfg, _ := f.service.Config(ctx)
		cfg.AI.AutoTranslate = on
		if _, err := f.service.SetConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		f.search(t, f.service)
	}
	setAuto(false)
	f.runJobs(t)
	if f.translated.Load() != 0 || missingVariants(t, f.service, KindMovie, "film") != 1 {
		t.Fatal("a job queued before the switch went off must not translate")
	}
	setAuto(true)
	f.search(t, f.service)
	f.runJobs(t)
	if f.autoJobs(t) != 2 || missingVariants(t, f.service, KindMovie, "film") != 0 {
		t.Fatalf("the skipped translation should be queued again: %d jobs", f.autoJobs(t))
	}
}
