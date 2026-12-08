ALTER TABLE torrent_sources ADD COLUMN definition_private boolean NOT NULL DEFAULT false;
ALTER TABLE torrent_sources ADD COLUMN definition_config text NOT NULL DEFAULT '{}'
    CHECK (typeof(definition_config) = 'text' AND json_valid(definition_config));
ALTER TABLE torrent_sources ADD COLUMN definition_cookies text NOT NULL DEFAULT '[]'
    CHECK (typeof(definition_cookies) = 'text' AND json_valid(definition_cookies));
