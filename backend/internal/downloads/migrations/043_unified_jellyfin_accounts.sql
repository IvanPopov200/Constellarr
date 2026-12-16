ALTER TABLE auth_jellyfin ADD COLUMN server_id text NOT NULL DEFAULT '';
ALTER TABLE auth_jellyfin ADD COLUMN conflicts text NOT NULL DEFAULT '[]' CHECK (typeof(conflicts) = 'text' AND json_valid(conflicts));
ALTER TABLE auth_users ADD COLUMN jellyfin_removed boolean NOT NULL DEFAULT false;
