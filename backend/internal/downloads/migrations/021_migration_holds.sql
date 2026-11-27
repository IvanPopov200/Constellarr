-- Catalog items a migration created stay out of automatic search until the user finishes the migration.
CREATE TABLE IF NOT EXISTS migration_holds (
    kind text NOT NULL,
    key text NOT NULL,
    -- What the source app had on disk (a movie file, season:episode pairs, album MusicBrainz IDs, or * when unknown).
    owned text[] NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, key)
);
