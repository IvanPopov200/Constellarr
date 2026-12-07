package operations

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

const (
	// GitHubReleasesURL lists Constellarr releases, newest first, through the public API.
	GitHubReleasesURL   = "https://api.github.com/repos/IvanPopov200/Constellarr/releases?per_page=30"
	updateCheckInterval = 6 * time.Hour
	maxReleasesBody     = 4 << 20
	maxReleasePages     = 10
)

// manualStepHeading marks release notes that need an operator step before the update, such as an offline database conversion.
var manualStepHeading = regexp.MustCompile(`(?im)^ {0,3}#{1,6}[ \t]+manual step`)

// nextReleasePage finds the following page in GitHub's Link header.
var nextReleasePage = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// Release is one published GitHub release.
type Release struct {
	Version     string    `json:"version"`
	Name        string    `json:"name"`
	PublishedAt time.Time `json:"publishedAt"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	Prerelease  bool      `json:"prerelease"`
	ManualStep  bool      `json:"manualStep"`
}

// updateState caches the last answer; checks run every six hours or on demand, well within GitHub's 60 unauthenticated requests an hour.
type updateState struct {
	mu         sync.Mutex
	releases   []Release
	assets     map[string]map[string]string
	hasAssets  map[string]bool
	checkedAt  time.Time
	message    string
	retryAt    time.Time
	installing bool
	install    *updateInstallView
}

type updatesView struct {
	Channel         string             `json:"channel"`
	CurrentVersion  string             `json:"currentVersion"`
	Install         string             `json:"install"`
	Arch            string             `json:"arch"`
	Latest          *Release           `json:"latest,omitempty"`
	UpdateAvailable bool               `json:"updateAvailable"`
	ManualSteps     []Release          `json:"manualSteps,omitempty"`
	CheckedAt       *time.Time         `json:"checkedAt,omitempty"`
	Message         string             `json:"message,omitempty"`
	InstallStatus   *updateInstallView `json:"installStatus,omitempty"`
}

// defaultChannel follows the running build: pre-release and development builds follow nightly.
func defaultChannel() string {
	if semver.IsValid(Version) && semver.Prerelease(Version) == "" {
		return "stable"
	}
	return "nightly"
}

func (s *Service) updateChannel(ctx context.Context) string {
	var config struct{ Channel string }
	if raw, err := s.configData(ctx, "updates"); err == nil && raw != nil {
		_ = json.Unmarshal(raw, &config)
	}
	if config.Channel == "stable" || config.Channel == "nightly" {
		return config.Channel
	}
	return defaultChannel()
}

var errUntrustedReleaseOrigin = errors.New("untrusted release metadata origin")

func parseReleasesOrigin(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("invalid release URL")
	}
	switch parsed.Scheme {
	case "https":
		return parsed, nil
	case "http":
		if isLoopbackHost(strings.ToLower(parsed.Hostname())) {
			return parsed, nil
		}
	}
	return nil, errors.New("release metadata must use HTTPS")
}

func sameURLOrigin(a, b *url.URL) bool {
	return a != nil && b != nil && a.User == nil && b.User == nil && a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

func (s *Service) releasesHTTPClient(origin *url.URL) *http.Client {
	client := &http.Client{Timeout: 10 * time.Second}
	if s.options.HTTPClient != nil {
		client.Transport = s.options.HTTPClient.Transport
		if s.options.HTTPClient.Timeout > 0 {
			client.Timeout = s.options.HTTPClient.Timeout
		}
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if !sameURLOrigin(req.URL, origin) {
			return errUntrustedReleaseOrigin
		}
		return nil
	}
	return client
}

// checkUpdates asks GitHub for releases; a failure keeps the last answer and explains itself in the view.
func (s *Service) checkUpdates(ctx context.Context) error {
	u := &s.updates
	u.mu.Lock()
	retryAt := u.retryAt
	u.mu.Unlock()
	fail := func(message string) error {
		u.mu.Lock()
		u.checkedAt, u.message = time.Now(), message
		u.mu.Unlock()
		return errors.New(message)
	}
	const limited = "GitHub's rate limit for update checks was reached; Constellarr checks again after it resets."
	if time.Now().Before(retryAt) {
		return fail(limited)
	}
	origin, err := parseReleasesOrigin(s.options.ReleasesURL)
	if err != nil {
		return fail("The release address is invalid.")
	}
	client := s.releasesHTTPClient(origin)
	releases := []Release{}
	assets := map[string]map[string]string{}
	hasAssets := map[string]bool{}
	// Release builds read older pages until the running version appears, so a long-skipped release still shows its manual step.
	for page, next := 0, origin.String(); next != "" && page < maxReleasePages; page++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return fail("The release address is invalid.")
		}
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("User-Agent", "Constellarr")
		response, err := client.Do(request)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, errUntrustedReleaseOrigin) {
				return fail("GitHub redirected the update check to an untrusted host.")
			}
			return fail("GitHub could not be reached, so updates could not be checked. Constellarr will try again later.")
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, maxReleasesBody))
		response.Body.Close()
		switch {
		case response.StatusCode == http.StatusTooManyRequests || (response.StatusCode == http.StatusForbidden && response.Header.Get("X-RateLimit-Remaining") == "0"):
			reset, err := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset"), 10, 64)
			u.mu.Lock()
			u.retryAt = time.Unix(reset, 0)
			if err != nil || u.retryAt.Before(time.Now()) {
				u.retryAt = time.Now().Add(time.Hour)
			}
			u.mu.Unlock()
			return fail(limited)
		case response.StatusCode != http.StatusOK:
			return fail(fmt.Sprintf("GitHub answered the update check with HTTP %d.", response.StatusCode))
		}
		var found []struct {
			TagName     string    `json:"tag_name"`
			Name        string    `json:"name"`
			Body        string    `json:"body"`
			HTMLURL     string    `json:"html_url"`
			Draft       bool      `json:"draft"`
			Prerelease  bool      `json:"prerelease"`
			PublishedAt time.Time `json:"published_at"`
			Assets      []struct {
				Name               string `json:"name"`
				BrowserDownloadURL string `json:"browser_download_url"`
			} `json:"assets"`
		}
		if readErr != nil || json.Unmarshal(body, &found) != nil {
			return fail("GitHub's release list could not be read.")
		}
		for _, release := range found {
			if !release.Draft && semver.IsValid(release.TagName) {
				releases = append(releases, Release{Version: release.TagName, Name: release.Name, PublishedAt: release.PublishedAt,
					Notes: truncate(release.Body, 20000), URL: release.HTMLURL, Prerelease: release.Prerelease, ManualStep: manualStepHeading.MatchString(release.Body)})
				if release.Assets != nil {
					hasAssets[release.TagName] = true
					byName := map[string]string{}
					for _, asset := range release.Assets {
						if asset.Name != "" && asset.BrowserDownloadURL != "" {
							byName[asset.Name] = asset.BrowserDownloadURL
						}
					}
					assets[release.TagName] = byName
				}
			}
		}
		if Install == "" || slices.ContainsFunc(releases, func(release Release) bool { return release.Version == Version }) {
			break
		}
		next = ""
		if link := nextReleasePage.FindStringSubmatch(response.Header.Get("Link")); link != nil {
			nextURL, err := url.Parse(strings.TrimSpace(link[1]))
			if err != nil || !sameURLOrigin(nextURL, origin) {
				return fail("GitHub returned a release page on an untrusted host.")
			}
			next = nextURL.String()
		}
	}
	u.mu.Lock()
	u.releases, u.assets, u.hasAssets, u.checkedAt, u.message = releases, assets, hasAssets, time.Now(), ""
	u.mu.Unlock()
	return nil
}

func (u *updateState) selectReleasesLocked(channel string) (latest *Release, updateAvailable bool, manualSteps []Release) {
	for _, release := range u.releases {
		if (channel == "nightly" || !release.Prerelease) && (latest == nil || semver.Compare(release.Version, latest.Version) > 0) {
			copyRelease := release
			latest = &copyRelease
		}
	}
	// Source builds carry git describe versions that do not order against releases, so only release builds compare.
	updateAvailable = Install != "" && latest != nil && semver.IsValid(Version) && semver.Compare(latest.Version, Version) > 0
	// Any release being skipped over, on either channel, may carry a step the newest one assumes was done.
	for _, release := range u.releases {
		if updateAvailable && release.ManualStep && semver.Compare(release.Version, Version) > 0 && semver.Compare(release.Version, latest.Version) <= 0 {
			manualSteps = append(manualSteps, release)
		}
	}
	return latest, updateAvailable, manualSteps
}

func (s *Service) updatesView(ctx context.Context) updatesView {
	view := updatesView{Channel: s.updateChannel(ctx), CurrentVersion: Version, Install: cmp.Or(Install, "source"), Arch: runtime.GOARCH}
	u := &s.updates
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.checkedAt.IsZero() {
		checked := u.checkedAt
		view.CheckedAt = &checked
	}
	view.Message = u.message
	view.Latest, view.UpdateAvailable, view.ManualSteps = u.selectReleasesLocked(view.Channel)
	if u.install != nil {
		status := *u.install
		view.InstallStatus = &status
	}
	return view
}

func (s *Service) watchUpdates(ctx context.Context) {
	ticker := time.NewTicker(updateCheckInterval)
	defer ticker.Stop()
	for {
		s.pass(func(ctx context.Context) {
			_ = s.track("updates", "scheduled", func() error { return s.checkUpdates(ctx) })
		})
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) handleUpdates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updatesView(r.Context()))
}

// handleCheckUpdates checks now; a failed check still answers 200 with the explanation, since it is not an application error.
func (s *Service) handleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	_ = s.track("updates", "manual", func() error { return s.checkUpdates(r.Context()) })
	s.handleUpdates(w, r)
}

func (s *Service) handleSaveUpdateConfig(w http.ResponseWriter, r *http.Request) {
	input, err := decodeJSON[struct {
		Channel string `json:"channel"`
	}](w, r, maxSmallBody)
	if err != nil {
		s.respondError(w, err)
		return
	}
	if input.Channel != "stable" && input.Channel != "nightly" {
		s.respondError(w, InvalidError("the update channel must be stable or nightly"))
		return
	}
	body, _ := json.Marshal(input)
	if err := s.saveConfigData(r.Context(), "updates", body); err != nil {
		s.respondError(w, err)
		return
	}
	s.handleUpdates(w, r)
}
