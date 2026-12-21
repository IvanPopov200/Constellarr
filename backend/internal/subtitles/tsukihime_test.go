package subtitles

import (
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

const tsukiHimeSRT = "1\n00:00:01,000 --> 00:00:02,000\nHello, world.\n"

// tsukiHimeTrack is an invented subtitle attachment; extra fields such as forced or cached are added to its info.
func tsukiHimeTrack(id int, codec, lang, name string, extra map[string]any) map[string]any {
	info := map[string]any{"codec": codec, "lang": lang, "name": name, "default": 0, "enabled": 1, "forced": 0}
	for key, value := range extra {
		info[key] = value
	}
	return map[string]any{"id": id, "type": 1, "info": info}
}

func tsukiHimeTorrent(id, anime, episode int, name string, tosho bool, files ...map[string]any) map[string]any {
	return map[string]any{"id": id, "state": "completed", "name": name, "episode_no": episode, "animetosho": tosho,
		"anime": map[string]any{"id": anime}, "files": files}
}

func tsukiHimeVideoFile(id int, name string, tracks ...map[string]any) map[string]any {
	return map[string]any{"id": id, "filename": name, "attachments": tracks}
}

// tsukiHimeFixtures serves an invented catalog, release lists, release details and XZ tracks; API routes are below
// /v1 and storage at the root.
func tsukiHimeFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	anime := func(id int, title string, english any, year, movie int) map[string]any {
		return map[string]any{"id": id, "title": title, "english_title": english, "release_year": year, "is_movie": movie}
	}
	listed := func(id, episode int, name string, sublangs ...string) map[string]any {
		return map[string]any{"id": id, "state": "completed", "name": name, "episode_no": episode, "sublangs": sublangs, "animetosho": true}
	}
	catalogs := map[string][]any{
		"Show Name 0": {anime(12, "Show Name: Shorts", nil, 2020, 0), anime(13, "Show Name", nil, 2020, 1),
			anime(11, "Show Name 2nd Season", "Show Name: The Hero's Journey Season 2", 2024, 0), anime(10, "Show Name", "Show Name: The Hero's Journey", 2020, 0)},
		"Film 1":   {anime(21, "Film", nil, 1999, 1), anime(20, "Film", "Film English", 2020, 1)},
		"Twin 0":   {anime(30, "Twin", nil, 2001, 0), anime(31, "Twin", nil, 2015, 0)},
		"Naruto ":  {anime(1, "Naruto", nil, 2002, 0)},
		"Naruto 0": {anime(1, "Naruto", nil, 2002, 0)},
	}
	skipped := listed(1003, 2, "[Grp] Show Name - 02", "en")
	skipped["state"] = "skipped"
	lists := map[string]map[string]any{
		"/v1/animes/10/episodes/2": {"anime": anime(10, "Show Name", nil, 2020, 0), "episode": map[string]any{"anime_id": 10, "episode_num": 2}, "results": []any{
			listed(1001, 2, "Show.Name.S01E02.1080p.WEB-DL.Multi[Grp]", "en", "pt", "es-419", "zh"),
			listed(1002, 2, "[Fan] Show Name - Shorts (Mini Anime) - 02 [1080p]", "en"),
			listed(1010, 2, "Show.Name.S00E02.1080p.WEB-DL", "en"),
			skipped,
			listed(1004, 2, "[Fan] Show Name - 02 [720p]", "de"),
			listed(1007, 2, "[Abbr] Show - 02 [1080p]", "en"),
			listed(1005, 2, "[Fan] Show Name - 02 [1080p]", "en"),
			listed(1006, 2, "[Fan] Show Name - 12 [1080p]", "en"),
			listed(1009, 3, "[Fan] Show Name - 02 [480p]", "en"),
			listed(1008, 2, "[Grp] Show Name - 02 [BD]", "en"),
		}},
		"/v1/animes/11/episodes/5": {"anime": anime(11, "Show Name 2nd Season", nil, 2024, 0), "episode": map[string]any{"anime_id": 11, "episode_num": 5}, "results": []any{
			listed(2002, 5, "[Old] Show Name - 05 [1080p]", "en"),
			listed(2003, 5, "[Abs] Show Name - 17 [1080p]", "en"),
			listed(2001, 5, "[Grp] Show Name 2nd Season - 05 [1080p]", "en"),
			listed(2004, 5, "Show Name The Heros Journey S02E05 1080p-Grp.mkv", "en-US"),
		}},
		"/v1/animes/20": {"anime": anime(20, "Film", nil, 2020, 1), "results": []any{
			listed(3001, 1, "[Grp] Film (2020) [BD 1080p]", "fr"),
			listed(3003, 1, "[Grp] Film (1999) [DVD]", "fr"),
			listed(3002, 1, "[Grp] Film [BD 720p]", "fr"),
			listed(3004, 1, "[Col] Film Collection", "fr"),
		}},
		// The response names another episode, so nothing it lists is used.
		"/v1/animes/10/episodes/3": {"anime": anime(10, "Show Name", nil, 2020, 0), "episode": map[string]any{"anime_id": 10, "episode_num": 4}, "results": []any{
			listed(1009, 3, "[Fan] Show Name - 03 [480p]", "en")}},
	}
	english := func(id int, name string) map[string]any { return tsukiHimeTrack(id, "ASS", "en", name, nil) }
	details := map[string]map[string]any{
		"1001": tsukiHimeTorrent(1001, 10, 2, "Show.Name.S01E02.1080p.WEB-DL.Multi[Grp]", true,
			map[string]any{"id": 9000, "filename": "Support Us.txt", "attachments": []any{}},
			tsukiHimeVideoFile(9002, "[Grp] Show S01E02.ske", tsukiHimeTrack(1876600, "SRT", "en", "English", nil)),
			tsukiHimeVideoFile(9001, "[Grp] Show S01E02 [ABCD1234].mkv",
				map[string]any{"id": 1, "type": 0, "info": map[string]any{"name": "Font.ttf", "mime": "font/ttf"}},
				tsukiHimeTrack(1876558, "SRT", "en", "English (NF)", nil),
				tsukiHimeTrack(1876571, "ASS", "ja", "English [Group]", nil),
				tsukiHimeTrack(1876559, "SRT", "en", "English (CC)", nil),
				tsukiHimeTrack(1876560, "ASS", "en", "Signs & Songs", nil),
				tsukiHimeTrack(1876561, "SRT", "en", "English", map[string]any{"forced": 1}),
				tsukiHimeTrack(1876562, "SRT", "pt", "Portuguese Brazil (NF)", nil),
				tsukiHimeTrack(1876563, "SRT", "es", "Spanish Latin (CR)", nil),
				tsukiHimeTrack(1876564, "SRT", "es-ES", "Spanish", nil),
				tsukiHimeTrack(1876565, "SRT", "zh", "Chinese Traditional (NF)", nil),
				tsukiHimeTrack(1876566, "PGS", "en", "English Images", nil),
				tsukiHimeTrack(1876567, "SRT", "de", "German", nil),
				tsukiHimeTrack(1876570, "SRT", "", "Unknown", nil),
				map[string]any{"id": 1876568, "type": 2},
				map[string]any{"id": 1876569, "type": 3})),
		"1005": tsukiHimeTorrent(1005, 10, 2, "[Fan] Show Name - 02 [1080p]", false,
			tsukiHimeVideoFile(9005, "[Fan] Show Name - 02 [1080p].mkv", english(5001, "English"), tsukiHimeTrack(5002, "ASS", "en", "Pending", map[string]any{"cached": 0}),
				tsukiHimeTrack(5003, "ASS", "en", "Moved", map[string]any{"cached": 1}), tsukiHimeTrack(5004, "ASS", "en", "Huge", nil), tsukiHimeTrack(5005, "ASS", "en", "Plain", nil))),
		"1007": tsukiHimeTorrent(1007, 10, 2, "[Abbr] Show - 02 [1080p]", true, tsukiHimeVideoFile(9007, "[Abbr] Show - 02.mkv", english(7001, "English"))),
		"1008": tsukiHimeTorrent(1008, 99, 2, "[Grp] Show Name - 02 [BD]", true, tsukiHimeVideoFile(9008, "[Grp] Show Name - 02 [BD].mkv", english(8001, "English"))),
		"2001": tsukiHimeTorrent(2001, 11, 5, "[Grp] Show Name 2nd Season - 05 [1080p]", true,
			tsukiHimeVideoFile(9201, "[Grp] Show Name 2nd Season - 05 [1080p].mkv", english(2101, "English")),
			tsukiHimeVideoFile(9209, "Show Name S02 NCOP.mkv", english(2109, "English"))),
		"2002": tsukiHimeTorrent(2002, 11, 5, "[Old] Show Name - 05 [1080p]", true, tsukiHimeVideoFile(9202, "[Old] Show Name - 05 [1080p].mkv", english(2201, "English"))),
		"2004": tsukiHimeTorrent(2004, 11, 5, "Show Name The Heros Journey S02E05 1080p-Grp.mkv", true,
			tsukiHimeVideoFile(9204, "Show.Name.The.Heros.Journey.S02E05.1080p.mkv", tsukiHimeTrack(2401, "SRT", "en-US", "English", nil))),
		"3001": tsukiHimeTorrent(3001, 20, 1, "[Grp] Film (2020) [BD 1080p]", true, tsukiHimeVideoFile(9301, "[Grp] Film (2020) [BD 1080p].mkv", tsukiHimeTrack(3101, "ASS", "fr", "French", nil))),
		"3002": tsukiHimeTorrent(3002, 20, 1, "[Grp] Film [BD 720p]", true, tsukiHimeVideoFile(9302, "Film.mkv", tsukiHimeTrack(3201, "ASS", "fr", "French", nil))),
		"3004": tsukiHimeTorrent(3004, 20, 1, "[Col] Film Collection", true,
			tsukiHimeVideoFile(9304, "Film (2020) [BD].mkv", tsukiHimeTrack(3401, "ASS", "fr", "French", nil)),
			tsukiHimeVideoFile(9305, "Film (2020) [DVD].mkv", tsukiHimeTrack(3402, "ASS", "fr", "French", nil))),
	}
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.Host+r.URL.RequestURI())
		mu.Unlock()
		writeJSON := func(value any) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(value)
		}
		query := r.URL.Query()
		switch {
		case r.URL.Path == "/v1/animes":
			if query.Get("q") == "Missing Catalog" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if query.Get("q") == "Busy Show" {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			writeJSON(map[string]any{"total": 0, "error": false, "results": catalogs[query.Get("q")+" "+query.Get("is_movie")]})
		case lists[r.URL.Path] != nil:
			writeJSON(lists[r.URL.Path])
		case strings.HasPrefix(r.URL.Path, "/v1/torrents/") && details[strings.TrimPrefix(r.URL.Path, "/v1/torrents/")] != nil:
			writeJSON(details[strings.TrimPrefix(r.URL.Path, "/v1/torrents/")])
		case r.URL.Path == "/tosho/attach/001CA24E/1876558.xz", r.URL.Path == "/attach/00001389/5001.xz", r.URL.Path == "/tosho/attach/00000835/2101.xz":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(animeToshoXZ(t, tsukiHimeSRT, xz.WriterConfig{}))
		case r.URL.Path == "/tosho/attach/00000C81/3201.xz":
			w.Write(animeToshoXZ(t, animeToshoASS, xz.WriterConfig{}))
		case r.URL.Path == "/attach/0000138B/5003.xz":
			http.Redirect(w, r, "https://elsewhere.example/attach/0000138B/5003.xz", http.StatusFound)
		case r.URL.Path == "/attach/0000138C/5004.xz":
			w.Write(animeToshoXZ(t, strings.Repeat("a", maxSubtitleBytes+1), xz.WriterConfig{}))
		case r.URL.Path == "/attach/0000138D/5005.xz":
			w.Write([]byte(tsukiHimeSRT))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestTsukiHime(t *testing.T, requests *[]string) (*tsukiHime, string) {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(tsukiHimeFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newTsukiHime(Provider{ID: "tsukihime", Name: "TsukiHime", Type: providerTypeTsukiHime, Settings: map[string]string{"endpoint": server.URL + "/v1"}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider, strings.TrimPrefix(server.URL, "http://")
}

func TestTsukiHimeFindsTracksOfTheOneMatchingVideoFile(t *testing.T) {
	var requests []string
	provider, host := newTestTsukiHime(t, &requests)
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 2, Languages: []string{"en", "pt-BR", "es", "zh-Hant"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Result{}
	for _, result := range results {
		got[result.FileID] = result
	}
	full, cc, signs, forced := got["1001/9001/1876558"], got["1001/9001/1876559"], got["1001/9001/1876560"], got["1001/9001/1876561"]
	// Fonts, images, other languages, unstated languages, tracks not yet cached and the extra file are not offered.
	if mislabeled := got["1001/9001/1876571"]; mislabeled.Language != "en" || !mislabeled.verifiedOnly || mislabeled.MatchedBy != matchTitle {
		t.Fatalf("conflicting language metadata = %+v", mislabeled)
	}
	if len(results) != 13 || full.Language != "en" || full.Format != "srt" || full.HI || full.Forced || full.MatchedBy != matchID || full.verifiedOnly ||
		full.Release != "Show.Name.S01E02.1080p.WEB-DL.Multi[Grp]" || full.FileName != "[Grp] Show S01E02 [ABCD1234] [English (NF)].en.srt" ||
		!cc.HI || cc.Forced || !signs.Forced || signs.Format != "ass" || !forced.Forced ||
		got["1001/9001/1876562"].Language != "pt-BR" || got["1001/9001/1876563"].Language != "es-419" || got["1001/9001/1876564"].Language != "es-ES" ||
		got["1001/9001/1876565"].Language != "zh-Hant" || got["1005/9005/5001"].MatchedBy != matchID {
		t.Fatalf("results = %+v", results)
	}
	// Only completed releases of the episode in a wanted language and without another title or episode are read, the
	// best three at most; a release listed under another anime is skipped.
	want := []string{"/v1/animes?is_movie=0&limit=20&q=Show+Name", "/v1/animes/10/episodes/2?limit=50", "/v1/torrents/1001", "/v1/torrents/1005", "/v1/torrents/1008"}
	if len(requests) != len(want) || slices.ContainsFunc(want, func(route string) bool { return !slices.Contains(requests, host+route) }) {
		t.Fatalf("requests = %v", requests)
	}

	// A later season needs its own anime; a release without season evidence needs a person and an absolute number is skipped.
	results, err = provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 5, Languages: []string{"en"}})
	if err != nil || len(results) != 3 || results[0].FileID != "2001/9201/2101" || results[0].MatchedBy != matchID ||
		results[1].FileID != "2004/9204/2401" || results[1].MatchedBy != matchID || results[1].Language != "en" || !strings.HasSuffix(results[1].Release, "-Grp") ||
		results[2].FileID != "2002/9202/2201" || results[2].MatchedBy != matchTitle || !results[2].verifiedOnly {
		t.Fatalf("season 2 results = %+v, %v", results, err)
	}

	// The movie's year picks the anime; a file without the year needs a person, another year is skipped, and a
	// collection with two copies is ambiguous.
	results, err = provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"fr"}})
	if err != nil || len(results) != 2 || results[0].FileID != "3001/9301/3101" || results[0].MatchedBy != matchID ||
		results[1].FileID != "3002/9302/3201" || results[1].MatchedBy != matchTitle || !results[1].verifiedOnly {
		t.Fatalf("movie results = %+v, %v", results, err)
	}

	for _, query := range []SearchQuery{
		{Type: KindEpisode, Query: "Twin", Season: 1, Episode: 1, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show Name", Season: 3, Episode: 1, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 3, Languages: []string{"en"}},
		{Type: KindMovie, Query: "Film", Year: 2010, Languages: []string{"fr"}},
	} {
		requests = nil
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 || slices.ContainsFunc(requests, func(r string) bool { return strings.Contains(r, "/torrents/") }) {
			t.Fatalf("%+v: results = %+v, %v, %v", query, results, err, requests)
		}
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Busy Show", Season: 1, Episode: 1, Languages: []string{"en"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited err = %v", err)
	}
	if _, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Missing Catalog", Languages: []string{"en"}}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("missing catalog err = %v", err)
	}
	if message, err := provider.Test(ctx); err != nil || message != "Catalog reachable" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestTsukiHimeMovieReleaseCannotConfirmAnExtraOrAnotherCut(t *testing.T) {
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020}
	track := tsukiHimeFileEntry{ID: 1, Filename: "Interview.mkv", Attachments: []tsukiHimeAttachment{{Type: 1}}}
	release := tsukiHimeRelease{Name: "Film (2020)", Files: []tsukiHimeFileEntry{{ID: 2, Filename: "Film (2020).mkv"}, track}}
	if _, _, _, ok := tsukiHimeMedia(query, []string{"Film"}, release); ok {
		t.Fatal("offered the interview when only the extra has subtitles")
	}
	track.Filename = "Film.2020.Directors.Cut.mkv"
	release.Files = []tsukiHimeFileEntry{track}
	if _, _, exact, ok := tsukiHimeMedia(query, []string{"Film"}, release); !ok || exact {
		t.Fatal("a cut named only in the file must stay manual")
	}
}

