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

-- Jobs stored before the private flag was recorded take it from their metadata's bencoded private key.
UPDATE torrent_jobs SET private = true
WHERE NOT private AND position(convert_to('7:privatei1e', 'UTF8') IN coalesce(metainfo, ''::bytea)) > 0;

-- Earlier versions copied the public defaults into every job: private jobs drop them for the private rule, public jobs that still match follow the defaults.
UPDATE torrent_jobs SET seed_ratio_limit = NULL, seed_time_limit_minutes = NULL
FROM (SELECT coalesce(max(seed_ratio_limit), 1) AS ratio, coalesce(max(seed_time_limit_minutes), 0) AS minutes
      FROM torrent_settings) AS defaults
WHERE torrent_jobs.private
   OR (torrent_jobs.seed_ratio_limit = defaults.ratio AND torrent_jobs.seed_time_limit_minutes = defaults.minutes);
