package movies

import (
	"errors"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/cloud"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

var (
	ErrNotFound = errors.New("movie not found")
	ErrInvalid  = errors.New("invalid movie request")
	ErrConflict = errors.New("movie operation conflicts with current state")
)

type RootFolder struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type Config struct {
	cloud               *cloud.Service
	RootFolders         []RootFolder `json:"rootFolders"`
	FolderTemplate      string       `json:"folderTemplate"`
	FileTemplate        string       `json:"fileTemplate"`
	ImportMode          string       `json:"importMode"`
	WriteNFO            bool         `json:"writeNFO"`
	PollMinutes         int          `json:"pollMinutes"`
	SearchHours         int          `json:"searchHours"`
	MinimumAvailability string       `json:"minimumAvailability"`
	ReleaseRegion       string       `json:"releaseRegion"`
	RetryFailed         bool         `json:"retryFailed"`
	MetadataURL           string       `json:"metadataURL"`
	MetadataAPIKey        string       `json:"metadataAPIKey,omitempty"`
	MetadataKeyConfigured bool         `json:"metadataKeyConfigured"`
	MetadataConfigured    bool         `json:"metadataConfigured"`
	MetadataPausedUntil *time.Time   `json:"metadataPausedUntil,omitempty"`
	TMDBAPIKey          string       `json:"tmdbAPIKey,omitempty"`
	ClearTMDBKey        bool         `json:"clearTMDBKey,omitempty"`
	TMDBKeyConfigured   bool         `json:"tmdbKeyConfigured"`
	TMDBConfigured      bool         `json:"tmdbConfigured"`
	JellyfinURL         string       `json:"jellyfinURL"`
	JellyfinAPIKey      string       `json:"jellyfinAPIKey,omitempty"`
	JellyfinConfigured  bool         `json:"jellyfinConfigured"`
	JellyfinPublicURL   string       `json:"jellyfinPublicURL"`
	WebhookURL          string       `json:"webhookURL"`
}

type File struct {
	RootID     string    `json:"rootId"`
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	Quality    string    `json:"quality"`
	Score      int       `json:"score"`
	ImportedAt time.Time `json:"importedAt"`
	Missing    bool      `json:"missing,omitempty"`
}

type Movie struct {
	ID           string                `json:"id"`
	Metadata     metadata.Title        `json:"metadata"`
	ReleaseDates metadata.ReleaseDates `json:"releaseDates,omitzero"`
	Monitored    bool                  `json:"monitored"`
	AutoDownload bool           `json:"autoDownload"`
	ProfileID    string         `json:"profileId"`
	// SubtitleProfileID picks the subtitle language profile; empty follows the default and NoSubtitles turns subtitles off.
	SubtitleProfileID string    `json:"subtitleProfileId"`
	RootID       string         `json:"rootId"`
	Tags         []string       `json:"tags"`
	Collection   string         `json:"collection"`
	Files        []File         `json:"files"`
	Status       string         `json:"status"`
	AddedAt      time.Time      `json:"addedAt"`
	UpdatedAt    time.Time      `json:"updatedAt"`
	LastSearchAt *time.Time     `json:"lastSearchAt"`
	Error        string         `json:"error"`
	// JobID names the download behind a running, paused, or failed state, for queue actions.
	JobID       string `json:"jobId,omitempty"`
	JobProtocol string `json:"jobProtocol,omitempty"`
	// Progress is the running transfer's completed percentage, absent while queued or processing.
	Progress *int `json:"progress,omitempty"`
	// Step and StepPercent mirror the download's work beyond fetching, such as verifying or importing.
	Step        string `json:"step,omitempty"`
	StepPercent *int   `json:"stepPercent,omitempty"`
}

type History struct {
	ID        int64     `json:"id"`
	MovieID   string    `json:"movieId"`
	Type      string    `json:"type"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

type Acquisition struct {
	MovieID   string           `json:"movieId"`
	JobID     string           `json:"jobId"`
	ReleaseID string           `json:"releaseId"`
	Title     string           `json:"title"`
	Decision  quality.Decision `json:"decision"`
	Override  bool             `json:"override,omitempty"`
	Status    string           `json:"status"`
	Error     string           `json:"error"`
}

type Watchlist struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	URL           string     `json:"url"`
	IMDbIDs       []string   `json:"imdbIds"`
	Monitor       bool       `json:"monitor"`
	AutoDownload  bool       `json:"autoDownload"`
	ProfileID     string     `json:"profileId"`
	RootID        string     `json:"rootId"`
	IntervalHours int        `json:"intervalHours"`
	LastSyncAt    *time.Time `json:"lastSyncAt"`
	Error         string     `json:"error"`
}

// WatchlistInput lets a client that predates autoDownload omit it, keeping Monitor's old meaning of downloading.
type WatchlistInput struct {
	Watchlist
	AutoDownload *bool `json:"autoDownload"`
}

func (input WatchlistInput) List() Watchlist {
	list := input.Watchlist
	list.AutoDownload = list.Monitor
	if input.AutoDownload != nil {
		list.AutoDownload = *input.AutoDownload
	}
	return list
}

type AddInput struct {
	IMDbID    string         `json:"imdbId"`
	Metadata  metadata.Title `json:"metadata"`
	Monitored bool           `json:"monitored"`
	// AutoDownload omitted follows Monitored, which is what monitoring meant before the two were separate.
	AutoDownload      *bool    `json:"autoDownload"`
	ProfileID         string   `json:"profileId"`
	SubtitleProfileID string   `json:"subtitleProfileId"`
	RootID            string   `json:"rootId"`
	Tags              []string `json:"tags"`
	Collection        string   `json:"collection"`
}

// UpdateInput takes a whole movie; an omitted autoDownload or subtitleProfileId keeps the saved choice for clients that predate it.
type UpdateInput struct {
	Movie
	AutoDownload      *bool   `json:"autoDownload"`
	SubtitleProfileID *string `json:"subtitleProfileId"`
}

type BulkInput struct {
	IDs               []string  `json:"ids"`
	Monitored         *bool     `json:"monitored"`
	AutoDownload      *bool     `json:"autoDownload"`
	ProfileID         *string   `json:"profileId"`
	SubtitleProfileID *string   `json:"subtitleProfileId"`
	RootID            *string   `json:"rootId"`
	Tags              *[]string `json:"tags"`
	Collection        *string   `json:"collection"`
}

type ImportInput struct {
	RootID  string `json:"rootId"`
	Path    string `json:"path"`
	MovieID string `json:"movieId"`
	IMDbID  string `json:"imdbId"`
}

type RenameFile struct {
	From string `json:"from"`
	To   string `json:"to"`
}
type RenameResult struct {
	Files   []RenameFile `json:"files"`
	Applied bool         `json:"applied"`
}
type SyncResult struct {
	Searched int `json:"searched"`
	Queued   int `json:"queued"`
	Imported int `json:"imported"`
}
type TestResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}
type ConnectionTests struct {
	Metadata TestResult `json:"metadata"`
	TMDB     TestResult `json:"tmdb"`
	Jellyfin TestResult `json:"jellyfin"`
}
