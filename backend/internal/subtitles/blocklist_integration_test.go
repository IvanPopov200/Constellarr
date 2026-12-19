package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// blocklistFixture serves release-matched results 42 and 43, and file 44 as a hash match once hash is set; each file's text names its id.
type blocklistFixture struct {
	*serviceFixture
	mu             sync.Mutex
	hash           bool
	downloads      []string
	beforeDownload func()
}

func newBlocklistFixture(t *testing.T) *blocklistFixture {
	t.Helper()
	f := &blocklistFixture{}
	f.serviceFixture = newServiceFixture(t, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/subtitles":
			results := `{"attributes":{"language":"en","format":"srt","download_count":900,"release":"Film.2020.1080p.WEBDL","files":[{"file_id":42,"file_name":"film.42.srt"}]}},
				{"attributes":{"language":"en","format":"srt","download_count":10,"release":"Film.2020.1080p.WEBDL","files":[{"file_id":43,"file_name":"film.43.srt"}]}}`
			if f.hash {
				results += `,{"attributes":{"language":"en","format":"srt","download_count":1,"moviehash_match":true,"files":[{"file_id":44,"file_name":"film.44.srt"}]}}`
			}
			w.Write([]byte(`{"data":[` + results + `]}`))
		case r.URL.Path == "/download":
			if f.beforeDownload != nil {
				f.beforeDownload()
			}
			var body struct {
				FileID string `json:"file_id"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			f.downloads = append(f.downloads, body.FileID)
			w.Write([]byte(`{"link":"http://` + r.Host + `/files/` + body.FileID + `.srt","remaining":10}`))
		case strings.HasPrefix(r.URL.Path, "/files/"):
			w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nFile " + strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/files/"), ".srt") + "\n"))
		default:
			t.Errorf("unexpected provider path %s", r.URL.Path)
		}
	})
	f.configureProviders(t, f.provider.URL)
	ctx := context.Background()
	cfg, err := f.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoSync = false
	if _, err := f.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// The hash needs a video of real size.
	if err := os.WriteFile(filepath.Join(f.root, f.video.Path), make([]byte, 160<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *blocklistFixture) sidecarPath() string {
	return filepath.Join(f.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].en.srt")
}

// runQueued executes every queued job and returns them as they finished.
func (f *blocklistFixture) runQueued(t *testing.T) []Job {
	t.Helper()
	ctx := context.Background()
	queued, err := f.service.Jobs(ctx, true, 10)
	if err != nil {
		t.Fatal(err)
	}
	done := []Job{}
	for _, job := range queued {
		f.service.execute(ctx, job)
		finished, err := f.service.Job(ctx, job.ID)
		if err != nil || finished.Status != "done" {
			t.Fatalf("job = %+v, %v", finished, err)
		}
		done = append(done, finished)
	}
	return done
}

// autoSearch runs the unattended search for the wanted English row and its download.
func (f *blocklistFixture) autoSearch(t *testing.T) []Job {
	t.Helper()
	ctx := context.Background()
	cfg, err := f.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.service.store.Wanted(ctx)
	if err != nil || len(rows[videoKey(KindMovie, f.video.ID)]) != 1 {
		t.Fatalf("wanted = %+v, %v", rows, err)
	}
	f.service.autoSearchItem(ctx, cfg, rows[videoKey(KindMovie, f.video.ID)][0])
	return f.runQueued(t)
}

func (f *blocklistFixture) installed(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(f.sidecarPath())
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data[strings.LastIndex(string(data), "File "):]))
}

func (f *blocklistFixture) row(t *testing.T) Sidecar {
	t.Helper()
	sidecar, err := f.service.store.Sidecar(context.Background(), KindMovie, f.video.ID, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt")
	if err != nil {
		t.Fatal(err)
	}
	return sidecar
}

func (f *blocklistFixture) recycled(t *testing.T) []string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(f.root, ".recycle", "Movies", "Film (2020)", "*.srt"))
	contents := []string{}
	for _, match := range matches {
		data, _ := os.ReadFile(match)
		contents = append(contents, strings.TrimSpace(string(data[strings.LastIndex(string(data), "File "):])))
	}
	return contents
}

func fileIDs(results []Result) []string {
	ids := []string{}
	for _, result := range results {
		ids = append(ids, result.FileID)
	}
	return ids
}

// Removing a provider download keeps that file out of the next automatic search; Find shows it apart until it is allowed again.
func TestDeletedSubtitleStaysOutOfSearches(t *testing.T) {
	f := newBlocklistFixture(t)
	ctx := context.Background()
	f.autoSearch(t)
	if got := f.installed(t); got != "File 42" {
		t.Fatalf("first download = %q", got)
	}
	if row := f.row(t); row.ProviderID != "opensubtitles" || row.FileID != "42" || row.downloadDigest == "" {
		t.Fatalf("downloaded row = %+v", row)
	}
	if err := f.service.DeleteSidecarFile(ctx, KindMovie, f.video.ID, f.row(t).Path); err != nil {
		t.Fatal(err)
	}
	f.autoSearch(t)
	if got := f.installed(t); got != "File 43" || strings.Join(f.downloads, ",") != "42,43" {
		t.Fatalf("after removal the search downloaded %v, installed %q", f.downloads, got)
	}

	outcome, err := f.service.Search(ctx, KindMovie, f.video.ID, nil)
	if err != nil || strings.Join(fileIDs(outcome.Results), ",") != "43" || strings.Join(fileIDs(outcome.Removed), ",") != "42" {
		t.Fatalf("search = %+v, %v", outcome, err)
	}
	if _, err := f.service.Download(ctx, KindMovie, f.video.ID, DownloadRequest{ProviderID: "opensubtitles", FileID: "42", Language: "en"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("downloading a removed result = %v", err)
	}
	mux := http.NewServeMux()
	f.service.Register(mux)
	for _, want := range []int{http.StatusOK, http.StatusNotFound} {
		if code, body := apiRequest(t, mux, http.MethodDelete, "/api/v1/subtitles/movie/movie-1/removed/opensubtitles/42", ""); code != want {
			t.Fatalf("allow again = %d %s, want %d", code, body, want)
		}
	}
	code, body := apiRequest(t, mux, http.MethodPost, "/api/v1/subtitles/movie/movie-1/search", "{}")
	if code != http.StatusOK || json.Unmarshal(body, &outcome) != nil || len(outcome.Results) != 2 || len(outcome.Removed) != 0 {
		t.Fatalf("search after allowing = %d %s", code, body)
	}

	// Removing the video forgets its removed results.
	if err := f.service.DeleteSidecarFile(ctx, KindMovie, f.video.ID, f.row(t).Path); err != nil {
		t.Fatal(err)
	}
	f.service.VideosRemoved(ctx, KindMovie, []string{f.video.ID})
	var left int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_blocklist`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("blocklist rows after removing the video = %d, %v", left, err)
	}
}

// Try another swaps a download for the next best automatic result, and says so when none is left.
func TestTryAnotherDownloadsNextBest(t *testing.T) {
	f := newBlocklistFixture(t)
	ctx := context.Background()
	f.autoSearch(t)
	mux := http.NewServeMux()
	f.service.Register(mux)
	var result TryAnotherResult
	code, body := apiRequest(t, mux, http.MethodPost, "/api/v1/subtitles/movie/movie-1/try-another", `{"path":"`+f.row(t).Path+`"}`)
	if code != http.StatusOK || json.Unmarshal(body, &result) != nil || result.Job == nil || !strings.Contains(result.Message, "film.43.srt") {
		t.Fatalf("try another = %d %s", code, body)
	}
	if _, err := os.Stat(f.sidecarPath()); !os.IsNotExist(err) {
		t.Fatalf("the removed subtitle is still in place: %v", err)
	}
	f.runQueued(t)
	if got := f.installed(t); got != "File 43" || strings.Join(f.recycled(t), ",") != "File 42" {
		t.Fatalf("installed %q, recycled %v", got, f.recycled(t))
	}

	result, err := f.service.TryAnother(ctx, KindMovie, f.video.ID, f.row(t).Path)
	if err != nil || result.Job != nil || !strings.Contains(result.Message, "No other subtitle") {
		t.Fatalf("try another without candidates = %+v, %v", result, err)
	}
	if _, err := os.Stat(f.sidecarPath()); !os.IsNotExist(err) || missingVariants(t, f.service, KindMovie, f.video.ID) != 1 {
		t.Fatalf("the language must be left missing: %v", err)
	}

	if _, err := f.service.Upload(ctx, KindMovie, f.video.ID, UploadRequest{FileName: "mine.srt", Data: []byte(sampleSRT), Language: "en"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.TryAnother(ctx, KindMovie, f.video.ID, f.row(t).Path); !errors.Is(err, ErrConflict) {
		t.Fatalf("try another on an upload = %v", err)
	}
}

// Inside the window a hash match replaces a release match once a day; outside it, or once matched by hash, nothing is searched.
func TestUpgradeReplacesWeakerMatchWithinWindow(t *testing.T) {
	f := newBlocklistFixture(t)
	ctx := context.Background()
	cfg, err := f.service.store.Config(ctx)
	if err != nil || cfg.UpgradeDays != 7 {
		t.Fatalf("upgrade window = %d days, %v", cfg.UpgradeDays, err)
	}
	f.autoSearch(t)
	searches := func() int {
		var searched int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_sidecars WHERE upgrade_searched_at IS NOT NULL`).Scan(&searched); err != nil {
			t.Fatal(err)
		}
		return searched
	}
	f.service.searchUpgrades(ctx, cfg)
	if searches() != 0 {
		t.Fatal("an upgrade search repeated the initial search on the same day")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE subtitle_sidecars SET updated_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-8 days')`); err != nil {
		t.Fatal(err)
	}
	f.service.searchUpgrades(ctx, cfg)
	if searches() != 0 {
		t.Fatal("a download outside the window was searched again")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE subtitle_sidecars SET updated_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-1 day')`); err != nil {
		t.Fatal(err)
	}

	f.service.searchUpgrades(ctx, cfg)
	if jobs := f.runQueued(t); len(jobs) != 0 || searches() != 1 {
		t.Fatalf("no better match, yet jobs %+v", jobs)
	}
	f.hash = true
	f.service.searchUpgrades(ctx, cfg)
	if jobs := f.runQueued(t); len(jobs) != 0 {
		t.Fatalf("searched again within the day: %+v", jobs)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE subtitle_sidecars SET upgrade_searched_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-25 hours')`); err != nil {
		t.Fatal(err)
	}
	f.service.searchUpgrades(ctx, cfg)
	jobs := f.runQueued(t)
	if len(jobs) != 1 || f.installed(t) != "File 44" || strings.Join(f.recycled(t), ",") != "File 42" {
		t.Fatalf("upgrade jobs %+v installed %q recycled %v", jobs, f.installed(t), f.recycled(t))
	}
	if row := f.row(t); row.MatchedBy != matchHash || row.FileID != "44" {
		t.Fatalf("upgraded row = %+v", row)
	}
	if history, err := f.service.History(ctx, KindMovie, f.video.ID, 1); err != nil || history[0].Action != "upgraded" {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if candidates, err := f.service.store.UpgradeCandidates(ctx, time.Time{}, time.Now().Add(time.Hour), 10); err != nil || len(candidates) != 0 {
		t.Fatalf("a hash match is still an upgrade candidate: %+v, %v", candidates, err)
	}
}

func (f *blocklistFixture) queueUpgrade(t *testing.T) Job {
	t.Helper()
	ctx := context.Background()
	cfg, err := f.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.autoSearch(t)
	if _, err := f.pool.Exec(ctx, `UPDATE subtitle_sidecars SET updated_at = datetime('now', '-1 day')`); err != nil {
		t.Fatal(err)
	}
	f.hash = true
	f.service.searchUpgrades(ctx, cfg)
	queued, err := f.service.Jobs(ctx, true, 10)
	if err != nil || len(queued) != 1 {
		t.Fatalf("upgrade jobs = %+v, %v", queued, err)
	}
	return queued[0]
}

func TestUpgradeFailureKeepsLanguageSatisfied(t *testing.T) {
	f := newBlocklistFixture(t)
	ctx := context.Background()
	job := f.queueUpgrade(t)
	f.provider.Close()
	f.service.execute(ctx, job)
	if finished, err := f.service.Job(ctx, job.ID); err != nil || finished.Status != "failed" {
		t.Fatalf("upgrade = %+v, %v", finished, err)
	}
	detail, err := f.service.Detail(ctx, KindMovie, f.video.ID, 1)
	if err != nil || len(detail.Wanted) != 1 || detail.Wanted[0].Status != "satisfied" || f.installed(t) != "File 42" {
		t.Fatalf("wanted after failed upgrade = %+v, %v", detail.Wanted, err)
	}
}

// Uploaded subtitles are never upgraded, and an upload made while an upgrade waits keeps the upgrade from replacing it.
func TestUpgradeLeavesManualSubtitlesAlone(t *testing.T) {
	f := newBlocklistFixture(t)
	ctx := context.Background()
	f.queueUpgrade(t)
	if _, err := f.service.Upload(ctx, KindMovie, f.video.ID, UploadRequest{FileName: "mine.srt", Data: []byte(sampleSRT), Language: "en"}); err != nil {
		t.Fatal(err)
	}
	jobs := f.runQueued(t)
	if !strings.HasPrefix(jobs[0].Detail, "kept ") || strings.Join(f.downloads, ",") != "42" {
		t.Fatalf("pending upgrade = %+v, downloads %v", jobs[0], f.downloads)
	}
	if data, err := os.ReadFile(f.sidecarPath()); err != nil || string(data) != strings.ReplaceAll(sampleSRT, "\r\n", "\n") || f.row(t).Source != "upload" {
		t.Fatalf("upload was replaced: %q, %v", data, err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE subtitle_sidecars SET upgrade_searched_at = NULL`); err != nil {
		t.Fatal(err)
	}
	cfg, err := f.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.service.searchUpgrades(ctx, cfg)
	if jobs, err := f.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("an upload was queued for upgrade: %+v, %v", jobs, err)
	}
}

func TestUpgradeRechecksContentBeforePublishing(t *testing.T) {
	for _, change := range []string{"same-size edit", "upload during download"} {
		t.Run(change, func(t *testing.T) {
			f := newBlocklistFixture(t)
			ctx := context.Background()
			f.queueUpgrade(t)
			want := strings.ReplaceAll(sampleSRT, "\r\n", "\n")
			if change == "same-size edit" {
				want = strings.Replace(string(mustRead(t, f.sidecarPath())), "File 42", "My edit", 1)
				if err := os.WriteFile(f.sidecarPath(), []byte(want), 0644); err != nil {
					t.Fatal(err)
				}
			} else {
				f.beforeDownload = func() {
					if _, err := f.service.Upload(ctx, KindMovie, f.video.ID, UploadRequest{FileName: "mine.srt", Data: []byte(want), Language: "en"}); err != nil {
						t.Error(err)
					}
				}
			}
			if jobs := f.runQueued(t); len(jobs) != 1 || string(mustRead(t, f.sidecarPath())) != want {
				t.Fatalf("upgrade did not preserve the edited file: %+v", jobs)
			}
		})
	}
}
