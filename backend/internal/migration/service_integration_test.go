package migration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/jellyfin"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
	"github.com/IvanPopov200/Constellarr/backend/internal/subtitles"
	"github.com/IvanPopov200/Constellarr/backend/internal/torrents"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

// migrationSchema creates an isolated schema so migration tests never touch real tables.
func migrationSchema(t *testing.T) *db.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "constellarr.db"))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

const (
	radarrKey       = "radarr-fixture-key"
	sonarrKey       = "sonarr-fixture-key"
	lidarrKey       = "lidarr-fixture-key"
	prowlarrKey     = "prowlarr-fixture-key"
	bazarrKey       = "bazarr-fixture-key"
	sabKey          = "sab-fixture-key"
	nzbgetKey       = "nzbget-fixture-password"
	jellyfinKey     = "jellyfin-fixture-key"
	sabUser         = "news-fixture-user"
	sabPassword     = "news-fixture-password"
	subtitleUser    = "opensubtitles-fixture-user"
	subtitlePass    = "opensubtitles-fixture-password"
	transmissionKey = "transmission-fixture-password"
	artistMBID      = "4f1b3f7a-1111-4a2b-8c3d-0123456789ab"
	albumMBID       = "9c8d7e6f-2222-4b3c-9d4e-abcdefabcdef"
	oldAlbumMBID    = "9c8d7e6f-3333-4b3c-9d4e-abcdefabcdef"
	defaultEdition  = "9c8d7e6f-4444-4b3c-9d4e-abcdefabcdef"
	ownedEdition    = "9c8d7e6f-5555-4b3c-9d4e-abcdefabcdef"
	completeHash    = "0123456789abcdef0123456789abcdef01234567"
	partialHash     = "89abcdef0123456789abcdef0123456789abcdef"
)

type migrationEnv struct {
	pool        *db.Pool
	service     *Service
	movies      *movies.Service
	tv          *tv.Service
	music       *music.Service
	subtitles   *subtitles.Service
	torrents    *torrents.Service
	manager     *downloads.Manager
	handler     http.Handler
	connections []Connection
	directory   string
	moviesRoot  string
	tvRoot      string
	musicRoot   string
	torrentRoot string
	upstream    *atomic.Int64
}

func newTestService(t *testing.T, env *migrationEnv, options Options) (*Service, http.Handler) {
	t.Helper()
	options.Movies, options.TV, options.Downloads = env.movies, env.tv, env.manager
	options.Music, options.Subtitles, options.Torrents = env.music, env.subtitles, env.torrents
	if options.RetryDelay == 0 {
		options.RetryDelay = time.Millisecond
	}
	if options.CallTimeout == 0 {
		options.CallTimeout = 3 * time.Second
	}
	if options.ApplyBudget == 0 {
		options.ApplyBudget = 30 * time.Second
	}
	service, err := New(context.Background(), env.pool, options)
	if err != nil {
		t.Fatalf("migration.New: %v", err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	return service, mux
}

func newMigrationEnv(t *testing.T, rejectRadarrKey bool) *migrationEnv {
	t.Helper()
	for _, name := range []string{"OMDB_URL", "OMDB_API_KEY", "JELLYFIN_URL", "JELLYFIN_API_KEY", "IMPORT_WEBHOOK_URL"} {
		t.Setenv(name, "")
	}
	// TVmaze stays off so these fixtures exercise OMDb seasons without network access.
	t.Setenv("TVMAZE_URL", "off")
	ctx := context.Background()
	pool := migrationSchema(t)
	directory := t.TempDir()
	manager, err := downloads.New(ctx, pool, downloads.Config{
		Directory: directory, IndexerURL: "http://127.0.0.1:9/api", APIKey: "initial-key",
		Usenet: usenet.Config{Servers: []usenet.Server{{ID: "initial", Host: "initial.example.com", Port: 563, Username: "initial-user", Password: "initial-pass", Connections: 4, Enabled: true}}},
	})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	movieService, err := movies.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("movies.New: %v", err)
	}
	tvService, err := tv.New(ctx, pool, manager, movieService.Store)
	if err != nil {
		t.Fatalf("tv.New: %v", err)
	}
	musicService, err := music.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("music.New: %v", err)
	}
	subtitleService, err := subtitles.New(ctx, pool, subtitles.Options{Movies: movieService, TV: tvService})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	torrentService, err := torrents.New(ctx, pool, torrents.Options{Directory: directory, Testing: true})
	if err != nil {
		t.Fatalf("torrents.New: %v", err)
	}
	movieCfg, err := movieService.Store.Config(ctx)
	if err != nil {
		t.Fatalf("movie config: %v", err)
	}
	movieCfg.ImportMode = "copy"
	if _, err := movieService.SetConfig(ctx, movieCfg); err != nil {
		t.Fatalf("save movie config: %v", err)
	}
	tvCfg, err := tvService.Config(ctx)
	if err != nil {
		t.Fatalf("tv config: %v", err)
	}
	tvCfg.ImportMode = "copy"
	if _, err := tvService.SetConfig(ctx, tvCfg); err != nil {
		t.Fatalf("save tv config: %v", err)
	}
	brainz := brainzFixture(t)
	musicCfg, err := musicService.ConfigView(ctx)
	if err != nil {
		t.Fatalf("music config: %v", err)
	}
	musicCfg.ImportMode = "copy"
	musicCfg.MusicBrainzURL = brainz + "/ws/2/"
	musicCfg.MusicBrainzRateMs = 0
	if _, err := musicService.SetConfig(ctx, musicCfg); err != nil {
		t.Fatalf("save music config: %v", err)
	}
	upstream := &atomic.Int64{}
	env := &migrationEnv{
		pool: pool, movies: movieService, tv: tvService, music: musicService,
		subtitles: subtitleService, torrents: torrentService, manager: manager,
		directory: directory, upstream: upstream,
	}
	env.moviesRoot = filepath.Join(directory, "movies")
	env.tvRoot = filepath.Join(directory, "tv")
	env.musicRoot = filepath.Join(directory, "music")
	env.torrentRoot = filepath.Join(directory, "downloads")
	for _, root := range []string{env.moviesRoot, env.tvRoot, env.musicRoot, env.torrentRoot} {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatalf("create mapped root: %v", err)
		}
	}
	writeTestFile(t, filepath.Join(env.moviesRoot, "The Dark Knight (2008)", "The.Dark.Knight.2008.1080p.mkv"), "movie payload")
	writeTestFile(t, filepath.Join(env.tvRoot, "The Office", "Season 1", "The.Office.S01E01.480p.DVDRip.mkv"), "episode payload")
	writeTestFile(t, filepath.Join(env.musicRoot, "Example Artist", "First Album (2019)", "01 - Intro.flac"), "fLaC track")
	completeFile := filepath.Join(env.torrentRoot, "Example.Release", "file.mkv")
	writeTestFile(t, completeFile, strings.Repeat("x", 64))

	radarr := arrFixture(t, upstream, map[string]string{
		"/api/v3/system/status": `{"appName":"Radarr","version":"6.1.1.10360"}`,
		"/api/v3/rootfolder":    `[{"id":1,"path":"/media/movies","accessible":true}]`,
		"/api/v3/qualityprofile": `[{"id":3,"name":"HD-1080p","upgradeAllowed":true,"cutoff":7,"items":[
			{"quality":{"id":7,"name":"Bluray-1080p"},"allowed":true},
			{"quality":{"id":8,"name":"WEBDL-1080p"},"allowed":true}]}]`,
		"/api/v3/tag": `[{"id":1,"label":"favorites"}]`,
		"/api/v3/movie": `[
			{"id":1,"title":"The Dark Knight","year":2008,"imdbId":"tt0468569","monitored":true,"tags":[1],
			 "qualityProfileId":3,"rootFolderPath":"/media/movies","path":"/media/movies/The Dark Knight (2008)","hasFile":true,
			 "movieFile":{"relativePath":"The.Dark.Knight.2008.1080p.mkv","path":"/media/movies/The Dark Knight (2008)/The.Dark.Knight.2008.1080p.mkv","size":14,"quality":{"quality":{"name":"Bluray-1080p"}}}},
			{"id":2,"title":"Catalog Only","year":1999,"imdbId":"tt0000002","monitored":false,"tags":[],
			 "qualityProfileId":3,"rootFolderPath":"/media/movies","path":"/media/movies/Catalog Only (1999)","hasFile":true,
			 "movieFile":{"relativePath":"Catalog.Only.1999.mkv","path":"/media/movies/Catalog Only (1999)/Catalog.Only.1999.mkv","size":14}}]`,
		"/api/v3/config/naming": `{"movieFolderFormat":"{Movie Title} ({Release Year})","standardMovieFormat":"{Movie Title} ({Release Year}) {Quality Full}"}`,
	}, radarrKey, rejectRadarrKey)
	sonarr := arrFixture(t, upstream, map[string]string{
		"/api/v3/system/status": `{"appName":"Sonarr","version":"4.0.17.2952"}`,
		"/api/v3/rootfolder":    `[{"id":1,"path":"/media/tv","accessible":true}]`,
		"/api/v3/qualityprofile": `[{"id":2,"name":"HD-720p","upgradeAllowed":false,"cutoff":6,"items":[
			{"quality":{"id":6,"name":"Bluray-720p"},"allowed":true},
			{"quality":{"id":5,"name":"WEBDL-720p"},"allowed":true}]}]`,
		"/api/v3/tag": `[]`,
		"/api/v3/series": `[{"id":1,"title":"The Office","year":2005,"imdbId":"tt0386676","tvdbId":73244,"monitored":true,
			"monitorNewItems":"all","tags":[],"qualityProfileId":2,"rootFolderPath":"/media/tv","path":"/media/tv/The Office",
			"statistics":{"episodeFileCount":1},
			"seasons":[{"seasonNumber":1,"monitored":true},{"seasonNumber":2,"monitored":false}]}]`,
		"/api/v3/episodefile": `[{"id":1,"seriesId":1,"seasonNumber":1,"relativePath":"Season 1/The.Office.S01E01.480p.DVDRip.mkv",
			"path":"/media/tv/The Office/Season 1/The.Office.S01E01.480p.DVDRip.mkv","size":15,"quality":{"quality":{"name":"DVD"}}}]`,
		"/api/v3/episode": `[{"seasonNumber":1,"episodeNumber":1,"episodeFileId":1,"monitored":true},{"seasonNumber":1,"episodeNumber":2,"episodeFileId":0,"monitored":false},
			{"seasonNumber":1,"episodeNumber":3,"episodeFileId":0,"monitored":true},{"seasonNumber":0,"episodeNumber":1,"episodeFileId":0,"monitored":true}]`,
		"/api/v3/config/naming": `{"seriesFolderFormat":"{Series Title}","seasonFolderFormat":"Season {season}","standardEpisodeFormat":"{Series Title} - S{season:00}E{episode:00} - {Episode Title} {Quality Full}"}`,
	}, sonarrKey, false)
	lidarr := arrFixture(t, upstream, map[string]string{
		"/api/v1/system/status": `{"appName":"Lidarr","version":"2.11.0.4520"}`,
		"/api/v1/rootfolder":    `[{"id":1,"path":"/media/music","accessible":true}]`,
		"/api/v1/qualityprofile": `[{"id":2,"name":"Lossless","upgradeAllowed":true,"cutoff":6,"items":[
			{"quality":{"id":6,"name":"FLAC"},"allowed":true},
			{"quality":{"id":3,"name":"MP3-256"},"allowed":true}]}]`,
		"/api/v1/tag": `[{"id":1,"label":"favorites"}]`,
		"/api/v1/artist": `[{"id":10,"artistName":"Example Artist","sortName":"Example Artist","foreignArtistId":"` + artistMBID + `",
			"monitored":true,"monitorNewItems":"all","qualityProfileId":2,"rootFolderPath":"/media/music/","path":"/media/music/Example Artist","tags":[1]}]`,
		"/api/v1/album": `[{"id":100,"artistId":10,"title":"First Album","foreignAlbumId":"` + albumMBID + `",
			"albumType":"Album","releaseDate":"2019-05-01","monitored":true,"mediumCount":2,
			"releases":[{"foreignReleaseId":"` + defaultEdition + `","monitored":false},{"foreignReleaseId":"` + ownedEdition + `","monitored":true}]},
			{"id":101,"artistId":10,"title":"Unmatched Single","foreignAlbumId":"","albumType":"Single","releaseDate":"2020-01-01","monitored":false}]`,
		"/api/v1/trackfile":     `[{"id":5,"albumId":100,"path":"/media/music/Example Artist/First Album (2019)/01 - Intro.flac","size":10,"quality":{"quality":{"name":"FLAC"}}}]`,
		"/api/v1/track":         `[{"trackFileId":0,"mediumNumber":1,"trackNumber":"1","absoluteTrackNumber":1},{"trackFileId":5,"mediumNumber":2,"trackNumber":"1","absoluteTrackNumber":2}]`,
		"/api/v1/config/naming": `{"artistFolderFormat":"{Artist Name}","standardTrackFormat":"{Artist Name} - {Album Title} - {track:00} - {Track Title}","multiDiscTrackFormat":"{Medium Number}-{track:00}"}`,
	}, lidarrKey, false)
	prowlarr := arrFixture(t, upstream, map[string]string{
		"/api/v1/system/status": `{"appName":"Prowlarr","version":"2.3.5.5327"}`,
		"/api/v1/indexer": `[
			{"id":1,"name":"NZBGeek","enable":true,"definitionName":"Newznab","protocol":"usenet","fields":[]},
			{"id":2,"name":"Public tracker","enable":true,"definitionName":"Cardigann","protocol":"torrent","fields":[]}]`,
		"/api/v1/indexer/1": `{"id":1,"name":"NZBGeek","fields":[{"name":"baseUrl","value":"https://api.nzbgeek.info"},{"name":"apiPath","value":"/api"},{"name":"apiKey","value":"` + radarrKey + `"}]}`,
		"/api/v1/indexer/2": `{"id":2,"name":"Public tracker","fields":[{"name":"baseUrl","value":"https://tracker.example"}]}`,
	}, prowlarrKey, false)
	bazarr := arrFixture(t, upstream, map[string]string{
		"/api/system/status":             `{"data":{"bazarr_version":"1.5.6"}}`,
		"/api/system/languages":          `[{"name":"English","code2":"en","enabled":true},{"name":"Polish","code2":"pl","enabled":true},{"name":"Afar","code2":"aa","enabled":false}]`,
		"/api/system/languages/profiles": `[{"profileId":1,"name":"Anime","cutoff":1,"items":[{"id":1,"language":"en","forced":"True","hi":"False"},{"id":2,"language":"pl","forced":"False","hi":"True","audio_exclude":"True"}]}]`,
		"/api/system/settings": `{"general":{"single_language":false,"language_equals":[],"adaptive_searching":true,"minimum_score":90,"minimum_score_movie":70,
			"upgrade_subs":true,"enabled_providers":["opensubtitlescom","subssabbz"],"path_mappings":[],"serie_default_profile":1,"movie_default_profile":"","wanted_search_frequency":6},
			"subsync":{"use_subsync":true,"max_offset_seconds":60,"subsync_threshold":90,"subsync_movie_threshold":70},
			"opensubtitlescom":{"username":"` + subtitleUser + `","password":"` + subtitlePass + `"}}`,
	}, bazarrKey, false)
	sab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream.Add(1)
		if r.URL.Query().Get("apikey") != sabKey {
			http.Error(w, "bad key", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("mode") == "version" {
			_, _ = w.Write([]byte(`{"version":"4.1.0"}`))
			return
		}
		_, _ = w.Write([]byte(`{"config":{"servers":[{"name":"news.example.com","host":"news.example.com","port":563,"username":"` + sabUser + `","password":"` + sabPassword + `","connections":8,"ssl":1,"enable":1}]}}`))
	}))
	t.Cleanup(sab.Close)
	nzbget := nzbgetFixture(t, upstream)
	transmission := transmissionFixture(t, upstream)
	jellyfin := arrFixture(t, upstream, map[string]string{
		"/System/Info":            `{"ServerName":"media","Version":"10.10.7","ProductName":"Jellyfin Server"}`,
		"/Library/Refresh":        ``,
		"/Library/VirtualFolders": `[{"Name":"Movies","CollectionType":"movies","Locations":["/media/movies"]},{"Name":"Shows","CollectionType":"tvshows","Locations":["/media/tv"]}]`,
	}, jellyfinKey, false)

	env.connections = []Connection{
		{App: AppRadarr, URL: radarr, APIKey: radarrKey},
		{App: AppSonarr, URL: sonarr, APIKey: sonarrKey},
		{App: AppLidarr, URL: lidarr, APIKey: lidarrKey},
		{App: AppProwlarr, URL: prowlarr, APIKey: prowlarrKey},
		{App: AppBazarr, URL: bazarr, APIKey: bazarrKey},
		{App: AppSABnzbd, URL: sab.URL, APIKey: sabKey},
		{App: AppNZBGet, URL: nzbget, Username: "nzbget", Password: nzbgetKey},
		{App: AppTransmission, URL: transmission, Username: "transmission", Password: transmissionKey},
		{App: AppJellyfin, URL: jellyfin, APIKey: jellyfinKey},
	}
	env.service, env.handler = newTestService(t, env, Options{})
	return env
}

