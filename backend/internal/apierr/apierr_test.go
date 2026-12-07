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

func TestReasonHidesPathsAndCredentials(t *testing.T) {
	for _, test := range []struct{ in, want string }{
		{"usenet: create download dir: mkdir /srv/media/downloads/job-1: permission denied", "usenet: create download dir: mkdir …: permission denied"},
		{"open \"C:\\Media\\Movie.mkv\": access is denied", "open \"…\": access is denied"},
		{"fetch https://user:secret@indexer.example/api?apikey=k3y failed\nretrying", "fetch https://indexer.example failed retrying"},
		{"/data/only/a/path", "The download or import failed; its history has the details"},
		{"", "The download or import failed; its history has the details"},
	} {
		if got := Reason(test.in); got != test.want {
			t.Errorf("Reason(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}
