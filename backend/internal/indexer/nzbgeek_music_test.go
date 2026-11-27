package indexer_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

const musicFeed = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/">
  <channel>
    <item>
      <title>Muse - Absolution (2003) [FLAC]</title>
      <guid>https://api.example/get/abc123</guid>
      <newznab:attr name="size" value="450000000"/>
      <newznab:attr name="artist" value="Muse"/>
      <newznab:attr name="album" value="Absolution"/>
      <newznab:attr name="year" value="2003"/>
      <newznab:attr name="category" value="3040"/>
    </item>
    <item>
      <title>Muse Absolution Live 2003 1080p</title>
      <guid>https://api.example/get/def456</guid>
      <newznab:attr name="category" value="2040"/>
    </item>
  </channel>
</rss>`

// Indexers without t=music answer with an error envelope, so the search repeats as t=search and drops non-audio items.
func TestSearchMusicFallsBackToPlainSearchAndReadsAudioAttributes(t *testing.T) {
	var requests []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Query())
		if r.URL.Query().Get("t") == "music" {
			fmt.Fprint(w, `<?xml version="1.0"?><error code="203" description="Function not available"/>`)
			return
		}
		fmt.Fprint(w, musicFeed)
	}))
	defer server.Close()

	releases, err := newTestClient(t, server).SearchMusic(context.Background(), "Muse", "Absolution", "Muse Absolution", 2003)
	if err != nil {
		t.Fatalf("SearchMusic: %v", err)
	}
	if len(releases) != 1 || releases[0].ID != "abc123" || releases[0].Artist != "Muse" || releases[0].Album != "Absolution" || releases[0].Year != 2003 {
		t.Fatalf("SearchMusic parsed %+v", releases)
	}
	if len(requests) != 2 || requests[1].Get("t") != "search" {
		t.Fatalf("requests = %v, want t=music then t=search", requests)
	}
	for key, want := range map[string]string{"cat": "3000", "q": "Muse Absolution", "artist": "Muse", "album": "Absolution", "year": "2003"} {
		if got := requests[1].Get(key); got != want {
			t.Fatalf("fallback %s = %q, want %q", key, got, want)
		}
	}
}
