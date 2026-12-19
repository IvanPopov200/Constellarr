package subtitles

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const testSRT = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"

func newTestProvider(t *testing.T, handler http.HandlerFunc) (*openSubtitles, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newOpenSubtitles(Provider{
		ID: "os", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles,
		Settings: map[string]string{"endpoint": server.URL, "username": "user", "password": "hunter2", "apiKey": "key-123"},
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider, server
}

func TestOpenSubtitlesLoginSearchAndDownload(t *testing.T) {
	logins := 0
	var searches []map[string]string
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			logins++
			if got := r.Header.Get("Api-Key"); got != "key-123" {
				t.Errorf("login Api-Key = %q", got)
			}
			w.Write([]byte(`{"token":"tok-1","status":200}`))
		case "/subtitles":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				t.Errorf("search authorization = %q", r.Header.Get("Authorization"))
			}
			searches = append(searches, map[string]string{
				"parent_imdb_id": r.URL.Query().Get("parent_imdb_id"),
				"type":           r.URL.Query().Get("type"),
				"season_number":  r.URL.Query().Get("season_number"),
				"episode_number": r.URL.Query().Get("episode_number"),
				"languages":      r.URL.Query().Get("languages"),
				"moviehash":      r.URL.Query().Get("moviehash"),
			})
			w.Write([]byte(`{"total_pages":1,"total_count":3,"data":[
				{"attributes":{"subtitle_id":"999","language":"en","download_count":1500,"hearing_impaired":false,"foreign_parts_only":false,"format":"srt","fps":23.976,"ratings":8.1,"release":"Show.S02E03.WEB","files":[{"file_id":42,"file_name":"show.s02e03.srt"}]}},
				{"attributes":{"subtitle_id":"1000","language":"en","moviehash_match":true,"files":[{"file_id":43,"file_name":"exact.VTT"}]}},
				{"attributes":{"language":"en","files":[]}}]}`))
		case "/download":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				t.Errorf("download authorization = %q", r.Header.Get("Authorization"))
			}
			w.Write([]byte(`{"link":"` + "http://" + r.Host + `/files/42.srt","file_name":"show.s02e03.srt","requests":1,"remaining":19,"reset_time_utc":"2026-10-06 00:00:00"}`))
		case "/files/42.srt":
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{
		Type: KindEpisode, ParentIMDbID: "tt1234567", Season: 2, Episode: 3, Languages: []string{"en", "pt-BR"},
		MovieHash: "8e245d9679d31e12",
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	if len(searches) != 1 || searches[0]["parent_imdb_id"] != "1234567" || searches[0]["type"] != "episode" ||
		searches[0]["season_number"] != "2" || searches[0]["episode_number"] != "3" || searches[0]["languages"] != "en,pt-BR" ||
		searches[0]["moviehash"] != "8e245d9679d31e12" {
		t.Fatalf("search params: %v", searches)
	}
	if results[0].FileID != "42" || results[0].SubtitleID != "999" || results[0].Language != "en" ||
		results[0].FPS != 23.976 || results[0].Downloads != 1500 || results[0].MatchedBy != matchID {
		t.Fatalf("mapped result = %+v", results[0])
	}
	if results[1].FileID != "43" || results[1].Format != "vtt" || results[1].MatchedBy != matchHash {
		t.Fatalf("hash-matched result = %+v", results[1])
	}
	// A second search reuses the cached token instead of signing in again.
	results, err = provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt1234567", Languages: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[1].MatchedBy != matchID {
		t.Fatalf("provider claimed a hash match without a hash: %+v", results)
	}
	if logins != 1 || len(searches) != 2 || searches[1]["moviehash"] != "" {
		t.Fatalf("logins %d searches %d", logins, len(searches))
	}
	downloaded, err := provider.Download(ctx, "42")
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if string(downloaded.Data) != testSRT || downloaded.Format != FormatSRT || downloaded.Remaining != 19 {
		t.Fatalf("downloaded = %+v", downloaded)
	}
}

func TestOpenSubtitlesReloginsOnceAfterUnauthorized(t *testing.T) {
	logins, searches := 0, 0
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			logins++
			w.Write([]byte(`{"token":"tok-` + string(rune('0'+logins)) + `"}`))
		case "/subtitles":
			searches++
			if searches == 1 {
				// The cached token was revoked; the client must sign in again and retry once.
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"message":"token expired"}`))
				return
			}
			if r.Header.Get("Authorization") != "Bearer tok-2" {
				t.Errorf("retry authorization = %q", r.Header.Get("Authorization"))
			}
			w.Write([]byte(`{"data":[]}`))
		}
	})
	if _, err := provider.Search(context.Background(), SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}}); err != nil {
		t.Fatalf("search: %v", err)
	}
	if logins != 2 || searches != 2 {
		t.Fatalf("logins %d searches %d", logins, searches)
	}
}

func TestOpenSubtitlesErrorsAreBoundedAndSanitized(t *testing.T) {
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Write([]byte(`{"token":"tok-1"}`))
		case "/subtitles":
			w.WriteHeader(http.StatusNotAcceptable)
			w.Write([]byte(`{"message":"You have downloaded your allowed 20 subtitles today with key-123"}`))
		case "/download":
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"message":"too many requests"}`))
		}
	})
	ctx := context.Background()
	_, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}})
	if !errors.Is(err, ErrQuota) {
		t.Fatalf("quota error = %v", err)
	}
	if strings.Contains(err.Error(), "key-123") {
		t.Fatalf("API key leaked in error: %v", err)
	}
	_, err = provider.Download(ctx, "42")
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limit error = %v", err)
	}
}

