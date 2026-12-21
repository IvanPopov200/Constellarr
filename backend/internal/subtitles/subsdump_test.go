package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	subsDumpSRT   = "1\n00:00:01,000 --> 00:00:02,000\nHello, world.\n"
	subsDumpOther = "1\n00:00:01,000 --> 00:00:02,000\nA longer subtitle for the following episode.\n"
	subsDumpKey   = "invented-subsdump-key"
)

func subsDumpRecordFixture(id int, title, imdb, code string, available bool, releases ...string) map[string]any {
	archive := any(nil)
	if available {
		archive = "/api/v1/subtitles/" + strconv.Itoa(id) + "/archive"
	}
	return map[string]any{
		"id":       id,
		"media":    map[string]any{"type": "unknown", "title": title, "imdb_id": imdb, "year": 2020, "season": 1, "episode": 2},
		"language": map[string]any{"code": code, "name": "Invented"}, "releases": append([]string{}, releases...),
		"hearing_impaired": strings.Contains(strings.Join(releases, " "), "SDH"), "uploader": "someone",
		"archive": map[string]any{"available": available, "format": "zip", "integrity": "validated_on_download"},
		"links":   map[string]any{"page": "/subtitles/" + strconv.Itoa(id), "archive": archive, "content": archive},
	}
}

