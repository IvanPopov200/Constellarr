ALTER TABLE auth_users ADD COLUMN jellyfin_id text;
ALTER TABLE auth_users ADD COLUMN jellyfin_disabled boolean NOT NULL DEFAULT false;

CREATE UNIQUE INDEX auth_users_jellyfin_idx ON auth_users (jellyfin_id);

CREATE TABLE auth_jellyfin (
    id boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (id),
    default_role text NOT NULL DEFAULT 'viewer',
    synced_at timestamp,
    error text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '[]' CHECK (typeof(notes) = 'text' AND json_valid(notes))
);

INSERT INTO auth_jellyfin DEFAULT VALUES;
