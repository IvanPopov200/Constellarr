-- The schema of PostgreSQL migration 33; timestamps are fixed-width UTC text (db.TimeFormat), and JSON and arrays are text, never blobs that SQLite could read as JSONB.
CREATE TABLE downloads (
    id text NOT NULL PRIMARY KEY,
    release_id text NOT NULL UNIQUE,
    title text NOT NULL,
    nzb blob NOT NULL,
    status text NOT NULL DEFAULT 'queued',
    bytes_done integer NOT NULL DEFAULT 0,
    bytes_total integer NOT NULL DEFAULT 0,
    segments_done integer NOT NULL DEFAULT 0,
    segments_total integer NOT NULL DEFAULT 0,
    missing_segments integer NOT NULL DEFAULT 0,
    error text NOT NULL DEFAULT '',
    files text NOT NULL DEFAULT '[]' CHECK (typeof(files) = 'text' AND json_valid(files)),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    movie_adopted boolean NOT NULL DEFAULT false,
    media_type text NOT NULL DEFAULT '',
    protocol text NOT NULL DEFAULT 'usenet' CHECK (protocol IN ('usenet', 'torrent')),
    pause_reason text NOT NULL DEFAULT '',
    finished_at timestamp,
    bytes_per_second integer NOT NULL DEFAULT 0,
    CONSTRAINT downloads_status_check
        CHECK (status IN ('queued', 'downloading', 'verifying', 'repairing', 'extracting', 'paused', 'cancelled', 'completed', 'failed')),
    CONSTRAINT downloads_media_type_check CHECK (media_type IN ('', 'movie', 'tv', 'music'))
);

CREATE INDEX downloads_queue_protocol_idx ON downloads (protocol, status, created_at);
-- Every indexer's copy of a downloaded release resolves to that download by title.
CREATE INDEX downloads_usenet_title_idx ON downloads (length(title)) WHERE protocol = 'usenet';
CREATE INDEX downloads_finished_idx ON downloads (protocol, finished_at DESC, id DESC) WHERE finished_at IS NOT NULL;

-- Every writer gets the finish time for free; a seeding torrent's later updates keep its original one.
CREATE TRIGGER download_finished_at_insert AFTER INSERT ON downloads
WHEN (NEW.status IN ('completed', 'failed', 'cancelled')) = (NEW.finished_at IS NULL)
BEGIN
    UPDATE downloads SET finished_at = CASE WHEN status IN ('completed', 'failed', 'cancelled')
        THEN strftime('%Y-%m-%d %H:%M:%f000', 'now') END WHERE id = NEW.id;
END;

CREATE TRIGGER download_finished_at_update AFTER UPDATE ON downloads
WHEN (NEW.status IN ('completed', 'failed', 'cancelled')) = (NEW.finished_at IS NULL)
BEGIN
    UPDATE downloads SET finished_at = CASE WHEN status IN ('completed', 'failed', 'cancelled')
        THEN strftime('%Y-%m-%d %H:%M:%f000', 'now') END WHERE id = NEW.id;
END;

CREATE TABLE settings (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    indexers text NOT NULL DEFAULT '[]' CHECK (typeof(indexers) = 'text' AND json_valid(indexers)),
    servers text NOT NULL DEFAULT '[]' CHECK (typeof(servers) = 'text' AND json_valid(servers))
);

