package subtitles

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const jimakuSRT = "1\n00:00:01,000 --> 00:00:02,000\nこんにちは、世界。\n"

// jimakuLongName is an invented Japanese file name whose percent-encoded form far exceeds the file ID limit.
var jimakuLongName = "番組名 第05話 " + strings.Repeat("とても長いファイル名", 12) + ".srt"

// jimakuFixtures serves an invented Jimaku API below /api and its files below /entry, recording each request with
// the Authorization header it carried.
func jimakuFixtures(t *testing.T, site func() string, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	busy := 0
	entry := func(id int, name, english string, anime, movie, unverified bool) map[string]any {
		return map[string]any{"id": id, "name": name, "english_name": english, "japanese_name": nil, "last_modified": "2024-01-01T00:00:00Z",
			"flags": map[string]any{"anime": anime, "movie": movie, "unverified": unverified, "adult": false, "external": false}}
	}
	entries := map[string][]map[string]any{
		"Show Name true": {entry(11, "Show Name", "", true, false, true), entry(12, "Show Name Next", "", true, false, false),
			entry(13, "Show Name", "", true, true, false), entry(10, "Shou Neimu", "Show Name", true, false, false)},
		"Show Name false":   {entry(14, "Show Name Live", "", false, false, false)},
		"Show Name 2 true":  {entry(10, "Shou Neimu", "Show Name", true, false, false), entry(21, "Shou Neimu 2", "Show Name Season 2", true, false, false)},
		"Show Name 2 false": {},
		"Film true":         {entry(30, "Film", "", true, true, false)},
		"Film false":        {entry(31, "Other Film", "", false, true, false)},
		"Twin true":         {entry(40, "Twin", "", true, false, false)},
		"Twin false":        {entry(41, "Twin", "", false, false, false)},
		"Live Drama true":   {},
		"Live Drama false":  {entry(50, "Live Drama", "", false, false, false)},
		"Naruto true":       {entry(1, "Naruto", "", true, false, false)},
		"Not Here 2 true":   {entry(60, "Not Here", "", true, false, false)},
		"Not Here 2 false":  {},
		"Show Name 3 true":  {},
		"Show Name 3 false": {},
	}
	file := func(id int, name string, size int) map[string]any {
		return map[string]any{"name": name, "size": size, "last_modified": "2024-01-01T00:00:00Z",
			"url": site() + "/entry/" + strconv.Itoa(id) + "/download/" + url.PathEscape(name)}
	}
	files := func(id int, episode string) []map[string]any {
		switch id {
		case 10:
			listed := []map[string]any{
				file(10, "Show Name - 05 1080p WEB-DL H264-Grp.ass", 900), file(10, "Show.Name.S01E05.WEB-DL.ja.srt", 900),
				file(10, "[CR] Show Name - 05 [CC].srt", 900), file(10, "Show Name - 05.en.srt", 900), file(10, "Show Name - 05 [JPSC].ass", 900),
				file(10, "Show.Name.S01E05 [JPSC].ass", 900), file(10, "Show.Name.S01E05.en[cc].srt", 900), file(10, "Show Name - 05.fr.srt", 900),
				file(10, "[WhisperAI] Show Name - 05.srt", 900), file(10, "Show.Name.S02E05.srt", 900), file(10, "Show Name - 15.srt", 900),
				file(10, "Show Name - 05.7z", 900), file(10, "Show Name - 05 tiny.srt", 100), file(11, "Show Name - 05 elsewhere.srt", 900),
				file(10, "Show Name (BD 1080p 5.1ch).srt", 900), file(10, "Show Name - 05.zip", 900), file(10, "Show Name BD.zip", 900),
				file(10, "Show Name - 05 DDP5.1 1080p.srt", 900), file(10, "Show.Name.E05.DDP.5.1.CR.srt", 900), file(10, jimakuLongName, 900),
			}
			if episode == "" {
				listed = append(listed, file(10, "Show Name - 05 moved.srt", 900), file(10, "Show Name - 05 gone.srt", 900),
					file(10, "Show Name - 05 page.srt", 900))
			}
			return listed
		case 21:
			return []map[string]any{file(21, "Shou Neimu 2 - 05.ass", 900), file(21, "Show Name S2 - 05 WEB.srt", 900),
				file(21, "Show Name - 17.srt", 900), file(21, "Show Name S01E05.srt", 900), file(21, "Shou Neimu 2 - 2.srt", 900)}
		case 30:
			return []map[string]any{file(30, "Film (2020) [BD 1080p].srt", 900), file(30, "Film (1999).srt", 900), file(30, "Film.srt", 900),
				file(30, "Film.2020.Directors.Cut.srt", 900)}
		case 50:
			return []map[string]any{file(50, "Live.Drama.S01E02.srt", 900)}
		}
		return nil
	}
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.Host+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		query := r.URL.Query()
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("Authorization") != "test-key" {
			w.Header().Set("X-Ratelimit-Remaining", "24")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"code": 401, "error": "secret detail " + r.Header.Get("Authorization")})
			return
		}
		writeJSON := func(value any) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(value)
		}
		switch {
		case r.URL.Path == "/api/entries/search" && query.Get("query") == "Busy":
			if busy++; busy > 1 {
				writeJSON([]any{})
				return
			}
			w.Header().Set("X-Ratelimit-Reset-After", "0.02")
			w.WriteHeader(http.StatusTooManyRequests)
		case r.URL.Path == "/api/entries/search" && query.Get("query") == "Slow":
			w.Header().Set("X-Ratelimit-Reset-After", "3600.5")
			w.WriteHeader(http.StatusTooManyRequests)
		case r.URL.Path == "/api/entries/search":
			list, ok := entries[query.Get("query")+" "+query.Get("anime")]
			if !ok {
				t.Errorf("unexpected search %s", r.URL.RawQuery)
			}
			writeJSON(list)
		case strings.HasPrefix(r.URL.Path, "/api/entries/") && strings.HasSuffix(r.URL.Path, "/files"):
			id := atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/entries/"), "/files"))
			if listed := files(id, query.Get("episode")); listed != nil {
				writeJSON(listed)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/entry/10/download/Show Name - 05.zip":
			var buf bytes.Buffer
			archive := zip.NewWriter(&buf)
			member, _ := archive.Create("Show Name - 05.ass")
			member.Write([]byte(animeToshoASS))
			archive.Close()
			w.Write(buf.Bytes())
		case r.URL.Path == "/entry/10/download/Show Name - 05 moved.srt":
			http.Redirect(w, r, "/entry/10/download/Show Name - 05 1080p WEB-DL H264-Grp.ass", http.StatusFound)
		case r.URL.Path == "/entry/10/download/Show Name - 05 page.srt":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>Sign in</html>"))
		case strings.HasPrefix(r.URL.Path, "/entry/") && !strings.Contains(r.URL.Path, "gone"):
			w.Header().Set("Content-Type", "application/octet-stream")
			if strings.HasSuffix(r.URL.Path, ".ass") {
				w.Write([]byte(animeToshoASS))
				return
			}
			w.Write([]byte(jimakuSRT))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestJimaku(t *testing.T, requests *[]string, key string) (*jimaku, string) {
	t.Helper()
	fastLimiters(t)
	var server *httptest.Server
	server = httptest.NewServer(jimakuFixtures(t, func() string { return server.URL }, requests))
	t.Cleanup(server.Close)
	provider, err := newJimaku(Provider{ID: "jimaku", Name: "Jimaku", Type: providerTypeJimaku, Settings: map[string]string{"endpoint": server.URL + "/api", "apiKey": key}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider, server.URL
}

func TestJimakuOffersOnlyJapaneseFilesForTheOneEntryAndEpisode(t *testing.T) {
	var requests []string
	provider, site := newTestJimaku(t, &requests, "test-key")
	host := strings.TrimPrefix(site, "http://")
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 5, Languages: []string{"ja"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Result{}
	for _, result := range results {
		got[result.FileName] = result
	}
	release, captions, unnumbered, archive, long := got["Show Name - 05 1080p WEB-DL H264-Grp.ass"], got["[CR] Show Name - 05 [CC].srt"], got["Show Name (BD 1080p 5.1ch).srt"], got["Show Name - 05.zip"], got[jimakuLongName]
	// Other languages, machine transcriptions, other seasons and episodes, 7z, tiny, foreign-linked and unconfirmed
	// archive files are not offered; a name without an episode number waits for a person.
	if len(results) != 8 || release.Language != "ja" || release.Format != "ass" || release.MatchedBy != matchID || release.verifiedOnly ||
		release.FileID != jimakuFileID(10, release.FileName) || !captions.HI || captions.MatchedBy != matchID ||
		unnumbered.MatchedBy != matchTitle || !unnumbered.verifiedOnly || archive.Format != "" || archive.MatchedBy != matchID ||
		long.MatchedBy != matchID || len(long.FileID) > 64 || got["Show.Name.S01E05.WEB-DL.ja.srt"].MatchedBy != matchID ||
		got["Show Name - 05 DDP5.1 1080p.srt"].MatchedBy != matchID || got["Show.Name.E05.DDP.5.1.CR.srt"].MatchedBy != matchID {
		t.Fatalf("results = %+v", results)
	}
	// Both anime and live-action searches run, then one episode listing; every API request has the raw key.
	want := []string{host + "/api/entries/search?anime=true&query=Show+Name test-key", host + "/api/entries/search?anime=false&query=Show+Name test-key",
		host + "/api/entries/10/files?episode=5 test-key"}
	if !slices.Equal(requests, want) {
		t.Fatalf("requests = %v", requests)
	}

	// A later season needs an entry naming it, and its files must not name another season or an absolute number.
	results, err = provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 5, Languages: []string{"ja"}})
	if err != nil || len(results) != 2 || results[0].FileName != "Shou Neimu 2 - 05.ass" || results[0].MatchedBy != matchID ||
		results[1].FileName != "Show Name S2 - 05 WEB.srt" || results[1].MatchedBy != matchID {
		t.Fatalf("season 2 results = %+v, %v", results, err)
	}
	// A movie file naming another year is skipped, one without a year or with another cut waits for a person.
	results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en", "ja"}})
	if err != nil || len(results) != 3 || results[0].FileName != "Film (2020) [BD 1080p].srt" || results[0].MatchedBy != matchID ||
		results[1].FileName != "Film.srt" || results[1].MatchedBy != matchTitle || results[2].MatchedBy != matchTitle {
		t.Fatalf("movie results = %+v, %v", results, err)
	}
	// Live action is found when no anime entry matches.
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Live Drama", Season: 1, Episode: 2, Languages: []string{"ja"}}); err != nil || len(results) != 1 || results[0].MatchedBy != matchID {
		t.Fatalf("live action results = %+v, %v", results, err)
	}
	// A title in both anime and live action, a season without its own entry, and other languages find nothing.
	requests = nil
	for _, query := range []SearchQuery{
		{Type: KindEpisode, Query: "Twin", Season: 1, Episode: 1, Languages: []string{"ja"}},
		{Type: KindEpisode, Query: "Not Here", Season: 2, Episode: 1, Languages: []string{"ja"}},
		{Type: KindEpisode, Query: "Show Name", Season: 3, Episode: 1, Languages: []string{"ja"}},
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
			t.Fatalf("%+v: results = %+v, %v", query, results, err)
		}
	}
	if slices.ContainsFunc(requests, func(request string) bool { return strings.Contains(request, "/files") }) {
		t.Fatalf("ambiguous requests = %v", requests)
	}
	if message, err := provider.Test(ctx); err != nil || message != "API key accepted" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestJimakuDownloadsOnlyTheListedFileWithoutTheKey(t *testing.T) {
	var requests []string
	provider, site := newTestJimaku(t, &requests, "test-key")
	host := strings.TrimPrefix(site, "http://")
	ctx := context.Background()
	for _, tc := range []struct{ name, want string }{
		{"Show Name - 05 1080p WEB-DL H264-Grp.ass", animeToshoASS},
		{jimakuLongName, jimakuSRT},
	} {
		requests = nil
		downloaded, err := provider.Download(ctx, jimakuFileID(10, tc.name))
		if err != nil || string(downloaded.Data) != tc.want || downloaded.FileName != tc.name {
			t.Fatalf("%s: download = %+v, %v", tc.name, downloaded, err)
		}
		// The whole entry is relisted with the key, and the file is fetched from the site without it.
		if len(requests) != 2 || requests[0] != host+"/api/entries/10/files test-key" || !strings.HasPrefix(requests[1], host+"/entry/10/download/") || !strings.HasSuffix(requests[1], " ") {
			t.Fatalf("%s: requests = %v", tc.name, requests)
		}
	}
	zipped, err := provider.Download(ctx, jimakuFileID(10, "Show Name - 05.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if prepared, err := prepareDownload(zipped, Video{Kind: KindEpisode, Season: 1, Episode: 5, Path: "Show.Name.S01E05.mkv"}, DownloadRequest{Language: "ja"}); err != nil || prepared.Format != FormatASS {
		t.Fatalf("archive = %+v, %v", prepared, err)
	}
	for _, tc := range []struct {
		id   string
		want error
	}{
		{jimakuFileID(10, "Show Name - 05 moved.srt"), ErrUnsafe},
		{jimakuFileID(10, "Show Name - 05 elsewhere.srt"), ErrUnsafe},
		{jimakuFileID(10, "Show Name - 05 gone.srt"), ErrNotFound},
		{jimakuFileID(10, "Show Name - 05 page.srt"), nil},
		{jimakuFileID(10, "Never Listed.srt"), ErrNotFound},
		{jimakuFileID(99, "Show Name - 05.srt"), ErrNotFound},
		{"10/../../api", ErrInvalid},
		{"99999999999999999999/0123456789abcdef0123456789abcdef", ErrInvalid},
	} {
		requests = nil
		_, err := provider.Download(ctx, tc.id)
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
			t.Fatalf("%s: err = %v, want %v", tc.id, err, tc.want)
		}
		if strings.Contains(err.Error(), site) || slices.ContainsFunc(requests, func(request string) bool {
			return strings.HasPrefix(request, host+"/entry/") && !strings.HasSuffix(request, " ")
		}) {
			t.Fatalf("%s: err = %v, requests = %v", tc.id, err, requests)
		}
	}
}

func TestJimakuRejectsKeysAndRespectsRateLimits(t *testing.T) {
	var requests []string
	provider, _ := newTestJimaku(t, &requests, "wrong-key")
	ctx := context.Background()
	_, err := provider.Test(ctx)
	if !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "wrong-key") {
		t.Fatalf("wrong key err = %v", err)
	}
	provider, _ = newTestJimaku(t, &requests, "")
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing key err = %v", err)
	}

	provider, _ = newTestJimaku(t, &requests, "test-key")
	// A short reset is waited out and the request repeated once.
	requests = nil
	var entries []jimakuEntry
	if err := provider.getJSON(ctx, "/entries/search", url.Values{"query": {"Busy"}}, &entries); err != nil || len(requests) != 2 {
		t.Fatalf("busy = %v, %v", err, requests)
	}
	// A long one fails with its reset, and later requests wait for it without contacting the API.
	requests = nil
	err = provider.getJSON(ctx, "/entries/search", url.Values{"query": {"Slow"}}, &entries)
	var limit *limitError
	if !errors.As(err, &limit) || !errors.Is(err, ErrRateLimited) || time.Until(limit.reset) < 59*time.Minute || len(requests) != 1 {
		t.Fatalf("slow = %v, %v", err, requests)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"ja"}}); !errors.Is(err, ErrRateLimited) || len(requests) != 1 {
		t.Fatalf("held = %v, %v", err, requests)
	}

	at := time.Now().Add(3 * time.Second)
	for _, tc := range []struct {
		header http.Header
		want   time.Duration
	}{
		{http.Header{"X-Ratelimit-Reset-After": {"1.5"}, "X-Ratelimit-Reset": {"1"}}, 1500 * time.Millisecond},
		{http.Header{"X-Ratelimit-Reset": {strconv.FormatInt(at.Unix(), 10) + ".5"}}, time.Until(at.Truncate(time.Second).Add(500 * time.Millisecond))},
		{http.Header{}, jimakuDefaultWait},
		{http.Header{"X-Ratelimit-Reset-After": {"1e12"}}, 24 * time.Hour},
	} {
		if got := time.Until(jimakuReset(tc.header)); got < tc.want-time.Second || got > tc.want+time.Second {
			t.Fatalf("%v: reset in %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestJimakuOfficialAPIFetchesFilesFromTheSiteOnly(t *testing.T) {
	fastLimiters(t)
	var requests []string
	var server *httptest.Server
	server = httptest.NewTLSServer(jimakuFixtures(t, func() string { return "https://jimaku.cc" }, &requests))
	defer server.Close()
	client := server.Client()
	transport := client.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	transport.TLSClientConfig.ServerName = "example.com"
	provider, err := newJimaku(Provider{ID: "jimaku", Name: "Jimaku", Type: providerTypeJimaku, Settings: map[string]string{"apiKey": "test-key"}}, client)
	if err != nil {
		t.Fatal(err)
	}
	downloaded, err := provider.Download(context.Background(), jimakuFileID(10, "Show.Name.S01E05.WEB-DL.ja.srt"))
	if err != nil || string(downloaded.Data) != jimakuSRT {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	if !slices.Equal(requests, []string{"jimaku.cc/api/entries/10/files test-key", "jimaku.cc/entry/10/download/Show.Name.S01E05.WEB-DL.ja.srt "}) {
		t.Fatalf("requests = %v", requests)
	}
}
