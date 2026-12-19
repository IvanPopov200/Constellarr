package discovery

import (
	"context"
	"errors"
	"net/http"
	"time"
)

var (
	ErrNotFound        = errors.New("request not found")
	ErrInvalid         = errors.New("invalid request")
	ErrConflict        = errors.New("request operation conflicts with current state")
	ErrForbidden       = errors.New("not permitted")
	ErrUnauthenticated = errors.New("authentication required")
	ErrNotConfigured   = errors.New("discovery: a required service is not configured")
	ErrUpstream        = errors.New("discovery: an upstream provider failed")
)

// missingPermission is a refusal for a permission the caller lacks; responses name the permission.
type missingPermission struct{ permission, reason string }

func (e missingPermission) Error() string { return ErrForbidden.Error() + ": " + e.reason }
func (e missingPermission) Unwrap() error { return ErrForbidden }

const (
	MediaMovie = "movie"
	MediaTV    = "tv"
	MediaMusic = "music"

	ReleaseCinema   = "cinema"
	ReleaseDigital  = "digital"
	ReleasePhysical = "physical"

	StatusPending   = "pending"
	StatusApproving = "approving"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
	StatusCancelled = "cancelled"
	StatusAvailable = "available"

	PhaseSearching   = "searching"
	PhaseDownloading = "downloading"
	PhaseImporting   = "importing"
	PhaseFailed      = "failed"
	PhaseAvailable   = "available"
	PhaseUnmonitored = "unmonitored"
	PhaseRemoved     = "removed"
	PhaseUnknown     = "unknown"
)

// Actor resolves the caller identity and whether they may approve requests; a missing actor denies all access.
type Actor func(*http.Request) (userID string, canApprove bool)

// Can resolves operation-specific permissions; a missing hook denies every extra permission.
type Can func(*http.Request, string) bool

const (
	PermissionLibraryRead     = "library.read"
	PermissionRequestsWrite   = "requests.write"
	PermissionLibraryWrite    = "library.write"
	PermissionRequestsApprove = "requests.approve"
)

// Permissions carries the caller's operation rights for one request.
type Permissions struct {
	Approve       bool `json:"approve"`
	RequestsWrite bool `json:"requestsWrite"`
	LibraryWrite  bool `json:"libraryWrite"`
}

// UserName resolves one account ID to a display name; a missing hook or unknown account stays unnamed.
type UserName func(context.Context, string) string

type Options struct {
	Actor Actor
	Can   Can
	// Notify covers decisions, availability, reverted approvals, and transitions into delivery failure.
	Notify   func(context.Context, Request)
	UserName UserName
	Music    MusicLibrary
	Clock    func() time.Time
}

