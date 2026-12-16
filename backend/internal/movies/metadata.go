package movies

import (
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
)

func (cfg Config) proxy() (string, bool) {
	if metadata.OfficialOMDb(cfg.MetadataURL) {
		return cfg.cloud.MetadataBase("")
	}
	return cfg.cloud.MetadataBase(cfg.MetadataURL)
}

func (cfg Config) omdbSource() (string, bool) {
	base, managed := cfg.proxy()
	if !managed {
		return cfg.MetadataURL, false
	}
	if cfg.MetadataAPIKey != "" || base == "" {
		return "https://www.omdbapi.com/", false
	}
	return base, true
}

func (cfg Config) omdbBase() string {
	base, _ := cfg.omdbSource()
	return base
}

func (cfg Config) HasMetadata() bool {
	return metadata.Configured(cfg.omdbBase(), cfg.MetadataAPIKey)
}

func (cfg Config) MetadataClient() (*metadata.Client, error) {
	base, hosted := cfg.omdbSource()
	client, err := metadata.New(base, cfg.MetadataAPIKey)
	if err == nil && hosted {
		client.SetTransport(cfg.cloud)
	}
	return client, err
}

func (cfg Config) TMDBSource() (string, bool) {
	if base, managed := cfg.proxy(); managed && cfg.TMDBAPIKey == "" {
		if base == "" {
			return "", false
		}
		return base + "tmdb/3", true
	}
	return metadata.TMDBSource(cfg.MetadataURL, cfg.TMDBAPIKey)
}

func (cfg Config) TMDBClient(pool *db.Pool, base string) (*metadata.TMDB, error) {
	client, err := metadata.NewTMDB(pool, base, cfg.TMDBAPIKey)
	if _, managed := cfg.proxy(); err == nil && managed && cfg.TMDBAPIKey == "" {
		client.SetTransport(cfg.cloud)
	}
	return client, err
}
