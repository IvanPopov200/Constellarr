package operations

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
)

const (
	updateStageIdle        = "idle"
	updateStageDownloading = "downloading"
	updateStageVerifying   = "verifying"
	updateStageUnpacking   = "unpacking"
	updateStageBackingUp   = "backing_up"
	updateStageSwitching   = "switching"
	updateStageRestarting  = "restarting"
	updateStageCompleted   = "completed"
	updateStageFailed      = "failed"

	defaultAppDir          = "/opt/constellarr"
	pendingUpdateFile      = ".pending-update"
	updateHandoffFile      = ".update-handoff"
	lastUpdateErrorFile    = ".last-update-error"
	githubReleaseRepoPath  = "/IvanPopov200/Constellarr"
	maxChecksumsBytes      = 1 << 20
	maxReleaseArchiveBytes = 512 << 20
	maxExtractedBytes      = 1 << 30
	maxExtractedFiles      = 20000
	updateDownloadTimeout  = 15 * time.Minute
	updateValidateTimeout  = 5 * time.Second
	updateRestartDelay     = 250 * time.Millisecond
)

type updateInstallView struct {
	Stage         string     `json:"stage"`
	TargetVersion string     `json:"targetVersion,omitempty"`
	FromVersion   string     `json:"fromVersion,omitempty"`
	BackupID      string     `json:"backupId,omitempty"`
	Message       string     `json:"message,omitempty"`
	StartedAt     *time.Time `json:"startedAt,omitempty"`
	FinishedAt    *time.Time `json:"finishedAt,omitempty"`
}

type installUpdateInput struct {
	Version string `json:"version"`
}

type nativeUpdatePlan struct {
	fromVersion   string
	targetVersion string
	archiveName   string
	archiveStem   string
	archiveURL    string
	checksumsURL  string
	appDir        string
	previousRel   string
	startedAt     time.Time
}

func (s *Service) handleInstallUpdate(w http.ResponseWriter, r *http.Request) {
	var input installUpdateInput
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(http.MaxBytesReader(w, r.Body, maxSmallBody), maxSmallBody+1))
		if err != nil {
			s.respondError(w, InvalidError("invalid request body"))
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&input); err != nil {
				s.respondError(w, InvalidError("invalid request body"))
				return
			}
			if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
				s.respondError(w, InvalidError("send one JSON object"))
				return
			}
		}
	}
	if err := s.StartNativeUpdate(r.Context(), strings.TrimSpace(input.Version)); err != nil {
		s.respondError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.updatesView(r.Context()))
}

// StartNativeUpdate validates admission and launches a background self-update on a native Linux install.
func (s *Service) StartNativeUpdate(ctx context.Context, requestedVersion string) error {
	if Install != "native" {
		if Install == "docker" {
			return ConflictError("Docker installations cannot update themselves; update the image with Docker Compose instead")
		}
		return ConflictError("source builds cannot update themselves; update from source instead")
	}
	channel := s.updateChannel(ctx)

	u := &s.updates
	u.mu.Lock()
	if u.installing {
		u.mu.Unlock()
		return ConflictError("an update is already in progress")
	}
	latest, available, manualSteps := u.selectReleasesLocked(channel)
	if !available || latest == nil {
		u.mu.Unlock()
		return ConflictError("no newer release is available on this channel")
	}
	if requestedVersion != "" && requestedVersion != latest.Version {
		u.mu.Unlock()
		return ConflictError("release " + requestedVersion + " is not the latest checked release on this channel; check for updates again")
	}
	if latest.ManualStep || len(manualSteps) > 0 {
		u.mu.Unlock()
		return ConflictError("this update includes a release with a manual step and cannot be installed automatically")
	}
	archiveName, archiveStem, archiveURL, checksumsURL, err := s.resolveReleaseAssetsLocked(latest)
	if err != nil {
		u.mu.Unlock()
		return err
	}
	if err := s.validateInitialAssetURL(checksumsURL, latest.Version, "SHA256SUMS"); err != nil {
		u.mu.Unlock()
		return err
	}
	if err := s.validateInitialAssetURL(archiveURL, latest.Version, archiveName); err != nil {
		u.mu.Unlock()
		return err
	}
	appDir := s.options.AppDir
	previousRel, err := preflightAppDir(appDir)
	if err != nil {
		u.mu.Unlock()
		return err
	}
	if err := s.acquireMaintenance(maintenanceUpdate); err != nil {
		u.mu.Unlock()
		return err
	}
	now := time.Now().UTC()
	status := &updateInstallView{
		Stage: updateStageDownloading, TargetVersion: latest.Version, FromVersion: Version,
		Message: "Downloading release archive and checksums…", StartedAt: &now,
	}
	u.installing = true
	u.install = status
	u.mu.Unlock()

	_ = os.Remove(filepath.Join(appDir, lastUpdateErrorFile))
	publishUpdateStatus(*status)

	plan := nativeUpdatePlan{
		fromVersion: Version, targetVersion: latest.Version,
		archiveName: archiveName, archiveStem: archiveStem,
		archiveURL: archiveURL, checksumsURL: checksumsURL,
		appDir: appDir, previousRel: previousRel, startedAt: now,
	}
	go s.runNativeUpdate(plan)
	return nil
}

