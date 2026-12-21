// Package subtitles inventories, downloads, synchronizes, and translates subtitle sidecars for catalog videos.
package subtitles

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrNotFound         = errors.New("subtitle record not found")
	ErrInvalid          = errors.New("invalid subtitle request")
	ErrConflict         = errors.New("subtitle operation conflicts with current state")
	ErrUnsafe           = errors.New("unsafe subtitle path")
	ErrNotConfigured    = errors.New("no subtitle provider is configured")
	ErrNoTranslator     = errors.New("subtitle translation is not configured")
	ErrQuota            = errors.New("subtitle provider quota exceeded")
	ErrRateLimited      = errors.New("subtitle provider rate limited")
	ErrUnavailable      = errors.New("subtitle helper unavailable")
	ErrTimeout          = errors.New("subtitle operation timed out")
	ErrBudget           = errors.New("translation budget exhausted")
	ErrCueIntegrity     = errors.New("translated cues failed integrity checks")
	ErrLanguageMismatch = errors.New("translated cues report a different language")
	ErrLowQualitySync   = errors.New("subtitle alignment looks unreliable")
)

const (
	KindMovie   = "movie"
	KindEpisode = "episode"

	maxLanguageBytes = 16
	maxProviderBytes = 64
	maxFileIDBytes   = 128
	maxPathBytes     = 4096
	maxTextRunes     = 500
	maxHistoryLimit  = 200
	maxJobLimit      = 50
	maxPayloadBytes  = 512 << 10
	maxSubtitleBytes = 8 << 20
	maxSearchResults = 100
)

// Hearing is how a language treats hearing-impaired subtitles: require and avoid filter results, prefer ranks them first.
type Hearing string

const (
	HearingAny     Hearing = "any"
	HearingPrefer  Hearing = "prefer"
	HearingAvoid   Hearing = "avoid"
	HearingRequire Hearing = "require"
)

// LanguagePreference describes one wanted language of a profile, or one variant to search for.
type LanguagePreference struct {
	Code string `json:"code"`
	// Forced also wants a forced-only (foreign parts) sidecar.
	Forced          bool    `json:"forced"`
	HearingImpaired Hearing `json:"hearingImpaired"`
}

