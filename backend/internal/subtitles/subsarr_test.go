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
	"strings"
	"sync"
	"testing"
)

const (
	subsarrMovie   = "0b0b0b0b-0000-4000-8000-000000000001"
	subsarrCut     = "0b0b0b0b-0000-4000-8000-000000000002"
	subsarrHearing = "0b0b0b0b-0000-4000-8000-000000000003"
	subsarrEpisode = "0b0b0b0b-0000-4000-8000-000000000010"
	subsarrDouble  = "0b0b0b0b-0000-4000-8000-000000000011"
	subsarrMoved   = "0b0b0b0b-0000-4000-8000-0000000000a1"
	subsarrPage    = "0b0b0b0b-0000-4000-8000-0000000000a2"
	subsarrSRT     = "1\n00:00:01,000 --> 00:00:02,000\nHello, world.\n"
	subsarrIMDb    = "tt0133093"
)

func subsarrItemFixture(id, title, imdb, language string, hi bool, releases any, filename string) map[string]any {
	return map[string]any{"id": id, "subscene_id": "1", "title": title, "slug": "invented", "imdb_id": imdb, "language": language, "hi": hi,
		"author": "someone", "releases": releases, "filename": filename, "format": "srt", "downloads": 3,
		"download_url": "https://elsewhere.invalid/api/v1/subtitles/" + id + "/download"}
}

// subsarrFixtures serves an invented Subsarr server below /subsarr, as behind a reverse proxy, recording each request.
func subsarrFixtures(elsewhere string, requests *[]string) http.HandlerFunc {
	var mu sync.Mutex
	item := subsarrItemFixture
	searches := map[string][]map[string]any{
		"imdb_id=tt0133093&language=English&per_page=100": {
			item(subsarrMovie, "Localized Movie", subsarrIMDb, "english", false, []string{"Film.2020.1080p.WEB-DL.x264-Grp"}, "Film.2020.1080p.WEB-DL.x264-Grp.srt"),
			item(subsarrCut, "Film", subsarrIMDb, "english", false, "Film.2020.Directors.Cut.1080p.WEB-DL.x264-Grp", "film.srt"),
			item(subsarrHearing, "Film", "", "english", true, nil, "Film.2020.1080p.WEB-DL.x264-Grp.srt"),
			item("0b0b0b0b-0000-4000-8000-000000000004", "Film", subsarrIMDb, "english", false, []string{"Film.2019.1080p.WEB-DL"}, ""),
			item("0b0b0b0b-0000-4000-8000-000000000005", "Film", subsarrIMDb, "english", false, nil, "Film.S01E02.srt"),
			item("0b0b0b0b-0000-4000-8000-000000000006", "Film", "tt0000006", "english", false, nil, "Film.2020.srt"),
			{"id": subsarrPage, "title": "Film", "imdb_id": subsarrIMDb, "language": "English", "format": "sub", "filename": "Film.2020.1080p.WEB-DL.sub"},
			item("../../download", "Film", subsarrIMDb, "english", false, nil, "Film.2020.srt"),
		},
		"imdb_id=tt0133093&language=farsi_persian&per_page=100": {
			item("0b0b0b0b-0000-4000-8000-000000000007", "Film", subsarrIMDb, "farsi_persian", false, []string{"Film.2019.WEB"}, ""),
		},
		"language=farsi_persian&per_page=100&query=Film": {
			item("0b0b0b0b-0000-4000-8000-000000000008", "Film 2020", "", "farsi_persian", false, []string{"Film.1080p.WEB-DL"}, ""),
			item("0b0b0b0b-0000-4000-8000-000000000009", "Film", "tt0000009", "farsi_persian", false, []string{"Film.2.2020.WEB"}, ""),
		},
		"episode=2&language=English&per_page=100&query=Show+Name&season=1": {
			item(subsarrEpisode, "Show Name - First Season", "tt1000001", "english", false, []string{"Show.Name.S01E02.1080p.WEB-DL.x264-Grp"}, ""),
			item(subsarrDouble, "Show Name - First Season", "tt1000001", "english", false, []string{"Show.Name.S01E02E03.720p.HDTV"}, ""),
			item("0b0b0b0b-0000-4000-8000-000000000012", "Show Name - First Season", "tt1000001", "english", false, []string{"Show.Name.S01E020.720p"}, ""),
			item("0b0b0b0b-0000-4000-8000-000000000013", "Show Name Season 2", "tt1000001", "english", false, "Show.Name.S01E02.mixup", ""),
			item("0b0b0b0b-0000-4000-8000-000000000014", "Show Name Extra - First Season", "", "english", false, []string{"Show.Name.Extra.S01E02"}, ""),
			item("0b0b0b0b-0000-4000-8000-000000000015", "Show Name First Season", "", "English", false, []string{"Show.Name.S01E02.Bonus"}, "Show.Name.S01E02.SDH.srt"),
			item("0b0b0b0b-0000-4000-8000-000000000016", "Show Name - First Season", "tt1000001", "English", false, "Show.Name.S01E02", "Show.Name.S01E03.srt"),
		},
		"episode=2&language=English&per_page=100&query=Twin&season=1": {
			item("0b0b0b0b-0000-4000-8000-000000000020", "Twin", "tt2000001", "english", false, []string{"Twin.S01E02.1080p.WEB-DL"}, ""),
			item("0b0b0b0b-0000-4000-8000-000000000021", "Twin (2019)", "tt2000002", "english", false, []string{"Twin.2019.S01E02.1080p.WEB-DL"}, ""),
		},
	}
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests = append(*requests, r.URL.Path+"?"+r.URL.Query().Encode())
		mu.Unlock()
		switch rest := strings.TrimPrefix(r.URL.Path, "/subsarr/api/v1"); rest {
		case "/info":
			_, _ = w.Write([]byte(`{"name":"subsarr","description":"invented","version":"1.0.0"}`))
		case "/languages":
			_, _ = w.Write([]byte(`{"items":[{"name":"English","count":10},{"name":"farsi_persian","count":2}]}`))
		case "/subtitles/search":
			items, ok := searches[r.URL.Query().Encode()]
			if !ok {
				items = []map[string]any{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "total_items": len(items), "page": 1, "per_page": 100})
		case "/subtitles/" + subsarrMovie + "/download", "/subtitles/" + subsarrEpisode + "/download":
			w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL.x264-Grp.srt"`)
			_, _ = w.Write([]byte(subsarrSRT))
		case "/subtitles/" + subsarrMoved + "/download":
			http.Redirect(w, r, elsewhere+"/file.srt", http.StatusFound)
		case "/subtitles/" + subsarrPage + "/download":
			_, _ = w.Write([]byte("<html>sign in</html>"))
		default:
			http.Error(w, `{"error":"subtitle not found"}`, http.StatusNotFound)
		}
	}
}