func (s *Service) resolveReleaseAssetsLocked(latest *Release) (archiveName, archiveStem, archiveURL, checksumsURL string, err error) {
	archiveStem = fmt.Sprintf("constellarr-%s-linux-%s", latest.Version, runtime.GOARCH)
	archiveName = archiveStem + ".tar.gz"
	if !s.updates.hasAssets[latest.Version] {
		return "", "", "", "", ConflictError("this release does not include downloadable Linux " + runtime.GOARCH + " assets")
	}
	byName := s.updates.assets[latest.Version]
	archiveURL = byName[archiveName]
	checksumsURL = byName["SHA256SUMS"]
	if archiveURL == "" || checksumsURL == "" {
		return "", "", "", "", ConflictError("this release does not include a Linux " + runtime.GOARCH + " archive and SHA256SUMS")
	}
	return archiveName, archiveStem, archiveURL, checksumsURL, nil
}

func (s *Service) validateInitialAssetURL(raw, tag, assetName string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return ConflictError("the release asset URL is not valid")
	}
	releasesURL, err := parseReleasesOrigin(s.options.ReleasesURL)
	if err != nil {
		return ConflictError("the configured release source URL is not valid")
	}
	if s.options.ReleasesURL == GitHubReleasesURL || strings.EqualFold(releasesURL.Hostname(), "api.github.com") {
		expectedPath := githubReleaseRepoPath + "/releases/download/" + tag + "/" + assetName
		if parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, "github.com") ||
			parsed.RawQuery != "" || parsed.Fragment != "" ||
			parsed.Path != expectedPath || parsed.EscapedPath() != expectedPath {
			return ConflictError("the release asset URL does not match the expected GitHub release asset")
		}
		return nil
	}
	if !sameURLOrigin(parsed, releasesURL) {
		return ConflictError("the release asset URL does not match the trusted release host")
	}
	return nil
}

func (s *Service) validateRedirectAssetURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return ConflictError("the release asset URL is not valid")
	}
	releasesURL, err := parseReleasesOrigin(s.options.ReleasesURL)
	if err != nil {
		return ConflictError("the configured release source URL is not valid")
	}
	if s.options.ReleasesURL == GitHubReleasesURL || strings.EqualFold(releasesURL.Hostname(), "api.github.com") {
		if parsed.Scheme != "https" || !isTrustedGitHubHost(strings.ToLower(parsed.Hostname())) {
			return ConflictError("the release asset URL does not point to a trusted HTTPS GitHub host")
		}
		return nil
	}
	if !sameURLOrigin(parsed, releasesURL) {
		return ConflictError("the release asset URL does not match the trusted release host")
	}
	return nil
}

