package subtitles

import (
	"context"
	"testing"
	"time"
)

// A large library pages missing subtitles in SQL: movies stay reachable past a thousand episodes, and episodes keep series order.
func TestWantedPagesLargeLibrariesWithoutTheCatalog(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO movies (id, imdb_id, data) VALUES
			('m-zulu', 'tt0000002', '{"metadata":{"title":"Zulu","year":1964}}'),
			('m-alpha', 'TT0000001', '{"metadata":{"title":"alpha","year":2001}}'),
			('m-done', NULL, '{"metadata":{"title":"Done","year":2010}}')`,
		`INSERT INTO tv_series (id, imdb_id, data) VALUES
			('s-big', 'tt0000010', '{"metadata":{"title":"Big Show","year":2015}}'),
			('s-cozy', NULL, '{"metadata":{"title":"Cozy Show","year":2020}}')`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1200)
		 INSERT INTO tv_episodes (id, series_id, season, number, data)
		 SELECT 'big-' || i, 's-big', 1 + i / 100, i % 100, json_object('title', 'Part ' || i) FROM n`,
		`INSERT INTO tv_episodes (id, series_id, season, number, data) VALUES
			('cozy-2', 's-cozy', 1, 2, '{"title":"Second","imdbId":"tt0000022"}'),
			('cozy-1', 's-cozy', 1, 1, '{"title":"First"}')`,
		`INSERT INTO subtitle_wanted (video_kind, video_id, language, status, next_attempt_at, error) VALUES
			('movie', 'm-zulu', 'en', 'wanted', '2030-01-01 00:00:00', ''),
			('movie', 'm-zulu', 'fr', 'satisfied', NULL, ''),
			('movie', 'm-alpha', 'de', 'wanted', NULL, 'provider quota exceeded'),
			('movie', 'm-alpha', 'en', 'wanted', NULL, ''),
			('movie', 'm-done', 'en', 'satisfied', NULL, ''),
			('movie', 'm-removed', 'en', 'wanted', NULL, ''),
			('episode', 'cozy-2', 'en', 'wanted', NULL, ''),
			('episode', 'cozy-1', 'en', 'cutoff', NULL, '')`,
		`INSERT INTO subtitle_wanted (video_kind, video_id, language, status) SELECT 'episode', id, 'en', 'wanted' FROM tv_episodes WHERE series_id = 's-big'`,
	} {
		if _, err := fixture.pool.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}

	page, err := fixture.service.Wanted(ctx, "", 2, 0)
	if err != nil || page.Total != 1203 || len(page.Items) != 2 {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	alpha, zulu := page.Items[0], page.Items[1]
	if alpha.Video.ID != "m-alpha" || alpha.Video.IMDbID != "tt0000001" || alpha.Video.Year != 2001 || len(alpha.Wanted) != 2 || alpha.Wanted[0].Error == "" {
		t.Fatalf("alpha = %+v", alpha)
	}
	// Only missing variants come back; the satisfied French row stays out.
	if zulu.Video.ID != "m-zulu" || len(zulu.Wanted) != 1 || zulu.Wanted[0].NextAttemptAt == nil {
		t.Fatalf("zulu = %+v", zulu)
	}

	episodes, err := fixture.service.Wanted(ctx, KindEpisode, 3, 1199)
	if err != nil || episodes.Total != 1201 || len(episodes.Items) != 2 {
		t.Fatalf("last episode page = %+v, %v", episodes, err)
	}
	last, cozy := episodes.Items[0].Video, episodes.Items[1].Video
	if last.ID != "big-1200" || last.Title != "S13E00 · Part 1200" || last.SeriesTitle != "Big Show" {
		t.Fatalf("last Big Show episode = %+v", last)
	}
	if cozy.ID != "cozy-2" || cozy.Title != "S01E02 · Second" || cozy.SeriesID != "s-cozy" || cozy.IMDbID != "tt0000022" || cozy.SeriesIMDbID != "tt0000022" || cozy.Year != 2020 {
		t.Fatalf("cozy episode = %+v", cozy)
	}
	if beyond, err := fixture.service.Wanted(ctx, KindMovie, 10, 50); err != nil || beyond.Total != 2 || len(beyond.Items) != 0 {
		t.Fatalf("page past the end = %+v, %v", beyond, err)
	}
}

// Home sees pending reviews and the latest failure of each job, until a newer job for that language replaces it.
func TestAttentionReportsReviewsAndUnreplacedFailures(t *testing.T) {
	fixture := newServiceFixture(t, nil)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := fixture.pool.Exec(ctx, `INSERT INTO movies (id, data) VALUES
		('m-a', '{"metadata":{"title":"Arrival"}}'), ('m-b', '{"metadata":{"title":"Brazil"}}'), ('m-c', '{"metadata":{"title":"Casablanca"}}')`); err != nil {
		t.Fatal(err)
	}
	empty, err := fixture.service.Attention(ctx)
	if err != nil || empty.Review != 0 || empty.ReviewVideo != nil || len(empty.Failed) != 0 {
		t.Fatalf("empty attention = %+v, %v", empty, err)
	}
	for _, output := range []Output{{VideoKind: KindMovie, VideoID: "m-b"}, {VideoKind: KindMovie, VideoID: "m-b"}, {VideoKind: KindMovie, VideoID: "m-a"}, {VideoKind: KindMovie, VideoID: "m-removed"}} {
		output.Payload = sampleSRT
		if _, err := fixture.service.store.SaveOutput(ctx, output); err != nil {
			t.Fatal(err)
		}
	}
	jobs := []struct {
		id, video, kind, status string
		at                      time.Time
	}{
		{"replaced", "m-a", "download", "failed", now.Add(-2 * time.Hour)},
		{"retried", "m-a", "download", "done", now.Add(-time.Hour)},
		{"sync-failed", "m-a", "sync", "failed", now.Add(-time.Hour)},
		{"older", "m-b", "download", "failed", now.Add(-8 * 24 * time.Hour)},
		{"other-language", "m-b", "download", "done", now},
		{"current", "m-c", "translate", "failed", now.Add(-time.Minute)},
	}
	for _, job := range jobs {
		if _, err := fixture.pool.Exec(ctx, `INSERT INTO subtitle_jobs (id, video_kind, video_id, kind, status, language, error, created_at, updated_at)
			VALUES (?1, 'movie', ?2, ?3, ?4, CASE WHEN ?1 = 'other-language' THEN 'fr' ELSE 'en' END, 'provider quota exceeded', ?5, ?5)`, job.id, job.video, job.kind, job.status, job.at); err != nil {
			t.Fatal(err)
		}
	}
	// A deleted series can leave an entire page of job history behind.
	if _, err := fixture.pool.Exec(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?1)
		INSERT INTO subtitle_jobs (id, video_kind, video_id, kind, status)
		SELECT 'gone-' || i, 'episode', 'removed-' || i, 'download', 'failed' FROM n`, maxJobLimit); err != nil {
		t.Fatal(err)
	}
	attention, err := fixture.service.Attention(ctx)
	if err != nil || attention.Review != 3 || attention.ReviewVideo == nil || attention.ReviewVideo.Title != "Arrival" {
		t.Errorf("attention = %+v, %v", attention, err)
	}
	if len(attention.Failed) != 3 || attention.Failed[0].Job.ID != "current" || attention.Failed[0].Video.Title != "Casablanca" || attention.Failed[1].Job.ID != "sync-failed" || attention.Failed[2].Job.ID != "older" {
		t.Fatalf("failed jobs = %+v", attention.Failed)
	}
}
