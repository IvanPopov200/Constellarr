package apierr

import (
	"errors"
	"fmt"
	"testing"
)

func TestMessageReadsAsOneSentence(t *testing.T) {
	invalid := errors.New("migration: invalid request")
	notConfigured := errors.New("no subtitle provider is configured")
	movieInvalid := errors.New("invalid movie request")
	for _, test := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: radarr requires an API key: %w", invalid, invalid), "Radarr requires an API key"},
		{fmt.Errorf("%w: provider %q is not configured", notConfigured, "opensubtitles"), `Provider "opensubtitles" is not configured`},
		{fmt.Errorf("discovery: an upstream provider failed: %w: quality profile does not exist", movieInvalid), "An upstream provider failed: quality profile does not exist"},
		{movieInvalid, "Invalid movie request"},
		{errors.New("downloads: fetch NZB: indexer nzb: HTTP status 500"), "Fetch NZB: indexer nzb: HTTP status 500"},
		{errors.Join(errors.New("A: indexer search: request limit reached"), errors.New("B: indexer search: API error 100")), "A: indexer search: request limit reached\nB: indexer search: API error 100"},
	} {
		if got := Message(test.err, invalid, notConfigured, movieInvalid); got != test.want {
			t.Errorf("Message(%q) = %q, want %q", test.err, got, test.want)
		}
	}
}

func TestFailureReasonExposesOnlyFixedSentences(t *testing.T) {
	for _, test := range []struct{ status, stored, want string }{
		{"import-failed", "movies: the download contains no movie video", "The download contains no movie video"},
		{"failed", "usenet: create download dir: mkdir /srv/Vault/Private Album/job-1: permission denied", "The download failed; the history has the details"},
		{"import-failed", `open \\nas\media\Private Album\cover.png: access is denied`, "The import failed; the history has the details"},
		{"failed", "Vault/Private Album/cover.png: no such file or directory", "The download failed; the history has the details"},
		{"import-failed", "movies: the download contains no movie video in /srv/Vault/Private Album", "The import failed; the history has the details"},
		{"failed", "", "The download failed; the history has the details"},
		{"failed", "Usenet source is not configured", "Usenet source is not configured"},
		{"failed", "archive is incomplete or damaged and could not be extracted", "Archive is incomplete or damaged and could not be extracted"},
		{"failed", "download has 12 missing segment(s) and PAR2 recovery could not repair the payload: PAR2 recovery data is unreadable",
			"Download has 12 missing segment(s) and PAR2 recovery could not repair the payload: PAR2 recovery data is unreadable"},
		{"failed", "download has 3 missing segment(s) and PAR2 recovery could not repair the payload: PAR2 repair failed (exit code 2): /srv/Vault/a.rar damaged",
			"The download failed; the history has the details"},
		{"failed", "usenet: news.example.net: authentication failed (check the username and password)", "The download failed; the history has the details"},
	} {
		if got := FailureReason(test.status, test.stored); got != test.want {
			t.Errorf("FailureReason(%q, %q) = %q, want %q", test.status, test.stored, got, test.want)
		}
	}
}
