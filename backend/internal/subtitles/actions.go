package subtitles

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/holds"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

// job payloads are bounded JSON documents stored with each durable job.
type downloadPayload struct {
	Request DownloadRequest `json:"request"`
	// Automatic marks a result Constellarr chose; such a job never overwrites a subtitle it did not expect.
	Automatic bool `json:"automatic,omitempty"`
	// Replaces names the provider download an upgrade swaps out, as it was when the upgrade was queued.
	Replaces *replacedSidecar `json:"replaces,omitempty"`
	// Member is the archive file the search matched by name.
	Member string `json:"member,omitempty"`
}

type replacedSidecar struct {
	Path       string `json:"path"`
	ProviderID string `json:"providerId"`
	FileID     string `json:"fileId"`
	Digest     string `json:"digest"`
}

type syncPayload struct {
	Request SyncRequest `json:"request"`
}

type translatePayload struct {
	Path           string `json:"path"`
	Language       string `json:"language"`
	SourceLanguage string `json:"sourceLanguage"`
	// Automatic saves the translation for the wanted variant without review; StreamIndex reads an embedded track instead of Path.
	Automatic   bool   `json:"automatic,omitempty"`
	VideoStamp  string `json:"videoStamp,omitempty"`
	Forced      bool   `json:"forced,omitempty"`
	HI          bool   `json:"hi,omitempty"`
	StreamIndex *int   `json:"streamIndex,omitempty"`
}

type extractPayload struct {
	StreamIndex int    `json:"streamIndex"`
	Language    string `json:"language"`
	Preview     bool   `json:"preview"`
	Forced      *bool  `json:"forced"`
	HI          *bool  `json:"hi"`
}

func (s *Service) resolveVideo(ctx context.Context, kind, id string) (Video, error) {
	video, err := s.catalog.Video(ctx, kind, id)
	if err != nil {
		return Video{}, err
	}
	if _, err := videoFileInfo(video); err != nil {
		return Video{}, err
	}
	return video, nil
}

func (s *Service) videoProfile(ctx context.Context, cfg Config, video Video) (Profile, error) {
	profiles, err := s.store.Profiles(ctx)
	if err != nil {
		return Profile{}, err
	}
	return titleProfile(profiles, cfg, video.profileID), nil
}

func (s *Service) wantedPreferences(ctx context.Context, cfg Config, video Video) ([]LanguagePreference, error) {
	profile, err := s.videoProfile(ctx, cfg, video)
	if err != nil {
		return nil, err
	}
	var streams []Stream
	if profile.SkipAudioLanguages {
		streams, _, err = s.currentStreams(ctx, video)
	}
	return profileVariants(profile, audioLanguages(streams)), err
}

// variantPreference finds the profile's preference for one language and forced flag; outside the profile a hearing-impaired variant is required.
func (s *Service) variantPreference(ctx context.Context, cfg Config, video Video, language string, forced, hi bool) (LanguagePreference, bool) {
	prefs, err := s.wantedPreferences(ctx, cfg, video)
	if i := slices.IndexFunc(prefs, func(pref LanguagePreference) bool { return pref.Code == language && pref.Forced == forced }); err == nil && i >= 0 {
		return prefs[i], true
	}
	pref := LanguagePreference{Code: language, Forced: forced, HearingImpaired: HearingAny}
	if hi {
		pref.HearingImpaired = HearingRequire
	}
	return pref, false
}

// Search finds provider candidates for the requested variants, or for the video's wanted languages.
func (s *Service) Search(ctx context.Context, kind, id string, prefs []LanguagePreference) (SearchOutcome, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return SearchOutcome{}, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return SearchOutcome{}, err
	}
	if len(prefs) == 0 {
		if prefs, err = s.wantedPreferences(ctx, cfg, video); err != nil {
			return SearchOutcome{}, err
		}
	}
	if len(prefs) == 0 {
		return SearchOutcome{}, fmt.Errorf("%w: no languages are configured for this video", ErrInvalid)
	}
	if len(prefs) > maxProfileLanguages {
		return SearchOutcome{}, fmt.Errorf("%w: at most %d languages can be searched at once", ErrInvalid, maxProfileLanguages)
	}
	for i, pref := range prefs {
		prefs[i], err = normalizePreference(pref)
		if err != nil {
			return SearchOutcome{}, err
		}
	}
	return s.searchVariants(ctx, cfg, video, prefs, manualSearch), nil
}

type searchMode uint8

const (
	automaticSearch searchMode = iota
	verifiedSearch
	manualSearch
)

func (s *Service) searchVariants(ctx context.Context, cfg Config, video Video, prefs []LanguagePreference, mode searchMode) SearchOutcome {
	outcome := SearchOutcome{Results: []Result{}, Removed: []Result{}, Warnings: []string{}}
	providers := s.configuredProviders(cfg, video.Kind, mode)
	if len(providers) == 0 {
		outcome.Warnings = append(outcome.Warnings, "no subtitle provider is enabled and configured")
		return outcome
	}
	languages := make([]string, 0, len(prefs))
	for _, pref := range prefs {
		languages = append(languages, pref.Code)
	}
	blocked, err := s.store.Blocked(ctx, video.Kind, video.ID)
	if err != nil {
		outcome.Warnings = append(outcome.Warnings, publicError(err))
		return outcome
	}
	release, hash := s.videoMatch(ctx, video)
	query := searchQuery(video, languages, maxSearchResults)
	query.MovieHash, query.Video = hash, release
	query.napiHash = sync.OnceValue(func() string { return videoNapiHash(video) })
	if mode == verifiedSearch && cfg.AutoDownload && len(prefs) == 1 && !prefs[0].Forced {
		query.Verify, query.hearing, query.blocked = true, prefs[0].HearingImpaired, blocked
	}
	timeout := time.Duration(clamp(cfg.ProviderTimeoutSeconds, 5, 120, defaultProviderSecs)) * time.Second
	pauses := s.providerPauses(ctx)
	for _, provider := range providers {
		if pause, ok := pauses[provider.ID()]; ok {
			outcome.Warnings = append(outcome.Warnings, pausedMessage(provider.Name(), pause))
			continue
		}
		if whisper, ok := provider.(*whisperAI); ok {
			whisper.streams, whisper.probed, _ = s.currentStreams(ctx, video)
		}
		providerCtx, cancel := context.WithTimeout(ctx, timeout)
		results, err := provider.Search(providerCtx, query)
		cancel()
		if err != nil {
			outcome.Warnings = append(outcome.Warnings, provider.Name()+": "+publicError(err))
			s.noteProviderError(provider.ID(), err)
			s.pauseProvider(ctx, provider.ID(), err)
		} else {
			s.clearProviderError(provider.ID(), 0, "")
		}
		for _, result := range results {
			byID := result.MatchedBy == matchID
			best, matchedBy, preferred := scoreAgainstPrefs(prefs, release, result)
			if best < 0 {
				continue
			}
			result.Score, result.MatchedBy, result.preferred = best, matchedBy, preferred
			result.automatic = matchedBy == matchHash || (byID && matchedBy == matchRelease)
			if language, ok := NormalizeLanguage(result.Language); ok {
				result.Language = language
			}
			outcome.Results = append(outcome.Results, result)
		}
	}
	sort.SliceStable(outcome.Results, func(i, j int) bool {
		if outcome.Results[i].Score != outcome.Results[j].Score {
			return outcome.Results[i].Score > outcome.Results[j].Score
		}
		// Hash matches always score 100, so apply the profile preference before popularity.
		if outcome.Results[i].preferred != outcome.Results[j].preferred {
			return outcome.Results[i].preferred
		}
		if outcome.Results[i].Downloads != outcome.Results[j].Downloads {
			return outcome.Results[i].Downloads > outcome.Results[j].Downloads
		}
		if outcome.Results[i].Rating != outcome.Results[j].Rating {
			return outcome.Results[i].Rating > outcome.Results[j].Rating
		}
		// Keep generated choices in track preference order instead of sorting by stream ID.
		if outcome.Results[i].generated || outcome.Results[j].generated {
			return !outcome.Results[i].generated
		}
		return outcome.Results[i].FileID < outcome.Results[j].FileID
	})
	seen := map[string]bool{}
	deduped, removed := make([]Result, 0, len(outcome.Results)), []Result{}
	for _, result := range outcome.Results {
		key := result.ProviderID + "/" + result.FileID
		if seen[key] {
			continue
		}
		seen[key] = true
		if blocked[key] {
			removed = append(removed, result)
			continue
		}
		deduped = append(deduped, result)
		if len(deduped) >= maxSearchResults {
			break
		}
	}
	outcome.Results, outcome.Removed = deduped, removed
	return outcome
}

func scoreAgainstPrefs(prefs []LanguagePreference, video videoRelease, result Result) (int, string, bool) {
	best, matchedBy, preferred := -1, "", false
	for _, pref := range prefs {
		score, by := scoreResult(pref, video, result)
		favorsHI := result.HI && pref.HearingImpaired == HearingPrefer
		if score > best || (score == best && score >= 0 && favorsHI) {
			best, matchedBy, preferred = score, by, favorsHI
		}
	}
	return best, matchedBy, preferred
}

