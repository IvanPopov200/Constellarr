package api

import (
	"encoding/json"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
	"github.com/IvanPopov200/Constellarr/backend/internal/web"
)

type Services struct {
	Downloads *downloads.Manager
	Movies    *movies.Service
	TV        *tv.Service
	Modules   []Module
	Guard     func(http.Handler) http.Handler
	// Authenticate re-checks a request's credential so an open event stream ends once it is revoked.
	Authenticate func(*http.Request) (auth.Principal, error)
}

type Module interface {
	Register(*http.ServeMux)
}

func New(pool *db.Pool, services ...Services) http.Handler {
	mux := http.NewServeMux()
	if pool != nil {
		registerOnboarding(mux, pool)
	}
	if len(services) != 0 && services[0].Downloads != nil {
		registerDownloads(mux, services[0].Downloads)
	}
	if len(services) != 0 && services[0].Movies != nil {
		if service := services[0].Movies.Store.Cloud; service != nil {
			registerCloud(mux, service)
		}
		registerMovies(mux, services[0].Movies)
		registerMoviePosters(mux, services[0].Movies)
		registerTMDBImages(mux, services[0].Movies)
	}
	if len(services) != 0 && services[0].TV != nil {
		registerTV(mux, services[0].TV)
	}
	if pool != nil && len(services) != 0 && services[0].Movies != nil {
		registerHome(mux, pool, services[0].Movies, services[0].TV)
	}
	mux.HandleFunc("/api/v1/health", healthHandler(pool))
	mux.HandleFunc("/api/", notFound)
	mux.HandleFunc("/api", notFound)
	mux.HandleFunc("/healthz", liveness)
	mux.Handle("/", newSPA(web.Dist()))
	handler := publishChanges(mux)
	if len(services) != 0 {
		for _, module := range services[0].Modules {
			module.Register(mux)
		}
		if services[0].Authenticate != nil {
			registerEvents(mux, services[0].Authenticate)
		}
		if services[0].Guard != nil {
			handler = services[0].Guard(handler)
		}
	}
	hosts := allowedHosts()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hosts.permits(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "request host is not allowed", "code": "host_not_allowed"})
			return
		}
		// Cross-site browser requests must not reach the API, including read-only poster and metadata reads.
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-site requests are not allowed", "code": "cross_site_request"})
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
			if origin := r.Header.Get("Origin"); origin != "" {
				parsed, err := url.Parse(origin)
				if err != nil || !allowedOrigin(parsed, r.Host) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "request origin is not allowed", "code": "origin_not_allowed"})
					return
				}
			}
			contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			logout := r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/logout" && r.ContentLength == 0
			bodyRequired := r.Method != http.MethodDelete && !logout
			if bodyRequired && (err != nil || contentType != "application/json") {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "use application/json"})
				return
			}
		}
		handler.ServeHTTP(w, r)
	})
}

func liveness(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// TLS may terminate at a reverse proxy, so origin checks do not depend on the request scheme.
func allowedOrigin(origin *url.URL, host string) bool {
	scheme := strings.ToLower(origin.Scheme)
	return (scheme == "http" || scheme == "https") && strings.EqualFold(origin.Host, host)
}

type hostPolicy map[string]struct{}

func allowedHosts() hostPolicy {
	hosts := hostPolicy{"localhost": {}}
	if host, err := os.Hostname(); err == nil && host != "" {
		hosts[normalizeHost(host)] = struct{}{}
	}
	for _, entry := range strings.Split(os.Getenv("ALLOWED_HOSTS"), ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			hosts[normalizeHost(entry)] = struct{}{}
		}
	}
	return hosts
}

func (hosts hostPolicy) permits(host string) bool {
	name := normalizeHost(host)
	if _, err := netip.ParseAddr(name); err == nil {
		return true
	}
	_, ok := hosts[name]
	return ok
}

func normalizeHost(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(posterURLs(body))
}
