ALTER TABLE torrent_sources ADD COLUMN worker_id integer NOT NULL DEFAULT 0 CHECK (worker_id >= 0);
