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
	var feedCalls atomic.Int32
	var limited atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "" {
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

	limited.Store(true)
	if _, err := service.UpdateSource(ctx, source.ID, input); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Feed(ctx); err == nil || !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("a rate-limited feed must report the failure, got %v", err)
	}
	stored, err := service.sourceByID(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	wait := time.Until(*stored.source.RSSRetryAt)
	if stored.failures != 1 || !strings.Contains(stored.source.RSSError, "429") || wait < 119*time.Minute || wait > 121*time.Minute {
		t.Fatalf("Retry-After must set the backoff: %+v failures=%d wait=%s", stored.source, stored.failures, wait)
	}
	calls := feedCalls.Load()
	if _, err := service.UpdateSource(ctx, source.ID, input); err != nil {
		t.Fatal(err)
	}
	if feed, err := service.Feed(ctx); err != nil || len(feed) != 0 || feedCalls.Load() != calls {
		t.Fatalf("a source in backoff must not be polled: %v %v calls=%d", feed, err, feedCalls.Load())
	}

	limited.Store(false)
	if _, err := pool.Exec(ctx, `UPDATE torrent_sources SET rss_retry_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateSource(ctx, source.ID, input); err != nil {
		t.Fatal(err)
	}
	if feed, err := service.Feed(ctx); err != nil || len(feed) != 2 {
		t.Fatalf("the source must recover after its backoff: %v %v", feed, err)
	}
	if recovered, err := service.sourceByID(ctx, source.ID); err != nil || recovered.failures != 0 || recovered.source.RSSRetryAt != nil || recovered.source.RSSError != "" {
		t.Fatalf("a successful poll must clear the backoff: %+v %v", recovered, err)
	}
	for failures, want := range map[int]time.Duration{1: 15 * time.Minute, 3: time.Hour, 9: 6 * time.Hour} {
		if got := feedDelay(failures, errors.New("offline")); got != want {
			t.Fatalf("feedDelay(%d) = %s, want %s", failures, got, want)
		}
	}
}
