package subtitles

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProvider is a second provider type that talks to a controlled server with a token header.
type fakeProvider struct {
	cfg    Provider
	client *http.Client
}

func (p fakeProvider) ID() string   { return p.cfg.ID }
func (p fakeProvider) Name() string { return p.cfg.Name }

func (p fakeProvider) call(ctx context.Context, path string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.cfg.Settings["server"]+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("X-Token", p.cfg.Settings["token"])
	response, err := p.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: fake provider refused the token", ErrNotConfigured)
	}
	return nil
}

func (p fakeProvider) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	if err := p.call(ctx, "/search/"+p.cfg.ID); err != nil {
		return nil, err
	}
	return []Result{{ProviderID: p.cfg.ID, ProviderName: p.cfg.Name, FileID: p.cfg.ID + "-1", Language: "en", Format: "srt"}}, nil
}

func (p fakeProvider) Download(ctx context.Context, fileID string) (Downloaded, error) {
	return Downloaded{}, errors.New("not used")
}

func (p fakeProvider) Test(ctx context.Context) (string, error) {
	return "token accepted", p.call(ctx, "/test")
}

// registerFakeProvider adds a movies-only type and returns the server's request log as "path token" lines.
func registerFakeProvider(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.URL.Path+" "+r.Header.Get("X-Token"))
		mu.Unlock()
		if r.Header.Get("X-Token") != "fake-secret" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(server.Close)
	saved := providerTypes
	providerTypes = append(slices.Clip(providerTypes), ProviderType{
		ID: "fakesubs", Name: "Fake Subs", Description: "A controlled test provider.", Movies: true,
		Fields: []ProviderField{
			{Key: "token", Label: "Token", Secret: true, Required: true},
			{Key: "server", Label: "Server", Default: server.URL},
		},
		open: func(cfg Provider, client *http.Client) (provider, error) {
			if client == nil {
				client = http.DefaultClient
			}
			return fakeProvider{cfg: cfg, client: client}, nil
		},
	})
	t.Cleanup(func() { providerTypes = saved })
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

func TestSecondProviderTypeAddsTestsAndSearchesInOrder(t *testing.T) {
	_, calls := registerFakeProvider(t)
	fixture, handler := apiFixture(t)
	ctx := context.Background()

	status, raw := apiRequest(t, handler, http.MethodGet, "/api/v1/subtitles/provider-types", "")
	var types []ProviderType
	if err := json.Unmarshal(raw, &types); status != http.StatusOK || err != nil || len(types) != len(providerTypes) || types[len(types)-1].ID != "fakesubs" || !types[len(types)-1].Fields[0].Secret || types[len(types)-1].TV {
		t.Fatalf("provider types: %d %s", status, raw)
	}
	if beta := types[8]; beta.ID != providerTypeBetaSeries || beta.Movies || !beta.TV || beta.Fields[0].Key != "apiKey" || !beta.Fields[0].Secret || !beta.Fields[0].Required {
		t.Fatalf("BetaSeries type = %+v", beta)
	}
	for i, id := range map[int]string{0: providerTypeOpenSubtitles, 1: providerTypeSubDL, 2: providerTypeSubsource, 6: providerTypeSubsRo, 7: providerTypeSubX, 9: providerTypeAssrt, 10: providerTypePrijevodi} {
		if types[i].ID != id || !types[i].Movies || !types[i].TV || types[i].Fields[0].Key != "apiKey" || !types[i].Fields[0].Secret || !types[i].Fields[0].Required {
			t.Fatalf("provider type %d = %+v", i, types[i])
		}
	}
	if titlovi := types[11]; titlovi.ID != providerTypeTitlovi || !titlovi.Movies || !titlovi.TV || len(titlovi.Fields) != 3 || titlovi.Fields[0].Key != "username" || titlovi.Fields[0].Secret ||
		!titlovi.Fields[0].Required || titlovi.Fields[1].Key != "password" || !titlovi.Fields[1].Secret || !titlovi.Fields[1].Required || titlovi.Fields[2].Default != titloviEndpoint {
		t.Fatalf("Titlovi type = %+v", titlovi)
	}
	for i, check := range map[int][3]string{12: {providerTypeHDBits, "username", "passkey"}, 13: {providerTypeLegendasNet, "email", "password"}, 17: {providerTypeNapisy24, "username", "password"}} {
		if kind := types[i]; kind.ID != check[0] || !kind.Movies || !kind.TV || len(kind.Fields) != 3 || kind.Fields[0].Key != check[1] || kind.Fields[0].Secret || !kind.Fields[0].Required ||
			kind.Fields[1].Key != check[2] || !kind.Fields[1].Secret || !kind.Fields[1].Required || kind.Fields[2].Key != "endpoint" || kind.Fields[2].Default == "" {
			t.Fatalf("provider type %d = %+v", i, kind)
		}
	}
	for i, check := range map[int][3]string{14: {providerTypeSubtis, subtisEndpoint}, 15: {providerTypeWizdom, wizdomEndpoint}} {
		if kind := types[i]; kind.ID != check[0] || !kind.Movies || kind.TV != (i == 15) || len(kind.Fields) != 1 || kind.Fields[0].Key != "endpoint" || kind.Fields[0].Required || kind.Fields[0].Default != check[1] {
			t.Fatalf("provider type %d = %+v", i, kind)
		}
	}
	for i, check := range map[int][3]string{18: {providerTypeSuperSubtitles, superSubtitlesEndpoint}, 19: {providerTypeSubtitulamos, subtitulamosEndpoint}, 20: {providerTypeTVSubtitles, tvSubtitlesEndpoint},
		21: {providerTypeTitrari, titrariEndpoint}, 22: {providerTypeSubtitrariNoi, subtitrariNoiEndpoint}, 23: {providerTypeGreekSubs, greekSubsEndpoint},
		24: {providerTypeGreekSubtitles, greekSubtitlesEndpoint}, 25: {providerTypeVladoon, vladoonEndpoint}, 26: {providerTypeBayflix, bayflixEndpoint}} {
		if kind := types[i]; kind.ID != check[0] || kind.Movies != (i == 18 || i > 20) || !kind.TV || len(kind.Fields) != 1 || kind.Fields[0].Key != "endpoint" || kind.Fields[0].Required || kind.Fields[0].Default != check[1] {
			t.Fatalf("provider type %d = %+v", i, kind)
		}
	}
	if kind := types[16]; kind.ID != providerTypeNapiProjekt || !kind.Movies || !kind.TV || len(kind.Fields) != 1 || kind.Fields[0].Key != "endpoint" || kind.Fields[0].Required || kind.Fields[0].Default != napiProjektEndpoint {
		t.Fatalf("NapiProjekt type = %+v", kind)
	}
	if fields := types[1].Fields; len(fields) != 2 || fields[1].Key != "endpoint" || fields[1].Default != subDLEndpoint || types[2].Fields[1].Default != subsourceEndpoint {
		t.Fatalf("SubDL and Subsource fields = %+v %+v", types[1].Fields, types[2].Fields)
	}
	for i, id := range []string{providerTypeSubsSab, providerTypeSubsunacs} {
		if kind := types[3+i]; kind.ID != id || !kind.Movies || !kind.TV || len(kind.Fields) != 1 || kind.Fields[0].Key != "endpoint" || kind.Fields[0].Required || kind.Fields[0].Default == "" {
			t.Fatalf("Bulgarian site type %d = %+v", i, kind)
		}
	}
	if kind := types[5]; kind.ID != providerTypeSubvault || kind.Movies || !kind.TV || len(kind.Fields) != 1 || kind.Fields[0].Key != "endpoint" || kind.Fields[0].Default != subvaultEndpoint {
		t.Fatalf("Subvault type = %+v", kind)
	}

	// A draft is tested without saving; nothing is stored yet, so a blank token cannot borrow one.
	status, raw = apiRequest(t, handler, http.MethodPost, "/api/v1/subtitles/providers/test", `{"id":"fake-a","type":"fakesubs","name":"A","enabled":true,"settings":{"token":"fake-secret"}}`)
	if status != http.StatusOK || !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("draft test: %d %s", status, raw)
	}
	if cfg, _ := fixture.service.store.Config(ctx); len(cfg.Providers) != 1 || cfg.Providers[0].Type != providerTypeOpenSubtitles {
		t.Fatalf("a draft test must not save: %+v", cfg.Providers)
	}
	status, raw = apiRequest(t, handler, http.MethodPost, "/api/v1/subtitles/providers/test", `{"id":"fake-a","type":"fakesubs","settings":{"token":"wrong"},"bogus":1}`)
	if status != http.StatusBadRequest {
		t.Fatalf("unknown draft fields must be refused: %d %s", status, raw)
	}

	// Two accounts of the new type are saved in order, ahead of OpenSubtitles.
	body := `{"providers":[` +
		`{"id":"fake-b","type":"fakesubs","name":"B","enabled":true,"settings":{"token":"fake-secret"}},` +
		`{"id":"fake-a","type":"fakesubs","name":"A","enabled":true,"settings":{"token":"fake-secret"}},` +
		`{"id":"opensubtitles","type":"opensubtitles","name":"OpenSubtitles","enabled":true,"settings":{}}]}`
	status, raw = apiRequest(t, handler, http.MethodPut, "/api/v1/subtitle-config", body)
	if status != http.StatusOK || strings.Contains(string(raw), "fake-secret") {
		t.Fatalf("save: %d %s", status, raw)
	}
	view, err := fixture.service.Config(ctx)
	if err != nil || len(view.Providers) != 3 || view.Providers[0].ID != "fake-b" || !slices.Equal(view.Providers[1].SecretsSet, []string{"token"}) || view.Providers[1].Settings["server"] == "" {
		t.Fatalf("saved view = %+v, %v", view.Providers, err)
	}
	status, raw = apiRequest(t, handler, http.MethodGet, "/api/v1/subtitles/providers", "")
	if status != http.StatusOK || strings.Count(string(raw), `"configured":true`) != 2 {
		t.Fatalf("statuses: %d %s", status, raw)
	}

	// A saved row tests with its stored token when only non-connection fields change.
	fixture.service.noteProviderError("fake-a", ErrRateLimited)
	draft, _ := json.Marshal(Provider{ID: "fake-a", Type: "fakesubs", Name: "Renamed", Enabled: false, Settings: view.Providers[1].Settings})
	status, raw = apiRequest(t, handler, http.MethodPost, "/api/v1/subtitles/providers/test", string(draft))
	if status != http.StatusOK || !strings.Contains(string(raw), `"ok":true`) || !strings.Contains(string(raw), "token accepted") {
		t.Fatalf("stored-secret test: %d %s", status, raw)
	}

	// Pointing the row elsewhere, or at another type, must not send the stored token there.
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "" {
			t.Errorf("the stored token reached another server")
		}
	}))
	defer elsewhere.Close()
	draft, _ = json.Marshal(Provider{ID: "fake-a", Type: "fakesubs", Name: "A", Settings: map[string]string{"server": elsewhere.URL}})
	status, raw = apiRequest(t, handler, http.MethodPost, "/api/v1/subtitles/providers/test", string(draft))
	if status != http.StatusOK || !strings.Contains(string(raw), "Add the Fake Subs Token") {
		t.Fatalf("redirected test: %d %s", status, raw)
	}
	draft, _ = json.Marshal(Provider{ID: "fake-a", Type: providerTypeOpenSubtitles, Name: "A", Settings: map[string]string{"endpoint": elsewhere.URL}})
	status, raw = apiRequest(t, handler, http.MethodPost, "/api/v1/subtitles/providers/test", string(draft))
	if status != http.StatusOK || !strings.Contains(string(raw), "Add the OpenSubtitles API key") || strings.Contains(string(raw), "fake-secret") {
		t.Fatalf("retyped test: %d %s", status, raw)
	}
	status, raw = apiRequest(t, handler, http.MethodGet, "/api/v1/subtitles/providers", "")
	if status != http.StatusOK || strings.Contains(string(raw), `"lastError"`) || strings.Contains(string(raw), `"rateLimited":true`) {
		t.Fatalf("the saved test should clear the failure and other drafts should leave it cleared: %d %s", status, raw)
	}

	// Search asks the providers in saved order; OpenSubtitles has no key and is skipped.
	before := len(calls())
	outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "en"}})
	if err != nil || len(outcome.Results) != 2 || len(outcome.Warnings) != 0 {
		t.Fatalf("search = %+v, %v", outcome, err)
	}
	if got := calls()[before:]; !slices.Equal(got, []string{"/search/fake-b fake-secret", "/search/fake-a fake-secret"}) {
		t.Fatalf("search calls = %v", got)
	}
	stored, _ := fixture.service.store.Config(ctx)
	if len(fixture.service.configuredProviders(stored, KindEpisode, manualSearch)) != 0 {
		t.Fatal("a movies-only provider must not search episodes")
	}

	// A full list with custom endpoints can exceed the old 64 KiB request limit.
	endpoint := "https://subs.example.test/" + strings.Repeat("a", 1024)
	rows := make([]string, 64)
	for i := range rows {
		kind := []string{providerTypeSubsRo, providerTypeSubX}[i%2]
		rows[i] = fmt.Sprintf(`{"id":"row-%02d","type":%q,"name":"Row %d","enabled":true,"settings":{"apiKey":"key-%d","endpoint":%q}}`, i, kind, i, i, endpoint)
	}
	status, raw = apiRequest(t, handler, http.MethodPut, "/api/v1/subtitle-config", `{"providers":[`+strings.Join(rows, ",")+`]}`)
	if status != http.StatusOK || strings.Contains(string(raw), "key-") {
		t.Fatalf("save many: %d %s", status, raw)
	}
	_, raw = apiRequest(t, handler, http.MethodGet, "/api/v1/subtitle-config", "")
	if status, raw = apiRequest(t, handler, http.MethodPut, "/api/v1/subtitle-config", string(raw)); status != http.StatusOK {
		t.Fatalf("resave many: %d %s", status, raw)
	}
	stored, err = fixture.service.store.Config(ctx)
	if err != nil || len(stored.Providers) != len(rows) {
		t.Fatalf("stored %d rows: %v", len(stored.Providers), err)
	}
	for i, row := range stored.Providers {
		if row.ID != fmt.Sprintf("row-%02d", i) || row.Settings["apiKey"] != fmt.Sprintf("key-%d", i) || row.Settings["endpoint"] != endpoint {
			t.Fatalf("provider %d lost its order or settings", i)
		}
	}

	// Every provider can be removed without the default coming back.
	if _, err := fixture.service.SetConfig(ctx, Config{Providers: []Provider{}}); err != nil {
		t.Fatal(err)
	}
	if cfg, err := fixture.service.Config(ctx); err != nil || cfg.Providers == nil || len(cfg.Providers) != 0 {
		t.Fatalf("emptied providers = %+v, %v", cfg.Providers, err)
	}
}

