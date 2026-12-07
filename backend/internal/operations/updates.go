package operations

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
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

// updateState caches the last answer and its ETag; conditional requests answered 304 do not count against GitHub's rate limit.
type updateState struct {
	mu        sync.Mutex
	etag      string
	releases  []Release
	checkedAt time.Time
	message   string
	retryAt   time.Time
}

type updatesView struct {
	Channel         string     `json:"channel"`
	CurrentVersion  string     `json:"currentVersion"`
	Install         string     `json:"install"`
	Latest          *Release   `json:"latest,omitempty"`
	UpdateAvailable bool       `json:"updateAvailable"`
	ManualSteps     []Release  `json:"manualSteps,omitempty"`
	CheckedAt       *time.Time `json:"checkedAt,omitempty"`
	Message         string     `json:"message,omitempty"`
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

// checkUpdates asks GitHub for releases; a failure keeps the last answer and explains itself in the view.
func (s *Service) checkUpdates(ctx context.Context) error {
	u := &s.updates
	u.mu.Lock()
	etag, retryAt := u.etag, u.retryAt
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
	releases, firstETag := []Release{}, ""
	// Older pages are read only until the running version appears, so a long-skipped release still shows its manual step.
	for page, next := 0, s.options.ReleasesURL; next != "" && page < maxReleasePages && !reaches(releases, Version); page++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return fail("The release address is invalid.")
		}
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("User-Agent", "Constellarr")
		if page == 0 && etag != "" {
			request.Header.Set("If-None-Match", etag)
		}
		response, err := s.options.HTTPClient.Do(request)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fail("GitHub could not be reached, so updates could not be checked. Constellarr will try again later.")
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, maxReleasesBody))
		response.Body.Close()
		switch {
		case response.StatusCode == http.StatusNotModified:
			u.mu.Lock()
			u.checkedAt, u.message = time.Now(), ""
			u.mu.Unlock()
			return nil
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
		}
		if readErr != nil || json.Unmarshal(body, &found) != nil {
			return fail("GitHub's release list could not be read.")
		}
		for _, release := range found {
			if !release.Draft && semver.IsValid(release.TagName) {
				releases = append(releases, Release{Version: release.TagName, Name: release.Name, PublishedAt: release.PublishedAt,
					Notes: truncate(release.Body, 20000), URL: release.HTMLURL, Prerelease: release.Prerelease, ManualStep: manualStepHeading.MatchString(release.Body)})
			}
		}
		if page == 0 {
			firstETag = response.Header.Get("ETag")
		}
		next = ""
		if link := nextReleasePage.FindStringSubmatch(response.Header.Get("Link")); link != nil {
			next = link[1]
		}
	}
	u.mu.Lock()
	u.etag, u.releases, u.checkedAt, u.message = firstETag, releases, time.Now(), ""
	u.mu.Unlock()
	return nil
}

// reaches reports whether the list already includes the running version or an older one; source builds never page further.
func reaches(releases []Release, version string) bool {
	return !semver.IsValid(version) || slices.ContainsFunc(releases, func(release Release) bool { return semver.Compare(release.Version, version) <= 0 })
}

func (s *Service) updatesView(ctx context.Context) updatesView {
	view := updatesView{Channel: s.updateChannel(ctx), CurrentVersion: Version, Install: cmp.Or(Install, "source")}
	u := &s.updates
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.checkedAt.IsZero() {
		checked := u.checkedAt
		view.CheckedAt = &checked
	}
	view.Message = u.message
	for _, release := range u.releases {
		if (view.Channel == "nightly" || !release.Prerelease) && (view.Latest == nil || semver.Compare(release.Version, view.Latest.Version) > 0) {
			latest := release
			view.Latest = &latest
		}
	}
	// Source builds carry git describe versions that do not order against releases, so only release builds compare.
	view.UpdateAvailable = Install != "" && view.Latest != nil && semver.IsValid(Version) && semver.Compare(view.Latest.Version, Version) > 0
	// Any release being skipped over, on either channel, may carry a step the newest one assumes was done.
	for _, release := range u.releases {
		if view.UpdateAvailable && release.ManualStep && semver.Compare(release.Version, Version) > 0 && semver.Compare(release.Version, view.Latest.Version) <= 0 {
			view.ManualSteps = append(view.ManualSteps, release)
		}
	}
	return view
}

func (s *Service) watchUpdates(ctx context.Context) {
	ticker := time.NewTicker(updateCheckInterval)
	defer ticker.Stop()
	for {
		_ = s.track("updates", "scheduled", func() error { return s.checkUpdates(ctx) })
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
