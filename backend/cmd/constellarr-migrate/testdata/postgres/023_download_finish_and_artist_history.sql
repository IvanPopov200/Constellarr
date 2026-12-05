ALTER TABLE downloads ADD COLUMN finished_at timestamptz;

UPDATE downloads SET finished_at = updated_at WHERE status IN ('completed', 'failed', 'cancelled');

CREATE INDEX downloads_finished_idx ON downloads (protocol, finished_at DESC, id DESC) WHERE finished_at IS NOT NULL;

-- Every writer gets the finish time for free; a seeding torrent's later updates keep its original one.
CREATE FUNCTION set_download_finished_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status IN ('completed', 'failed', 'cancelled') THEN
        NEW.finished_at := coalesce(NEW.finished_at, now());
    ELSE
        NEW.finished_at := NULL;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER download_finished_at BEFORE INSERT OR UPDATE ON downloads
FOR EACH ROW EXECUTE FUNCTION set_download_finished_at();

UPDATE music_history h SET artist_id = a.artist_id
FROM music_albums a WHERE h.artist_id = '' AND h.album_id = a.id;