func newSubsarrFixture(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	fastLimiters(t)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(subsarrSRT)) }))
	t.Cleanup(elsewhere.Close)
	requests := &[]string{}
	server := httptest.NewServer(subsarrFixtures(elsewhere.URL, requests))
	t.Cleanup(server.Close)
	return server, requests
}

func TestSubsarrSearchConfirmsTheTitleYearAndEpisode(t *testing.T) {
	server, requests := newSubsarrFixture(t)
	p, err := newSubsarr(Provider{ID: "subsarr", Name: "Subsarr", Settings: map[string]string{"endpoint": server.URL + "/subsarr/"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	summary := func(results []Result) []string {
		out := []string{}
		for _, result := range results {
			out = append(out, result.FileID[len(result.FileID)-2:]+" "+result.Language+" "+result.MatchedBy+" "+result.Release+map[bool]string{true: " hi"}[result.HI])
		}
		return out
	}
	for _, tc := range []struct {
		name     string
		query    SearchQuery
		want     []string
		requests []string
	}{
		{"movie by IMDb ID, then a title fallback for a language without usable hits",
			SearchQuery{Type: KindMovie, IMDbID: "TT0133093", Query: "Film", Year: 2020, Languages: []string{"en-US", "en", "fa"}},
			[]string{"01 en id Film.2020.1080p.WEB-DL.x264-Grp", "02 en title Film.2020.Directors.Cut.1080p.WEB-DL.x264-Grp", "03 en title Film.2020.1080p.WEB-DL.x264-Grp hi", "08 fa title Film.1080p.WEB-DL"},
			[]string{"/subsarr/api/v1/languages?", "/subsarr/api/v1/subtitles/search?imdb_id=tt0133093&language=English&per_page=100",
				"/subsarr/api/v1/subtitles/search?imdb_id=tt0133093&language=farsi_persian&per_page=100",
				"/subsarr/api/v1/subtitles/search?language=farsi_persian&per_page=100&query=Film"}},
		{"episode by title without an IMDb ID",
			SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 1, Episode: 2, Languages: []string{"en"}},
			[]string{"10 en id Show.Name.S01E02.1080p.WEB-DL.x264-Grp", "11 en title Show.Name.S01E02E03.720p.HDTV", "15 en id Show.Name.S01E02.Bonus hi"},
			[]string{"/subsarr/api/v1/languages?", "/subsarr/api/v1/subtitles/search?episode=2&language=English&per_page=100&query=Show+Name&season=1"}},
		{"two series share the title",
			SearchQuery{Type: KindEpisode, Query: "Twin", Season: 1, Episode: 2, Languages: []string{"en"}},
			[]string{"20 en title Twin.S01E02.1080p.WEB-DL", "21 en title Twin.2019.S01E02.1080p.WEB-DL"},
			[]string{"/subsarr/api/v1/languages?", "/subsarr/api/v1/subtitles/search?episode=2&language=English&per_page=100&query=Twin&season=1"}},
		{"unsupported language", SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"tlh"}}, []string{}, nil},
	} {
		*requests = nil
		results, err := p.Search(ctx, tc.query)
		if err != nil || !slices.Equal(summary(results), tc.want) || !slices.Equal(*requests, tc.requests) {
			t.Fatalf("%s: %q, %v, %q", tc.name, summary(results), err, *requests)
		}
	}
}

