-- Older builds marked a request available as soon as its title was catalogued; requests nobody approved whose item has no files go back to review.
WITH reopened AS (
    UPDATE discovery_requests r
    SET status = 'pending', delivery = '{"phase": "searching"}', updated_at = now()
    WHERE r.status = 'available' AND r.decided_by = '' AND NOT EXISTS (
        SELECT 1 FROM (
            SELECT data FROM movies WHERE r.media_type = 'movie' AND id = r.library_id
            UNION ALL SELECT data FROM tv_episodes WHERE r.media_type = 'tv' AND series_id = r.library_id
            UNION ALL SELECT data FROM music_albums WHERE r.media_type = 'music' AND id = r.library_id
        ) item
        WHERE jsonb_path_exists(item.data, '$.files[*] ? (@.type() == "object" && !(@.missing == true))'))
    RETURNING r.id)
INSERT INTO discovery_request_events (request_id, actor, action, from_status, to_status, message)
SELECT id, 'system', 'reopened', 'available', 'pending', 'Not in the library yet; waiting for approval' FROM reopened;