// videoMatch reads the video's release details, stored frame rate and hash; an unreadable or tiny file only loses the hash.
func (s *Service) videoMatch(ctx context.Context, video Video) (videoRelease, string) {
	name := path.Base(filepath.ToSlash(video.Path))
	release := videoRelease{Details: quality.Parse(strings.TrimSuffix(name, path.Ext(name)))}
	handle, err := library.Open(video.rootPath, video.Path)
	if err != nil {
		return release, ""
	}
	defer handle.Close()
	info, err := handle.Stat()
	if err != nil {
		return release, ""
	}
	// Only a probe of the current file is trusted; searching never starts ffprobe.
	if record, ok, err := s.store.VideoTracks(ctx, video.Kind, video.ID); err == nil && ok && record.current(sidecarAbsPath(video, video.Path), info) {
		for _, stream := range record.Streams {
			if stream.Type == "video" && stream.FPS > 0 {
				release.FPS = stream.FPS
				break
			}
		}
	}
	return release, movieHash(handle, info.Size())
}

func searchQuery(video Video, languages []string, limit int) SearchQuery {
	name := path.Base(filepath.ToSlash(video.Path))
	query := SearchQuery{Languages: languages, Limit: limit, Query: video.Title, Year: video.Year, VideoName: strings.TrimSuffix(name, path.Ext(name)), fileName: name, fileSize: video.Size}
	switch video.Kind {
	case KindEpisode:
		query.Type = KindEpisode
		query.ParentIMDbID = firstNonEmpty(video.SeriesIMDbID, video.IMDbID)
		query.Season, query.Episode = video.Season, video.Episode
		if video.SeriesTitle != "" {
			query.Query = video.SeriesTitle
		}
	default:
		query.Type = KindMovie
		query.IMDbID = video.IMDbID
	}
	return query
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// Download queues one provider result for a catalog video.
func (s *Service) Download(ctx context.Context, kind, id string, request DownloadRequest) (Job, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return Job{}, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return Job{}, err
	}
	if language, ok := NormalizeLanguage(request.Language); ok {
		request.Language = language
	} else if request.Language != "" {
		return Job{}, fmt.Errorf("%w: unsupported language code %q", ErrInvalid, request.Language)
	}
	if request.FileID == "" || len(request.FileID) > maxFileIDBytes {
		return Job{}, fmt.Errorf("%w: a provider file ID is required", ErrInvalid)
	}
	var found bool
	for _, item := range cfg.Providers {
		if item.ID == request.ProviderID && item.Enabled {
			found = true
			break
		}
	}
	if !found {
		return Job{}, fmt.Errorf("%w: provider %q is not enabled", ErrInvalid, request.ProviderID)
	}
	if request.Score < 0 || request.Score > 100 || !slices.Contains([]string{"", matchHash, matchRelease, matchTitle}, request.MatchedBy) {
		return Job{}, fmt.Errorf("%w: the match score must be 0 to 100 from hash, release or title", ErrInvalid)
	}
	blocked, err := s.store.Blocked(ctx, video.Kind, video.ID)
	if err != nil {
		return Job{}, err
	}
	if blocked[request.ProviderID+"/"+request.FileID] {
		return Job{}, fmt.Errorf("%w: this subtitle was removed from the video earlier; allow it again first", ErrConflict)
	}
	return s.enqueueDownload(ctx, video, downloadPayload{Request: request}, "")
}

func (s *Service) enqueueDownload(ctx context.Context, video Video, job downloadPayload, detail string) (Job, error) {
	request := job.Request
	payload, err := json.Marshal(job)
	if err != nil {
		return Job{}, fmt.Errorf("%w: download request could not be encoded", ErrInvalid)
	}
	if detail == "" {
		detail = "queued " + request.Language + " download"
		if request.FileName != "" {
			detail = "queued " + truncate(request.FileName, 120)
		}
	}
	queued, err := s.store.CreateJob(ctx, Job{
		Kind: "download", VideoKind: video.Kind, VideoID: video.ID, Language: request.Language, Detail: detail,
	}, payload)
	if err != nil {
		return Job{}, err
	}
	s.wakeup()
	return queued, nil
}

// automaticRequest turns a result picked for unattended download into a request for one wanted variant, named by the file's own HI flag.
func automaticRequest(result Result, pref LanguagePreference, replaces *replacedSidecar) downloadPayload {
	return downloadPayload{Automatic: true, Replaces: replaces, Member: result.member, Request: DownloadRequest{
		ProviderID: result.ProviderID, FileID: result.FileID, Language: pref.Code, Forced: pref.Forced, HI: result.HI,
		FileName: result.FileName, Score: result.Score, MatchedBy: result.MatchedBy,
	}}
}

// Try another needs only the cutoff. Unattended searches also require a hash, or an ID or exact file name and release match.
func pickResult(cfg Config, outcome SearchOutcome, accept func(Result) bool) (Result, string) {
	if len(outcome.Results) == 0 {
		if len(outcome.Warnings) > 0 {
			return Result{}, outcome.Warnings[0]
		}
		return Result{}, "no subtitles found"
	}
	if i := slices.IndexFunc(outcome.Results, func(result Result) bool {
		return result.Score >= cfg.CutoffScore && (accept == nil || accept(result))
	}); i >= 0 {
		return outcome.Results[i], ""
	}
	if best := outcome.Results[0]; best.Score < cfg.CutoffScore {
		return Result{}, fmt.Sprintf("best result scored %d, below the cutoff of %d", best.Score, cfg.CutoffScore)
	}
	return Result{}, fmt.Sprintf("no result scoring %d or more matched the video by hash or verified release (IMDb ID or exact file name)", cfg.CutoffScore)
}

