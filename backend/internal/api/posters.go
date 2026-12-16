package api

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/thumbnail"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
	"golang.org/x/sync/singleflight"
)

var (
	posterTransport = &http.Transport{MaxIdleConns: 32, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second}
	posterFetches   singleflight.Group
)

func registerMoviePosters(mux *http.ServeMux, service *movies.Service) {
	mux.HandleFunc("GET /api/v1/movie-poster", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("imdbId")
		if !metadata.ValidIMDbID(id) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid IMDb ID"})
			return
		}
		cache := filepath.Join(service.Downloads.Config().Directory, "posters")
		if err := os.MkdirAll(cache, 0o700); err != nil {
			posterError(w)
			return
		}
		root, err := os.OpenRoot(cache)
		if err != nil {
			posterError(w)
			return
		}
		defer root.Close()
		name := id + ".image"
		if file, err := root.Open(name); err == nil {
			info, statErr := file.Stat()
			if statErr == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) < 24*time.Hour {
				defer file.Close()
				servePoster(w, r, root, file, id)
				return
			}
			file.Close()
		}
		cfg, err := service.Store.Config(r.Context())
		if err != nil || !cfg.HasMetadata() {
			servePosterFile(w, r, root, id)
			return
		}
		baseURL := os.Getenv("OMDB_POSTER_URL")
		if baseURL == "" && officialMetadataOrigin(cfg.MetadataURL) {
			baseURL = "https://img.omdbapi.com/"
		}
		target, ok := posterSource(baseURL)
		if ok && cfg.MetadataAPIKey != "" {
			target.RawQuery = url.Values{"i": {id}, "h": {"900"}, "apikey": {cfg.MetadataAPIKey}}.Encode()
			if cachePoster(r, root, name, target) {
				servePosterFile(w, r, root, id)
				return
			}
		}
		// The poster API needs a paid OMDb key; free keys still get the public poster URL from the title lookup.
		if poster, err := lookupPoster(r, cfg, id); err == nil {
			if poster == "" {
				if _, err := root.Stat(name); errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "No poster for this title"})
					return
				}
			} else if fallback, ok := posterSource(poster); ok && fallback.RawQuery == "" {
				cachePoster(r, root, name, fallback)
			}
		}
		servePosterFile(w, r, root, id)
	})
}

// registerTMDBImages serves TMDB artwork from the local poster cache, downloading it from TMDB's CDN on first use.
func registerTMDBImages(mux *http.ServeMux, service *movies.Service) {
	mux.HandleFunc("GET /api/v1/tmdb-image/{size}/{file}", func(w http.ResponseWriter, r *http.Request) {
		source, name, ok := metadata.TMDBImageSource(r.PathValue("size"), r.PathValue("file"))
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid TMDB image"})
			return
		}
		cache := filepath.Join(service.Downloads.Config().Directory, "posters")
		if err := os.MkdirAll(cache, 0o700); err != nil {
			posterError(w)
			return
		}
		root, err := os.OpenRoot(cache)
		if err != nil {
			posterError(w)
			return
		}
		defer root.Close()
		if _, err := root.Stat(name); err != nil {
			fetched, _, _ := posterFetches.Do(name, func() (any, error) {
				if _, err := root.Stat(name); err == nil {
					return true, nil
				}
				return cachePosterCtx(context.WithoutCancel(r.Context()), root, name, source), nil
			})
			if ok, _ := fetched.(bool); !ok {
				posterError(w)
				return
			}
		}
		file, err := root.Open(name)
		if err != nil {
			posterError(w)
			return
		}
		defer file.Close()
		servePoster(w, r, root, file, name)
	})
}

func officialMetadataOrigin(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && (u.Host == "www.omdbapi.com" || u.Host == "omdbapi.com")
}

func posterSource(raw string) (url.URL, bool) {
	source, err := url.Parse(raw)
	if err != nil || source.Host == "" || (source.Scheme != "http" && source.Scheme != "https") || source.User != nil || source.Fragment != "" {
		return url.URL{}, false
	}
	return *source, true
}

func lookupPoster(r *http.Request, cfg movies.Config, id string) (string, error) {
	client, err := cfg.MetadataClient()
	if err != nil {
		return "", err
	}
	title, err := client.Lookup(r.Context(), id)
	if err != nil {
		title, err = client.LookupSeries(r.Context(), id)
	}
	return title.Poster, err
}

// cachePoster downloads one image into the cache, following redirects only within the source origin.
func cachePoster(r *http.Request, root *os.Root, name string, source url.URL) bool {
	return cachePosterCtx(r.Context(), root, name, source)
}

func cachePosterCtx(ctx context.Context, root *os.Root, name string, source url.URL) bool {
	client := &http.Client{Transport: posterTransport, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Host != source.Host || req.URL.Scheme != source.Scheme {
			return errors.New("poster redirect rejected")
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.String(), nil)
	if err != nil {
		return false
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false
	}
	temporary := name + "." + rand.Text() + ".tmp"
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	defer root.Remove(temporary)
	count, copyErr := io.Copy(file, io.LimitReader(response.Body, (10<<20)+1))
	syncErr := file.Sync()
	closeErr := file.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || count == 0 || count > 10<<20 {
		return false
	}
	check, err := root.Open(temporary)
	if err != nil {
		return false
	}
	valid := posterType(check) != ""
	check.Close()
	return valid && root.Rename(temporary, name) == nil
}

func servePosterFile(w http.ResponseWriter, r *http.Request, root *os.Root, id string) {
	file, err := root.Open(id + ".image")
	if err != nil {
		posterError(w)
		return
	}
	defer file.Close()
	servePoster(w, r, root, file, id)
}

func posterType(file *os.File) string {
	bytes := make([]byte, 512)
	count, _ := file.ReadAt(bytes, 0)
	kind := http.DetectContentType(bytes[:count])
	if kind == "image/jpeg" || kind == "image/png" || kind == "image/webp" {
		return kind
	}
	return ""
}

func servePoster(w http.ResponseWriter, r *http.Request, root *os.Root, file *os.File, id string) {
	if posterType(file) == "" || !thumbnail.Serve(w, r, file, root, id) {
		posterError(w)
	}
}

func posterError(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Movie poster is currently unavailable"})
}

func posterURLs(body any) any {
	convert := func(title metadata.Title) metadata.Title {
		if title.Poster != "" && metadata.ValidIMDbID(title.IMDbID) {
			title.Poster = "/api/v1/movie-poster?imdbId=" + url.QueryEscape(title.IMDbID)
		}
		return title
	}
	switch value := body.(type) {
	case tv.Series:
		value.Metadata = convert(value.Metadata)
		return value
	case []tv.Series:
		result := make([]tv.Series, len(value))
		for i, series := range value {
			series.Metadata = convert(series.Metadata)
			result[i] = series
		}
		return result
	case []tv.CalendarEntry:
		result := append([]tv.CalendarEntry{}, value...)
		for i := range result {
			if result[i].Poster != "" {
				result[i].Poster = convert(metadata.Title{IMDbID: result[i].SeriesIMDbID, Poster: result[i].Poster}).Poster
			}
		}
		return result
	case metadata.Title:
		return convert(value)
	case []metadata.Title:
		result := make([]metadata.Title, len(value))
		for i, title := range value {
			result[i] = convert(title)
		}
		return result
	case movies.Movie:
		value.Metadata = convert(value.Metadata)
		return value
	case []movies.Movie:
		result := make([]movies.Movie, len(value))
		for i, movie := range value {
			movie.Metadata = convert(movie.Metadata)
			result[i] = movie
		}
		return result
	}
	return body
}
