package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func newTestAssrt(t *testing.T, handler http.HandlerFunc) *assrt {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newAssrt(Provider{ID: "assrt", Name: "Assrt", Type: providerTypeAssrt,
		Settings: map[string]string{"endpoint": server.URL + "/v1", "apiKey": "as-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func resultKeys(results []Result) string {
	keys := []string{}
	for _, result := range results {
		key := result.FileID + ":" + result.Language
		if !result.verifiedOnly {
			key += ":auto"
		}
		keys = append(keys, key)
	}
	return strings.Join(keys, " ")
}

func TestAssrtSearchesFilesByLanguageAndEpisodeAndDownloadsFreshLinks(t *testing.T) {
	var requests []string
	brokenOnTheFly, limited := false, false
	provider := newTestAssrt(t, func(w http.ResponseWriter, r *http.Request) {
		api := strings.HasPrefix(r.URL.Path, "/v1/")
		if auth := r.Header.Get("Authorization"); (api && auth != "Bearer as-"+t.Name()) || (!api && auth != "") || r.URL.Query().Has("token") {
			t.Errorf("%s got Authorization %q; the token belongs in the header of API requests only", r.URL.Path, auth)
		}
		requests = append(requests, r.URL.Path+"?"+r.URL.Query().Get("q")+r.URL.Query().Get("id"))
		switch {
		case r.URL.Path == "/v1/sub/search" && r.URL.Query().Get("q") == "Film 2020":
			if r.URL.Query().Get("filelist") != "1" || r.URL.Query().Get("cnt") != "15" {
				t.Errorf("search must ask for the file list: %s", r.URL.RawQuery)
			}
			serveLinked(t, w, r, "assrt/search_movie.json")
		case r.URL.Path == "/v1/sub/search" && r.URL.Query().Get("q") == "Show S02E03":
			serveLinked(t, w, r, "assrt/search_empty.json")
		case r.URL.Path == "/v1/sub/search" && r.URL.Query().Get("q") == "Show":
			serveLinked(t, w, r, "assrt/search_show.json")
		case r.URL.Path == "/v1/sub/detail" && r.URL.Query().Get("id") == "800001":
			serveLinked(t, w, r, "assrt/detail_800001.json")
		case r.URL.Path == "/v1/sub/detail" && r.URL.Query().Get("id") == "700002":
			serveLinked(t, w, r, "assrt/detail_700002.json")
		case r.URL.Path == "/v1/sub/detail":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"errmsg":"subtitle not found","status":20900}`))
		case r.URL.Path == "/v1/user/quota":
			serveLinked(t, w, r, "assrt/quota.json")
		case strings.HasPrefix(r.URL.Path, "/onthefly/800001/-/2/") && limited:
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"message":"limit at ` + r.URL.RequestURI() + `"}`))
		case strings.HasPrefix(r.URL.Path, "/onthefly/800001/-/2/") && brokenOnTheFly:
			http.Redirect(w, r, "/download/error/L29udGhlZmx5", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/onthefly/800001/-/2/"), r.URL.Path == "/download/700002/Film.srt":
			w.Write([]byte(testSRT))
		case strings.HasPrefix(r.URL.Path, "/download/error/"):
			w.WriteHeader(493)
			w.Write([]byte("<html>download failed</html>"))
		case r.URL.Path == "/download/800001/Show.S02.1080p.BluRay-PACK.zip":
			w.Write(zipArchive(t, archiveMember{name: "Show.S02E02.chs.srt", data: []byte("1\n00:00:01,000 --> 00:00:02,000\nWrong\n")}, archiveMember{name: "Show.S02E03.chs.srt", data: []byte(testSRT)}))
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()

	// Single-language files from a dotted release with the title and year qualify; bilingual, machine-translated
	// and nameless entries stay manual; other years, other titles and unknown languages are dropped.
	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"zh", "en"}})
	chs, cht, mixed := "700001-"+assrtFileKey("Film.2020.1080p.WEB-DL-GRP.chs.srt"), "700001-"+assrtFileKey("Film.2020.1080p.WEB-DL-GRP.cht.srt"), "700001-"+assrtFileKey("Film.2020.1080p.WEB-DL-GRP.chs&eng.ass")
	want := chs + ":zh-Hans:auto " + cht + ":zh-Hant:auto " + mixed + ":zh-Hans " + mixed + ":en 700002:en 700005:zh-Hans"
	if err != nil || resultKeys(movie) != want {
		t.Fatalf("movie search = %s, %v\nwant %s", resultKeys(movie), err, want)
	}
	if movie[0].Release != "Film.2020.1080p.WEB-DL-GRP" {
		t.Fatalf("language suffix hid the release group: %s", movie[0].Release)
	}
	if got := movie[2]; got.Format != "ass" || got.Release != "Film.2020.1080p.WEB-DL-GRP.chs&eng" || got.Rating != 80 || got.MatchedBy != matchTitle {
		t.Fatalf("bilingual file = %+v", got)
	}
	if got := movie[4]; got.Release != "Film" || got.Format != "" {
		t.Fatalf("nameless single file = %+v", got)
	}

	// The episode search falls back to the bare title for season packs, whose files are offered for manual choice only.
	requests = nil
	pack := "800001-" + assrtFileKey("Show.S02E03.chs.srt")
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show", ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"zh-Hans"}})
	want = pack + ":zh-Hans 800001-" + assrtFileKey("Show.S02E03.cht.srt") + ":zh-Hant 800002-" + assrtFileKey("Show.S02E03.720p.HDTV-GRP.srt") + ":zh-Hans:auto"
	if err != nil || resultKeys(episode) != want || strings.Join(requests, " ") != "/v1/sub/search?Show S02E03 /v1/sub/search?Show" {
		t.Fatalf("episode search = %s, %v, %v\nwant %s", resultKeys(episode), err, requests, want)
	}
	if episode[2].Release != "Show.S02E03.720p.HDTV-GRP" {
		t.Fatalf("release = %q", episode[2].Release)
	}
	requests = nil
	if none, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"bg"}}); err != nil || len(none) != 0 || len(requests) != 0 {
		t.Fatalf("languages Assrt lacks must not search: %+v, %v, %v", none, err, requests)
	}

	downloaded, err := provider.Download(ctx, pack)
	if err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "Show.S02E03.chs.srt" {
		t.Fatalf("pack file = %q %q, %v", downloaded.Data, downloaded.FileName, err)
	}
	brokenOnTheFly = true
	requests = nil
	downloaded, err = provider.Download(ctx, pack)
	if err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "Show.S02E03.chs.srt" || len(requests) != 4 {
		t.Fatalf("archive fallback = %q %q, %v, %v", downloaded.Data, downloaded.FileName, err, requests)
	}
	limited, requests = true, nil
	if _, err := provider.Download(ctx, pack); !errors.Is(err, ErrRateLimited) || strings.Contains(err.Error(), "SIGNED") || len(requests) != 2 {
		t.Fatalf("file rate limit must not trigger an archive request or reveal its signature: %v, %v", err, requests)
	}
	if downloaded, err = provider.Download(ctx, "700002"); err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "Film.srt" {
		t.Fatalf("single file = %q %q, %v", downloaded.Data, downloaded.FileName, err)
	}
	if _, err := provider.Download(ctx, "800001-"+assrtFileKey("Show.S02E03.cht.srt")); !errors.Is(err, ErrUnsafe) || strings.Contains(err.Error(), "SIGNED") || strings.Contains(err.Error(), "elsewhere") {
		t.Fatalf("a link outside Assrt must be refused without echoing it: %v", err)
	}
	for _, id := range []string{"800001-0000000000000000", "123456"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	for _, id := range []string{"0", "800001-", "800001-ABCDEF0123456789", "800001/../1", "https://file0.assrt.net/download/1/x.srt"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q must be refused before any request: %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message != "API token accepted, quota 20 requests a minute" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestAssrtMapsDocumentedStatusCodes(t *testing.T) {
	status, body := http.StatusBadRequest, `{"errmsg":"invalid token","status":20001}`
	provider := newTestAssrt(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"zh"}}
	for _, call := range []func() error{
		func() error { _, err := provider.Search(ctx, query); return err },
		func() error { _, err := provider.Test(ctx); return err },
	} {
		if err := call(); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "as-") {
			t.Fatalf("a rejected token = %v", err)
		}
	}
	status, body = http.StatusOK, `{"errmsg":"length of keyword must be longer than 3","status":101}`
	if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
		t.Fatalf("a short keyword is an empty search: %+v, %v", results, err)
	}
	status = http.StatusBadRequest
	if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 {
		t.Fatalf("a short keyword with HTTP 400 is an empty search: %+v, %v", results, err)
	}
	status, body = 509, `{"errmsg":"you are exceeding request limits","status":30900}`
	var limit *limitError
	if _, err := provider.Search(ctx, query); !errors.Is(err, ErrRateLimited) || !errors.As(err, &limit) || limit.wait == 0 {
		t.Fatalf("quota = %v", err)
	}
	status, body = http.StatusInternalServerError, `{"errmsg":"search engine is unavailable","status":30002}`
	if _, err := provider.Search(ctx, query); err == nil || !strings.Contains(err.Error(), "30002") {
		t.Fatalf("server failure = %v", err)
	}
	status, body = http.StatusBadGateway, `<html>bad gateway</html>`
	if _, err := provider.Search(ctx, query); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("non-JSON failure = %v", err)
	}
}

