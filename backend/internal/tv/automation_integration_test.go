package tv_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

type tvReleaseFixture struct {
	title   string
	guid    string
	size    int64
	season  int
	episode int
	imdb    string
}

type tvFakeIndexer struct {
	server *httptest.Server

	mu        sync.Mutex
	tvQueries []url.Values
	rssCalls  int
	tvFeed    []tvReleaseFixture
	rssFeed   []tvReleaseFixture
	// rssHold, when set, runs once before the next RSS answer so a test can change state mid-pass.
	rssHold func()
	// tvOnce serves tvFeed to the first targeted search only, as if the release vanished before the re-check.
	tvOnce bool
	// getDelay slows every NZB download, as a busy indexer does.
	getDelay time.Duration
	// failOffset is the search page the indexer cannot serve.
	failOffset string
}

func newTVFakeIndexer(t *testing.T, tvFeed, rssFeed []tvReleaseFixture) *tvFakeIndexer {
	t.Helper()
	fake := &tvFakeIndexer{tvFeed: tvFeed, rssFeed: rssFeed}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") == "" {
			http.Error(w, "missing api key", http.StatusUnauthorized)
			return
		}
		switch r.URL.Query().Get("t") {
		case "tvsearch":
			fake.mu.Lock()
			fake.tvQueries = append(fake.tvQueries, r.URL.Query())
			items := fake.tvFeed
			if fake.tvOnce {
				fake.tvFeed = nil
			}
			fake.mu.Unlock()
			offset := r.URL.Query().Get("offset")
			if fake.failOffset != "" && offset == fake.failOffset {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			start, _ := strconv.Atoi(offset)
			start = min(start, len(items))
			writeTVFeed(w, items[start:min(start+100, len(items))])
		case "search":
			if r.URL.Query().Get("cat") != "5000" {
				writeTVFeed(w, nil)
				return
			}
			fake.mu.Lock()
			fake.rssCalls++
			items, hold := fake.rssFeed, fake.rssHold
			fake.rssHold = nil
			fake.mu.Unlock()
			if hold != nil {
				hold()
			}
			writeTVFeed(w, items)
		case "get":
			fake.mu.Lock()
			delay := fake.getDelay
			fake.mu.Unlock()
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/x-nzb")
			fmt.Fprint(w, `<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="[1/1] - &quot;episode.mkv&quot; yEnc (1/1)" date="1136214245" poster="poster &lt;poster@example.com&gt;"><groups><group>alt.binaries.test</group></groups><segments><segment bytes="1024" number="1">synthetic-part@example.com</segment></segments></file></nzb>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *tvFakeIndexer) url() string { return f.server.URL }

func (f *tvFakeIndexer) setFeeds(tvFeed, rssFeed []tvReleaseFixture) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tvFeed, f.rssFeed = tvFeed, rssFeed
}

func (f *tvFakeIndexer) queries() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values{}, f.tvQueries...)
}

func (f *tvFakeIndexer) rssCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rssCalls
}

func writeTVFeed(w http.ResponseWriter, items []tvReleaseFixture) {
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/"><channel>`)
	for _, item := range items {
		fmt.Fprintf(&body, `<item><title>%s</title><guid isPermaLink="false">%s</guid><pubDate>Fri, 02 Jan 2026 10:00:00 +0000</pubDate><enclosure url="https://example.invalid/%s.nzb" length="%d"/>`,
			escape(item.title), escape(item.guid), escape(item.guid), item.size)
		fmt.Fprintf(&body, `<newznab:attr name="size" value="%d"/>`, item.size)
		fmt.Fprintf(&body, `<newznab:attr name="season" value="%d"/>`, item.season)
		if item.episode > 0 {
			fmt.Fprintf(&body, `<newznab:attr name="episode" value="%d"/>`, item.episode)
		}
		if item.imdb != "" {
			fmt.Fprintf(&body, `<newznab:attr name="imdbid" value="%s"/>`, escape(item.imdb))
		}
		body.WriteString(`</item>`)
	}
	body.WriteString(`</channel></rss>`)
	w.Header().Set("Content-Type", "application/rss+xml")
	fmt.Fprint(w, body.String())
}

func (e *tvEnv) sync(t *testing.T, force bool) movies.SyncResult {
	t.Helper()
	result, err := e.service.Sync(context.Background(), force)
	if err != nil && !errors.Is(err, downloads.ErrNotConfigured) {
		t.Fatalf("Sync: %v", err)
	}
	return result
}

func tvQueriesForEpisode(queries []url.Values, episode int) int {
	count := 0
	for _, query := range queries {
		if query.Get("ep") == fmt.Sprint(episode) {
			count++
		}
	}
	return count
}

func TestTVAutomationSkipsFutureUnknownAndUnmonitored(t *testing.T) {
	release := tvReleaseFixture{title: "Big Buck Series 2012 S01E03 1080p WEB-DL-GRP", guid: "release-e03", size: 2 << 30, season: 1, episode: 3, imdb: "tt1111111"}
	indexer := newTVFakeIndexer(t, []tvReleaseFixture{release}, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisodeWithAirDate(t, series.ID, 1, 1, "2999-01-01")
	env.addEpisodeWithAirDate(t, series.ID, 1, 2, "")
	env.addEpisodeWithAirDate(t, series.ID, 1, 3, "2012-01-03")
	unmonitoredSeries := env.addSeries(t, "Other Show", 2011, "tt2222222")
	env.addEpisode(t, unmonitoredSeries.ID, 1, 1)
	env.patchMonitored(t, unmonitoredSeries.ID, false)

	result := env.sync(t, false)
	if result.Imported != 0 || result.Searched != 1 || result.Queued != 1 {
		t.Fatalf("sync result = %+v, want one search and one grab", result)
	}
	queries := indexer.queries()
	if len(queries) == 0 || tvQueriesForEpisode(queries, 3) == 0 {
		t.Fatalf("searches = %+v, want the past episode", queries)
	}
	if tvQueriesForEpisode(queries, 1) != 0 || tvQueriesForEpisode(queries, 2) != 0 {
		t.Fatalf("future or unknown episodes were searched: %+v", queries)
	}
	if got := env.episode(t, series.ID, 1, 1); got.LastSearchAt != nil {
		t.Fatalf("future episode has a search timestamp")
	}
	if got := env.episode(t, series.ID, 1, 2); got.LastSearchAt != nil {
		t.Fatalf("unknown episode has a search timestamp")
	}
	if got := env.episode(t, series.ID, 1, 3); got.LastSearchAt == nil {
		t.Fatalf("past episode was not marked as searched")
	}
	if got := env.episode(t, unmonitoredSeries.ID, 1, 1); got.LastSearchAt != nil {
		t.Fatalf("unmonitored episode was searched")
	}
	acquisitions, err := env.service.Store.Acquisitions(context.Background())
	if err != nil {
		t.Fatalf("Acquisitions: %v", err)
	}
	if len(acquisitions) != 1 || acquisitions[0].ReleaseID != "release-e03" || acquisitions[0].SeriesID != series.ID || acquisitions[0].Status == "" {
		t.Fatalf("acquisitions = %+v, want only the past episode grab", acquisitions)
	}
}

// addEpisodeWithAirDate stores a metadata episode, not one added by hand.
func (e *tvEnv) addEpisodeWithAirDate(t *testing.T, seriesID string, season, number int, airDate string) tv.Episode {
	t.Helper()
	episode, err := e.service.Store.UpsertEpisode(context.Background(), tv.Episode{
		SeriesID: seriesID, Title: fmt.Sprintf("Episode %d", number), Season: season, Number: number,
		AirDate: airDate, Monitored: true,
	})
	if err != nil {
		t.Fatalf("AddEpisode(S%02dE%02d): %v", season, number, err)
	}
	return episode
}

func (e *tvEnv) patchMonitored(t *testing.T, seriesID string, monitored bool) {
	t.Helper()
	if _, err := e.service.Store.Patch(context.Background(), seriesID, map[string]any{"monitored": monitored}); err != nil {
		t.Fatalf("patch monitored: %v", err)
	}
}

func TestTVAutomationSearchWindowAndForce(t *testing.T) {
	indexer := newTVFakeIndexer(t, nil, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 1, 1)

	if result := env.sync(t, false); result.Searched != 1 || result.Queued != 0 {
		t.Fatalf("first sync = %+v, want one search without a grab", result)
	}
	if count := len(indexer.queries()); count != 1 {
		t.Fatalf("tv searches after first sync = %d, want 1", count)
	}
	if result := env.sync(t, false); result.Searched != 0 {
		t.Fatalf("second sync = %+v, want the search window to hold", result)
	}
	if count := len(indexer.queries()); count != 1 {
		t.Fatalf("tv searches after second sync = %d, want 1", count)
	}
	if result := env.sync(t, true); result.Searched != 1 {
		t.Fatalf("forced sync = %+v, want one search", result)
	}
	if count := len(indexer.queries()); count != 2 {
		t.Fatalf("tv searches after forced sync = %d, want 2", count)
	}
}

func TestTVAutomationRSSMatchesStrictSeriesIdentity(t *testing.T) {
	rssFeed := []tvReleaseFixture{
		{title: "Big Buck Series 2012 S01E01 1080p WEB-DL-GRP", guid: "rss-a", size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"},
		{title: "Other Show 2011 S01E01 1080p WEB-DL-GRP", guid: "rss-b", size: 2 << 30, season: 1, episode: 1, imdb: "tt2222222"},
		{title: "Big Buck Series 2012 S01E05 1080p WEB-DL-GRP", guid: "rss-unknown", size: 2 << 30, season: 1, episode: 5, imdb: "tt1111111"},
	}
	indexer := newTVFakeIndexer(t, rssFeed, rssFeed)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	first := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, first.ID, 1, 1)
	second := env.addSeries(t, "Other Show", 2011, "tt2222222")
	env.addEpisode(t, second.ID, 1, 1)

	result := env.sync(t, false)
	if result.Queued != 2 || result.Searched != 0 {
		t.Fatalf("RSS sync = %+v, rssCalls=%d tvQueries=%+v, want two RSS grabs", result, indexer.rssCount(), indexer.queries())
	}
	if indexer.rssCount() == 0 {
		t.Fatalf("the TV RSS feed was not requested")
	}
	acquisitions, err := env.service.Store.Acquisitions(context.Background())
	if err != nil {
		t.Fatalf("Acquisitions: %v", err)
	}
	byRelease := map[string]string{}
	for _, acquisition := range acquisitions {
		byRelease[acquisition.ReleaseID] = acquisition.SeriesID
	}
	if byRelease["rss-a"] != first.ID || byRelease["rss-b"] != second.ID {
		t.Fatalf("RSS grabs = %+v, want each series matched to its own release", byRelease)
	}
	if _, ok := byRelease["rss-unknown"]; ok {
		t.Fatalf("an episode outside the catalog was grabbed: %+v", byRelease)
	}
}

func TestTVAutomationBlocksFailedReleaseAndGrabsAlternate(t *testing.T) {
	failedRelease := tvReleaseFixture{title: "Big Buck Series 2012 S01E01 1080p WEB-DL-BAD", guid: "release-bad", size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"}
	alternate := tvReleaseFixture{title: "Big Buck Series 2012 S01E01 1080p BluRay-GOOD", guid: "release-good", size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"}
	indexer := newTVFakeIndexer(t, []tvReleaseFixture{failedRelease, alternate}, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	episode := env.addEpisode(t, series.ID, 1, 1)

	env.failedJob(t, "job-bad", "release-bad", "Big Buck Series S01E01 1080p WEB-DL-BAD", "the download failed")
	env.saveAcquisition(t, tv.Acquisition{
		SeriesID: series.ID, EpisodeIDs: []string{episode.ID}, JobID: "job-bad",
		ReleaseID: "release-bad", Title: "Big Buck Series S01E01 1080p WEB-DL-BAD", Status: "queued",
	})

	result := env.sync(t, false)
	if result.Searched != 1 || result.Queued != 1 {
		t.Fatalf("retry sync = %+v, want one search and one alternate grab", result)
	}
	failed := env.acquisition(t, series.ID, "job-bad")
	if failed.Status != "superseded" || failed.Error == "" {
		t.Fatalf("failed acquisition = %+v, want the alternate grab to supersede it", failed)
	}
	blocked, err := env.service.Store.Blocked(context.Background(), series.ID, "release-bad")
	if err != nil || !blocked {
		t.Fatalf("failed release blocked = %v (%v), want true", blocked, err)
	}
	acquisitions, err := env.service.Store.Acquisitions(context.Background())
	if err != nil {
		t.Fatalf("Acquisitions: %v", err)
	}
	grabbed := ""
	for _, acquisition := range acquisitions {
		if acquisition.ReleaseID == "release-good" {
			grabbed = acquisition.Status
		}
		if acquisition.ReleaseID == "release-bad" && acquisition.Status != "failed" && acquisition.Status != "superseded" {
			t.Fatalf("blocked release was queued again: %+v", acquisition)
		}
	}
	if grabbed == "" {
		t.Fatalf("alternate release was not grabbed: %+v", acquisitions)
	}
	if got := env.episode(t, series.ID, 1, 1); got.Error == "" {
		t.Fatalf("failed download did not surface an episode error")
	}
}

func TestTVAutomationImportsBeforeProviderFailures(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "indexer down", http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	env := newTVEnv(t, library.ModeLink, failing.URL)
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	episode := env.addEpisode(t, series.ID, 1, 1)
	file := env.outputFile(t, "job-import", "Big.Buck.Series.2012.S01E01.1080p.WEB-DL.mkv", "import-first")
	env.completedJob(t, "job-import", "release-import", "Big Buck Series 2012 S01E01 1080p WEB-DL", []downloads.OutputFile{file})
	env.saveAcquisition(t, tv.Acquisition{
		SeriesID: series.ID, EpisodeIDs: []string{episode.ID}, JobID: "job-import",
		ReleaseID: "release-import", Title: "Big Buck Series 2012 S01E01 1080p WEB-DL", Status: "queued",
	})

	result, err := env.service.Sync(context.Background(), false)
	if err == nil {
		t.Fatalf("provider failures were not reported")
	}
	if result.Imported != 1 {
		t.Fatalf("import count = %d, want the import before provider work", result.Imported)
	}
	imported := env.episode(t, series.ID, 1, 1)
	if len(imported.Files) != 1 || env.readFile(t, imported.Files[0].Path) != "import-first" {
		t.Fatalf("episode files = %+v, want the completed download imported", imported.Files)
	}
	if acquisition := env.acquisition(t, series.ID, "job-import"); acquisition.Status != "imported" {
		t.Fatalf("acquisition status = %q, want imported", acquisition.Status)
	}
}

func TestTVAutomationSearchesGapAfterPartialImport(t *testing.T) {
	alternate := tvReleaseFixture{title: "Big Buck Series 2012 S01E02 1080p BluRay-GOOD", guid: "release-gap", size: 4 << 30, season: 1, episode: 2, imdb: "tt1111111"}
	indexer := newTVFakeIndexer(t, []tvReleaseFixture{alternate}, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	first := env.addEpisode(t, series.ID, 1, 1)
	second := env.addEpisode(t, series.ID, 1, 2)

	file := env.outputFile(t, "job-gap", "Big.Buck.Series.2012.S01E01.Bluray-1080p.mkv", "gap-1")
	env.completedJob(t, "job-gap", "release-gap-original", "Big Buck Series 2012 S01E01E02 Bluray-1080p", []downloads.OutputFile{file})
	env.saveAcquisition(t, tv.Acquisition{
		SeriesID: series.ID, EpisodeIDs: []string{first.ID, second.ID}, JobID: "job-gap",
		ReleaseID: "release-gap-original", Title: "Big Buck Series 2012 S01E01E02 Bluray-1080p", Status: "queued",
	})
	result := env.sync(t, false)
	if result.Imported != 1 || result.Searched != 1 || result.Queued != 1 {
		t.Fatalf("gap sync = %+v, want one import, one search, and one alternate grab", result)
	}
	if imported := env.episode(t, series.ID, 1, 1); len(imported.Files) != 1 {
		t.Fatalf("imported episode files = %+v", imported.Files)
	}
	blocked, err := env.service.Store.Blocked(context.Background(), series.ID, "release-gap-original")
	if err != nil || !blocked {
		t.Fatalf("incomplete release blocked = %v (%v), want true", blocked, err)
	}
	acquisitions, err := env.service.Store.Acquisitions(context.Background())
	if err != nil {
		t.Fatalf("Acquisitions: %v", err)
	}
	grabbed := false
	for _, acquisition := range acquisitions {
		if acquisition.ReleaseID == "release-gap" {
			grabbed = true
		}
	}
	if !grabbed {
		t.Fatalf("no alternate acquisition for the gap episode: %+v", acquisitions)
	}
	for _, query := range indexer.queries() {
		if query.Get("ep") == "1" {
			t.Fatalf("the already imported episode was searched: %+v", indexer.queries())
		}
	}
}

func TestTVAutomationPerEpisodeActiveDoesNotWedgeSeries(t *testing.T) {
	release := tvReleaseFixture{title: "Big Buck Series 2012 S01E02 1080p WEB-DL-GRP", guid: "release-e02", size: 2 << 30, season: 1, episode: 2, imdb: "tt1111111"}
	indexer := newTVFakeIndexer(t, []tvReleaseFixture{release}, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	first := env.addEpisode(t, series.ID, 1, 1)
	second := env.addEpisode(t, series.ID, 1, 2)

	env.insertJob(t, "job-active", "release-active", "Big Buck Series 2012 S01E01 1080p WEB-DL", "downloading", "", nil)
	env.saveAcquisition(t, tv.Acquisition{
		SeriesID: series.ID, EpisodeIDs: []string{first.ID}, JobID: "job-active",
		ReleaseID: "release-active", Title: "Big Buck Series 2012 S01E01 1080p WEB-DL", Status: "queued",
	})
	result := env.sync(t, false)
	if result.Searched != 1 || result.Queued != 1 {
		t.Fatalf("per-episode sync = %+v, want the free episode searched and grabbed", result)
	}
	if tvQueriesForEpisode(indexer.queries(), 2) == 0 {
		t.Fatalf("free episode was not searched: %+v", indexer.queries())
	}
	if tvQueriesForEpisode(indexer.queries(), 1) != 0 {
		t.Fatalf("episode with an in-flight acquisition was searched: %+v", indexer.queries())
	}
	if _, err := env.service.Store.Episode(context.Background(), second.ID); err != nil {
		t.Fatalf("read second episode: %v", err)
	}
}

func TestTVAutomationSearchesSeasonZero(t *testing.T) {
	release := tvReleaseFixture{title: "Big Buck Series 2012 S00E01 1080p WEB-DL-GRP", guid: "release-s00", size: 2 << 30, season: 0, episode: 1, imdb: "tt1111111"}
	indexer := newTVFakeIndexer(t, []tvReleaseFixture{release}, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 0, 1)

	result := env.sync(t, false)
	if result.Searched != 1 || result.Queued != 1 {
		t.Fatalf("season zero sync = %+v, want one search and one grab", result)
	}
	found := false
	for _, query := range indexer.queries() {
		if query.Get("season") == "0" && query.Get("ep") == "1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("season zero was not searched: %+v", indexer.queries())
	}
}

func TestTVAutomationNeverSearchesFutureOrUnknownUpgrades(t *testing.T) {
	indexer := newTVFakeIndexer(t, nil, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	future := env.addEpisodeWithAirDate(t, series.ID, 1, 1, "2999-01-01")
	unknown := env.addEpisodeWithAirDate(t, series.ID, 1, 2, "")
	for _, episode := range []tv.Episode{future, unknown} {
		rel := fmt.Sprintf("Big Buck Series (2012)/Season 01/Big Buck Series - S01E%02d [HDTV-720p].mkv", episode.Number)
		file := env.libraryFile(t, rel, "upgrade-me", "HDTV-720p")
		env.patchFiles(t, episode.ID, []movies.File{file})
	}
	result := env.sync(t, false)
	if result.Searched != 0 || result.Queued != 0 || len(indexer.queries()) != 0 {
		t.Fatalf("future or unknown upgrades were scheduled: %+v %+v", result, indexer.queries())
	}
}

func TestTVAutomationRespectsAutomaticDownloadChoice(t *testing.T) {
	ctx := context.Background()
	indexer := newTVFakeIndexer(t, nil, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 1, 1)
	if series.AutoDownload == nil || !*series.AutoDownload {
		t.Fatalf("series added without a choice = %+v; want automatic downloads", series.AutoDownload)
	}
	edit := func(auto *bool) {
		t.Helper()
		if _, err := env.service.Update(ctx, series.ID, tv.Series{Monitored: true, AutoDownload: auto, ProfileID: series.ProfileID, RootID: series.RootID}); err != nil {
			t.Fatalf("Update: %v", err)
		}
	}
	off, on := false, true
	// A series added monitored with automatic downloads off waits for a search by hand.
	waiting, err := env.service.Add(ctx, tv.AddInput{
		Metadata:  metadata.Title{IMDbID: "tt2222222", Title: "Other Show", Year: 2011, Type: "series"},
		Monitored: true, MonitorMode: "all", AutoDownload: &off, ProfileID: "hd", RootID: "tv",
	})
	if err != nil || !waiting.Monitored || *waiting.AutoDownload {
		t.Fatalf("Add with automatic downloads off = %+v, err %v", waiting, err)
	}
	env.addEpisode(t, waiting.ID, 1, 1)
	edit(&off)
	// An edit that omits the choice, like an older client's, keeps it off.
	edit(nil)
	if result := env.sync(t, true); result.Searched != 0 || len(indexer.queries()) != 0 {
		t.Fatalf("sync with automatic downloads off = %+v, queries %v; want no searches", result, indexer.queries())
	}
	edit(&on)
	if result := env.sync(t, true); result.Searched != 1 {
		t.Fatalf("sync with automatic downloads back on = %+v; want one search", result)
	}
}

func TestTVSearchNowWaitsForARunningPassAndSearchesOnlyThatSeries(t *testing.T) {
	searched := tvReleaseFixture{title: "Big Buck Series 2012 S01E01 1080p WEB-DL-GRP", guid: "release-a", size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"}
	rssFeed := []tvReleaseFixture{searched, {title: "Other Show 2011 S01E02 1080p WEB-DL-GRP", guid: "rss-other", size: 2 << 30, season: 1, episode: 2, imdb: "tt2222222"}}
	indexer := newTVFakeIndexer(t, []tvReleaseFixture{searched}, rssFeed)
	// The release drops out of the indexer between the search and the grab's re-check.
	indexer.tvOnce = true
	env := newTVEnv(t, library.ModeLink, indexer.url())
	added := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, added.ID, 1, 1)
	other := env.addSeries(t, "Other Show", 2011, "tt2222222")
	env.addEpisode(t, other.ID, 1, 2)
	// Another automation pass holds the lock; the search must wait for it instead of being dropped.
	release, held, err := db.TryLock(context.Background(), env.pool, "tv-automation")
	if err != nil || !held {
		t.Fatalf("hold automation lock: held %v, err %v", held, err)
	}
	time.AfterFunc(1500*time.Millisecond, release)
	if err := env.service.SearchNow(t.Context(), added.ID); err != nil && !errors.Is(err, downloads.ErrNotConfigured) {
		t.Fatalf("SearchNow: %v", err)
	}
	if queries := indexer.queries(); tvQueriesForEpisode(queries, 1) != 2 || tvQueriesForEpisode(queries, 2) != 0 {
		t.Fatalf("queries = %v; want only the added series searched, then re-checked by the grab", queries)
	}
	if acquisitions, err := env.service.Store.Acquisitions(t.Context()); err != nil || len(acquisitions) != 0 || indexer.rssCount() != 0 {
		t.Fatalf("acquisitions = %+v, err %v, RSS reads %d; want no grab and no RSS read for a vanished search result", acquisitions, err, indexer.rssCount())
	}
	// The next scheduled pass still reads RSS, so releases for other series are not missed.
	if result := env.sync(t, false); result.Queued != 2 {
		t.Fatalf("scheduled sync = %+v; want both RSS releases", result)
	}
}

func TestTVAutomationStopsGrabWhenAutomaticDownloadsTurnOffMidPass(t *testing.T) {
	ctx := context.Background()
	feed := []tvReleaseFixture{{title: "Big Buck Series 2012 S01E01 1080p WEB-DL-GRP", guid: "rss-a", size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"}}
	indexer := newTVFakeIndexer(t, feed, feed)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 1, 1)
	off := false
	// The pass has already chosen this series when the switch is turned off.
	indexer.mu.Lock()
	indexer.rssHold = func() {
		if _, err := env.service.Update(ctx, series.ID, tv.Series{Monitored: true, AutoDownload: &off, ProfileID: series.ProfileID, RootID: series.RootID}); err != nil {
			t.Errorf("Update: %v", err)
		}
	}
	indexer.mu.Unlock()
	if result := env.sync(t, false); result.Queued != 0 {
		t.Fatalf("sync = %+v; want no automatic grab after automatic downloads were turned off", result)
	}
	if acquisitions, err := env.service.Store.Acquisitions(ctx); err != nil || len(acquisitions) != 0 {
		t.Fatalf("acquisitions = %+v, err %v; want none", acquisitions, err)
	}
	// Choosing the release by hand still works.
	if _, err := env.service.Grab(ctx, series.ID, tv.GrabInput{Target: tv.Target{Season: 1, Episode: 1}, ReleaseID: "rss-a"}); err != nil {
		t.Fatalf("manual Grab: %v", err)
	}
}

func TestTVAutoSearchGrabsEpisodesAndSeasonsOrExplains(t *testing.T) {
	ctx := context.Background()
	feed := []tvReleaseFixture{
		{title: "Big Buck Series 2012 S01 1080p WEB-DL-GRP", guid: "pack-s01", size: 6 << 30, season: 1, imdb: "tt1111111"},
		{title: "Big Buck Series 2012 S02E01 1080p WEB-DL-GRP", guid: "s02e01", size: 2 << 30, season: 2, episode: 1, imdb: "tt1111111"},
	}
	indexer := newTVFakeIndexer(t, feed, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	for number := 1; number <= 3; number++ {
		env.addEpisode(t, series.ID, 1, number)
	}
	env.addEpisode(t, series.ID, 2, 1)
	env.addEpisode(t, series.ID, 2, 2)
	env.addEpisodeWithAirDate(t, series.ID, 3, 1, "2999-01-01")
	// A search by hand grabs even with automatic downloads off.
	off := false
	if _, err := env.service.Update(ctx, series.ID, tv.Series{Monitored: true, AutoDownload: &off, ProfileID: series.ProfileID, RootID: series.RootID}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	search := func(target tv.Target) (movies.AutoSearchResult, error) {
		t.Helper()
		return env.service.AutoSearch(ctx, series.ID, target)
	}
	if result, err := search(tv.Target{Season: 2, Episode: 1}); err != nil || result.Grabbed != 1 || len(result.Jobs) != 1 {
		t.Fatalf("episode auto search = %+v, err %v; want the episode's release grabbed", result, err)
	}
	if result, err := search(tv.Target{Season: 1}); err != nil || result.Grabbed != 1 || result.Considered != 2 {
		t.Fatalf("season auto search = %+v, err %v; want the season pack grabbed", result, err)
	}
	if acquisitions, err := env.service.Store.Acquisitions(ctx); err != nil || len(acquisitions) != 2 || len(indexer.queries()) != 2 {
		t.Fatalf("acquisitions = %+v, err %v, searches %d; want two grabs from two searches", acquisitions, err, len(indexer.queries()))
	}
	if _, err := search(tv.Target{Season: 1, Episode: 2}); !errors.Is(err, tv.ErrConflict) {
		t.Fatalf("auto search of an episode the pack covers: err %v; want a conflict", err)
	}
	if result, err := search(tv.Target{Season: 3}); err != nil || result.Grabbed != 0 || !strings.HasPrefix(result.Reason, "Nothing here needs a download") || len(indexer.queries()) != 2 {
		t.Fatalf("auto search of an unaired season = %+v, err %v; want the reason without searching", result, err)
	}
	if result, err := search(tv.Target{Season: 2, Episode: 2}); err != nil || result.Grabbed != 0 || !strings.HasPrefix(result.Reason, "No release qualifies among the 2 found; the best was rejected: ") {
		t.Fatalf("auto search without a matching release = %+v, err %v; want the best rejection", result, err)
	}
	for _, target := range []tv.Target{{Season: 4}, {Season: 1, Episode: 9}} {
		if _, err := search(target); !errors.Is(err, tv.ErrNotFound) {
			t.Fatalf("auto search of %+v outside the catalog: err %v; want not found", target, err)
		}
	}
	// A cancelled download waits for an explicit grab, and this search is one.
	acquisitions, err := env.service.Store.Acquisitions(ctx)
	if err != nil {
		t.Fatalf("Acquisitions: %v", err)
	}
	for _, acquisition := range acquisitions {
		if acquisition.ReleaseID == "s02e01" {
			if _, err := env.manager.Cancel(ctx, acquisition.JobID); err != nil {
				t.Fatalf("Cancel: %v", err)
			}
		}
	}
	if result, err := search(tv.Target{Season: 2, Episode: 1}); err != nil || result.Grabbed != 1 {
		t.Fatalf("auto search after cancelling the episode's download = %+v, err %v; want it grabbed again", result, err)
	}
}

func TestTVAutoSearchAnswersWithTheGrabsQueuedBeforeItsDeadline(t *testing.T) {
	ctx := context.Background()
	feed := []tvReleaseFixture{
		{title: "Big Buck Series 2012 S01E01 1080p WEB-DL-GRP", guid: "s01e01", size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"},
		{title: "Big Buck Series 2012 S01E02 1080p WEB-DL-GRP", guid: "s01e02", size: 2 << 30, season: 1, episode: 2, imdb: "tt1111111"},
	}
	indexer := newTVFakeIndexer(t, feed, nil)
	indexer.getDelay = 700 * time.Millisecond
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 1, 1)
	env.addEpisode(t, series.ID, 1, 2)
	// The first download fits in the time allowed; the second would run past it.
	timeout := downloads.SearchAndGrabTimeout
	downloads.SearchAndGrabTimeout = time.Second
	t.Cleanup(func() { downloads.SearchAndGrabTimeout = timeout })
	started := time.Now()
	result, err := env.service.AutoSearch(ctx, series.ID, tv.Target{Season: 1})
	if err != nil || result.Grabbed != 1 || len(result.Jobs) != 1 || !strings.Contains(result.Reason, "ran out of time; episodes still wanted: 1") || time.Since(started) > 2*time.Second {
		t.Fatalf("auto search past its deadline = %+v, err %v after %v; want the first download reported with a reason", result, err, time.Since(started))
	}
	if acquisitions, err := env.service.Store.Acquisitions(ctx); err != nil || len(acquisitions) != 1 {
		t.Fatalf("acquisitions = %+v, err %v; want only the reported download", acquisitions, err)
	}
}

// queueThenDisconnect reads as cancelled from the moment a download is recorded, like a client that leaves right after its grab commits one.
type queueThenDisconnect struct {
	context.Context
	queued *events.Client
	once   sync.Once
	done   chan struct{}
}

func (c *queueThenDisconnect) Done() <-chan struct{} {
	for {
		select {
		case event := <-c.queued.Events:
			if item, ok := event.Data.(events.Item); ok && event.Topic == events.Downloads && item.ID != "" {
				c.once.Do(func() { close(c.done) })
			}
		default:
			return c.done
		}
	}
}

func (c *queueThenDisconnect) Err() error {
	select {
	case <-c.Done():
		return context.Canceled
	default:
		return nil
	}
}

func TestTVGrabLinksItsDownloadWhenTheClientLeavesRightAfterQueueing(t *testing.T) {
	feed := []tvReleaseFixture{{title: "Big Buck Series 2012 S01E01 1080p WEB-DL-GRP", guid: "s01e01", size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"}}
	indexer := newTVFakeIndexer(t, feed, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 1, 1)
	target := tv.Target{Season: 1, Episode: 1}
	releases, err := env.service.Search(context.Background(), series.ID, target)
	if err != nil || len(releases) != 1 {
		t.Fatalf("Search = %+v, %v; want the one release", releases, err)
	}
	queued := events.Subscribe()
	t.Cleanup(queued.Close)
	ctx := &queueThenDisconnect{Context: context.Background(), queued: queued, done: make(chan struct{})}
	job, err := env.service.Grab(ctx, series.ID, tv.GrabInput{Target: target, ReleaseID: releases[0].ID})
	if err != nil || job.ID == "" || ctx.Err() == nil {
		t.Fatalf("grab whose client left once the download was queued = %+v, %v (client gone: %v); want the queued download", job, err, ctx.Err())
	}
	if acquisition := env.acquisition(t, series.ID, job.ID); acquisition.Status != "queued" {
		t.Fatalf("acquisition = %+v; want the download linked to the series", acquisition)
	}
}

func TestTVSeasonSearchFindsPacksBehindNewerEpisodes(t *testing.T) {
	ctx := context.Background()
	feed := []tvReleaseFixture{}
	for copy := range 60 {
		for number := 1; number <= 2; number++ {
			feed = append(feed, tvReleaseFixture{title: fmt.Sprintf("Big Buck Series 2012 S01E%02d 1080p BluRay-G%02d", number, copy), guid: fmt.Sprintf("s01e%02d-%d", number, copy), size: 2 << 30, season: 1, episode: number, imdb: "tt1111111"})
		}
	}
	feed = append(feed, tvReleaseFixture{title: "Big Buck Series 2012 S01 1080p WEB-DL-GRP", guid: "pack-s01", size: 6 << 30, season: 1, imdb: "tt1111111"})
	indexer := newTVFakeIndexer(t, feed, nil)
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 1, 1)
	env.addEpisode(t, series.ID, 1, 2)

	releases, err := env.service.Search(ctx, series.ID, tv.Target{Season: 1})
	if err != nil || len(releases) != len(feed) || releases[0].ID != "pack-s01" || !releases[0].Pack || !releases[0].Decision.Allowed {
		t.Fatalf("season search = %d releases, err %v; want all %d with the season pack first", len(releases), err, len(feed))
	}
	searches := len(indexer.queries())
	if searches != 2 {
		t.Fatalf("season search sent %d requests, want one per page", searches)
	}
	if job, err := env.service.Grab(ctx, series.ID, tv.GrabInput{Target: tv.Target{Season: 1}, ReleaseID: "pack-s01"}); err != nil || job.ReleaseID != "pack-s01" {
		t.Fatalf("Grab = %+v, %v; want the pack", job, err)
	}
	if again := len(indexer.queries()) - searches; again != 0 {
		t.Fatalf("grabbing a release just found searched the indexer %d more times", again)
	}
	releases, err = env.service.Search(ctx, series.ID, tv.Target{Season: 1, Episode: 1})
	if err != nil || len(releases) == 0 || releases[0].Pack {
		t.Fatalf("episode search = %+v, err %v; want the better quality ahead of the season pack", releases, err)
	}
}

func TestTVSearchKeepsReleasesFoundBeforeALaterPageFails(t *testing.T) {
	feed := []tvReleaseFixture{}
	for copy := range 150 {
		feed = append(feed, tvReleaseFixture{title: fmt.Sprintf("Big Buck Series 2012 S01E01 1080p WEB-DL-G%03d", copy), guid: fmt.Sprintf("s01e01-%d", copy), size: 2 << 30, season: 1, episode: 1, imdb: "tt1111111"})
	}
	indexer := newTVFakeIndexer(t, feed, nil)
	indexer.failOffset = "100"
	env := newTVEnv(t, library.ModeLink, indexer.url())
	series := env.addSeries(t, "Big Buck Series", 2012, "tt1111111")
	env.addEpisode(t, series.ID, 1, 1)
	ctx, failures := downloads.TrackIndexerFailures(context.Background())
	releases, err := env.service.Search(ctx, series.ID, tv.Target{Season: 1})
	if err != nil || len(releases) != 100 {
		t.Fatalf("search = %d releases, err %v; want the first page", len(releases), err)
	}
	if reported := failures(); len(reported) != 1 || !strings.Contains(reported[0].Reason, "503") {
		t.Fatalf("failures = %+v, want the failed page reported", reported)
	}
}
