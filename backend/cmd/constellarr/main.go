package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/IvanPopov200/Constellarr/backend/internal/api"
	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
	"github.com/IvanPopov200/Constellarr/backend/internal/cloud"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/migration"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/subtitles"
	"github.com/IvanPopov200/Constellarr/backend/internal/torrents"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

const updateRestartExitCode = 75

var errUpdateRestart = errors.New("restart for installed update")

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Println(operations.Version)
		return
	}
	if err := run(); err != nil {
		if errors.Is(err, errUpdateRestart) {
			slog.Info("restarting constellarr for installed update")
			os.Exit(updateRestartExitCode)
		}
		slog.Error("constellarr failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if os.Getenv("DATABASE_URL") != "" || os.Getenv("POSTGRES_PASSWORD") != "" || os.Getenv("LEGACY_POSTGRES_CONFIG") != "" {
		return errors.New("PostgreSQL configuration detected: convert the existing installation using docs/sqlite-migration.md, then remove the legacy PostgreSQL settings before starting")
	}
	databasePath := os.Getenv("DATABASE_PATH")
	if databasePath == "" {
		databasePath = filepath.Join("config", "constellarr.db")
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	logStore := setupLogging(databasePath)
	defer logStore.Close()
	shutdown, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		restart, err := runServer(shutdown, addr, databasePath, logStore)
		if err != nil || !restart || shutdown.Err() != nil {
			return err
		}
		slog.Info("restarting services after database maintenance")
	}
}

func setupLogging(databasePath string) *applog.Store {
	level := slog.LevelInfo
	invalidLevel := ""
	if raw := os.Getenv("LOG_LEVEL"); raw != "" {
		if parsed, ok := applog.ParseLevel(raw); ok {
			level = parsed
		} else {
			invalidLevel = raw
		}
	}
	logDir := os.Getenv("LOG_DIR")
	if logDir == "" {
		logDir = filepath.Join(filepath.Dir(databasePath), "logs")
	}
	store, err := applog.Open(applog.Options{Dir: logDir, Level: level})
	if err != nil {
		fallback, _ := applog.Open(applog.Options{Level: level})
		slog.SetDefault(fallback.Logger())
		slog.Warn("file logging unavailable; logging to stderr only", "dir", logDir, "error", err)
		return fallback
	}
	slog.SetDefault(store.Logger())
	if invalidLevel != "" {
		slog.Warn("ignoring unrecognized LOG_LEVEL", "value", invalidLevel)
	}
	return store
}