// runDownload fetches one provider result, validates it, and installs the sidecar atomically.
func (s *Service) runDownload(ctx context.Context, job Job, result *JobResult) (string, error) {
	var payload downloadPayload
	if err := s.store.JobPayload(ctx, job.ID, &payload); err != nil {
		return "", err
	}
	video, err := s.resolveVideo(ctx, job.VideoKind, job.VideoID)
	if err != nil {
		return "", err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return "", err
	}
	var chosen provider
	for _, item := range s.configuredProviders(cfg, video.Kind, manualSearch) {
		if item.ID() == payload.Request.ProviderID {
			chosen = item
			break
		}
	}
	if chosen == nil {
		return "", fmt.Errorf("%w: provider %q is not configured", ErrNotConfigured, payload.Request.ProviderID)
	}
	if payload.Replaces != nil && !s.stillReplaceable(ctx, video, *payload.Replaces, cfg) {
		return "kept " + payload.Replaces.Path + ": it changed after the better match was found", nil
	}
	if pause, ok := s.providerPauses(ctx)[chosen.ID()]; ok {
		err := errors.New(pausedMessage(chosen.Name(), pause))
		s.noteDownloadFailure(ctx, cfg, video, payload.Request, chosen, err)
		return "", err
	}
	s.jobProgress(ctx, job.ID, 10, "Downloading")
	// Bound the whole provider download: one API call plus the linked payload fetch.
	timeout := time.Duration(clamp(cfg.ProviderTimeoutSeconds, 5, 120, defaultProviderSecs)*3) * time.Second
	whisper, generated := chosen.(*whisperAI)
	if generated {
		if payload.Automatic {
			return "", fmt.Errorf("%w: Whisper subtitles are generated only from an explicit choice in Find", ErrInvalid)
		}
		// Only the job's own library video is sent, and a manual choice never becomes an upgrade candidate.
		whisper.job = &whisperJob{ffmpeg: cfg.Sync.FFmpegPath, video: sidecarAbsPath(video, video.Path), request: payload.Request,
			progress: func(percent int, detail string) { s.jobProgress(ctx, job.ID, percent, detail) }}
		timeout, payload.Request.MatchedBy = time.Duration(whisper.minutes)*time.Minute, ""
	}
	downloadCtx, cancelDownload := context.WithTimeout(ctx, timeout)
	defer cancelDownload()
	if napi, ok := chosen.(*napiProjekt); ok {
		// Keep the blocklist key stable if a new probe changes the frame rate.
		release, _ := s.videoMatch(downloadCtx, video)
		napi.videoFPS = release.FPS
	}
	if sub, ok := chosen.(*subSynchro); ok {
		sub.movie = &video
	}
	downloaded, err := chosen.Download(downloadCtx, payload.Request.FileID)
	if err != nil {
		s.noteDownloadFailure(ctx, cfg, video, payload.Request, chosen, err)
		return "", err
	}
	s.clearProviderError(chosen.ID(), downloaded.Remaining, downloaded.ResetAt)
	if payload.Member != "" {
		downloaded, err = keepMember(downloaded, payload.Member)
	}
	if err == nil {
		downloaded, err = prepareDownload(downloaded, video, payload.Request)
	}
	if err != nil {
		s.noteDownloadFailure(ctx, cfg, video, payload.Request, chosen, err)
		return "", err
	}
	// Generated cues are already timed to the audio they came from.
	timing := ""
	if !generated {
		timing = s.autoSync(ctx, cfg, job.ID, video, payload.Request, &downloaded, result)
	}
	target := PublishTarget{
		RootPath: video.rootPath, VideoPath: video.Path,
		Language: payload.Request.Language, Forced: payload.Request.Forced, HI: payload.Request.HI,
		Format: cmp.Or(downloaded.Format, FormatSRT), Source: "provider:" + chosen.ID(), Data: downloaded.Data,
	}
	// Uploads, removals and edits can happen during a provider request or timing correction.
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	blocked, err := s.store.Blocked(ctx, video.Kind, video.ID)
	if err != nil {
		return "", err
	}
	if blocked[chosen.ID()+"/"+payload.Request.FileID] {
		return "", fmt.Errorf("%w: this subtitle was removed while the download was pending", ErrConflict)
	}
	if payload.Replaces != nil {
		latest, err := s.store.Config(ctx)
		if err != nil {
			return "", err
		}
		if !s.stillReplaceable(ctx, video, *payload.Replaces, latest) {
			return "kept " + payload.Replaces.Path + ": no longer eligible for upgrade", nil
		}
	}
	if payload.Automatic {
		rel, err := publishRel(video.Path, target)
		if err != nil {
			return "", err
		}
		if payload.Replaces == nil || payload.Replaces.Path != rel {
			if _, err := os.Lstat(sidecarAbsPath(video, rel)); !errors.Is(err, fs.ErrNotExist) {
				return "kept " + rel + ": a subtitle was saved there while the download waited", nil
			}
		}
	}
	sidecar, err := PublishSidecar(ctx, target)
	if err != nil {
		return "", err
	}
	sidecar.Kind, sidecar.VideoID = video.Kind, video.ID
	sidecar.Score, sidecar.MatchedBy = payload.Request.Score, payload.Request.MatchedBy
	sidecar.ProviderID, sidecar.FileID = chosen.ID(), payload.Request.FileID
	if sidecar.MatchedBy == matchRelease || sidecar.MatchedBy == matchTitle {
		sidecar.downloadDigest = fmt.Sprintf("%x", sha256.Sum256(downloaded.Data))
	}
	if result.Sync != "" {
		sidecar.SyncOffset, sidecar.FramerateCorrected = &result.Offset, result.Scale != 1
	}
	if err := s.store.UpsertSidecar(ctx, sidecar); err != nil {
		return "", err
	}
	action := "downloaded"
	if payload.Replaces != nil {
		action = "upgraded"
		// A better match in another format lands beside the old file, which is recycled like a same-name replacement.
		if payload.Replaces.Path != sidecar.Path {
			if err := s.recycleSidecar(ctx, video, payload.Replaces.Path, false); err != nil {
				s.logger.Warn("subtitles: replaced subtitle could not be recycled", "path", payload.Replaces.Path, "error", err)
			}
		}
	}
	// Reconcile wanted variants immediately so HI/region matches and cutoffs update before the next scan.
	background, cancel := context.WithTimeout(context.Background(), jobWriteTimeout)
	defer cancel()
	_ = s.reconcileWanted(background, video.Kind, video.ID)
	detail := fmt.Sprintf("installed %s from %s", sidecar.Path, chosen.Name())
	if downloaded.FileName != "" {
		detail = fmt.Sprintf("%s (%s)", detail, truncate(downloaded.FileName, 120))
	}
	if downloaded.Remaining > 0 {
		detail = fmt.Sprintf("%s; %d provider downloads remain today", detail, downloaded.Remaining)
	}
	if timing != "" {
		detail = timing + "; " + detail
	}
	_ = s.store.Event(background, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: action,
		Language: payload.Request.Language, Message: detail,
	})
	s.announce(video, fmt.Sprintf("Downloaded %s from %s", path.Base(sidecar.Path), chosen.Name()))
	return detail, nil
}

// stillReplaceable reports whether the provider download an upgrade replaces is still the untouched file it was.
func (s *Service) stillReplaceable(ctx context.Context, video Video, replaced replacedSidecar, cfg Config) bool {
	if !cfg.Enabled || !cfg.AutoSearch || !cfg.AutoDownload {
		return false
	}
	current, err := s.store.Sidecar(ctx, video.Kind, video.ID, replaced.Path)
	// A machine translation gives way to any provider subtitle for as long as it stays untouched.
	upgrade := err == nil && current.Source != sourceTranslated
	if err != nil || current.downloadDigest == "" || current.downloadDigest != replaced.Digest || current.ProviderID != replaced.ProviderID ||
		current.FileID != replaced.FileID || (upgrade && (cfg.UpgradeDays <= 0 || current.UpdatedAt.Before(time.Now().AddDate(0, 0, -cfg.UpgradeDays)))) {
		return false
	}
	data, err := readSubtitleFile(video.rootPath, replaced.Path)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == replaced.Digest
}

// autoSync aligns a provider download that did not match by file hash to the audio and describes the outcome.
// A skipped, rejected or failed alignment keeps the downloaded file and never fails the download.
func (s *Service) autoSync(ctx context.Context, cfg Config, jobID string, video Video, request DownloadRequest, downloaded *Downloaded, result *JobResult) string {
	if !cfg.AutoSync || request.MatchedBy == matchHash {
		return ""
	}
	var reason string
	if request.Forced {
		reason = "forced subtitles are too sparse to align"
	} else if _, err := resolveHelper(cfg.Sync.HelperPath); err != nil {
		reason = "ffsubsync is not available"
	} else if _, err := resolveFFmpeg(cfg.Sync.FFmpegPath); err != nil {
		reason = "ffmpeg is not available"
	} else {
		s.jobProgress(ctx, jobID, 50, "Syncing")
		err := alignDownload(ctx, cfg, video, downloaded, result)
		if err == nil {
			corrected := ""
			if result.Scale != 1 {
				corrected = ", frame rate corrected"
			}
			return fmt.Sprintf("synced to the audio (offset %.3fs%s)", result.Offset, corrected)
		}
		reason = publicError(err)
		if ctx.Err() != nil {
			reason = "the job was cancelled"
		}
	}
	result.SyncSkipped = reason
	return "sync skipped: " + reason
}

// Align only timestamps in private storage, then publish once in the original subtitle format.
func alignDownload(ctx context.Context, cfg Config, video Video, downloaded *Downloaded, result *JobResult) error {
	doc, err := ParseDocument(downloaded.Data)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "constellarr-timing-")
	if err != nil {
		return errors.New("subtitles: a timing directory could not be created")
	}
	defer os.RemoveAll(work)
	input := filepath.Join(work, "input.srt")
	source := doc.Cues()
	if err := writeTimingFile(input, source); err != nil {
		return err
	}
	opts := syncOptions(cfg, video, SyncRequest{Mode: "audio", MinScore: cfg.Sync.MinScore}, input)
	synced, output, err := RunSync(ctx, opts)
	if err != nil {
		return err
	}
	aligned, err := ParseDocument(output)
	if err != nil || len(aligned.cues) != len(source) {
		return ErrLowQualitySync
	}
	cues := aligned.Cues()
	if !normalizeTiming(source, cues, synced.Scale, opts.MaxOffset, time.Millisecond) {
		return ErrLowQualitySync
	}
	data, err := doc.rewrite(func(i int, _, _ time.Duration) (time.Duration, time.Duration) {
		return cues[i].Start, cues[i].End
	})
	if err != nil {
		return err
	}
	downloaded.Data = data
	result.Sync, result.Offset, result.Scale = synced.Mode, synced.Offset, synced.Scale
	return nil
}

func (s *Service) noteDownloadFailure(ctx context.Context, cfg Config, video Video, request DownloadRequest, chosen provider, err error) {
	message := publicError(err)
	_ = s.store.RecordFailure(ctx, video.Kind, video.ID, request.Language, chosen.ID(), message)
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: "download-failed",
		Language: request.Language, Message: message,
	})
	switch {
	case errors.Is(err, ErrQuota), errors.Is(err, ErrRateLimited):
		s.noteProviderError(chosen.ID(), err)
		s.pauseProvider(ctx, chosen.ID(), err)
	}
	rows, _ := queryWanted(ctx, s.pool, `WHERE video_kind = ?1 AND video_id = ?2 AND language = ?3 AND forced = ?4`,
		video.Kind, video.ID, request.Language, request.Forced)
	for _, row := range rows[videoKey(video.Kind, video.ID)] {
		s.markMiss(ctx, cfg, row, message)
	}
}

