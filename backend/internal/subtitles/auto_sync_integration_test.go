package subtitles

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A provider download that did not match by hash is synced to the audio in the same job; a hash match keeps its timing.
func TestDownloadSyncsTimingUnlessHashMatched(t *testing.T) {
	hits := 0
	payload := "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
	fixture := newServiceFixture(t, nil)
	fixture.provider = httptest.NewServer(openSubtitlesFixture(t, payload, &hits))
	defer fixture.provider.Close()
	fixture.configureProviders(t, fixture.provider.URL)
	ctx := context.Background()
	helper, argsFile := writeFakeHelper(t, `
out=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-o" ]; then out="$arg"; fi
  prev="$arg"
done
printf '1\n00:00:02,500 --> 00:00:03,500\nCue 1\n' > "$out"
echo "INFO offset seconds: 1.500" 1>&2
echo "INFO framerate scale factor: 1.000" 1>&2
`)
	ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	setSync := func(helperPath string) {
		cfg, err := fixture.service.Config(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.AutoSync {
			t.Fatal("automatic sync must default to on")
		}
		cfg.Sync.HelperPath, cfg.Sync.FFmpegPath = helperPath, ffmpeg
		if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
	}
	sidecar := filepath.Join(fixture.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].en.srt")
	download := func(matchedBy string) (Job, string, HistoryEntry) {
		t.Helper()
		os.Remove(argsFile)
		queued, err := fixture.service.Download(ctx, KindMovie, fixture.video.ID, DownloadRequest{
			ProviderID: "opensubtitles", FileID: "42", Language: "en", Score: 70, MatchedBy: matchedBy,
		})
		if err != nil {
			t.Fatalf("download: %v", err)
		}
		fixture.service.execute(ctx, queued)
		job, err := fixture.service.Job(ctx, queued.ID)
		if err != nil || job.Status != "done" || job.Result == nil {
			t.Fatalf("job = %+v, %v", job, err)
		}
		data, err := os.ReadFile(sidecar)
		if err != nil {
			t.Fatal(err)
		}
		history, err := fixture.service.History(ctx, KindMovie, fixture.video.ID, 1)
		if err != nil || len(history) != 1 || history[0].Action != "downloaded" {
			t.Fatalf("history = %+v, %v", history, err)
		}
		return job, string(data), history[0]
	}
	row := func() (source, matchedBy string, offset *float64) {
		t.Helper()
		if err := fixture.pool.QueryRow(ctx, `SELECT source, matched_by, sync_offset FROM subtitle_sidecars WHERE rel_path LIKE '%.en.srt'`).Scan(&source, &matchedBy, &offset); err != nil {
			t.Fatal(err)
		}
		return source, matchedBy, offset
	}

	setSync(helper)
	job, data, entry := download(matchRelease)
	if job.Result.Sync != "audio" || job.Result.Offset != 1.5 || job.Result.Scale != 1 || job.Result.SyncSkipped != "" {
		t.Fatalf("synced result = %+v", job.Result)
	}
	if !strings.Contains(data, "00:00:02,500 --> 00:00:03,500\nHello") {
		t.Fatalf("published sidecar was not shifted: %q", data)
	}
	if !strings.Contains(entry.Message, "synced to the audio (offset 1.500s)") {
		t.Fatalf("history = %q", entry.Message)
	}
	if source, matchedBy, offset := row(); source != "provider:opensubtitles" || matchedBy != matchRelease || offset == nil || *offset != 1.5 {
		t.Fatalf("synced row = %q %q %v", source, matchedBy, offset)
	}

	forced, err := fixture.service.Download(ctx, KindMovie, fixture.video.ID, DownloadRequest{
		ProviderID: "opensubtitles", FileID: "42", Language: "en", Forced: true, MatchedBy: matchRelease,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.service.execute(ctx, forced)
	if forced, err = fixture.service.Job(ctx, forced.ID); err != nil || forced.Status != "done" || forced.Result.SyncSkipped != "forced subtitles are too sparse to align" {
		t.Fatalf("forced job = %+v, %v", forced, err)
	}

	job, data, entry = download(matchHash)
	if _, err := os.Stat(argsFile); err == nil || job.Result.Sync != "" || job.Result.SyncSkipped != "" {
		t.Fatalf("hash match was synced: %+v", job.Result)
	}
	if data != payload || strings.Contains(entry.Message, "sync") {
		t.Fatalf("hash match = %q, history %q", data, entry.Message)
	}
	if _, matchedBy, offset := row(); matchedBy != matchHash || offset != nil {
		t.Fatalf("hash row = %q %v", matchedBy, offset)
	}

	setSync(filepath.Join(t.TempDir(), "absent-ffsubsync"))
	job, data, entry = download(matchRelease)
	if data != payload || job.Result.SyncSkipped != "ffsubsync is not available" {
		t.Fatalf("missing helper = %q, %+v", data, job.Result)
	}
	if !strings.Contains(entry.Message, "sync skipped: ffsubsync is not available") || strings.Contains(entry.Message, "absent-ffsubsync") {
		t.Fatalf("history = %q", entry.Message)
	}

	// A rejected alignment keeps the download as it was.
	rejecting, _ := writeFakeHelper(t, `echo "WARNING low-quality alignment (score -1.0 < 0.0); leaving subtitles unmodified" 1>&2`)
	setSync(rejecting)
	job, data, entry = download(matchRelease)
	if data != payload || !strings.Contains(job.Result.SyncSkipped, "unreliable") || !strings.Contains(entry.Message, "sync skipped") {
		t.Fatalf("rejected alignment = %q, %+v, history %q", data, job.Result, entry.Message)
	}
}