func TestAssrtRowsShareOnePaceAndTheTokenNeverLeavesTheOrigin(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect reached another origin with %q", r.Header.Get("Authorization"))
	}))
	defer elsewhere.Close()
	provider := newTestAssrt(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/v1/user/quota", http.StatusFound)
	})
	if _, err := provider.Test(context.Background()); err == nil || !strings.Contains(err.Error(), "cross-origin") || strings.Contains(err.Error(), "as-") {
		t.Fatalf("cross-origin redirect = %v", err)
	}
	other, err := newAssrt(Provider{ID: "assrt-2", Type: providerTypeAssrt, Settings: map[string]string{"endpoint": provider.api.endpoint, "apiKey": "another"}}, nil)
	if err != nil || other.api.limiter != provider.api.limiter {
		t.Fatalf("Assrt counts requests per IP, so rows on one endpoint must share a limiter: %v", err)
	}
}

func TestProviderLinksStayOnTheServiceSite(t *testing.T) {
	api := &keyedAPI{endpoint: "https://api.assrt.net/v1"}
	for link, want := range map[string]string{
		"http://file0.assrt.net/download/1/x.srt?-=sig": "https://file0.assrt.net/download/1/x.srt?-=sig",
		"https://assrt.net/download/failed/abc":         "https://assrt.net/download/failed/abc",
		"https://api.assrt.net/v1/other":                "https://api.assrt.net/v1/other",
		"https://assrt.net.example.com/x.srt":           "",
		"https://evilassrt.net/x.srt":                   "",
		"https://file0.assrt.net:8443/x.srt":            "",
		"https://user@file0.assrt.net/x.srt":            "",
		"ftp://file0.assrt.net/x.srt":                   "",
	} {
		parsed, _ := url.Parse(link)
		if ok := api.trusted(parsed, true); ok != (want != "") || (ok && parsed.String() != want) {
			t.Errorf("trusted(%s) = %v, %s", link, ok, parsed)
		}
	}
	custom := &keyedAPI{endpoint: "https://subs.example.co.uk"}
	if target, _ := url.Parse("https://other.example.co.uk/file"); custom.trusted(target, false) {
		t.Error("custom endpoints must not authorize sibling hosts")
	}
	// Redirects are not upgraded: a plain HTTP hop behind an HTTPS endpoint is refused.
	if parsed, _ := url.Parse("http://file0.assrt.net/x.srt"); api.trusted(parsed, false) {
		t.Error("a plain HTTP redirect must be refused")
	}
}

