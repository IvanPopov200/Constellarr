package downloads

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

// Indexer is one Newznab indexer; list order is search priority and APIKey is write-only in the API.
type Indexer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	APIKey     string `json:"apiKey"`
	Enabled    bool   `json:"enabled"`
	Categories []int  `json:"categories"`
}

type Config struct {
	Directory string
	Indexers  []Indexer
	Usenet    usenet.Config
	// IndexerURL and APIKey seed a default indexer when Indexers is empty; snapshots fill them from the primary indexer.
	IndexerURL string
	APIKey     string
	// Revision names the saved source lists so a save made from an older copy can be refused; empty until first saved.
	Revision string
}

// defaultID marks sources seeded from the environment or migrated from single-source settings.
const defaultID = "default"

// FromEnv reads the bootstrap sources that apply until settings are first saved.
func FromEnv() (Config, error) {
	port, err := envInt("USENET_PORT", 563, 1, 65535)
	if err != nil {
		return Config{}, err
	}
	connections, err := envInt("USENET_CONNECTIONS", 8, 1, usenet.MaxConnections)
	if err != nil {
		return Config{}, err
	}
	directory, err := filepath.Abs(env("DOWNLOAD_DIR", "data"))
	if err != nil {
		return Config{}, errors.New("DOWNLOAD_DIR is invalid")
	}
	cfg := Config{IndexerURL: env("NZBGEEK_URL", "https://api.nzbgeek.info/api"), APIKey: os.Getenv("NZBGEEK_API_KEY"), Directory: directory}
	username, password := os.Getenv("USENET_USERNAME"), os.Getenv("USENET_PASSWORD")
	if username == "" || password == "" {
		return cfg, nil
	}
	host := env("USENET_HOST", "eunews.frugalusenet.com")
	server := usenet.Server{
		ID: defaultID, Name: host, Host: host, Port: port, TLS: true,
		Username: username, Password: password, Connections: connections, Enabled: true,
	}
	cfg.Usenet.Servers = []usenet.Server{server}
	// Fallback hosts share the primary account, so they become backup servers with its credentials.
	for i, host := range strings.Split(os.Getenv("USENET_FALLBACK_HOSTS"), ",") {
		if host = strings.TrimSpace(host); host != "" {
			server.ID, server.Name, server.Host, server.Backup = "fallback"+strconv.Itoa(i+1), host, host, true
			cfg.Usenet.Servers = append(cfg.Usenet.Servers, server)
		}
	}
	return cfg, nil
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func envInt(name string, fallback, min, max int) (int, error) {
	value, err := strconv.Atoi(env(name, strconv.Itoa(fallback)))
	if err != nil || value < min || value > max {
		return 0, errors.New(name + " is outside its allowed range")
	}
	return value, nil
}
