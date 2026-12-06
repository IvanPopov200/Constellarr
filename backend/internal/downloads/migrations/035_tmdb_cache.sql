CREATE TABLE tmdb_cache (
    key text NOT NULL PRIMARY KEY,
    body text NOT NULL,
    fetched_at timestamp NOT NULL
);

CREATE INDEX tmdb_cache_fetched_at ON tmdb_cache (fetched_at);