// retryDelay backs off the searches of a variant nothing was found for: the retry interval, then 6 hours, a day, and weekly.
func retryDelay(cfg Config, attempts int) time.Duration {
	steps := []time.Duration{time.Duration(clamp(cfg.RetryMinutes, 5, 1440, defaultRetryMinutes)) * time.Minute, 6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}
	return max(steps[0], steps[min(attempts, len(steps)-1)])
}

// markMiss schedules the next search of a wanted variant; while every provider for it is paused, it waits without counting an attempt.
func (s *Service) markMiss(ctx context.Context, cfg Config, item Wanted, message string) {
	if resume, paused := s.allPaused(ctx, cfg, item.Kind, automaticSearch); paused {
		_ = s.store.DeferWanted(ctx, item, message, resume)
		return
	}
	_ = s.store.MarkWantedAttempt(ctx, item, searchStatus(item), message, s.store.now().Add(retryDelay(cfg, item.Attempts)))
}

// searchStatus is the wanted status a search of the variant records its attempt under.
func searchStatus(item Wanted) string {
	if item.Status == sourceTranslated {
		return sourceTranslated
	}
	return "wanted"
}

// autoSearchItem searches one wanted variant and queues the best result above the cutoff.
func (s *Service) autoSearchItem(ctx context.Context, cfg Config, item Wanted) {
	video, err := s.catalog.Video(ctx, item.Kind, item.VideoID)
	if err != nil {
		s.markMiss(ctx, cfg, item, "video file is not available")
		return
	}
	pref, wanted := s.variantPreference(ctx, cfg, video, item.Language, item.Forced, item.HI)
	if !wanted {
		return
	}
	var replaces *replacedSidecar
	if item.Status == sourceTranslated {
		replaces = s.machineTranslation(ctx, video, pref)
	}
	outcome := s.searchVariants(ctx, cfg, video, []LanguagePreference{pref}, verifiedSearch)
	// A provider subtitle above the cutoff beats a machine translation, whatever it matched by, unless its provider only offers verified results.
	best, message := pickResult(cfg, outcome, func(r Result) bool { return r.automatic || (replaces != nil && !r.verifiedOnly) })
	unusable := message != ""
	if !cfg.AutoDownload && len(outcome.Results) > 0 {
		message = fmt.Sprintf("automatic download is off; best result scored %d", outcome.Results[0].Score)
	}
	if unusable && (len(outcome.Results) > 0 || len(outcome.Warnings) == 0) {
		if note := s.autoTranslate(ctx, cfg, video, item, pref); note != "" {
			message += "; " + note
		}
	}
	if message != "" {
		s.markMiss(ctx, cfg, item, message)
		return
	}
	job, err := s.enqueueDownload(ctx, video, automaticRequest(best, pref, replaces), "")
	if err != nil {
		s.markMiss(ctx, cfg, item, publicError(err))
		return
	}
	retry := s.store.now().Add(time.Duration(clamp(cfg.SearchIntervalHours, 1, 168, defaultSearchHours)) * time.Hour)
	_ = s.store.MarkWantedAttempt(ctx, item, searchStatus(item), "", retry)
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: "queued",
		Language: item.Language, Message: fmt.Sprintf("queued %s (score %d by %s, job %s)", best.FileName, best.Score, best.MatchedBy, job.ID),
	})
}

// Sync queues a subtitle timing job.
func (s *Service) Sync(ctx context.Context, kind, id string, request SyncRequest) (Job, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return Job{}, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return Job{}, err
	}
	request.Mode = strings.ToLower(strings.TrimSpace(request.Mode))
	request.Path, err = s.validateSidecarInput(video, request.Path)
	if err != nil {
		return Job{}, err
	}
	switch request.Mode {
	case "offset":
		if request.OffsetSeconds == 0 {
			return Job{}, fmt.Errorf("%w: enter a non-zero offset", ErrInvalid)
		}
		if request.OffsetSeconds < -600 || request.OffsetSeconds > 600 {
			return Job{}, fmt.Errorf("%w: offset must be between -600 and 600 seconds", ErrInvalid)
		}
	case "fps":
		if request.FPSFrom < 1 || request.FPSFrom > 240 || request.FPSTo < 1 || request.FPSTo > 240 {
			return Job{}, fmt.Errorf("%w: frame rates must be between 1 and 240", ErrInvalid)
		}
	case "audio":
		request.ReferencePath = ""
		if request.AudioStream != nil && (*request.AudioStream < -1 || *request.AudioStream > cfg.Sync.MaxEmbeddedStreamIndex) {
			return Job{}, fmt.Errorf("%w: audio stream index is out of range", ErrInvalid)
		}
	case "reference", "advanced":
		request.ReferencePath, err = s.validateReference(video, request.ReferencePath)
		if err != nil {
			return Job{}, err
		}
		if request.Mode == "advanced" && request.ReferencePath == request.Path {
			return Job{}, fmt.Errorf("%w: choose a different subtitle as the reference", ErrInvalid)
		}
	default:
		return Job{}, fmt.Errorf("%w: sync mode must be offset, fps, audio, reference, or advanced", ErrInvalid)
	}
	if request.MaxOffset < 0 || request.MaxOffset > 600 {
		return Job{}, fmt.Errorf("%w: max offset must be between 0 and 600 seconds", ErrInvalid)
	}
	request.VAD = strings.ToLower(strings.TrimSpace(request.VAD))
	if request.VAD != "" && !allowedVAD[request.VAD] {
		return Job{}, fmt.Errorf("%w: unsupported VAD %q", ErrInvalid, request.VAD)
	}
	payload, err := json.Marshal(syncPayload{Request: request})
	if err != nil {
		return Job{}, fmt.Errorf("%w: sync request could not be encoded", ErrInvalid)
	}
	job, err := s.store.CreateJob(ctx, Job{
		Kind: "sync", VideoKind: video.Kind, VideoID: video.ID,
		Detail: fmt.Sprintf("queued %s sync for %s", request.Mode, path.Base(request.Path)),
	}, payload)
	if err != nil {
		return Job{}, err
	}
	s.wakeup()
	return job, nil
}

// runSync executes one synchronization and publishes or stages the result.
func (s *Service) runSync(ctx context.Context, job Job, result *JobResult) (string, error) {
	var payload syncPayload
	if err := s.store.JobPayload(ctx, job.ID, &payload); err != nil {
		return "", err
	}
	request := payload.Request
	video, err := s.resolveVideo(ctx, job.VideoKind, job.VideoID)
	if err != nil {
		return "", err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return "", err
	}
	inputRel, err := s.validateSidecarInput(video, request.Path)
	if err != nil {
		return "", err
	}
	options := syncOptions(cfg, video, request, sidecarAbsPath(video, inputRel))
	if request.Mode == "reference" || request.Mode == "advanced" {
		reference, err := s.validateReference(video, request.ReferencePath)
		if err != nil {
			return "", err
		}
		options.Reference = sidecarAbsPath(video, reference)
	}
	if request.Mode == "audio" || request.Mode == "reference" {
		// Give the external helper private UTF-8 copies of both subtitle tracks.
		work, err := os.MkdirTemp("", "constellarr-decoded-")
		if err != nil {
			return "", errors.New("subtitles: a working directory could not be created")
		}
		defer os.RemoveAll(work)
		stage := func(file *string, name string) error {
			doc, err := timingDocument(ctx, video.rootPath, video.Path, *file)
			if err != nil {
				return err
			}
			dir := filepath.Join(work, name)
			if err := os.Mkdir(dir, 0700); err != nil {
				return errors.New("subtitles: a working directory could not be created")
			}
			*file = filepath.Join(dir, filepath.Base(*file))
			if err := os.WriteFile(*file, doc.data, 0600); err != nil {
				return errors.New("subtitles: the decoded subtitle could not be staged")
			}
			return nil
		}
		if err := stage(&options.Input, "input"); err != nil {
			return "", err
		}
		if request.Mode == "reference" {
			if err := stage(&options.Reference, "reference"); err != nil {
				return "", err
			}
		}
	}
	if request.Mode == "advanced" {
		options.MinScore = firstNonZero(request.MinScore, cfg.Sync.MinScore)
		options.progress = func(percent int, detail string) {
			s.jobProgress(ctx, job.ID, percent, advancedTimingPrefix+detail)
		}
	}
	synced, output, err := RunSync(ctx, options)
	if err != nil {
		return "", err
	}
	result.Sync, result.Offset, result.Scale = request.Mode, synced.Offset, synced.Scale
	if request.Mode == "advanced" && !synced.Changed {
		return synced.Detail, nil
	}
	parsed, err := ParseDocument(output)
	if err != nil {
		return "", err
	}
	name, _ := ParseSidecarName(video.Path, path.Base(inputRel))
	if request.Preview || request.Mode == "advanced" {
		detail := request.Mode
		if request.Mode == "advanced" {
			detail = synced.Detail
		}
		staged, err := s.store.SaveOutput(ctx, Output{
			JobID: job.ID, VideoKind: video.Kind, VideoID: video.ID,
			Language: name.Language, Forced: name.Forced, HI: name.HI, Format: string(parsed.Format),
			OriginPath: inputRel, TargetPath: inputRel, Payload: string(output),
			Detail: detail + " sync preview",
		})
		if err != nil {
			return "", err
		}
		result.OutputID = staged.ID
		return fmt.Sprintf("%s; review output %s", synced.Detail, staged.ID), nil
	}
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	sidecar, err := PublishSidecar(ctx, PublishTarget{
		RootPath: video.rootPath, VideoPath: video.Path, Language: name.Language,
		Forced: name.Forced, HI: name.HI, Format: parsed.Format, Source: "sync",
		Data: output, Path: inputRel,
	})
	if err != nil {
		return "", err
	}
	sidecar.Kind, sidecar.VideoID = video.Kind, video.ID
	s.keepProviderFile(ctx, &sidecar)
	if err := s.store.UpsertSidecar(ctx, sidecar); err != nil {
		return "", err
	}
	detail := fmt.Sprintf("synced %s: %s (offset %.3fs, scale %.4f)", sidecar.Path, synced.Detail, synced.Offset, synced.Scale)
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: "synced",
		Language: name.Language, Message: detail,
	})
	s.announce(video, "Retimed "+path.Base(sidecar.Path))
	return detail, nil
}

