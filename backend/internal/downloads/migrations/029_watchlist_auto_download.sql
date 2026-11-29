-- A watchlist's Monitor switch used to download automatically; keep that for watchlists saved before the two were separate.
UPDATE movie_watchlists SET data = data || jsonb_build_object('autoDownload', coalesce((data->>'monitor')::boolean, false))
WHERE NOT data ? 'autoDownload';
