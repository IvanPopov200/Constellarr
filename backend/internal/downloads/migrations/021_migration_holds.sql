-- Catalog items a migration created stay out of automatic search until the user finishes the migration.
CREATE TABLE IF NOT EXISTS migration_holds (
    kind text NOT NULL,
    key text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, key)
);