type Request struct {
	ID            string     `json:"id"`
	UserID        string     `json:"userId"`
	UserName      string     `json:"userName"`
	MediaType     string     `json:"mediaType"`
	Provider      string     `json:"provider"`
	ProviderID    string     `json:"providerId"`
	Title         string     `json:"title"`
	Year          int        `json:"year"`
	Poster        string     `json:"poster"`
	Status        string     `json:"status"`
	Message       string     `json:"message"`
	DecisionNote  string     `json:"decisionNote"`
	DecidedBy     string     `json:"decidedBy"`
	DecidedByName string     `json:"decidedByName"`
	DecidedAt     *time.Time `json:"decidedAt"`
	LibraryID     string     `json:"libraryId"`
	Delivery      Delivery   `json:"delivery"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	// Seasons names the requested seasons of a series; empty asks for the whole series, including seasons that air later.
	Seasons []int `json:"seasons"`
	// DeferredSeasons, on an approval response only, are approved seasons the provider could not list yet, searched later.
	DeferredSeasons []int `json:"deferredSeasons,omitempty"`
}

type Delivery struct {
	Phase     string         `json:"phase"`
	Available bool           `json:"available"`
	Progress  *float64       `json:"progress,omitempty"`
	Done      int            `json:"done,omitempty"`
	Total     int            `json:"total,omitempty"`
	JobID     string         `json:"jobId,omitempty"`
	Message   string         `json:"message,omitempty"`
	Attempts  int            `json:"attempts,omitempty"`
	Approval  *ApprovalState `json:"approval,omitempty"`
}

// ApprovalState records the approver's edits so an interrupted approval can resume unchanged.
type ApprovalState struct {
	ProfileID string `json:"profileId,omitempty"`
	// SubtitleProfileID is a subtitle profile or movies.NoSubtitles; empty keeps the title's selection or the default.
	SubtitleProfileID string `json:"subtitleProfileId,omitempty"`
	RootID            string `json:"rootId,omitempty"`
	Monitored         bool   `json:"monitored"`
	MonitorMode       string `json:"monitorMode,omitempty"`
	// Manual turns off automatic downloads so a release is chosen by hand; it is kept so a resumed approval stays manual.
	Manual bool `json:"manual,omitempty"`
	// Direct adds leave an existing library entry as it is; approvals apply the approver's choices to it.
	Direct bool `json:"-"`
}

type Event struct {
	ID         int64     `json:"id"`
	RequestID  string    `json:"requestId"`
	Actor      string    `json:"actor"`
	ActorName  string    `json:"actorName"`
	Action     string    `json:"action"`
	FromStatus string    `json:"fromStatus"`
	ToStatus   string    `json:"toStatus"`
	Message    string    `json:"message"`
	CreatedAt  time.Time `json:"createdAt"`
}

type Comment struct {
	ID        int64     `json:"id"`
	RequestID string    `json:"requestId"`
	UserID    string    `json:"userId"`
	UserName  string    `json:"userName"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

type CreateInput struct {
	MediaType  string `json:"mediaType"`
	Provider   string `json:"provider"`
	ProviderID string `json:"providerId"`
	Title      string `json:"title"`
	Year       int    `json:"year"`
	Poster     string `json:"poster"`
	Message    string `json:"message"`
	// Seasons left out ask for the whole series; a list asks for those seasons only.
	Seasons []int `json:"seasons"`
}

type ApproveInput struct {
	ProfileID         string `json:"profileId"`
	SubtitleProfileID string `json:"subtitleProfileId"`
	RootID            string `json:"rootId"`
	Monitored         *bool  `json:"monitored"`
	MonitorMode       string `json:"monitorMode"`
	Note              string `json:"note"`
	// Search is "auto" (the default) to search right away or "manual" to leave the release to the approver.
	Search string `json:"search"`
}

type RejectInput struct {
	Reason string `json:"reason"`
}

type CommentInput struct {
	Body string `json:"body"`
}

type ListFilter struct {
	// Status may name several statuses separated by commas.
	Status     string
	MediaType  string
	ProviderID string
	UserID     string
	Query      string
	// Sort "updated" orders by the last status or delivery change instead of creation.
	Sort   string
	Limit  int
	Offset int
}

type Detail struct {
	Request     Request     `json:"request"`
	Comments    []Comment   `json:"comments"`
	Events      []Event     `json:"events"`
	CanApprove  bool        `json:"canApprove"`
	Permissions Permissions `json:"permissions"`
}

type List struct {
	Requests    []Request   `json:"requests"`
	Types       []string    `json:"types"`
	CanApprove  bool        `json:"canApprove"`
	Permissions Permissions `json:"permissions"`
}

type DiscoverResult struct {
	MediaType  string `json:"mediaType"`
	Provider   string `json:"provider"`
	ProviderID string `json:"providerId"`
	Title      string `json:"title"`
	Year       int    `json:"year"`
	Poster     string `json:"poster"`
}

type Discover struct {
	Results []DiscoverResult `json:"results"`
	Types   []string         `json:"types"`
}

type SyncResult struct {
	Approved  int `json:"approved"`
	Failed    int `json:"failed"`
	Reverted  int `json:"reverted"`
	Updated   int `json:"updated"`
	Available int `json:"available"`
}

type CalendarQuery struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Types   []string `json:"types"`
	Sources []string `json:"sources"`
}

type CalendarEntry struct {
	ID        string `json:"id"`
	MediaType string `json:"mediaType"`
	Source    string `json:"source"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle"`
	Date      string `json:"date"`
	Year      int    `json:"year"`
	Poster    string `json:"poster"`
	LibraryID string `json:"libraryId"`
	Status    string `json:"status"`
	IMDbID    string `json:"imdbId,omitempty"`
	Season    int    `json:"season,omitempty"`
	Episode   int    `json:"episode,omitempty"`
	Artist    string `json:"artist,omitempty"`
	EpisodeID string `json:"episodeId,omitempty"`
	// AirsAt is an RFC 3339 instant, present only when the air time is known.
	AirsAt string `json:"airsAt,omitempty"`
	// Release is cinema, digital, or physical when TMDB lists separate release dates for a movie.
	Release string `json:"release,omitempty"`
	Error   string `json:"error,omitempty"`
}