// syncOptions resolves one timing request against the configured limits; audio mode aligns to the video itself.
func syncOptions(cfg Config, video Video, request SyncRequest, input string) SyncOptions {
	options := SyncOptions{
		Mode:            request.Mode,
		Input:           input,
		Offset:          request.OffsetSeconds,
		FPSFrom:         request.FPSFrom,
		FPSTo:           request.FPSTo,
		MaxOffset:       firstNonZero(request.MaxOffset, cfg.Sync.MaxOffsetSeconds),
		MinScore:        request.MinScore,
		QualityMaxOff:   cfg.Sync.QualityMaxOffsetSecs,
		MaxFramerateDev: cfg.Sync.MaxFramerateDeviation,
		NoFixFramerate:  request.NoFixFramerate,
		GoldenSection:   request.GoldenSection,
		VAD:             firstNonEmpty(request.VAD, cfg.Sync.VAD),
		AudioStream:     audioStreamIndex(request.AudioStream),
		AudioSeconds:    cfg.Sync.AudioReferenceSeconds,
		TimeoutSeconds:  cfg.Sync.TimeoutSeconds,
		HelperPath:      cfg.Sync.HelperPath,
		FFmpegPath:      cfg.Sync.FFmpegPath,
		RootPath:        video.rootPath,
		VideoPath:       video.Path,
	}
	if request.Mode == "audio" {
		options.Reference = sidecarAbsPath(video, video.Path)
	}
	return options
}

// Translate queues an AI translation that is staged for review before it is saved.
func (s *Service) Translate(ctx context.Context, kind, id string, request TranslateRequest) (Job, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return Job{}, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return Job{}, err
	}
	if _, err := s.translatorFor(cfg); err != nil {
		return Job{}, err
	}
	language, ok := NormalizeLanguage(request.Language)
	if !ok {
		return Job{}, fmt.Errorf("%w: choose a target language", ErrInvalid)
	}
	request.Language = language
	request.Path, err = s.validateSidecarInput(video, request.Path)
	if err != nil {
		return Job{}, err
	}
	if request.SourceLanguage != "" {
		if source, ok := NormalizeLanguage(request.SourceLanguage); ok {
			request.SourceLanguage = source
		} else {
			request.SourceLanguage = ""
		}
	}
	payload, err := json.Marshal(translatePayload{
		Path: request.Path, Language: request.Language, SourceLanguage: request.SourceLanguage,
	})
	if err != nil {
		return Job{}, fmt.Errorf("%w: translation request could not be encoded", ErrInvalid)
	}
	job, err := s.store.CreateJob(ctx, Job{
		Kind: "translate", VideoKind: video.Kind, VideoID: video.ID, Language: request.Language,
		Detail: fmt.Sprintf("queued %s translation of %s", request.Language, path.Base(request.Path)),
	}, payload)
	if err != nil {
		return Job{}, err
	}
	s.wakeup()
	return job, nil
}

func (s *Service) runTranslate(ctx context.Context, job Job, result *JobResult) (string, error) {
	var payload translatePayload
	if err := s.store.JobPayload(ctx, job.ID, &payload); err != nil {
		return "", err
	}
	video, err := s.resolveVideo(ctx, job.VideoKind, job.VideoID)
	if err != nil {
		return "", err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return "", err
	}
	if payload.Automatic && (!cfg.Enabled || !cfg.AI.Enabled || !cfg.AI.AutoTranslate) {
		return "skipped: Translate when nothing is found was turned off", nil
	}
	if payload.Automatic && !s.stillWanted(ctx, video, payload) {
		return "skipped: the language is no longer missing", nil
	}
	translator, err := s.translatorFor(cfg)
	if err != nil {
		return "", err
	}
	data, inputRel, err := s.translationInput(ctx, cfg, video, payload)
	if err != nil {
		return "", err
	}
	document, err := ParseDocument(data)
	if err != nil {
		return "", err
	}
	progress := func(done, total int) {
		percent := 5
		if total > 0 {
			percent = 5 + (done*90)/total
		}
		s.jobProgress(ctx, job.ID, percent, fmt.Sprintf("translated %d of %d chunks", done, total))
	}
	output, translated, err := TranslateDocument(ctx, translator, document, TranslateRequest{
		Language: payload.Language, SourceLanguage: payload.SourceLanguage,
	}, cfg.AI, progress)
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			return "", fmt.Errorf("%w: set up the shared AI provider in Connections", ErrNoTranslator)
		}
		return "", err
	}
	if payload.Automatic {
		return s.publishTranslation(ctx, video, payload, document.Format, output, translated, result)
	}
	name, _ := ParseSidecarName(video.Path, path.Base(inputRel))
	staged, err := s.store.SaveOutput(ctx, Output{
		JobID: job.ID, VideoKind: video.Kind, VideoID: video.ID,
		Language: payload.Language, Forced: name.Forced, HI: name.HI, Format: string(document.Format),
		OriginPath: inputRel, Payload: string(output),
		Detail: fmt.Sprintf("%s translation of %s", payload.Language, path.Base(inputRel)),
	})
	if err != nil {
		return "", err
	}
	detail := fmt.Sprintf("translated %d cues into %s with %d requests and %d tokens; review output %s",
		translated.Cues, payload.Language, translated.Requests, translated.Tokens, staged.ID)
	result.Cues, result.OutputID = translated.Cues, staged.ID
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: "translated",
		Language: payload.Language, Message: detail,
	})
	return detail, nil
}

// Extract queues extraction of an embedded subtitle stream.
func (s *Service) Extract(ctx context.Context, kind, id string, request ExtractRequest) (Job, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return Job{}, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return Job{}, err
	}
	if request.StreamIndex < 0 || request.StreamIndex > cfg.Sync.MaxEmbeddedStreamIndex {
		return Job{}, fmt.Errorf("%w: subtitle stream index is out of range", ErrInvalid)
	}
	if request.Language != "" {
		language, ok := NormalizeLanguage(request.Language)
		if !ok {
			return Job{}, fmt.Errorf("%w: unsupported language code %q", ErrInvalid, request.Language)
		}
		request.Language = language
	}
	payload, err := json.Marshal(extractPayload{
		StreamIndex: request.StreamIndex, Language: request.Language, Preview: request.Preview,
		Forced: request.Forced, HI: request.HI,
	})
	if err != nil {
		return Job{}, fmt.Errorf("%w: extraction request could not be encoded", ErrInvalid)
	}
	job, err := s.store.CreateJob(ctx, Job{
		Kind: "extract", VideoKind: video.Kind, VideoID: video.ID, Language: request.Language,
		Detail: fmt.Sprintf("queued extraction of subtitle stream %d", request.StreamIndex),
	}, payload)
	if err != nil {
		return Job{}, err
	}
	s.wakeup()
	return job, nil
}