func runServer(shutdown context.Context, addr, databasePath string, logStore *applog.Store) (restart bool, err error) {
	settings, err := downloads.FromEnv()
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(databasePath), 0700); err != nil {
		return false, fmt.Errorf("create database directory: %w", err)
	}
	pool, err := db.Open(shutdown, databasePath)
	if err != nil {
		return false, fmt.Errorf("open SQLite database: %w", err)
	}
	workersCtx, cancelWorkers := context.WithCancel(shutdown)
	automation := newAutomation(cancelWorkers)
	var ops *operations.Service
	opsStop := func() error {
		if ops != nil {
			ops.Close()
		}
		return nil
	}
	poolStop := func() error {
		pool.Close()
		return nil
	}
	// One bounded cleanup runs every close; any failure forbids an in-process restart.
	defer func() {
		restart, err = runCleanup(restart, err,
			cleanupStep{"operations service", opsStop, opsCloseTimeout},
			cleanupStep{"automation workers", automation.stop, workerDrainTimeout},
			cleanupStep{"SQLite database", poolStop, poolCloseTimeout},
		)
	}()
	manager, err := downloads.New(workersCtx, pool, settings)
	if err != nil {
		return false, err
	}
	slog.Info("database schema ready", "version", manager.Schema.Version, "applied", manager.Schema.Applied)
	automation.add(manager.Close)
	movieLibrary, err := movies.New(workersCtx, pool, manager)
	if err != nil {
		return false, err
	}
	automation.add(movieLibrary.Close)
	hosted, err := cloud.New(workersCtx, pool, operations.Version)
	if err != nil {
		return false, err
	}
	movieLibrary.Store.Cloud = hosted
	tvLibrary, err := tv.New(workersCtx, pool, manager, movieLibrary.Store)
	if err != nil {
		return false, err
	}
	automation.add(tvLibrary.Close)
	musicLibrary, err := music.New(workersCtx, pool, manager)
	if err != nil {
		return false, err
	}
	musicLibrary.Shared = movieLibrary.Store
	automation.add(musicLibrary.Close)
	transfers, err := torrents.New(workersCtx, pool, torrents.Options{Directory: settings.Directory, Policy: manager.Policy(), OnImportReady: manager.NotifyFinished})
	if err != nil {
		return false, err
	}
	automation.add(transfers.Close)
	manager.SetTorrents(torrentSource{service: transfers})
	access, err := auth.New(workersCtx, pool,
		auth.WithJellyfin(func(ctx context.Context) (string, string, string, error) {
			cfg, err := movieLibrary.Store.Config(ctx)
			return cfg.JellyfinURL, cfg.JellyfinAPIKey, movies.JellyfinPublicBase(cfg), err
		}),
		auth.WithJellyfinSaver(func(ctx context.Context, url, apiKey, publicURL string) error {
			cfg, err := movieLibrary.Store.Config(ctx)
			if err != nil {
				return err
			}
			cfg.JellyfinURL = url
			cfg.JellyfinAPIKey = apiKey
			cfg.JellyfinPublicURL = publicURL
			_, err = movieLibrary.SetConfig(ctx, cfg)
			return err
		}),
	)
	if err != nil {
		return false, err
	}
	movieLibrary.SetJellyfinObserver(func(ctx context.Context) {
		_ = operations.TrackJob("jellyfin-users", func() error { return access.SyncJellyfin(ctx) })
	})
	automation.add(access.Close)
	requests, err := discovery.New(workersCtx, pool, movieLibrary, tvLibrary, discovery.Options{
		Music:    musicSource{service: musicLibrary},
		UserName: access.DisplayName,
		Notify: func(ctx context.Context, request discovery.Request) {
			if ops != nil && request.Delivery.Phase == discovery.PhaseFailed {
				if err := ops.RecordRequestFailure(ctx, request.Delivery.Message); err != nil {
					slog.Warn("record request failure", "error", err)
				}
			}
		},
		Can: func(r *http.Request, permission string) bool {
			principal, _ := auth.FromContext(r.Context())
			return principal.Can(permission)
		},
		Actor: func(r *http.Request) (string, bool) {
			principal, _ := auth.FromContext(r.Context())
			return principal.UserID, principal.Can(auth.PermRequestsApprove)
		},
	})
	if err != nil {
		return false, err
	}
	automation.add(requests.Close)
	captions, err := subtitles.New(workersCtx, pool, subtitles.Options{
		Movies: movieLibrary, TV: tvLibrary, Translator: sharedTranslator{service: requests.AI},
	})
	if err != nil {
		return false, err
	}
	automation.add(captions.Close)
	movieLibrary.SetLibraryObserver(captions)
	tvLibrary.SetLibraryObserver(captions)
	migrator, err := migration.New(workersCtx, pool, migration.Options{
		Movies: movieLibrary, TV: tvLibrary, Music: musicLibrary,
		Subtitles: captions, Torrents: transfers, Downloads: manager,
	})
	if err != nil {
		return false, err
	}
	automation.add(migrator.Close)
	gate := automation.gate
	reload := make(chan struct{}, 1)
	updateRestart := make(chan struct{}, 1)
	ops, err = operations.New(shutdown, pool, operations.Options{
		DataDir: settings.Directory, AllowLiveRestore: true,
		AutoRestart: true, DownloadSpace: manager.SpaceStatus,
		Logs:        logStore,
		ReleasesURL: os.Getenv("CONSTELLARR_RELEASES_URL"),
		AppDir:      os.Getenv("CONSTELLARR_APP_DIR"),
		Quiesce:     automation.quiesce,
		Resume: func(context.Context) error {
			select {
			case reload <- struct{}{}:
			default:
			}
			return nil
		},
		RequestProcessRestart: func() {
			select {
			case updateRestart <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		return false, err
	}
	ops.RegisterJobs(
		operations.Job{Name: "cloud", Title: "Sync Cloud", Interval: cloud.Interval,
			Detail: "Retries Cloud preference changes and sends opted-in reports.", Run: hosted.Sync},
		operations.Job{Name: "movies", Title: "Movie automation", Interval: movies.AutomationInterval, Skip: []error{movies.ErrConflict},
			Detail: "Imports finished downloads, syncs RSS and watchlists, searches for wanted movies and refreshes metadata.",
			Run:    func(ctx context.Context) error { _, err := movieLibrary.Sync(ctx, true); return err }},
		operations.Job{Name: "tv", Title: "TV automation", Interval: tv.AutomationInterval, Skip: []error{tv.ErrConflict},
			Detail: "Imports finished downloads, syncs RSS, searches for wanted episodes and refreshes series metadata.",
			Run:    func(ctx context.Context) error { _, err := tvLibrary.Sync(ctx, true); return err }},
		operations.Job{Name: "music", Title: "Music automation", Interval: music.AutomationInterval, Skip: []error{music.ErrConflict},
			Detail: "Imports finished downloads, syncs RSS, searches for wanted albums and refreshes artist metadata.",
			Run:    func(ctx context.Context) error { _, err := musicLibrary.Sync(ctx, true); return err }},
		operations.Job{Name: "requests", Title: "Request tracking", Interval: discovery.SyncInterval, Skip: []error{discovery.ErrConflict},
			Detail: "Hands approved requests to the libraries and follows them until they are available.",
			Run:    func(ctx context.Context) error { _, err := requests.Sync(ctx); return err }},
		operations.Job{Name: "explore", Title: "Explore refresh", Interval: discovery.ExploreRefreshInterval,
			Detail: "Renews TMDB lists for the regions people browse on Explore.",
			Run:    func(ctx context.Context) error { return requests.RefreshExplore(ctx, true) }},
		operations.Job{Name: "tmdb-prune", Title: "TMDB cache cleanup", Interval: discovery.ExploreRefreshInterval,
			Detail: "Removes cached TMDB answers and posters older than six months.", Run: requests.PruneTMDB},
		operations.Job{Name: "subtitles", Title: "Subtitle scan and search", Interval: subtitles.SchedulerInterval, Skip: []error{subtitles.ErrConflict},
			Detail: "Scans the library for missing subtitles and searches providers for wanted ones.",
			Run:    func(ctx context.Context) error { _, err := captions.Scan(ctx); return err }},
		operations.Job{Name: "download-cleanup", Title: "Download cleanup", Interval: downloads.TidyInterval,
			Detail: "Removes finished download workspaces after their retention period.",
			Run:    func(ctx context.Context) error { manager.Sweep(ctx); return nil }},
		operations.Job{Name: "sessions", Title: "Session cleanup", Interval: auth.CleanupInterval,
			Detail: "Removes expired sign-in sessions and API tokens.",
			Run:    func(ctx context.Context) error { access.Cleanup(ctx); return nil }},
		operations.Job{Name: "jellyfin-users", Title: "Jellyfin user sync", Interval: auth.JellyfinSyncInterval,
			Detail: "Mirrors Jellyfin accounts into Constellarr users while Jellyfin is connected.", Run: access.SyncJellyfin},
		operations.Job{Name: "jellyfin-items", Title: "Jellyfin item index", Interval: movies.JellyfinIndexInterval,
			Detail: "Matches Jellyfin movies, series, episodes and music albums to the library for playback and Open in Jellyfin.", Run: movieLibrary.Store.RefreshJellyfinIndex},
		operations.Job{Name: "import-plans", Title: "Import plan cleanup", Interval: migration.PurgeInterval,
			Detail: "Removes expired import plans and the credentials they held.",
			Run:    func(ctx context.Context) error { migrator.Purge(ctx); return nil }},
	)
	// Operations starts first so the workers' first passes are recorded.
	ops.Start(shutdown)
	var cloudWorker sync.WaitGroup
	automation.add(cloudWorker.Wait)
	cloudWorker.Go(func() {
		ticker := time.NewTicker(cloud.Interval)
		defer ticker.Stop()
		for {
			status := hosted.Status()
			if status.Enabled || status.PendingRemoval {
				_ = operations.TrackJob("cloud", func() error { return hosted.Sync(workersCtx) })
			}
			select {
			case <-workersCtx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	for _, start := range []func(context.Context){
		manager.Start, movieLibrary.Start, tvLibrary.Start, musicLibrary.Start,
		transfers.Start, access.Start, requests.Start, captions.Start, migrator.Start,
	} {
		start(workersCtx)
	}
	handler := api.New(pool, api.Services{
		Downloads: manager, Movies: movieLibrary, TV: tvLibrary,
		Modules: []api.Module{access, musicLibrary, transfers, requests, captions, migrator, ops},
		Guard:   access.Middleware, Authenticate: access.Authenticate,
	})
	server := &http.Server{
		Handler: ops.WrapHTTP(gate.wrap(handler)), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	server.RegisterOnShutdown(events.Disconnect)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return false, fmt.Errorf("listen on %s: %w", addr, err)
	}
	defer listener.Close()
	// Confirm any pending update and notify systemd before serving HTTP so no restore can race startup rollback.
	if err := ops.ConfirmNativeUpdate(shutdown, func() error { return notifySystemd("READY=1") }); err != nil {
		return false, err
	}
	slog.Info("constellarr listening",
		"version", operations.Version,
		"addr", listener.Addr().String(),
		"database", databasePath,
		"data_dir", settings.Directory,
		"log_level", applog.LevelName(logStore.Level()),
		"log_file", logStore.FilePath(),
	)
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	return waitForStop(server, serveErr, automation.fatal, reload, updateRestart, shutdown)
}

// notifySystemd sends a readiness datagram to systemd when NOTIFY_SOCKET is configured.
func notifySystemd(state string) error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return nil
	}
	if socket[0] == '@' {
		socket = "\x00" + socket[1:]
	} else if socket[0] != '/' {
		return fmt.Errorf("unsupported NOTIFY_SOCKET %q", socket)
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte(state))
	return err
}

// waitForStop reports whether services should restart; a failed drain ends the process instead.
func waitForStop(server *http.Server, serveErr, fatal <-chan error, reload, updateRestart <-chan struct{}, shutdown context.Context) (bool, error) {
	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return false, nil
		}
		return false, fmt.Errorf("serve HTTP: %w", err)
	case err := <-fatal:
		// Half-closed workers cannot serve again, so stop the server and let Compose restart the process.
		if shutdownErr := shutdownServer(server); shutdownErr != nil {
			slog.Warn("HTTP shutdown after failed drain", "error", shutdownErr)
		}
		return false, err
	case <-reload:
		if err := shutdownServer(server); err != nil {
			return false, err
		}
		return true, nil
	case <-updateRestart:
		if err := shutdownServer(server); err != nil {
			return false, errors.Join(errUpdateRestart, err)
		}
		return false, errUpdateRestart
	case <-shutdown.Done():
		if err := shutdownServer(server); err != nil {
			return false, err
		}
		return false, nil
	}
}