func TestTsukiHimeDownloadsOnlyListedTracksFromItsStorage(t *testing.T) {
	var requests []string
	provider, host := newTestTsukiHime(t, &requests)
	ctx := context.Background()
	for id, route := range map[string]string{"1001/9001/1876558": "/tosho/attach/001CA24E/1876558.xz", "1005/9005/5001": "/attach/00001389/5001.xz"} {
		requests = nil
		downloaded, err := provider.Download(ctx, id)
		if err != nil || string(downloaded.Data) != tsukiHimeSRT || !strings.HasSuffix(downloaded.FileName, ".srt") && !strings.HasSuffix(downloaded.FileName, ".ass") {
			t.Fatalf("%s: download = %+v, %v", id, downloaded, err)
		}
		release, _, _ := strings.Cut(id, "/")
		if !slices.Equal(requests, []string{host + "/v1/torrents/" + release, host + route}) {
			t.Fatalf("%s: requests = %v", id, requests)
		}
	}
	for _, tc := range []struct {
		id   string
		want error
	}{
		{"1005/9005/5002", ErrNotFound},
		{"1001/9001/1876566", ErrNotFound},
		{"1001/9001/1", ErrNotFound},
		{"1001/9001/1876568", ErrNotFound},
		{"1001/9999/1876558", ErrNotFound},
		{"9999/1/1", ErrNotFound},
		{"1005/9005/5003", ErrUnsafe},
		{"1005/9005/5004", ErrInvalid},
		{"1005/9005/5005", nil},
		{"../torrents", ErrInvalid},
	} {
		requests = nil
		_, err := provider.Download(ctx, tc.id)
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
			t.Fatalf("%s: err = %v, want %v", tc.id, err, tc.want)
		}
		if slices.ContainsFunc(requests, func(request string) bool { return !strings.HasPrefix(request, host) }) {
			t.Fatalf("%s: requests = %v", tc.id, requests)
		}
	}
}

func TestTsukiHimeOfficialAPIFetchesOnlyFromItsStorageHost(t *testing.T) {
	fastLimiters(t)
	var requests []string
	server := httptest.NewTLSServer(tsukiHimeFixtures(t, &requests))
	defer server.Close()
	client := server.Client()
	transport := client.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	transport.TLSClientConfig.ServerName = "example.com"
	provider, err := newTsukiHime(Provider{ID: "tsukihime", Name: "TsukiHime", Type: providerTypeTsukiHime, Settings: map[string]string{}}, client)
	if err != nil {
		t.Fatal(err)
	}
	downloaded, err := provider.Download(context.Background(), "1001/9001/1876558")
	if err != nil || string(downloaded.Data) != tsukiHimeSRT {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	if !slices.Equal(requests, []string{"api.tsukihime.org/v1/torrents/1001", "storage.tsukihime.org/tosho/attach/001CA24E/1876558.xz"}) {
		t.Fatalf("requests = %v", requests)
	}
}
