package main

import (
	"fmt"
	"net/http"
	"strings"
)

const (
	radarrKey   = "proof-radarr-key"
	prowlarrKey = "proof-prowlarr-key"
	sabKey      = "proof-sab-key"
	jellyfinKey = "proof-jellyfin-key"
)

func (f *fixture) registerMigrationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /radarr/api/v3/system/status", arrStatus("Radarr", "6.1.1.10360", radarrKey))
	mux.HandleFunc("GET /radarr/api/v3/rootfolder", arrJSON(radarrKey, `[{"id":1,"path":"/media/movies","accessible":true}]`))
	mux.HandleFunc("GET /radarr/api/v3/qualityprofile", arrJSON(radarrKey, `[{"id":7,"name":"HD-1080p","upgradeAllowed":true,"cutoff":7,"items":[
		{"quality":{"id":7,"name":"Bluray-1080p"},"allowed":true},
		{"quality":{"id":8,"name":"WEBDL-1080p"},"allowed":true}]}]`))
	mux.HandleFunc("GET /radarr/api/v3/tag", arrJSON(radarrKey, `[{"id":1,"label":"proof"}]`))
	mux.HandleFunc("GET /radarr/api/v3/config/naming", arrJSON(radarrKey,
		`{"movieFolderFormat":"{Movie Title} ({Release Year})","standardMovieFormat":"{Movie Title} ({Release Year}) {Quality Full}"}`))
	mux.HandleFunc("GET /radarr/api/v3/movie", arrJSON(radarrKey, radarrMoviesJSON()))
	mux.HandleFunc("GET /radarr/api/v3/delayprofile", arrJSON(radarrKey, `[]`))
	mux.HandleFunc("GET /prowlarr/api/v1/system/status", arrStatus("Prowlarr", "2.3.5.5327", prowlarrKey))
	mux.HandleFunc("GET /prowlarr/api/v1/indexer", arrJSON(prowlarrKey, prowlarrIndexersJSON()))
	mux.HandleFunc("GET /prowlarr/api/v1/indexer/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != prowlarrKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.PathValue("id") {
		case "1":
			arrJSON(prowlarrKey, `{"id":1,"name":"Proof Newznab","enable":true,"protocol":"usenet","priority":1,"fields":[
				{"name":"baseUrl","value":"http://`+address+`/newznab"},
				{"name":"apiPath","value":"/api"},
				{"name":"apiKey","value":"********"}]}`)(w, r)
		case "2":
			arrJSON(prowlarrKey, `{"id":2,"name":"Proof Torznab","enable":true,"protocol":"torrent","priority":2,"fields":[
				{"name":"baseUrl","value":"http://`+address+`/torznab"},
				{"name":"apiPath","value":"/api"},
				{"name":"apiKey","value":"`+apiKey+`"}]}`)(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	// Prowlarr serves each indexer's Torznab feed at /<id>/api with the instance key; mirror that shape.
	for _, id := range []string{"1", "2"} {
		mux.HandleFunc("GET /prowlarr/"+id+"/api", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Api-Key") != prowlarrKey && r.URL.Query().Get("apikey") != prowlarrKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			query := r.URL.Query()
			query.Set("apikey", apiKey)
			protocol := "torznab"
			if id == "1" {
				protocol = "newznab"
			}
			r.URL.RawQuery = query.Encode()
			f.feed(protocol)(w, r)
		})
	}
	mux.HandleFunc("GET /sabnzbd/api", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("apikey") != sabKey {
			http.Error(w, "bad key", http.StatusForbidden)
			return
		}
		switch query.Get("mode") {
		case "version":
			writeJSON(w, http.StatusOK, map[string]string{"version": "4.1.0"})
		case "get_config":
			writeJSON(w, http.StatusOK, map[string]any{"config": map[string]any{"servers": []map[string]any{{
				"name": "proof-nntp", "displayname": "Proof NNTP", "host": "127.0.0.1", "port": 41902,
				"username": "proof", "password": "**********", "connections": 2, "ssl": 0, "enable": 1, "priority": 0,
			}}}})
		case "queue":
			writeJSON(w, http.StatusOK, map[string]any{"queue": map[string]any{"slots": []any{}}})
		default:
			http.Error(w, "unsupported mode", http.StatusBadRequest)
		}
	})
	mux.HandleFunc("GET /jellyfin/System/Info", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != jellyfinKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"ServerName": "Proof Jellyfin", "Version": "10.10.7", "ProductName": "Jellyfin Server"})
	})
	mux.HandleFunc("GET /jellyfin/Library/VirtualFolders", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != jellyfinKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, []map[string]any{
			{"Name": "Movies", "CollectionType": "movies", "Locations": []string{"/media/movies"}},
			{"Name": "Shows", "CollectionType": "tvshows", "Locations": []string{"/media/tv"}},
		})
	})
	mux.HandleFunc("POST /jellyfin/Library/Refresh", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func arrStatus(name, version, key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"appName": name, "version": version})
	}
}

func arrJSON(key, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

// radarrMoviesJSON reports both proof movies as existing files under /media/movies.
func radarrMoviesJSON() string {
	var entries []string
	for i, movie := range movies[:2] {
		entries = append(entries, fmt.Sprintf(`{
			"id":%d,"title":%q,"year":%d,"imdbId":%q,"monitored":false,"tags":[],
			"qualityProfileId":7,"rootFolderPath":"/media/movies","path":"/media/movies/%s","hasFile":true,
			"overview":%q,"minimumAvailability":"released",
			"movieFile":{"relativePath":%q,"path":"/media/movies/%s/%s","size":%d,"quality":{"quality":{"name":"Bluray-1080p"}}}}`,
			i+1, movie.Title, movie.Year, movie.IMDbID, movie.Folder, movie.Title,
			movie.FileName, movie.Folder, movie.FileName, movie.Size))
	}
	return "[" + strings.Join(entries, ",") + "]"
}

func prowlarrIndexersJSON() string {
	return `[
		{"id":1,"name":"Proof Newznab","enable":true,"definitionName":"Newznab","protocol":"usenet","priority":1,"fields":[]},
		{"id":2,"name":"Proof Torznab","enable":true,"definitionName":"Torznab","protocol":"torrent","priority":2,"fields":[]}
	]`
}
