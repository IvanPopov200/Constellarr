CREATE TABLE discovery_dismissals (
    user_id text NOT NULL,
    media_type text NOT NULL,
    title_key text NOT NULL,
    title text NOT NULL DEFAULT '',
    provider_id text NOT NULL DEFAULT '',
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (user_id, media_type, title_key)
);

CREATE INDEX discovery_dismissals_user_idx ON discovery_dismissals (user_id, media_type, created_at DESC);
