-- The old API allowed a profile with the newly reserved id. Preserve its selections under a fresh id.
CREATE TEMP TABLE renamed_subtitle_profile AS
SELECT 'profile-' || lower(hex(randomblob(8))) AS id FROM subtitle_profiles WHERE id = 'none';
UPDATE subtitle_profiles SET id = r.id, data = json_set(data, '$.id', r.id)
FROM renamed_subtitle_profile r WHERE subtitle_profiles.id = 'none';
UPDATE subtitle_assignments SET profile_id = r.id FROM renamed_subtitle_profile r WHERE profile_id = 'none';
UPDATE subtitle_config SET data = json_set(data, '$.defaultProfileId', r.id)
FROM renamed_subtitle_profile r WHERE data->>'defaultProfileId' = 'none';
DROP TABLE renamed_subtitle_profile;

-- Subtitle languages belong to a movie or series: per-video assignments become title selections, and an unmonitored video becomes 'none'.
UPDATE movies SET data = json_set(data, '$.subtitleProfileId', selection.value)
FROM (
    SELECT video_id, CASE WHEN monitored THEN profile_id ELSE 'none' END AS value
    FROM subtitle_assignments WHERE video_kind = 'movie'
) AS selection
WHERE selection.video_id = movies.id;

-- A series takes its assigned episodes' most common selection; ties prefer subtitles on, then the lowest profile id.
UPDATE tv_series SET data = json_set(data, '$.subtitleProfileId', ranked.value)
FROM (
    SELECT series_id, value, row_number() OVER (PARTITION BY series_id ORDER BY votes DESC, value = 'none', value) AS rank
    FROM (
        SELECT e.series_id, CASE WHEN a.monitored THEN a.profile_id ELSE 'none' END AS value, count(*) AS votes
        FROM subtitle_assignments a JOIN tv_episodes e ON e.id = a.video_id
        WHERE a.video_kind = 'episode'
        GROUP BY 1, 2
    )
) AS ranked
WHERE ranked.series_id = tv_series.id AND ranked.rank = 1;

-- Wanted rows of unmonitored videos are recomputed by the next scan from the title selection.
DELETE FROM subtitle_wanted WHERE status = 'ignored';

DROP TABLE subtitle_assignments;
