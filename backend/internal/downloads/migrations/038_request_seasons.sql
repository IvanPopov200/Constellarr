-- Series requests can name seasons; an empty list asks for the whole series.
ALTER TABLE discovery_requests ADD COLUMN seasons text NOT NULL DEFAULT '[]' CHECK (json_valid(seasons));