func TestStoredOpenSubtitlesConfigLoadsUnchanged(t *testing.T) {
	fixture, handler := apiFixture(t)
	ctx := context.Background()
	legacy := `{"enabled":true,"cutoffScore":70,"providers":[{"id":"opensubtitles","name":"My OpenSubtitles","type":"opensubtitles",` +
		`"endpoint":"https://os.example.test/api/v1","username":"user","password":"hunter2","apiKey":"top-secret","enabled":true}]}`
	if _, err := fixture.pool.Exec(ctx, `UPDATE subtitle_config SET data = ?1, updated_at = ?2`, legacy, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	status, raw := apiRequest(t, handler, http.MethodGet, "/api/v1/subtitle-config", "")
	if status != http.StatusOK || strings.Contains(string(raw), "top-secret") || strings.Contains(string(raw), "hunter2") {
		t.Fatalf("config: %d %s", status, raw)
	}
	var view Config
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	item := view.Providers[0]
	if item.Name != "My OpenSubtitles" || item.Settings["endpoint"] != "https://os.example.test/api/v1" || item.Settings["username"] != "user" || !slices.Equal(item.SecretsSet, []string{"apiKey", "password"}) {
		t.Fatalf("legacy provider view = %+v", item)
	}
	// Resaving the view unchanged keeps every credential and the endpoint.
	if _, err := fixture.service.SetConfig(ctx, view); err != nil {
		t.Fatal(err)
	}
	stored, err := fixture.service.store.Config(ctx)
	want := map[string]string{"endpoint": "https://os.example.test/api/v1", "username": "user", "password": "hunter2", "apiKey": "top-secret"}
	if err != nil || len(stored.Providers) != 1 || fmt.Sprint(stored.Providers[0].Settings) != fmt.Sprint(want) || stored.CutoffScore != 70 {
		t.Fatalf("stored = %+v, %v", stored.Providers, err)
	}
	view.Providers[0].Settings["endpoint"] = "https://other.example.test/api/v1"
	if _, err := fixture.service.SetConfig(ctx, view); !errors.Is(err, ErrInvalid) {
		t.Fatalf("changing the endpoint must require fresh credentials: %v", err)
	}
	fixture.service.noteProviderError(item.ID, ErrRateLimited)
	delete(item.Settings, "username")
	item.Settings["apiKey"] = "replacement"
	saved, err := fixture.service.SetConfig(ctx, view)
	if err != nil || !slices.Equal(saved.Providers[0].SecretsSet, []string{"apiKey"}) {
		t.Fatalf("the old password must not follow the endpoint change: %+v, %v", saved.Providers, err)
	}
	statuses, err := fixture.service.Providers(ctx)
	if err != nil || len(statuses) != 1 || statuses[0].LastError != "" || statuses[0].RateLimited {
		t.Fatalf("a new connection inherited the old failure: %+v, %v", statuses, err)
	}
}

func TestSearchMergesOpenSubtitlesAndSubDLAndWarnsAboutAFailingProvider(t *testing.T) {
	fastLimiters(t)
	osHits := 0
	opensubs := httptest.NewServer(openSubtitlesFixture(t, testSRT, &osHits))
	defer opensubs.Close()
	subDLStatus := http.StatusOK
	subdl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/subtitles/search" || r.URL.Query().Get("imdb_id") != "tt0133093" {
			t.Errorf("unexpected SubDL request %s", r.URL)
		}
		if subDLStatus != http.StatusOK {
			w.WriteHeader(subDLStatus)
			serveFixture(t, w, "subdl/unauthorized.json")
			return
		}
		serveFixture(t, w, "subdl/search_movie.json")
	}))
	defer subdl.Close()
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	cfg, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = []Provider{
		{ID: "opensubtitles", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles, Enabled: true, Settings: map[string]string{"endpoint": opensubs.URL, "apiKey": "test-key"}},
		{ID: "subdl", Name: "SubDL", Type: providerTypeSubDL, Enabled: true, Settings: map[string]string{"endpoint": subdl.URL, "apiKey": "merge-" + t.Name()}},
	}
	if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "en", HearingImpaired: HearingAny}})
	if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != 3 {
		t.Fatalf("merged search = %+v, %v", outcome, err)
	}
	order := []string{}
	for i, result := range outcome.Results {
		order = append(order, result.ProviderID+"/"+result.FileID)
		if i > 0 && result.Score > outcome.Results[i-1].Score {
			t.Fatalf("results are not ranked by score: %+v", outcome.Results)
		}
	}
	// Both 1080p WEB releases agree with the file; the 720p Blu-ray from SubDL ranks last.
	if order[2] != "subdl/cD7fG9" || !slices.Contains(order, "opensubtitles/42") || !slices.Contains(order, "subdl/aB3dE5") {
		t.Fatalf("merged order = %v", order)
	}

	subDLStatus = http.StatusUnauthorized
	outcome, err = fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "en", HearingImpaired: HearingAny}})
	if err != nil || len(outcome.Results) != 1 || outcome.Results[0].ProviderID != "opensubtitles" || len(outcome.Warnings) != 1 ||
		!strings.HasPrefix(outcome.Warnings[0], "SubDL: ") || strings.Contains(outcome.Warnings[0], "merge-") {
		t.Fatalf("a failing provider must only add a warning: %+v, %v", outcome, err)
	}
	if pauses := fixture.service.providerPauses(ctx); len(pauses) != 0 {
		t.Fatalf("a rejected key must not pause the provider: %+v", pauses)
	}
}

