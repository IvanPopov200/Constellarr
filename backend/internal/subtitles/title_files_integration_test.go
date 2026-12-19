package subtitles

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func uploadBody(name, language string, data []byte) string {
	body, _ := json.Marshal(UploadRequest{FileName: name, Language: language, Forced: true, Data: data})
	return string(body)
}

func TestSubtitleUploadAndDeleteKeepTheVideoAndRecycle(t *testing.T) {
	fixture, handler := apiFixture(t)
	ctx := context.Background()
	videoBytes, _ := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(fixture.video.Path)))
	upload := "/api/v1/subtitles/movie/movie-1/upload"
	for name, body := range map[string]string{
		"wrong extension": uploadBody("notes.txt", "bg", []byte(sampleSRT)),
		"not subtitles":   uploadBody("film.srt", "bg", []byte("hello there")),
		"undecodable":     uploadBody("film.srt", "bg", []byte("1\n00:00:01,000 --> 00:00:02,000\n\x98\n")),
		"format mismatch": uploadBody("film.vtt", "bg", []byte(sampleSRT)),
		"no language":     uploadBody("film.srt", "", []byte(sampleSRT)),
	} {
		if status, raw := apiRequest(t, handler, http.MethodPost, upload, body); status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, status, raw)
		}
	}
	status, raw := apiRequest(t, handler, http.MethodPost, upload, uploadBody(`C:\Users\me\film.SRT`, "bul", []byte(sampleSRT)))
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %s", status, raw)
	}
	var sidecar Sidecar
	if err := json.Unmarshal(raw, &sidecar); err != nil {
		t.Fatal(err)
	}
	rel := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].bg.forced.srt"
	if sidecar.Path != rel || sidecar.Language != "bg" || !sidecar.Forced || sidecar.Source != "upload" {
		t.Fatalf("uploaded sidecar = %+v", sidecar)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(rel))); err != nil || string(data) != strings.ReplaceAll(sampleSRT, "\r\n", "\n") {
		t.Fatalf("uploaded file = %q, %v", data, err)
	}

	// Deletes stay inside the video's own subtitles.
	for _, path := range []string{"../../outside.en.srt", "Movies/Other/Other.en.srt", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].mkv"} {
		if status, raw := apiRequest(t, handler, http.MethodDelete, "/api/v1/subtitles/movie/movie-1/file?path="+urlQueryEscape(path), ""); status != http.StatusBadRequest {
			t.Fatalf("delete %s: %d %s", path, status, raw)
		}
	}
	remove := "/api/v1/subtitles/movie/movie-1/file?path=" + urlQueryEscape(rel)
	if status, raw := apiRequest(t, handler, http.MethodDelete, remove, ""); status != http.StatusOK {
		t.Fatalf("delete: %d %s", status, raw)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
		t.Fatalf("deleted subtitle is still in place: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, recycleDir, filepath.FromSlash(rel))); err != nil || string(data) != strings.ReplaceAll(sampleSRT, "\r\n", "\n") {
		t.Fatalf("recycled subtitle = %q, %v", data, err)
	}
	if data, _ := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(fixture.video.Path))); string(data) != string(videoBytes) {
		t.Fatal("the video file changed")
	}
	detail, err := fixture.service.Detail(ctx, KindMovie, "movie-1", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Sidecars) != 0 || len(detail.History) < 2 || detail.History[0].Action != "deleted" || detail.History[1].Action != "uploaded" {
		t.Fatalf("detail after delete = %+v", detail)
	}
	if status, raw := apiRequest(t, handler, http.MethodDelete, remove, ""); status != http.StatusNotFound {
		t.Fatalf("second delete: %d %s", status, raw)
	}
}