func TestSubsarrLanguageSlugs(t *testing.T) {
	for language, want := range map[string][2]string{"en-GB": {"english", "en"}, "pt-BR": {"brazilian_portuguese", "pt-BR"}, "pt": {"portuguese", "pt"},
		"es-419": {"spanish", "es"}, "zh-Hant": {"chinese_bg_code", "zh"}, "uk": {"ukranian", "uk"}, "km": {"cambodian-khmer", "km"},
		"eo": {"esperanto", "eo"}, "se": {"northen_sami", "se"}, "yo": {"yoruba", "yo"}, "fa": {"farsi_persian", "fa"}} {
		if got := subsarrName(language); got != want[0] || subsarrLanguage(got) != want[1] {
			t.Errorf("%s = %q, back %q", language, got, subsarrLanguage(got))
		}
	}
}

func TestSubsarrDownloadUsesTheConfiguredServerOnly(t *testing.T) {
	server, requests := newSubsarrFixture(t)
	p, err := newSubsarr(Provider{ID: "subsarr", Name: "Subsarr", Settings: map[string]string{"endpoint": server.URL + "/subsarr"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if message, err := p.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
	got, err := p.Download(ctx, strings.ToUpper(subsarrMovie))
	if err != nil || string(got.Data) != subsarrSRT || got.FileName != "Film.2020.1080p.WEB-DL.x264-Grp.srt" {
		t.Fatalf("download = %+v, %v", got, err)
	}
	*requests = nil
	for id, want := range map[string]error{"../info": ErrInvalid, subsarrMoved: ErrUnsafe, "0b0b0b0b-0000-4000-8000-0000000000ff": ErrNotFound} {
		if _, err := p.Download(ctx, id); !errors.Is(err, want) || strings.Contains(err.Error(), "subtitle not found") {
			t.Errorf("download %s = %v, want %v", id, err, want)
		}
	}
	if _, err := p.Download(ctx, subsarrPage); err == nil || strings.Contains(err.Error(), "sign in") {
		t.Errorf("a web page instead of a file = %v", err)
	}
	if len(*requests) != 3 {
		t.Errorf("requests = %q", *requests)
	}
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"name":"other"}`)) }))
	defer wrong.Close()
	other, _ := newSubsarr(Provider{Settings: map[string]string{"endpoint": wrong.URL}}, nil)
	if _, err := other.Test(ctx); err == nil {
		t.Error("a server that is not Subsarr passed the test")
	}
}

func TestSubsarrRequiresAValidServerURLAndSendsNothingWithout(t *testing.T) {
	ctx := context.Background()
	for _, endpoint := range []string{"subsarr.lan", "ftp://subsarr.lan", "http://user:pass@subsarr.lan", "http://subsarr.lan/?a=1", "http://subsarr.lan/?", "http://subsarr.lan/#", "http://subsarr.lan/api/v1"} {
		if _, err := normalizeProvider(Provider{Type: providerTypeSubsarr, Settings: map[string]string{"endpoint": endpoint}}); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "pass") {
			t.Errorf("%s = %v", endpoint, err)
		}
	}
	draft, err := normalizeProvider(Provider{Type: providerTypeSubsarr, Enabled: true})
	if err != nil || usableProvider(draft) || draft.Settings["endpoint"] != "" {
		t.Fatalf("draft = %+v, %v", draft, err)
	}
	p, _ := newSubsarr(draft, nil)
	if _, err := p.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"en"}}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("search without a server = %v", err)
	}
	if _, err := p.Download(ctx, subsarrMovie); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("download without a server = %v", err)
	}
	if _, err := p.Test(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("test without a server = %v", err)
	}
}

func TestSubsarrDownloadsAnIMDbMatchUnattendedFromAFreshClient(t *testing.T) {
	server, requests := newSubsarrFixture(t)
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if probe, err := fixture.service.TestProvider(ctx, Provider{Type: providerTypeSubsarr}); err != nil || probe.OK || probe.Error == "" || len(*requests) != 0 {
		t.Fatalf("testing a draft without a server = %+v, %v, %q", probe, err, *requests)
	}
	setProviders(t, fixture.service, Provider{ID: "subsarr", Name: "Subsarr", Type: providerTypeSubsarr, Enabled: true, Settings: map[string]string{"endpoint": server.URL + "/subsarr"}})
	saved, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if probe, err := fixture.service.TestProvider(ctx, saved.Providers[0]); err != nil || !probe.OK {
		t.Fatalf("testing saved Subsarr settings = %+v, %v", probe, err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en", HearingImpaired: HearingAvoid}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "en"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v, %q", jobs, err, *requests)
	}
	*requests = nil
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v, %q", stored, err, *requests)
	}
	data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"))
	if err != nil || !strings.Contains(string(data), "Hello, world.") || !slices.Equal(*requests, []string{"/subsarr/api/v1/subtitles/" + subsarrMovie + "/download?"}) {
		t.Fatalf("installed = %q, %v, %q", data, err, *requests)
	}
}