// subsDumpFixtures serves an invented SubsDump server below /subsdump, as behind a reverse proxy, recording each request.
func subsDumpFixtures(t *testing.T, elsewhere string, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	record := subsDumpRecordFixture
	searches := map[string][]map[string]any{
		"/movies/tt0133093/subtitles|eng|": {
			record(101, "Localized Movie", "tt0133093", "eng", true, "Film.2020.1080p.WEB-DL.x264-Grp"),
			record(102, "Film", "tt0133093", "eng", true, "Film.2020.Directors.Cut.1080p.WEB-DL.x264-Grp"),
			record(103, "Film", "tt0133093", "eng", false, "Film.2020.1080p.WEB-DL.x264-Grp"),
			record(104, "Film", "tt0133093", "eng", true, "Film.2019.1080p.WEB-DL"),
			record(105, "Film", "tt0133093", "eng", true, "Film.S01E02.720p"),
			record(106, "Film", "tt0000006", "eng", true, "Film.2020.WEB"),
			record(107, "Film", "tt0133093", "spa", true, "Film.2020.WEB"),
			record(108, "Film", "tt0133093", "eng", true, "Film.2020.720p.SDH"),
			record(0, "Film", "tt0133093", "eng", true, "Film.2020.WEB"),
		},
		"/movies/tt0133093/subtitles|por-BR|": {record(111, "Film", "tt0133093", "por-BR", true, "Film.2020.BluRay")},
		"/movies/tt0133093/subtitles|fas|":    {record(121, "Film", "tt0133093", "fas", true, "Film.2019.WEB")},
		"/subtitles|fas|Film": {
			record(122, "Film (2020)", "", "fas", true, "Film.1080p.WEB-DL"),
			record(123, "Film", "tt0000009", "fas", true, "Film.2.2020.WEB"),
			record(124, "Film 2", "", "fas", true, "Film.2.2020.WEB"),
		},
		"/series/tt1000001/seasons/1/episodes/2/subtitles|eng|": {
			record(201, "Show Name - First Season", "tt1000001", "eng", true, "Show.Name.S01E02.1080p.WEB-DL.x264-Grp"),
			record(202, "Show Name - First Season", "tt1000001", "eng", true, "Show.Name.S01E02E03.720p.HDTV"),
			record(203, "Show Name - First Season", "tt1000001", "eng", true, "Show.Name.S01E20.720p"),
			record(204, "Show Name Season 2", "tt1000001", "eng", true, "Show.Name.S01E02.mixup"),
			record(205, "Show Name - First Season", "tt1000001", "eng", true, "Show.Name.S01E01.720p", "Show.Name.S01E02.720p", "Show.Name.S01E03.720p"),
		},
		"/series/tt1000001/seasons/0/episodes/1/subtitles|tgl|": {
			record(206, "Show Name", "tt1000001", "tgl", true, "Show.Name.S00E01.720p"),
		},
		"/subtitles|eng|Twin": {
			record(301, "Twin", "tt2000001", "eng", true, "Twin.S01E02.1080p.WEB-DL"),
			record(302, "Twin (2019)", "tt2000002", "eng", true, "Twin.2019.S01E02.1080p.WEB-DL"),
		},
	}
	archives := map[string][]byte{
		"/subtitles/101/archive": zipArchive(t, archiveMember{"Film.2020.1080p.WEB-DL.x264-Grp.srt", []byte(subsDumpSRT)}),
		// The server's content route would return the larger file, the next episode.
		"/subtitles/201/archive": zipArchive(t, archiveMember{"Show.Name.S01E02.srt", []byte(subsDumpSRT)}, archiveMember{"Show.Name.S01E03.srt", []byte(subsDumpOther)}),
	}
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.URL.Path+"?"+r.URL.Query().Encode())
		mu.Unlock()
		if r.Header.Get("X-API-Key") != subsDumpKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"authentication_required","message":"Authentication required ` + r.Header.Get("X-API-Key") + `"}}`))
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/subsdump/api/v1")
		query := r.URL.Query()
		if items, ok := searches[rest+"|"+query.Get("language")+"|"+query.Get("title")]; ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"subtitles": items, "pagination": map[string]any{"page": 1, "per_page": 100, "total": len(items), "has_more": false}})
			return
		}
		switch {
		case rest == "/info":
			_, _ = w.Write([]byte(`{"name":"SubsDump","version":"1.0.0","api_version":"v1","ready":true,"features":{"tmdb_enrichment":false,"tmdb_status":"disabled","api_authentication":true}}`))
		case strings.HasSuffix(rest, "/subtitles"):
			_, _ = w.Write([]byte(`{"subtitles":[],"pagination":{"page":1,"per_page":100,"total":0,"has_more":false}}`))
		case archives[rest] != nil:
			w.Header().Set("Content-Disposition", `attachment; filename="Invented-1.zip"`)
			_, _ = w.Write(archives[rest])
		case rest == "/subtitles/401/archive":
			http.Redirect(w, r, elsewhere+"/file.zip", http.StatusFound)
		case rest == "/subtitles/402/archive":
			_, _ = w.Write([]byte("<html>sign in</html>"))
		case rest == "/subtitles/403/archive":
			http.Error(w, `{"error":{"code":"invalid_request","message":"Subtitle archive could not be used"}}`, http.StatusUnprocessableEntity)
		case rest == "/subtitles/404/archive":
			http.Error(w, `{"error":{"code":"not_found","message":"Subtitle archive unavailable"}}`, http.StatusServiceUnavailable)
		default:
			http.Error(w, `{"error":{"code":"not_found","message":"Subtitle not found"}}`, http.StatusNotFound)
		}
	}
}

func newSubsDumpFixture(t *testing.T) (*httptest.Server, *[]string, *[]string) {
	t.Helper()
	fastLimiters(t)
	var mu sync.Mutex
	leaked := &[]string{}
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*leaked = append(*leaked, r.Header.Get("X-API-Key"))
		mu.Unlock()
		_, _ = w.Write(zipArchive(t, archiveMember{"film.srt", []byte(subsDumpSRT)}))
	}))
	t.Cleanup(elsewhere.Close)
	requests := &[]string{}
	server := httptest.NewServer(subsDumpFixtures(t, elsewhere.URL, requests))
	t.Cleanup(server.Close)
	return server, requests, leaked
}

func newTestSubsDump(t *testing.T, endpoint, key string) *subsDump {
	t.Helper()
	p, err := newSubsDump(Provider{ID: "subsdump", Name: "SubsDump", Settings: map[string]string{"endpoint": endpoint, "apiKey": key}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSubsDumpSearchChecksEveryRecordLocally(t *testing.T) {
	server, requests, _ := newSubsDumpFixture(t)
	p := newTestSubsDump(t, server.URL+"/subsdump/", subsDumpKey)
	summary := func(results []Result) []string {
		out := []string{}
		for _, result := range results {
			out = append(out, result.FileID+" "+result.Language+" "+result.MatchedBy+" "+result.Release+map[bool]string{true: " hi"}[result.HI])
		}
		return out
	}
	api := "/subsdump/api/v1"
	for _, tc := range []struct {
		name     string
		query    SearchQuery
		want     []string
		requests []string
	}{
		{"movie by IMDb ID, then a title fallback for a language without usable hits",
			SearchQuery{Type: KindMovie, IMDbID: "TT0133093", Query: "Film", Year: 2020, VideoName: "Film.2020.1080p.WEB-DL.x264-Grp", Languages: []string{"en-US", "en", "pt-BR", "fa"}},
			[]string{"101 en id Film.2020.1080p.WEB-DL.x264-Grp", "102 en title Film.2020.Directors.Cut.1080p.WEB-DL.x264-Grp", "108 en id Film.2020.720p.SDH hi",
				"111 pt-BR id Film.2020.BluRay", "122 fa title Film.1080p.WEB-DL"},
			[]string{api + "/movies/tt0133093/subtitles?language=eng&per_page=100&release=Film.2020.1080p.WEB-DL.x264-Grp&year=2020",
				api + "/movies/tt0133093/subtitles?language=por-BR&per_page=100&release=Film.2020.1080p.WEB-DL.x264-Grp&year=2020",
				api + "/movies/tt0133093/subtitles?language=fas&per_page=100&release=Film.2020.1080p.WEB-DL.x264-Grp&year=2020",
				api + "/subtitles?language=fas&media_type=movie&per_page=100&release=Film.2020.1080p.WEB-DL.x264-Grp&title=Film&year=2020"}},
		{"episode by series IMDb ID",
			SearchQuery{Type: KindEpisode, ParentIMDbID: "tt1000001", Query: "Show Name", Season: 1, Episode: 2, Languages: []string{"en"}},
			[]string{"201 en id Show.Name.S01E02.1080p.WEB-DL.x264-Grp", "202 en title Show.Name.S01E02E03.720p.HDTV", "205 en title Show.Name.S01E02.720p"},
			[]string{api + "/series/tt1000001/seasons/1/episodes/2/subtitles?language=eng&per_page=100"}},
		{"Tagalog special by series IMDb ID",
			SearchQuery{Type: KindEpisode, ParentIMDbID: "tt1000001", Query: "Show Name", Season: 0, Episode: 1, Languages: []string{"fil"}},
			[]string{"206 fil id Show.Name.S00E01.720p"},
			[]string{api + "/series/tt1000001/seasons/0/episodes/1/subtitles?language=tgl&per_page=100"}},
		{"two series share the title",
			SearchQuery{Type: KindEpisode, Query: "Twin", Season: 1, Episode: 2, Languages: []string{"en"}},
			[]string{"301 en title Twin.S01E02.1080p.WEB-DL", "302 en title Twin.2019.S01E02.1080p.WEB-DL"},
			[]string{api + "/subtitles?episode=2&language=eng&media_type=episode&per_page=100&season=1&title=Twin"}},
		{"unsupported language", SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"tlh"}}, []string{}, nil},
	} {
		*requests = nil
		results, err := p.Search(context.Background(), tc.query)
		if err != nil || !slices.Equal(summary(results), tc.want) || !slices.Equal(*requests, tc.requests) {
			t.Fatalf("%s: %q, %v, %q", tc.name, summary(results), err, *requests)
		}
	}
}

func TestSubsDumpLanguageCodes(t *testing.T) {
	for tag, want := range map[string]string{"en-GB": "eng", "pt-BR": "por-BR", "pt": "por", "pt-PT": "por", "es-419": "spa", "zh-Hant": "zho",
		"fa": "fas", "uk": "ukr", "km": "khm", "ms": "msa", "sq": "sqi", "kl": "kal", "tlh": "", "xx": ""} {
		if got := subsDumpCode(tag); got != want {
			t.Errorf("%s = %q, want %q", tag, got, want)
		}
	}
	for code, want := range map[string]string{"por-BR": "pt-BR", "eng": "en", "zho": "zh", "fas": "fa"} {
		if got, _ := NormalizeLanguage(code); got != want {
			t.Errorf("%s = %q, want %q", code, got, want)
		}
	}
}

func TestSubsDumpDownloadsTheArchiveFromTheConfiguredServerOnly(t *testing.T) {
	server, requests, leaked := newSubsDumpFixture(t)
	p := newTestSubsDump(t, server.URL+"/subsdump", subsDumpKey)
	ctx := context.Background()
	if message, err := p.Test(ctx); err != nil || !strings.Contains(message, "API key") {
		t.Fatalf("test = %q, %v", message, err)
	}
	pack, err := p.Download(ctx, "201")
	if err != nil {
		t.Fatal(err)
	}
	episode := Video{Kind: KindEpisode, Season: 1, Episode: 2, Path: "TV/Show Name/Season 01/Show.Name.S01E02.1080p.WEB-DL.x264-Grp.mkv"}
	if prepared, err := prepareDownload(pack, episode, DownloadRequest{Language: "en"}); err != nil || string(prepared.Data) != subsDumpSRT || prepared.FileName != "Show.Name.S01E02.srt" {
		t.Fatalf("episode from the archive = %q %q, %v", prepared.FileName, prepared.Data, err)
	}
	*requests = nil
	for id, want := range map[string]error{"../info": ErrInvalid, "0": ErrInvalid, "1e3": ErrInvalid, "401": ErrUnsafe, "403": ErrInvalid, "999": ErrNotFound} {
		if _, err := p.Download(ctx, id); !errors.Is(err, want) || strings.Contains(err.Error(), "Subtitle") {
			t.Errorf("download %s = %v, want %v", id, err, want)
		}
	}
	for _, id := range []string{"402", "404"} {
		if _, err := p.Download(ctx, id); err == nil || strings.Contains(err.Error(), "sign in") || strings.Contains(err.Error(), "unavailable") {
			t.Errorf("download %s = %v", id, err)
		}
	}
	if len(*requests) != 5 || len(*leaked) != 0 {
		t.Errorf("requests = %q, other origin = %q", *requests, *leaked)
	}
	wrongKey := newTestSubsDump(t, server.URL+"/subsdump", "wrong-key")
	if _, err := wrongKey.Download(ctx, "201"); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "rejected") || strings.Contains(err.Error(), "wrong-key") {
		t.Errorf("wrong key = %v", err)
	}
	if _, err := newTestSubsDump(t, server.URL+"/subsdump", "").Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "requires an API key") {
		t.Errorf("missing key = %v", err)
	}
	for body, want := range map[string]string{
		`{"name":"Subsarr","api_version":"v1","ready":true}`:   "does not serve",
		`{"name":"SubsDump","api_version":"v2","ready":true}`:  "does not serve",
		`{"name":"SubsDump","api_version":"v1","ready":false}`: "still preparing",
	} {
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-API-Key") != "" {
				t.Errorf("unexpected API key header")
			}
			_, _ = w.Write([]byte(body))
		}))
		if _, err := newTestSubsDump(t, other.URL, "").Test(ctx); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v", body, err)
		}
		other.Close()
	}
}

func TestSubsDumpRequiresAValidServerURLAndSendsNothingWithout(t *testing.T) {
	ctx := context.Background()
	for _, endpoint := range []string{"subsdump.lan", "ftp://subsdump.lan", "http://user:pass@subsdump.lan", "http://subsdump.lan/?a=1", "http://subsdump.lan/?", "http://subsdump.lan/#", "http://subsdump.lan/api/v1"} {
		if _, err := normalizeProvider(Provider{Type: providerTypeSubsDump, Settings: map[string]string{"endpoint": endpoint, "apiKey": "secret-value"}}); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "pass") || strings.Contains(err.Error(), "secret-value") {
			t.Errorf("%s = %v", endpoint, err)
		}
	}
	draft, err := normalizeProvider(Provider{Type: providerTypeSubsDump, Enabled: true, Settings: map[string]string{"apiKey": "secret-value"}})
	if err != nil || usableProvider(draft) || draft.Settings["endpoint"] != "" {
		t.Fatalf("draft = %+v, %v", draft, err)
	}
	p, _ := newSubsDump(draft, nil)
	if _, err := p.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"en"}}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("search without a server = %v", err)
	}
	if _, err := p.Download(ctx, "101"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("download without a server = %v", err)
	}
	if _, err := p.Test(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("test without a server = %v", err)
	}
}

func TestSubsDumpDownloadsMatchesUnattendedFromAFreshClient(t *testing.T) {
	for _, tc := range []struct {
		kind, id, language, installed, archive string
	}{
		{KindMovie, "movie-1", "en", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt", "101"},
		{KindEpisode, "episode-1", "en", "TV/Show Name/Season 01/Show.Name.S01E02.1080p.WEB-DL.x264-Grp.en.srt", "201"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			server, requests, _ := newSubsDumpFixture(t)
			fixture := newServiceFixture(t, nil)
			ctx := context.Background()
			fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Second", SeriesID: "series-1",
				SeriesTitle: "Show Name", SeriesIMDbID: "tt1000001", Season: 1, Episode: 2, RootID: "tv", Path: "TV/Show Name/Season 01/Show.Name.S01E02.1080p.WEB-DL.x264-Grp.mkv", Size: 17}))
			if _, err := fixture.service.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			if probe, err := fixture.service.TestProvider(ctx, Provider{Type: providerTypeSubsDump, Settings: map[string]string{"apiKey": subsDumpKey}}); err != nil || probe.OK || probe.Error == "" || len(*requests) != 0 {
				t.Fatalf("testing a draft without a server = %+v, %v, %q", probe, err, *requests)
			}
			setProviders(t, fixture.service, Provider{ID: "subsdump", Name: "SubsDump", Type: providerTypeSubsDump, Enabled: true, Settings: map[string]string{"endpoint": server.URL + "/subsdump", "apiKey": subsDumpKey}})
			saved, err := fixture.service.Config(ctx)
			if err != nil || saved.Providers[0].Settings["apiKey"] != "" || !slices.Contains(saved.Providers[0].SecretsSet, "apiKey") {
				t.Fatalf("saved = %+v, %v", saved.Providers, err)
			}
			if probe, err := fixture.service.TestProvider(ctx, saved.Providers[0]); err != nil || !probe.OK {
				t.Fatalf("testing saved SubsDump settings = %+v, %v", probe, err)
			}
			if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: tc.language, HearingImpaired: HearingAvoid}}}); err != nil {
				t.Fatal(err)
			}
			cfg, err := fixture.service.store.Config(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cfg.AutoDownload = true
			fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: tc.kind, VideoID: tc.id, Language: tc.language})
			jobs, err := fixture.service.Jobs(ctx, true, 10)
			if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
				t.Fatalf("queued jobs = %+v, %v, %q", jobs, err, *requests)
			}
			*requests = nil
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
				t.Fatalf("job = %+v, %v, %q", stored, err, *requests)
			}
			data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed))
			if err != nil || string(data) != subsDumpSRT || !slices.Equal(*requests, []string{"/subsdump/api/v1/subtitles/" + tc.archive + "/archive?"}) {
				t.Fatalf("installed = %q, %v, %q", data, err, *requests)
			}
		})
	}
}