// UnmarshalJSON reads the earlier hi switch, which wanted an extra hearing-impaired file, as a preference.
func (p *LanguagePreference) UnmarshalJSON(data []byte) error {
	type plain LanguagePreference
	var raw struct {
		plain
		HI bool `json:"hi"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = LanguagePreference(raw.plain)
	if p.HearingImpaired == "" {
		p.HearingImpaired = HearingAny
		if raw.HI {
			p.HearingImpaired = HearingPrefer
		}
	}
	return nil
}

// Profile is a reusable set of desired subtitle languages with a cutoff.
type Profile struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Languages []LanguagePreference `json:"languages"`
	// Cutoff stops automatic searching once this many languages are satisfied; zero means all.
	Cutoff int `json:"cutoff"`
	// SkipAudioLanguages stops wanting the plain subtitle of a language the video's tagged audio already has.
	SkipAudioLanguages bool `json:"skipAudioLanguages"`
}

// Provider is one subtitle provider account; its type declares the settings, and secret settings are write-only.
type Provider struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Enabled  bool              `json:"enabled"`
	Settings map[string]string `json:"settings"`
	// SecretsSet names the secret settings that hold a stored value; computed for responses and ignored on save.
	SecretsSet []string `json:"secretsSet,omitempty"`
}

// SyncConfig bounds helper execution and alignment quality.
type SyncConfig struct {
	HelperPath             string  `json:"helperPath"`
	FFmpegPath             string  `json:"ffmpegPath"`
	TimeoutSeconds         int     `json:"timeoutSeconds"`
	MaxOffsetSeconds       float64 `json:"maxOffsetSeconds"`
	MinScore               float64 `json:"minScore"`
	QualityMaxOffsetSecs   float64 `json:"qualityMaxOffsetSeconds"`
	MaxFramerateDeviation  float64 `json:"maxFramerateDeviation"`
	VAD                    string  `json:"vad"`
	AudioReferenceSeconds  int     `json:"audioReferenceSeconds"`
	MaxEmbeddedStreamIndex int     `json:"maxEmbeddedStreamIndex"`
}

// AIConfig holds the translation switch and budgets; the endpoint fields come from the shared AI provider and are never stored.
type AIConfig struct {
	Enabled          bool    `json:"enabled"`
	BaseURL          string  `json:"baseURL,omitempty"`
	APIKey           string  `json:"apiKey,omitempty"`
	Model            string  `json:"model,omitempty"`
	TimeoutSeconds   int     `json:"timeoutSeconds"`
	MaxTokens        int     `json:"maxTokens"`
	MaxRequests      int     `json:"maxRequests"`
	MaxTotalTokens   int     `json:"maxTotalTokens"`
	MaxCharacters    int     `json:"maxCharacters"`
	Temperature      float64 `json:"temperature"`
	OverrideExisting bool    `json:"overrideExisting"`
	// AutoTranslate saves a machine translation, without review, for a wanted language automatic searches keep missing.
	AutoTranslate bool `json:"autoTranslate"`
	// AutoDailyLimit caps the automatic translations queued per UTC day.
	AutoDailyLimit int `json:"autoDailyLimit"`
}

// Config is the persisted subtitle service configuration.
type Config struct {
	Enabled             bool `json:"enabled"`
	AutoSearch          bool `json:"autoSearch"`
	AutoDownload        bool `json:"autoDownload"`
	AutoSync            bool `json:"autoSync"`
	EmbeddedSubtitles   bool `json:"embeddedSubtitles"`
	ScanMinutes         int  `json:"scanMinutes"`
	SearchIntervalHours int  `json:"searchIntervalHours"`
	RetryMinutes        int  `json:"retryMinutes"`
	CutoffScore         int  `json:"cutoffScore"`
	// UpgradeDays keeps searching daily for a better match after a provider download without a hash match. Zero turns it off.
	UpgradeDays            int        `json:"upgradeDays"`
	ProviderTimeoutSeconds int        `json:"providerTimeoutSeconds"`
	DefaultProfileID       string     `json:"defaultProfileId"`
	Providers              []Provider `json:"providers"`
	Sync                   SyncConfig `json:"sync"`
	AI                     AIConfig   `json:"ai"`
}

// ProviderStatus reports provider health without exposing credentials.
type ProviderStatus struct {
	ProviderID     string `json:"providerId"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	Configured     bool   `json:"configured"`
	Enabled        bool   `json:"enabled"`
	LastError      string `json:"lastError,omitempty"`
	RateLimited    bool   `json:"rateLimited,omitempty"`
	QuotaRemaining *int   `json:"quotaRemaining,omitempty"`
	QuotaReset     string `json:"quotaReset,omitempty"`
	// PausedUntil is when automatic and manual searches use the provider again after a quota or rate limit.
	PausedUntil *time.Time `json:"pausedUntil,omitempty"`
	PauseReason string     `json:"pauseReason,omitempty"`
}

// Video is a catalog-owned video file resolved through the movie or TV services.
type Video struct {
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	SeriesID     string `json:"seriesId,omitempty"`
	SeriesTitle  string `json:"seriesTitle,omitempty"`
	Year         int    `json:"year"`
	IMDbID       string `json:"imdbId"`
	SeriesIMDbID string `json:"seriesImdbId,omitempty"`
	Season       int    `json:"season,omitempty"`
	Episode      int    `json:"episode,omitempty"`
	RootID       string `json:"rootId"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`

	rootPath   string
	importedAt time.Time
	// profileID is the owning movie's or series' subtitle selection.
	profileID string
}

// Sidecar is one subtitle file stored next to a catalog video.
type Sidecar struct {
	Kind     string `json:"kind"`
	VideoID  string `json:"videoId"`
	Path     string `json:"path"`
	Language string `json:"language"`
	Format   string `json:"format"`
	Forced   bool   `json:"forced"`
	HI       bool   `json:"hi"`
	Source   string `json:"source"`
	Size     int64  `json:"size"`
	// Score and MatchedBy record how a provider download matched the video when it was chosen.
	Score     int    `json:"score,omitempty"`
	MatchedBy string `json:"matchedBy,omitempty"`
	// ProviderID and FileID name the provider file a download came from, kept through retiming.
	ProviderID string `json:"providerId,omitempty"`
	FileID     string `json:"fileId,omitempty"`
	// SyncOffset is the shift automatic timing applied, and FramerateCorrected whether it also rescaled the cues.
	SyncOffset         *float64  `json:"syncOffsetSeconds,omitempty"`
	FramerateCorrected bool      `json:"framerateCorrected,omitempty"`
	UpdatedAt          time.Time `json:"updatedAt"`

	// Only unmodified provider downloads with a known digest can be upgraded.
	downloadDigest string
}

// Wanted is the search state of one wanted language variant. Status translated means only a machine translation
// covers it: it counts as present, and searches continue for a provider subtitle to replace it.
type Wanted struct {
	Kind          string     `json:"kind"`
	VideoID       string     `json:"videoId"`
	Language      string     `json:"language"`
	Forced        bool       `json:"forced"`
	HI            bool       `json:"hi"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	LastAttemptAt *time.Time `json:"lastAttemptAt"`
	NextAttemptAt *time.Time `json:"nextAttemptAt"`
	Error         string     `json:"error"`

	// importedAt orders automatic searches, newest file first.
	importedAt time.Time
}

// HistoryEntry is one durable subtitle action record.
type HistoryEntry struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	VideoID   string    `json:"videoId"`
	Action    string    `json:"action"`
	Language  string    `json:"language"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

// Job is a durable background operation.
type Job struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	VideoKind string     `json:"videoKind"`
	VideoID   string     `json:"videoId"`
	Language  string     `json:"language"`
	Status    string     `json:"status"`
	Progress  int        `json:"progress"`
	Detail    string     `json:"detail"`
	Error     string     `json:"error"`
	Result    *JobResult `json:"result,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

// JobResult is the structured outcome of a finished job.
type JobResult struct {
	// Sync is the timing mode applied: offset, fps, audio, reference or advanced.
	Sync     string  `json:"sync,omitempty"`
	Offset   float64 `json:"offsetSeconds,omitempty"`
	Scale    float64 `json:"scale,omitempty"`
	Cues     int     `json:"cues,omitempty"`
	Track    *int    `json:"track,omitempty"`
	OutputID string  `json:"outputId,omitempty"`
	// SyncSkipped explains why a provider download kept its original timing.
	SyncSkipped string `json:"syncSkipped,omitempty"`
}

// Output is a proposed subtitle awaiting review and application.
type Output struct {
	ID         string     `json:"id"`
	JobID      string     `json:"jobId"`
	VideoKind  string     `json:"videoKind"`
	VideoID    string     `json:"videoId"`
	Language   string     `json:"language"`
	Forced     bool       `json:"forced"`
	HI         bool       `json:"hi"`
	Format     string     `json:"format"`
	OriginPath string     `json:"originPath"`
	TargetPath string     `json:"targetPath"`
	Payload    string     `json:"payload,omitempty"`
	Status     string     `json:"status"`
	Detail     string     `json:"detail"`
	CreatedAt  time.Time  `json:"createdAt"`
	AppliedAt  *time.Time `json:"appliedAt"`
}

// Result is one provider search result.
type Result struct {
	ProviderID   string  `json:"providerId"`
	ProviderName string  `json:"providerName"`
	FileID       string  `json:"fileId"`
	SubtitleID   string  `json:"subtitleId"`
	Language     string  `json:"language"`
	Format       string  `json:"format"`
	Forced       bool    `json:"forced"`
	HI           bool    `json:"hi"`
	FPS          float64 `json:"fps"`
	Downloads    int     `json:"downloads"`
	Rating       float64 `json:"rating"`
	Release      string  `json:"release"`
	FileName     string  `json:"fileName"`
	// MatchedBy is hash, release or title: how closely the result is known to fit the video file.
	MatchedBy string `json:"matchedBy"`
	Score     int    `json:"score"`
	// automatic marks a result unattended search may download.
	automatic bool
	preferred bool
	// verifiedOnly marks a provider whose unverified results never replace a machine translation.
	verifiedOnly bool
	// member is the archive file a search verified by name; the download saves exactly that file.
	member string
	// generated marks a result made from the video's audio on download, which only an explicit choice may start.
	generated bool
}

// WantedTitle is one video still missing wanted languages; Wanted holds only those missing variants.
type WantedTitle struct {
	Video  Video    `json:"video"`
	Wanted []Wanted `json:"wanted"`
}

// WantedPage is one page of titles missing subtitles with the total across all pages.
type WantedPage struct {
	Items []WantedTitle `json:"items"`
	Total int           `json:"total"`
}

// FailedJob is a failed subtitle job with its video.
type FailedJob struct {
	Job   Job   `json:"job"`
	Video Video `json:"video"`
}

// Attention is the subtitle work Home asks a person to look at.
type Attention struct {
	Review      int         `json:"review"`
	ReviewVideo *Video      `json:"reviewVideo,omitempty"`
	Failed      []FailedJob `json:"failed"`
}

// ScanSummary reports one inventory reconciliation.
type ScanSummary struct {
	Videos   int `json:"videos"`
	Sidecars int `json:"sidecars"`
	Wanted   int `json:"wanted"`
}

// DownloadRequest asks to download one provider result.
type DownloadRequest struct {
	ProviderID string `json:"providerId"`
	FileID     string `json:"fileId"`
	Language   string `json:"language"`
	Forced     bool   `json:"forced"`
	HI         bool   `json:"hi"`
	FileName   string `json:"fileName"`
	Score      int    `json:"score"`
	MatchedBy  string `json:"matchedBy"`
}

// UploadRequest installs a subtitle file chosen by the user; Data travels base64-encoded in JSON.
type UploadRequest struct {
	FileName string `json:"fileName"`
	Data     []byte `json:"data"`
	Language string `json:"language"`
	Forced   bool   `json:"forced"`
	HI       bool   `json:"hi"`
}

// SearchMissingRequest names a movie, or a series and optionally one of its seasons.
type SearchMissingRequest struct {
	MovieID  string `json:"movieId"`
	SeriesID string `json:"seriesId"`
	Season   *int   `json:"season"`
}

// EpisodeSubtitles is the subtitle state of one episode with a file.
type EpisodeSubtitles struct {
	VideoID  string    `json:"videoId"`
	Sidecars []Sidecar `json:"sidecars"`
	Embedded []Stream  `json:"embedded"`
	Wanted   []Wanted  `json:"wanted"`
}

// SearchOutcome is a provider search with per-provider warnings; Removed holds results a person removed from this video.
type SearchOutcome struct {
	Results  []Result `json:"results"`
	Removed  []Result `json:"removed"`
	Warnings []string `json:"warnings"`
}

// TryAnotherResult is the download queued in place of a removed subtitle, or why there is none.
type TryAnotherResult struct {
	Job     *Job   `json:"job,omitempty"`
	Message string `json:"message"`
}

// SyncRequest describes a subtitle timing job. Advanced mode always stages a preview.
type SyncRequest struct {
	Path          string  `json:"path"`
	Mode          string  `json:"mode"`
	OffsetSeconds float64 `json:"offsetSeconds"`
	FPSFrom       float64 `json:"fpsFrom"`
	FPSTo         float64 `json:"fpsTo"`
	ReferencePath string  `json:"referencePath"`
	// AudioStream is an embedded stream index; nil and negative values mean automatic.
	AudioStream    *int    `json:"audioStream"`
	MaxOffset      float64 `json:"maxOffsetSeconds"`
	MinScore       float64 `json:"minScore"`
	NoFixFramerate bool    `json:"noFixFramerate"`
	GoldenSection  bool    `json:"goldenSectionSearch"`
	VAD            string  `json:"vad"`
	Preview        bool    `json:"preview"`
}

// SyncResult reports the applied alignment.
type SyncResult struct {
	Mode     string  `json:"mode"`
	Offset   float64 `json:"offsetSeconds"`
	Scale    float64 `json:"scale"`
	Score    float64 `json:"score"`
	OutputID string  `json:"outputId,omitempty"`
	Path     string  `json:"path,omitempty"`
	Changed  bool    `json:"changed"`
	Detail   string  `json:"detail"`
}

// TranslateRequest describes an AI translation of one sidecar.
type TranslateRequest struct {
	Path           string `json:"path"`
	Language       string `json:"language"`
	SourceLanguage string `json:"sourceLanguage"`
	Apply          bool   `json:"apply"`
}

// TranslateResult reports a finished translation.
type TranslateResult struct {
	OutputID    string `json:"outputId"`
	Cues        int    `json:"cues"`
	Tokens      int    `json:"tokens"`
	Requests    int    `json:"requests"`
	Language    string `json:"language"`
	Applied     bool   `json:"applied"`
	SidecarPath string `json:"sidecarPath,omitempty"`
}

// Stream describes one embedded media stream for the UI.
type Stream struct {
	Index    int    `json:"index"`
	Type     string `json:"type"`
	Codec    string `json:"codec"`
	Language string `json:"language"`
	Title    string `json:"title"`
	Forced   bool   `json:"forced"`
	HI       bool   `json:"hi"`
	Default  bool   `json:"default"`
	Channels int    `json:"channels,omitempty"`
	// FPS is the frame rate of a video stream.
	FPS float64 `json:"fps,omitempty"`
}

// ExtractRequest describes embedded stream extraction; Forced and HI override the stream tags.
type ExtractRequest struct {
	StreamIndex int    `json:"streamIndex"`
	Language    string `json:"language"`
	Preview     bool   `json:"preview"`
	Forced      *bool  `json:"forced"`
	HI          *bool  `json:"hi"`
}

// ProviderTest is the result of a provider connectivity check.
type ProviderTest struct {
	ProviderID string `json:"providerId"`
	Name       string `json:"name"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	Message    string `json:"message,omitempty"`
}
