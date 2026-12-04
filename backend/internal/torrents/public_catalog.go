package torrents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	publicCatalogURL = "https://indexers.prowlarr.com/master/12"
	catalogLifetime  = 24 * time.Hour
	maxSnapshotBytes = 1 << 20
)

var errPublicCatalog = errors.New("Prowlarr’s indexer catalog is unavailable. Try again in a few minutes.")

type publicCatalogEntry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Language    string   `json:"language"`
	Website     string   `json:"website"`
	Categories  []string `json:"categories"`
	Direct      bool     `json:"direct"`
}

type publicCatalog struct {
	Entries []publicCatalogEntry `json:"entries"`
	Stale   bool                 `json:"stale"`
}

type publicCatalogCache struct {
	mu      sync.Mutex
	path    string
	catalog publicCatalog
	retryAt time.Time
}

func (s *Service) handlePublicCatalog(w http.ResponseWriter, r *http.Request) {
	catalog, err := s.catalog.get(r.Context(), s.httpClient)
	respond(w, http.StatusOK, catalog, err)
}

func (c *publicCatalogCache) get(ctx context.Context, client *http.Client) (publicCatalog, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path != "" && c.retryAt.IsZero() && len(c.catalog.Entries) == 0 {
		c.restore()
	}
	if !time.Now().Before(c.retryAt) {
		// A tab closing during the shared refresh must not discard the result for other callers.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestHTTPTimeout)
		defer cancel()
		entries, err := fetchPublicCatalog(ctx, client)
		if err != nil {
			c.catalog.Stale = true
			c.retryAt = time.Now().Add(5 * time.Minute)
		} else {
			c.catalog = publicCatalog{Entries: entries}
			c.retryAt = time.Now().Add(catalogLifetime)
			if c.path != "" {
				if err := c.save(entries); err != nil {
					slog.Warn("Could not save public indexer catalog", "error", err)
				}
			}
		}
	}
	if len(c.catalog.Entries) == 0 {
		return publicCatalog{}, errPublicCatalog
	}
	return c.catalog, nil
}

func (c *publicCatalogCache) restore() {
	info, err := os.Lstat(c.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSnapshotBytes {
		return
	}
	f, err := os.Open(c.path)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSnapshotBytes+1))
	var entries []publicCatalogEntry
	if err != nil || len(data) > maxSnapshotBytes || json.Unmarshal(data, &entries) != nil || len(entries) == 0 {
		return
	}
	seen := make(map[string]bool)
	for i := range entries {
		e := &entries[i]
		if e.ID == "" || e.Name == "" || seen[e.ID] || e.Categories == nil || (e.Website != "" && !validCatalogWebsite(e.Website)) {
			return
		}
		seen[e.ID] = true
		e.Direct = supportsPublicIndexer(e.ID)
	}
	c.catalog.Entries = entries
	c.retryAt = info.ModTime().Add(catalogLifetime)
	if info.ModTime().After(time.Now()) {
		c.retryAt = time.Now()
	}
}

func (c *publicCatalogCache) save(entries []publicCatalogEntry) error {
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if len(data) > maxSnapshotBytes {
		return errors.New("public indexer catalog exceeds snapshot size limit")
	}
	f, err := os.CreateTemp(filepath.Dir(c.path), ".public-indexers-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), c.path)
}

func validCatalogWebsite(link string) bool {
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func fetchPublicCatalog(ctx context.Context, client *http.Client) ([]publicCatalogEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, publicCatalogURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Constellarr")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errPublicCatalog
	}
	const maxCatalogBytes = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxCatalogBytes+1))
	if err != nil || len(body) > maxCatalogBytes {
		return nil, errPublicCatalog
	}
	var definitions []struct {
		ID, Name, Description, Language, Type, Protocol string
		Links                                           []string
		Caps                                            struct {
			Categories       map[string]string
			CategoryMappings []struct{ Cat string }
		}
	}
	if err := json.Unmarshal(body, &definitions); err != nil {
		return nil, err
	}
	var entries []publicCatalogEntry
	seen := make(map[string]bool)
	for _, d := range definitions {
		if d.Type != "public" || d.Protocol != "torrent" || d.ID == "" || d.Name == "" || seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		entry := publicCatalogEntry{
			ID: d.ID, Name: d.Name, Description: d.Description, Language: d.Language,
			Direct: supportsPublicIndexer(d.ID), Categories: []string{},
		}
		for _, link := range d.Links {
			if validCatalogWebsite(link) {
				entry.Website = link
				break
			}
		}
		for _, category := range d.Caps.Categories {
			entry.addCategory(category)
		}
		for _, mapping := range d.Caps.CategoryMappings {
			entry.addCategory(mapping.Cat)
		}
		slices.Sort(entry.Categories)
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return nil, errPublicCatalog
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if a == b {
			return entries[i].ID < entries[j].ID
		}
		return a < b
	})
	return entries, nil
}

func (e *publicCatalogEntry) addCategory(category string) {
	group, _, _ := strings.Cut(category, "/")
	switch group {
	case "Console", "Movies", "Audio", "PC", "TV", "XXX", "Books", "Other":
		if !slices.Contains(e.Categories, group) {
			e.Categories = append(e.Categories, group)
		}
	}
}
