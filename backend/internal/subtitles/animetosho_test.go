package subtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ulikunitz/xz"
)

const animeToshoASS = "[Script Info]\nScriptType: v4.00+\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,Hello, world.\n"

func animeToshoXZ(t *testing.T, text string, config xz.WriterConfig) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer, err := config.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// animeToshoTrack is an invented subtitle attachment; an empty code leaves the language unstated.
func animeToshoTrack(id int, link, code, language, name, format string, forced bool) map[string]any {
	info := map[string]any{"name": name, "format": format, "forced": forced, "default": false, "tracknum": 3}
	if code != "" {
		info["language_code"] = code
	}
	if language != "" {
		info["language"] = language
	}
	return map[string]any{"id": id, "type": "subtitle", "url": link, "size": 900, "info": info}
}

// animeToshoFixtures serves an invented feed, release details and XZ files below site.
func animeToshoFixtures(t *testing.T, site func() string, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	file := func(path string) string { return site() + path + "?filename=Show.Name.ass" }
	entry := func(id int, status, title string) map[string]any {
		return map[string]any{"id": id, "status": status, "title": title, "num_files": 1, "timestamp": 1700000000}
	}
	feeds := map[string][]map[string]any{
		"Show Name S02E05": {entry(101, "skipped", "[Grp] Show Name S02E05 720p WEB"), entry(102, "complete", "Show Name Next S02E05 1080p"),
			entry(103, "complete", "[Grp] Show Name S03E05 1080p"), entry(101, "complete", "[Grp] Show Name S02E05 1080p WEB-DL")},
		"Show Name S01E02": {entry(202, "complete", "[Dub] Show Name S01E02")},
		"Show Name":        {entry(201, "complete", "[Sub] Show Name 02 (1080p)"), entry(200, "complete", "[Pack] Show Name S01 [BD 1080p]")},
		"Film": {entry(300, "complete", "[Grp] Film (2020) (BD 1080p)"), entry(301, "complete", "Film Collection"),
			entry(304, "complete", "Film Returns (2024)"),
			entry(302, "complete", "[Old] Film (1999) (DVD)"), entry(303, "complete", "[Grp] Film (BD 720p)")},
		"Naruto": {entry(1, "complete", "Naruto 01")},
	}
	// Links are built per request, once the server address is known.
	details := func() map[string]any {
		return map[string]any{
			"101": map[string]any{"id": 101, "status": "complete", "title": "[Grp] Show Name S02E05 1080p WEB-DL", "primary_file_id": 1001,
				"files": []any{map[string]any{"id": 1001, "filename": "Show.Name.S02E05.1080p.WEB-DL.H.264-Grp.mkv", "links": map[string]any{"torrent": site() + "/never"}}},
				"attachments": []any{
					animeToshoTrack(5001, file("/attachments/1000f/fdcc.xz"), "eng", "English", "English (Full Subtitle)", "ASS", false),
					animeToshoTrack(5002, file("/attachments/1000f/fdcd.xz"), "eng", "English (Signs & Songs)", "", "ASS", false),
					animeToshoTrack(5003, file("/attachments/1000f/fdce.xz"), "eng", "English (CC)", "English (CC)", "SRT", false),
					animeToshoTrack(5004, file("/attachments/1000f/fdcf.xz"), "por", "Portuguese[BR]", "Portuguese (Brazil)", "ASS", false),
					animeToshoTrack(5005, file("/attachments/1000f/fdd0.xz"), "ger", "German", "German", "ASS", false),
					animeToshoTrack(5006, file("/attachments/1000f/fdd1.xz"), "", "", "Unknown", "ASS", false),
					animeToshoTrack(5007, file("/attachments/1000f/fdd2.xz"), "eng", "English", "English", "PGS", false),
					animeToshoTrack(5008, "https://elsewhere.example/attachments/1000f/fdd3.xz", "eng", "English", "English (Copy)", "ASS", false),
					animeToshoTrack(5009, file("/never"), "eng", "English", "English (Elsewhere)", "ASS", false),
					animeToshoTrack(5010, file("/attachments/1000f/fdd4.xz"), "eng", "English", "English (Moved)", "ASS", false),
					map[string]any{"id": 5011, "type": "font", "url": file("/attachments/1000f/fdd5.xz"), "info": map[string]any{"name": "Font.ttf"}},
				}},
			"202": map[string]any{"id": 202, "status": "complete", "files": []any{map[string]any{"id": 2021, "filename": "Show.Name.S01E02.Dub.mkv"}},
				"attachments": []any{
					animeToshoTrack(3021, file("/attachments/001c1/fa2.xz"), "eng", "", "English Signs", "ASS", false),
					animeToshoTrack(3022, file("/attachments/001c1/fa3.xz"), "eng", "English", "English (CC)", "SRT", false)}},
			"200": map[string]any{"id": 200, "status": "complete", "title": "[Pack] Show Name S01 [BD 1080p]",
				"files": []any{
					map[string]any{"id": 2001, "filename": "Show Name - S01E01 [BD 1080p]-Pack.mkv", "attachments": []any{
						animeToshoTrack(3001, file("/attachments/001c1/f9d.xz"), "eng", "English", "Full", "ASS", false)}},
					map[string]any{"id": 2002, "filename": "Show Name - S01E02 [BD 1080p]-Pack.mkv", "attachments": []any{
						animeToshoTrack(3002, file("/attachments/001c1/f9e.xz"), "eng", "English", "Full", "ASS", false)}},
				},
				"attachments": []any{animeToshoTrack(3003, file("/attachments/001c1/f9f.xz"), "eng", "English", "Release notes", "ASS", false)}},
			"300": map[string]any{"id": 300, "status": "complete", "title": "[Grp] Film (2020) (BD 1080p)",
				"files": []any{map[string]any{"id": 4001, "filename": "[Grp] Film (2020) (BD 1080p) [ABCD1234].mkv", "attachments": []any{
					animeToshoTrack(6001, file("/attachments/001c1/fa0.xz"), "fre", "", "FR Full SRT", "SRT", false)}}}},
			"303": map[string]any{"id": 303, "status": "complete", "title": "[Grp] Film (BD 720p)",
				"files": []any{map[string]any{"id": 4201, "filename": "[Grp] Film (BD 720p).mkv", "attachments": []any{
					animeToshoTrack(6101, file("/attachments/001c1/fa1.xz"), "fre", "French", "Full", "ASS", false)}}}},
			"301": map[string]any{"id": 301, "status": "complete", "title": "Film Collection (2010-2020)",
				"files": []any{map[string]any{"id": 4101, "filename": "Film (2020) (BD 1080p).mkv"}, map[string]any{"id": 4102, "filename": "Film (2020) (DVD).mkv"}}},
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.Host+r.URL.RequestURI())
		mu.Unlock()
		writeJSON := func(value any) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(value)
		}
		switch r.URL.Path {
		case "/feed/json":
			if r.URL.Query().Get("q") == "Busy Show S01E01" {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			writeJSON(feeds[r.URL.Query().Get("q")])
		case "/json":
			if detail, ok := details()[r.URL.Query().Get("id")]; ok && r.URL.Query().Get("show") == "torrent" {
				writeJSON(detail)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "/attachments/1000f/fdcc.xz", "/attachments/001c1/f9e.xz", "/attachments/001c1/fa1.xz":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(animeToshoXZ(t, animeToshoASS, xz.WriterConfig{}))
		case "/attachments/1000f/fdcd.xz":
			w.Write(animeToshoXZ(t, strings.Repeat("a", maxSubtitleBytes+1), xz.WriterConfig{}))
		case "/attachments/1000f/fdce.xz":
			w.Write(animeToshoXZ(t, animeToshoASS, xz.WriterConfig{DictCap: 32 << 20}))
		case "/attachments/1000f/fdcf.xz":
			w.Write([]byte(animeToshoASS))
		case "/attachments/1000f/fdd4.xz":
			http.Redirect(w, r, "https://elsewhere.example/attachments/1000f/fdd4.xz", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestAnimeTosho(t *testing.T, requests *[]string) (*animeTosho, string) {
	t.Helper()
	fastLimiters(t)
	var server *httptest.Server
	server = httptest.NewServer(animeToshoFixtures(t, func() string { return server.URL }, requests))
	t.Cleanup(server.Close)
	provider, err := newAnimeTosho(Provider{ID: "animetosho", Name: "AnimeTosho", Type: providerTypeAnimeTosho, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider, server.URL
}

func TestAnimeToshoFindsTracksOfTheOneMatchingVideoFile(t *testing.T) {
	var requests []string
	provider, _ := newTestAnimeTosho(t, &requests)
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 5, Languages: []string{"en", "pt-BR"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Result{}
	for _, result := range results {
		got[result.FileID] = result
	}
	full, signs, cc, brazil := got["101/1001/5001"], got["101/1001/5002"], got["101/1001/5003"], got["101/1001/5004"]
	// Tracks without a language, image tracks and links outside the subtitle storage are not offered.
	if len(results) != 5 || full.Language != "en" || full.Format != "ass" || full.HI || full.Forced || full.MatchedBy != matchID || full.verifiedOnly ||
		full.Release != "Show.Name.S02E05.1080p.WEB-DL.H.264-Grp" || !signs.Forced || !cc.HI || cc.Format != "srt" || brazil.Language != "pt-BR" {
		t.Fatalf("results = %+v", results)
	}
	// Only the completed release for the series and episode is read; the skipped copy, other series and season are not.
	if len(requests) != 2 || !strings.HasSuffix(requests[1], "/json?id=101&show=torrent") {
		t.Fatalf("requests = %v", requests)
	}

	// A dub with only signs and closed captions still needs the season pack for a non-HI profile.
	requests = nil
	results, err = provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 2, Languages: []string{"en"}, hearing: HearingAvoid})
	if err != nil || len(results) != 3 || !results[0].Forced || !results[1].HI || results[2].Forced || results[2].HI || results[2].FileID != "200/2002/3002" || results[2].MatchedBy != matchID {
		t.Fatalf("pack results = %+v, %v", results, err)
	}
	if len(requests) != 4 {
		t.Fatalf("pack requests = %v", requests)
	}

	// A movie file without its year needs a person, another year is skipped, and a collection with two copies of
	// the film is ambiguous.
	results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"fr"}})
	if err != nil || len(results) != 2 || results[0].FileID != "300/4001/6001" || results[0].Language != "fr" || results[0].MatchedBy != matchID ||
		results[1].FileID != "303/4201/6101" || results[1].MatchedBy != matchTitle || !results[1].verifiedOnly {
		t.Fatalf("movie results = %+v, %v", results, err)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 3, Languages: []string{"en"}}); err != nil || len(results) != 0 {
		t.Fatalf("missing episode results = %+v, %v", results, err)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Busy Show", Season: 1, Episode: 1, Languages: []string{"en"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited err = %v", err)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Feed reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestAnimeToshoDownloadsOnlyListedTracksFromItsStorage(t *testing.T) {
	var requests []string
	provider, site := newTestAnimeTosho(t, &requests)
	host := strings.TrimPrefix(site, "http://")
	ctx := context.Background()
	for _, id := range []string{"101/1001/5001", "200/2002/3002"} {
		requests = nil
		downloaded, err := provider.Download(ctx, id)
		if err != nil || string(downloaded.Data) != animeToshoASS || !strings.HasSuffix(downloaded.FileName, ".ass") {
			t.Fatalf("%s: download = %+v, %v", id, downloaded, err)
		}
		// The release is reread and the file fetched without its label query.
		if len(requests) != 2 || !strings.HasPrefix(requests[1], host+"/attachments/") || strings.Contains(requests[1], "?") {
			t.Fatalf("%s: requests = %v", id, requests)
		}
	}
	for _, tc := range []struct {
		id   string
		want error
	}{
		{"101/1001/5008", ErrUnsafe},
		{"101/1001/5009", ErrUnsafe},
		{"101/1001/5010", ErrUnsafe},
		{"101/1001/5011", ErrNotFound},
		{"101/1001/9999", ErrNotFound},
		{"101/2002/3002", ErrNotFound},
		{"999/1/1", ErrNotFound},
		{"200/2001/3001", ErrNotFound},
		{"101/1001/5003", nil},
		{"101/1001/5002", ErrInvalid},
		{"101/1001/5004", nil},
		{"../json", ErrInvalid},
	} {
		requests = nil
		_, err := provider.Download(ctx, tc.id)
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
			t.Fatalf("%s: err = %v, want %v", tc.id, err, tc.want)
		}
		if slices.ContainsFunc(requests, func(request string) bool {
			return strings.Contains(request, "never") || !strings.HasPrefix(request, host)
		}) {
			t.Fatalf("%s: requests = %v", tc.id, requests)
		}
	}
}

func TestAnimeToshoOfficialFeedFetchesOnlyFromItsStorageHost(t *testing.T) {
	fastLimiters(t)
	var requests []string
	var server *httptest.Server
	server = httptest.NewTLSServer(animeToshoFixtures(t, func() string { return animeToshoStorage }, &requests))
	defer server.Close()
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	client := server.Client()
	transport := client.Transport.(*http.Transport)
	transport.DialContext = dial
	transport.TLSClientConfig.ServerName = "example.com"
	provider, err := newAnimeTosho(Provider{ID: "animetosho", Name: "AnimeTosho", Type: providerTypeAnimeTosho, Settings: map[string]string{}}, client)
	if err != nil {
		t.Fatal(err)
	}
	downloaded, err := provider.Download(context.Background(), "101/1001/5001")
	if err != nil || string(downloaded.Data) != animeToshoASS {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	if !slices.Equal(requests, []string{"feed.animetosho.net/json?id=101&show=torrent", "storage.animetosho.net/attachments/1000f/fdcc.xz"}) {
		t.Fatalf("requests = %v", requests)
	}
}
