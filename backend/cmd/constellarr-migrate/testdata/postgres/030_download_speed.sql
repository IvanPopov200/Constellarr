-- The recent network speed of a running Usenet download, saved with its progress so any instance can show it.
ALTER TABLE downloads ADD COLUMN IF NOT EXISTS bytes_per_second bigint NOT NULL DEFAULT 0;
