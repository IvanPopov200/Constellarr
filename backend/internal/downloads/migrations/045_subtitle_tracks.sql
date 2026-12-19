-- Audio and subtitle tracks probed from each video file, reused until the file's path, size or modification time changes.
CREATE TABLE subtitle_tracks (
    video_kind text NOT NULL,
    video_id text NOT NULL,
    file_path text NOT NULL,
    size integer NOT NULL,
    mod_time integer NOT NULL,
    streams text NOT NULL DEFAULT '[]',
    error text NOT NULL DEFAULT '',
    probed_at timestamp NOT NULL,
    PRIMARY KEY (video_kind, video_id)
);

UPDATE subtitle_config SET data = json_set(data, '$.embeddedSubtitles', json('true'));