func TestBulgarianSearchRanksSitesBesideOpenSubtitlesAndSkipsThemForOtherLanguages(t *testing.T) {
	fastLimiters(t)
	opensubs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"attributes":{"language":"bg","download_count":5,"release":"Film.2020.DVDRip-OLD","files":[{"file_id":42,"file_name":"film.bg"}]}}]}`))
	}))
	defer opensubs.Close()
	siteHits := map[string]int{}
	site := func(kind string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			siteHits[kind]++
			if r.FormValue("l") == "1" || r.FormValue("select-language") == "1" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			serveWindows1251(t, w, kind+"/search_movie.html")
		}))
	}
	sab, sunacs := site(providerTypeSubsSab), site(providerTypeSubsunacs)
	defer sab.Close()
	defer sunacs.Close()
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	cfg, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = []Provider{
		{ID: "opensubtitles", Name: "OpenSubtitles", Type: providerTypeOpenSubtitles, Enabled: true, Settings: map[string]string{"endpoint": opensubs.URL, "apiKey": "test-key"}},
		{ID: "sab", Name: "Subs.sab.bz", Type: providerTypeSubsSab, Enabled: true, Settings: map[string]string{"endpoint": sab.URL}},
		{ID: "sunacs", Name: "Subsunacs", Type: providerTypeSubsunacs, Enabled: true, Settings: map[string]string{"endpoint": sunacs.URL}},
	}
	if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "bg", HearingImpaired: HearingAny}})
	if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != 5 {
		t.Fatalf("Bulgarian search = %+v, %v", outcome, err)
	}
	order := []string{}
	for i, result := range outcome.Results {
		order = append(order, result.ProviderID+"/"+result.FileID)
		if i > 0 && result.Score > outcome.Results[i-1].Score {
			t.Fatalf("results are not ranked by score: %+v", outcome.Results)
		}
	}
	// The WEB-DL release agrees with the WEBDL-1080p file's source and the Blu-ray with its resolution.
	if order[0] != "sunacs/Film-15041" || order[1] != "sab/7212" || !slices.Contains(order, "opensubtitles/42") {
		t.Fatalf("Bulgarian order = %v", order)
	}

	outcome, err = fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "bg"}, {Code: "en"}})
	if err != nil || len(outcome.Warnings) != 2 || len(outcome.Results) != 5 {
		t.Fatalf("a failed English search lost Bulgarian results: %+v, %v", outcome, err)
	}

	before := maps.Clone(siteHits)
	if _, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "fr"}}); err != nil || !maps.Equal(before, siteHits) {
		t.Fatalf("a French search contacted the Bulgarian sites: %v, %v", siteHits, err)
	}
	cfg.Providers = cfg.Providers[1:]
	if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SearchMissing(ctx, SearchMissingRequest{MovieID: "movie-1"}); err != nil {
		t.Fatalf("the Bulgarian sites alone can search for missing subtitles: %v", err)
	}
}

func TestSubsRoAndSubXRankAndDownloadThroughTheService(t *testing.T) {
	fastLimiters(t)
	subsro := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveFixture(t, w, "subsro/search_movie.json")
	}))
	defer subsro.Close()
	subx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/subtitles/0b6f2c1e-8a4d-4f1e-9c3b-2d5e6f7a8b01/download" {
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.es.srt", data: []byte(testSRT)}))
			return
		}
		serveFixture(t, w, "subx/search_movie.json")
	}))
	defer subx.Close()
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	cfg, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = []Provider{
		{ID: "subsro", Name: "Subs.ro", Type: providerTypeSubsRo, Enabled: true, Settings: map[string]string{"endpoint": subsro.URL, "apiKey": "ro-" + t.Name()}},
		{ID: "subx", Name: "SubX", Type: providerTypeSubX, Enabled: true, Settings: map[string]string{"endpoint": subx.URL, "apiKey": "x-" + t.Name()}},
	}
	if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}

	// The release named for the WEBDL-1080p file outranks the uploader's free-text note and alone qualifies for automatic download.
	for language, want := range map[string][]string{"ro": {"subsro/101", "subsro/102"}, "es": {"subx/0b6f2c1e-8a4d-4f1e-9c3b-2d5e6f7a8b01", "subx/0b6f2c1e-8a4d-4f1e-9c3b-2d5e6f7a8b02"}} {
		outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: language, HearingImpaired: HearingAny}})
		if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != 2 {
			t.Fatalf("%s search = %+v, %v", language, outcome, err)
		}
		got := []string{outcome.Results[0].ProviderID + "/" + outcome.Results[0].FileID, outcome.Results[1].ProviderID + "/" + outcome.Results[1].FileID}
		if !slices.Equal(got, want) || !outcome.Results[0].automatic || outcome.Results[1].automatic || outcome.Results[0].MatchedBy != matchRelease {
			t.Fatalf("%s ranking = %v %+v", language, got, outcome.Results)
		}
	}

	best := DownloadRequest{ProviderID: "subx", FileID: "0b6f2c1e-8a4d-4f1e-9c3b-2d5e6f7a8b01", Language: "es"}
	job, err := fixture.service.Download(ctx, KindMovie, "movie-1", best)
	if err != nil {
		t.Fatal(err)
	}
	fixture.service.execute(ctx, job)
	if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies", "Film (2020)", "Film (2020) [WEBDL-1080p].es.srt")); err != nil || string(data) != testSRT {
		t.Fatalf("installed sidecar = %q, %v", data, err)
	}
}

func TestBetaSeriesAndAssrtRankAndDownloadThroughTheService(t *testing.T) {
	fastLimiters(t)
	betaseries := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shows/display":
			serveLinked(t, w, r, "betaseries/show.json")
		case "/shows/episodes":
			serveLinked(t, w, r, "betaseries/episodes.json")
		case "/subtitles/episode":
			serveLinked(t, w, r, "betaseries/subtitles_episode.json")
		case "/srt/71":
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected BetaSeries request %s", r.URL)
		}
	}))
	defer betaseries.Close()
	assrt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query().Get("q"); {
		case q == "Film 2020":
			serveLinked(t, w, r, "assrt/search_movie.json")
		case q == "Show S02E03":
			serveLinked(t, w, r, "assrt/search_empty.json")
		case q == "Show":
			serveLinked(t, w, r, "assrt/search_show.json")
		case r.URL.Path == "/v1/sub/detail":
			serveLinked(t, w, r, "assrt/detail_800001.json")
		case strings.HasPrefix(r.URL.Path, "/onthefly/800001/-/2/"):
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected Assrt request %s", r.URL)
		}
	}))
	defer assrt.Close()
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Episode", SeriesID: "series-1", SeriesTitle: "Show", SeriesIMDbID: "tt0903747",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show/Season 02/Show.S02E03.720p.HDTV-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service,
		Provider{ID: "betaseries", Name: "BetaSeries", Type: providerTypeBetaSeries, Enabled: true, Settings: map[string]string{"endpoint": betaseries.URL, "apiKey": "bs-" + t.Name()}},
		Provider{ID: "assrt", Name: "Assrt", Type: providerTypeAssrt, Enabled: true, Settings: map[string]string{"endpoint": assrt.URL + "/v1", "apiKey": "as-" + t.Name()}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}

	// Only single-language files named for the release qualify; a bilingual file, a machine translation and season pack files,
	// which tie and sort by ID, stay manual.
	for _, check := range []struct {
		kind, id, language string
		want               []string
	}{
		{KindMovie, "movie-1", "zh-Hans", []string{"assrt/700001-" + assrtFileKey("Film.2020.1080p.WEB-DL-GRP.chs.srt"), "assrt/700001-" + assrtFileKey("Film.2020.1080p.WEB-DL-GRP.chs&eng.ass"), "assrt/700005"}},
		{KindMovie, "movie-1", "zh-Hant", []string{"assrt/700001-" + assrtFileKey("Film.2020.1080p.WEB-DL-GRP.cht.srt")}},
		{KindEpisode, "episode-1", "en", []string{"betaseries/5001-71"}},
		{KindEpisode, "episode-1", "zh", []string{"assrt/800002-" + assrtFileKey("Show.S02E03.720p.HDTV-GRP.srt"), "assrt/800001-" + assrtFileKey("Show.S02E03.cht.srt"), "assrt/800001-" + assrtFileKey("Show.S02E03.chs.srt")}},
	} {
		outcome, err := fixture.service.Search(ctx, check.kind, check.id, []LanguagePreference{{Code: check.language, HearingImpaired: HearingAny}})
		if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != len(check.want) {
			t.Fatalf("%s %s search = %+v, %v", check.id, check.language, outcome, err)
		}
		if best := outcome.Results[0]; best.Score < defaultCutoffScore {
			t.Fatalf("%s %s scored %d, below the default cutoff", best.ProviderID, best.Release, best.Score)
		}
		for i, result := range outcome.Results {
			if got := result.ProviderID + "/" + result.FileID; got != check.want[i] || result.automatic != (i == 0) || result.verifiedOnly != (i > 0) {
				t.Fatalf("%s %s result %d = %s automatic %v manual-only %v, want %s first and alone automatic", check.id, check.language, i, got, result.automatic, result.verifiedOnly, check.want[i])
			}
		}
	}

	for request, sidecar := range map[DownloadRequest]string{
		{ProviderID: "betaseries", FileID: "5001-71", Language: "en"}:                                       "Show.S02E03.720p.HDTV-GRP.en.srt",
		{ProviderID: "assrt", FileID: "800001-" + assrtFileKey("Show.S02E03.chs.srt"), Language: "zh-Hans"}: "Show.S02E03.720p.HDTV-GRP.zh-Hans.srt",
	} {
		job, err := fixture.service.Download(ctx, KindEpisode, "episode-1", request)
		if err != nil {
			t.Fatal(err)
		}
		fixture.service.execute(ctx, job)
		if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("%s job = %+v, %v", request.ProviderID, stored, err)
		}
		if data, err := os.ReadFile(filepath.Join(fixture.root, "TV", "Show", "Season 02", sidecar)); err != nil || string(data) != testSRT {
			t.Fatalf("installed %s = %q, %v", sidecar, data, err)
		}
	}
}

func TestPrijevodiAndTitloviRankAndDownloadThroughTheService(t *testing.T) {
	fastLimiters(t)
	prijevodi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/movies":
			w.Write([]byte(strings.ReplaceAll(fixtureText(t, "prijevodionline/movies.json"), "tt0000042", "tt0133093")))
		case "/api/v1/series":
			w.Write([]byte(`{"series":{"items":[],"total":0}}`))
		case "/api/v1/translations/movies":
			serveFixture(t, w, "prijevodionline/movie_translations.json")
		case "/api/v1/translations/movies/501":
			serveFixture(t, w, "prijevodionline/movie_detail_501.json")
		case "/api/v1/downloads/ticket":
			w.Write([]byte(`{"download":{"outcome":"ticket","ticket":"t1"}}`))
		case "/api/v1/translations/movies/501/download":
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.srt", data: []byte(testSRT)}))
		default:
			t.Errorf("unexpected Prijevodi-Online request %s", r.URL)
		}
	}))
	defer prijevodi.Close()
	titlovi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/subtitles/gettoken":
			serveFixture(t, w, "titlovi/token.json")
		case "/api/subtitles/search":
			if r.URL.Query().Get("query") != "Show" {
				w.Write([]byte(`{"ResultsFound":0,"PagesAvailable":0,"SubtitleResults":[]}`))
				return
			}
			serveFixture(t, w, "titlovi/search_episode.json")
		case "/download/":
			w.Write(zipArchive(t, archiveMember{name: "Show.S02E03.720p.HDTV-GRP.srt", data: []byte(testSRT)}))
		default:
			t.Errorf("unexpected Titlovi request %s", r.URL)
		}
	}))
	defer titlovi.Close()
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Episode", SeriesID: "series-1", SeriesTitle: "Show", SeriesIMDbID: "tt0903747",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show/Season 02/Show.S02E03.720p.HDTV-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service,
		Provider{ID: "prijevodi", Name: "Prijevodi-Online", Type: providerTypePrijevodi, Enabled: true, Settings: map[string]string{"endpoint": prijevodi.URL + "/api/v1", "apiKey": "po_" + t.Name()}},
		Provider{ID: "titlovi", Name: "Titlovi", Type: providerTypeTitlovi, Enabled: true, Settings: map[string]string{"endpoint": titlovi.URL + "/api/subtitles", "username": "member", "password": "pw"}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		kind, id, language string
		want               []string
	}{
		{KindMovie, "movie-1", "hr", []string{"prijevodi/movie-501"}},
		{KindEpisode, "episode-1", "hr", []string{"titlovi/2-401"}},
		{KindEpisode, "episode-1", "sr", []string{"titlovi/2-402-latn"}},
	} {
		outcome, err := fixture.service.Search(ctx, check.kind, check.id, []LanguagePreference{{Code: check.language, HearingImpaired: HearingAny}})
		if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != len(check.want) {
			t.Fatalf("%s %s search = %+v, %v", check.id, check.language, outcome, err)
		}
		// The season pack stays manual.
		best := outcome.Results[0]
		if got := best.ProviderID + "/" + best.FileID; got != check.want[0] || best.automatic != (check.language == "hr") || (check.language == "hr" && best.Score < defaultCutoffScore) {
			t.Fatalf("%s %s best = %s score %d automatic %v", check.id, check.language, got, best.Score, best.automatic)
		}
	}
	for _, check := range []struct {
		kind, id string
		request  DownloadRequest
		sidecar  string
	}{
		{KindMovie, "movie-1", DownloadRequest{ProviderID: "prijevodi", FileID: "movie-501", Language: "hr"}, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].hr.srt"},
		{KindEpisode, "episode-1", DownloadRequest{ProviderID: "titlovi", FileID: "2-401", Language: "hr"}, "TV/Show/Season 02/Show.S02E03.720p.HDTV-GRP.hr.srt"},
	} {
		job, err := fixture.service.Download(ctx, check.kind, check.id, check.request)
		if err != nil {
			t.Fatal(err)
		}
		fixture.service.execute(ctx, job)
		if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("%s job = %+v, %v", check.request.ProviderID, stored, err)
		}
		if data, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(check.sidecar))); err != nil || string(data) != testSRT {
			t.Fatalf("installed %s = %q, %v", check.sidecar, data, err)
		}
	}
}

func TestHDBitsAndLegendasNetRankAndDownloadThroughTheService(t *testing.T) {
	fastLimiters(t)
	hdbitsSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/torrents":
			serveFixture(t, w, "hdbits/torrents_movie.json")
		case "/api/subtitles":
			var body struct {
				TorrentID int `json:"torrent_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			serveFixture(t, w, "hdbits/subtitles_"+strconv.Itoa(body.TorrentID)+".json")
		case "/getdox.php":
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected HDBits request %s", r.URL)
		}
	}))
	defer hdbitsSite.Close()
	legendas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/login":
			serveFixture(t, w, "legendasnet/login.json")
		case "/api/v1/search/movie":
			w.Write([]byte(`{"movies":[],"page":1,"per_page":25,"has_more":false}`))
		case "/api/v1/search/tv":
			serveFixture(t, w, "legendasnet/tv.json")
		case "/api/v1/download/tv/t10.srt":
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected Legendas.net request %s", r.URL)
		}
	}))
	defer legendas.Close()
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Episode", SeriesID: "series-1", SeriesTitle: "Show", SeriesIMDbID: "tt0903747",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show/Season 02/Show.S02E03.720p.HDTV-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service,
		Provider{ID: "hdbits", Name: "HDBits", Type: providerTypeHDBits, Enabled: true, Settings: map[string]string{"endpoint": hdbitsSite.URL, "username": "member", "passkey": "pk"}},
		Provider{ID: "legendas", Name: "Legendas.net", Type: providerTypeLegendasNet, Enabled: true, Settings: map[string]string{"endpoint": legendas.URL + "/api/v1", "email": "member@example.com", "password": "pw-" + t.Name()}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		kind, id, language, want string
		automatic                bool
	}{
		{KindMovie, "movie-1", "en", "hdbits/5001", true},
		{KindEpisode, "episode-1", "pt-BR", "legendas/t-21-2-3-10", true},
	} {
		outcome, err := fixture.service.Search(ctx, check.kind, check.id, []LanguagePreference{{Code: check.language, HearingImpaired: HearingAny}})
		if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) == 0 {
			t.Fatalf("%s %s search = %+v, %v", check.id, check.language, outcome, err)
		}
		best := outcome.Results[0]
		if got := best.ProviderID + "/" + best.FileID; got != check.want || best.automatic != check.automatic || best.Score < defaultCutoffScore {
			t.Fatalf("%s %s best = %s score %d automatic %v", check.id, check.language, got, best.Score, best.automatic)
		}
		// Results the release cannot confirm stay manual.
		for _, other := range outcome.Results[1:] {
			if other.automatic && other.ProviderID == "legendas" {
				t.Fatalf("ambiguous Legendas.net result is automatic: %+v", other)
			}
		}
	}
	for _, check := range []struct {
		kind, id string
		request  DownloadRequest
		sidecar  string
	}{
		{KindMovie, "movie-1", DownloadRequest{ProviderID: "hdbits", FileID: "5001", Language: "en"}, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"},
		{KindEpisode, "episode-1", DownloadRequest{ProviderID: "legendas", FileID: "t-21-2-3-10", Language: "pt-BR"}, "TV/Show/Season 02/Show.S02E03.720p.HDTV-GRP.pt-BR.srt"},
	} {
		job, err := fixture.service.Download(ctx, check.kind, check.id, check.request)
		if err != nil {
			t.Fatal(err)
		}
		fixture.service.execute(ctx, job)
		if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("%s job = %+v, %v", check.request.ProviderID, stored, err)
		}
		if data, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(check.sidecar))); err != nil || string(data) != testSRT {
			t.Fatalf("installed %s = %q, %v", check.sidecar, data, err)
		}
	}
}

