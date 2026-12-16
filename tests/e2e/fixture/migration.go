package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const (
	radarrKey               = "proof-radarr-key"
	prowlarrKey             = "proof-prowlarr-key"
	sabKey                  = "proof-sab-key"
	jellyfinKey             = "proof-jellyfin-key"
	jellyfinServerID        = "00000000000000000000000000000001"
	defaultJellyfinProvider = "Jellyfin.Server.Implementations.Users.DefaultAuthenticationProvider"
)

type jellyfinPolicy struct {
	IsAdministrator          bool   `json:"IsAdministrator"`
	IsDisabled               bool   `json:"IsDisabled"`
	AuthenticationProviderId string `json:"AuthenticationProviderId"`
}

type jellyfinUser struct {
	ID       string         `json:"Id"`
	Name     string         `json:"Name"`
	Policy   jellyfinPolicy `json:"Policy"`
	password string
}

type jellyfinStore struct {
	mu    sync.Mutex
	users []jellyfinUser
	next  int
}

func newJellyfinStore() *jellyfinStore {
	s := &jellyfinStore{
		users: []jellyfinUser{{
			ID:       "a1000000000000000000000000000001",
			Name:     "Alice",
			password: "jf-alice",
			Policy:   jellyfinPolicy{AuthenticationProviderId: defaultJellyfinProvider},
		}},
		next: 2,
	}
	s.persistLocked()
	return s
}

func (s *jellyfinStore) persistLocked() {
	raw, err := json.Marshal(s.users)
	if err != nil {
		return
	}
	tmp := filepath.Join(root, "jellyfin-users.json.tmp")
	if os.WriteFile(tmp, raw, 0644) == nil {
		_ = os.Rename(tmp, filepath.Join(root, "jellyfin-users.json"))
	}
}

func (s *jellyfinStore) indexLocked(id string) int {
	return slices.IndexFunc(s.users, func(u jellyfinUser) bool { return u.ID == id })
}

func (s *jellyfinStore) nameTakenLocked(name, excludeID string) bool {
	return slices.ContainsFunc(s.users, func(u jellyfinUser) bool {
		return u.ID != excludeID && strings.EqualFold(u.Name, name)
	})
}

func jellyfinAuthorized(r *http.Request) bool {
	return r.Header.Get("X-Emby-Token") == jellyfinKey || strings.Contains(r.Header.Get("Authorization"), `Token="`+jellyfinKey+`"`)
}

func jellyfinAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !jellyfinAuthorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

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
	jf := newJellyfinStore()
	mux.HandleFunc("GET /jellyfin/System/Info", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"Id": jellyfinServerID, "ServerName": "Proof Jellyfin", "Version": "10.10.7", "ProductName": "Jellyfin Server",
		})
	}))
	mux.HandleFunc("GET /jellyfin/Library/VirtualFolders", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{
			{"Name": "Movies", "CollectionType": "movies", "Locations": []string{"/media/movies"}},
			{"Name": "Shows", "CollectionType": "tvshows", "Locations": []string{"/media/tv"}},
		})
	}))
	mux.HandleFunc("POST /jellyfin/Library/Refresh", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /jellyfin/Users", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		jf.mu.Lock()
		users := slices.Clone(jf.users)
		jf.mu.Unlock()
		writeJSON(w, http.StatusOK, users)
	}))
	mux.HandleFunc("GET /jellyfin/Users/{id}", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		jf.mu.Lock()
		defer jf.mu.Unlock()
		i := jf.indexLocked(r.PathValue("id"))
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, jf.users[i])
	}))
	mux.HandleFunc("POST /jellyfin/Users/New", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name, Password string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		body.Name = strings.TrimSpace(body.Name)
		jf.mu.Lock()
		defer jf.mu.Unlock()
		if body.Name == "" || jf.nameTakenLocked(body.Name, "") {
			http.Error(w, "invalid or duplicate name", http.StatusBadRequest)
			return
		}
		user := jellyfinUser{
			ID:       fmt.Sprintf("a1%030d", jf.next),
			Name:     body.Name,
			password: body.Password,
			Policy:   jellyfinPolicy{AuthenticationProviderId: defaultJellyfinProvider},
		}
		jf.next++
		jf.users = append(jf.users, user)
		jf.persistLocked()
		writeJSON(w, http.StatusOK, user)
	}))
	mux.HandleFunc("POST /jellyfin/Users/AuthenticateByName", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Username, Pw string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		jf.mu.Lock()
		defer jf.mu.Unlock()
		i := slices.IndexFunc(jf.users, func(u jellyfinUser) bool { return strings.EqualFold(u.Name, body.Username) })
		if i < 0 || jf.users[i].password != body.Pw {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if jf.users[i].Policy.IsDisabled {
			http.Error(w, "disabled", http.StatusForbidden)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"User": jf.users[i], "AccessToken": "jf-token-" + jf.users[i].ID, "ServerId": jellyfinServerID,
		})
	})
	mux.HandleFunc("POST /jellyfin/Sessions/Logout", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /jellyfin/Users/{id}", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		jf.mu.Lock()
		defer jf.mu.Unlock()
		i := jf.indexLocked(r.PathValue("id"))
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		jf.users = slices.Delete(jf.users, i, i+1)
		jf.persistLocked()
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /jellyfin/Users/{id}/Policy", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		var policy jellyfinPolicy
		if err := json.NewDecoder(r.Body).Decode(&policy); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		jf.mu.Lock()
		defer jf.mu.Unlock()
		i := jf.indexLocked(r.PathValue("id"))
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		jf.users[i].Policy = policy
		jf.persistLocked()
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /jellyfin/Users/Password", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			NewPw         string
			ResetPassword bool
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		jf.mu.Lock()
		defer jf.mu.Unlock()
		i := jf.indexLocked(r.URL.Query().Get("userId"))
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		if body.ResetPassword {
			jf.users[i].password = ""
		} else {
			jf.users[i].password = body.NewPw
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /jellyfin/Users", jellyfinAdmin(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		body.Name = strings.TrimSpace(body.Name)
		jf.mu.Lock()
		defer jf.mu.Unlock()
		id := r.URL.Query().Get("userId")
		i := jf.indexLocked(id)
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		if body.Name == "" || jf.nameTakenLocked(body.Name, id) {
			http.Error(w, "invalid or duplicate name", http.StatusBadRequest)
			return
		}
		jf.users[i].Name = body.Name
		jf.persistLocked()
		w.WriteHeader(http.StatusNoContent)
	}))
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
