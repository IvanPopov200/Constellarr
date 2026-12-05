-- A music download whose acquisition went with its removed album stays music's to claim again.
CREATE OR REPLACE FUNCTION music_claim_download() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owned boolean;
BEGIN
    SELECT media_type IN ('movie', 'tv') OR (movie_adopted AND media_type <> 'music') INTO owned FROM downloads WHERE id = NEW.job_id FOR UPDATE;
    IF owned THEN
        RAISE EXCEPTION 'download % already belongs to another media type', NEW.job_id USING ERRCODE = '23505';
    END IF;
    UPDATE downloads SET movie_adopted = true, media_type = 'music' WHERE id = NEW.job_id;
    RETURN NEW;
END;
$$;
