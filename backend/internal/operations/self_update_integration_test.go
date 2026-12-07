package operations

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

type tarEntry struct {
	name     string
	body     string
	mode     int64
	typeflag byte
	linkname string
}

func buildTestTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		kind := entry.typeflag
		if kind == 0 {
			kind = tar.TypeReg
		}
		mode := entry.mode
		if mode == 0 {
			if kind == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     entry.name,
			Mode:     mode,
			Typeflag: kind,
			Linkname: entry.linkname,
			Size:     int64(len(entry.body)),
		}
		if kind != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func setupNativeAppDir(t *testing.T, currentVersion string, extraReleases ...string) string {
	t.Helper()
	appDir := t.TempDir()
	releasesDir := filepath.Join(appDir, "releases")
	if err := os.MkdirAll(releasesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range append([]string{currentVersion}, extraReleases...) {
		dir := filepath.Join(releasesDir, rel)
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte(rel+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "requirements-subtitles.txt"), []byte("ffsubsync==0.5.1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("releases/"+currentVersion, filepath.Join(appDir, "current")); err != nil {
		t.Fatal(err)
	}
	return appDir
}

func validReleaseEntries(version, arch, binaryScript string) []tarEntry {
	root := fmt.Sprintf("constellarr-%s-linux-%s", version, arch)
	return []tarEntry{
		{name: root + "/", typeflag: tar.TypeDir},
		{name: root + "/VERSION", body: version + "\n"},
		{name: root + "/ARCH", body: arch + "\n"},
		{name: root + "/requirements-subtitles.txt", body: "ffsubsync==0.5.1\n"},
		{name: root + "/update-guard.sh", body: "#!/bin/sh\nexit 0\n", mode: 0o755},
		{name: root + "/bin/constellarr", body: binaryScript, mode: 0o755},
	}
}

func waitForUpdateStage(t *testing.T, svc *Service, wantStages ...string) updateInstallView {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		view := svc.updatesView(t.Context())
		if view.InstallStatus != nil && slices.Contains(wantStages, view.InstallStatus.Stage) {
			return *view.InstallStatus
		}
		time.Sleep(25 * time.Millisecond)
	}
	view := svc.updatesView(t.Context())
	t.Fatalf("timed out waiting for stage %v; got %+v", wantStages, view.InstallStatus)
	return updateInstallView{}
}

func TestNativeSelfUpdateHappyPathAndConfirm(t *testing.T) {
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0", "native"

	arch := runtime.GOARCH
	targetVersion := "v0.2.0"
	archiveName := fmt.Sprintf("constellarr-%s-linux-%s.tar.gz", targetVersion, arch)
	archiveBytes := buildTestTarGz(t, validReleaseEntries(targetVersion, arch, "#!/bin/sh\necho v0.2.0\n"))
	checksums := fmt.Sprintf("%s  %s\n", sha256Hex(archiveBytes), archiveName)

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name":     targetVersion,
				"name":         "Constellarr " + targetVersion,
				"body":         "Bug fixes.",
				"html_url":     server.URL + "/releases/tag/" + targetVersion,
				"published_at": time.Now().UTC(),
				"assets": []map[string]any{
					{"name": "SHA256SUMS", "browser_download_url": server.URL + "/download/SHA256SUMS"},
					{"name": archiveName, "browser_download_url": server.URL + "/download/" + archiveName},
				},
			}})
		case "/download/SHA256SUMS":
			_, _ = w.Write([]byte(checksums))
		case "/download/" + archiveName:
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	appDir := setupNativeAppDir(t, "v0.1.0", "v0.0.9")
	pool := testPool(t, true)
	dataDir := t.TempDir()
	var restarted atomic.Bool
	svc := newTestService(t, pool, Options{
		DataDir:               dataDir,
		MonitorInterval:       time.Hour,
		ReleasesURL:           server.URL + "/releases",
		AppDir:                appDir,
		RequestProcessRestart: func() { restarted.Store(true) },
		PrepareSubtitleTools:  func(context.Context, string) error { return nil },
	})
	mux := http.NewServeMux()
	svc.Register(mux)

	checkResp := httptest.NewRecorder()
	mux.ServeHTTP(checkResp, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/check", nil))
	if checkResp.Code != http.StatusOK {
		t.Fatalf("check = %d %s", checkResp.Code, checkResp.Body.String())
	}

	sub := events.Subscribe()
	defer sub.Close()

	installResp := httptest.NewRecorder()
	mux.ServeHTTP(installResp, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/install", strings.NewReader(`{"version":"v0.2.0"}`)))
	if installResp.Code != http.StatusAccepted {
		t.Fatalf("install = %d %s", installResp.Code, installResp.Body.String())
	}

	status := waitForUpdateStage(t, svc, updateStageRestarting, updateStageFailed)
	if status.Stage != updateStageRestarting {
		t.Fatalf("install failed: %+v", status)
	}
	if status.BackupID == "" {
		t.Fatal("expected pre-update rollback backup ID")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !restarted.Load() && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if !restarted.Load() {
		t.Fatal("RequestProcessRestart was not called")
	}

	var seenStages []string
	for {
		select {
		case ev := <-sub.Events:
			if ev.Topic == events.Updates {
				if u, ok := ev.Data.(events.Update); ok {
					seenStages = append(seenStages, u.Stage)
				}
			}
		default:
			goto doneStages
		}
	}
doneStages:
	for _, want := range []string{updateStageDownloading, updateStageVerifying, updateStageUnpacking, updateStageBackingUp, updateStageSwitching, updateStageRestarting} {
		if !slices.Contains(seenStages, want) {
			t.Fatalf("event stream stages = %v, missing %q", seenStages, want)
		}
	}

	link, err := os.Readlink(filepath.Join(appDir, "current"))
	if err != nil || link != "releases/v0.2.0" {
		t.Fatalf("current symlink = %q (%v), want releases/v0.2.0", link, err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "releases", "v0.1.0")); err != nil {
		t.Fatalf("previous release missing: %v", err)
	}
	pending, err := readKeyValues(filepath.Join(appDir, pendingUpdateFile))
	if err != nil {
		t.Fatalf("pending update marker missing: %v", err)
	}
	if pending["db_path"] != pool.Path() || pending["backup_path"] == "" || pending["schema_version"] == "" {
		t.Fatalf("pending update missing database rollback metadata: %+v", pending)
	}
	if _, err := os.Stat(filepath.Join(appDir, updateHandoffFile)); err != nil {
		t.Fatalf("handoff marker missing: %v", err)
	}
	backups, err := svc.ListBackups(t.Context())
	if err != nil || len(backups) != 1 || backups[0].ID != status.BackupID || backups[0].Origin != "rollback" {
		t.Fatalf("backups = %+v (%v), want one rollback backup %s", backups, err, status.BackupID)
	}

	// A mismatched running version must not mark the update completed or clear .pending-update.
	wrongSvc := newTestService(t, pool, Options{
		DataDir:         dataDir,
		MonitorInterval: time.Hour,
		ReleasesURL:     server.URL + "/releases",
		AppDir:          appDir,
	})
	if err := wrongSvc.ConfirmNativeUpdate(t.Context()); err == nil {
		t.Fatal("ConfirmNativeUpdate must fail when running Version does not match target_version")
	}
	if _, err := os.Stat(filepath.Join(appDir, pendingUpdateFile)); err != nil {
		t.Fatalf("pending update marker was cleared despite version mismatch: %v", err)
	}
	if mismatch := wrongSvc.updatesView(t.Context()).InstallStatus; mismatch == nil || mismatch.Stage != updateStageFailed {
		t.Fatalf("mismatch installStatus = %+v, want failed", mismatch)
	}

	// A failing readiness notification must keep .pending-update on disk so systemd rollback can run.
	Version = "v0.2.0"
	nextSvc := newTestService(t, pool, Options{
		DataDir:         dataDir,
		MonitorInterval: time.Hour,
		ReleasesURL:     server.URL + "/releases",
		AppDir:          appDir,
	})
	if err := nextSvc.ConfirmNativeUpdate(t.Context(), func() error { return errors.New("notify failed") }); err == nil {
		t.Fatal("ConfirmNativeUpdate must fail when readiness notification fails")
	}
	if _, err := os.Stat(filepath.Join(appDir, pendingUpdateFile)); err != nil {
		t.Fatalf("pending update marker was cleared despite notify failure: %v", err)
	}
	var completedEvents int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM operations_events WHERE kind = ?1 AND message LIKE 'Updated Constellarr%'`, KindUpdate).Scan(&completedEvents); err != nil {
		t.Fatalf("query update events after notify failure: %v", err)
	}
	if completedEvents != 0 {
		t.Fatalf("completion event count after notify failure = %d, want 0", completedEvents)
	}

	// Simulate the restarted v0.2.0 process confirming startup.
	if err := nextSvc.ConfirmNativeUpdate(t.Context()); err != nil {
		t.Fatalf("ConfirmNativeUpdate: %v", err)
	}

	if _, err := os.Stat(filepath.Join(appDir, pendingUpdateFile)); !os.IsNotExist(err) {
		t.Fatalf("pending update marker still exists after confirm: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "releases", "v0.0.9")); !os.IsNotExist(err) {
		t.Fatalf("older release v0.0.9 should have been pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "releases", "v0.1.0")); err != nil {
		t.Fatalf("previous release v0.1.0 should remain for rollback: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "update-guard.sh")); !os.IsNotExist(err) {
		t.Fatalf("ConfirmNativeUpdate must not write update-guard.sh into appDir: %v", err)
	}
	confirmed := nextSvc.updatesView(t.Context())
	if confirmed.InstallStatus == nil || confirmed.InstallStatus.Stage != updateStageCompleted || confirmed.InstallStatus.TargetVersion != "v0.2.0" {
		t.Fatalf("confirmed installStatus = %+v", confirmed.InstallStatus)
	}
}

func TestNativeSelfUpdateRefusals(t *testing.T) {
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	arch := runtime.GOARCH
	archiveName := fmt.Sprintf("constellarr-v0.3.0-linux-%s.tar.gz", arch)
	blockDownload := make(chan struct{})
	downloadStarted := make(chan struct{})
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manual":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "v0.3.0", "body": "Fixes", "html_url": server.URL + "/releases/tag/v0.3.0", "assets": []map[string]any{
					{"name": "SHA256SUMS", "browser_download_url": server.URL + "/download/SHA256SUMS"},
					{"name": archiveName, "browser_download_url": server.URL + "/download/" + archiveName},
				}},
				{"tag_name": "v0.2.0", "body": "### Manual step\nRun migration tool.", "html_url": server.URL + "/releases/tag/v0.2.0"},
			})
		case "/clean":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name": "v0.3.0", "body": "Fixes", "html_url": server.URL + "/releases/tag/v0.3.0", "assets": []map[string]any{
					{"name": "SHA256SUMS", "browser_download_url": server.URL + "/slow"},
					{"name": archiveName, "browser_download_url": server.URL + "/download/" + archiveName},
				},
			}})
		case "/no-assets":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name": "v0.3.0", "body": "Fixes", "html_url": server.URL + "/releases/tag/v0.3.0",
			}})
		case "/slow":
			select {
			case <-downloadStarted:
			default:
				close(downloadStarted)
			}
			<-blockDownload
			http.Error(w, "cancelled", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	defer close(blockDownload)

	appDir := setupNativeAppDir(t, "v0.1.0")
	Version = "v0.1.0"

	for _, mode := range []string{"docker", ""} {
		Install = mode
		svc := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: server.URL + "/clean", AppDir: appDir})
		if err := svc.checkUpdates(t.Context()); err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		svc.Register(mux)
		resp := httptest.NewRecorder()
		mux.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/install", nil))
		if resp.Code != http.StatusConflict {
			t.Fatalf("install=%q status = %d %s, want 409", mode, resp.Code, resp.Body.String())
		}
	}

	// Skipped release with a manual step must be refused.
	Install = "native"
	manualSvc := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: server.URL + "/manual", AppDir: appDir})
	if err := manualSvc.checkUpdates(t.Context()); err != nil {
		t.Fatal(err)
	}
	manualMux := http.NewServeMux()
	manualSvc.Register(manualMux)
	resp := httptest.NewRecorder()
	manualMux.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/install", nil))
	if resp.Code != http.StatusConflict || !strings.Contains(resp.Body.String(), "manual step") {
		t.Fatalf("manual step refusal = %d %s, want 409 mentioning manual step", resp.Code, resp.Body.String())
	}

	// Release without explicit asset metadata must be refused (no URL-inference fallback).
	noAssetsSvc := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: server.URL + "/no-assets", AppDir: appDir})
	if err := noAssetsSvc.checkUpdates(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := noAssetsSvc.StartNativeUpdate(t.Context(), "v0.3.0"); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing assets = %v, want conflict", err)
	}

	// Concurrent update must be refused with 409, and unchecked version must be refused.
	cleanSvc := newTestService(t, testPool(t, true), Options{
		MonitorInterval:      time.Hour,
		ReleasesURL:          server.URL + "/clean",
		AppDir:               appDir,
		PrepareSubtitleTools: func(context.Context, string) error { return nil },
	})
	if err := cleanSvc.checkUpdates(t.Context()); err != nil {
		t.Fatal(err)
	}
	cleanMux := http.NewServeMux()
	cleanSvc.Register(cleanMux)
	wrongVer := httptest.NewRecorder()
	cleanMux.ServeHTTP(wrongVer, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/install", strings.NewReader(`{"version":"v9.9.9"}`)))
	if wrongVer.Code != http.StatusConflict {
		t.Fatalf("wrong version = %d %s, want 409", wrongVer.Code, wrongVer.Body.String())
	}
	first := httptest.NewRecorder()
	cleanMux.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/install", nil))
	if first.Code != http.StatusAccepted {
		t.Fatalf("first install = %d %s, want 202", first.Code, first.Body.String())
	}
	<-downloadStarted
	second := httptest.NewRecorder()
	cleanMux.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/api/v1/operations/updates/install", nil))
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), "already in progress") {
		t.Fatalf("concurrent install = %d %s, want 409 already in progress", second.Code, second.Body.String())
	}
}

func TestNativeSelfUpdateAndRestoreMutuallyExclusive(t *testing.T) {
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0", "native"
	arch := runtime.GOARCH
	targetVersion := "v0.2.0"
	archiveName := fmt.Sprintf("constellarr-%s-linux-%s.tar.gz", targetVersion, arch)
	archiveBytes := buildTestTarGz(t, validReleaseEntries(targetVersion, arch, "#!/bin/sh\necho v0.2.0\n"))
	checksums := fmt.Sprintf("%s  %s\n", sha256Hex(archiveBytes), archiveName)

	releaseDownload := make(chan struct{})
	downloadHit := make(chan struct{}, 1)
	var gateDownload atomic.Bool
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name": targetVersion, "body": "Notes", "html_url": server.URL + "/releases/tag/" + targetVersion,
				"assets": []map[string]any{
					{"name": "SHA256SUMS", "browser_download_url": server.URL + "/SHA256SUMS"},
					{"name": archiveName, "browser_download_url": server.URL + "/" + archiveName},
				},
			}})
		case "/SHA256SUMS":
			if gateDownload.Load() {
				select {
				case downloadHit <- struct{}{}:
				default:
				}
				<-releaseDownload
			}
			_, _ = w.Write([]byte(checksums))
		case "/" + archiveName:
			_, _ = w.Write(archiveBytes)
		}
	}))
	defer server.Close()

	// 1. Active restore blocks StartNativeUpdate with 409, and releases admission once done.
	quiesceEntered := make(chan struct{})
	quiesceRelease := make(chan struct{})
	appDir1 := setupNativeAppDir(t, "v0.1.0")
	svc1 := newTestService(t, testPool(t, true), Options{
		DataDir:              t.TempDir(),
		AllowLiveRestore:     true,
		MonitorInterval:      time.Hour,
		ReleasesURL:          server.URL + "/releases",
		AppDir:               appDir1,
		PrepareSubtitleTools: func(context.Context, string) error { return nil },
		Quiesce: func(context.Context) error {
			close(quiesceEntered)
			<-quiesceRelease
			return nil
		},
		Resume: func(context.Context) error { return nil },
	})
	if err := svc1.checkUpdates(t.Context()); err != nil {
		t.Fatal(err)
	}
	backup1, err := svc1.CreateBackup(t.Context(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	restoreDone := make(chan error, 1)
	go func() {
		_, err := svc1.Restore(context.Background(), backup1.ID, backup1.ID)
		restoreDone <- err
	}()
	<-quiesceEntered
	if err := svc1.StartNativeUpdate(t.Context(), targetVersion); !errors.Is(err, ErrConflict) {
		t.Fatalf("StartNativeUpdate during active restore = %v, want ErrConflict", err)
	}
	close(quiesceRelease)
	if err := <-restoreDone; err != nil {
		t.Fatalf("restore failed: %v", err)
	}

	// 2. Active update blocks Restore with 409 both while downloading AND after swapping through handoff.
	gateDownload.Store(true)
	appDir2 := setupNativeAppDir(t, "v0.1.0")
	svc2 := newTestService(t, testPool(t, true), Options{
		DataDir:              t.TempDir(),
		AllowLiveRestore:     true,
		MonitorInterval:      time.Hour,
		ReleasesURL:          server.URL + "/releases",
		AppDir:               appDir2,
		PrepareSubtitleTools: func(context.Context, string) error { return nil },
		Quiesce:              func(context.Context) error { return nil },
		Resume:               func(context.Context) error { return nil },
	})
	if err := svc2.checkUpdates(t.Context()); err != nil {
		t.Fatal(err)
	}
	backup2, err := svc2.CreateBackup(t.Context(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc2.StartNativeUpdate(t.Context(), targetVersion); err != nil {
		t.Fatalf("StartNativeUpdate: %v", err)
	}
	<-downloadHit
	if _, err := svc2.Restore(t.Context(), backup2.ID, backup2.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("Restore during downloading update = %v, want ErrConflict", err)
	}
	close(releaseDownload)
	status := waitForUpdateStage(t, svc2, updateStageRestarting, updateStageFailed)
	if status.Stage != updateStageRestarting {
		t.Fatalf("update status = %+v, want restarting", status)
	}
	if _, err := svc2.Restore(t.Context(), backup2.ID, backup2.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("Restore during update handoff = %v, want ErrConflict", err)
	}
}

func TestNativeSelfUpdateRejectsBrokenAssets(t *testing.T) {
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0", "native"
	arch := runtime.GOARCH
	targetVersion := "v0.2.0"
	archiveName := fmt.Sprintf("constellarr-%s-linux-%s.tar.gz", targetVersion, arch)
	root := fmt.Sprintf("constellarr-%s-linux-%s", targetVersion, arch)

	goodArchive := buildTestTarGz(t, validReleaseEntries(targetVersion, arch, "#!/bin/sh\necho v0.2.0\n"))
	traversalArchive := buildTestTarGz(t, append(validReleaseEntries(targetVersion, arch, "#!/bin/sh\necho v0.2.0\n"), tarEntry{
		name: root + "/../escaped.txt", body: "bad",
	}))
	symlinkEscapeArchive := buildTestTarGz(t, append(validReleaseEntries(targetVersion, arch, "#!/bin/sh\necho v0.2.0\n"), tarEntry{
		name: root + "/bin/escape", typeflag: tar.TypeSymlink, linkname: "../../../etc/passwd",
	}))
	symlinkChainArchive := buildTestTarGz(t, append(validReleaseEntries(targetVersion, arch, "#!/bin/sh\necho v0.2.0\n"),
		tarEntry{name: root + "/a", typeflag: tar.TypeDir},
		tarEntry{name: root + "/a/hop", typeflag: tar.TypeSymlink, linkname: ".."},
		tarEntry{name: root + "/b", typeflag: tar.TypeSymlink, linkname: "a/hop"},
		tarEntry{name: root + "/b/../outside.txt", body: "escaped"},
	))
	badBinaryArchive := buildTestTarGz(t, validReleaseEntries(targetVersion, arch, "#!/bin/sh\nexit 1\n"))
	wrongVersionBinaryArchive := buildTestTarGz(t, validReleaseEntries(targetVersion, arch, "#!/bin/sh\necho v0.1.0\n"))

	cases := []struct {
		name      string
		archive   []byte
		checksums string
		wantError string
	}{
		{
			name:      "bad checksum",
			archive:   goodArchive,
			checksums: strings.Repeat("0", 64) + "  " + archiveName + "\n",
			wantError: "checksum did not match",
		},
		{
			name:      "missing SHA256SUMS entry",
			archive:   goodArchive,
			checksums: sha256Hex(goodArchive) + "  constellarr-v0.2.0-linux-other.tar.gz\n",
			wantError: "does not include an entry",
		},
		{
			name:      "path traversal tarball",
			archive:   traversalArchive,
			checksums: sha256Hex(traversalArchive) + "  " + archiveName + "\n",
			wantError: "path traversal",
		},
		{
			name:      "escaping symlink tarball",
			archive:   symlinkEscapeArchive,
			checksums: sha256Hex(symlinkEscapeArchive) + "  " + archiveName + "\n",
			wantError: "unsupported link",
		},
		{
			name:      "symlink chain escape tarball",
			archive:   symlinkChainArchive,
			checksums: sha256Hex(symlinkChainArchive) + "  " + archiveName + "\n",
			wantError: "unsupported link",
		},
		{
			name:      "broken binary failing version check",
			archive:   badBinaryArchive,
			checksums: sha256Hex(badBinaryArchive) + "  " + archiveName + "\n",
			wantError: "version sanity check",
		},
		{
			name:      "binary reporting wrong target version",
			archive:   wrongVersionBinaryArchive,
			checksums: sha256Hex(wrongVersionBinaryArchive) + "  " + archiveName + "\n",
			wantError: "reported version",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/releases":
					_ = json.NewEncoder(w).Encode([]map[string]any{{
						"tag_name": targetVersion, "body": "Notes", "html_url": server.URL + "/releases/tag/" + targetVersion,
						"assets": []map[string]any{
							{"name": "SHA256SUMS", "browser_download_url": server.URL + "/SHA256SUMS"},
							{"name": archiveName, "browser_download_url": server.URL + "/" + archiveName},
						},
					}})
				case "/SHA256SUMS":
					_, _ = w.Write([]byte(tc.checksums))
				case "/" + archiveName:
					_, _ = w.Write(tc.archive)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			appDir := setupNativeAppDir(t, "v0.1.0")
			var restarted atomic.Bool
			svc := newTestService(t, testPool(t, true), Options{
				MonitorInterval:       time.Hour,
				ReleasesURL:           server.URL + "/releases",
				AppDir:                appDir,
				RequestProcessRestart: func() { restarted.Store(true) },
				PrepareSubtitleTools:  func(context.Context, string) error { return nil },
			})
			if err := svc.checkUpdates(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := svc.StartNativeUpdate(t.Context(), targetVersion); err != nil {
				t.Fatalf("StartNativeUpdate: %v", err)
			}
			status := waitForUpdateStage(t, svc, updateStageFailed, updateStageRestarting)
			if status.Stage != updateStageFailed || !strings.Contains(strings.ToLower(status.Message), strings.ToLower(tc.wantError)) {
				t.Fatalf("status = %+v, want failed containing %q", status, tc.wantError)
			}
			if restarted.Load() {
				t.Fatal("broken asset triggered a restart")
			}
			if svc.maintenance.Load() {
				t.Fatal("failed pre-swap update must release maintenance admission")
			}
			link, err := os.Readlink(filepath.Join(appDir, "current"))
			if err != nil || link != "releases/v0.1.0" {
				t.Fatalf("current symlink changed to %q (%v), want releases/v0.1.0", link, err)
			}
			if _, err := os.Stat(filepath.Join(appDir, "releases", "escaped.txt")); !os.IsNotExist(err) {
				t.Fatal("path traversal file escaped staging directory")
			}
			matches, _ := filepath.Glob(filepath.Join(appDir, "releases", ".download-*"))
			if len(matches) != 0 {
				t.Fatalf("leaked temp download files: %v", matches)
			}
		})
	}
}

func TestDownloadArchiveCleansTempFileOnFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial-body"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	defer server.Close()

	destDir := t.TempDir()
	if _, _, err := downloadArchive(t.Context(), server.Client(), server.URL+"/archive.tar.gz", destDir); err == nil {
		t.Fatal("expected interrupted download to fail")
	}
	entries, err := os.ReadDir(destDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("temp archive leaked after failed download: %d entries remain", len(entries))
	}
}

func TestValidateGitHubAssetURLs(t *testing.T) {
	svc := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, ReleasesURL: GitHubReleasesURL})
	good := "https://github.com/IvanPopov200/Constellarr/releases/download/v0.2.0/constellarr-v0.2.0-linux-amd64.tar.gz"
	if err := svc.validateInitialAssetURL(good, "v0.2.0", "constellarr-v0.2.0-linux-amd64.tar.gz"); err != nil {
		t.Fatalf("valid GitHub asset rejected: %v", err)
	}
	badInitial := []string{
		"https://github.com/OtherUser/Constellarr/releases/download/v0.2.0/constellarr-v0.2.0-linux-amd64.tar.gz",
		"https://github.com/IvanPopov200/Constellarr/releases/download/v0.1.0/constellarr-v0.2.0-linux-amd64.tar.gz",
		"https://github.com/IvanPopov200/Constellarr/releases/download/v0.2.0/other.tar.gz",
		"https://objects.githubusercontent.com/IvanPopov200/Constellarr/releases/download/v0.2.0/constellarr-v0.2.0-linux-amd64.tar.gz",
		"http://github.com/IvanPopov200/Constellarr/releases/download/v0.2.0/constellarr-v0.2.0-linux-amd64.tar.gz",
		good + "?extra=1",
	}
	for _, raw := range badInitial {
		if err := svc.validateInitialAssetURL(raw, "v0.2.0", "constellarr-v0.2.0-linux-amd64.tar.gz"); err == nil {
			t.Fatalf("expected invalid initial GitHub asset URL %q to be rejected", raw)
		}
	}
	if err := svc.validateRedirectAssetURL("https://objects.githubusercontent.com/github-production-release-asset/123"); err != nil {
		t.Fatalf("valid GitHub redirect rejected: %v", err)
	}
	if err := svc.validateRedirectAssetURL("https://evil.example/archive.tar.gz"); err == nil {
		t.Fatal("untrusted redirect host must be rejected")
	}
}

// Exercises the real packaging/linux/update-guard.sh rollback flow when a newly swapped binary fails to start.
func TestUpdateGuardRollsBackBrokenStartup(t *testing.T) {
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0", "native"

	guardPath, err := filepath.Abs("../../../packaging/linux/update-guard.sh")
	if err != nil {
		t.Fatal(err)
	}
	appDir := setupNativeAppDir(t, "v0.1.0", "v0.2.0")
	if err := swapCurrentSymlink(appDir, "releases/v0.2.0"); err != nil {
		t.Fatal(err)
	}
	pendingBody := formatKeyValues([][2]string{
		{"previous", "releases/v0.1.0"},
		{"target", "releases/v0.2.0"},
		{"from_version", "v0.1.0"},
		{"target_version", "v0.2.0"},
		{"backup_id", "20261207T231500Z-deadbeef"},
		{"started_at", time.Now().UTC().Format(time.RFC3339)},
	})
	if err := writeFileAtomic(filepath.Join(appDir, pendingUpdateFile), []byte(pendingBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(appDir, updateHandoffFile), []byte("75\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Step 1: old release exits 75 to hand off to v0.2.0; guard consumes handoff and leaves v0.2.0 active.
	cmd := exec.Command("/bin/sh", guardPath)
	cmd.Env = append(os.Environ(), "CONSTELLARR_APP_DIR="+appDir, "EXIT_CODE=exited", "EXIT_STATUS=75", "SERVICE_RESULT=success")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("handoff guard failed: %v (%s)", err, out)
	}
	if link, _ := os.Readlink(filepath.Join(appDir, "current")); link != "releases/v0.2.0" {
		t.Fatalf("after handoff current = %q, want releases/v0.2.0", link)
	}
	if _, err := os.Stat(filepath.Join(appDir, updateHandoffFile)); !os.IsNotExist(err) {
		t.Fatal("handoff file should be consumed")
	}

	// Step 2: v0.2.0 crashes on startup (exit 1) before confirming; guard rolls back to v0.1.0 and writes error report.
	cmd = exec.Command("/bin/sh", guardPath)
	cmd.Env = append(os.Environ(), "CONSTELLARR_APP_DIR="+appDir, "EXIT_CODE=exited", "EXIT_STATUS=1", "SERVICE_RESULT=exit-code")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("rollback guard failed: %v (%s)", err, out)
	}
	if link, _ := os.Readlink(filepath.Join(appDir, "current")); link != "releases/v0.1.0" {
		t.Fatalf("after rollback current = %q, want releases/v0.1.0", link)
	}
	if _, err := os.Stat(filepath.Join(appDir, "releases", "v0.2.0")); !os.IsNotExist(err) {
		t.Fatal("failed target release should be removed on rollback")
	}
	if _, err := os.Stat(filepath.Join(appDir, pendingUpdateFile)); !os.IsNotExist(err) {
		t.Fatal("pending marker should be removed on rollback")
	}

	// Step 3: restored v0.1.0 starts up and reports the rollback error and pre-update backup ID.
	svc := newTestService(t, testPool(t, true), Options{MonitorInterval: time.Hour, AppDir: appDir})
	if err := svc.ConfirmNativeUpdate(t.Context()); err != nil {
		t.Fatalf("ConfirmNativeUpdate: %v", err)
	}
	view := svc.updatesView(t.Context())
	if view.InstallStatus == nil || view.InstallStatus.Stage != updateStageFailed ||
		!strings.Contains(view.InstallStatus.Message, "rolled back") ||
		!strings.Contains(view.InstallStatus.Message, "20261207T231500Z-deadbeef") {
		t.Fatalf("rollback status = %+v", view.InstallStatus)
	}

	// Also verify a broken binary that exits 0 without confirming causes update-guard.sh to exit non-zero so systemd restarts.
	if err := os.MkdirAll(filepath.Join(appDir, "releases", "v0.2.1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapCurrentSymlink(appDir, "releases/v0.2.1"); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(appDir, pendingUpdateFile), []byte(strings.ReplaceAll(pendingBody, "v0.2.0", "v0.2.1")), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("/bin/sh", guardPath)
	cmd.Env = append(os.Environ(), "CONSTELLARR_APP_DIR="+appDir, "EXIT_CODE=exited", "EXIT_STATUS=0", "SERVICE_RESULT=success")
	if err := cmd.Run(); err == nil {
		t.Fatal("guard must exit non-zero when a broken binary exits 0 without confirming startup")
	}
	if link, _ := os.Readlink(filepath.Join(appDir, "current")); link != "releases/v0.1.0" {
		t.Fatalf("after exit-0 rollback current = %q, want releases/v0.1.0", link)
	}
}

func TestUpdateGuardRestoresDatabaseAfterSchemaBump(t *testing.T) {
	defer func(version, install string) { Version, Install = version, install }(Version, Install)
	Version, Install = "v0.1.0", "native"

	guardPath, err := filepath.Abs("../../../packaging/linux/update-guard.sh")
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	appDir := setupNativeAppDir(t, "v0.1.0", "v0.2.0")
	pool := testPool(t, true)
	dbPath := pool.Path()
	svc := newTestService(t, pool, Options{DataDir: dataDir, MonitorInterval: time.Hour, AppDir: appDir})

	backup, err := svc.createUpdateBackup(t.Context(), "v0.2.0")
	if err != nil {
		t.Fatalf("createUpdateBackup: %v", err)
	}
	origSchema := backup.SchemaVersion
	backupDBPath := filepath.Join(svc.backupDir(backup.ID), backupDatabaseName)

	// Simulate the failed v0.2.0 binary applying a newer schema migration before crashing.
	bumpedSchema := origSchema + 10
	if _, err := pool.Exec(t.Context(), `INSERT INTO schema_migrations (version) VALUES (?1)`, bumpedSchema); err != nil {
		t.Fatalf("bump schema: %v", err)
	}
	pool.Close()

	if err := swapCurrentSymlink(appDir, "releases/v0.2.0"); err != nil {
		t.Fatal(err)
	}
	pendingBody := formatKeyValues([][2]string{
		{"previous", "releases/v0.1.0"},
		{"target", "releases/v0.2.0"},
		{"from_version", "v0.1.0"},
		{"target_version", "v0.2.0"},
		{"backup_id", backup.ID},
		{"db_path", dbPath},
		{"backup_path", backupDBPath},
		{"schema_version", strconv.Itoa(origSchema)},
		{"started_at", time.Now().UTC().Format(time.RFC3339)},
	})
	if err := writeFileAtomic(filepath.Join(appDir, pendingUpdateFile), []byte(pendingBody), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("/bin/sh", guardPath)
	cmd.Env = append(os.Environ(), "CONSTELLARR_APP_DIR="+appDir, "EXIT_CODE=killed", "EXIT_STATUS=TERM", "SERVICE_RESULT=timeout")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-guard failed: %v (%s)", err, out)
	}

	reopened, err := db.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatalf("reopen restored db: %v", err)
	}
	defer reopened.Close()
	var gotSchema int
	if err := reopened.QueryRow(t.Context(), `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&gotSchema); err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	if gotSchema != origSchema {
		t.Fatalf("schema version after rollback = %d, want pre-update %d", gotSchema, origSchema)
	}

	restoredSvc := newTestService(t, reopened, Options{DataDir: dataDir, MonitorInterval: time.Hour, AppDir: appDir})
	if err := restoredSvc.ConfirmNativeUpdate(t.Context()); err != nil {
		t.Fatalf("ConfirmNativeUpdate: %v", err)
	}
	view := restoredSvc.updatesView(t.Context())
	if view.InstallStatus == nil || !strings.Contains(view.InstallStatus.Message, "timed out") || !strings.Contains(view.InstallStatus.Message, "restored automatically") {
		t.Fatalf("restored status = %+v, want timeout + automatic DB restore notice", view.InstallStatus)
	}

	// A corrupted backup checksum must fail Python restore and record db_restore_error instead of masking exit status.
	corruptDir := setupNativeAppDir(t, "v0.1.0", "v0.2.0")
	if err := swapCurrentSymlink(corruptDir, "releases/v0.2.0"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backupDBPath, []byte("corrupted-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Exec(t.Context(), `INSERT INTO schema_migrations (version) VALUES (?1)`, bumpedSchema); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(corruptDir, pendingUpdateFile), []byte(pendingBody), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd2 := exec.Command("/bin/sh", guardPath)
	cmd2.Env = append(os.Environ(), "CONSTELLARR_APP_DIR="+corruptDir, "EXIT_CODE=exited", "EXIT_STATUS=1", "SERVICE_RESULT=exit-code")
	if out, err := cmd2.CombinedOutput(); err != nil {
		t.Fatalf("update-guard on corrupt backup failed: %v (%s)", err, out)
	}
	lastErr, err := readKeyValues(filepath.Join(corruptDir, lastUpdateErrorFile))
	if err != nil || lastErr["db_restored"] != "false" || !strings.Contains(lastErr["db_restore_error"], "checksum mismatch") {
		t.Fatalf("corrupt backup .last-update-error = %+v (%v), want db_restored=false and checksum mismatch error", lastErr, err)
	}

	// validateStagedRelease must reject missing or blank VERSION files with a VERSION error.
	stagedNoVer := t.TempDir()
	if err := validateStagedRelease(t.Context(), stagedNoVer, "v0.2.0"); err == nil || !strings.Contains(err.Error(), "VERSION") {
		t.Fatalf("validateStagedRelease missing VERSION = %v, want VERSION error", err)
	}
	if err := os.WriteFile(filepath.Join(stagedNoVer, "VERSION"), []byte("   \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateStagedRelease(t.Context(), stagedNoVer, "v0.2.0"); err == nil || !strings.Contains(err.Error(), "VERSION") {
		t.Fatalf("validateStagedRelease blank VERSION = %v, want VERSION error", err)
	}
}

func TestDefaultPrepareSubtitleToolsLongPath(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	// Build a minimal offline ffsubsync wheel so defaultPrepareSubtitleTools exercises real pip console-script generation.
	wheelDir := t.TempDir()
	wheelPath := filepath.Join(wheelDir, "ffsubsync-0.5.1-py3-none-any.whl")
	writeMinimalWheel(t, wheelPath)

	longBase := filepath.Join(t.TempDir(), strings.Repeat("constellarr-long-install-path-", 5))
	if err := os.MkdirAll(longBase, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(longBase, "requirements-subtitles.txt"), []byte(wheelPath+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := defaultPrepareSubtitleTools(t.Context(), longBase); err != nil {
		t.Fatalf("defaultPrepareSubtitleTools under long path (%d bytes): %v", len(longBase), err)
	}
}

func writeMinimalWheel(t *testing.T, dest string) {
	t.Helper()
	file, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	entries := map[string]string{
		"ffsubsync.py":                               "def main():\n    print('ffsubsync 0.5.1')\n",
		"ffsubsync-0.5.1.dist-info/METADATA":         "Metadata-Version: 2.1\nName: ffsubsync\nVersion: 0.5.1\n",
		"ffsubsync-0.5.1.dist-info/WHEEL":            "Wheel-Version: 1.0\nGenerator: test\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		"ffsubsync-0.5.1.dist-info/entry_points.txt": "[console_scripts]\nffsubsync = ffsubsync:main\n",
		"ffsubsync-0.5.1.dist-info/RECORD":           "",
	}
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
