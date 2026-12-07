-- A series request names its seasons; an empty list asks for the whole series, including seasons that air later.
ALTER TABLE discovery_requests ADD COLUMN seasons text NOT NULL DEFAULT '[]' CHECK (json_valid(seasons) AND json_type(seasons) = 'array');