func TestSeriesSubtitleStateAndSearchMissing(t *testing.T) {
	hits := 0
	fixture := newServiceFixture(t, openSubtitlesFixture(t, sampleSRT, &hits))
	handler := http.NewServeMux()
	fixture.service.Register(handler)
	ctx := context.Background()
	dir := filepath.Join(fixture.root, "TV", "Show", "Season 01")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Show - S01E01", "Show - S01E02"} {
		number := i + 1
		if err := os.WriteFile(filepath.Join(dir, name+".mkv"), []byte("episode"), 0o644); err != nil {
			t.Fatal(err)
		}
		fixture.catalog.videos = append(fixture.catalog.videos, Video{
			Kind: KindEpisode, ID: "episode-" + strconv.Itoa(number), SeriesID: "series-1", Season: 1, Episode: number,
			Title: name, RootID: "tv", Path: "TV/Show/Season 01/" + name + ".mkv", Size: 7, rootPath: fixture.root,
		})
	}
	if err := os.WriteFile(filepath.Join(dir, "Show - S01E01.en.srt"), []byte(sampleSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := fixture.service.store.SaveTracks(ctx, trackRecord{
		Kind: KindEpisode, VideoID: "episode-2", Path: filepath.Join(dir, "Show - S01E02.mkv"),
		Streams: []Stream{{Index: 2, Type: "subtitle", Language: "ger", Forced: true}, {Index: 3, Type: "subtitle", Language: "und"}, {Index: 1, Type: "audio", Language: "eng"}},
	}); err != nil {
		t.Fatal(err)
	}

	status, raw := apiRequest(t, handler, http.MethodGet, "/api/v1/subtitles/series/series-1", "")
	var episodes []EpisodeSubtitles
	if status != http.StatusOK || json.Unmarshal(raw, &episodes) != nil || len(episodes) != 2 {
		t.Fatalf("series state: %d %s", status, raw)
	}
	if len(episodes[0].Sidecars) != 1 || episodes[0].Wanted[0].Status != "satisfied" || len(episodes[1].Sidecars) != 0 || episodes[1].Wanted[0].Status != "wanted" {
		t.Fatalf("series state = %s", raw)
	}
	if embedded := episodes[1].Embedded; len(embedded) != 2 || embedded[0].Language != "de" || !embedded[0].Forced || embedded[1].Language != "" {
		t.Fatalf("embedded tracks = %+v, want German forced and an untagged subtitle", embedded)
	}

	search := "/api/v1/subtitles/search-missing"
	if status, raw := apiRequest(t, handler, http.MethodPost, search, `{"seriesId":"series-1"}`); status != http.StatusConflict {
		t.Fatalf("search without a provider: %d %s", status, raw)
	}
	fixture.configureProviders(t, fixture.provider.URL)
	for _, body := range []string{`{}`, `{"movieId":"movie-1","seriesId":"series-1"}`, `{"movieId":"movie-1","season":1}`, `{"seriesId":"series-1","season":-1}`} {
		if status, raw := apiRequest(t, handler, http.MethodPost, search, body); status != http.StatusBadRequest {
			t.Fatalf("search %s: %d %s", body, status, raw)
		}
	}
	if status, raw := apiRequest(t, handler, http.MethodPost, search, `{"seriesId":"series-1","season":2}`); status != http.StatusAccepted || !strings.Contains(string(raw), `"queued":0`) {
		t.Fatalf("empty season: %d %s", status, raw)
	}
	if status, raw := apiRequest(t, handler, http.MethodPost, search, `{"seriesId":"series-1","season":1}`); status != http.StatusAccepted || !strings.Contains(string(raw), `"queued":1`) {
		t.Fatalf("season search: %d %s", status, raw)
	}
	fixture.service.Close()
	if hits != 1 {
		t.Fatalf("provider searches = %d, want only the missing episode", hits)
	}
}

func TestTitleJobsSurviveABusyQueue(t *testing.T) {
	fixture, _ := apiFixture(t)
	ctx := context.Background()
	job, err := fixture.service.store.CreateJob(ctx, Job{Kind: "sync", VideoKind: KindMovie, VideoID: "movie-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxJobLimit {
		if _, err := fixture.service.store.CreateJob(ctx, Job{Kind: "download", VideoKind: KindEpisode, VideoID: strconv.Itoa(i)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := fixture.service.Detail(ctx, KindMovie, "movie-1", 10)
	if err != nil || len(detail.Jobs) != 1 || detail.Jobs[0].ID != job.ID {
		t.Fatalf("movie jobs = %+v, %v", detail.Jobs, err)
	}
}

func TestLegacyReferencePreviewKeepsOriginalBytes(t *testing.T) {
	f, handler := apiFixture(t)
	ctx := t.Context()
	stem := strings.TrimSuffix(f.video.Path, ".mkv")
	input, reference := stem+".pl.srt", stem+".bg.srt"
	raw := strings.Replace(sampleSRT, "Hello", "\xc7\xe4\xf0\xe0\xe2\xe5\xe9", 1)
	for file, data := range map[string]string{input: strings.Replace(sampleSRT, "Hello", "Za\xbf\xf3\xb3\xe6", 1), reference: raw} {
		if err := os.WriteFile(filepath.Join(f.root, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	url := "/api/v1/subtitles/movie/movie-1/file?path=" + urlQueryEscape(reference)
	if status, data := apiRequest(t, handler, http.MethodGet, url, ""); status != 200 || string(data) != raw {
		t.Errorf("download changed the file: %d %q", status, data)
	}
	if status, data := apiRequest(t, handler, http.MethodGet, url+"&preview=1", ""); status != 200 || !strings.Contains(string(data), "Здравей") {
		t.Errorf("preview: %d %q", status, data)
	}
	cfg, err := f.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sync.HelperPath, _ = writeFakeHelper(t, `grep -q 'Здравей' "$1" && grep -q 'Zażółć' "$3" && cp "$3" "$5"`)
	if _, err := f.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	job, err := f.service.Sync(ctx, KindMovie, f.video.ID, SyncRequest{Mode: "reference", Path: input, ReferencePath: reference, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	f.service.execute(ctx, job)
	if done, err := f.service.Job(ctx, job.ID); err != nil || done.Status != "done" || !strings.Contains(done.Detail, filepath.Base(reference)) || string(mustRead(t, filepath.Join(f.root, reference))) != raw {
		t.Fatalf("reference sync: %+v, %v", done, err)
	}
}