func TestAssrtSeriesTitlePrefixCannotVerifyAnotherShow(t *testing.T) {
	provider := newTestAssrt(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":0,"sub":{"subs":[{"id":123,"videoname":"Dexter.New.Blood.S01E02.1080p.WEB-DL-GRP","lang":{"langlist":{"langeng":true}}}]}}`))
	})
	results, err := provider.Search(context.Background(), SearchQuery{Type: KindEpisode, Query: "Dexter", Season: 1, Episode: 2, Languages: []string{"en"}})
	if err != nil || len(results) != 0 {
		t.Fatalf("a different series with the same prefix = %+v, %v", results, err)
	}
}

func TestAssrtChineseTitlesAndOptionalLanguageData(t *testing.T) {
	provider := newTestAssrt(t, func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query().Get("q"); q {
		case "沙丘 2021":
			w.Write([]byte(`{"status":0,"sub":{"subs":[{"id":1,"lang":[]},{"id":2,"lang":{"langlist":[]},"m_langn":["langchs"],"videoname":"沙丘.2021.1080p.WEB-DL-GRP","vote_machine_translate":"0"}]}}`))
		case "沙丘 第二部 2024":
			w.Write([]byte(`{"status":0,"sub":{"subs":[{"id":3,"m_langn":"langchs","videoname":"沙丘.第二部.2024.1080p.WEB-DL-GRP"}]}}`))
		default:
			t.Errorf("query = %q", q)
		}
	})
	results, err := provider.Search(context.Background(), SearchQuery{Type: KindMovie, Query: "沙丘", Year: 2021, Languages: []string{"zh"}})
	if err != nil || resultKeys(results) != "2:zh-Hans:auto" {
		t.Fatalf("short title = %s, %v", resultKeys(results), err)
	}
	results, err = provider.Search(context.Background(), SearchQuery{Type: KindMovie, Query: "沙丘：第二部", Year: 2024, Languages: []string{"zh"}})
	if err != nil || resultKeys(results) != "3:zh-Hans:auto" || results[0].Release != "沙丘.第二部.2024.1080p.WEB-DL-GRP" {
		t.Fatalf("punctuated title = %+v, %v", results, err)
	}
}
