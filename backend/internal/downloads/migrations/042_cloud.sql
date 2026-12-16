CREATE TABLE cloud_settings (
    id boolean PRIMARY KEY NOT NULL CHECK (id),
    data text NOT NULL CHECK (json_valid(data) AND json_type(data) = 'object')
);

-- Preserve an existing metadata proxy without enrolling the installation.
INSERT INTO cloud_settings VALUES (true, CASE WHEN EXISTS (SELECT 1 FROM movie_config)
    THEN '{"legacy":true}' ELSE '{}' END);

CREATE TABLE cloud_personalization (
    user_id text PRIMARY KEY NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
    enabled_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now'))
);