func (s *Service) runExtract(ctx context.Context, job Job, result *JobResult) (string, error) {
	var payload extractPayload
	if err := s.store.JobPayload(ctx, job.ID, &payload); err != nil {
		return "", err
	}
	video, err := s.resolveVideo(ctx, job.VideoKind, job.VideoID)
	if err != nil {
		return "", err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return "", err
	}
	streams, err := s.videoStreams(ctx, cfg, video)
	if err != nil {
		return "", err
	}
	var chosen Stream
	found := false
	for _, stream := range streams {
		if stream.Index == payload.StreamIndex && stream.Type == "subtitle" {
			chosen, found = stream, true
			break
		}
	}
	if !found {
		return "", fmt.Errorf("%w: subtitle stream %d does not exist", ErrNotFound, payload.StreamIndex)
	}
	language := payload.Language
	if language == "" {
		language = chosen.Language
	}
	if language == "" {
		return "", fmt.Errorf("%w: the embedded stream has no language tag; choose one", ErrInvalid)
	}
	normalized, ok := NormalizeLanguage(language)
	if !ok {
		return "", fmt.Errorf("%w: unsupported language code %q", ErrInvalid, language)
	}
	// Stream disposition and title hints define the variant unless the request overrides them.
	forced, hi := chosen.Forced, chosen.HI
	if payload.Forced != nil {
		forced = *payload.Forced
	}
	if payload.HI != nil {
		hi = *payload.HI
	}
	variant := variantDetail(normalized, forced, hi)
	result.Track = &payload.StreamIndex
	data, err := extractStream(ctx, cfg, video, payload.StreamIndex)
	if err != nil {
		return "", err
	}
	document, err := ParseDocument(data)
	if err != nil {
		return "", err
	}
	if payload.Preview {
		staged, err := s.store.SaveOutput(ctx, Output{
			JobID: job.ID, VideoKind: video.Kind, VideoID: video.ID, Language: normalized,
			Forced: forced, HI: hi, Format: string(document.Format), Payload: string(data),
			Detail: fmt.Sprintf("embedded stream %d (%s)", payload.StreamIndex, variant),
		})
		if err != nil {
			return "", err
		}
		result.OutputID = staged.ID
		return fmt.Sprintf("extracted stream %d (%s); review output %s", payload.StreamIndex, variant, staged.ID), nil
	}
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	sidecar, err := PublishSidecar(ctx, PublishTarget{
		RootPath: video.rootPath, VideoPath: video.Path, Language: normalized,
		Forced: forced, HI: hi, Format: document.Format, Source: "embedded", Data: data,
	})
	if err != nil {
		return "", err
	}
	sidecar.Kind, sidecar.VideoID = video.Kind, video.ID
	if err := s.store.UpsertSidecar(ctx, sidecar); err != nil {
		return "", err
	}
	_ = s.reconcileWanted(ctx, video.Kind, video.ID)
	detail := fmt.Sprintf("extracted stream %d (%s) to %s", payload.StreamIndex, variant, sidecar.Path)
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: "extracted", Language: normalized, Message: detail,
	})
	s.announce(video, "Extracted "+path.Base(sidecar.Path))
	return detail, nil
}

// extractStream reads one embedded subtitle stream as SRT through a private temporary file.
func extractStream(ctx context.Context, cfg Config, video Video, index int) ([]byte, error) {
	work, err := os.CreateTemp("", "constellarr-extract-*.srt")
	if err != nil {
		return nil, errors.New("subtitles: a temporary file could not be created")
	}
	outputPath := work.Name()
	work.Close()
	defer os.Remove(outputPath)
	if err := ExtractEmbeddedSubtitle(ctx, cfg.Sync.FFmpegPath, sidecarAbsPath(video, video.Path), index, outputPath); err != nil {
		return nil, err
	}
	return readBoundedFile(ctx, outputPath)
}

// Streams lists embedded audio and subtitle streams of one video.
func (s *Service) Streams(ctx context.Context, kind, id string) ([]Stream, error) {
	video, err := s.catalog.Video(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return nil, err
	}
	streams, err := s.videoStreams(ctx, cfg, video)
	if errors.Is(err, ErrUnavailable) && !probeAvailable(cfg.Sync.FFmpegPath) {
		return []Stream{}, nil
	}
	return streams, err
}

// videoStreams answers from the stored probe of the current file and probes again only after the file changed.
func (s *Service) videoStreams(ctx context.Context, cfg Config, video Video) ([]Stream, error) {
	path := sidecarAbsPath(video, video.Path)
	info, err := videoFileInfo(video)
	if err != nil {
		return nil, err
	}
	if _, err := resolveFFprobe(cfg.Sync.FFmpegPath); err != nil {
		return nil, err
	}
	record, ok, err := s.store.VideoTracks(ctx, video.Kind, video.ID)
	if err != nil {
		return nil, err
	}
	if ok && record.current(path, info) {
		if record.Error != "" {
			return nil, errors.New(record.Error)
		}
		return record.Streams, nil
	}
	record, probeErr := probeTracks(ctx, cfg.Sync.FFmpegPath, video, path, info)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.store.SaveTracks(ctx, record); err != nil {
		return nil, err
	}
	if s.reconcileWanted(ctx, video.Kind, video.ID) == nil {
		events.Publish(events.Subtitles, video.ID)
	}
	return record.Streams, probeErr
}

func (s *Service) Output(ctx context.Context, id string) (Output, error) {
	if strings.TrimSpace(id) == "" || len(id) > 128 {
		return Output{}, fmt.Errorf("%w: output id is invalid", ErrInvalid)
	}
	return s.store.Output(ctx, id)
}

// ApplyOutput installs a reviewed output as its sidecar, recycling any previous file.
func (s *Service) ApplyOutput(ctx context.Context, id string) (Sidecar, error) {
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	output, err := s.store.Output(ctx, id)
	if err != nil {
		return Sidecar{}, err
	}
	if output.Status != "pending" {
		return Sidecar{}, fmt.Errorf("%w: this output was already reviewed", ErrConflict)
	}
	video, err := s.resolveVideo(ctx, output.VideoKind, output.VideoID)
	if err != nil {
		return Sidecar{}, err
	}
	data := []byte(output.Payload)
	document, err := ParseDocument(data)
	if err != nil {
		return Sidecar{}, fmt.Errorf("%w: stored output is no longer valid", ErrInvalid)
	}
	if strings.HasPrefix(output.Detail, advancedTimingPrefix) {
		current, err := timingDocument(ctx, video.rootPath, video.Path, output.OriginPath)
		if err != nil {
			return Sidecar{}, err
		}
		if !current.matchesTimingPreview(document) {
			return Sidecar{}, fmt.Errorf("%w: the subtitle changed since the preview. Run advanced timing again", ErrConflict)
		}
	}
	target := PublishTarget{
		RootPath: video.rootPath, VideoPath: video.Path,
		Language: output.Language, Forced: output.Forced, HI: output.HI,
		Format: document.Format, Source: "review", Data: data,
	}
	if output.TargetPath != "" {
		if _, err := cleanRel(output.TargetPath); err != nil {
			return Sidecar{}, err
		}
		target.Path = output.TargetPath
	}
	sidecar, err := PublishSidecar(ctx, target)
	if err != nil {
		return Sidecar{}, err
	}
	sidecar.Kind, sidecar.VideoID = video.Kind, video.ID
	if output.TargetPath != "" {
		s.keepProviderFile(ctx, &sidecar)
		_ = s.store.DeleteSidecar(ctx, video.Kind, video.ID, output.TargetPath, false)
	}
	if err := s.store.UpsertSidecar(ctx, sidecar); err != nil {
		return Sidecar{}, err
	}
	if err := s.store.MarkOutputApplied(ctx, output.ID); err != nil {
		return Sidecar{}, err
	}
	// Reconcile wanted variants immediately instead of waiting for the next scan.
	_ = s.reconcileWanted(ctx, video.Kind, video.ID)
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: "applied",
		Language: output.Language, Message: "saved " + sidecar.Path,
	})
	s.announce(video, "Saved reviewed "+path.Base(sidecar.Path))
	return sidecar, nil
}

// DiscardOutput deletes a pending output without touching the subtitles on disk.
func (s *Service) DiscardOutput(ctx context.Context, id string) error {
	output, err := s.store.Output(ctx, id)
	if err != nil {
		return err
	}
	if output.Status != "pending" {
		return fmt.Errorf("%w: this output was already reviewed", ErrConflict)
	}
	if err := s.store.DeleteOutput(ctx, id); err != nil {
		return err
	}
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: output.VideoKind, VideoID: output.VideoID, Action: "discarded",
		Language: output.Language, Message: "discarded staged subtitle",
	})
	return nil
}

// validateSidecarInput ensures the subtitle belongs to the video and exists on disk.
func (s *Service) validateSidecarInput(video Video, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("%w: a subtitle file is required", ErrInvalid)
	}
	clean, err := ResolveRelativePath(video.rootPath, rel)
	if err != nil {
		return "", err
	}
	if err := ValidateSidecarPath(video.Path, clean); err != nil {
		return "", err
	}
	handle, err := library.Open(video.rootPath, clean)
	if err != nil {
		return "", fmt.Errorf("%w: subtitle file is not available", ErrNotFound)
	}
	info, statErr := handle.Stat()
	handle.Close()
	if statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", fmt.Errorf("%w: subtitle file is not usable", ErrInvalid)
	}
	return clean, nil
}

