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
