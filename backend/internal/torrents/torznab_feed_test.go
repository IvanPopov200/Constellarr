package torrents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const seederFeed = `<?xml version="1.0"?><rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>
<item><title>Dead Film 2021</title><guid>dead</guid><link>magnet:?xt=urn:btih:1111111111111111111111111111111111111111</link><torznab:attr name="seeders" value="0"/></item>
<item><title>Seeded Film 2021</title><guid>seeded</guid><link>magnet:?xt=urn:btih:2222222222222222222222222222222222222222</link><torznab:attr name="seeders" value="4"/></item>
<item><title>Uncounted Film 2021</title><guid>uncounted</guid><link>magnet:?xt=urn:btih:3333333333333333333333333333333333333333</link></item>
</channel></rss>`

func TestTorznabFeedFiltersSeedersAndBacksOffPerSource(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	var feedCalls, searchCalls atomic.Int32
	var limited atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "" {
			searchCalls.Add(1)
		} else {
			feedCalls.Add(1)
			if limited.Load() {
				w.Header().Set("Retry-After", "7200")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
		}
		fmt.Fprint(w, seederFeed)
	}))
	t.Cleanup(server.Close)
	input := SourceInput{Name: "Feed", URL: server.URL + "/api", Enabled: true, MinSeeders: new(2)}
	source, err := service.CreateSource(ctx, input)
	if err != nil {
		t.Fatal(err)
	}

	titles := func(results []SearchResult) string {
		names := []string{}
		for _, result := range results {
			names = append(names, result.Title)
		}
		return strings.Join(names, ", ")
	}
	feed, err := service.Feed(ctx)
	if err != nil || titles(feed) != "Seeded Film 2021, Uncounted Film 2021" {
		t.Fatalf("the feed must drop results below the minimum seeders: %q, %v", titles(feed), err)
	}
	if _, err := service.Feed(ctx); err != nil || feedCalls.Load() != 1 {
		t.Fatalf("a repeated poll within the refresh window must reuse the feed, calls=%d %v", feedCalls.Load(), err)
	}
	manual, err := service.Search(ctx, "film", "")
	if err != nil || len(manual.Results) != 3 {
		t.Fatalf("manual searches show every result: %+v, %v", manual, err)
	}
	automatic, err := service.MediaSearch(ctx, "film")
	if err != nil || titles(automatic.Results) != "Seeded Film 2021, Uncounted Film 2021" {
		t.Fatalf("media searches apply the minimum seeders: %q, %v", titles(automatic.Results), err)
	}

	// Moving the last poll back past the refresh window makes the next poll ask the source again.
	expire := func() {
		service.feedMu.Lock()
		service.feed.at = service.feed.at.Add(-feedRefresh)
		service.feedMu.Unlock()
	}
	limited.Store(true)
	expire()
	if _, err := service.Feed(ctx); err == nil || !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("a rate-limited feed must report the failure, got %v", err)
	}
	stored, err := service.sourceByID(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	retryAt := *stored.source.RSSRetryAt
	wait := time.Until(retryAt)
	if stored.failures != 1 || !strings.Contains(stored.source.RSSError, "429") || wait < 119*time.Minute || wait > 121*time.Minute {
		t.Fatalf("Retry-After must set the backoff: %+v failures=%d wait=%s", stored.source, stored.failures, wait)
	}

	// A source save and searches leave the backoff alone; automatic searches also wait for a rate-limited source.
	calls, searches := feedCalls.Load(), searchCalls.Load()
	if _, err := service.UpdateSource(ctx, source.ID, input); err != nil {
		t.Fatal(err)
	}
	if automatic, err := service.MediaSearch(ctx, "film"); err != nil || len(automatic.Results) != 0 || searchCalls.Load() != searches {
		t.Fatalf("media searches must skip a rate-limited source: %+v %v", automatic, err)
	}
	if manual, err := service.Search(ctx, "film", ""); err != nil || len(manual.Results) != 3 {
		t.Fatalf("a manual search still reaches the source: %+v %v", manual, err)
	}
	if feed, err := service.Feed(ctx); err != nil || len(feed) != 0 || feedCalls.Load() != calls {
		t.Fatalf("a source in backoff must not be polled: %v %v calls=%d", feed, err, feedCalls.Load())
	}
	if kept, err := service.sourceByID(ctx, source.ID); err != nil || kept.failures != 1 || !kept.source.RSSRetryAt.Equal(retryAt) {
		t.Fatalf("the backoff changed without a poll: %+v %v", kept, err)
	}

	limited.Store(false)
	if _, err := pool.Exec(ctx, `UPDATE torrent_sources SET rss_retry_at = strftime('%Y-%m-%d %H:%M:%f000', 'now', '-1 seconds')`); err != nil {
		t.Fatal(err)
	}
	expire()
	if feed, err := service.Feed(ctx); err != nil || len(feed) != 2 {
		t.Fatalf("the source must recover after its backoff: %v %v", feed, err)
	}
	if recovered, err := service.sourceByID(ctx, source.ID); err != nil || recovered.failures != 0 || recovered.source.RSSRetryAt != nil || recovered.source.RSSError != "" {
		t.Fatalf("a successful poll must clear the backoff: %+v %v", recovered, err)
	}
	reported := torznabError([]byte(`<?xml version="1.0"?><error code="500" description="Request limit reached for key-123"/>`), "key-123")
	if reported.Error() != "the source reported: Request limit reached for [redacted]" {
		t.Fatalf("Torznab error documents must be explained without the key: %v", reported)
	}
	for failures, want := range map[int]time.Duration{1: 15 * time.Minute, 3: time.Hour, 9: 6 * time.Hour} {
		if got := feedDelay(failures, errors.New("offline")); got != want {
			t.Fatalf("feedDelay(%d) = %s, want %s", failures, got, want)
		}
	}
}
