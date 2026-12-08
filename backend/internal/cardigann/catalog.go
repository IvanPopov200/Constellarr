package cardigann

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
)

var logger = applog.New("cardigann")

const (
	DefaultBundleURL    = "https://github.com/IvanPopov200/Constellarr/releases/download/indexer-definitions/cardigann-definitions.json.gz"
	DefaultFallbackURL  = "https://codeload.github.com/Prowlarr/Indexers/tar.gz/master"
	catalogLifetime     = 24 * time.Hour
	catalogRetryBackoff = 5 * time.Minute
	maxBundleBytes      = 16 << 20
	maxCustomYAMLBytes  = 256 << 10
)

var ErrCatalogUnavailable = errors.New("indexer definitions are unavailable; try again in a few minutes")

type Bundle struct {
	SchemaVersion int               `json:"schemaVersion"`
	GeneratedAt   time.Time         `json:"generatedAt"`
	Definitions   map[string]string `json:"definitions"`
}

type Catalog struct {
	mu          sync.Mutex
	cachePath   string
	customDir   string
	bundleURL   string
	fallbackURL string
	client      *http.Client
	etag        string
	retryAt     time.Time
	stale       bool
	defs        map[string]*Definition
	raw         map[string]string
}

type CatalogOptions struct {
	DataDir     string
	BundleURL   string
	FallbackURL string
	HTTPClient  *http.Client
}

func NewCatalog(opts CatalogOptions) *Catalog {
	bundleURL := strings.TrimSpace(opts.BundleURL)
	if bundleURL == "" {
		bundleURL = strings.TrimSpace(os.Getenv("CONSTELLARR_DEFINITIONS_URL"))
	}
	if bundleURL == "" {
		bundleURL = DefaultBundleURL
	}
	fallbackURL := strings.TrimSpace(opts.FallbackURL)
	if fallbackURL == "" && bundleURL == DefaultBundleURL {
		fallbackURL = DefaultFallbackURL
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	c := &Catalog{
		bundleURL:   bundleURL,
		fallbackURL: fallbackURL,
		client:      client,
		defs:        make(map[string]*Definition),
		raw:         make(map[string]string),
	}
	if opts.DataDir != "" {
		defDir := filepath.Join(opts.DataDir, "definitions")
		c.cachePath = filepath.Join(defDir, "catalog.json.gz")
		c.customDir = filepath.Join(defDir, "custom")
	}
	return c
}

func (c *Catalog) SetDefinitionsForTest(raw map[string]string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	parsed, err := parseRawMap(raw)
	if err != nil {
		return err
	}
	c.raw = raw
	c.defs = parsed
	c.stale = false
	c.retryAt = time.Now().Add(catalogLifetime)
	return nil
}

func (c *Catalog) All(ctx context.Context) (map[string]*Definition, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cachePath != "" && c.retryAt.IsZero() && len(c.defs) == 0 {
		c.restore()
	}
	if !time.Now().Before(c.retryAt) {
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		raw, etag, notModified, err := c.fetch(refreshCtx)
		if err != nil {
			c.stale = true
			c.retryAt = time.Now().Add(catalogRetryBackoff)
		} else if notModified {
			c.stale = false
			c.retryAt = time.Now().Add(catalogLifetime)
		} else {
			parsed, parseErr := parseRawMap(raw)
			if parseErr != nil || len(parsed) == 0 {
				c.stale = true
				c.retryAt = time.Now().Add(catalogRetryBackoff)
			} else {
				c.raw = raw
				c.defs = parsed
				c.etag = etag
				c.stale = false
				c.retryAt = time.Now().Add(catalogLifetime)
				if c.cachePath != "" {
					if saveErr := c.save(raw); saveErr != nil {
						logger.Warn("Could not cache indexer definitions", "error", saveErr)
					}
				}
			}
		}
	}
	merged := make(map[string]*Definition, len(c.defs))
	for id, def := range c.defs {
		merged[id] = def
	}
	c.overlayCustom(merged)
	if len(merged) == 0 {
		return nil, false, ErrCatalogUnavailable
	}
	return merged, c.stale, nil
}

func (c *Catalog) Get(ctx context.Context, id string) (*Definition, error) {
	all, _, err := c.All(ctx)
	if err != nil {
		return nil, err
	}
	def, ok := all[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	return def, nil
}

func (c *Catalog) fetch(ctx context.Context) (map[string]string, string, bool, error) {
	raw, etag, notMod, status, err := c.fetchURL(ctx, c.bundleURL, c.etag)
	if err == nil {
		return raw, etag, notMod, nil
	}
	if c.fallbackURL != "" && (status == http.StatusNotFound || status == 0) {
		raw, etag, notMod, _, fbErr := c.fetchURL(ctx, c.fallbackURL, "")
		if fbErr == nil {
			return raw, etag, notMod, nil
		}
		return nil, "", false, fbErr
	}
	return nil, "", false, err
}

func (c *Catalog) fetchURL(ctx context.Context, targetURL, etag string) (map[string]string, string, bool, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", false, 0, err
	}
	req.Header.Set("User-Agent", "Constellarr")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, "", false, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified {
		return nil, etag, true, res.StatusCode, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, "", false, res.StatusCode, ErrCatalogUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBundleBytes+1))
	if err != nil || len(body) > maxBundleBytes {
		return nil, "", false, res.StatusCode, ErrCatalogUnavailable
	}
	raw, err := DecodeBundleOrTarball(body)
	if err != nil {
		return nil, "", false, res.StatusCode, err
	}
	return raw, res.Header.Get("ETag"), false, res.StatusCode, nil
}

