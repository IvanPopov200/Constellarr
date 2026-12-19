-- A provider that reported a quota or rate limit is skipped until the time it lifts, across restarts.
CREATE TABLE subtitle_provider_pauses (
    provider_id text NOT NULL PRIMARY KEY,
    paused_until timestamp NOT NULL,
    reason text NOT NULL DEFAULT ''
);

-- Automatic searches take the most recently imported files first.
ALTER TABLE subtitle_wanted ADD COLUMN imported_at timestamp;

UPDATE subtitle_wanted SET imported_at = (
    SELECT max(strftime('%Y-%m-%d %H:%M:%f000', f.value->>'importedAt'))
    FROM movies m, json_each(m.data, '$.files') f
    WHERE m.id = subtitle_wanted.video_id AND f.value->>'importedAt' > '0001-01-02'
        AND NOT coalesce(f.value->>'missing', false) AND coalesce(f.value->>'path', '') <> ''
) WHERE video_kind = 'movie';

UPDATE subtitle_wanted SET imported_at = (
    SELECT max(strftime('%Y-%m-%d %H:%M:%f000', f.value->>'importedAt'))
    FROM tv_episodes e, json_each(e.data, '$.files') f
    WHERE e.id = subtitle_wanted.video_id AND f.value->>'importedAt' > '0001-01-02' AND coalesce(f.value->>'path', '') <> ''
) WHERE video_kind = 'episode';
