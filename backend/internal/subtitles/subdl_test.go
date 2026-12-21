package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// fastLimiters lets contract tests run without the production pacing; each test uses its own key, so its own limiter.
func fastLimiters(t *testing.T) {
	t.Helper()
	savedDL, savedSource, savedSite, savedVault, savedRo, savedX := subDLInterval, subsourceInterval, siteInterval, subvaultInterval, subsRoInterval, subXInterval
	savedBeta, savedAssrt, savedPrijevodi, savedTitlovi := betaSeriesInterval, assrtInterval, prijevodiInterval, titloviInterval
	savedHDBits, savedLegendas := hdbitsInterval, [3]time.Duration{legendasInterval, legendasDownloadInterval, legendasLoginInterval}
	savedSubtis, savedWizdom, savedNapi, savedNapisy24 := subtisInterval, wizdomInterval, napiProjektInterval, napisy24Interval
	savedSuper, savedSubtitulamos, savedTVSubtitles := superSubtitlesInterval, subtitulamosInterval, [2]time.Duration{tvSubtitlesInterval, tvSubtitlesDelay}
	savedTitrari, savedSubtitrariNoi, savedGreekSubs, savedGreekSubtitles := titrariInterval, subtitrariNoiInterval, greekSubsInterval, greekSubtitlesInterval
	savedVladoon, savedBayflix, savedNekur, savedSubtitriID := vladoonInterval, bayflixInterval, nekurInterval, subtitriIDInterval
	savedSousTitres, savedSubSynchro, savedSubClub, savedPipocas := sousTitresInterval, subSynchroInterval, subClubInterval, [2]time.Duration{pipocasSearchInterval, pipocasInterval}
	savedLegendasDivx, savedTitulky, savedKaragarga, savedSubf2m, savedSubtitleCat, savedAnimeKalesi := legendasDivxInterval, titulkyInterval, karagargaInterval, subf2mInterval, subtitleCatInterval, animeKalesiInterval
	savedAnimeSubInfo, savedAnimeTosho, savedJimaku, savedTsukiHime, savedSubsarr, savedSubsDump, savedYify := animeSubInfoInterval, animeToshoInterval, jimakuInterval, tsukiHimeInterval, subsarrInterval, subsDumpInterval, yifyInterval
	subDLInterval, subsourceInterval, siteInterval, subvaultInterval, subsRoInterval, subXInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	betaSeriesInterval, assrtInterval, prijevodiInterval, titloviInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	hdbitsInterval, legendasInterval, legendasDownloadInterval, legendasLoginInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	subtisInterval, wizdomInterval, napiProjektInterval, napisy24Interval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	superSubtitlesInterval, subtitulamosInterval, tvSubtitlesInterval, tvSubtitlesDelay = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	titrariInterval, subtitrariNoiInterval, greekSubsInterval, greekSubtitlesInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	vladoonInterval, bayflixInterval, nekurInterval, subtitriIDInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	sousTitresInterval, subSynchroInterval, subClubInterval, pipocasSearchInterval, pipocasInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	legendasDivxInterval, titulkyInterval, karagargaInterval, subf2mInterval, subtitleCatInterval, animeKalesiInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	animeSubInfoInterval, animeToshoInterval, jimakuInterval, tsukiHimeInterval, subsarrInterval, subsDumpInterval, yifyInterval = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	t.Cleanup(func() {
		subDLInterval, subsourceInterval, siteInterval, subvaultInterval, subsRoInterval, subXInterval = savedDL, savedSource, savedSite, savedVault, savedRo, savedX
		betaSeriesInterval, assrtInterval, prijevodiInterval, titloviInterval = savedBeta, savedAssrt, savedPrijevodi, savedTitlovi
		hdbitsInterval, legendasInterval, legendasDownloadInterval, legendasLoginInterval = savedHDBits, savedLegendas[0], savedLegendas[1], savedLegendas[2]
		subtisInterval, wizdomInterval, napiProjektInterval, napisy24Interval = savedSubtis, savedWizdom, savedNapi, savedNapisy24
		superSubtitlesInterval, subtitulamosInterval, tvSubtitlesInterval, tvSubtitlesDelay = savedSuper, savedSubtitulamos, savedTVSubtitles[0], savedTVSubtitles[1]
		titrariInterval, subtitrariNoiInterval, greekSubsInterval, greekSubtitlesInterval = savedTitrari, savedSubtitrariNoi, savedGreekSubs, savedGreekSubtitles
		vladoonInterval, bayflixInterval, nekurInterval, subtitriIDInterval = savedVladoon, savedBayflix, savedNekur, savedSubtitriID
		sousTitresInterval, subSynchroInterval, subClubInterval, pipocasSearchInterval, pipocasInterval = savedSousTitres, savedSubSynchro, savedSubClub, savedPipocas[0], savedPipocas[1]
		legendasDivxInterval, titulkyInterval, karagargaInterval, subf2mInterval, subtitleCatInterval, animeKalesiInterval = savedLegendasDivx, savedTitulky, savedKaragarga, savedSubf2m, savedSubtitleCat, savedAnimeKalesi
		animeSubInfoInterval, animeToshoInterval, jimakuInterval, tsukiHimeInterval, subsarrInterval, subsDumpInterval, yifyInterval = savedAnimeSubInfo, savedAnimeTosho, savedJimaku, savedTsukiHime, savedSubsarr, savedSubsDump, savedYify
	})
	// Test servers can reuse a port, so a cached site download must not leak into the next test.
	recentDownloads = &downloadCache{}
	jimakuHolds.Clear()
	tvSubtitlesCatalogs.Lock()
	clear(tvSubtitlesCatalogs.items)
	tvSubtitlesCatalogs.Unlock()
	titrariForms.Lock()
	clear(titrariForms.items)
	titrariForms.Unlock()
	pipocasSessions.Clear()
	legendasDivxSessions.Clear()
	titulkySessions.Clear()
	karagargaSessions.Clear()
}

