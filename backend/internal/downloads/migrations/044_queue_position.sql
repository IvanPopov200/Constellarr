-- The place a user gave a transfer in its queue; transfers without one follow in the order they were added.
ALTER TABLE downloads ADD COLUMN queue_position integer;
ALTER TABLE torrent_jobs ADD COLUMN queue_position integer;