func TestOpenSubtitlesDownloadValidatesPayload(t *testing.T) {
	payload := ""
	var server *httptest.Server
	provider, server := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Write([]byte(`{"token":"tok-1"}`))
		case "/download":
			w.Write([]byte(`{"link":"` + server.URL + `/file"}`))
		case "/file":
			w.Write([]byte(payload))
		}
	})
	if _, err := provider.Download(context.Background(), "not-a-number"); err == nil {
		t.Fatal("non-numeric file ID must be rejected before the request")
	}
	payload = string([]byte{0xff, 0xfe, 0x00, 0x41})
	if _, err := provider.Download(context.Background(), "42"); err == nil {
		t.Fatal("non-UTF8 payload must be rejected")
	}
	payload = "not a subtitle"
	if _, err := provider.Download(context.Background(), "42"); err == nil {
		t.Fatal("unparseable payload must be rejected")
	}
}

func TestScoreResultGatesWantedVariant(t *testing.T) {
	want, video := LanguagePreference{Code: "en"}, videoRelease{}
	score := func(want LanguagePreference, result Result) int {
		value, _ := scoreResult(want, video, result)
		return value
	}
	plain := Result{Language: "en", Format: "srt", Downloads: 2000, Rating: 9}
	hi := Result{Language: "en", Format: "srt", HI: true, Downloads: 3000}
	if score(want, plain) <= score(want, hi) {
		t.Fatal("plain subtitles must outrank hearing-impaired ones when HI is not wanted")
	}
	if score(LanguagePreference{Code: "en", HI: true}, plain) != -1 {
		t.Fatal("plain subtitles must not satisfy a hearing-impaired request")
	}
	if score(want, Result{Language: "en", Forced: true}) != -1 {
		t.Fatal("forced result must not match a non-forced request")
	}
	if score(LanguagePreference{Code: "pt-BR"}, Result{Language: "pt"}) < 0 {
		t.Fatal("base language must match a regional request")
	}
	if score(LanguagePreference{Code: "en", Forced: true}, Result{Language: "en", Forced: true}) <= 0 {
		t.Fatal("forced result must match a forced request")
	}
	if score(want, Result{Language: "de", MatchedBy: matchHash}) != -1 {
		t.Fatal("other languages must not match, even by hash")
	}
}

func TestScoreResultPrefersTheReleaseOnDisk(t *testing.T) {
	want := LanguagePreference{Code: "en"}
	video := videoRelease{Details: quality.Parse("Heat.1995.1080p.BluRay.x264-SPARKS"), FPS: 23.976}
	popular := Result{Language: "en", Format: "srt", Downloads: 90000, Rating: 10, Release: "Heat.1995.1080p.WEB-DL.DDP5.1.H.264-NTb", MatchedBy: matchID}
	sameRelease := Result{Language: "en", Format: "srt", Downloads: 10, FPS: 23.976, Release: "Heat.1995.1080p.BluRay.x264-SPARKS", MatchedBy: matchID}
	sameGroup := Result{Language: "en", Format: "srt", Downloads: 10, FileName: "Heat.1995.720p.BluRay.x264-SPARKS.srt", MatchedBy: matchID}
	otherCut := Result{Language: "en", Format: "srt", Downloads: 90000, Rating: 10, Release: "Heat.1995.Directors.Cut.1080p.BluRay.x264-SPARKS", MatchedBy: matchID}
	otherRate := Result{Language: "en", Format: "srt", FPS: 25, Release: "Heat.1995.1080p.BluRay.x264-SPARKS", MatchedBy: matchID}
	hash := Result{Language: "en", Format: "sub", MatchedBy: matchHash}

	scores := map[string]int{}
	for name, result := range map[string]Result{"popular": popular, "sameRelease": sameRelease, "sameGroup": sameGroup, "otherCut": otherCut, "otherRate": otherRate, "hash": hash} {
		value, matchedBy := scoreResult(want, video, result)
		if value < 0 || value > 100 {
			t.Fatalf("%s scored %d", name, value)
		}
		scores[name+"/"+matchedBy] = value
	}
	if scores["hash/hash"] != 100 || scores["sameRelease/release"] >= 100 {
		t.Fatalf("a hash match must outrank everything: %v", scores)
	}
	if scores["sameGroup/release"] <= scores["popular/release"] || scores["sameRelease/release"] <= scores["sameGroup/release"] {
		t.Fatalf("release agreement must outrank downloads: %v", scores)
	}
	if scores["sameRelease/release"] < defaultCutoffScore || scores["otherCut/release"] >= defaultCutoffScore || scores["otherRate/release"] >= defaultCutoffScore {
		t.Fatalf("only the matching cut and frame rate may reach the automatic threshold: %v", scores)
	}
	if value, matchedBy := scoreResult(want, videoRelease{}, popular); matchedBy != matchTitle || value >= defaultCutoffScore {
		t.Fatalf("a video without release details matches only by title: %d %s", value, matchedBy)
	}
	sameRelease.Downloads, sameRelease.Rating = 90000, 10
	if value, _ := scoreResult(want, video, sameRelease); value != scores["sameRelease/release"] {
		t.Fatal("popularity must not change whether a result reaches the cutoff")
	}
}

