package tv

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

var (
	ErrNotFound = errors.New("TV record not found")
	ErrInvalid  = errors.New("invalid TV request")
	ErrConflict       = errors.New("TV operation conflicts with current state")
	errFailedProvider = errors.New("the download failed before; retry it with override")
)

type Config struct {
	RootFolders    []movies.RootFolder `json:"rootFolders"`
	FolderTemplate string              `json:"folderTemplate"`
	FileTemplate   string              `json:"fileTemplate"`
	ImportMode     string              `json:"importMode"`
	WriteNFO       bool                `json:"writeNFO"`
	PollMinutes    int                 `json:"pollMinutes"`
	SearchHours    int                 `json:"searchHours"`
	RetryFailed    bool                `json:"retryFailed"`
}

type Series struct {
	ID          string         `json:"id"`
	Metadata    metadata.Title `json:"metadata"`
	Monitored   bool           `json:"monitored"`
	MonitorMode string         `json:"monitorMode"`
	// AutoDownload lets automation search and grab monitored episodes; reads always set it, and an omitted value keeps the saved choice.
	AutoDownload  *bool      `json:"autoDownload"`
	ProfileID     string     `json:"profileId"`
	// SubtitleProfileID picks the subtitle languages of every episode, later imports included: empty follows the default and movies.NoSubtitles turns subtitles off. Reads always set it; an omitted value keeps the saved choice.
	SubtitleProfileID *string `json:"subtitleProfileId"`
	RootID        string     `json:"rootId"`
	Tags          []string   `json:"tags"`
	AddedAt       time.Time  `json:"addedAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	LastRefreshAt *time.Time `json:"lastRefreshAt"`
	Error         string     `json:"error"`
	Episodes      []Episode  `json:"episodes,omitzero"`
	Status        string     `json:"status"`
	Downloaded    int        `json:"downloaded"`
	Total         int        `json:"total"`
	Wanted        int        `json:"wanted"`
	// WantedMissing counts wanted episodes without a usable file, including monitored specials, so wanted - wantedMissing is the upgrade count.
	WantedMissing int `json:"wantedMissing"`
	// Missing counts aired regular-season episodes without a usable file, monitored or not.
	Missing int `json:"missing"`
	// MonitoredSeasons are seasons approved through requests: all their episodes are monitored in addition to MonitorMode, including ones that load later.
	MonitoredSeasons []int `json:"monitoredSeasons,omitempty"`
}

// Complete reports whether every aired regular-season episode of a once fully loaded episode list has a file.
func (series Series) Complete() bool {
	return series.Downloaded > 0 && series.Missing == 0 && series.LastRefreshAt != nil
}

type Episode struct {
	ID           string        `json:"id"`
	SeriesID     string        `json:"seriesId"`
	IMDbID       string        `json:"imdbId"`
	Title        string        `json:"title"`
	Season       int           `json:"season"`
	Number       int           `json:"number"`
	AirDate      string        `json:"airDate"`
	AirsAt       string        `json:"airsAt,omitempty"`
	Rating       *float64      `json:"rating"`
	TVmazeID     int           `json:"tvmazeId,omitempty"`
	Manual       bool          `json:"manual,omitempty"` // added by hand or by explicit import numbering, until metadata lists it
	Monitored    bool          `json:"monitored"`
	Files        []movies.File `json:"files"`
	LastSearchAt *time.Time    `json:"lastSearchAt"`
	Error        string        `json:"error"`
	Status       string        `json:"status"`
}

type AddInput struct {
	IMDbID      string         `json:"imdbId"`
	Metadata    metadata.Title `json:"metadata"`
	Monitored   bool           `json:"monitored"`
	MonitorMode string         `json:"monitorMode"`
	// AutoDownload omitted downloads automatically, as series always did before the choice existed.
	AutoDownload      *bool    `json:"autoDownload"`
	ProfileID         string   `json:"profileId"`
	SubtitleProfileID string   `json:"subtitleProfileId"`
	RootID            string   `json:"rootId"`
	Tags              []string `json:"tags"`
}

type BulkInput struct {
	IDs         []string  `json:"ids"`
	Monitored   *bool     `json:"monitored"`
	MonitorMode *string   `json:"monitorMode"`
	ProfileID   *string   `json:"profileId"`
	RootID      *string   `json:"rootId"`
	Tags        *[]string `json:"tags"`
}

type MonitorInput struct {
	Season     *int     `json:"season"`
	EpisodeIDs []string `json:"episodeIds"`
	Monitored  bool     `json:"monitored"`
}

type Target struct {
	Season  int `json:"season"`
	Episode int `json:"episode"`
}

type GrabInput struct {
	Target
	ReleaseID string `json:"releaseId"`
	Override  bool   `json:"override"`
	// Automatic grabs come from automation and stop if the series was set to manual downloads meanwhile.
	Automatic bool `json:"-"`
	// FromSearch grabs came from a targeted search, so a release missing from the re-check is not looked up in the RSS feed.
	FromSearch bool `json:"-"`
	// Found is the release a search just returned, so the grab skips searching the indexers again.
	Found *indexer.Release `json:"-"`
}

type Acquisition struct {
	SeriesID   string           `json:"seriesId"`
	EpisodeIDs []string         `json:"episodeIds"`
	JobID      string           `json:"jobId"`
	ReleaseID  string           `json:"releaseId"`
	Title      string           `json:"title"`
	Decision   quality.Decision `json:"decision"`
	Override   bool             `json:"override"`
	Status     string           `json:"status"`
	Error      string           `json:"error"`
}

type Release struct {
	indexer.Release
	Decision    quality.Decision `json:"decision"`
	Overridable bool             `json:"overridable"`
	EpisodeIDs  []string         `json:"episodeIds"`
	Pack        bool             `json:"pack"`
}

type History struct {
	ID        int64     `json:"id"`
	SeriesID  string    `json:"seriesId"`
	EpisodeID string    `json:"episodeId"`
	Type      string    `json:"type"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

type CalendarEntry struct {
	SeriesID     string `json:"seriesId"`
	SeriesIMDbID string `json:"seriesIMDbId"`
	SeriesTitle  string `json:"seriesTitle"`
	Poster       string `json:"poster"`
	Episode
}

type Candidate struct {
	Path            string `json:"path"`
	Size            int64  `json:"size"`
	Title           string `json:"title"`
	Year            int    `json:"year"`
	IMDbID          string `json:"imdbId"`
	Quality         string `json:"quality"`
	Season          int    `json:"season"`
	Episodes        []int  `json:"episodes"`
	AirDate         string `json:"airDate"`
	MatchedSeriesID string `json:"matchedSeriesId,omitempty"`
	InLibrary       bool   `json:"inLibrary,omitempty"`
	Error           string `json:"error,omitempty"`
}

type ImportInput struct {
	RootID   string `json:"rootId"`
	Path     string `json:"path"`
	SeriesID string `json:"seriesId"`
	Season   int    `json:"season"`
	Episodes []int  `json:"episodes"`
}

type Service struct {
	Store     *Store
	Shared    *movies.Store
	Downloads *downloads.Manager
	pool      *db.Pool
	tvmaze    *metadata.TVmaze
	syncMu    sync.Mutex
	startOnce sync.Once
	cancel    context.CancelFunc
	workers   sync.WaitGroup
	wake      chan struct{}
	observer  movies.LibraryObserver
}

// SetLibraryObserver must be called before Start.
func (s *Service) SetLibraryObserver(observer movies.LibraryObserver) {
	s.observer = observer
}
