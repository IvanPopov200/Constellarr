package operations

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		PrepareSubtitleTools:  func(context.Context, string, string) error { return nil },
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
	if _, err := os.Stat(filepath.Join(appDir, pendingUpdateFile)); err != nil {
		t.Fatalf("pending update marker missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, updateHandoffFile)); err != nil {
		t.Fatalf("handoff marker missing: %v", err)
	}
	backups, err := svc.ListBackups(t.Context())
	if err != nil || len(backups) != 1 || backups[0].ID != status.BackupID || backups[0].Origin != "rollback" {
		t.Fatalf("backups = %+v (%v), want one rollback backup %s", backups, err, status.BackupID)
	}

	// Simulate the restarted v0.2.0 process confirming startup.
	Version = "v0.2.0"
	nextSvc := newTestService(t, pool, Options{
		DataDir:         dataDir,
		MonitorInterval: time.Hour,
		ReleasesURL:     server.URL + "/releases",
		AppDir:          appDir,
	})
	nextSvc.ConfirmNativeUpdate(t.Context())

	if _, err := os.Stat(filepath.Join(appDir, pendingUpdateFile)); !os.IsNotExist(err) {
		t.Fatalf("pending update marker still exists after confirm: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "releases", "v0.0.9")); !os.IsNotExist(err) {
		t.Fatalf("older release v0.0.9 should have been pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "releases", "v0.1.0")); err != nil {
		t.Fatalf("previous release v0.1.0 should remain for rollback: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, updateGuardFile)); err != nil {
		t.Fatalf("top-level update-guard.sh missing after confirm: %v", err)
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

	// Concurrent update must be refused with 409, and unchecked version must be refused.
	cleanSvc := newTestService(t, testPool(t, true), Options{
		MonitorInterval:      time.Hour,
		ReleasesURL:          server.URL + "/clean",
		AppDir:               appDir,
		PrepareSubtitleTools: func(context.Context, string, string) error { return nil },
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
	badBinaryArchive := buildTestTarGz(t, validReleaseEntries(targetVersion, arch, "#!/bin/sh\nexit 1\n"))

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
			wantError: "symlink escaping",
		},
		{
			name:      "broken binary failing version check",
			archive:   badBinaryArchive,
			checksums: sha256Hex(badBinaryArchive) + "  " + archiveName + "\n",
			wantError: "version sanity check",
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
				PrepareSubtitleTools:  func(context.Context, string, string) error { return nil },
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
			link, err := os.Readlink(filepath.Join(appDir, "current"))
			if err != nil || link != "releases/v0.1.0" {
				t.Fatalf("current symlink changed to %q (%v), want releases/v0.1.0", link, err)
			}
			if _, err := os.Stat(filepath.Join(appDir, "releases", "escaped.txt")); !os.IsNotExist(err) {
				t.Fatal("path traversal file escaped staging directory")
			}
		})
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
	svc.ConfirmNativeUpdate(t.Context())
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

func TestRewriteVenvShebang(t *testing.T) {
	in := []byte("#!/opt/constellarr/releases/v0.1.0/subtitle-tools/bin/python3\nimport sys\n")
	got := string(rewriteVenvShebang(in, "/opt/constellarr/releases/v0.2.0/subtitle-tools/bin/python3"))
	want := "#!/opt/constellarr/releases/v0.2.0/subtitle-tools/bin/python3\nimport sys\n"
	if got != want {
		t.Fatalf("rewriteVenvShebang = %q, want %q", got, want)
	}
	other := []byte("#!/bin/sh\necho hi\n")
	if string(rewriteVenvShebang(other, "/opt/constellarr/releases/v0.2.0/subtitle-tools/bin/python3")) != string(other) {
		t.Fatal("non-venv shebang was modified")
	}
}