func TestMovieHashAddsSizeAndLittleEndianWordsOfBothEnds(t *testing.T) {
	data := make([]byte, 200<<10)
	data[0], data[len(data)-8], data[len(data)-1] = 1, 2, 1
	// 0x32000 bytes, plus 1 from the head and 0x0100000000000002 from the tail word.
	if got := movieHash(bytes.NewReader(data), int64(len(data))); got != "0100000000032003" {
		t.Fatalf("hash = %s", got)
	}
	if movieHash(bytes.NewReader(data[:1000]), 1000) != "" {
		t.Fatal("a file smaller than one hash block has no hash")
	}
	if movieHash(bytes.NewReader(data[:100<<10]), int64(len(data))) != "" {
		t.Fatal("a short read must not produce a hash")
	}
}

func TestNumericIMDb(t *testing.T) {
	for input, want := range map[string]string{"tt0133093": "133093", "tt12345678": "12345678", "31452": "31452"} {
		if got := numericIMDb(input); got != want {
			t.Fatalf("numericIMDb(%q) = %q", input, got)
		}
	}
}

func TestProviderTestWithoutCredentialsUsesAnonymousSearch(t *testing.T) {
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			t.Error("anonymous test must not sign in")
		case "/subtitles":
			w.Write([]byte(`{"data":[]}`))
		}
	})
	provider.username, provider.password = "", ""
	message, err := provider.Test(context.Background())
	if err != nil || !strings.Contains(message, "API key accepted") {
		t.Fatalf("test = %q, %v", message, err)
	}
}

// Two-listener regression: a credential header must never reach a different origin.
func TestOpenSubtitlesRefusesCrossOriginRedirectCarryingSecret(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Api-Key") != "" || r.Header.Get("Authorization") != "" {
			leaked.Add(1)
		}
		leaked.Add(1)
		w.Write([]byte(`{"data":[]}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/subtitles", http.StatusFound)
	}))
	defer origin.Close()
	provider, err := newOpenSubtitles(Provider{
		ID: "os", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles,
		Settings: map[string]string{"endpoint": origin.URL, "apiKey": "key-123"},
	}, origin.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Search(context.Background(), SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}}); err == nil {
		t.Fatal("a cross-origin redirect carrying the API key must fail")
	}
	if leaked.Load() != 0 {
		t.Fatalf("the redirected request reached the other origin %d time(s)", leaked.Load())
	}
}

// The same-origin case keeps working, including the credential header.
func TestOpenSubtitlesFollowsSameOriginRedirect(t *testing.T) {
	var withKey atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("redirected") != "1" {
			http.Redirect(w, r, r.URL.Path+"?redirected=1", http.StatusFound)
			return
		}
		if r.Header.Get("Api-Key") == "key-123" {
			withKey.Add(1)
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()
	provider, err := newOpenSubtitles(Provider{
		ID: "os", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles,
		Settings: map[string]string{"endpoint": server.URL, "apiKey": "key-123"},
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Search(context.Background(), SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}}); err != nil {
		t.Fatalf("same-origin redirect: %v", err)
	}
	if withKey.Load() != 1 {
		t.Fatalf("redirected same-origin request carried the key %d time(s)", withKey.Load())
	}
}

func TestGuardedRedirectPolicyIsFiniteAndCredentialScoped(t *testing.T) {
	policy := guardedRedirects(nil)
	via := []*http.Request{httptest.NewRequest(http.MethodGet, "https://api.example/v1/subtitles", nil)}
	via[0].Header.Set("Api-Key", "key-123")
	request := httptest.NewRequest(http.MethodGet, "https://cdn.example/subtitles", nil)
	if err := policy(request, via); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("cross-origin credential redirect error = %v", err)
	}
	anonymous := httptest.NewRequest(http.MethodGet, "https://api.example/v1/subtitles", nil)
	if err := policy(request, []*http.Request{anonymous}); err != nil {
		t.Fatalf("anonymous redirect must be allowed: %v", err)
	}
	chain := make([]*http.Request, 0, maxProviderRedirects)
	for i := 0; i < maxProviderRedirects; i++ {
		chain = append(chain, httptest.NewRequest(http.MethodGet, "https://api.example/v1/subtitles", nil))
	}
	if err := policy(request, chain); err == nil {
		t.Fatal("too many redirects must fail")
	}
}
