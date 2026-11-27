ALTER TABLE torrent_settings
    ADD COLUMN private_seed_ratio_limit double precision NOT NULL DEFAULT 1 CHECK (private_seed_ratio_limit >= 0),
    ADD COLUMN private_seed_time_limit_minutes integer NOT NULL DEFAULT 20160 CHECK (private_seed_time_limit_minutes >= 0);

ALTER TABLE torrent_sources
    ADD COLUMN seed_ratio_limit double precision CHECK (seed_ratio_limit >= 0),
    ADD COLUMN seed_time_limit_minutes integer CHECK (seed_time_limit_minutes >= 0),
    ADD COLUMN min_seeders integer NOT NULL DEFAULT 1 CHECK (min_seeders >= 0),
    ADD COLUMN rss_checked_at timestamptz,
    ADD COLUMN rss_retry_at timestamptz,
    ADD COLUMN rss_failures integer NOT NULL DEFAULT 0,
    ADD COLUMN rss_error text NOT NULL DEFAULT '';

ALTER TABLE torrent_jobs
    ADD COLUMN source_id text NOT NULL DEFAULT '',
    ALTER COLUMN seed_ratio_limit DROP NOT NULL,
    ALTER COLUMN seed_ratio_limit DROP DEFAULT,
    ALTER COLUMN seed_time_limit_minutes DROP NOT NULL,
    ALTER COLUMN seed_time_limit_minutes DROP DEFAULT;

-- Jobs that copied the defaults when they were added follow the defaults from now on, including the private rule.
UPDATE torrent_jobs SET seed_ratio_limit = NULL, seed_time_limit_minutes = NULL
FROM (SELECT coalesce(max(seed_ratio_limit), 1) AS ratio, coalesce(max(seed_time_limit_minutes), 0) AS minutes
      FROM torrent_settings) AS defaults
WHERE torrent_jobs.seed_ratio_limit = defaults.ratio AND torrent_jobs.seed_time_limit_minutes = defaults.minutes;