func serveFixture(t *testing.T, w http.ResponseWriter, name string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func newTestSubDL(t *testing.T, handler http.HandlerFunc) *subDL {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newSubDL(Provider{ID: "subdl", Name: "SubDL", Type: providerTypeSubDL,
		Settings: map[string]string{"endpoint": server.URL, "apiKey": "dl-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubDLSearchesMoviesAndEpisodesAndDownloads(t *testing.T) {
	var queries []string
	provider := newTestSubDL(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer dl-"+t.Name() || r.URL.Query().Has("api_key") {
			t.Errorf("SubDL key must travel only in the Authorization header: %q %q", r.Header.Get("Authorization"), r.URL.RawQuery)
		}
		switch r.URL.Path {
		case "/api/v2/subtitles/search":
			queries = append(queries, r.URL.Query().Encode())
			if r.URL.Query().Get("type") == "tv" {
				serveFixture(t, w, "subdl/search_episode.json")
			} else {
				serveFixture(t, w, "subdl/search_movie.json")
			}
		case "/api/v2/subtitles/aB3dE5/download":
			if r.URL.Query().Get("format") != "zip" {
				t.Errorf("download query = %q", r.URL.RawQuery)
			}
			w.Header().Set("Content-Disposition", `attachment; filename="../Film.2020.zip"`)
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.en.srt", data: []byte(testSRT)}))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()

	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Languages: []string{"en", "en-GB"}})
	if err != nil || len(movie) != 2 {
		t.Fatalf("movie search = %+v, %v", movie, err)
	}
	if got := movie[0]; got.FileID != "aB3dE5" || got.Language != "en" || got.Release != "Film.2020.1080p.WEB-DL-GRP" || got.FPS != 23.976 || got.MatchedBy != matchID || got.HI {
		t.Fatalf("movie result = %+v", got)
	}
	if !movie[1].HI {
		t.Fatalf("hearing-impaired flag lost: %+v", movie[1])
	}
	if queries[0] != "imdb_id=tt0133093&languages=EN&subs_per_page=30&type=movie&unpack=0" {
		t.Fatalf("movie query = %s", queries[0])
	}

	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Season: 2, Episode: 3, Languages: []string{"pt-BR"}})
	if err != nil || len(episode) != 2 || episode[0].FileID != "ep0203" || episode[1].FileID != "pack02" || episode[0].Language != "pt-BR" {
		t.Fatalf("episode search kept the wrong episodes: %+v, %v", episode, err)
	}
	if queries[1] != "episode=3&imdb_id=tt0903747&languages=BR_PT&season=2&subs_per_page=30&type=tv&unpack=0" {
		t.Fatalf("episode query = %s", queries[1])
	}

	title, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Languages: []string{"en", "fil"}})
	if err != nil || len(title) != 2 || title[0].MatchedBy != matchTitle || !strings.Contains(queries[2], "film_name=Film&languages=EN%2CTL") {
		t.Fatalf("title fallback = %+v, %v, %s", title, err, queries[2])
	}

	downloaded, err := provider.Download(ctx, "aB3dE5")
	if err != nil || downloaded.FileName != "Film.2020.zip" {
		t.Fatalf("download = %+v, %v", downloaded.FileName, err)
	}
	prepared, err := prepareDownload(downloaded, Video{Kind: KindMovie, Path: "Film.2020.1080p.WEB-DL-GRP.mkv"}, DownloadRequest{Language: "en"})
	if err != nil || string(prepared.Data) != testSRT || prepared.Format != FormatSRT {
		t.Fatalf("prepared = %q, %v", prepared.Data, err)
	}
	for _, id := range []string{"../etc", "a/b", "", strings.Repeat("a", 129)} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q must be refused before any request: %v", id, err)
		}
	}
}

