-- Provider downloads remember their provider file, the saved content digest, and when a better match was last searched for.
ALTER TABLE subtitle_sidecars ADD COLUMN provider_id text NOT NULL DEFAULT '';
ALTER TABLE subtitle_sidecars ADD COLUMN file_id text NOT NULL DEFAULT '';
ALTER TABLE subtitle_sidecars ADD COLUMN download_digest text NOT NULL DEFAULT '';
ALTER TABLE subtitle_sidecars ADD COLUMN upgrade_searched_at timestamp;

-- Earlier downloads recover their file from the latest job that installed them. Without an original digest they are never upgraded.
UPDATE subtitle_sidecars SET provider_id = job.provider_id, file_id = job.file_id
FROM (
    SELECT s.video_kind, s.video_id, s.rel_path, j.payload->>'$.request.providerId' AS provider_id, j.payload->>'$.request.fileId' AS file_id,
        row_number() OVER (PARTITION BY s.video_kind, s.video_id, s.rel_path ORDER BY j.updated_at DESC) AS rank
    FROM subtitle_sidecars s JOIN subtitle_jobs j ON j.video_kind = s.video_kind AND j.video_id = s.video_id
    WHERE j.kind = 'download' AND j.status = 'done' AND s.source = 'provider:' || (j.payload->>'$.request.providerId')
        AND instr(j.detail, 'installed ' || s.rel_path || ' from ') > 0
) AS job
WHERE job.rank = 1 AND job.file_id IS NOT NULL AND job.video_kind = subtitle_sidecars.video_kind
    AND job.video_id = subtitle_sidecars.video_id AND job.rel_path = subtitle_sidecars.rel_path;

-- Provider results a person removed from a video; searches skip them until they are allowed again.
CREATE TABLE subtitle_blocklist (
    video_kind text NOT NULL,
    video_id text NOT NULL,
    provider_id text NOT NULL,
    file_id text NOT NULL,
    created_at timestamp NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f000', 'now')),
    PRIMARY KEY (video_kind, video_id, provider_id, file_id)
);

UPDATE subtitle_config SET data = json_set(data, '$.upgradeDays', 7);