// DecodeBundleOrTarball reads a JSON bundle (plain or gzipped) or an upstream Cardigann tar.gz archive.
func DecodeBundleOrTarball(data []byte) (map[string]string, error) {
	plain := data
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		unpacked, err := io.ReadAll(io.LimitReader(gz, maxBundleBytes*4+1))
		if err != nil || len(unpacked) > maxBundleBytes*4 {
			return nil, errors.New("cardigann: uncompressed definitions exceed size limit")
		}
		plain = unpacked
	}
	trimmed := bytes.TrimSpace(plain)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var bundle Bundle
		if err := json.Unmarshal(trimmed, &bundle); err != nil {
			return nil, err
		}
		if len(bundle.Definitions) == 0 {
			return nil, errors.New("cardigann: definitions bundle is empty")
		}
		return bundle.Definitions, nil
	}
	return ExtractDefinitionsFromTar(bytes.NewReader(plain))
}

func ExtractDefinitionsFromTar(r io.Reader) (map[string]string, error) {
	tr := tar.NewReader(r)
	type versioned struct {
		ver int
		raw string
	}
	byFile := map[string]versioned{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg || !strings.HasSuffix(hdr.Name, ".yml") {
			continue
		}
		parts := strings.Split(hdr.Name, "/")
		// Match <repo>/definitions/v<N>/<id>.yml or definitions/v<N>/<id>.yml.
		verIdx := -1
		for i := 0; i+2 < len(parts); i++ {
			if parts[i] == "definitions" && strings.HasPrefix(parts[i+1], "v") {
				verIdx = i + 1
				break
			}
		}
		if verIdx < 0 || verIdx+2 != len(parts) {
			continue
		}
		ver, err := strconv.Atoi(strings.TrimPrefix(parts[verIdx], "v"))
		if err != nil {
			continue
		}
		name := parts[verIdx+1]
		if existing, ok := byFile[name]; ok && existing.ver >= ver {
			continue
		}
		content, err := io.ReadAll(io.LimitReader(tr, maxCustomYAMLBytes+1))
		if err != nil || len(content) > maxCustomYAMLBytes {
			continue
		}
		byFile[name] = versioned{ver: ver, raw: string(content)}
	}
	out := make(map[string]string, len(byFile))
	for _, entry := range byFile {
		def, err := ParseDefinition([]byte(entry.raw))
		if err != nil || !def.Supported() {
			continue
		}
		out[def.ID] = entry.raw
	}
	if len(out) == 0 {
		return nil, errors.New("cardigann: no valid definitions found in archive")
	}
	return out, nil
}

func EncodeBundleGzip(defs map[string]string) ([]byte, error) {
	bundle := Bundle{
		SchemaVersion: 12,
		GeneratedAt:   time.Now().UTC(),
		Definitions:   defs,
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := gz.Write(raw); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func parseRawMap(raw map[string]string) (map[string]*Definition, error) {
	parsed := make(map[string]*Definition, len(raw))
	for _, yamlText := range raw {
		def, err := ParseDefinition([]byte(yamlText))
		if err != nil || !def.Supported() {
			continue
		}
		parsed[def.ID] = def
	}
	return parsed, nil
}

func (c *Catalog) restore() {
	info, err := os.Lstat(c.cachePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBundleBytes {
		return
	}
	data, err := os.ReadFile(c.cachePath)
	if err != nil {
		return
	}
	raw, err := DecodeBundleOrTarball(data)
	if err != nil {
		return
	}
	parsed, err := parseRawMap(raw)
	if err != nil || len(parsed) == 0 {
		return
	}
	c.raw = raw
	c.defs = parsed
	c.retryAt = info.ModTime().Add(catalogLifetime)
	if info.ModTime().After(time.Now()) {
		c.retryAt = time.Now()
	}
}

func (c *Catalog) save(raw map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(c.cachePath), 0o700); err != nil {
		return err
	}
	encoded, err := EncodeBundleGzip(raw)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(c.cachePath), ".catalog-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, wErr := f.Write(encoded)
	cErr := f.Close()
	if wErr != nil {
		return wErr
	}
	if cErr != nil {
		return cErr
	}
	return os.Rename(f.Name(), c.cachePath)
}

func (c *Catalog) overlayCustom(target map[string]*Definition) {
	if c.customDir == "" {
		return
	}
	entries, err := os.ReadDir(c.customDir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && (strings.HasSuffix(entry.Name(), ".yml") || strings.HasSuffix(entry.Name(), ".yaml")) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(c.customDir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxCustomYAMLBytes {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		def, err := ParseDefinition(data)
		if err != nil || !def.Supported() {
			logger.Warn("Skipping invalid custom indexer definition", "file", name, "error", err)
			continue
		}
		target[def.ID] = def
	}
}
