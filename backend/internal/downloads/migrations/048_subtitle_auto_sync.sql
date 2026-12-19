-- Provider downloads sync to the audio by default; sidecars keep the applied timing and jobs a structured result.
ALTER TABLE subtitle_sidecars ADD COLUMN sync_offset real;
ALTER TABLE subtitle_sidecars ADD COLUMN framerate_corrected boolean NOT NULL DEFAULT false;
ALTER TABLE subtitle_jobs ADD COLUMN result text CHECK (result IS NULL OR json_valid(result));
UPDATE subtitle_config SET data = json_set(data, '$.autoSync', json('true'));