func TestSubtisAndWizdomRankAndDownloadThroughTheService(t *testing.T) {
	fastLimiters(t)
	subtisAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/subtitle/find/file/bytes/17":
			serveFixture(t, w, "subtis/film.json")
		case "/v1/subtitle/link/4031":
			http.Redirect(w, r, "/files/film.srt", http.StatusFound)
		case "/files/film.srt":
			w.Write([]byte(testSRT))
		default:
			// Only the base name is ever sent, never the library folders.
			if strings.Contains(r.URL.Path, "Movies") {
				t.Errorf("Subtis request %s carries a directory", r.URL.Path)
			}
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"Subtitle not found"}`))
		}
	}))
	defer subtisAPI.Close()
	wizdomSite := httptest.NewServer(wizdomFixtures(t))
	defer wizdomSite.Close()
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Episode", SeriesID: "series-1", SeriesTitle: "Show", SeriesIMDbID: "tt0903747",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show/Season 02/Show.S02E03.720p.HDTV-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service,
		Provider{ID: "subtis", Name: "Subtis", Type: providerTypeSubtis, Enabled: true, Settings: map[string]string{"endpoint": subtisAPI.URL + "/v1"}},
		Provider{ID: "wizdom", Name: "Wizdom", Type: providerTypeWizdom, Enabled: true, Settings: map[string]string{"endpoint": wizdomSite.URL}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ kind, id, language, want string }{
		{KindMovie, "movie-1", "es", "subtis/4031"},
		{KindEpisode, "episode-1", "he", "wizdom/201"},
	} {
		outcome, err := fixture.service.Search(ctx, check.kind, check.id, []LanguagePreference{{Code: check.language, HearingImpaired: HearingAny}})
		if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) == 0 {
			t.Fatalf("%s %s search = %+v, %v", check.id, check.language, outcome, err)
		}
		best := outcome.Results[0]
		if got := best.ProviderID + "/" + best.FileID; got != check.want || !best.automatic || best.Score < defaultCutoffScore {
			t.Fatalf("%s %s best = %s score %d automatic %v", check.id, check.language, got, best.Score, best.automatic)
		}
		for _, other := range outcome.Results[1:] {
			if other.automatic {
				t.Fatalf("ambiguous result is automatic: %+v", other)
			}
		}
	}
	for _, check := range []struct {
		kind, id string
		request  DownloadRequest
		sidecar  string
		want     string
	}{
		{KindMovie, "movie-1", DownloadRequest{ProviderID: "subtis", FileID: "4031", Language: "es"}, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].es.srt", testSRT},
		{KindEpisode, "episode-1", DownloadRequest{ProviderID: "wizdom", FileID: "201", Language: "he"}, "TV/Show/Season 02/Show.S02E03.720p.HDTV-GRP.he.srt", hebrewSRT},
	} {
		job, err := fixture.service.Download(ctx, check.kind, check.id, check.request)
		if err != nil {
			t.Fatal(err)
		}
		fixture.service.execute(ctx, job)
		if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("%s job = %+v, %v", check.request.ProviderID, stored, err)
		}
		if data, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(check.sidecar))); err != nil || string(data) != check.want {
			t.Fatalf("installed %s = %q, %v", check.sidecar, data, err)
		}
	}
}

func TestNapiProjektMatchesTheLibraryFileAndDownloadsThroughTheService(t *testing.T) {
	fastLimiters(t)
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	video, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(fixture.video.Path)))
	if err != nil {
		t.Fatal(err)
	}
	hash := md5Hex(video)
	var calls []string
	api := httptest.NewServer(napiProjektFixtures(t, map[string][]byte{hash: napiFixture(t, "film.srt")}, &calls))
	defer api.Close()
	setProviders(t, fixture.service, Provider{ID: "napi", Name: "NapiProjekt", Type: providerTypeNapiProjekt, Enabled: true, Settings: map[string]string{"endpoint": api.URL + "/unit_napisy/dl.php"}})
	if outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "es", HearingImpaired: HearingAny}}); err != nil || len(outcome.Results) != 0 || len(calls) != 0 {
		t.Fatalf("Spanish search = %+v, %v, calls %v", outcome, err, calls)
	}
	outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "pl", HearingImpaired: HearingAny}})
	if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != 1 || len(calls) != 1 {
		t.Fatalf("Polish search = %+v, %v, calls %v", outcome, err, calls)
	}
	if best := outcome.Results[0]; best.FileID != hash || !best.automatic || best.Score != 100 || best.MatchedBy != matchHash {
		t.Fatalf("Polish result = %+v", best)
	}
	job, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{ProviderID: "napi", FileID: hash, Language: "pl"})
	if err != nil {
		t.Fatal(err)
	}
	fixture.service.execute(ctx, job)
	if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" || len(calls) != 2 {
		t.Fatalf("job = %+v, %v, calls %v", stored, err, calls)
	}
	want := "1\n00:00:01,000 --> 00:00:02,500\nZażółć gęślą jaźń.\n\n2\n00:00:03,000 --> 00:00:04,000\nŚwietnie!\n"
	if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].pl.srt")); err != nil || string(data) != want {
		t.Fatalf("installed = %q, %v", data, err)
	}
}

func TestNapisy24SearchesAndDownloadsOnlyWhenAPersonAsks(t *testing.T) {
	site := &napisy24Site{t: t}
	server := httptest.NewServer(site)
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	setProviders(t, fixture.service, Provider{ID: "napisy24", Name: "Napisy24", Type: providerTypeNapisy24, Enabled: true, Settings: map[string]string{"username": "reader", "password": "secret-pass", "endpoint": server.URL}})
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	// Wanted searches and upgrades run unattended, with or without verification, so they never reach the site.
	cfg.AutoSearch = true
	if fixture.service.autoSearchReady(ctx, cfg) {
		t.Fatal("a manual provider cannot start automatic searches")
	}
	if _, err := fixture.service.SearchMissing(ctx, SearchMissingRequest{MovieID: "movie-1"}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("bulk search with a manual provider = %v", err)
	}
	for _, mode := range []searchMode{verifiedSearch, automaticSearch} {
		if outcome := fixture.service.searchVariants(ctx, cfg, fixture.video, []LanguagePreference{{Code: "pl"}}, mode); len(outcome.Results) != 0 || len(site.requests) != 0 {
			t.Fatalf("unattended search = %+v, requests %v", outcome, site.requests)
		}
	}
	outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "pl", HearingImpaired: HearingAny}})
	if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != 1 || len(site.requests) != 1 {
		t.Fatalf("search = %+v, %v, requests %v", outcome, err, site.requests)
	}
	if best := outcome.Results[0]; best.FileID != "101" || best.MatchedBy != matchRelease || best.Score < defaultCutoffScore {
		t.Fatalf("best = %+v", best)
	}
	job, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{ProviderID: "napisy24", FileID: "101", Language: "pl"})
	if err != nil {
		t.Fatal(err)
	}
	fixture.service.execute(ctx, job)
	if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" || site.logins != 1 {
		t.Fatalf("job = %+v, %v, sign-ins %d", stored, err, site.logins)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].pl.srt")); err != nil || string(data) != polishSRT {
		t.Fatalf("installed = %q, %v", data, err)
	}
}

func TestSuperSubtitlesDownloadsAMatchingMovieUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(superSubtitlesFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	setProviders(t, fixture.service, Provider{ID: "feliratok", Name: "SuperSubtitles", Type: providerTypeSuperSubtitles, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !fixture.service.autoSearchReady(ctx, cfg) {
		t.Fatal("SuperSubtitles must take part in automatic searches")
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "hu"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "hu"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].hu.srt")); err != nil || string(data) != hungarianSRT {
		t.Fatalf("installed = %q, %v", data, err)
	}
}

func TestTVSubtitlesDownloadsAMatchingEpisodeUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(tvSubtitlesFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2010, SeriesID: "series-1", SeriesTitle: "Show Name",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service, Provider{ID: "tvsubtitles", Name: "TVsubtitles.net", Type: providerTypeTVSubtitles, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "en"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.en.srt")); err != nil || string(data) != englishSRT {
		t.Fatalf("installed = %q, %v", data, err)
	}
}

func TestTitrariDownloadsAMatchingMovieUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(titrariFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	setProviders(t, fixture.service, Provider{ID: "titrari", Name: "Titrari.ro", Type: providerTypeTitrari, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "ro"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "ro"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].ro.srt")); err != nil || string(data) != romanianSRT {
		t.Fatalf("installed = %q, %v", data, err)
	}
}

func TestSubtitrariNoiDownloadsAVerifiedEpisodeFromASeasonArchiveUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(subtitrariNoiFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Fifth", Year: 2011, SeriesID: "series-1", SeriesTitle: "Show Name", SeriesIMDbID: "tt7654321",
		Season: 2, Episode: 5, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E05.1080p.WEB.H264-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service, Provider{ID: "subtitrarinoi", Name: "Subtitrari-noi.ro", Type: providerTypeSubtitrariNoi, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "ro"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "ro"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	// The archive also holds episode 3. Only the verified episode 5 subtitle is installed.
	if data, err := os.ReadFile(filepath.Join(fixture.root, "TV/Show Name/Season 02/Show.Name.S02E05.1080p.WEB.H264-GRP.ro.srt")); err != nil || string(data) != romanianSRT {
		t.Fatalf("installed = %q, %v", data, err)
	}
}

func TestGreekSubsDownloadsAMatchingMovieUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(greekSubsFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	setProviders(t, fixture.service, Provider{ID: "greeksubs", Name: "GreekSubs", Type: providerTypeGreekSubs, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "el"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "el"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	// The queued download read the page again for a fresh code.
	if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].el.srt")); err != nil || string(data) != greekSRT || requests[len(requests)-2] != "/en/view/tt0133093" {
		t.Fatalf("installed = %q, %v, %v", data, err, requests)
	}
}

func TestGreekSubtitlesDownloadsAnExactEpisodeUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(greekSubtitlesFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2010, SeriesID: "series-1", SeriesTitle: "Show Name",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service, Provider{ID: "greeksubtitles", Name: "GreekSubtitles", Type: providerTypeGreekSubtitles, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "el"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "el"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.el.srt")); err != nil || string(data) != greekSRT {
		t.Fatalf("installed = %q, %v", data, err)
	}
}

func TestVladoonDownloadsAVerifiedEpisodeFromASeasonArchiveUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(vladoonFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	episode := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2011, SeriesID: "series-1", SeriesTitle: "Show Name", SeriesIMDbID: "tt7654321",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, episode)
	setProviders(t, fixture.service, Provider{ID: "vladoonmooo", Name: "Vladoon Mooo", Type: providerTypeVladoon, Enabled: true, Settings: map[string]string{"endpoint": server.URL + "/subs"}})
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "bg"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "bg"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	// The episode listing names another release, so the season archive was read; only its episode 3 file is installed.
	if data, err := os.ReadFile(filepath.Join(fixture.root, "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.bg.srt")); err != nil || string(data) != cyrillicSRT ||
		slices.Contains(requests, "/subs/download/52") {
		t.Fatalf("installed = %q, %v, %v", data, err, requests)
	}
}

func TestBayflixDownloadsAMatchingMovieUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(bayflixFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	setProviders(t, fixture.service, Provider{ID: "bayflix", Name: "Bayflix", Type: providerTypeBayflix, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "bg"}}}); err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "bg"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].bg.srt")); err != nil || string(data) != cyrillicSRT ||
		requests[len(requests)-1] != "/api/subtitles/download/b41" {
		t.Fatalf("installed = %q, %v, %v", data, err, requests)
	}
}

func TestLatvianProvidersDownloadAMovieVerifiedByItsArchiveUnattended(t *testing.T) {
	for _, kind := range []string{providerTypeNekur, providerTypeSubtitriID} {
		t.Run(kind, func(t *testing.T) {
			var requests []string
			handler, file := nekurFixtures(t, &requests), "/filmu-subtitri/download/"+strings.Repeat("b", 32)
			if kind == providerTypeSubtitriID {
				handler, file = subtitriIDFixtures(t, &requests), "/load/0-0-0-101-20"
			}
			server := httptest.NewServer(handler)
			defer server.Close()
			fixture := newServiceFixture(t, nil)
			fastLimiters(t)
			ctx := context.Background()
			setProviders(t, fixture.service, Provider{ID: kind, Name: kind, Type: kind, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
			cfg, err := fixture.service.store.Config(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "lv"}}}); err != nil {
				t.Fatal(err)
			}
			cfg.AutoDownload = true
			fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "lv"})
			jobs, err := fixture.service.Jobs(ctx, true, 10)
			if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
				t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
			}
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
				t.Fatalf("job = %+v, %v", stored, err)
			}
			// The archive read during the search is reused, and only its file named for the release is installed.
			if data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].lv.srt")); err != nil || string(data) != latvianSRT ||
				strings.Count(strings.Join(requests, "\n"), file) != 1 {
				t.Fatalf("installed = %q, %v, %v", data, err, requests)
			}
		})
	}
}

func TestFrenchProvidersDownloadAMatchingSubtitleUnattended(t *testing.T) {
	for _, tc := range []struct {
		kind, wanted, installed, archive string
		handler                          func(*testing.T, *[]string) http.HandlerFunc
	}{
		// The bilingual archive is read once during the search and only its French file is installed.
		{providerTypeSousTitres, "movie-1", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].fr.srt", "/films/download/aaaaaa0002/Film.%282020%29.ENFR.zip", sousTitresFixtures},
		{providerTypeSousTitres, "episode-1", "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.fr.srt", "/series/download/bbbbbb0003/Show.Name.S02.WEB.FR.zip", sousTitresFixtures},
		// The exact listing needs no archive read before its download.
		{providerTypeSubSynchro, "movie-1", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].fr.srt", "/telecharger-le-fichier-11-film-2020-1080p-web-dl-h264-grp-srt.html", subSynchroFixtures},
	} {
		t.Run(tc.kind+"/"+tc.wanted, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(tc.handler(t, &requests))
			defer server.Close()
			fixture := newServiceFixture(t, nil)
			fastLimiters(t)
			ctx := context.Background()
			kind := KindMovie
			if tc.wanted == "episode-1" {
				kind = KindEpisode
				fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2011, SeriesID: "series-1",
					SeriesTitle: "Show Name", Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.1080p.WEB.H264-GRP.mkv", Size: 17}))
				if _, err := fixture.service.Scan(ctx); err != nil {
					t.Fatal(err)
				}
			}
			setProviders(t, fixture.service, Provider{ID: tc.kind, Name: tc.kind, Type: tc.kind, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
			cfg, err := fixture.service.store.Config(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "fr"}}}); err != nil {
				t.Fatal(err)
			}
			cfg.AutoDownload = true
			fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: kind, VideoID: tc.wanted, Language: "fr"})
			jobs, err := fixture.service.Jobs(ctx, true, 10)
			if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
				t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
			}
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
				t.Fatalf("job = %+v, %v", stored, err)
			}
			if data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed)); err != nil || string(data) != frenchSRT ||
				strings.Count(strings.Join(requests, "\n"), tc.archive) != 1 {
				t.Fatalf("installed = %q, %v, %v", data, err, requests)
			}
		})
	}
}

func TestSubClubDownloadsAListedFileOrAVerifiedArchiveFileUnattended(t *testing.T) {
	for _, tc := range []struct {
		wanted, installed, download string
	}{
		// The listed file names the video's release, so no archive is read.
		{"movie-1", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].et.srt", "/down.php?id=11&filename=" + url.QueryEscape(base64.StdEncoding.EncodeToString([]byte("Film.2020.1080p.WEB-DL.H264-GRP.et.srt")))},
		// The listed file is another release, so the archive without a file list is read once and its file installed.
		{"episode-1", "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.et.srt", "/down.php?id=22"},
	} {
		t.Run(tc.wanted, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(subClubFixtures(t, &requests))
			defer server.Close()
			fixture := newServiceFixture(t, nil)
			fastLimiters(t)
			ctx := context.Background()
			kind := KindMovie
			if tc.wanted == "episode-1" {
				kind = KindEpisode
				fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2011, SeriesID: "series-1",
					SeriesTitle: "Show Name", SeriesIMDbID: "tt7654321", Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.mkv", Size: 17}))
				if _, err := fixture.service.Scan(ctx); err != nil {
					t.Fatal(err)
				}
			}
			setProviders(t, fixture.service, Provider{ID: "subclub", Name: "SubClub.eu", Type: providerTypeSubClub, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
			cfg, err := fixture.service.store.Config(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "et"}}}); err != nil {
				t.Fatal(err)
			}
			cfg.AutoDownload = true
			fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: kind, VideoID: tc.wanted, Language: "et"})
			jobs, err := fixture.service.Jobs(ctx, true, 10)
			if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
				t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
			}
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
				t.Fatalf("job = %+v, %v", stored, err)
			}
			downloads := slices.DeleteFunc(slices.Clone(requests), func(request string) bool { return !strings.HasPrefix(request, "/down.php") })
			if data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed)); err != nil || string(data) != estonianSRT || !slices.Equal(downloads, []string{tc.download}) {
				t.Fatalf("installed = %q, %v, %v", data, err, requests)
			}
		})
	}
}

func TestSubf2mDownloadsAMatchingMovieOrAVerifiedSeasonPackEpisodeUnattended(t *testing.T) {
	for _, tc := range []struct {
		wanted, installed string
		downloads         []string
	}{
		// The identified row names the video's release, so no archive is read before the job.
		{"movie-1", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt", []string{"/subtitles/film/english/101", "/subtitles/film/english/101/download"}},
		// No row names the episode's release, so the season archive is read once and only its episode 3 file installed.
		{"episode-1", "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.en.srt", []string{"/subtitles/show-name-second-season/english/302",
			"/subtitles/show-name-second-season/english/302/download", "/subtitles/show-name-second-season/english/302"}},
	} {
		t.Run(tc.wanted, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(subf2mFixtures(t, &requests))
			defer server.Close()
			fixture := newServiceFixture(t, nil)
			fastLimiters(t)
			ctx := context.Background()
			kind := KindMovie
			if tc.wanted == "episode-1" {
				kind = KindEpisode
				fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2011, SeriesID: "series-1",
					SeriesTitle: "Show Name", SeriesIMDbID: "tt7654321", Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.mkv", Size: 17}))
				if _, err := fixture.service.Scan(ctx); err != nil {
					t.Fatal(err)
				}
			}
			setProviders(t, fixture.service, Provider{ID: "subf2m", Name: "Subf2m", Type: providerTypeSubf2m, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
			cfg, err := fixture.service.store.Config(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en"}}}); err != nil {
				t.Fatal(err)
			}
			cfg.AutoDownload = true
			fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: kind, VideoID: tc.wanted, Language: "en"})
			jobs, err := fixture.service.Jobs(ctx, true, 10)
			if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
				t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
			}
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
				t.Fatalf("job = %+v, %v", stored, err)
			}
			downloads := slices.DeleteFunc(slices.Clone(requests), func(request string) bool { return strings.Count(request, "/") < 4 })
			if data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed)); err != nil || string(data) != testSRT || !slices.Equal(downloads, tc.downloads) {
				t.Fatalf("installed = %q, %v, %v", data, err, requests)
			}
		})
	}
}

func TestYifyDownloadsAMatchingMovieUnattended(t *testing.T) {
	var requests []string
	server := httptest.NewServer(yifyFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	setProviders(t, fixture.service, Provider{ID: "yify", Name: "YIFY Subtitles", Type: providerTypeYify, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en"}}}); err != nil {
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
		t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
	}
	// The identified row names the video's release, so no archive is read before the job.
	if !slices.Equal(requests, []string{"/movie-imdb/tt0133093 /"}) {
		t.Fatalf("search requests = %v", requests)
	}
	requests = nil
	fixture.service.execute(ctx, jobs[0])
	if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	data, err := os.ReadFile(filepath.Join(fixture.root, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt"))
	if err != nil || string(data) != testSRT || !slices.Equal(requests, []string{"/subtitles/film-2020-english-yify-101 /movie-imdb/tt0133093", "/subtitle/film-2020-english-yify-101.zip /subtitles/film-2020-english-yify-101"}) {
		t.Fatalf("installed = %q, %v, %v", data, err, requests)
	}
}

func TestSubtitleCatDownloadsAnOriginalMovieOrEpisodeUploadUnattended(t *testing.T) {
	for _, tc := range []struct {
		wanted, language, installed string
		downloads                   []string
	}{
		{"movie-1", "en", "Movies/Film (2020)/Film (2020) [WEBDL-1080p].en.srt",
			[]string{"/subs/10/Film.2020.1080p.WEB-DL.H264-GRP.html", "/subs/79/Film.2020.1080p.WEB-DL.H264-GRP-en.srt"}},
		{"episode-1", "es", "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.es.srt",
			[]string{"/subs/34/Show.Name.S02E03.720p.HDTV.x264-OTHER.html", "/subs/89/Show.Name.S02E03.720p.HDTV.x264-OTHER-es.srt"}},
	} {
		t.Run(tc.wanted, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(subtitleCatFixtures(t, &requests))
			defer server.Close()
			fixture := newServiceFixture(t, nil)
			fastLimiters(t)
			ctx := context.Background()
			kind := KindMovie
			if tc.wanted == "episode-1" {
				kind = KindEpisode
				fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Third", Year: 2011, SeriesID: "series-1",
					SeriesTitle: "Show Name", Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E03.720p.HDTV.x264-OTHER.mkv", Size: 17}))
				if _, err := fixture.service.Scan(ctx); err != nil {
					t.Fatal(err)
				}
			}
			setProviders(t, fixture.service, Provider{ID: "subtitlecat", Name: "SubtitleCat", Type: providerTypeSubtitleCat, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
			cfg, err := fixture.service.store.Config(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: tc.language}}}); err != nil {
				t.Fatal(err)
			}
			cfg.AutoDownload = true
			fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: kind, VideoID: tc.wanted, Language: tc.language})
			jobs, err := fixture.service.Jobs(ctx, true, 10)
			if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
				t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
			}
			// The job runs like one queued before a restart: a fresh client rebuilds both requests from the ID.
			requests = nil
			fixture.service.execute(ctx, jobs[0])
			if stored, err := fixture.service.Job(ctx, jobs[0].ID); err != nil || stored.Status != "done" {
				t.Fatalf("job = %+v, %v", stored, err)
			}
			if data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed)); err != nil || string(data) != testSRT || !slices.Equal(requests, tc.downloads) {
				t.Fatalf("installed = %q, %v, %v", data, err, requests)
			}
		})
	}
}

func TestAnimeKalesiSearchesAndDownloadsAnEpisodeOnlyWhenAPersonAsks(t *testing.T) {
	var requests []string
	server := httptest.NewServer(animeKalesiFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	video := addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "First", Year: 2002, SeriesID: "series-1",
		SeriesTitle: "Show Name", Season: 2, Episode: 1, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E01.1080p.WEB.H264-GRP.mkv", Size: 17})
	fixture.catalog.videos = append(fixture.catalog.videos, video)
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	setProviders(t, fixture.service, Provider{ID: "animekalesi", Name: "AnimeKalesi", Type: providerTypeAnimeKalesi, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload, cfg.AutoSearch = true, true
	// The site lists no release, so unattended searches never reach it.
	if fixture.service.autoSearchReady(ctx, cfg) {
		t.Fatal("a manual provider cannot start automatic searches")
	}
	for _, mode := range []searchMode{verifiedSearch, automaticSearch} {
		if outcome := fixture.service.searchVariants(ctx, cfg, video, []LanguagePreference{{Code: "tr"}}, mode); len(outcome.Results) != 0 || len(requests) != 0 {
			t.Fatalf("unattended search = %+v, requests %v", outcome, requests)
		}
	}
	outcome, err := fixture.service.Search(ctx, KindEpisode, "episode-1", []LanguagePreference{{Code: "tr", HearingImpaired: HearingAny}})
	if err != nil || len(outcome.Warnings) != 0 || len(outcome.Results) != 1 || outcome.Results[0].FileID != "2068/show-name-27-bolum" || outcome.Results[0].MatchedBy != matchTitle {
		t.Fatalf("search = %+v, %v, requests %v", outcome, err, requests)
	}
	job, err := fixture.service.Download(ctx, KindEpisode, "episode-1", DownloadRequest{ProviderID: "animekalesi", FileID: "2068/show-name-27-bolum", Language: "tr"})
	if err != nil {
		t.Fatal(err)
	}
	// The job runs like one queued before a restart: a fresh client rebuilds the episode page session from the ID.
	requests = nil
	fixture.service.execute(ctx, job)
	if stored, err := fixture.service.Job(ctx, job.ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	data, err := os.ReadFile(filepath.Join(fixture.root, "TV/Show Name/Season 02/Show.Name.S02E01.1080p.WEB.H264-GRP.tr.srt"))
	if err != nil || strings.TrimPrefix(string(data), "\ufeff") != turkishSRT || !slices.Equal(requests, []string{"/indir_bolum-2068-show-name-27-bolum.html", "/sa-2068-indir"}) {
		t.Fatalf("installed = %q, %v, %v", data, err, requests)
	}
}

func TestAnimeSubInfoDownloadsANamedEpisodeReleaseUnattendedAndMoviesWhenAPersonAsks(t *testing.T) {
	var requests []string
	server := httptest.NewServer(animeSubInfoFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Twenty Four", Year: 2020, SeriesID: "series-1",
		SeriesTitle: "Show Name", Season: 1, Episode: 24, RootID: "tv", Path: "TV/Show Name/Season 01/Show.Name.S01E24.1080p.WEB.H264-GRP.mkv", Size: 17}))
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	setProviders(t, fixture.service, Provider{ID: "animesubinfo", Name: "AnimeSub.info", Type: providerTypeAnimeSubInfo, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "pl"}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	// The film page states no year, so its subtitles wait for a person.
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "pl"})
	if jobs, err := fixture.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("movie jobs = %+v, %v", jobs, err)
	}
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "pl"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
	}
	outcome, err := fixture.service.Search(ctx, KindMovie, "movie-1", []LanguagePreference{{Code: "pl", HearingImpaired: HearingAny}})
	if err != nil || len(outcome.Results) != 2 || outcome.Results[0].FileID != "film-film/special-grp" || outcome.Results[0].MatchedBy != matchTitle {
		t.Fatalf("movie search = %+v, %v", outcome, err)
	}
	movie, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{ProviderID: "animesubinfo", FileID: "film-film/special-grp", Language: "pl"})
	if err != nil {
		t.Fatal(err)
	}
	// Both jobs run like ones queued before a restart: a fresh client rebuilds the page and file requests from the ID.
	for _, tc := range []struct {
		job       Job
		installed string
		want      string
		requests  []string
	}{
		{jobs[0], "TV/Show Name/Season 01/Show.Name.S01E24.1080p.WEB.H264-GRP.pl.srt", animeSubInfoSRT,
			[]string{"/anime/show-name-tv/napisy/odc-24-grp", "/anime/show-name-tv/napisy/odc-24-grp/pobierz"}},
		{movie, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].pl.srt", animeSubInfoConverted,
			[]string{"/anime/film-film/napisy/special-grp", "/anime/film-film/napisy/special-grp/pobierz"}},
	} {
		requests = nil
		fixture.service.execute(ctx, tc.job)
		if stored, err := fixture.service.Job(ctx, tc.job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("job = %+v, %v", stored, err)
		}
		data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed))
		if err != nil || strings.TrimPrefix(string(data), "\ufeff") != tc.want || !slices.Equal(requests, tc.requests) {
			t.Fatalf("installed = %q, %v, %v", data, err, requests)
		}
	}
}

func TestAnimeToshoDownloadsAMatchingEpisodeTrackUnattendedAndMoviesWhenAPersonAsks(t *testing.T) {
	var requests []string
	var server *httptest.Server
	server = httptest.NewServer(animeToshoFixtures(t, func() string { return server.URL }, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Five", Year: 2020, SeriesID: "series-1",
		SeriesTitle: "Show Name", Season: 2, Episode: 5, RootID: "tv", Path: "TV/Show Name/Season 02/Show.Name.S02E05.1080p.WEB-DL.H264-Grp.mkv", Size: 17}))
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	setProviders(t, fixture.service, Provider{ID: "animetosho", Name: "AnimeTosho", Type: providerTypeAnimeTosho, Enabled: true, Settings: map[string]string{"endpoint": server.URL}})
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en", HearingImpaired: HearingAvoid}, {Code: "fr", HearingImpaired: HearingAvoid}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	// Only the Blu-ray matches the film and year unambiguously, and it falls below the WEB-DL's cutoff.
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "fr"})
	if jobs, err := fixture.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("movie jobs = %+v, %v", jobs, err)
	}
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "en"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
	}
	movie, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{ProviderID: "animetosho", FileID: "303/4201/6101", Language: "fr"})
	if err != nil {
		t.Fatal(err)
	}
	// Both jobs run like ones queued before a restart: a fresh client rereads the release before fetching the track.
	for _, tc := range []struct {
		job       Job
		installed string
		requests  []string
	}{
		{jobs[0], "TV/Show Name/Season 02/Show.Name.S02E05.1080p.WEB-DL.H264-Grp.en.ass", []string{"/json?id=101&show=torrent", "/attachments/1000f/fdcc.xz"}},
		{movie, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].fr.ass", []string{"/json?id=303&show=torrent", "/attachments/001c1/fa1.xz"}},
	} {
		requests = nil
		fixture.service.execute(ctx, tc.job)
		if stored, err := fixture.service.Job(ctx, tc.job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("job = %+v, %v, %v", stored, err, requests)
		}
		data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed))
		host := strings.TrimPrefix(server.URL, "http://")
		if err != nil || !strings.Contains(string(data), "Hello, world.") || len(requests) != 2 || requests[0] != host+tc.requests[0] || requests[1] != host+tc.requests[1] {
			t.Fatalf("installed = %q, %v, %v", data, err, requests)
		}
	}
}

func TestJimakuDownloadsAConfirmedEpisodeUnattendedAndMoviesWhenAPersonAsks(t *testing.T) {
	var requests []string
	var server *httptest.Server
	server = httptest.NewServer(jimakuFixtures(t, func() string { return server.URL }, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Five", Year: 2020, SeriesID: "series-1",
		SeriesTitle: "Show Name", Season: 1, Episode: 5, RootID: "tv", Path: "TV/Show Name/Season 01/Show.Name.S01E05.1080p.WEB-DL.H264-Grp.mkv", Size: 17}))
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	setProviders(t, fixture.service, Provider{ID: "jimaku", Name: "Jimaku", Type: providerTypeJimaku, Enabled: true, Settings: map[string]string{"endpoint": server.URL + "/api", "apiKey": "test-key"}})
	saved, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if probe, err := fixture.service.TestProvider(ctx, saved.Providers[0]); err != nil || !probe.OK {
		t.Fatalf("testing saved Jimaku settings = %+v, %v", probe, err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "ja", HearingImpaired: HearingAvoid}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	// The film's file names its year but agrees with the WEB-DL only on resolution, which falls below the cutoff.
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "ja"})
	if jobs, err := fixture.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("movie jobs = %+v, %v", jobs, err)
	}
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "ja"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
	}
	movie, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{ProviderID: "jimaku", FileID: jimakuFileID(30, "Film (2020) [BD 1080p].srt"), Language: "ja"})
	if err != nil {
		t.Fatal(err)
	}
	// Both jobs run like ones queued before a restart: a fresh client relists the entry before fetching the file.
	host := strings.TrimPrefix(server.URL, "http://")
	for _, tc := range []struct {
		job       Job
		installed string
		want      string
		requests  []string
	}{
		{jobs[0], "TV/Show Name/Season 01/Show.Name.S01E05.1080p.WEB-DL.H264-Grp.ja.ass", "Hello, world.",
			[]string{host + "/api/entries/10/files test-key", host + "/entry/10/download/Show%20Name%20-%2005%201080p%20WEB-DL%20H264-Grp.ass "}},
		{movie, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].ja.srt", "こんにちは、世界。",
			[]string{host + "/api/entries/30/files test-key", host + "/entry/30/download/Film%20%282020%29%20%5BBD%201080p%5D.srt "}},
	} {
		requests = nil
		fixture.service.execute(ctx, tc.job)
		if stored, err := fixture.service.Job(ctx, tc.job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("job = %+v, %v, %v", stored, err, requests)
		}
		data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed))
		if err != nil || !strings.Contains(string(data), tc.want) || !slices.Equal(requests, tc.requests) {
			t.Fatalf("installed = %q, %v, %v", data, err, requests)
		}
	}
}

func TestTsukiHimeDownloadsAMatchingEpisodeTrackUnattendedAndMoviesWhenAPersonAsks(t *testing.T) {
	var requests []string
	server := httptest.NewServer(tsukiHimeFixtures(t, &requests))
	defer server.Close()
	fixture := newServiceFixture(t, nil)
	fastLimiters(t)
	ctx := context.Background()
	fixture.catalog.videos = append(fixture.catalog.videos, addVideo(t, fixture, Video{Kind: KindEpisode, ID: "episode-1", Title: "Two", Year: 2020, SeriesID: "series-1",
		SeriesTitle: "Show Name", Season: 1, Episode: 2, RootID: "tv", Path: "TV/Show Name/Season 01/Show.Name.S01E02.1080p.WEB-DL.H264-Grp.mkv", Size: 17}))
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	setProviders(t, fixture.service, Provider{ID: "tsukihime", Name: "TsukiHime", Type: providerTypeTsukiHime, Enabled: true, Settings: map[string]string{"endpoint": server.URL + "/v1"}})
	saved, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if probe, err := fixture.service.TestProvider(ctx, saved.Providers[0]); err != nil || !probe.OK {
		t.Fatalf("testing saved TsukiHime settings = %+v, %v", probe, err)
	}
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "en", HearingImpaired: HearingAvoid}, {Code: "fr", HearingImpaired: HearingAvoid}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = true
	// Only the Blu-ray names the film and year, and it agrees with the WEB-DL on resolution alone, below the cutoff.
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindMovie, VideoID: "movie-1", Language: "fr"})
	if jobs, err := fixture.service.Jobs(ctx, true, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("movie jobs = %+v, %v", jobs, err)
	}
	fixture.service.autoSearchItem(ctx, cfg, Wanted{Kind: KindEpisode, VideoID: "episode-1", Language: "en"})
	jobs, err := fixture.service.Jobs(ctx, true, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != "download" {
		t.Fatalf("queued jobs = %+v, %v, %v", jobs, err, requests)
	}
	movie, err := fixture.service.Download(ctx, KindMovie, "movie-1", DownloadRequest{ProviderID: "tsukihime", FileID: "3002/9302/3201", Language: "fr"})
	if err != nil {
		t.Fatal(err)
	}
	// Both jobs run like ones queued before a restart: a fresh client rereads the release before fetching the track.
	host := strings.TrimPrefix(server.URL, "http://")
	for _, tc := range []struct {
		job       Job
		installed string
		want      string
		requests  []string
	}{
		{jobs[0], "TV/Show Name/Season 01/Show.Name.S01E02.1080p.WEB-DL.H264-Grp.en.srt", "Hello, world.",
			[]string{host + "/v1/torrents/1001", host + "/tosho/attach/001CA24E/1876558.xz"}},
		{movie, "Movies/Film (2020)/Film (2020) [WEBDL-1080p].fr.ass", "Hello, world.",
			[]string{host + "/v1/torrents/3002", host + "/tosho/attach/00000C81/3201.xz"}},
	} {
		requests = nil
		fixture.service.execute(ctx, tc.job)
		if stored, err := fixture.service.Job(ctx, tc.job.ID); err != nil || stored.Status != "done" {
			t.Fatalf("job = %+v, %v, %v", stored, err, requests)
		}
		data, err := os.ReadFile(filepath.Join(fixture.root, tc.installed))
		if err != nil || !strings.Contains(string(data), tc.want) || !slices.Equal(requests, tc.requests) {
			t.Fatalf("installed = %q, %v, %v", data, err, requests)
		}
	}
}
