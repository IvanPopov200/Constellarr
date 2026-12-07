package operations

import (
	"cmp"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"
)

// Version, Commit, BuildDate and Install are stamped at build time with -ldflags -X; local builds fall back to Go's VCS stamp.
var (
	Version   = "dev"
	Commit    = ""
	BuildDate = ""
	// Install names how a release build is distributed and updated: docker for published images, native for release archives.
	Install = ""
)

type aboutView struct {
	Version       string     `json:"version"`
	Commit        string     `json:"commit,omitempty"`
	BuildDate     string     `json:"buildDate,omitempty"`
	GoVersion     string     `json:"goVersion"`
	OS            string     `json:"os"`
	Arch          string     `json:"arch"`
	Docker        bool       `json:"docker"`
	StartedAt     time.Time  `json:"startedAt"`
	UptimeSeconds int64      `json:"uptimeSeconds"`
	DatabasePath  string     `json:"databasePath"`
	DatabaseBytes int64      `json:"databaseBytes"`
	SQLiteVersion string     `json:"sqliteVersion"`
	SchemaVersion int        `json:"schemaVersion"`
	LastBackupAt  *time.Time `json:"lastBackupAt,omitempty"`
	DataDir       string     `json:"dataDir"`
	ConfigDir     string     `json:"configDir"`
}

func buildStamp() (commit, date string) {
	commit, date = Commit, BuildDate
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				commit = cmp.Or(commit, setting.Value)
			case "vcs.time":
				date = cmp.Or(date, setting.Value)
			}
		}
	}
	return commit, date
}

func inContainer() bool {
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	return false
}

func (s *Service) about(ctx context.Context) aboutView {
	commit, date := buildStamp()
	view := aboutView{
		Version: Version, Commit: commit, BuildDate: date, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		Docker: inContainer(), StartedAt: s.metrics.startedAt, UptimeSeconds: int64(time.Since(s.metrics.startedAt).Seconds()),
		DatabasePath: s.databasePath, DataDir: s.dataDir, ConfigDir: filepath.Dir(s.databasePath),
	}
	for _, suffix := range []string{"", "-wal"} {
		if info, err := os.Stat(s.databasePath + suffix); err == nil {
			view.DatabaseBytes += info.Size()
		}
	}
	_ = s.pool.QueryRow(ctx, `SELECT sqlite_version()`).Scan(&view.SQLiteVersion)
	view.SchemaVersion, _ = s.schemaVersion(ctx)
	if backups, err := s.ListBackups(ctx); err == nil && len(backups) > 0 {
		view.LastBackupAt = &backups[0].CreatedAt
	}
	return view
}

func (s *Service) handleAbout(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.about(r.Context()))
}
