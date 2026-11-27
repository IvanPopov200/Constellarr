-- Monitoring used to authorize automatic downloads; keep that for movies saved before the two were separate.
UPDATE movies SET data = data || jsonb_build_object('autoDownload', coalesce((data->>'monitored')::boolean, false))
WHERE NOT data ? 'autoDownload';