// brainzFixture serves the MusicBrainz endpoints the music module reads.
func brainzFixture(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/ws/2/artist/"):
			fmt.Fprintf(w, `{"id":"%s","name":"Example Artist","sort-name":"Example Artist","country":"GB","type":"Group"}`, artistMBID)
		case strings.HasPrefix(r.URL.Path, "/ws/2/release-group/"):
			fmt.Fprintf(w, `{"id":"%s","title":"First Album","primary-type":"Album","first-release-date":"2019-05-01","artist-credit":[{"name":"Example Artist","artist":{"id":"%s","name":"Example Artist"}}],"releases":[{"id":"%s","status":"Official"}]}`, albumMBID, artistMBID, defaultEdition)
		case r.URL.Path == "/ws/2/release/"+defaultEdition:
			fmt.Fprint(w, `{"title":"First Album","date":"2019-05-01","media":[{"position":1,"format":"CD","tracks":[{"position":1,"title":"Intro"}]},{"position":2,"format":"CD","tracks":[{"position":1,"title":"Default Song"}]}]}`)
		case r.URL.Path == "/ws/2/release/"+ownedEdition:
			fmt.Fprint(w, `{"title":"First Album","date":"2021-02-03","media":[{"position":1,"format":"CD","tracks":[{"position":1,"title":"Intro"}]},{"position":2,"format":"CD","tracks":[{"position":1,"title":"Owned Song"}]},{"position":3,"format":"DVD","tracks":[{"position":1,"title":"Concert"}]}]}`)
		case r.URL.Path == "/ws/2/release-group":
			fmt.Fprintf(w, `{"release-groups":[{"id":"%s","title":"First Album","primary-type":"Album","first-release-date":"2019-05-01"},{"id":"%s","title":"Old Album","primary-type":"Album","first-release-date":"2001"}]}`, albumMBID, oldAlbumMBID)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func nzbgetFixture(t *testing.T, calls *atomic.Int64) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		user, password, ok := r.BasicAuth()
		if !ok || user != "nzbget" || password != nzbgetKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var payload struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.Header().Set("Content-Type", "application/json")
		switch payload.Method {
		case "version":
			_, _ = w.Write([]byte(`{"result":"25.4"}`))
		case "listgroups":
			_, _ = w.Write([]byte(`{"result":[{"NZBID":1}]}`))
		case "config":
			_, _ = w.Write([]byte(`{"result":[
				{"Name":"Server1.Active","Value":"yes"},{"Name":"Server1.Host","Value":"fallback.example.com"},
				{"Name":"Server1.Port","Value":"563"},{"Name":"Server1.Username","Value":"` + sabUser + `"},
				{"Name":"Server1.Password","Value":"` + sabPassword + `"},{"Name":"Server1.Connections","Value":"8"},
				{"Name":"Server1.Encryption","Value":"yes"}]}`))
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func arrFixture(t *testing.T, calls *atomic.Int64, routes map[string]string, expectedKey string, rejectKey bool) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		key := strings.TrimSpace(r.Header.Get("X-Api-Key"))
		if key == "" {
			key = strings.TrimSpace(r.Header.Get("X-API-KEY"))
		}
		if key == "" {
			key = strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Authorization"), `MediaBrowser Token="`), `"`)
		}
		if rejectKey || key != expectedKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func transmissionFixture(t *testing.T, calls *atomic.Int64) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		user, password, ok := r.BasicAuth()
		if !ok || user != "transmission" || password != transmissionKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Transmission-Session-Id") != "fixture-session" {
			w.Header().Set("X-Transmission-Session-Id", "fixture-session")
			http.Error(w, "conflict", http.StatusConflict)
			return
		}
		var payload struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.Header().Set("Content-Type", "application/json")
		switch payload.Method {
		case "session-get":
			_, _ = w.Write([]byte(`{"result":"success","arguments":{"version":"4.0.4","download-dir":"/downloads","incomplete-dir":"/incomplete",
				"speed-limit-down":100,"speed-limit-up":50,"speed-limit-down-enabled":true,"speed-limit-up-enabled":false,
				"seedRatioLimit":2,"seedRatioLimited":true,"idle-seeding-limit":30,"idle-seeding-limit-enabled":false,
				"dht-enabled":true,"pex-enabled":false,"download-queue-size":5}}`))
		case "torrent-get":
			fmt.Fprintf(w, `{"result":"success","arguments":{"torrents":[
				{"id":1,"name":"Example.Release","hashString":"%s","magnetLink":"magnet:?xt=urn:btih:%s&dn=Example.Release&tr=https%%3A%%2F%%2Ftracker.example%%2Fannounce","status":6,"percentDone":1,
				 "downloadDir":"/downloads","labels":["tv"],"totalSize":64,"leftUntilDone":0,"addedDate":1700000000,"isFinished":true,
				 "isPrivate":true,"seedRatioMode":1,"seedRatioLimit":3.5,"seedIdleMode":0,"seedIdleLimit":10,
				 "trackers":[{"announce":"https://tracker.example/announce?passkey=secret-passkey"}],
				 "files":[{"name":"Example.Release/file.mkv","length":64,"bytesCompleted":64}]},
				{"id":2,"name":"Partial.Release","hashString":"%s","magnetLink":"magnet:?xt=urn:btih:%s&dn=Partial.Release","status":4,"percentDone":0.25,
				 "downloadDir":"/downloads","labels":["tv"],"totalSize":100,"leftUntilDone":75,"addedDate":1700000100,"isFinished":false,
				 "seedRatioMode":2,"seedRatioLimit":9,"seedIdleMode":1,"seedIdleLimit":90,
				 "trackers":[],"files":[{"name":"Partial.Release/missing.mkv","length":100,"bytesCompleted":25}]}]}}`, completeHash, completeHash, partialHash, partialHash)
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create folder: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
}

func migrationCall(t *testing.T, handler http.Handler, method, target, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder.Code, recorder.Body.Bytes()
}

func connectionsJSON(t *testing.T, connections []Connection) string {
	t.Helper()
	encoded, err := json.Marshal(struct {
		Connections []Connection `json:"connections"`
	}{connections})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func previewPlan(t *testing.T, handler http.Handler, env *migrationEnv) PlanView {
	t.Helper()
	status, raw := migrationCall(t, handler, http.MethodPost, "/api/v1/migration/preview", connectionsJSON(t, env.connections))
	if status != http.StatusCreated {
		t.Fatalf("preview: %d %s", status, raw)
	}
	var view PlanView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("preview response is not JSON: %s", raw)
	}
	return view
}

func applyInput(env *migrationEnv, overrides func(*ApplyInput)) ApplyInput {
	input := ApplyInput{
		Movies: true, TV: true, Music: true, Files: true, Naming: true, Providers: true,
		Subtitles: true, Torrents: true, TorrentJobs: true, CreateProfiles: true,
		MoviesRoots:     map[string]string{"/media/movies": env.moviesRoot},
		TVRoots:         map[string]string{"/media/tv": env.tvRoot},
		MusicRoots:      map[string]string{"/media/music": env.musicRoot},
		TorrentRoots:    map[string]string{"/downloads": env.torrentRoot},
		Profiles:        map[string]string{},
		MusicProfiles:   map[string]string{},
		Usenet:          "sabnzbd",
		UsenetFallbacks: []string{"nzbget"},
		Torznab:         []string{"prowlarr:2"},
		Redownload:      []string{partialHash},
		Connections:     env.connections,
	}
	if overrides != nil {
		overrides(&input)
	}
	return input
}

// applyPlan drives the bounded batches until no pending items remain.
func applyPlan(t *testing.T, handler http.Handler, planID string, input ApplyInput) ApplyResult {
	t.Helper()
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	result := ApplyResult{}
	for round := 0; round < 12; round++ {
		status, raw := migrationCall(t, handler, http.MethodPost, "/api/v1/migration/plans/"+planID+"/apply", string(encoded))
		if status != http.StatusOK {
			t.Fatalf("apply round %d: %d %s", round, status, raw)
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("apply response is not JSON: %s", raw)
		}
		if result.Remaining == 0 {
			return result
		}
	}
	t.Fatalf("apply did not finish after 12 rounds: %+v", result)
	return result
}

func planItemsFor(t *testing.T, env *migrationEnv, planID string) []PlanItem {
	t.Helper()
	items, err := env.service.items(context.Background(), planID, "", 500)
	if err != nil {
		t.Fatalf("plan items: %v", err)
	}
	return items
}

func itemFor(t *testing.T, env *migrationEnv, planID, kind, target string) PlanItem {
	t.Helper()
	for _, item := range planItemsFor(t, env, planID) {
		if item.Kind == kind && item.Target == target {
			return item
		}
	}
	t.Fatalf("no %s item for %q in plan %s", kind, target, planID)
	return PlanItem{}
}

func TestJellyfinMigrationRequiresAccountManagement(t *testing.T) {
	env := newMigrationEnv(t, false)
	view := previewPlan(t, env.handler, env)
	access, err := auth.New(t.Context(), env.pool)
	if err != nil {
		t.Fatal(err)
	}
	defer access.Close()
	mux := http.NewServeMux()
	access.Register(mux)
	env.service.Register(mux)
	handler := access.Middleware(mux)
	post := func(path, body, header, value string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if header != "" {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	setup := post("auth/setup", `{"name":"admin","password":"fixture-password"}`, "", "")
	if setup.Code != http.StatusCreated {
		t.Fatal(setup.Body.String())
	}
	issued := post("auth/tokens", `{"name":"import","permissions":["migration.manage"]}`, "Cookie", setup.Result().Cookies()[0].String())
	var token struct{ Token string }
	if issued.Code != http.StatusCreated || json.Unmarshal(issued.Body.Bytes(), &token) != nil {
		t.Fatalf("issue migration token: %d", issued.Code)
	}
	rec := post("migration/plans/"+view.ID+"/apply", "{}", "Authorization", "Bearer "+token.Token)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), auth.PermUsersManage) {
		t.Fatalf("apply with migration permission alone: %d %s", rec.Code, rec.Body.String())
	}
	if cfg, err := env.movies.Store.Config(t.Context()); err != nil || cfg.JellyfinURL != "" {
		t.Fatalf("unauthorized import changed the connection: %v", err)
	}
}

func TestMigrationWizardImportsCatalogAndSettings(t *testing.T) {
	env := newMigrationEnv(t, false)
	ctx := context.Background()

	status, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/connections/test", connectionsJSON(t, env.connections))
	if status != http.StatusOK {
		t.Fatalf("connections test: %d %s", status, raw)
	}
	var tests struct {
		Results []connectionTest `json:"results"`
	}
	if err := json.Unmarshal(raw, &tests); err != nil {
		t.Fatalf("test response is not JSON: %s", raw)
	}
	if len(tests.Results) != len(env.connections) {
		t.Fatalf("connection results: %+v", tests.Results)
	}
	for _, result := range tests.Results {
		if !result.OK || result.Version == "" {
			t.Errorf("%s was not verified: %+v", result.App, result)
		}
	}

	view := previewPlan(t, env.handler, env)
	if view.Counts.Movies != 2 || view.Counts.Series != 1 || view.Counts.Files != 4 {
		t.Fatalf("catalog counts: %+v", view.Counts)
	}
	if view.Counts.Artists != 1 || view.Counts.Albums != 1 {
		t.Fatalf("music counts: %+v", view.Counts)
	}
	if view.Counts.Indexers != 2 || view.Counts.NewsServer != 2 || view.Counts.Torrents != 2 || view.Counts.Languages != 2 {
		t.Fatalf("source counts: %+v", view.Counts)
	}
	if len(view.Indexers) != 1 || view.Indexers[0].Key != "prowlarr:1" || len(view.Torznab) != 1 || view.Torznab[0].Key != "prowlarr:2" {
		t.Fatalf("indexer candidates: %+v %+v", view.Indexers, view.Torznab)
	}
	if len(view.UsenetSources) != 2 {
		t.Fatalf("news server candidates: %+v", view.UsenetSources)
	}
	// The Lidarr profile shares a name with a music profile but not its formats, so it stays unmapped.
	if view.Music == nil || len(view.Music.Profiles) != 1 || view.Music.Profiles[0].Suggested != "" || view.Music.Roots[0].Path != "/media/music" {
		t.Fatalf("music plan: %+v", view.Music)
	}
	// A source profile with no exact equivalent must stay unmapped instead of widening to "any" or "hd".
	if len(view.Profiles) != 2 {
		t.Fatalf("profiles: %+v", view.Profiles)
	}
	for _, profile := range view.Profiles {
		if profile.Suggested != "" {
			t.Fatalf("profile %q must not be silently mapped: %+v", profile.Name, profile)
		}
	}
	if view.Subtitles == nil || view.Subtitles.MinimumScore != 90 || view.Subtitles.SearchHours != 6 || len(view.Subtitles.ProviderPlans) != 2 {
		t.Fatalf("subtitle plan: %+v", view.Subtitles)
	}
	if !slices.ContainsFunc(view.Unsupported, func(entry Unsupported) bool {
		return strings.Contains(entry.Detail, "Anime") && strings.Contains(entry.Detail, "audio exclusion")
	}) {
		t.Fatal("the migration preview must flag partial audio exclusion on the Anime profile")
	}
	if view.Torrents == nil || !view.Torrents.SpeedDownEnabled || view.Torrents.DownloadQueueSize != 5 {
		t.Fatalf("torrent plan: %+v", view.Torrents)
	}
	if len(view.Failures) != 0 || len(view.Indexers) != 1 || len(view.UsenetSources) != 2 {
		t.Fatalf("every indexer and news server must be planned: %+v %+v %+v", view.Failures, view.Indexers, view.UsenetSources)
	}
	assertNoSecrets(t, raw)

	view2 := previewPlan(t, env.handler, env)
	_ = view2 // A second preview must stay deterministic.

	// Applying uses the stored plan and must not call the source applications again.
	callsBeforeApply := env.upstream.Load()
	result := applyPlan(t, env.handler, view.ID, applyInput(env, nil))
	if result.Status != statusApplied || result.Totals.Failed != 0 || result.Totals.Pending != 0 {
		t.Fatalf("apply result: %+v %+v", result.Totals, result.Failures)
	}
	if calls := env.upstream.Load() - callsBeforeApply; calls != 0 {
		t.Fatalf("apply made %d upstream calls, expected none", calls)
	}

	catalog, err := env.movies.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog) != 2 {
		t.Fatalf("movie catalog: %+v", catalog)
	}
	if item := itemFor(t, env, view.ID, itemMovieFile, "radarr:2"); item.Status != itemSkipped {
		t.Fatalf("a missing local file must be skipped: %+v", item)
	}
	series, err := env.tv.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(series) != 1 {
		t.Fatalf("TV catalog: %+v", series)
	}
	episodes, err := env.tv.Store.Episodes(ctx, series[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, episode := range episodes {
		files += len(episode.Files)
	}
	if files != 1 {
		t.Fatalf("episode file count: %+v", episodes)
	}
	// Without a catalog the only way to keep Sonarr's unmonitored S01E02 from being monitored later is to stop automatic monitoring.
	if series[0].MonitorMode != "none" || !strings.Contains(itemFor(t, env, view.ID, itemSeries, "sonarr:1").Message, "new episodes are not monitored automatically") {
		t.Fatalf("series without a catalog: %+v", series[0])
	}

	artists, err := env.music.Artists(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(artists) != 1 || artists[0].MusicBrainzID != artistMBID || artists[0].Name != "Example Artist" {
		t.Fatalf("music catalog: %+v", artists)
	}
	if artists[0].MonitorOption != "future" || !artists[0].Monitored {
		t.Fatalf("artist monitoring: %+v", artists[0])
	}
	albums, err := env.music.Albums(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(albums) != 1 || albums[0].MusicBrainzID != albumMBID || !albums[0].Monitored {
		t.Fatalf("album catalog: %+v", albums)
	}
	movieProfiles, err := env.movies.Store.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var created *quality.Profile
	for i := range movieProfiles {
		if movieProfiles[i].Name == "HD-1080p" {
			created = &movieProfiles[i]
		}
	}
	if created == nil || !sameQualityOrder(created.Qualities, []string{"Bluray-1080p", "WEB-1080p"}) {
		t.Fatalf("the created profile must keep the source qualities exactly: %+v", movieProfiles)
	}
	musicCfg, err := env.music.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(musicCfg.QualityProfiles) != 4 || musicCfg.FolderTemplate != "{artist}/{album} ({year})" || musicCfg.FileTemplate != "{artist} - {album} - {track:02} - {title}" {
		t.Fatalf("music configuration: %+v", musicCfg)
	}
	migratedMusic := ""
	for _, profile := range musicCfg.QualityProfiles {
		if profile.Name == "Lossless (lidarr:2)" {
			migratedMusic = profile.ID
			if !sameQualityOrder(profile.Formats, []string{"flac", "mp3"}) || profile.MinBitrateKbps != 256 {
				t.Fatalf("the migrated music profile must keep the source settings: %+v", profile)
			}
		}
		if profile.ID == "lossless" && !sameQualityOrder(profile.Formats, []string{"flac", "alac", "wav"}) {
			t.Fatalf("the existing music profile was overwritten: %+v", profile)
		}
	}
	if migratedMusic == "" || artists[0].ProfileID != migratedMusic {
		t.Fatalf("artist profile mapping: %+v", artists[0])
	}
	if item := itemFor(t, env, view.ID, itemNaming, "music"); item.Status != itemDone {
		t.Fatalf("music naming must apply: %+v", item)
	}

	// Imported sources join the existing ones after them, each with its own credentials and role.
	settings := env.manager.Config()
	if len(settings.Indexers) != 2 || settings.Indexers[1].URL != "https://api.nzbgeek.info/api" || settings.Indexers[1].APIKey != radarrKey {
		t.Fatalf("indexer settings: %+v", settings.Indexers)
	}
	servers := settings.Usenet.Servers
	if len(servers) != 3 || servers[0].Host != "initial.example.com" || servers[1].Host != "news.example.com" || servers[1].Username != sabUser ||
		servers[1].Password != sabPassword || servers[2].Host != "fallback.example.com" || servers[2].Backup || !servers[2].TLS {
		t.Fatalf("usenet settings: %+v", servers)
	}
	if item := itemFor(t, env, view.ID, itemUsenet, "nzbget:1"); item.Status != itemDone || !strings.Contains(item.Message, "primary") {
		t.Fatalf("the NZBGet server must be imported: %+v", item)
	}

	movieCfg, err := env.movies.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if movieCfg.JellyfinURL == "" || !movieCfg.JellyfinConfigured || movieCfg.FolderTemplate != "{title} ({year})" {
		t.Fatalf("movie configuration: %+v", movieCfg)
	}

	sources, err := env.torrents.ListSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A null category list blanked the torrent settings page, so an imported source must carry an empty list.
	if len(sources) != 1 || sources[0].Name != "Prowlarr: Public tracker" || !strings.HasSuffix(sources[0].URL, "/2/api") || sources[0].Categories == nil {
		t.Fatalf("torznab sources: %+v", sources)
	}
	torrentSettings := env.torrents.Settings()
	if torrentSettings.DownloadLimitKBps != 100 || torrentSettings.UploadLimitKBps != 0 || torrentSettings.MaxActiveJobs != 5 ||
		torrentSettings.SeedRatioLimit != 2 || !torrentSettings.DHTEnabled || torrentSettings.PEXEnabled {
		t.Fatalf("torrent settings: %+v", torrentSettings)
	}

	jobs, err := env.torrents.List(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("torrent jobs: %+v", jobs)
	}
	paused := 0
	for _, job := range jobs {
		if job.Status == "paused" {
			paused++
		}
	}
	if paused != 2 {
		t.Fatalf("imported torrents must start paused: %+v", jobs)
	}
	// Each torrent keeps the limits Transmission set on it, unlimited included; the rest follow Constellarr's rule for its privacy.
	partialID := ""
	for _, job := range jobs {
		want := torrents.Job{Private: true, SeedRule: "both", SeedRatioLimit: 3.5, SeedTimeLimitMinutes: 14 * 24 * 60,
			SeedRatioFrom: "torrent", SeedTimeFrom: "default"}
		if job.InfoHash == partialHash {
			partialID = job.ID
			want = torrents.Job{SeedRule: "either", SeedRatioLimit: torrents.MaxSeedRatio, SeedTimeLimitMinutes: 90,
				SeedRatioFrom: "torrent", SeedTimeFrom: "torrent"}
		}
		if job.Private != want.Private || job.SeedRule != want.SeedRule || job.SeedRatioLimit != want.SeedRatioLimit ||
			job.SeedTimeLimitMinutes != want.SeedTimeLimitMinutes || job.SeedRatioFrom != want.SeedRatioFrom || job.SeedTimeFrom != want.SeedTimeFrom {
			t.Fatalf("Transmission seed limits were not kept for %s: %+v", job.Name, job)
		}
	}
	placed := filepath.Join(env.directory, "torrents", completeHash, "Example.Release", "file.mkv")
	if info, err := os.Stat(placed); err != nil || info.Size() != 64 {
		t.Fatalf("existing data must be placed for verification: %v %+v", err, info)
	}
	if item := itemFor(t, env, view.ID, itemTorrentJob, completeHash); item.Status != itemDone || !strings.Contains(item.Message, "existing file") {
		t.Fatalf("complete torrent reuse: %+v", item)
	}
	if item := itemFor(t, env, view.ID, itemTorrentJob, partialHash); item.Status != itemDone || !strings.Contains(item.Message, "download again") {
		t.Fatalf("explicit redownload: %+v", item)
	}

	subtitleCfg, err := env.subtitles.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if subtitleCfg.CutoffScore != 90 || subtitleCfg.SearchIntervalHours != 6 || subtitleCfg.Sync.MaxOffsetSeconds != 60 {
		t.Fatalf("subtitle configuration: %+v", subtitleCfg)
	}
	profiles, err := env.subtitles.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var migrated *subtitles.Profile
	for i := range profiles {
		if strings.HasPrefix(profiles[i].ID, "bazarr-") {
			migrated = &profiles[i]
		}
	}
	if migrated == nil || len(migrated.Languages) != 2 || migrated.Cutoff != 1 || !migrated.SkipAudioLanguages ||
		migrated.Languages[0].HearingImpaired != subtitles.HearingAny || migrated.Languages[1].HearingImpaired != subtitles.HearingPrefer {
		t.Fatalf("subtitle profiles: %+v", profiles)
	}
	if subtitleCfg.DefaultProfileID != migrated.ID {
		t.Fatalf("the Bazarr default profile must be applied: %+v", subtitleCfg.DefaultProfileID)
	}
	if len(subtitleCfg.Providers) == 0 || subtitleCfg.Providers[0].Settings["username"] != subtitleUser || !slices.Contains(subtitleCfg.Providers[0].SecretsSet, "password") {
		t.Fatalf("subtitle provider account: %+v", subtitleCfg.Providers)
	}
	if item := itemFor(t, env, view.ID, itemSubtitleProvider, "subssabbz"); item.Status != itemSkipped {
		t.Fatalf("unsupported providers must be skipped with a reason: %+v", item)
	}
	assertNoSecrets(t, raw)

	// Edits made in Constellarr since the first import survive a repeat, even when the indexer URL changed.
	if _, err := env.torrents.UpdateLimits(ctx, partialID, new(4.0), new(90)); err != nil {
		t.Fatal(err)
	}
	if _, err := env.torrents.UpdateSource(ctx, sources[0].ID, torrents.SourceInput{
		Name: sources[0].Name, URL: strings.Replace(sources[0].URL, "/2/api", "/9/api", 1), Categories: sources[0].Categories,
		Enabled: true, SeedRatioLimit: new(2.0), SeedTimeLimitMinutes: new(7200), MinSeeders: new(5),
	}); err != nil {
		t.Fatal(err)
	}

	// Repeating the migration must not duplicate catalog items, profiles, or jobs.
	second := previewPlan(t, env.handler, env)
	result = applyPlan(t, env.handler, second.ID, applyInput(env, nil))
	if result.Status != statusApplied || result.Totals.Done+result.Totals.Skipped != result.Totals.Total {
		t.Fatalf("second apply: %+v", result)
	}
	indexer, server := itemFor(t, env, second.ID, itemIndexer, "prowlarr:1"), itemFor(t, env, second.ID, itemUsenet, "nzbget:1")
	if !strings.Contains(indexer.Message, "already configured") || !strings.Contains(server.Message, "already configured") {
		t.Fatalf("a repeat must say the indexer and server were refreshed, not added: %q, %q", indexer.Message, server.Message)
	}
	repeatMovies, _ := env.movies.List(ctx)
	repeatAlbums, _ := env.music.Albums(ctx)
	repeatJobs, _ := env.torrents.List(ctx, 200)
	if len(repeatMovies) != 2 || len(repeatAlbums) != 1 || len(repeatJobs) != 2 {
		t.Fatalf("repeat duplicated data: movies=%d albums=%d jobs=%d", len(repeatMovies), len(repeatAlbums), len(repeatJobs))
	}
	for _, job := range repeatJobs {
		if job.ID == partialID && (job.SeedRatioLimit != 4 || job.SeedTimeLimitMinutes != 90) {
			t.Fatalf("a repeated import overwrote the torrent's own limits: %+v", job)
		}
	}
	if moved, err := env.torrents.ListSources(ctx); err != nil || len(moved) != 1 || !strings.HasSuffix(moved[0].URL, "/2/api") ||
		moved[0].SeedRatioLimit == nil || *moved[0].SeedRatioLimit != 2 || moved[0].SeedTimeLimitMinutes == nil ||
		*moved[0].SeedTimeLimitMinutes != 7200 || moved[0].MinSeeders != 5 {
		t.Fatalf("a repeated import must keep the source's seed rules: %+v %v", moved, err)
	}
	repeatProfiles, _ := env.subtitles.Profiles(ctx)
	if len(repeatProfiles) != len(profiles) {
		t.Fatalf("repeat duplicated subtitle profiles: %d", len(repeatProfiles))
	}
}

// Sonarr monitors single episodes, including specials, so copying only season flags would search episodes the owner skipped.
func TestMigrationCopiesSonarrEpisodeMonitoring(t *testing.T) {
	env := newMigrationEnv(t, false)
	ctx := context.Background()
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lookup/shows":
			http.Redirect(w, r, "/shows/1", http.StatusMovedPermanently)
		case "/shows/1/episodes":
			fmt.Fprint(w, `[{"name":"Pilot","season":1,"number":1},{"name":"Diversity Day","season":1,"number":2},{"name":"Health Care","season":1,"number":3},
				{"name":"Basketball","season":1,"number":4},{"name":"Special","season":1,"number":null,"type":"significant_special"}]`)
		default:
			fmt.Fprint(w, `{"Title":"The Office","Year":"2005","imdbID":"tt0386676","Type":"series","totalSeasons":"1","Response":"True"}`)
		}
	}))
	t.Cleanup(catalog.Close)
	movieCfg, err := env.movies.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	movieCfg.MetadataURL, movieCfg.MetadataAPIKey = catalog.URL, "omdb-fixture-key"
	if _, err := env.movies.SetConfig(ctx, movieCfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TVMAZE_URL", catalog.URL)
	if env.tv, err = tv.New(ctx, env.pool, env.manager, env.movies.Store); err != nil {
		t.Fatal(err)
	}
	env.connections = []Connection{env.connections[1]}
	env.service, env.handler = newTestService(t, env, Options{})

	applyPlan(t, env.handler, previewPlan(t, env.handler, env).ID, applyInput(env, nil))
	series, err := env.tv.List(ctx)
	if err != nil || len(series) != 1 {
		t.Fatalf("TV catalog: %+v %v", series, err)
	}
	episodes, err := env.tv.Store.Episodes(ctx, series[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, episode := range episodes {
		got[fmt.Sprintf("%d:%d", episode.Season, episode.Number)] = episode.Monitored
	}
	// S01E04 is unknown to Sonarr, so it follows the series' monitor mode like any new episode.
	if want := map[string]bool{"1:1": true, "1:2": false, "1:3": true, "1:4": true, "0:1": true}; !maps.Equal(got, want) || series[0].MonitorMode != "all" {
		t.Fatalf("episode monitoring = %v mode %q, want %v", got, series[0].MonitorMode, want)
	}
}

func TestMigrationSettingsOnlyImportSkipsTheCatalogs(t *testing.T) {
	env := newMigrationEnv(t, false)
	ctx := context.Background()
	view := previewPlan(t, env.handler, env)

	settingsOnly := applyInput(env, func(input *ApplyInput) {
		input.Movies, input.TV, input.Music = false, false, false
		input.Files, input.Naming, input.CreateProfiles = false, false, false
		input.Providers, input.Subtitles, input.Torrents, input.TorrentJobs = true, true, true, false
	})
	result := applyPlan(t, env.handler, view.ID, settingsOnly)
	if result.Status != statusApplied || result.Totals.Failed != 0 {
		t.Fatalf("settings-only import: %+v %+v", result.Totals, result.Failures)
	}
	if item := itemFor(t, env, view.ID, itemMovie, "radarr:1"); item.Status != itemSkipped || !strings.Contains(item.Message, "not requested") {
		t.Fatalf("catalog items must stay untouched: %+v", item)
	}
	if item := itemFor(t, env, view.ID, itemNaming, "movies"); item.Status != itemSkipped {
		t.Fatalf("naming must stay untouched: %+v", item)
	}
	if item := itemFor(t, env, view.ID, itemProfile, "radarr:3"); item.Status != itemSkipped {
		t.Fatalf("profiles must stay untouched: %+v", item)
	}
	if item := itemFor(t, env, view.ID, itemIndexer, "prowlarr:1"); item.Status != itemDone {
		t.Fatalf("provider settings must still apply: %+v", item)
	}
	if item := itemFor(t, env, view.ID, itemSubtitleConfig, "config"); item.Status != itemDone {
		t.Fatalf("subtitle settings must still apply: %+v", item)
	}
	if movies, err := env.movies.List(ctx); err != nil || len(movies) != 0 {
		t.Fatalf("settings-only import created movies: %v %+v", err, movies)
	}
	if series, err := env.tv.List(ctx); err != nil || len(series) != 0 {
		t.Fatalf("settings-only import created series: %v %+v", err, series)
	}
	if artists, err := env.music.Artists(ctx); err != nil || len(artists) != 0 {
		t.Fatalf("settings-only import created artists: %v %+v", err, artists)
	}
	movieCfg, err := env.movies.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if movieCfg.FolderTemplate != "{title} ({year}) [imdb-{imdbId}]" {
		t.Fatalf("naming changed without being requested: %+v", movieCfg.FolderTemplate)
	}
	if settings := env.manager.Config(); len(settings.Indexers) != 2 || settings.Indexers[1].APIKey != radarrKey {
		t.Fatalf("provider settings were not applied: %+v", settings)
	}
	if subtitleCfg, err := env.subtitles.Config(ctx); err != nil || subtitleCfg.CutoffScore != 90 {
		t.Fatalf("subtitle settings were not applied: %v %+v", err, subtitleCfg.CutoffScore)
	}
}

func TestMigrationProfileCollisionsKeepExistingProfiles(t *testing.T) {
	env := newMigrationEnv(t, false)
	ctx := context.Background()
	// A user profile that shares the source name but not its settings must survive untouched.
	if _, err := env.movies.Store.SaveProfile(ctx, quality.Profile{
		ID: "user-sd", Name: "HD-1080p", Qualities: []string{"SD"}, Cutoff: "SD", Upgrade: false,
	}); err != nil {
		t.Fatalf("seed user profile: %v", err)
	}
	// Same formats as the Lidarr profile but in reverse preference order: rank comes from the order,
	// so this profile must not be reused for the artist.
	seededMusic, err := env.music.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seededMusic.QualityProfiles = append(seededMusic.QualityProfiles, music.QualityProfile{
		ID: "reversed-order", Name: "Reversed order", Formats: []string{"mp3", "flac"},
		Cutoff: "flac", Upgrade: true, MinBitrateKbps: 256,
	})
	if _, err := env.music.SetConfig(ctx, seededMusic); err != nil {
		t.Fatalf("seed reversed music profile: %v", err)
	}
	view := previewPlan(t, env.handler, env)
	for _, profile := range view.Profiles {
		if profile.Suggested != "" {
			t.Fatalf("a differing name lookalike must not be suggested: %+v", profile)
		}
	}
	if view.Music == nil || len(view.Music.Profiles) != 1 || view.Music.Profiles[0].Suggested != "" {
		t.Fatalf("a differing music name lookalike must not be suggested: %+v", view.Music)
	}

	result := applyPlan(t, env.handler, view.ID, applyInput(env, nil))
	if result.Status != statusApplied || result.Totals.Failed != 0 {
		t.Fatalf("apply: %+v %+v", result.Totals, result.Failures)
	}
	profiles, err := env.movies.Store.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var userProfile, created *quality.Profile
	for i := range profiles {
		switch profiles[i].ID {
		case "user-sd":
			userProfile = &profiles[i]
		case migratedProfileID("radarr:3", AppRadarr):
			created = &profiles[i]
		}
	}
	if userProfile == nil || !sameQualityOrder(userProfile.Qualities, []string{"SD"}) || userProfile.Name != "HD-1080p" {
		t.Fatalf("the existing profile was overwritten: %+v", userProfile)
	}
	if created == nil || created.Name != "HD-1080p (radarr:3)" || !sameQualityOrder(created.Qualities, []string{"Bluray-1080p", "WEB-1080p"}) || !created.Upgrade || created.Cutoff != "Bluray-1080p" {
		t.Fatalf("the migrated profile must keep the source settings under a free name: %+v", created)
	}
	catalog, err := env.movies.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, movie := range catalog {
		if movie.Metadata.IMDbID == "tt0468569" && movie.ProfileID != created.ID {
			t.Fatalf("the movie must use the migrated profile: %+v", movie.ProfileID)
		}
	}
	musicCfg, err := env.music.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var defaultLossless, migratedMusic *music.QualityProfile
	for i := range musicCfg.QualityProfiles {
		switch musicCfg.QualityProfiles[i].ID {
		case "lossless":
			defaultLossless = &musicCfg.QualityProfiles[i]
		case migratedProfileID("lidarr:2", AppLidarr):
			migratedMusic = &musicCfg.QualityProfiles[i]
		}
	}
	if defaultLossless == nil || !sameQualityOrder(defaultLossless.Formats, []string{"flac", "alac", "wav"}) {
		t.Fatalf("the existing music profile was overwritten: %+v", defaultLossless)
	}
	if migratedMusic == nil || migratedMusic.Name != "Lossless (lidarr:2)" || !sameQualityOrder(migratedMusic.Formats, []string{"flac", "mp3"}) ||
		migratedMusic.MinBitrateKbps != 256 || !migratedMusic.Upgrade || migratedMusic.Cutoff != "flac" {
		t.Fatalf("the migrated music profile must keep the source settings: %+v", migratedMusic)
	}
	artists, err := env.music.Artists(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(artists) != 1 || artists[0].ProfileID != migratedMusic.ID {
		t.Fatalf("the artist must use the migrated music profile: %+v", artists)
	}
	if artists[0].ProfileID == "reversed-order" {
		t.Fatal("a reversed format order must never be reused")
	}
	for _, profile := range musicCfg.QualityProfiles {
		if profile.ID == "reversed-order" && !sameQualityOrder(profile.Formats, []string{"mp3", "flac"}) {
			t.Fatalf("the reversed profile was rewritten: %+v", profile)
		}
	}

	// A user edit of the migrated profile survives a rerun of the same plan.
	edited := *created
	edited.Name = "HD-1080p tuned"
	edited.Cutoff = "WEB-1080p"
	if _, err := env.movies.Store.SaveProfile(ctx, edited); err != nil {
		t.Fatalf("edit migrated profile: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE migration_plan_items SET status = ?2, message = '' WHERE plan_id = ?1`, view.ID, itemPending); err != nil {
		t.Fatal(err)
	}
	result = applyPlan(t, env.handler, view.ID, applyInput(env, nil))
	if result.Status != statusApplied || result.Totals.Failed != 0 {
		t.Fatalf("rerun: %+v %+v", result.Totals, result.Failures)
	}
	rerunProfiles, err := env.movies.Store.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	var rerunCreated *quality.Profile
	for i := range rerunProfiles {
		if rerunProfiles[i].ID == migratedProfileID("radarr:3", AppRadarr) {
			rerunCreated = &rerunProfiles[i]
		}
		if strings.HasPrefix(rerunProfiles[i].Name, "HD-1080p") {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("the rerun duplicated profiles: %d", count)
	}
	if rerunCreated == nil || rerunCreated.Name != "HD-1080p tuned" || rerunCreated.Cutoff != "WEB-1080p" {
		t.Fatalf("the rerun overwrote user edits: %+v", rerunCreated)
	}
	rerunMusic, err := env.music.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	musicCount := 0
	for _, profile := range rerunMusic.QualityProfiles {
		if strings.HasPrefix(profile.Name, "Lossless") {
			musicCount++
		}
	}
	if musicCount != 2 {
		t.Fatalf("the rerun duplicated music profiles: %d", musicCount)
	}
}

func TestMigrationRejectsBadMappingsAndExpiredPlans(t *testing.T) {
	env := newMigrationEnv(t, false)
	view := previewPlan(t, env.handler, env)

	input := applyInput(env, func(input *ApplyInput) {
		input.MoviesRoots = map[string]string{"/media/movies": "/does/not/exist"}
	})
	encoded, _ := json.Marshal(input)
	status, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", string(encoded))
	if status != http.StatusBadRequest || !strings.Contains(string(raw), "local folder") {
		t.Fatalf("bad mapping must be rejected: %d %s", status, raw)
	}
	if status, _ := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/plans/unknown/apply", `{}`); status != http.StatusNotFound {
		t.Fatalf("unknown plan: %d", status)
	}

	if _, err := env.pool.Exec(context.Background(), `UPDATE migration_plans SET expires_at = ?2 WHERE id = ?1`, view.ID, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if status, raw := migrationCall(t, env.handler, http.MethodGet, "/api/v1/migration/plans/"+view.ID, ""); status != http.StatusGone {
		t.Fatalf("expired plan read: %d %s", status, raw)
	}
	if status, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", `{}`); status != http.StatusGone {
		t.Fatalf("expired plan apply: %d %s", status, raw)
	}
}

func TestMigrationSerializesConcurrentApply(t *testing.T) {
	env := newMigrationEnv(t, false)
	view := previewPlan(t, env.handler, env)
	ctx := context.Background()

	if _, err := env.pool.Exec(ctx, `UPDATE migration_plans SET status = ?2, updated_at = ?3 WHERE id = ?1`, view.ID, statusApplying, time.Now()); err != nil {
		t.Fatal(err)
	}
	status, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", `{"movies":true}`)
	if status != http.StatusConflict {
		t.Fatalf("a fresh apply claim must conflict: %d %s", status, raw)
	}

	// A crashed apply is reclaimable after the stale window and keeps its per-item markers.
	if _, err := env.pool.Exec(ctx, `UPDATE migration_plans SET updated_at = ?2 WHERE id = ?1`, view.ID, time.Now().Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE migration_plan_items SET status = ?2 WHERE plan_id = ?1`, view.ID, itemDone); err != nil {
		t.Fatal(err)
	}
	result := applyPlan(t, env.handler, view.ID, applyInput(env, nil))
	if result.Remaining != 0 || result.Status != statusApplied {
		t.Fatalf("reclaimed apply: %+v", result)
	}
	read, err := env.service.load(ctx, view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Movies) != 2 || len(read.Series) != 1 || read.Music == nil || len(read.Music.Artists) != 1 {
		t.Fatalf("the stored plan changed: %+v", read.Counts)
	}
}

// Files skipped because their album failed must import once a retry imports the album.
func TestMigrationRetryRerunsItemsSkippedForAFailedParent(t *testing.T) {
	env := newMigrationEnv(t, false)
	ctx := context.Background()
	setBrainz := func(url string) string {
		cfg, err := env.music.ConfigView(ctx)
		if err != nil {
			t.Fatal(err)
		}
		previous := cfg.MusicBrainzURL
		cfg.MusicBrainzURL = url
		if _, err := env.music.SetConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		return previous
	}
	working := setBrainz("http://127.0.0.1:9/ws/2/")
	env.connections = []Connection{env.connections[2]}
	view := previewPlan(t, env.handler, env)
	applyPlan(t, env.handler, view.ID, applyInput(env, nil))
	if item := itemFor(t, env, view.ID, itemAlbumFiles, "10:100"); item.Status != itemSkipped {
		t.Fatalf("files of an album that failed: %+v", item)
	}
	setBrainz(working)
	applyPlan(t, env.handler, view.ID, applyInput(env, func(input *ApplyInput) { input.RetryFailed = true }))
	if item := itemFor(t, env, view.ID, itemAlbumFiles, "10:100"); item.Status != itemDone {
		t.Fatalf("files after the album imported on retry: %+v", item)
	}
}

func TestMigrationResumesAfterRestartAndProviderSecrets(t *testing.T) {
	env := newMigrationEnv(t, false)
	view := previewPlan(t, env.handler, env)

	// A new service instance holds no credentials; catalog items still apply from the stored plan.
	_, restarted := newTestService(t, env, Options{})
	encoded, _ := json.Marshal(applyInput(env, func(input *ApplyInput) { input.Connections = nil }))
	var result ApplyResult
	failed := map[string]string{}
	for round := 0; round < 8; round++ {
		status, raw := migrationCall(t, restarted, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", string(encoded))
		if status != http.StatusOK {
			t.Fatalf("apply without credentials (round %d): %d %s", round, status, raw)
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		for _, failure := range result.Failures {
			failed[failure.Kind] = failure.Message
		}
		if result.Remaining == 0 {
			break
		}
	}
	if result.Status != statusPartial {
		t.Fatalf("credential-backed items must fail without credentials: %+v", result)
	}
	for kind, message := range failed {
		if !strings.Contains(message, "credentials are no longer held") {
			t.Fatalf("unclear provider failure for %s: %s", kind, message)
		}
	}
	if len(failed) == 0 || failed[itemUsenet] == "" || failed[itemIndexer] == "" || failed[itemTorznab] == "" || failed[itemSubtitleProvider] == "" {
		t.Fatalf("expected provider items to fail: %+v", failed)
	}
	if item := itemFor(t, env, view.ID, itemNaming, "movies"); item.Status != itemDone || !strings.Contains(item.Message, "naming updated") {
		t.Fatalf("naming must apply without provider credentials: %+v", item)
	}
	if result.Totals.Done == 0 {
		t.Fatalf("catalog items must still apply after a restart: %+v", result.Totals)
	}
	if catalog, err := env.movies.List(context.Background()); err != nil || len(catalog) != 2 {
		t.Fatalf("catalog after the credential-free apply: %v %+v", err, catalog)
	}
	if settings := env.manager.Config(); settings.APIKey == radarrKey {
		t.Fatal("provider settings were applied without credentials")
	}

	// Resending connections lets the restarted service re-read and apply the provider settings.
	retry := applyInput(env, func(input *ApplyInput) { input.RetryFailed = true })
	encoded, _ = json.Marshal(retry)
	for round := 0; round < 8; round++ {
		status, raw := migrationCall(t, restarted, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", string(encoded))
		if status != http.StatusOK {
			t.Fatalf("retry apply (round %d): %d %s", round, status, raw)
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		if result.Remaining == 0 {
			break
		}
	}
	if result.Status != statusApplied || result.Totals.Failed != 0 || result.Remaining != 0 {
		t.Fatalf("retry result: %+v", result)
	}
	settings := env.manager.Config()
	if len(settings.Indexers) != 2 || settings.Indexers[1].APIKey != radarrKey || len(settings.Usenet.Servers) != 3 || settings.Usenet.Servers[1].Password != sabPassword {
		t.Fatalf("rediscovered settings were not applied: %+v", settings)
	}
	if cfg, err := env.subtitles.Config(context.Background()); err != nil || len(cfg.Providers) == 0 || cfg.Providers[0].Settings["username"] != subtitleUser {
		t.Fatalf("rediscovered subtitle provider: %v %+v", err, cfg.Providers)
	}
}

func TestMigrationTorrentReuseNeedsVerifiedDataOrExplicitRedownload(t *testing.T) {
	env := newMigrationEnv(t, false)
	view := previewPlan(t, env.handler, env)

	// Without a download mapping the complete torrent cannot reuse its data and must not be
	// dropped silently: the item asks for an explicit redownload instead.
	input := applyInput(env, func(input *ApplyInput) {
		input.TorrentRoots = map[string]string{}
		input.Redownload = nil
	})
	result := applyPlan(t, env.handler, view.ID, input)
	if result.Status != statusApplied {
		t.Fatalf("apply with skipped torrents: %+v", result)
	}
	if item := itemFor(t, env, view.ID, itemTorrentJob, completeHash); item.Status != itemSkipped || !strings.Contains(item.Message, "redownload") {
		t.Fatalf("reuse without a mapping must require a choice: %+v", item)
	}
	jobs, err := env.torrents.List(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range jobs {
		if strings.EqualFold(job.InfoHash, completeHash) {
			t.Fatalf("a torrent without a reuse decision must not be started: %+v", job)
		}
	}
}

func TestMigrationConnectionTestReportsSanitizedFailures(t *testing.T) {
	env := newMigrationEnv(t, true)
	// One incomplete entry and one rejected key must still leave a result for every app.
	connections := append([]Connection{}, env.connections...)
	for i := range connections {
		if connections[i].App == AppLidarr {
			connections[i].APIKey = ""
		}
	}
	status, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/connections/test", connectionsJSON(t, connections))
	if status != http.StatusOK {
		t.Fatalf("connections test: %d %s", status, raw)
	}
	var tests struct {
		Results []connectionTest `json:"results"`
	}
	if err := json.Unmarshal(raw, &tests); err != nil {
		t.Fatal(err)
	}
	byApp := map[App]connectionTest{}
	for _, result := range tests.Results {
		byApp[result.App] = result
	}
	if len(byApp) != len(connections) || !byApp[AppSonarr].OK {
		t.Fatalf("every app needs its own result: %+v", tests.Results)
	}
	if radarr := byApp[AppRadarr]; radarr.OK || radarr.Error != "Authorization failed; check the API key or credentials." {
		t.Fatalf("a rejected key must be reported as one clean sentence: %+v", radarr)
	}
	if lidarr := byApp[AppLidarr]; lidarr.OK || lidarr.Error != "Lidarr requires an API key." {
		t.Fatalf("an incomplete entry must be reported on its own row: %+v", lidarr)
	}
	assertNoSecrets(t, raw)

	// Preview keeps going without the unreachable source and says which one is missing.
	status, raw = migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/preview", connectionsJSON(t, env.connections))
	if status != http.StatusCreated {
		t.Fatalf("preview with a rejected key: %d %s", status, raw)
	}
	var view PlanView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	failed := ""
	for _, source := range view.Sources {
		if source.App == AppRadarr {
			failed = source.Error
		}
	}
	if failed != "Authorization failed; check the API key or credentials." || view.Counts.Movies != 0 || view.Counts.Series != 1 {
		t.Fatalf("partial preview: %q %+v", failed, view.Counts)
	}
	if !strings.Contains(strings.Join(view.Warnings, " "), "Radarr could not be read") {
		t.Fatalf("the missing source must be named: %+v", view.Warnings)
	}
	assertNoSecrets(t, raw)

	// Request errors are one sentence without wrapped sentinel prefixes.
	status, raw = migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/preview", `{"connections":[{"app":"sonarr","url":"http://host:8989"}]}`)
	if status != http.StatusBadRequest || string(raw) != `{"error":"Sonarr requires an API key."}`+"\n" {
		t.Fatalf("a clean validation error: %d %s", status, raw)
	}
}

func TestMigrationRequestDecodingIsStrict(t *testing.T) {
	env := newMigrationEnv(t, false)
	if status, _ := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/preview", `{"connections":[{"app":"radarr","url":"http://host:7878","apiKey":"k","unknown":1}]}`); status != http.StatusBadRequest {
		t.Fatalf("unknown fields must be rejected: %d", status)
	}
	if status, _ := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/connections/test", `{"connections":[]}`); status != http.StatusBadRequest {
		t.Fatalf("an empty connection list must be rejected: %d", status)
	}
	trailing := fmt.Sprintf(`{"connections":[{"app":"radarr","url":"http://host:7878","apiKey":"%s"}]}{"second":true}`, radarrKey)
	if status, _ := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/preview", trailing); status != http.StatusBadRequest {
		t.Fatalf("trailing documents must be rejected: %d", status)
	}
}

func TestMigrationAppliesInBoundedBatches(t *testing.T) {
	env := newMigrationEnv(t, false)
	_, handler := newTestService(t, env, Options{ApplyBatch: 3})
	view := previewPlan(t, handler, env)

	encoded, _ := json.Marshal(applyInput(env, nil))
	status, raw := migrationCall(t, handler, http.MethodPost, "/api/v1/migration/plans/"+view.ID+"/apply", string(encoded))
	if status != http.StatusOK {
		t.Fatalf("first batch: %d %s", status, raw)
	}
	var result ApplyResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Remaining == 0 || len(result.Applied) > 3 {
		t.Fatalf("a batch must stay bounded: %+v", result)
	}
	final := applyPlan(t, handler, view.ID, applyInput(env, nil))
	if final.Status != statusApplied || final.Remaining != 0 {
		t.Fatalf("batched apply: %+v", final)
	}
}

func TestMigrationReportsJellyfinCleartextCode(t *testing.T) {
	env := newMigrationEnv(t, false)
	var radarr Connection
	for _, conn := range env.connections {
		if conn.App == AppRadarr {
			radarr = conn
			break
		}
	}
	publicJF := Connection{App: AppJellyfin, URL: "http://jellyfin.example.com:8096", APIKey: jellyfinKey}

	// Single-source Jellyfin preview on public plain HTTP must return 409 with jellyfin_cleartext.
	status, raw := migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/preview", connectionsJSON(t, []Connection{publicJF}))
	var errBody struct{ Code, Error string }
	if status != http.StatusConflict || json.Unmarshal(raw, &errBody) != nil || errBody.Code != jellyfin.CleartextCode {
		t.Fatalf("single-source Jellyfin preview = %d %s, want 409 %s", status, raw, jellyfin.CleartextCode)
	}
	assertNoSecrets(t, raw)

	// Multi-source connection test keeps unrelated sources working and tags Jellyfin with jellyfin_cleartext.
	status, raw = migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/connections/test", connectionsJSON(t, []Connection{radarr, publicJF}))
	var testResp struct {
		Results []connectionTest `json:"results"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &testResp) != nil || len(testResp.Results) != 2 {
		t.Fatalf("multi-source connections test = %d %s", status, raw)
	}
	byApp := map[App]connectionTest{}
	for _, res := range testResp.Results {
		byApp[res.App] = res
	}
	if !byApp[AppRadarr].OK || byApp[AppRadarr].Code != "" {
		t.Fatalf("radarr result must succeed cleanly: %+v", byApp[AppRadarr])
	}
	if byApp[AppJellyfin].OK || byApp[AppJellyfin].Code != jellyfin.CleartextCode || !strings.Contains(byApp[AppJellyfin].Error, "unencrypted HTTP") {
		t.Fatalf("jellyfin result must carry cleartext code: %+v", byApp[AppJellyfin])
	}
	assertNoSecrets(t, raw)

	// Multi-source preview keeps Radarr results available and tags the failed Jellyfin source with jellyfin_cleartext.
	status, raw = migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/preview", connectionsJSON(t, []Connection{radarr, publicJF}))
	var view PlanView
	if status != http.StatusCreated || json.Unmarshal(raw, &view) != nil || view.Counts.Movies == 0 {
		t.Fatalf("multi-source preview = %d %s", status, raw)
	}
	var jfSource SourcePlan
	for _, src := range view.Sources {
		if src.App == AppJellyfin {
			jfSource = src
		}
	}
	if jfSource.Code != jellyfin.CleartextCode || !strings.Contains(jfSource.Error, "unencrypted HTTP") {
		t.Fatalf("jellyfin source plan must carry cleartext code: %+v", jfSource)
	}
	assertNoSecrets(t, raw)

	// When every preview source fails and Radarr fails before a refused Jellyfin, the 409 cleartext code is preserved.
	badRadarr := Connection{App: AppRadarr, URL: "http://127.0.0.1:1", APIKey: radarrKey}
	status, raw = migrationCall(t, env.handler, http.MethodPost, "/api/v1/migration/preview", connectionsJSON(t, []Connection{badRadarr, publicJF}))
	errBody = struct{ Code, Error string }{}
	if status != http.StatusConflict || json.Unmarshal(raw, &errBody) != nil || errBody.Code != jellyfin.CleartextCode {
		t.Fatalf("all-failed preview with Radarr before refused Jellyfin = %d %s, want 409 %s", status, raw, jellyfin.CleartextCode)
	}
	assertNoSecrets(t, raw)
}

func TestSABnzbdMaskedPasswordMigration(t *testing.T) {
	ctx := context.Background()
	pool := migrationSchema(t)
	manager, err := downloads.New(ctx, pool, downloads.Config{
		Directory: t.TempDir(),
		Usenet: usenet.Config{Servers: []usenet.Server{{
			ID: "existing", Name: "Existing", Host: "existing.example.com", Port: 563, TLS: true,
			Username: "existing-user", Password: "real-saved-password", Connections: 10, Enabled: true,
		}}},
	})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	sab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("mode") {
		case "queue":
			_, _ = w.Write([]byte(`{"queue":{"slots":[]}}`))
		default:
			_, _ = w.Write([]byte(`{"config":{"servers":[
				{"name":"fresh.example.com","host":"fresh.example.com","port":563,"username":"fresh-user","password":"**********","connections":8,"ssl":1,"enable":1,"priority":0},
				{"name":"existing.example.com","host":"existing.example.com","port":563,"username":"existing-user","password":"**********","connections":10,"ssl":1,"enable":1,"priority":1}
			]}}`))
		}
	}))
	t.Cleanup(sab.Close)

	env := &migrationEnv{pool: pool, manager: manager}
	env.service, env.handler = newTestService(t, env, Options{})
	connections := []Connection{{App: AppSABnzbd, URL: sab.URL, APIKey: sabKey}}

	view, err := env.service.Preview(ctx, connections)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(view.Warnings) != 1 || !strings.Contains(view.Warnings[0], "Settings → Connections") {
		t.Fatalf("expected one SABnzbd masked-password warning, got %+v", view.Warnings)
	}

	result, err := env.service.Apply(ctx, view.ID, ApplyInput{Providers: true})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if result.Status != statusApplied || result.Totals.Failed != 0 {
		t.Fatalf("apply result = %+v, failures = %+v", result.Totals, result.Failures)
	}
	if item := itemFor(t, env, view.ID, itemUsenet, "sabnzbd:1"); item.Status != itemDone ||
		item.Message != "SABnzbd news server fresh.example.com added disabled — SABnzbd hides passwords in its API; enter the password and enable it in Settings → Connections" {
		t.Fatalf("fresh SABnzbd item = %+v", item)
	}
	if item := itemFor(t, env, view.ID, itemUsenet, "sabnzbd:2"); item.Status != itemDone ||
		item.Message != "SABnzbd news server existing.example.com was already configured; SABnzbd hides passwords so the saved password was kept" {
		t.Fatalf("existing SABnzbd item = %+v", item)
	}

	servers := manager.Config().Usenet.Servers
	if len(servers) != 2 {
		t.Fatalf("saved servers = %+v", servers)
	}
	if servers[0].Host != "existing.example.com" || servers[0].Password != "real-saved-password" || !servers[0].Enabled {
		t.Fatalf("existing server must keep saved password and enabled state: %+v", servers[0])
	}
	if servers[1].Host != "fresh.example.com" || servers[1].Password != "" || servers[1].Enabled || servers[1].Username != "fresh-user" || servers[1].Connections != 8 || !servers[1].TLS {
		t.Fatalf("fresh server must be added disabled with empty password: %+v", servers[1])
	}
}

func TestMaskedProviderCredentialsSupplyAndCleanup(t *testing.T) {
	ctx := context.Background()
	pool := migrationSchema(t)
	// Seed previously polluted masked secrets directly in settings to verify migration repairs them.
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (id, indexers, servers, updated_at) VALUES (1, ?1, ?2, ?3)`,
		`[{"id":"old-idx","name":"Polluted","url":"https://polluted.example/api","apiKey":"********","enabled":true}]`,
		`[{"id":"old-srv","name":"Polluted","host":"polluted.example.com","port":563,"tls":true,"username":"polluted-user","password":"**********","connections":8,"enabled":true}]`,
		time.Now().UTC(),
	); err != nil {
		t.Fatalf("seed polluted settings: %v", err)
	}

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/system/status":
			_, _ = w.Write([]byte(`{"appName":"Prowlarr","version":"2.3.5.5327"}`))
		case "/api/v1/indexer":
			_, _ = w.Write([]byte(`[
				{"id":1,"name":"NZBGeek","enable":true,"protocol":"usenet","priority":1,"fields":[
					{"name":"baseUrl","value":"https://api.nzbgeek.info"},{"name":"apiPath","value":"/api"},{"name":"apiKey","value":"********"}]},
				{"id":2,"name":"Polluted","enable":true,"protocol":"usenet","priority":2,"fields":[
					{"name":"baseUrl","value":"https://polluted.example"},{"name":"apiPath","value":"/api"},{"name":"apiKey","value":"********"}]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(prowlarr.Close)

	sab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("mode") == "queue" {
			_, _ = w.Write([]byte(`{"queue":{"slots":[]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"config":{"servers":[
			{"name":"frugal.example.com","host":"frugal.example.com","port":563,"username":"frugal-user","password":"**********","connections":20,"ssl":1,"enable":1,"priority":0},
			{"name":"polluted.example.com","host":"polluted.example.com","port":563,"username":"polluted-user","password":"**********","connections":8,"ssl":1,"enable":1,"priority":1}]}}`))
	}))
	t.Cleanup(sab.Close)

	env := &migrationEnv{pool: pool, manager: manager}
	env.service, env.handler = newTestService(t, env, Options{})
	connections := []Connection{
		{App: AppProwlarr, URL: prowlarr.URL, APIKey: prowlarrKey},
		{App: AppSABnzbd, URL: sab.URL, APIKey: sabKey},
	}

	view, err := env.service.Preview(ctx, connections)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(view.Indexers) != 2 || !view.Indexers[0].APIKeyMasked || view.Indexers[0].APIKeySet {
		t.Fatalf("masked indexer preview = %+v", view.Indexers)
	}
	// Masked placeholder overrides must be rejected.
	if _, err := env.service.Apply(ctx, view.ID, ApplyInput{Providers: true, IndexerKeys: map[string]string{"prowlarr:1": "********"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for masked indexer override, got %v", err)
	}
	if _, err := env.service.Apply(ctx, view.ID, ApplyInput{Providers: true, UsenetCredentials: map[string]UsenetCredential{"sabnzbd:1": {Password: "**********"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for masked usenet override, got %v", err)
	}

	result, err := env.service.Apply(ctx, view.ID, ApplyInput{
		Providers: true,
		IndexerKeys: map[string]string{
			"prowlarr:1": "real-nzbgeek-key",
		},
		UsenetCredentials: map[string]UsenetCredential{
			"sabnzbd:1": {Password: "real-frugal-pass"},
		},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if result.Status != statusApplied || result.Totals.Failed != 0 {
		t.Fatalf("apply result = %+v, failures = %+v", result.Totals, result.Failures)
	}

	cfg := manager.Config()
	if len(cfg.Indexers) != 2 {
		t.Fatalf("saved indexers = %+v", cfg.Indexers)
	}
	// Polluted indexer left blank must be cleared and disabled; supplied NZBGeek must be enabled with the real key.
	if cfg.Indexers[0].APIKey != "" || cfg.Indexers[0].Enabled {
		t.Fatalf("polluted indexer must be cleared and disabled: %+v", cfg.Indexers[0])
	}
	if cfg.Indexers[1].APIKey != "real-nzbgeek-key" || !cfg.Indexers[1].Enabled {
		t.Fatalf("supplied indexer must be enabled with real key: %+v", cfg.Indexers[1])
	}
	if len(cfg.Usenet.Servers) != 2 {
		t.Fatalf("saved servers = %+v", cfg.Usenet.Servers)
	}
	if cfg.Usenet.Servers[0].Password != "" || cfg.Usenet.Servers[0].Enabled {
		t.Fatalf("polluted server must be cleared and disabled: %+v", cfg.Usenet.Servers[0])
	}
	if cfg.Usenet.Servers[1].Password != "real-frugal-pass" || !cfg.Usenet.Servers[1].Enabled {
		t.Fatalf("supplied server must be enabled with real password: %+v", cfg.Usenet.Servers[1])
	}

	// Supplied secrets must never be persisted into the stored plan JSON.
	var stored string
	if err := pool.QueryRow(ctx, `SELECT data FROM migration_plans WHERE id = ?1`, view.ID).Scan(&stored); err != nil {
		t.Fatalf("read stored plan: %v", err)
	}
	if strings.Contains(stored, "real-nzbgeek-key") || strings.Contains(stored, "real-frugal-pass") {
		t.Fatalf("stored plan leaks supplied provider credentials: %s", stored)
	}
}

func TestEnsureRootReplacesUnusedDefaultAndKeepsInUseDefault(t *testing.T) {
	ctx := context.Background()
	pool := migrationSchema(t)
	dir := t.TempDir()
	manager, err := downloads.New(ctx, pool, downloads.Config{Directory: dir})
	if err != nil {
		t.Fatalf("downloads.New: %v", err)
	}
	t.Cleanup(manager.Close)
	movieSvc, err := movies.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("movies.New: %v", err)
	}
	t.Cleanup(movieSvc.Close)
	tvSvc, err := tv.New(ctx, pool, manager, movieSvc.Store)
	if err != nil {
		t.Fatalf("tv.New: %v", err)
	}
	t.Cleanup(tvSvc.Close)
	musicSvc, err := music.New(ctx, pool, manager)
	if err != nil {
		t.Fatalf("music.New: %v", err)
	}
	t.Cleanup(musicSvc.Close)
	svc, err := New(ctx, pool, Options{Movies: movieSvc, TV: tvSvc, Music: musicSvc, Downloads: manager})
	if err != nil {
		t.Fatalf("migration.New: %v", err)
	}
	t.Cleanup(svc.Close)

	// Fresh install: first migrated root replaces the unused built-in default; a second migrated root appends after it.
	migratedMovies := filepath.Join(t.TempDir(), "movies")
	migratedMovies4K := filepath.Join(t.TempDir(), "movies-4k")
	migratedTV := filepath.Join(t.TempDir(), "tv")
	migratedMusic := filepath.Join(t.TempDir(), "music")
	for _, p := range []string{migratedMovies, migratedMovies4K, migratedTV, migratedMusic} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	firstMovieID, err := svc.ensureRoot(ctx, MediaMovies, migratedMovies)
	if err != nil {
		t.Fatalf("ensureRoot movies: %v", err)
	}
	secondMovieID, err := svc.ensureRoot(ctx, MediaMovies, migratedMovies4K)
	if err != nil {
		t.Fatalf("ensureRoot movies 4k: %v", err)
	}
	movieCfg, err := movieSvc.Store.Config(ctx)
	if err != nil {
		t.Fatalf("movie config: %v", err)
	}
	if len(movieCfg.RootFolders) != 2 || movieCfg.RootFolders[0].ID != firstMovieID || movieCfg.RootFolders[0].Path != migratedMovies || movieCfg.RootFolders[1].ID != secondMovieID {
		t.Fatalf("movie RootFolders = %+v, want [%s %s]", movieCfg.RootFolders, migratedMovies, migratedMovies4K)
	}

	tvID, err := svc.ensureRoot(ctx, MediaTV, migratedTV)
	if err != nil {
		t.Fatalf("ensureRoot tv: %v", err)
	}
	tvCfg, err := tvSvc.Config(ctx)
	if err != nil {
		t.Fatalf("tv config: %v", err)
	}
	if len(tvCfg.RootFolders) != 1 || tvCfg.RootFolders[0].ID != tvID || tvCfg.RootFolders[0].Path != migratedTV {
		t.Fatalf("tv RootFolders = %+v, want [%s]", tvCfg.RootFolders, migratedTV)
	}

	musicID, err := svc.ensureRoot(ctx, MediaMusic, migratedMusic)
	if err != nil {
		t.Fatalf("ensureRoot music: %v", err)
	}
	musicCfg, err := musicSvc.ConfigView(ctx)
	if err != nil {
		t.Fatalf("music config: %v", err)
	}
	if len(musicCfg.RootFolders) != 1 || musicCfg.RootFolders[0].ID != musicID || musicCfg.RootFolders[0].Path != migratedMusic {
		t.Fatalf("music RootFolders = %+v, want [%s]", musicCfg.RootFolders, migratedMusic)
	}

	// If an existing item already uses the built-in default root, keep it and append the migrated root instead of failing.
	pool2 := migrationSchema(t)
	dir2 := t.TempDir()
	manager2, err := downloads.New(ctx, pool2, downloads.Config{Directory: dir2})
	if err != nil {
		t.Fatalf("downloads.New 2: %v", err)
	}
	t.Cleanup(manager2.Close)
	movieSvc2, err := movies.New(ctx, pool2, manager2)
	if err != nil {
		t.Fatalf("movies.New 2: %v", err)
	}
	t.Cleanup(movieSvc2.Close)
	if _, err := movieSvc2.Store.Save(ctx, movies.Movie{
		ID: "existing-movie", ProfileID: "any", RootID: "movies", Monitored: true,
		Metadata: metadata.Title{IMDbID: "tt0133093", Title: "The Matrix", Year: 1999},
	}); err != nil {
		t.Fatalf("seed existing movie: %v", err)
	}
	svc2, err := New(ctx, pool2, Options{Movies: movieSvc2, Downloads: manager2})
	if err != nil {
		t.Fatalf("migration.New 2: %v", err)
	}
	t.Cleanup(svc2.Close)
	if _, err := svc2.ensureRoot(ctx, MediaMovies, migratedMovies); err != nil {
		t.Fatalf("ensureRoot with in-use default: %v", err)
	}
	movieCfg2, err := movieSvc2.Store.Config(ctx)
	if err != nil {
		t.Fatalf("movie config 2: %v", err)
	}
	if len(movieCfg2.RootFolders) != 2 || movieCfg2.RootFolders[0].ID != "movies" || movieCfg2.RootFolders[1].Path != migratedMovies {
		t.Fatalf("movie RootFolders with in-use default = %+v", movieCfg2.RootFolders)
	}
}

func assertNoSecrets(t *testing.T, raw []byte) {
	t.Helper()
	body := string(raw)
	for _, secret := range []string{
		radarrKey, sonarrKey, lidarrKey, prowlarrKey, bazarrKey, sabKey, nzbgetKey, jellyfinKey,
		sabUser, sabPassword, subtitleUser, subtitlePass, transmissionKey,
		`"apiKey"`, `"password"`, `"api_key"`,
	} {
		if strings.Contains(body, secret) {
			t.Fatalf("response leaks %q: %s", secret, body)
		}
	}
}
