-- Lists of indexers and news servers replace the single indexer and account; list order is priority.
ALTER TABLE settings
    ADD COLUMN indexers jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN servers jsonb NOT NULL DEFAULT '[]';

-- Fallback hosts shared the primary account and served only missing articles, so they become backup servers.
UPDATE settings SET
    indexers = CASE WHEN indexer_url = '' THEN '[]'::jsonb ELSE jsonb_build_array(jsonb_build_object(
        'id', 'default', 'url', indexer_url, 'apiKey', indexer_api_key,
        'name', coalesce(nullif(regexp_replace(substring(indexer_url FROM '://([^/:?#]+)'), '^api\.', ''), ''), 'Indexer'),
        'enabled', indexer_api_key <> '', 'categories', '[]'::jsonb)) END,
    servers = (SELECT jsonb_agg(jsonb_build_object(
        'id', CASE WHEN position = 0 THEN 'default' ELSE 'fallback' || position END,
        'name', host, 'host', host, 'port', usenet_port, 'tls', true,
        'username', usenet_username, 'password', usenet_password, 'connections', usenet_connections,
        'backup', position > 0, 'enabled', true) ORDER BY position)
        FROM (SELECT usenet_host, 0::bigint UNION ALL SELECT value, ordinality
              FROM jsonb_array_elements_text(usenet_fallback_hosts) WITH ORDINALITY) AS hosts(host, position));

ALTER TABLE settings
    DROP COLUMN indexer_url,
    DROP COLUMN indexer_api_key,
    DROP COLUMN usenet_host,
    DROP COLUMN usenet_port,
    DROP COLUMN usenet_username,
    DROP COLUMN usenet_password,
    DROP COLUMN usenet_connections,
    DROP COLUMN usenet_fallback_hosts;