func TestSubDLMapsKeyQuotaAndRateLimitErrors(t *testing.T) {
	status, fixture := http.StatusUnauthorized, "subdl/unauthorized.json"
	provider := newTestSubDL(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(status)
		data, _ := os.ReadFile("testdata/" + fixture)
		w.Write([]byte(strings.Replace(string(data), "Invalid API key.", strings.Repeat("x", 190)+" dl-"+t.Name(), 1)))
	})
	ctx := context.Background()
	query := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}}

	_, err := provider.Search(ctx, query)
	if !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "SubDL rejected the API key") || strings.Contains(err.Error(), "dl-Test") {
		t.Fatalf("bad key = %v", err)
	}
	if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("test with a bad key = %v", err)
	}

	status, fixture = http.StatusTooManyRequests, "subdl/quota.json"
	_, err = provider.Search(ctx, query)
	var limit *limitError
	if !errors.Is(err, ErrQuota) || !errors.As(err, &limit) || !strings.Contains(err.Error(), "Daily request quota exceeded") {
		t.Fatalf("quota = %v", err)
	}

	fixture = "subdl/unauthorized.json"
	_, err = provider.Download(ctx, "aB3dE5")
	if !errors.Is(err, ErrRateLimited) || !errors.As(err, &limit) || limit.wait != 30*time.Second {
		t.Fatalf("rate limit = %v", err)
	}
}

func TestSubDLTestReadsAccountUsage(t *testing.T) {
	provider := newTestSubDL(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/me" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		serveFixture(t, w, "subdl/me.json")
	})
	message, err := provider.Test(context.Background())
	if err != nil || message != "API key accepted (Free plan), 47 downloads left today" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestSubDLRefusesCrossOriginRedirectAndPacesAccountsAcrossClients(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Authorization") != "" || strings.Contains(r.URL.RawQuery, "key")
	}))
	defer other.Close()
	provider := newTestSubDL(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/file.zip", http.StatusFound)
	})
	if _, err := provider.Download(context.Background(), "aB3dE5"); err == nil || !strings.Contains(err.Error(), "refusing a cross-origin provider redirect") || leaked {
		t.Fatalf("cross-origin redirect = %v, leaked %v", err, leaked)
	}

	subDLInterval = 150 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveFixture(t, w, "subdl/me.json") }))
	defer server.Close()
	cfg := Provider{ID: "subdl", Name: "SubDL", Type: providerTypeSubDL, Settings: map[string]string{"endpoint": server.URL, "apiKey": "paced-" + t.Name()}}
	started := time.Now()
	for range 3 {
		// Each search and download builds a new client, as the service does.
		client, err := newSubDL(cfg, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Test(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(started); elapsed < 280*time.Millisecond {
		t.Fatalf("three requests on one account took %v; the limiter must outlive each client", elapsed)
	}
}

// Opt-in: set TEST_SUBDL_API_KEY to check the live contract; it spends one search and one download.
func TestSubDLRealService(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("TEST_SUBDL_API_KEY"))
	if key == "" {
		t.Skip("set TEST_SUBDL_API_KEY to run this test against SubDL")
	}
	provider, err := newSubDL(Provider{ID: "subdl", Name: "SubDL", Type: providerTypeSubDL, Settings: map[string]string{"apiKey": key}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	realProviderCheck(t, provider)
}

// realProviderCheck tests the key, searches a well-known movie and prepares one download.
func realProviderCheck(t *testing.T, provider provider) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if message, err := provider.Test(ctx); err != nil {
		t.Fatalf("test: %v", err)
	} else {
		t.Log(message)
	}
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "The Matrix", Year: 1999, Languages: []string{"en"}, Limit: 5})
	if err != nil || len(results) == 0 {
		t.Fatalf("search = %d results, %v", len(results), err)
	}
	downloaded, err := provider.Download(ctx, results[0].FileID)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if _, err := prepareDownload(downloaded, Video{Kind: KindMovie, Path: "The.Matrix.1999.1080p.BluRay.mkv"}, DownloadRequest{Language: "en"}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
}