func isTrustedGitHubHost(host string) bool {
	switch host {
	case "github.com", "api.github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com", "github-releases.githubusercontent.com":
		return true
	}
	return false
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func preflightAppDir(appDir string) (previousRel string, err error) {
	releasesDir := filepath.Join(appDir, "releases")
	if err := checkWritableDir(appDir); err != nil {
		return "", ConflictError("Constellarr cannot write to its install directory; run the new release's install.sh once to enable in-app updates")
	}
	if err := checkWritableDir(releasesDir); err != nil {
		return "", ConflictError("Constellarr cannot write to its releases directory; run the new release's install.sh once to enable in-app updates")
	}
	target, err := os.Readlink(filepath.Join(appDir, "current"))
	if err != nil || !validReleaseRel(target) {
		return "", ConflictError("this installation does not have a managed current release symlink; update using install.sh")
	}
	info, err := os.Stat(filepath.Join(appDir, target))
	if err != nil || !info.IsDir() {
		return "", ConflictError("the active release directory could not be verified; update using install.sh")
	}
	return target, nil
}

func checkWritableDir(dir string) error {
	probe, err := os.CreateTemp(dir, ".write-check-*")
	if err != nil {
		return err
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

func validReleaseRel(rel string) bool {
	if !strings.HasPrefix(rel, "releases/") {
		return false
	}
	rest := strings.TrimPrefix(rel, "releases/")
	return rest != "" && rest != "." && rest != ".." && !strings.ContainsAny(rest, `/\`)
}

func (s *Service) setUpdateStage(stage, targetVersion, fromVersion, backupID, message string, startedAt time.Time, done bool) {
	now := time.Now().UTC()
	status := updateInstallView{
		Stage: stage, TargetVersion: targetVersion, FromVersion: fromVersion,
		BackupID: backupID, Message: message, StartedAt: &startedAt,
	}
	if done {
		status.FinishedAt = &now
	}
	s.updates.mu.Lock()
	if done {
		s.updates.installing = false
	}
	s.updates.install = &status
	s.updates.mu.Unlock()
	publishUpdateStatus(status)
}

func publishUpdateStatus(status updateInstallView) {
	events.PublishUpdate(events.Update{
		Stage: status.Stage, TargetVersion: status.TargetVersion, FromVersion: status.FromVersion,
		BackupID: status.BackupID, Message: status.Message,
	})
}

func (s *Service) runNativeUpdate(plan nativeUpdatePlan) {
	baseCtx := s.runCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, updateDownloadTimeout)
	defer cancel()

	committed := false
	released := false
	releaseMaint := func() {
		if !released {
			released = true
			s.releaseMaintenance()
		}
	}
	// Hold maintenance through process handoff once swapped; only pre-swap aborts release it.
	defer func() {
		if !committed {
			releaseMaint()
		}
	}()

	var (
		backupID    string
		archiveTemp string
		stagedDir   string
	)
	cleanupWork := func() {
		if archiveTemp != "" {
			_ = os.Remove(archiveTemp)
			archiveTemp = ""
		}
		if !committed && stagedDir != "" {
			_ = os.RemoveAll(stagedDir)
			stagedDir = ""
		}
	}
	defer cleanupWork()

	fail := func(message string) {
		s.logger.Warn("operations: native self-update failed", "target", plan.targetVersion, "error", message)
		// Remove temporary files before reporting failure so callers never observe leftover downloads.
		cleanupWork()
		releaseMaint()
		s.setUpdateStage(updateStageFailed, plan.targetVersion, plan.fromVersion, backupID, message, plan.startedAt, true)
		evCtx, evCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer evCancel()
		_ = s.insertEvent(evCtx, Event{
			Kind: KindUpdate, Severity: severityWarning, Source: "updates",
			Message: "Update to " + plan.targetVersion + " failed: " + message, Ref: plan.targetVersion,
		})
	}

	client := s.updateDownloadClient()
	checksums, err := downloadChecksums(ctx, client, plan.checksumsURL)
	if err != nil {
		fail(err.Error())
		return
	}
	releasesDir := filepath.Join(plan.appDir, "releases")
	var actualSum string
	archiveTemp, actualSum, err = downloadArchive(ctx, client, plan.archiveURL, releasesDir)
	if err != nil {
		fail(err.Error())
		return
	}

	s.setUpdateStage(updateStageVerifying, plan.targetVersion, plan.fromVersion, "", "Verifying SHA-256 checksum…", plan.startedAt, false)
	expectedSum, err := parseSHA256Sums(checksums, plan.archiveName)
	if err != nil {
		fail(err.Error())
		return
	}
	if subtle.ConstantTimeCompare([]byte(actualSum), []byte(expectedSum)) != 1 {
		fail("The downloaded archive checksum did not match SHA256SUMS.")
		return
	}

	s.setUpdateStage(updateStageUnpacking, plan.targetVersion, plan.fromVersion, "", "Unpacking release and preparing tools…", plan.startedAt, false)
	var targetRel string
	stagedDir, targetRel, err = allocateStageDir(releasesDir, plan.targetVersion)
	if err != nil {
		fail("Could not prepare the staging directory for " + plan.targetVersion + ".")
		return
	}
	if err := unpackReleaseArchive(archiveTemp, stagedDir, plan.archiveStem); err != nil {
		fail(err.Error())
		return
	}
	_ = os.Remove(archiveTemp)
	archiveTemp = ""

	if err := validateStagedRelease(ctx, stagedDir, plan.targetVersion); err != nil {
		fail(err.Error())
		return
	}
	prepare := s.options.PrepareSubtitleTools
	if prepare == nil {
		prepare = defaultPrepareSubtitleTools
	}
	if err := prepare(ctx, stagedDir); err != nil {
		fail(err.Error())
		return
	}

	s.setUpdateStage(updateStageBackingUp, plan.targetVersion, plan.fromVersion, "", "Creating pre-update rollback backup…", plan.startedAt, false)
	backup, err := s.createUpdateBackup(ctx, plan.targetVersion)
	if err != nil {
		fail("Pre-update backup failed; the running version was left untouched (" + strings.TrimPrefix(err.Error(), "operations: ") + ").")
		return
	}
	backupID = backup.ID

	s.setUpdateStage(updateStageSwitching, plan.targetVersion, plan.fromVersion, backupID, "Switching to "+plan.targetVersion+"…", plan.startedAt, false)
	pendingPath := filepath.Join(plan.appDir, pendingUpdateFile)
	handoffPath := filepath.Join(plan.appDir, updateHandoffFile)
	pendingBody := formatKeyValues([][2]string{
		{"previous", plan.previousRel},
		{"target", targetRel},
		{"from_version", plan.fromVersion},
		{"target_version", plan.targetVersion},
		{"backup_id", backupID},
		{"db_path", s.databasePath},
		{"backup_path", filepath.Join(s.backupDir(backupID), backupDatabaseName)},
		{"schema_version", strconv.Itoa(backup.SchemaVersion)},
		{"started_at", plan.startedAt.Format(time.RFC3339)},
	})
	if err := writeFileAtomic(pendingPath, []byte(pendingBody), 0o644); err != nil {
		fail("Could not record the pending update state before switching.")
		return
	}
	if err := writeFileAtomic(handoffPath, []byte("75\n"), 0o644); err != nil {
		_ = os.Remove(pendingPath)
		fail("Could not record the restart handoff marker before switching.")
		return
	}
	if err := swapCurrentSymlink(plan.appDir, targetRel); err != nil {
		_ = os.Remove(pendingPath)
		_ = os.Remove(handoffPath)
		fail("Could not switch the active release symlink to " + plan.targetVersion + ".")
		return
	}
	committed = true

	s.setUpdateStage(updateStageRestarting, plan.targetVersion, plan.fromVersion, backupID, "Restarting Constellarr into "+plan.targetVersion+"…", plan.startedAt, false)
	evCtx, evCancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = s.insertEvent(evCtx, Event{
		Kind: KindUpdate, Severity: severityInfo, Source: "updates",
		Message: "Switched to " + plan.targetVersion + " (rollback backup " + backupID + "); restarting.", Ref: plan.targetVersion,
	})
	evCancel()

	if s.options.RequestProcessRestart != nil {
		// Give open event streams a moment to flush the restarting stage before shutdown disconnects them.
		time.Sleep(updateRestartDelay)
		s.options.RequestProcessRestart()
	}
}

func (s *Service) updateDownloadClient() *http.Client {
	transport := http.DefaultTransport
	if s.options.HTTPClient != nil && s.options.HTTPClient.Transport != nil {
		transport = s.options.HTTPClient.Transport
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return s.validateRedirectAssetURL(req.URL.String())
		},
	}
}

func downloadChecksums(ctx context.Context, client *http.Client, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", errors.New("Could not prepare the SHA256SUMS download request.")
	}
	req.Header.Set("User-Agent", "Constellarr")
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("Could not download SHA256SUMS from the release server.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Downloading SHA256SUMS returned HTTP %d.", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumsBytes+1))
	if err != nil {
		return "", errors.New("Could not read SHA256SUMS.")
	}
	if len(body) > maxChecksumsBytes {
		return "", errors.New("SHA256SUMS exceeded the maximum allowed size.")
	}
	return string(body), nil
}

func downloadArchive(ctx context.Context, client *http.Client, rawURL, destDir string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", errors.New("Could not prepare the release archive download request.")
	}
	req.Header.Set("User-Agent", "Constellarr")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", errors.New("Could not download the release archive.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("Downloading the release archive returned HTTP %d.", resp.StatusCode)
	}
	file, err := os.CreateTemp(destDir, ".download-*.tar.gz")
	if err != nil {
		return "", "", errors.New("Could not create a temporary file for the release archive.")
	}
	tempFile := file.Name()
	cleanup := true
	defer func() {
		_ = file.Close()
		if cleanup {
			_ = os.Remove(tempFile)
		}
	}()
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, maxReleaseArchiveBytes+1))
	if err != nil {
		return "", "", errors.New("The release archive download was interrupted.")
	}
	if written > maxReleaseArchiveBytes {
		return "", "", errors.New("The release archive exceeded the maximum allowed size.")
	}
	if err := file.Close(); err != nil {
		return "", "", errors.New("Could not finish writing the release archive.")
	}
	cleanup = false
	return tempFile, hex.EncodeToString(hash.Sum(nil)), nil
}

func parseSHA256Sums(content, archiveName string) (string, error) {
	var found string
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if name != archiveName {
			continue
		}
		if len(sum) != 64 {
			return "", errors.New("SHA256SUMS contains an invalid checksum for " + archiveName + ".")
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return "", errors.New("SHA256SUMS contains an invalid checksum for " + archiveName + ".")
		}
		if found != "" && found != sum {
			return "", errors.New("SHA256SUMS contains conflicting entries for " + archiveName + ".")
		}
		found = sum
	}
	if found == "" {
		return "", errors.New("SHA256SUMS does not include an entry for " + archiveName + ".")
	}
	return found, nil
}

func allocateStageDir(releasesDir, version string) (stagedDir, rel string, err error) {
	candidate := filepath.Join(releasesDir, version)
	if err := os.Mkdir(candidate, 0o755); err == nil {
		return candidate, "releases/" + version, nil
	} else if !errors.Is(err, os.ErrExist) {
		return "", "", err
	}
	dir, err := os.MkdirTemp(releasesDir, version+".*")
	if err != nil {
		return "", "", err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return dir, "releases/" + filepath.Base(dir), nil
}

func unpackReleaseArchive(archivePath, stagedDir, expectedRoot string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return errors.New("Could not open the downloaded release archive.")
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return errors.New("The release archive is not a valid gzip file.")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	root, err := os.OpenRoot(stagedDir)
	if err != nil {
		return errors.New("Could not open the release staging directory.")
	}
	defer root.Close()

	prefix := expectedRoot + "/"
	var totalBytes int64
	var fileCount int
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errors.New("The release archive is corrupt and could not be unpacked.")
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName || hdr.Typeflag == tar.TypeGNULongLink {
			continue
		}
		rel, skip, err := safeArchiveEntryPath(hdr.Name, expectedRoot, prefix)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		fileCount++
		if fileCount > maxExtractedFiles {
			return errors.New("The release archive contains too many entries.")
		}
		mode := os.FileMode(hdr.Mode) & 0o777
		switch hdr.Typeflag {
		case tar.TypeDir:
			if mode == 0 {
				mode = 0o755
			}
			if err := root.MkdirAll(rel, mode|0o700); err != nil {
				return errors.New("Could not create a directory while unpacking the release archive.")
			}
		case tar.TypeReg:
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o755); err != nil {
					return errors.New("Could not prepare a folder while unpacking the release archive.")
				}
			}
			if hdr.Size < 0 || totalBytes+hdr.Size > maxExtractedBytes {
				return errors.New("The unpacked release archive exceeded the maximum allowed size.")
			}
			if mode == 0 {
				mode = 0o644
			}
			out, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
			if err != nil {
				return errors.New("Could not write a file while unpacking the release archive.")
			}
			written, copyErr := io.Copy(out, io.LimitReader(tr, maxExtractedBytes-totalBytes+1))
			closeErr := out.Close()
			if copyErr != nil || closeErr != nil {
				return errors.New("Could not extract a file from the release archive.")
			}
			totalBytes += written
			if totalBytes > maxExtractedBytes {
				return errors.New("The unpacked release archive exceeded the maximum allowed size.")
			}
		case tar.TypeSymlink, tar.TypeLink:
			return errors.New("The release archive contains an unsupported link entry.")
		default:
			return errors.New("The release archive contains an unsupported entry type.")
		}
	}
	if fileCount == 0 {
		return errors.New("The release archive did not contain any release files.")
	}
	return nil
}

func safeArchiveEntryPath(raw, expectedRoot, prefix string) (rel string, skip bool, err error) {
	if raw == "" || strings.ContainsRune(raw, 0) || strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, '\\') {
		return "", false, errors.New("The release archive contains an unsafe path.")
	}
	// Reject raw dot-dot segments before Clean can collapse them.
	for segment := range strings.SplitSeq(raw, "/") {
		if segment == ".." {
			return "", false, errors.New("The release archive contains a path traversal entry.")
		}
	}
	trimmed := strings.TrimPrefix(raw, "./")
	if trimmed == expectedRoot || trimmed == expectedRoot+"/" {
		return "", true, nil
	}
	if !strings.HasPrefix(trimmed, prefix) {
		return "", false, errors.New("The release archive contains entries outside " + expectedRoot + ".")
	}
	clean := filepath.Clean(strings.TrimPrefix(trimmed, prefix))
	if clean == "." {
		return "", true, nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") || filepath.IsAbs(clean) {
		return "", false, errors.New("The release archive contains an unsafe path.")
	}
	return clean, false, nil
}

func validateStagedRelease(ctx context.Context, stagedDir, targetVersion string) error {
	if rawArch, err := os.ReadFile(filepath.Join(stagedDir, "ARCH")); err == nil {
		if arch := strings.TrimSpace(string(rawArch)); arch != "" && arch != runtime.GOARCH {
			return fmt.Errorf("The release archive is for %s, but this server is %s.", arch, runtime.GOARCH)
		}
	}
	rawVersion, err := os.ReadFile(filepath.Join(stagedDir, "VERSION"))
	if err != nil {
		return errors.New("The release archive is missing its VERSION file.")
	}
	if ver := strings.TrimSpace(string(rawVersion)); ver != targetVersion {
		return fmt.Errorf("The release archive VERSION file reports %q instead of %s.", ver, targetVersion)
	}
	binPath := filepath.Join(stagedDir, "bin", "constellarr")
	info, err := os.Lstat(binPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return errors.New("The unpacked release is missing an executable bin/constellarr binary.")
	}
	checkCtx, cancel := context.WithTimeout(ctx, updateValidateTimeout)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, binPath, "-version")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + stagedDir}
	output, err := cmd.Output()
	if err != nil {
		return errors.New("The unpacked constellarr binary failed its version sanity check.")
	}
	gotVersion := strings.TrimSpace(string(output))
	if gotVersion != targetVersion {
		return fmt.Errorf("The unpacked constellarr binary reported version %q instead of %s.", gotVersion, targetVersion)
	}
	return nil
}

func defaultPrepareSubtitleTools(ctx context.Context, stagedDir string) error {
	stagedReqPath := filepath.Join(stagedDir, "requirements-subtitles.txt")
	if _, err := os.Stat(stagedReqPath); err != nil {
		return errors.New("The unpacked release is missing requirements-subtitles.txt.")
	}
	venvDir := filepath.Join(stagedDir, "subtitle-tools")
	if out, err := exec.CommandContext(ctx, "python3", "-m", "venv", venvDir).CombinedOutput(); err != nil {
		return fmt.Errorf("Could not create the subtitle-tools Python environment: %s", truncate(string(out), 160))
	}
	venvPython := filepath.Join(venvDir, "bin", "python3")
	if out, err := exec.CommandContext(ctx, venvPython, "-m", "pip", "install", "-q", "--disable-pip-version-check", "--no-cache-dir", "-r", stagedReqPath).CombinedOutput(); err != nil {
		return fmt.Errorf("Could not install subtitle-tools dependencies: %s", truncate(string(out), 160))
	}
	return verifyFFSubsync(ctx, venvDir)
}

func verifyFFSubsync(ctx context.Context, venvDir string) error {
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, filepath.Join(venvDir, "bin", "ffsubsync"), "--version")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("The staged subtitle-tools environment failed verification: %s", truncate(string(out), 160))
	}
	return nil
}

func swapCurrentSymlink(appDir, targetRel string) error {
	tempLink := filepath.Join(appDir, "current.new")
	_ = os.Remove(tempLink)
	if err := os.Symlink(targetRel, tempLink); err != nil {
		return err
	}
	if err := os.Rename(tempLink, filepath.Join(appDir, "current")); err != nil {
		_ = os.Remove(tempLink)
		return err
	}
	return nil
}

func writeFileAtomic(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func formatKeyValues(pairs [][2]string) string {
	var b strings.Builder
	for _, pair := range pairs {
		value := strings.ReplaceAll(pair[1], "\n", " ")
		value = strings.ReplaceAll(value, "\r", " ")
		b.WriteString(pair[0])
		b.WriteByte('=')
		b.WriteString(value)
		b.WriteByte('\n')
	}
	return b.String()
}

func readKeyValues(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), "=")
		if ok {
			values[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return values, nil
}

// ConfirmNativeUpdate verifies the running version against any pending update marker, prunes older releases, runs readiness callbacks, and clears the marker last.
func (s *Service) ConfirmNativeUpdate(ctx context.Context, onReady ...func() error) error {
	notify := func() error {
		for _, fn := range onReady {
			if fn != nil {
				if err := fn(); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if Install != "native" {
		return notify()
	}
	appDir := s.options.AppDir
	pendingPath := filepath.Join(appDir, pendingUpdateFile)
	if values, err := readKeyValues(pendingPath); err == nil {
		currentRel, _ := os.Readlink(filepath.Join(appDir, "current"))
		previousRel := values["previous"]
		targetRel := values["target"]
		fromVersion := values["from_version"]
		targetVersion := values["target_version"]
		backupID := values["backup_id"]
		startedAt, _ := time.Parse(time.RFC3339, values["started_at"])
		if startedAt.IsZero() {
			startedAt = time.Now().UTC()
		}

		if targetVersion == "" || Version != targetVersion {
			message := fmt.Sprintf("Update to %s did not activate; Constellarr %s started instead.", firstNonEmpty(targetVersion, "unknown version"), Version)
			s.setUpdateStage(updateStageFailed, targetVersion, fromVersion, backupID, message, startedAt, true)
			s.logger.Warn("operations: native self-update version mismatch", "expected", targetVersion, "running", Version)
			evCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_ = s.insertEvent(evCtx, Event{
				Kind: KindUpdate, Severity: severityWarning, Source: "updates",
				Message: message, Ref: firstNonEmpty(targetVersion, Version),
			})
			return errors.New(message)
		}

		// Notify readiness before clearing the marker or recording completion so a timeout or notify failure rolls back without stale completion events.
		if err := notify(); err != nil {
			return err
		}
		if err := os.Remove(pendingPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("clear pending update marker: %w", err)
		}
		_ = os.Remove(filepath.Join(appDir, updateHandoffFile))
		_ = os.Remove(filepath.Join(appDir, lastUpdateErrorFile))

		if validReleaseRel(currentRel) {
			pruneOldReleases(appDir, currentRel, previousRel)
		} else if validReleaseRel(targetRel) {
			pruneOldReleases(appDir, targetRel, previousRel)
		}

		message := "Updated Constellarr to " + targetVersion + "."
		if fromVersion != "" {
			message = "Updated Constellarr from " + fromVersion + " to " + targetVersion + "."
		}
		s.setUpdateStage(updateStageCompleted, targetVersion, fromVersion, backupID, message, startedAt, true)
		s.logger.Info("operations: native self-update confirmed", "from", fromVersion, "to", targetVersion, "backup", backupID)
		evCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = s.insertEvent(evCtx, Event{
			Kind: KindUpdate, Severity: severityInfo, Source: "updates",
			Message: message, Ref: targetVersion,
		})
		return nil
	}
	if status := s.loadLastUpdateError(); status != nil {
		evCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ref := "rollback-" + status.TargetVersion
		if status.FinishedAt != nil {
			ref += "-" + status.FinishedAt.UTC().Format("20060102T150405Z")
		}
		var exists bool
		_ = s.pool.QueryRow(evCtx, `SELECT EXISTS (SELECT 1 FROM operations_events WHERE kind = ?1 AND ref = ?2)`, KindUpdate, ref).Scan(&exists)
		if !exists {
			_ = s.insertEvent(evCtx, Event{
				Kind: KindUpdate, Severity: severityWarning, Source: "updates",
				Message: status.Message, Ref: ref,
			})
		}
	}
	return notify()
}

func (s *Service) loadLastUpdateError() *updateInstallView {
	if Install != "native" {
		return nil
	}
	values, err := readKeyValues(filepath.Join(s.options.AppDir, lastUpdateErrorFile))
	if err != nil {
		return nil
	}
	targetVersion := values["target_version"]
	fromVersion := values["from_version"]
	backupID := values["backup_id"]
	exitCode := values["exit_code"]
	exitStatus := values["exit_status"]
	serviceResult := values["service_result"]
	dbRestored := values["db_restored"]
	dbRestoreError := values["db_restore_error"]
	reason := "failed to start"
	switch {
	case serviceResult == "timeout":
		reason = "timed out before becoming ready"
	case exitCode == "exited" && exitStatus != "":
		reason = "exited with status " + exitStatus + " before becoming ready"
	case exitCode == "killed" || exitCode == "dumped":
		reason = "terminated (" + exitStatus + ") before becoming ready"
	case serviceResult != "" && serviceResult != "success":
		reason = "failed (" + serviceResult + ") before becoming ready"
	}
	message := fmt.Sprintf("Update to %s %s; Constellarr automatically rolled back to %s.",
		targetVersion, reason, firstNonEmpty(fromVersion, Version))
	switch {
	case dbRestored == "true":
		message += " The database schema had changed during the failed startup, so pre-update backup " + backupID + " was restored automatically."
	case dbRestoreError != "":
		message += " Automatic database rollback failed (" + dbRestoreError + "); restore backup " + backupID + " manually from Settings → Backups."
	case backupID != "":
		message += " Pre-update backup: " + backupID + "."
	}
	status := updateInstallView{
		Stage: updateStageFailed, TargetVersion: targetVersion, FromVersion: fromVersion,
		BackupID: backupID, Message: message,
	}
	if occurred, err := time.Parse(time.RFC3339, values["occurred_at"]); err == nil {
		status.FinishedAt = &occurred
	}
	s.updates.mu.Lock()
	if !s.updates.installing {
		s.updates.install = &status
	}
	s.updates.mu.Unlock()
	return &status
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func pruneOldReleases(appDir, currentRel, previousRel string) {
	releasesDir := filepath.Join(appDir, "releases")
	entries, err := os.ReadDir(releasesDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		rel := "releases/" + name
		if rel == currentRel || rel == previousRel {
			continue
		}
		_ = os.RemoveAll(filepath.Join(releasesDir, name))
	}
}
