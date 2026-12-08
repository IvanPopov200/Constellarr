package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/cardigann"
)

func main() {
	src := flag.String("source", cardigann.DefaultFallbackURL, "upstream Cardigann tar.gz URL or local file path")
	out := flag.String("out", "cardigann-definitions.json.gz", "output gzipped JSON bundle path")
	sums := flag.String("sums", "", "optional SHA256SUMS output path")
	flag.Parse()

	if err := run(*src, *out, *sums); err != nil {
		fmt.Fprintf(os.Stderr, "cardigann-bundle: %v\n", err)
		os.Exit(1)
	}
}

func run(src, outPath, sumsPath string) error {
	var raw []byte
	var err error
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		client := &http.Client{Timeout: 60 * time.Second}
		req, err := http.NewRequest(http.MethodGet, src, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Constellarr-Bundle")
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("upstream returned HTTP %d", res.StatusCode)
		}
		raw, err = io.ReadAll(io.LimitReader(res.Body, 32<<20))
		if err != nil {
			return err
		}
	} else {
		raw, err = os.ReadFile(src)
		if err != nil {
			return err
		}
	}

	defs, err := cardigann.DecodeBundleOrTarball(raw)
	if err != nil {
		return err
	}
	pub, priv := 0, 0
	for id, text := range defs {
		def, err := cardigann.ParseDefinition([]byte(text))
		if err != nil {
			return fmt.Errorf("validation failed for %s: %w", id, err)
		}
		// Verify every template in search paths and fields compiles cleanly.
		cfg, err := def.Configure(nil)
		if err != nil {
			return fmt.Errorf("default config failed for %s: %w", id, err)
		}
		td := cardigann.NewTemplateData(cfg, "test", def.AllCategoryIDs())
		for _, sp := range def.Search.Paths {
			if _, err := cardigann.RenderTemplate(sp.Path, td); err != nil {
				return fmt.Errorf("search path template failed for %s: %w", id, err)
			}
		}
		if def.IsPrivate() {
			priv++
		} else {
			pub++
		}
	}

	encoded, err := cardigann.EncodeBundleGzip(defs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil && filepath.Dir(outPath) != "." {
		return err
	}
	if err := os.WriteFile(outPath, encoded, 0o644); err != nil {
		return err
	}
	sum := sha256.Sum256(encoded)
	sumHex := hex.EncodeToString(sum[:])
	if sumsPath != "" {
		line := fmt.Sprintf("%s  %s\n", sumHex, filepath.Base(outPath))
		if err := os.WriteFile(sumsPath, []byte(line), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("bundled %d definitions (%d public, %d private/semi-private), %d bytes, sha256=%s\n",
		len(defs), pub, priv, len(encoded), sumHex)
	return nil
}