CREATE TABLE movies (
    id text NOT NULL PRIMARY KEY,
    imdb_id text,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    added_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE UNIQUE INDEX movies_imdb_id_key ON movies (imdb_id) WHERE imdb_id IS NOT NULL;
CREATE INDEX movies_profile_idx ON movies ((data->>'profileId'));
CREATE INDEX movies_updated_idx ON movies (updated_at DESC);

CREATE TABLE movie_profiles (
    id text NOT NULL PRIMARY KEY,
    name text NOT NULL UNIQUE,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE movie_config (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE movie_acquisitions (
    job_id text NOT NULL PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE,
    movie_id text NOT NULL REFERENCES movies(id) ON DELETE CASCADE,
    release text NOT NULL DEFAULT '{}' CHECK (typeof(release) = 'text' AND json_valid(release)),
    status text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX movie_acquisitions_movie_idx ON movie_acquisitions (movie_id);

CREATE TABLE movie_history (
    id integer PRIMARY KEY AUTOINCREMENT,
    movie_id text NOT NULL REFERENCES movies(id) ON DELETE CASCADE,
    type text NOT NULL,
    message text NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX movie_history_movie_idx ON movie_history (movie_id, id DESC);

CREATE TABLE movie_blocklist (
    movie_id text NOT NULL REFERENCES movies(id) ON DELETE CASCADE,
    release_id text NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (movie_id, release_id)
);

CREATE TABLE movie_watchlists (
    id text NOT NULL PRIMARY KEY,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX movie_watchlists_profile_idx ON movie_watchlists ((data->>'profileId'));
CREATE INDEX movie_watchlists_updated_idx ON movie_watchlists (updated_at DESC);

CREATE TABLE movie_automation (
    name text NOT NULL PRIMARY KEY,
    last_run timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE download_library_files (
    job_id text NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
    name text NOT NULL,
    root_path text NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    size integer NOT NULL DEFAULT 0,
    sha256 text NOT NULL DEFAULT '',
    ready boolean NOT NULL DEFAULT false,
    PRIMARY KEY (job_id, name)
);

CREATE INDEX download_library_files_path_idx ON download_library_files (path) WHERE ready;

CREATE TABLE tv_series (
    id text NOT NULL PRIMARY KEY,
    imdb_id text,
    profile_id text REFERENCES movie_profiles(id) ON DELETE RESTRICT,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    added_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE UNIQUE INDEX tv_series_imdb_id_key ON tv_series (imdb_id) WHERE imdb_id IS NOT NULL;
CREATE INDEX tv_series_profile_idx ON tv_series (profile_id);
CREATE INDEX tv_series_updated_idx ON tv_series (updated_at DESC);

CREATE TABLE tv_episodes (
    id text NOT NULL PRIMARY KEY,
    series_id text NOT NULL REFERENCES tv_series(id) ON DELETE CASCADE,
    season integer NOT NULL,
    number integer NOT NULL,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    UNIQUE (series_id, season, number)
);

CREATE TABLE tv_config (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE tv_acquisitions (
    job_id text NOT NULL PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE,
    series_id text NOT NULL REFERENCES tv_series(id) ON DELETE CASCADE,
    release text NOT NULL DEFAULT '{}' CHECK (typeof(release) = 'text' AND json_valid(release)),
    status text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX tv_acquisitions_series_idx ON tv_acquisitions (series_id);

CREATE TABLE tv_history (
    id integer PRIMARY KEY AUTOINCREMENT,
    series_id text NOT NULL REFERENCES tv_series(id) ON DELETE CASCADE,
    episode_id text NOT NULL DEFAULT '',
    type text NOT NULL,
    message text NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX tv_history_series_idx ON tv_history (series_id, id DESC);

CREATE TABLE tv_blocklist (
    series_id text NOT NULL REFERENCES tv_series(id) ON DELETE CASCADE,
    release_id text NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (series_id, release_id)
);

CREATE TABLE tv_automation (
    name text NOT NULL PRIMARY KEY,
    last_run timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

-- Authentication, roles, sessions, API tokens, and audit history.
CREATE TABLE auth_users (
    id text NOT NULL PRIMARY KEY,
    name text NOT NULL,
    name_key text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    active boolean NOT NULL DEFAULT true,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    last_login_at timestamp
);

CREATE TABLE auth_roles (
    id text NOT NULL PRIMARY KEY,
    name text NOT NULL,
    name_key text NOT NULL UNIQUE,
    builtin boolean NOT NULL DEFAULT false,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE auth_role_permissions (
    role_id text NOT NULL REFERENCES auth_roles(id) ON DELETE CASCADE,
    permission text NOT NULL,
    PRIMARY KEY (role_id, permission)
);

CREATE TABLE auth_user_roles (
    user_id text NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
    role_id text NOT NULL REFERENCES auth_roles(id) ON DELETE RESTRICT,
    PRIMARY KEY (user_id, role_id)
);

CREATE TABLE auth_sessions (
    id text NOT NULL PRIMARY KEY,
    user_id text NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
    token_hash blob NOT NULL UNIQUE,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    expires_at timestamp NOT NULL,
    last_seen_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    client_ip text NOT NULL DEFAULT '',
    user_agent text NOT NULL DEFAULT ''
);

CREATE INDEX auth_sessions_user_idx ON auth_sessions (user_id);
CREATE INDEX auth_sessions_expires_idx ON auth_sessions (expires_at);

CREATE TABLE auth_tokens (
    id text NOT NULL PRIMARY KEY,
    user_id text NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
    name text NOT NULL,
    token_hash blob NOT NULL UNIQUE,
    permissions text NOT NULL CHECK (typeof(permissions) = 'text' AND json_type(permissions) = 'array'),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    expires_at timestamp,
    last_used_at timestamp
);

CREATE INDEX auth_tokens_user_idx ON auth_tokens (user_id);

CREATE TABLE auth_audit (
    id integer PRIMARY KEY AUTOINCREMENT,
    at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    actor_id text NOT NULL DEFAULT '',
    actor_name text NOT NULL DEFAULT '',
    action text NOT NULL,
    target text NOT NULL DEFAULT '',
    outcome text NOT NULL
);

CREATE INDEX auth_audit_at_idx ON auth_audit (at DESC);

CREATE TABLE migration_plans (
    id text NOT NULL PRIMARY KEY,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    status text NOT NULL,
    expires_at timestamp NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE migration_plan_items (
    plan_id text NOT NULL REFERENCES migration_plans (id) ON DELETE CASCADE,
    position integer NOT NULL,
    kind text NOT NULL,
    target text NOT NULL,
    label text NOT NULL,
    status text NOT NULL DEFAULT 'pending',
    message text NOT NULL DEFAULT '',
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (plan_id, position)
);

CREATE INDEX migration_plans_expires_idx ON migration_plans (expires_at);

-- Catalog items a migration created stay out of automatic search until the user finishes the migration.
CREATE TABLE migration_holds (
    kind text NOT NULL,
    key text NOT NULL,
    -- What the source app had on disk (a movie file, season:episode pairs, album MusicBrainz IDs, or * when unknown).
    owned text NOT NULL DEFAULT '[]' CHECK (typeof(owned) = 'text' AND json_type(owned) = 'array'),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (kind, key)
);

CREATE TABLE subtitle_config (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE subtitle_profiles (
    id text NOT NULL PRIMARY KEY,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE subtitle_assignments (
    video_kind text NOT NULL CHECK (video_kind IN ('movie', 'episode')),
    video_id text NOT NULL,
    profile_id text NOT NULL DEFAULT '',
    monitored boolean NOT NULL DEFAULT true,
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (video_kind, video_id)
);

CREATE TABLE subtitle_sidecars (
    video_kind text NOT NULL,
    video_id text NOT NULL,
    rel_path text NOT NULL,
    root_id text NOT NULL DEFAULT '',
    root_path text NOT NULL DEFAULT '',
    language text NOT NULL,
    format text NOT NULL,
    forced boolean NOT NULL DEFAULT false,
    hi boolean NOT NULL DEFAULT false,
    source text NOT NULL DEFAULT 'scan',
    size integer NOT NULL DEFAULT 0,
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (video_kind, video_id, rel_path)
);

CREATE INDEX subtitle_sidecars_path_idx ON subtitle_sidecars (root_path, rel_path);

CREATE TABLE subtitle_wanted (
    video_kind text NOT NULL,
    video_id text NOT NULL,
    language text NOT NULL,
    forced boolean NOT NULL DEFAULT false,
    hi boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'wanted',
    attempts integer NOT NULL DEFAULT 0,
    last_attempt_at timestamp,
    next_attempt_at timestamp,
    error text NOT NULL DEFAULT '',
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (video_kind, video_id, language, forced, hi)
);

CREATE INDEX subtitle_wanted_due_idx ON subtitle_wanted (next_attempt_at) WHERE status = 'wanted';

CREATE TABLE subtitle_history (
    id integer PRIMARY KEY AUTOINCREMENT,
    video_kind text NOT NULL DEFAULT '',
    video_id text NOT NULL DEFAULT '',
    action text NOT NULL,
    language text NOT NULL DEFAULT '',
    message text NOT NULL DEFAULT '',
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX subtitle_history_video_idx ON subtitle_history (video_kind, video_id, created_at DESC);

CREATE TABLE subtitle_jobs (
    id text NOT NULL PRIMARY KEY,
    video_kind text NOT NULL DEFAULT '',
    video_id text NOT NULL DEFAULT '',
    kind text NOT NULL,
    language text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'queued',
    progress integer NOT NULL DEFAULT 0,
    detail text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    payload text NOT NULL DEFAULT '{}' CHECK (typeof(payload) = 'text' AND json_valid(payload)),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX subtitle_jobs_video_idx ON subtitle_jobs (video_kind, video_id, created_at DESC);
CREATE INDEX subtitle_jobs_open_idx ON subtitle_jobs (created_at) WHERE status IN ('queued', 'running');

CREATE TABLE subtitle_outputs (
    id text NOT NULL PRIMARY KEY,
    job_id text NOT NULL DEFAULT '',
    video_kind text NOT NULL,
    video_id text NOT NULL,
    language text NOT NULL DEFAULT '',
    forced boolean NOT NULL DEFAULT false,
    hi boolean NOT NULL DEFAULT false,
    format text NOT NULL DEFAULT 'srt',
    origin_path text NOT NULL DEFAULT '',
    target_path text NOT NULL DEFAULT '',
    payload text NOT NULL,
    status text NOT NULL DEFAULT 'pending',
    detail text NOT NULL DEFAULT '',
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    applied_at timestamp
);

CREATE INDEX subtitle_outputs_video_idx ON subtitle_outputs (video_kind, video_id, status);

CREATE TABLE subtitle_failures (
    id integer PRIMARY KEY AUTOINCREMENT,
    video_kind text NOT NULL DEFAULT '',
    video_id text NOT NULL DEFAULT '',
    language text NOT NULL DEFAULT '',
    provider text NOT NULL DEFAULT '',
    message text NOT NULL DEFAULT '',
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX subtitle_failures_video_idx ON subtitle_failures (video_kind, video_id, created_at DESC);

CREATE TABLE music_artists (
    id text NOT NULL PRIMARY KEY,
    musicbrainz_id text,
    name text NOT NULL,
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    added_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE UNIQUE INDEX music_artists_musicbrainz_key ON music_artists (musicbrainz_id) WHERE musicbrainz_id IS NOT NULL;
CREATE INDEX music_artists_name_idx ON music_artists (lower(name));
CREATE INDEX music_artists_updated_idx ON music_artists (updated_at DESC);

CREATE TABLE music_albums (
    id text NOT NULL PRIMARY KEY,
    artist_id text NOT NULL REFERENCES music_artists(id) ON DELETE CASCADE,
    musicbrainz_id text,
    title text NOT NULL,
    release_date text NOT NULL DEFAULT '',
    album_type text NOT NULL DEFAULT '',
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    added_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE UNIQUE INDEX music_albums_musicbrainz_key ON music_albums (musicbrainz_id) WHERE musicbrainz_id IS NOT NULL;
CREATE INDEX music_albums_artist_idx ON music_albums (artist_id);
CREATE INDEX music_albums_updated_idx ON music_albums (updated_at DESC);

CREATE TABLE music_tracks (
    id text NOT NULL PRIMARY KEY,
    album_id text NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    disc integer NOT NULL DEFAULT 1,
    number integer NOT NULL DEFAULT 0,
    title text NOT NULL DEFAULT '',
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    UNIQUE (album_id, disc, number)
);

CREATE INDEX music_tracks_album_idx ON music_tracks (album_id, disc, number);

CREATE TABLE music_config (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE music_acquisitions (
    job_id text NOT NULL PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE,
    album_id text NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    release text NOT NULL DEFAULT '{}' CHECK (typeof(release) = 'text' AND json_valid(release)),
    status text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX music_acquisitions_album_idx ON music_acquisitions (album_id);

-- History keeps the names it was written with, so events stay readable after their artist or album is removed.
CREATE TABLE music_history (
    id integer PRIMARY KEY AUTOINCREMENT,
    album_id text NOT NULL DEFAULT '',
    artist_id text NOT NULL DEFAULT '',
    type text NOT NULL,
    message text NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    album_title text NOT NULL DEFAULT '',
    artist_name text NOT NULL DEFAULT ''
);

CREATE INDEX music_history_album_idx ON music_history (album_id, id DESC);

CREATE TABLE music_blocklist (
    album_id text NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    release_id text NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (album_id, release_id)
);

CREATE TABLE music_automation (
    name text NOT NULL PRIMARY KEY,
    last_run timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

-- Movie and TV adoption must not claim a music download; db.IsUnique reports the conflict.
CREATE TRIGGER movie_adoption_skips_music BEFORE INSERT ON movie_acquisitions
WHEN EXISTS (SELECT 1 FROM downloads WHERE id = NEW.job_id AND media_type = 'music')
BEGIN
    SELECT RAISE(ABORT, 'download belongs to music');
END;

CREATE TRIGGER tv_adoption_skips_music BEFORE INSERT ON tv_acquisitions
WHEN EXISTS (SELECT 1 FROM downloads WHERE id = NEW.job_id AND media_type = 'music')
BEGIN
    SELECT RAISE(ABORT, 'download belongs to music');
END;

CREATE TRIGGER movie_download_adopted AFTER INSERT ON movie_acquisitions
BEGIN
    UPDATE downloads SET movie_adopted = true, media_type = 'movie' WHERE id = NEW.job_id;
END;

CREATE TRIGGER tv_download_adopted AFTER INSERT ON tv_acquisitions
BEGIN
    UPDATE downloads SET movie_adopted = true, media_type = 'tv' WHERE id = NEW.job_id;
END;

-- Music never takes a download another media type owns, but reclaims its own after its album was removed.
CREATE TRIGGER music_acquisition_claims_download AFTER INSERT ON music_acquisitions
BEGIN
    SELECT RAISE(ABORT, 'download already belongs to another media type') FROM downloads
    WHERE id = NEW.job_id AND (media_type IN ('movie', 'tv') OR (movie_adopted AND media_type <> 'music'));
    UPDATE downloads SET movie_adopted = true, media_type = 'music' WHERE id = NEW.job_id;
END;

CREATE TABLE torrent_settings (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    listen_port integer NOT NULL DEFAULT 51413 CHECK (listen_port BETWEEN 0 AND 65535),
    dht_enabled boolean NOT NULL DEFAULT true,
    pex_enabled boolean NOT NULL DEFAULT true,
    max_active_jobs integer NOT NULL DEFAULT 3 CHECK (max_active_jobs BETWEEN 1 AND 20),
    download_limit_kbps integer NOT NULL DEFAULT 0 CHECK (download_limit_kbps >= 0),
    upload_limit_kbps integer NOT NULL DEFAULT 0 CHECK (upload_limit_kbps >= 0),
    seed_ratio_limit real NOT NULL DEFAULT 1 CHECK (seed_ratio_limit >= 0),
    seed_time_limit_minutes integer NOT NULL DEFAULT 0 CHECK (seed_time_limit_minutes >= 0),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    private_seed_ratio_limit real NOT NULL DEFAULT 1 CHECK (private_seed_ratio_limit >= 0),
    private_seed_time_limit_minutes integer NOT NULL DEFAULT 20160 CHECK (private_seed_time_limit_minutes >= 0)
);

CREATE TABLE torrent_jobs (
    id text NOT NULL PRIMARY KEY,
    info_hash text NOT NULL UNIQUE,
    name text NOT NULL DEFAULT '',
    title text NOT NULL DEFAULT '',
    release_id text NOT NULL DEFAULT '',
    source text NOT NULL DEFAULT 'magnet' CHECK (source IN ('magnet', 'file', 'torznab')),
    status text NOT NULL DEFAULT 'queued',
    magnet_uri text NOT NULL DEFAULT '',
    metainfo blob,
    private boolean NOT NULL DEFAULT false,
    bytes_done integer NOT NULL DEFAULT 0,
    uploaded integer NOT NULL DEFAULT 0,
    bytes_total integer NOT NULL DEFAULT 0,
    pieces_total integer NOT NULL DEFAULT 0,
    pieces_done integer NOT NULL DEFAULT 0,
    piece_bits blob NOT NULL DEFAULT x'',
    files text NOT NULL DEFAULT '[]' CHECK (typeof(files) = 'text' AND json_valid(files)),
    seed_ratio_limit real CHECK (seed_ratio_limit >= 0),
    seed_time_limit_minutes integer CHECK (seed_time_limit_minutes >= 0),
    seeding_started_at timestamp,
    seeding_seconds integer NOT NULL DEFAULT 0,
    error text NOT NULL DEFAULT '',
    added_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    completed_at timestamp,
    source_id text NOT NULL DEFAULT '',
    CONSTRAINT torrent_jobs_status_check
        CHECK (status IN ('queued', 'metadata', 'checking', 'downloading', 'seeding', 'paused', 'completed', 'failed', 'cancelled'))
);

CREATE INDEX torrent_jobs_status_idx ON torrent_jobs (status, added_at);

CREATE TABLE torrent_sources (
    id text NOT NULL PRIMARY KEY,
    name text NOT NULL,
    url text NOT NULL,
    api_key text NOT NULL DEFAULT '',
    categories text NOT NULL DEFAULT '[]' CHECK (typeof(categories) = 'text' AND json_valid(categories)),
    enabled boolean NOT NULL DEFAULT true,
    added_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    seed_ratio_limit real CHECK (seed_ratio_limit >= 0),
    seed_time_limit_minutes integer CHECK (seed_time_limit_minutes >= 0),
    min_seeders integer NOT NULL DEFAULT 1 CHECK (min_seeders >= 0),
    rss_checked_at timestamp,
    rss_retry_at timestamp,
    rss_failures integer NOT NULL DEFAULT 0,
    rss_error text NOT NULL DEFAULT '',
    definition_id text NOT NULL DEFAULT '',
    worker_id integer NOT NULL DEFAULT 0 CHECK (worker_id >= 0)
);

CREATE UNIQUE INDEX torrent_sources_public_definition ON torrent_sources (definition_id) WHERE definition_id <> '';

CREATE TABLE torrent_processing (
    job_id text NOT NULL PRIMARY KEY REFERENCES torrent_jobs(id) ON DELETE CASCADE,
    state text NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'running', 'completed', 'failed', 'skipped')),
    error text NOT NULL DEFAULT '',
    input_root text NOT NULL DEFAULT '',
    files text NOT NULL DEFAULT '[]' CHECK (typeof(files) = 'text' AND json_valid(files)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX torrent_processing_state_idx ON torrent_processing (state, updated_at);

CREATE TABLE operations_events (
    id integer PRIMARY KEY AUTOINCREMENT,
    at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    kind text NOT NULL CHECK (kind IN ('download_failed', 'import_error', 'provider_failure', 'backup', 'backup_failed', 'restore', 'alert', 'notification_failed')),
    severity text NOT NULL CHECK (severity IN ('info', 'warning', 'critical')),
    source text NOT NULL DEFAULT '',
    message text NOT NULL DEFAULT '',
    ref text NOT NULL DEFAULT ''
);

CREATE INDEX operations_events_recent_idx ON operations_events (id DESC);
CREATE INDEX operations_events_kind_idx ON operations_events (kind, id DESC);

CREATE TABLE operations_alert_rules (
    name text NOT NULL PRIMARY KEY,
    enabled boolean NOT NULL DEFAULT true,
    severity text NOT NULL DEFAULT 'warning' CHECK (severity IN ('info', 'warning', 'critical')),
    config text NOT NULL DEFAULT '{}' CHECK (typeof(config) = 'text' AND json_valid(config)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

INSERT INTO operations_alert_rules (name, severity, config) VALUES
    ('filesystem_low_space', 'warning', '{"minimumFreeBytes": 10737418240, "minimumFreePercent": 10}'),
    ('provider_failures', 'warning', '{"windowMinutes": 60, "threshold": 3}'),
    ('download_import_failures', 'warning', '{"windowMinutes": 60, "threshold": 3}'),
    ('job_stuck', 'warning', '{"stuckMinutes": 120}'),
    ('db_health', 'critical', '{"failures": 2}');

CREATE TABLE operations_alert_state (
    name text NOT NULL PRIMARY KEY REFERENCES operations_alert_rules(name) ON DELETE CASCADE,
    firing boolean NOT NULL DEFAULT false,
    severity text NOT NULL DEFAULT 'warning',
    message text NOT NULL DEFAULT '',
    value real NOT NULL DEFAULT 0,
    since timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE operations_alert_events (
    id integer PRIMARY KEY AUTOINCREMENT,
    name text NOT NULL,
    firing boolean NOT NULL,
    severity text NOT NULL,
    message text NOT NULL DEFAULT '',
    value real NOT NULL DEFAULT 0,
    notified_at timestamp,
    at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX operations_alert_events_recent_idx ON operations_alert_events (id DESC);
CREATE INDEX operations_alert_events_notify_idx ON operations_alert_events (name, firing, notified_at DESC);

CREATE TABLE operations_config (
    name text NOT NULL PRIMARY KEY,
    data text NOT NULL DEFAULT '{}' CHECK (typeof(data) = 'text' AND json_valid(data)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

INSERT INTO operations_config (name, data) VALUES ('webhook', '{}'), ('backups', '{}');

CREATE TABLE discovery_requests (
    id text NOT NULL PRIMARY KEY,
    user_id text NOT NULL,
    media_type text NOT NULL CHECK (media_type IN ('movie', 'tv', 'music')),
    provider text NOT NULL DEFAULT '',
    provider_id text NOT NULL CHECK (length(provider_id) BETWEEN 1 AND 128),
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 256),
    year integer NOT NULL DEFAULT 0 CHECK (year BETWEEN 0 AND 2200),
    poster text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approving', 'approved', 'rejected', 'cancelled', 'available')),
    message text NOT NULL DEFAULT '',
    decision_note text NOT NULL DEFAULT '',
    decided_by text NOT NULL DEFAULT '',
    decided_at timestamp,
    library_id text NOT NULL DEFAULT '',
    delivery text NOT NULL DEFAULT '{}' CHECK (typeof(delivery) = 'text' AND json_valid(delivery)),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    CONSTRAINT discovery_requests_approved_needs_library
        CHECK (status NOT IN ('approved', 'available') OR library_id <> '')
);

-- Only rejected and cancelled requests release the key so a user can submit the media again.
CREATE UNIQUE INDEX discovery_requests_active_key
    ON discovery_requests (user_id, media_type, provider_id)
    WHERE status IN ('pending', 'approving', 'approved', 'available');

CREATE INDEX discovery_requests_user_idx ON discovery_requests (user_id, created_at DESC);
CREATE INDEX discovery_requests_queue_idx ON discovery_requests (status, created_at DESC);

CREATE TABLE discovery_request_events (
    id integer PRIMARY KEY AUTOINCREMENT,
    request_id text NOT NULL REFERENCES discovery_requests(id) ON DELETE CASCADE,
    actor text NOT NULL,
    action text NOT NULL,
    from_status text NOT NULL DEFAULT '',
    to_status text NOT NULL DEFAULT '',
    message text NOT NULL DEFAULT '',
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX discovery_request_events_request_idx ON discovery_request_events (request_id, id);

CREATE TABLE discovery_request_comments (
    id integer PRIMARY KEY AUTOINCREMENT,
    request_id text NOT NULL REFERENCES discovery_requests(id) ON DELETE CASCADE,
    user_id text NOT NULL,
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 1000),
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX discovery_request_comments_request_idx ON discovery_request_comments (request_id, id);

CREATE TABLE discovery_ai_config (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    data text NOT NULL CHECK (typeof(data) = 'text' AND json_valid(data)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE discovery_recommendations (
    id text NOT NULL PRIMARY KEY,
    user_id text NOT NULL,
    model text NOT NULL DEFAULT '',
    media_type text NOT NULL DEFAULT '',
    input text NOT NULL DEFAULT '{}' CHECK (typeof(input) = 'text' AND json_valid(input)),
    candidates text NOT NULL DEFAULT '[]' CHECK (typeof(candidates) = 'text' AND json_valid(candidates)),
    warnings text NOT NULL DEFAULT '[]' CHECK (typeof(warnings) = 'text' AND json_valid(warnings)),
    accepted_at timestamp,
    accepted_action text NOT NULL DEFAULT '',
    accepted_id text NOT NULL DEFAULT '',
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE INDEX discovery_recommendations_user_idx ON discovery_recommendations (user_id, created_at DESC);

CREATE TABLE discovery_automation (
    name text NOT NULL PRIMARY KEY,
    last_run timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

CREATE TABLE download_policy (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    config text NOT NULL DEFAULT '{}' CHECK (typeof(config) = 'text' AND json_valid(config)),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

INSERT INTO download_policy (id) VALUES (true);

CREATE TABLE download_storage (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    retention_hours integer NOT NULL DEFAULT 0 CHECK (retention_hours BETWEEN 0 AND 8760),
    reserve_bytes integer NOT NULL DEFAULT 1073741824 CHECK (reserve_bytes BETWEEN 0 AND 1099511627776),
    updated_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);

INSERT INTO download_storage (id) VALUES (true);

-- A fresh installation starts the Setup guide; the PostgreSQL converter carries over an existing step.
CREATE TABLE onboarding (
    id boolean NOT NULL PRIMARY KEY CHECK (id),
    step text NOT NULL,
    methods text NOT NULL DEFAULT '[]' CHECK (typeof(methods) = 'text' AND json_type(methods) = 'array')
);

INSERT INTO onboarding (id, step) VALUES (true, '');
