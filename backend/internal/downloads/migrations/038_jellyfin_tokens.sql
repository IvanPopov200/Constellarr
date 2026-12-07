-- Jellyfin access tokens the phone app plays with; a row without an account waits to be revoked in Jellyfin.
CREATE TABLE auth_jellyfin_tokens (
    token text NOT NULL PRIMARY KEY,
    user_id text UNIQUE REFERENCES auth_users(id) ON DELETE SET NULL
);
