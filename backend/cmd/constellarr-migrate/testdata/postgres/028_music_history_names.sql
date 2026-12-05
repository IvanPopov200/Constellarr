-- History keeps the names it was written with, so events stay readable after their artist or album is removed.
ALTER TABLE music_history
    ADD COLUMN album_title text NOT NULL DEFAULT '',
    ADD COLUMN artist_name text NOT NULL DEFAULT '';

UPDATE music_history h
SET album_title = coalesce(al.title, ''), artist_name = coalesce(ar.name, '')
FROM music_history src
LEFT JOIN music_albums al ON al.id = src.album_id
LEFT JOIN music_artists ar ON ar.id = coalesce(nullif(src.artist_id, ''), al.artist_id)
WHERE h.id = src.id;
