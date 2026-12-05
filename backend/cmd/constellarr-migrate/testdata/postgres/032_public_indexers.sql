ALTER TABLE torrent_sources ADD COLUMN definition_id text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX torrent_sources_public_definition ON torrent_sources (definition_id) WHERE definition_id <> '';
