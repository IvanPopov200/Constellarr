-- TMDB cinema, digital, and physical release dates (YYYY-MM-DD) for calendar entries.
ALTER TABLE movies ADD COLUMN cinema_release text NOT NULL DEFAULT '';
ALTER TABLE movies ADD COLUMN digital_release text NOT NULL DEFAULT '';
ALTER TABLE movies ADD COLUMN physical_release text NOT NULL DEFAULT '';
