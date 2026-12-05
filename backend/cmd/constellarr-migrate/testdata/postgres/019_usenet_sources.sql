-- Lists of indexers and news servers replace the single indexer and account; list order is priority.
ALTER TABLE settings
    ADD COLUMN indexers jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN servers jsonb NOT NULL DEFAULT '[]';

-- Only configured sources carry over; fallback hosts shared the primary account and served only missing articles, so they become backups.
UPDATE settings SET
    indexers = CASE WHEN indexer_url = '' OR indexer_api_key = '' THEN '[]'::jsonb ELSE jsonb_build_array(jsonb_build_object(
        'id', 'default', 'url', indexer_url, 'apiKey', indexer_api_key,
        'name', coalesce(nullif(regexp_replace(substring(indexer_url FROM '://([^/:?#]+)'), '^api\.', ''), ''), 'Indexer'),
        'enabled', true, 'categories', '[]'::jsonb)) END,
    servers = coalesce((SELECT jsonb_agg(jsonb_build_object(
        'id', CASE WHEN position = 0 THEN 'default' ELSE 'fallback' || position END,
        'name', host, 'host', host, 'port', usenet_port, 'tls', true,
        'username', usenet_username, 'password', usenet_password, 'connections', usenet_connections,
        'backup', position > 0, 'enabled', true) ORDER BY position)
        FROM (SELECT usenet_host, 0::bigint UNION ALL SELECT value, ordinality
              FROM jsonb_array_elements_text(usenet_fallback_hosts) WITH ORDINALITY) AS hosts(host, position)
        WHERE usenet_username <> '' AND usenet_password <> ''), '[]'::jsonb);

ALTER TABLE settings
    DROP COLUMN indexer_url,
    DROP COLUMN indexer_api_key,
    DROP COLUMN usenet_host,
    DROP COLUMN usenet_port,
    DROP COLUMN usenet_username,
    DROP COLUMN usenet_password,
    DROP COLUMN usenet_connections,
    DROP COLUMN usenet_fallback_hosts;

-- Every indexer's copy of a downloaded release resolves to that download by title.
CREATE INDEX downloads_usenet_title_idx ON downloads (lower(title)) WHERE protocol = 'usenet';