// validateReference accepts any subtitle file below the video's library root.
func (s *Service) validateReference(video Video, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("%w: choose a reference subtitle or audio track", ErrInvalid)
	}
	clean, err := ResolveRelativePath(video.rootPath, rel)
	if err != nil {
		return "", err
	}
	if _, ok := sidecarFormats[strings.ToLower(path.Ext(clean))]; !ok {
		return "", fmt.Errorf("%w: the reference must be a subtitle file", ErrInvalid)
	}
	handle, err := library.Open(video.rootPath, clean)
	if err != nil {
		return "", fmt.Errorf("%w: reference subtitle is not available", ErrNotFound)
	}
	info, statErr := handle.Stat()
	handle.Close()
	if statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", fmt.Errorf("%w: reference subtitle is not usable", ErrInvalid)
	}
	return clean, nil
}

// translatorFor returns the shared AI provider's translator once subtitle settings allow translation.
func (s *Service) translatorFor(cfg Config) (Translator, error) {
	if !cfg.AI.Enabled {
		return nil, fmt.Errorf("%w: enable Allow subtitle translation in Settings › Connections", ErrNoTranslator)
	}
	s.translatorMu.RLock()
	defer s.translatorMu.RUnlock()
	if s.translator == nil {
		return nil, fmt.Errorf("%w: set up the shared AI provider in Connections", ErrNoTranslator)
	}
	return s.translator, nil
}

// audioStreamIndex maps an omitted or negative selection to automatic.
func audioStreamIndex(stream *int) int {
	if stream == nil || *stream < 0 {
		return -1
	}
	return *stream
}

func firstNonZero(primary, fallback float64) float64 {
	if primary != 0 {
		return primary
	}
	return fallback
}

// variantDetail renders a language variant for job and history messages.
func variantDetail(language string, forced, hi bool) string {
	detail := language
	if forced {
		detail += " forced"
	}
	if hi {
		detail += " HI"
	}
	return detail
}

// sidecarAbsPath joins a validated relative path to its library root for ffmpeg and ffsubsync.
func sidecarAbsPath(video Video, rel string) string {
	return filepath.Join(video.rootPath, filepath.FromSlash(rel))
}

// keepProviderFile carries the provider file of a retimed subtitle, so removing it later still keeps that file out of searches.
func (s *Service) keepProviderFile(ctx context.Context, sidecar *Sidecar) {
	if previous, err := s.store.Sidecar(ctx, sidecar.Kind, sidecar.VideoID, sidecar.Path); err == nil {
		sidecar.ProviderID, sidecar.FileID = previous.ProviderID, previous.FileID
	}
}

// DeleteSidecarFile moves one subtitle file of a video into the library's recycle folder and forgets it;
// a provider download also stays out of the video's later searches.
func (s *Service) DeleteSidecarFile(ctx context.Context, kind, id, rel string) error {
	video, err := s.catalog.Video(ctx, kind, id)
	if err != nil {
		return err
	}
	if err := ValidateSidecarPath(video.Path, rel); err != nil {
		return err
	}
	clean, err := cleanRel(rel)
	if err != nil {
		return err
	}
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	return s.recycleSidecar(ctx, video, clean, true)
}

// recycleSidecar runs with libraryMu held through the move and database update.
func (s *Service) recycleSidecar(ctx context.Context, video Video, clean string, block bool) error {
	stored, _ := s.store.Sidecar(ctx, video.Kind, video.ID, clean)
	root, err := os.OpenRoot(video.rootPath)
	if err != nil {
		return fmt.Errorf("%w: library root is not readable", ErrUnsafe)
	}
	defer root.Close()
	if err := verifyNoSymlinks(root, clean); err != nil {
		return err
	}
	archived := ""
	if info, err := root.Lstat(clean); err == nil && info.Mode().IsRegular() {
		if archived, err = archivePrior(root, clean); err != nil {
			return fmt.Errorf("subtitles: recycling %s: %w", path.Base(clean), err)
		}
	} else if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: subtitle file is not usable", ErrInvalid)
	}
	// A file already gone from disk still leaves a stale row to remove.
	if err := s.store.DeleteSidecar(ctx, video.Kind, video.ID, clean, block); err != nil && (archived == "" || !errors.Is(err, ErrNotFound)) {
		return err
	}
	if !block {
		return nil // The upgrade records and announces the replacement.
	}
	_ = s.reconcileWanted(ctx, video.Kind, video.ID)
	name, _ := ParseSidecarName(video.Path, path.Base(clean))
	message := "removed " + clean
	if archived != "" {
		message = fmt.Sprintf("moved %s to %s", clean, archived)
	}
	if stored.FileID != "" {
		message += "; searches skip this provider file from now on"
	}
	_ = s.store.Event(ctx, HistoryEntry{Kind: video.Kind, VideoID: video.ID, Action: "deleted", Language: name.Language, Message: message})
	s.announce(video, "Deleted "+path.Base(clean))
	return nil
}

func (s *Service) removeForReplacement(ctx context.Context, video Video, clean string) (Sidecar, error) {
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	sidecar, err := s.store.Sidecar(ctx, video.Kind, video.ID, clean)
	if err != nil {
		return Sidecar{}, err
	}
	if sidecar.FileID == "" {
		return Sidecar{}, fmt.Errorf("%w: only a subtitle downloaded from a provider can be swapped; delete this one instead", ErrConflict)
	}
	return sidecar, s.recycleSidecar(ctx, video, clean, true)
}

// TryAnother recycles the download and queues the best remaining result at or above the cutoff for the same variant.
func (s *Service) TryAnother(ctx context.Context, kind, id, rel string) (TryAnotherResult, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return TryAnotherResult{}, err
	}
	if err := ValidateSidecarPath(video.Path, rel); err != nil {
		return TryAnotherResult{}, err
	}
	clean, err := cleanRel(rel)
	if err != nil {
		return TryAnotherResult{}, err
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return TryAnotherResult{}, err
	}
	// Exclude Whisper before deciding whether it is safe to recycle the current subtitle.
	cfg.Providers = slices.DeleteFunc(cfg.Providers, func(p Provider) bool { return p.Type == providerTypeWhisper })
	if len(s.configuredProviders(cfg, kind, manualSearch)) == 0 {
		return TryAnotherResult{}, fmt.Errorf("%w: connect a provider that supports Try another first", ErrNotConfigured)
	}
	// Hold the search slot so a scheduled search cannot queue the same variant between the removal and this search.
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if resume, paused := s.allPaused(ctx, cfg, kind, manualSearch); paused {
		return TryAnotherResult{}, fmt.Errorf("%w: all subtitle providers are paused until %s", ErrRateLimited, resume.UTC().Format("Jan 2 15:04 UTC"))
	}
	sidecar, err := s.removeForReplacement(ctx, video, clean)
	if err != nil {
		return TryAnotherResult{}, err
	}
	pref, _ := s.variantPreference(ctx, cfg, video, sidecar.Language, sidecar.Forced, sidecar.HI)
	// Record this search on the variant's wanted row, if the profile wants it, so a scheduled search does not repeat it at once.
	attempted := func(message string) {
		rows, _ := queryWanted(ctx, s.pool, `WHERE video_kind = ?1 AND video_id = ?2 AND language = ?3 AND forced = ?4`, kind, id, pref.Code, pref.Forced)
		for _, row := range rows[videoKey(kind, id)] {
			if message != "" {
				s.markMiss(ctx, cfg, row, message)
			} else {
				_ = s.store.MarkWantedAttempt(ctx, row, row.Status, "", s.store.now().Add(time.Duration(clamp(cfg.SearchIntervalHours, 1, 168, defaultSearchHours))*time.Hour))
			}
		}
	}
	best, message := pickResult(cfg, s.searchVariants(ctx, cfg, video, []LanguagePreference{pref}, manualSearch), nil)
	if message != "" {
		message = "No other subtitle met the minimum score. " + message
		attempted(message)
		_ = s.store.Event(ctx, HistoryEntry{Kind: kind, VideoID: id, Action: "try-another", Language: pref.Code, Message: message})
		return TryAnotherResult{Message: message}, nil
	}
	job, err := s.enqueueDownload(ctx, video, automaticRequest(best, pref, nil), "")
	if err != nil {
		return TryAnotherResult{}, err
	}
	attempted("")
	message = fmt.Sprintf("queued %s (score %d by %s)", cmp.Or(best.FileName, best.Release, "the next best subtitle"), best.Score, best.MatchedBy)
	_ = s.store.Event(ctx, HistoryEntry{Kind: kind, VideoID: id, Action: "queued", Language: pref.Code, Message: message + ", job " + job.ID})
	return TryAnotherResult{Job: &job, Message: message}, nil
}

// AllowAgain returns a removed provider result to a video's searches.
func (s *Service) AllowAgain(ctx context.Context, kind, id, providerID, fileID string) error {
	if providerID == "" || len(providerID) > maxProviderBytes || fileID == "" || len(fileID) > maxFileIDBytes {
		return fmt.Errorf("%w: a provider and file ID are required", ErrInvalid)
	}
	if _, err := s.catalog.Video(ctx, kind, id); err != nil {
		return err
	}
	if err := s.store.Allow(ctx, kind, id, providerID, fileID); err != nil {
		return err
	}
	return s.store.Event(ctx, HistoryEntry{Kind: kind, VideoID: id, Action: "allowed", Message: fmt.Sprintf("searches include file %s from %s again", fileID, providerID)})
}