type CalendarSource struct {
	ID        string `json:"id"`
	MediaType string `json:"mediaType"`
	Available bool   `json:"available"`
}

type CalendarView struct {
	Entries []CalendarEntry  `json:"entries"`
	Sources []CalendarSource `json:"sources"`
	From    string           `json:"from"`
	To      string           `json:"to"`
	// Truncated reports that the range held more than the entry limit, so later entries were left out.
	Truncated bool `json:"truncated"`
}

type Candidate struct {
	Title        string   `json:"title"`
	Artist       string   `json:"artist,omitempty"`
	MediaType    string   `json:"mediaType"`
	Year         int      `json:"year"`
	Reason       string   `json:"reason"`
	Provider     string   `json:"provider"`
	ProviderID   string   `json:"providerId"`
	TMDBID       int      `json:"tmdbId,omitempty"`
	Poster       string   `json:"poster"`
	Backdrop     string   `json:"backdrop,omitempty"`
	Rating       float64  `json:"rating,omitempty"`
	Genres       []string `json:"genres,omitempty"`
	Verified     bool     `json:"verified"`
	Verification string   `json:"verification"`
	Accepted     bool     `json:"accepted"`
	Dismissed    bool     `json:"dismissed,omitempty"`
}

type RecommendationInput struct {
	MediaType  string   `json:"mediaType"`
	UseHistory bool     `json:"useHistory"`
	Titles     []string `json:"titles"`
	Genres     []string `json:"genres"`
	Count      int      `json:"count"`
}

type Recommendation struct {
	ID             string              `json:"id"`
	UserID         string              `json:"userId"`
	Model          string              `json:"model"`
	MediaType      string              `json:"mediaType"`
	Input          RecommendationInput `json:"input"`
	Candidates     []Candidate         `json:"candidates"`
	Warnings       []string            `json:"warnings"`
	AcceptedAt     *time.Time          `json:"acceptedAt"`
	AcceptedAction string              `json:"acceptedAction"`
	AcceptedID     string              `json:"acceptedId"`
	CreatedAt      time.Time           `json:"createdAt"`
}

type RecommendationList struct {
	Recommendations []Recommendation `json:"recommendations"`
	Types           []string         `json:"types"`
	CanApprove      bool             `json:"canApprove"`
	Permissions     Permissions      `json:"permissions"`
}

type AcceptInput struct {
	Candidate         *int   `json:"candidate"`
	Action            string `json:"action"`
	Message           string `json:"message"`
	ProfileID         string `json:"profileId"`
	SubtitleProfileID string `json:"subtitleProfileId"`
	RootID            string `json:"rootId"`
	Monitored         *bool  `json:"monitored"`
	MonitorMode       string `json:"monitorMode"`
	// Manual adds without searching, for callers that let the person pick a release.
	Manual bool `json:"-"`
}

type AcceptResult struct {
	Action         string         `json:"action"`
	Request        *Request       `json:"request,omitempty"`
	LibraryID      string         `json:"libraryId,omitempty"`
	Recommendation Recommendation `json:"recommendation"`
}

type AIStatus struct {
	Configured bool `json:"configured"`
}

type TailoredView struct {
	Recommendation *Recommendation `json:"recommendation"`
	AIConfigured   bool            `json:"aiConfigured"`
	Refreshing     bool            `json:"refreshing"`
	Signals        []string        `json:"signals"`
	Permissions    Permissions     `json:"permissions"`
}

type DismissInput struct {
	Candidate *int `json:"candidate"`
}

type WatchTonightInput struct {
	Mood      string `json:"mood"`
	MediaType string `json:"mediaType"`
	MaxMins   int    `json:"maxMins"`
	Prompt    string `json:"prompt"`
}

type WatchTonightPick struct {
	LibraryID string   `json:"libraryId"`
	MediaType string   `json:"mediaType"`
	Title     string   `json:"title"`
	Year      int      `json:"year,omitempty"`
	Runtime   int      `json:"runtime,omitempty"`
	Rating    *float64 `json:"rating,omitempty"`
	Genres    []string `json:"genres,omitempty"`
	Poster    string   `json:"poster"`
	Reason    string   `json:"reason"`
}

type WatchTonightResult struct {
	Picks         []WatchTonightPick `json:"picks"`
	Model         string             `json:"model"`
	UnwatchedOnly bool               `json:"unwatchedOnly"`
	PoolSize      int                `json:"poolSize"`
}
