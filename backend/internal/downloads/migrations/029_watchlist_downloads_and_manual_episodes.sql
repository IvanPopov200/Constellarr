-- A watchlist's Monitor switch used to download automatically; keep that for watchlists saved before the two were separate.
UPDATE movie_watchlists SET data = data || jsonb_build_object('autoDownload', coalesce((data->>'monitor')::boolean, false))
WHERE NOT data ? 'autoDownload';

-- Episodes added by hand before they were flagged are the ones with an "episode-added" event that metadata never listed.
UPDATE tv_episodes SET data = data || '{"manual": true}'
WHERE NOT data ? 'tvmazeId' AND id IN (SELECT episode_id FROM tv_history WHERE type = 'episode-added');