// searchUpgrades looks once a day, inside the upgrade window, for a strictly better match for provider downloads and queues the replacement.
func (s *Service) searchUpgrades(ctx context.Context, cfg Config) {
	if cfg.UpgradeDays <= 0 || !cfg.AutoDownload {
		return
	}
	now := s.store.now()
	candidates, err := s.store.UpgradeCandidates(ctx, now.AddDate(0, 0, -cfg.UpgradeDays), now.Add(-24*time.Hour), 10)
	if err != nil {
		s.logger.Error("subtitles: upgrade candidates could not be read", "error", err)
		return
	}
	for _, current := range candidates {
		// Today's look waits for a provider to resume instead of being spent on paused ones.
		if _, paused := s.allPaused(ctx, cfg, current.Kind, automaticSearch); paused {
			continue
		}
		if ctx.Err() != nil || s.store.MarkUpgradeSearched(ctx, current) != nil {
			return
		}
		video, err := s.catalog.Video(ctx, current.Kind, current.VideoID)
		if err != nil {
			continue
		}
		pref, wanted := s.variantPreference(ctx, cfg, video, current.Language, current.Forced, current.HI)
		if !wanted || !hearingAllows(pref.HearingImpaired, current.HI) {
			continue
		}
		mode := automaticSearch
		if matchRank(current.MatchedBy) < matchRank(matchRelease) {
			mode = verifiedSearch
		}
		best, message := pickResult(cfg, s.searchVariants(ctx, cfg, video, []LanguagePreference{pref}, mode), func(result Result) bool {
			return result.automatic && matchRank(result.MatchedBy) > matchRank(current.MatchedBy) && (result.ProviderID != current.ProviderID || result.FileID != current.FileID)
		})
		if message != "" {
			continue
		}
		replaces := &replacedSidecar{Path: current.Path, ProviderID: current.ProviderID, FileID: current.FileID, Digest: current.downloadDigest}
		job, err := s.enqueueDownload(ctx, video, automaticRequest(best, pref, replaces), "")
		if err != nil {
			continue
		}
		_ = s.store.Event(ctx, HistoryEntry{
			Kind: video.Kind, VideoID: video.ID, Action: "queued", Language: pref.Code,
			Message: fmt.Sprintf("queued %s to replace %s: matched by %s instead of %s (job %s)", best.FileName, path.Base(current.Path), best.MatchedBy, cmp.Or(current.MatchedBy, "an unknown match"), job.ID),
		})
	}
}

// matchRank orders how a subtitle matched its video: hash over release over title.
func matchRank(matchedBy string) int {
	return slices.Index([]string{matchTitle, matchRelease, matchHash}, matchedBy)
}

// Upload validates a user-supplied subtitle and installs it next to the video like a provider download.
func (s *Service) Upload(ctx context.Context, kind, id string, request UploadRequest) (Sidecar, error) {
	video, err := s.resolveVideo(ctx, kind, id)
	if err != nil {
		return Sidecar{}, err
	}
	format, ok := sidecarFormats[strings.ToLower(path.Ext(request.FileName))]
	if !ok {
		return Sidecar{}, fmt.Errorf("%w: choose an .srt, .vtt, .ass or .ssa file", ErrInvalid)
	}
	language, ok := NormalizeLanguage(request.Language)
	if !ok {
		return Sidecar{}, fmt.Errorf("%w: choose the subtitle language", ErrInvalid)
	}
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	sidecar, err := PublishSidecar(ctx, PublishTarget{
		RootPath: video.rootPath, VideoPath: video.Path, Language: language,
		Forced: request.Forced, HI: request.HI, Format: format, Source: "upload", Data: request.Data,
	})
	if err != nil {
		return Sidecar{}, err
	}
	sidecar.Kind, sidecar.VideoID = video.Kind, video.ID
	if err := s.store.UpsertSidecar(ctx, sidecar); err != nil {
		return Sidecar{}, err
	}
	_ = s.reconcileWanted(ctx, video.Kind, video.ID)
	_ = s.store.Event(ctx, HistoryEntry{
		Kind: video.Kind, VideoID: video.ID, Action: "uploaded", Language: language,
		Message: fmt.Sprintf("installed %s from %s", sidecar.Path, truncate(path.Base(request.FileName), 120)),
	})
	s.announce(video, "Uploaded "+path.Base(sidecar.Path))
	return sidecar, nil
}

// SearchMissing searches providers now for the missing languages of a movie, a series or one season, and returns how many it queued.
func (s *Service) SearchMissing(ctx context.Context, request SearchMissingRequest) (int, error) {
	if (request.MovieID == "") == (request.SeriesID == "") {
		return 0, fmt.Errorf("%w: name a movie or a series", ErrInvalid)
	}
	if request.Season != nil && (request.SeriesID == "" || *request.Season < 0) {
		return 0, fmt.Errorf("%w: a season must be a non-negative number for a series", ErrInvalid)
	}
	kind := KindEpisode
	if request.MovieID != "" {
		kind = KindMovie
	}
	cfg, err := s.store.Config(ctx)
	if err != nil {
		return 0, err
	}
	if len(s.configuredProviders(cfg, kind, automaticSearch)) == 0 {
		return 0, fmt.Errorf("%w: connect a subtitle provider that supports automatic searches", ErrNotConfigured)
	}
	if migrating, err := holds.Active(ctx, s.pool); err != nil || migrating {
		return 0, fmt.Errorf("%w: subtitles wait until the library migration finishes", ErrConflict)
	}
	var videos []Video
	if kind == KindMovie {
		video, err := s.resolveVideo(ctx, KindMovie, request.MovieID)
		if err != nil {
			return 0, err
		}
		videos = []Video{video}
	} else if videos, err = s.seriesVideos(ctx, request.SeriesID, request.Season); err != nil {
		return 0, err
	}
	wanted, err := queryWanted(ctx, s.pool, `WHERE video_kind = ?1 AND status = 'wanted'`, kind)
	if err != nil {
		return 0, err
	}
	items := []Wanted{}
	for _, video := range videos {
		items = append(items, wanted[videoKey(video.Kind, video.ID)]...)
	}
	if len(items) == 0 {
		return 0, nil
	}
	err = s.track(scanTimeout, func(ctx context.Context) {
		s.searchMu.Lock()
		defer s.searchMu.Unlock()
		for _, item := range items {
			if ctx.Err() != nil {
				return
			}
			s.autoSearchItem(ctx, cfg, item)
		}
	})
	return len(items), err
}

// SeriesSubtitles returns the subtitle state of every episode of a series that has a file, in one pass.
func (s *Service) SeriesSubtitles(ctx context.Context, seriesID string) ([]EpisodeSubtitles, error) {
	videos, err := s.seriesVideos(ctx, seriesID, nil)
	if err != nil {
		return nil, err
	}
	if len(videos) == 0 {
		return []EpisodeSubtitles{}, nil
	}
	sidecars, err := querySidecars(ctx, s.pool, `WHERE video_kind = ?1`, KindEpisode)
	if err != nil {
		return nil, err
	}
	wanted, err := queryWanted(ctx, s.pool, `WHERE video_kind = ?1`, KindEpisode)
	if err != nil {
		return nil, err
	}
	tracks, err := s.store.queryTracks(ctx, `WHERE video_kind = ?1`, KindEpisode)
	if err != nil {
		return nil, err
	}
	out := make([]EpisodeSubtitles, 0, len(videos))
	for _, video := range videos {
		key := videoKey(video.Kind, video.ID)
		item := EpisodeSubtitles{VideoID: video.ID, Sidecars: sidecars[key], Embedded: []Stream{}, Wanted: wanted[key]}
		if item.Sidecars == nil {
			item.Sidecars = []Sidecar{}
		}
		if item.Wanted == nil {
			item.Wanted = []Wanted{}
		}
		// A probe of an earlier file no longer describes this one.
		if record, ok := tracks[key]; ok && record.Path == sidecarAbsPath(video, video.Path) {
			for _, stream := range record.Streams {
				if stream.Type == "subtitle" {
					stream.Language, _ = NormalizeLanguage(stream.Language)
					item.Embedded = append(item.Embedded, stream)
				}
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// seriesVideos lists the episodes with a file of one series, optionally limited to a season.
func (s *Service) seriesVideos(ctx context.Context, seriesID string, season *int) ([]Video, error) {
	if seriesID == "" || len(seriesID) > 128 {
		return nil, fmt.Errorf("%w: series id is invalid", ErrInvalid)
	}
	videos, err := s.catalog.Videos(ctx)
	if err != nil {
		return nil, err
	}
	out := []Video{}
	for _, video := range videos {
		if video.Kind == KindEpisode && video.SeriesID == seriesID && (season == nil || video.Season == *season) {
			out = append(out, video)
		}
	}
	return out, nil
}
