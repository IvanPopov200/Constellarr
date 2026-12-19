-- Provider downloads remember the score and match reason they were chosen with.
ALTER TABLE subtitle_sidecars ADD COLUMN score integer NOT NULL DEFAULT 0;
ALTER TABLE subtitle_sidecars ADD COLUMN matched_by text NOT NULL DEFAULT '';

-- Scores now run from 0 to 100: the old default cutoff of 55 becomes the new default of 60, and higher cutoffs stay within range.
UPDATE subtitle_config SET data = json_set(data, '$.cutoffScore', CASE WHEN data->>'cutoffScore' = 55 THEN 60 ELSE min(data->>'cutoffScore', 100) END)
WHERE data->>'cutoffScore' > 0;
