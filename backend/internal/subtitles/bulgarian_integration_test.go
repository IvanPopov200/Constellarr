package subtitles

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bulgarianSitesFixture serves both sites from controlled fixtures and counts archive downloads by path.
func bulgarianSitesFixture(t *testing.T, archives map[string][]byte) (sab, sunacs Provider, hits map[string]int) {
	t.Helper()
	fastLimiters(t)
	hits = map[string]int{}
	serve := func(kind string) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				form := readWindows1251Form(t, r)
				if strings.HasSuffix(form.Get("movie")+form.Get("m"), " 02 03") {
					serveWindows1251(t, w, kind+"/search_episode.html")
				} else {
					serveWindows1251(t, w, kind+"/search_movie.html")
				}
				return
			}
			hits[r.URL.RequestURI()]++
			if data, ok := archives[r.URL.RequestURI()]; ok {
				w.Write(data)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(server.Close)
		return server
	}
	sab = Provider{ID: "sab", Name: "Subs.sab.bz", Type: providerTypeSubsSab, Enabled: true, Settings: map[string]string{"endpoint": serve(providerTypeSubsSab).URL}}
	sunacs = Provider{ID: "sunacs", Name: "Subsunacs", Type: providerTypeSubsunacs, Enabled: true, Settings: map[string]string{"endpoint": serve(providerTypeSubsunacs).URL}}
	return sab, sunacs, hits
}

func addVideo(t *testing.T, fixture *serviceFixture, video Video) Video {
	t.Helper()
	video.rootPath = fixture.root
	if err := os.MkdirAll(filepath.Dir(filepath.Join(fixture.root, video.Path)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.root, video.Path), []byte("not a real video"), 0o644); err != nil {
		t.Fatal(err)
	}
	return video
}

func TestBulgarianSitesDownloadVerifiedMoviesAndEpisodesUnattended(t *testing.T) {
	sab, sunacs, hits := bulgarianSitesFixture(t, map[string][]byte{
		// Untagged and tagged files share the archive; only the one named like the video may be saved.
		"/subtitles/Film-20866/": zipArchive(t,
			archiveMember{name: "Film.bg.srt", data: []byte(testSRT)},
			archiveMember{name: "Film.2020.1080p.BluRay.x264-OTHER.bg.hi.srt", data: []byte(testSRT)},
			archiveMember{name: "Film.2020.1080p.BluRay.x264-OTHER.srt", data: bulgarianSRT}),
		"/subtitles/Show_Season_2-112950/":        zipArchive(t, archiveMember{name: "Show.S02E03.1080p.WEB-DL-GRP.srt", data: []byte(testSRT)}),
		"/index.php?act=download&attach_id=73477": rarArchive(archiveMember{name: "Show.S02E02.srt", data: []byte(testSRT)}, archiveMember{name: "Show.S02E03.srt", data: bulgarianSRT}),
	})
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	movie := fixture.video
	movie.Path = "Movies/Film (2020)/Film.2020.1080p.BluRay.x264-OTHER.mkv"
	episode := Video{Kind: KindEpisode, ID: "episode-1", Title: "Episode", SeriesID: "series-1", SeriesTitle: "Show", SeriesIMDbID: "tt0000002",
		Season: 2, Episode: 3, RootID: "tv", Path: "TV/Show/Season 02/Show.S02E03.720p.BluRay.x264-GRP.mkv", Size: 17}
	fixture.catalog.videos = []Video{addVideo(t, fixture, movie), addVideo(t, fixture, episode)}
	setProviders(t, fixture.service, sab, sunacs)
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "bg"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoDownload = false
	fixture.service.searchVariants(ctx, cfg, movie, []LanguagePreference{{Code: "bg"}}, verifiedSearch)
	if len(hits) != 0 {
		t.Fatalf("verification fetched archives with automatic downloads off: %v", hits)
	}
	if err := fixture.service.schedule(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err := fixture.service.store.Jobs(ctx, 10, true)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("queued jobs = %+v, %v", jobs, err)
	}
	for _, job := range jobs {
		fixture.service.execute(ctx, job)
		if done, _ := fixture.service.Job(ctx, job.ID); done.Status != "done" {
			t.Fatalf("job = %+v", done)
		}
	}
	for _, want := range []struct{ path, provider, fileID string }{
		{"Movies/Film (2020)/Film.2020.1080p.BluRay.x264-OTHER.bg.srt", "sunacs", "Film-20866"},
		{"TV/Show/Season 02/Show.S02E03.720p.BluRay.x264-GRP.bg.srt", "sab", "73477"},
	} {
		if data, err := os.ReadFile(filepath.Join(fixture.root, want.path)); err != nil || !strings.Contains(string(data), "Здравей") {
			t.Fatalf("%s = %q, %v", want.path, data, err)
		}
		var provider, fileID, matchedBy string
		if err := fixture.pool.QueryRow(ctx, `SELECT provider_id, file_id, matched_by FROM subtitle_sidecars WHERE rel_path = ?1`, want.path).Scan(&provider, &fileID, &matchedBy); err != nil ||
			provider != want.provider || fileID != want.fileID || matchedBy != matchRelease {
			t.Fatalf("%s came from %s/%s by %q, %v", want.path, provider, fileID, matchedBy, err)
		}
	}
	// The search's archive check and the queued download share one request.
	if hits["/subtitles/Film-20866/"] != 1 || hits["/index.php?act=download&attach_id=73477"] != 1 || hits["/subtitles/Show_Season_2-112950/"] != 1 {
		t.Fatalf("site downloads = %v", hits)
	}
}

func TestBulgarianTitleMatchesNeverDownloadUnattendedOrReplaceTranslations(t *testing.T) {
	_, sunacs, hits := bulgarianSitesFixture(t, nil)
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	setProviders(t, fixture.service, sunacs)
	if _, err := fixture.service.SaveProfile(ctx, Profile{ID: "default", Name: "Default", Languages: []LanguagePreference{{Code: "bg"}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := fixture.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.CutoffScore = 1
	if _, err := fixture.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	due, err := fixture.service.store.DueWanted(ctx, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %+v, %v", due, err)
	}
	cfg, _ = fixture.service.store.Config(ctx)
	// Film (2020) [WEBDL-1080p] names no release group, so neither notes nor archive files can verify it.
	fixture.service.autoSearchItem(ctx, cfg, due[0])
	translation := "Movies/Film (2020)/Film (2020) [WEBDL-1080p].bg.srt"
	if err := os.WriteFile(filepath.Join(fixture.root, translation), []byte(testSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fixture.service.store.UpsertSidecar(ctx, Sidecar{Kind: KindMovie, VideoID: "movie-1", Path: translation, Language: "bg", Format: "srt", Source: sourceTranslated, downloadDigest: "edited-never"}); err != nil {
		t.Fatal(err)
	}
	translated := due[0]
	translated.Status = sourceTranslated
	fixture.service.autoSearchItem(ctx, cfg, translated)
	if jobs, err := fixture.service.store.Jobs(ctx, 10, true); err != nil || len(jobs) != 0 || len(hits) != 0 {
		t.Fatalf("title matches were queued: %+v, %v, downloads %v", jobs, err, hits)
	}
	if rows, _ := fixture.service.store.Wanted(ctx); !strings.Contains(rows[videoKey(KindMovie, "movie-1")][0].Error, "exact file name") {
		t.Fatalf("declined search reason = %+v", rows)
	}
}
