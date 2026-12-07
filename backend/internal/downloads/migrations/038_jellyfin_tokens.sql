-- Jellyfin access tokens the phone app plays with, bound to the server that issued them; a row without an account waits to be revoked there.
CREATE TABLE auth_jellyfin_tokens (
    token text NOT NULL PRIMARY KEY,
    server text NOT NULL,
    user_id text UNIQUE REFERENCES auth_users(id) ON DELETE SET NULL
);
