package subtitles

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

var errDatabase = errors.New("subtitles: database operation failed")

type rowScanner interface {
	Scan(dest ...any) error
}

type querier = db.Querier

// Store persists subtitle configuration, inventory, wanted state, jobs, and history.
type Store struct {
	pool *db.Pool
	// now is the scheduling clock; tests replace it.
	now func() time.Time
}

func NewStore(ctx context.Context, pool *db.Pool, defaults Config) (*Store, error) {
	if pool == nil {
		return nil, errors.New("subtitles: a database pool is required")
	}
	store := &Store{pool: pool, now: time.Now}
	if err := store.seed(ctx, defaults); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) seed(ctx context.Context, defaults Config) error {
	encoded, err := encode(defaults)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO subtitle_config (id, data) VALUES (true, ?1) ON CONFLICT (id) DO NOTHING`, string(encoded)); err != nil {
		return dbError("initialize subtitles", err)
	}
	profile := Profile{
		ID:        "default",
		Name:      "Default",
		Languages: []LanguagePreference{{Code: "en", HearingImpaired: HearingAny}},
		Cutoff:    1,
		// Only new installs skip the audio language; a stored default keeps its saved choice.
		SkipAudioLanguages: true,
	}
	encodedProfile, err := encode(profile)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO subtitle_profiles (id, data) VALUES (?1, ?2) ON CONFLICT (id) DO NOTHING`,
		profile.ID, string(encodedProfile)); err != nil {
		return dbError("initialize subtitle profiles", err)
	}
	return nil
}

func (s *Store) Config(ctx context.Context) (Config, error) {
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT data FROM subtitle_config WHERE id`).Scan(&raw); err != nil {
		return Config{}, dbError("load subtitle config", err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, dbError("decode subtitle config", err)
	}
	return applyConfigDefaults(cfg), nil
}

// applyConfigDefaults fills zero fields from older rows so a fresh seed and a loaded row behave identically.
func applyConfigDefaults(cfg Config) Config {
	defaults := defaultConfig()
	fillInt := func(value *int, fallback int) {
		if *value == 0 {
			*value = fallback
		}
	}
	fillFloat := func(value *float64, fallback float64) {
		if *value == 0 {
			*value = fallback
		}
	}
	fillInt(&cfg.ScanMinutes, defaults.ScanMinutes)
	fillInt(&cfg.SearchIntervalHours, defaults.SearchIntervalHours)
	fillInt(&cfg.RetryMinutes, defaults.RetryMinutes)
	fillInt(&cfg.CutoffScore, defaults.CutoffScore)
	fillInt(&cfg.ProviderTimeoutSeconds, defaults.ProviderTimeoutSeconds)
	if cfg.DefaultProfileID == "" {
		cfg.DefaultProfileID = defaults.DefaultProfileID
	}
	// Rows saved before any provider existed get the default; an emptied list stays empty.
	if cfg.Providers == nil {
		cfg.Providers = defaults.Providers
	}
	fillInt(&cfg.Sync.TimeoutSeconds, defaults.Sync.TimeoutSeconds)
	fillFloat(&cfg.Sync.MaxOffsetSeconds, defaults.Sync.MaxOffsetSeconds)
	fillFloat(&cfg.Sync.QualityMaxOffsetSecs, defaults.Sync.QualityMaxOffsetSecs)
	fillFloat(&cfg.Sync.MaxFramerateDeviation, defaults.Sync.MaxFramerateDeviation)
	fillInt(&cfg.Sync.AudioReferenceSeconds, defaults.Sync.AudioReferenceSeconds)
	fillInt(&cfg.Sync.MaxEmbeddedStreamIndex, defaults.Sync.MaxEmbeddedStreamIndex)
	fillInt(&cfg.AI.TimeoutSeconds, defaults.AI.TimeoutSeconds)
	fillInt(&cfg.AI.MaxTokens, defaults.AI.MaxTokens)
	fillInt(&cfg.AI.MaxRequests, defaults.AI.MaxRequests)
	fillInt(&cfg.AI.MaxTotalTokens, defaults.AI.MaxTotalTokens)
	fillInt(&cfg.AI.MaxCharacters, defaults.AI.MaxCharacters)
	fillFloat(&cfg.AI.Temperature, defaults.AI.Temperature)
	fillInt(&cfg.AI.AutoDailyLimit, defaults.AI.AutoDailyLimit)
	cfg.AI.BaseURL, cfg.AI.APIKey, cfg.AI.Model = "", "", ""
	return cfg
}

// SaveConfig preserves blank secrets for unchanged destinations and returns the saved and previous configurations.
func (s *Store) SaveConfig(ctx context.Context, cfg Config) (Config, Config, error) {
	current, err := s.Config(ctx)
	if err != nil {
		return Config{}, Config{}, err
	}
	for i, item := range cfg.Providers {
		cfg.Providers[i].SecretsSet = nil
		previous, ok := findProvider(current, item.ID)
		if !ok || previous.Type != item.Type {
			continue
		}
		kind, _ := providerType(item.Type)
		if kind.sameConnection(item, previous) {
			cfg.Providers[i] = kind.withSecrets(item, previous)
			continue
		}
		for _, field := range kind.Fields {
			if field.Secret && field.Required && previous.Settings[field.Key] != "" && item.Settings[field.Key] == "" {
				return Config{}, Config{}, fmt.Errorf("%w: re-enter the %s for %s after changing the connection", ErrInvalid, field.Label, item.Name)
			}
		}
	}
	// Older clients may still send the legacy endpoint fields; they are accepted and dropped.
	cfg.AI.BaseURL, cfg.AI.APIKey, cfg.AI.Model = "", "", ""
	encoded, err := encode(cfg)
	if err != nil {
		return Config{}, Config{}, err
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO subtitle_config (id, data, updated_at) VALUES (true, ?1, ?2)
		 ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, updated_at = ?2`, string(encoded), time.Now().UTC()); err != nil {
		return Config{}, Config{}, dbError("save subtitle config", err)
	}
	return cfg, current, nil
}

func findProvider(cfg Config, id string) (Provider, bool) {
	for _, provider := range cfg.Providers {
		if provider.ID == id {
			return provider, true
		}
	}
	return Provider{}, false
}

func (s *Store) Profiles(ctx context.Context) ([]Profile, error) {
	rows, err := s.pool.Query(ctx, `SELECT data FROM subtitle_profiles ORDER BY id`)
	if err != nil {
		return nil, dbError("list subtitle profiles", err)
	}
	defer rows.Close()
	profiles := []Profile{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, dbError("list subtitle profiles", err)
		}
		var profile Profile
		if err := json.Unmarshal(raw, &profile); err != nil {
			return nil, dbError("decode subtitle profile", err)
		}
		profile.Languages = mergeProfileLanguages(profile.Languages)
		profile.Cutoff = min(profile.Cutoff, len(profile.Languages))
		profiles = append(profiles, profile)
	}
	return profiles, rows.Err()
}

func (s *Store) Profile(ctx context.Context, id string) (Profile, error) {
	rows, err := s.Profiles(ctx)
	if err != nil {
		return Profile{}, err
	}
	for _, profile := range rows {
		if profile.ID == id {
			return profile, nil
		}
	}
	return Profile{}, ErrNotFound
}

func (s *Store) SaveProfile(ctx context.Context, profile Profile) (Profile, error) {
	encoded, err := encode(profile)
	if err != nil {
		return Profile{}, err
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO subtitle_profiles (id, data, updated_at) VALUES (?1, ?2, ?3)
		 ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, updated_at = ?3`,
		profile.ID, string(encoded), time.Now().UTC()); err != nil {
		return Profile{}, dbError("save subtitle profile", err)
	}
	return profile, nil
}

// DeleteProfile removes a profile in one statement, so a title cannot select it between the check and the delete.
func (s *Store) DeleteProfile(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM subtitle_profiles WHERE id = ?1
		AND NOT EXISTS (SELECT 1 FROM movies WHERE data->>'subtitleProfileId' = ?1)
		AND NOT EXISTS (SELECT 1 FROM tv_series WHERE data->>'subtitleProfileId' = ?1)`, id)
	if err != nil {
		return dbError("delete subtitle profile", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	if _, err := s.Profile(ctx, id); err != nil {
		return err
	}
	return fmt.Errorf("%w: a movie or series uses this profile", ErrConflict)
}

// Inventory returns persisted sidecars grouped by kind and id.
func (s *Store) Inventory(ctx context.Context) (map[string][]Sidecar, error) {
	return querySidecars(ctx, s.pool, "")
}

func querySidecars(ctx context.Context, q querier, where string, args ...any) (map[string][]Sidecar, error) {
	rows, err := q.Query(ctx,
		`SELECT video_kind, video_id, rel_path, language, format, forced, hi, source, size, score, matched_by, sync_offset, framerate_corrected, updated_at,
		 provider_id, file_id, download_digest FROM subtitle_sidecars `+where+` ORDER BY video_kind, video_id, rel_path`, args...)
	if err != nil {
		return nil, dbError("list subtitle sidecars", err)
	}
	defer rows.Close()
	out := map[string][]Sidecar{}
	for rows.Next() {
		var item Sidecar
		if err := rows.Scan(&item.Kind, &item.VideoID, &item.Path, &item.Language, &item.Format,
			&item.Forced, &item.HI, &item.Source, &item.Size, &item.Score, &item.MatchedBy, &item.SyncOffset, &item.FramerateCorrected, &item.UpdatedAt,
			&item.ProviderID, &item.FileID, &item.downloadDigest); err != nil {
			return nil, dbError("list subtitle sidecars", err)
		}
		key := videoKey(item.Kind, item.VideoID)
		out[key] = append(out[key], item)
	}
	return out, rows.Err()
}

// Sidecar returns one stored sidecar of a video.
func (s *Store) Sidecar(ctx context.Context, kind, id, rel string) (Sidecar, error) {
	rows, err := querySidecars(ctx, s.pool, `WHERE video_kind = ?1 AND video_id = ?2 AND rel_path = ?3`, kind, id, rel)
	if err != nil {
		return Sidecar{}, err
	}
	if found := rows[videoKey(kind, id)]; len(found) > 0 {
		return found[0], nil
	}
	return Sidecar{}, ErrNotFound
}

// UpgradeCandidates returns the oldest due downloads in the upgrade window.
func (s *Store) UpgradeCandidates(ctx context.Context, since, before time.Time, limit int) ([]Sidecar, error) {
	rows, err := querySidecars(ctx, s.pool, `WHERE rowid IN (
		SELECT rowid FROM subtitle_sidecars WHERE download_digest <> '' AND source <> 'translated' AND updated_at >= ?1 AND date(updated_at) < date('now')
		AND (upgrade_searched_at IS NULL OR upgrade_searched_at <= ?2)
		ORDER BY upgrade_searched_at, updated_at LIMIT ?3)`, since.UTC(), before.UTC(), limit)
	if err != nil {
		return nil, err
	}
	out := []Sidecar{}
	for _, list := range rows {
		out = append(out, list...)
	}
	return out, nil
}

// MarkUpgradeSearched records an upgrade search so a restart or failing provider never repeats it within the day.
func (s *Store) MarkUpgradeSearched(ctx context.Context, sidecar Sidecar) error {
	if _, err := s.pool.Exec(ctx, `UPDATE subtitle_sidecars SET upgrade_searched_at = ?4 WHERE video_kind = ?1 AND video_id = ?2 AND rel_path = ?3`,
		sidecar.Kind, sidecar.VideoID, sidecar.Path, time.Now().UTC()); err != nil {
		return dbError("record subtitle upgrade search", err)
	}
	return nil
}

// Blocked returns the provider results removed from one video, keyed by provider and file id.
func (s *Store) Blocked(ctx context.Context, kind, id string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT provider_id, file_id FROM subtitle_blocklist WHERE video_kind = ?1 AND video_id = ?2`, kind, id)
	if err != nil {
		return nil, dbError("list removed subtitles", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var provider, file string
		if err := rows.Scan(&provider, &file); err != nil {
			return nil, dbError("list removed subtitles", err)
		}
		out[provider+"/"+file] = true
	}
	return out, rows.Err()
}

// Allow returns a removed provider result to one video's searches.
func (s *Store) Allow(ctx context.Context, kind, id, provider, file string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM subtitle_blocklist WHERE video_kind = ?1 AND video_id = ?2 AND provider_id = ?3 AND file_id = ?4`, kind, id, provider, file)
	if err != nil {
		return dbError("allow subtitle again", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// scanChange is one video whose scanned state differs from the stored snapshot the scan compared it against.
type scanChange struct {
	Kind, VideoID  string
	StoredSidecars []Sidecar
	StoredWanted   []Wanted
	Sidecars       []Sidecar
	Wanted         []Wanted
	// Tracks is a fresh probe result to store, or nil when the stored one still applies.
	Tracks *trackRecord
}

// ApplyScan writes a batch of scan changes in one short transaction.
func (s *Store) ApplyScan(ctx context.Context, changes []scanChange) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbError("save subtitle scan", err)
	}
	defer tx.Rollback(ctx)
	for _, change := range changes {
		key := videoKey(change.Kind, change.VideoID)
		sidecars, err := querySidecars(ctx, tx, `WHERE video_kind = ?1 AND video_id = ?2`, change.Kind, change.VideoID)
		if err != nil {
			return err
		}
		wanted, err := queryWanted(ctx, tx, `WHERE video_kind = ?1 AND video_id = ?2`, change.Kind, change.VideoID)
		if err != nil {
			return err
		}
		// Another writer touched this video since the snapshot; the next scan reconciles it from fresh state.
		if !sameSidecars(sidecars[key], change.StoredSidecars) || !sameWanted(wanted[key], change.StoredWanted) {
			continue
		}
		if change.Tracks != nil {
			if err := saveTracks(ctx, tx, *change.Tracks); err != nil {
				return err
			}
		}
		if !sameSidecars(change.Sidecars, change.StoredSidecars) {
			if err := replaceSidecars(ctx, tx, change.Kind, change.VideoID, change.Sidecars); err != nil {
				return err
			}
		}
		if !sameWanted(change.Wanted, change.StoredWanted) {
			if err := replaceWanted(ctx, tx, change.Kind, change.VideoID, change.Wanted); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("save subtitle scan", err)
	}
	if len(changes) > 0 {
		events.Publish(events.Subtitles, "")
	}
	return nil
}

// videoRef names one video that subtitle state is stored for.
type videoRef struct{ Kind, ID string }

// TrackedVideos lists every video with sidecars, wanted rows, probed tracks or a pending output.
func (s *Store) TrackedVideos(ctx context.Context) ([]videoRef, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT video_kind, video_id FROM subtitle_sidecars
		 UNION SELECT video_kind, video_id FROM subtitle_wanted
		 UNION SELECT video_kind, video_id FROM subtitle_tracks
		 UNION SELECT video_kind, video_id FROM subtitle_blocklist
		 UNION SELECT video_kind, video_id FROM subtitle_outputs WHERE status = 'pending'`)
	if err != nil {
		return nil, dbError("list subtitle videos", err)
	}
	defer rows.Close()
	out := []videoRef{}
	for rows.Next() {
		var ref videoRef
		if err := rows.Scan(&ref.Kind, &ref.ID); err != nil {
			return nil, dbError("list subtitle videos", err)
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// ForgetVideos drops the subtitle state of videos removed from the library; files on disk are untouched.
func (s *Store) ForgetVideos(ctx context.Context, refs []videoRef) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbError("forget subtitle videos", err)
	}
	defer tx.Rollback(ctx)
	for _, ref := range refs {
		for _, query := range []string{
			`DELETE FROM subtitle_sidecars WHERE video_kind = ?1 AND video_id = ?2`,
			`DELETE FROM subtitle_wanted WHERE video_kind = ?1 AND video_id = ?2`,
			`DELETE FROM subtitle_tracks WHERE video_kind = ?1 AND video_id = ?2`,
			`DELETE FROM subtitle_blocklist WHERE video_kind = ?1 AND video_id = ?2`,
			`DELETE FROM subtitle_outputs WHERE video_kind = ?1 AND video_id = ?2 AND status = 'pending'`,
		} {
			if _, err := tx.Exec(ctx, query, ref.Kind, ref.ID); err != nil {
				return dbError("forget subtitle videos", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("forget subtitle videos", err)
	}
	if len(refs) > 0 {
		events.Publish(events.Subtitles, "")
	}
	return nil
}

// trackRecord is one video file's probed streams, reused while its path, size and modification time hold.
type trackRecord struct {
	Kind, VideoID, Path string
	Size, ModTime       int64
	Streams             []Stream
	Error               string
	ProbedAt            time.Time
}

func (r trackRecord) current(path string, info os.FileInfo) bool {
	return r.Path == path && r.Size == info.Size() && r.ModTime == info.ModTime().UnixNano() &&
		(r.Error == "" || time.Since(r.ProbedAt) < probeRetryAfter)
}

// Tracks returns stored probe results keyed by kind and id.
func (s *Store) Tracks(ctx context.Context) (map[string]trackRecord, error) {
	return s.queryTracks(ctx, "")
}

// VideoTracks returns the stored probe result of one video.
func (s *Store) VideoTracks(ctx context.Context, kind, id string) (trackRecord, bool, error) {
	tracks, err := s.queryTracks(ctx, `WHERE video_kind = ?1 AND video_id = ?2`, kind, id)
	record, ok := tracks[videoKey(kind, id)]
	return record, ok, err
}

func (s *Store) queryTracks(ctx context.Context, where string, args ...any) (map[string]trackRecord, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT video_kind, video_id, file_path, size, mod_time, streams, error, probed_at FROM subtitle_tracks `+where, args...)
	if err != nil {
		return nil, dbError("list video tracks", err)
	}
	defer rows.Close()
	out := map[string]trackRecord{}
	for rows.Next() {
		var item trackRecord
		var streams string
		if err := rows.Scan(&item.Kind, &item.VideoID, &item.Path, &item.Size, &item.ModTime, &streams, &item.Error, &item.ProbedAt); err != nil {
			return nil, dbError("list video tracks", err)
		}
		if err := json.Unmarshal([]byte(streams), &item.Streams); err != nil {
			return nil, dbError("decode video tracks", err)
		}
		out[videoKey(item.Kind, item.VideoID)] = item
	}
	return out, rows.Err()
}

func (s *Store) SaveTracks(ctx context.Context, record trackRecord) error {
	return saveTracks(ctx, s.pool, record)
}

func saveTracks(ctx context.Context, q querier, record trackRecord) error {
	encoded, err := encode(append([]Stream{}, record.Streams...))
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx,
		`INSERT INTO subtitle_tracks (video_kind, video_id, file_path, size, mod_time, streams, error, probed_at)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)
		 ON CONFLICT (video_kind, video_id) DO UPDATE
		 SET file_path = EXCLUDED.file_path, size = EXCLUDED.size, mod_time = EXCLUDED.mod_time,
		     streams = EXCLUDED.streams, error = EXCLUDED.error, probed_at = EXCLUDED.probed_at`,
		record.Kind, record.VideoID, record.Path, record.Size, record.ModTime, string(encoded),
		truncate(record.Error, maxTextRunes), record.ProbedAt.UTC()); err != nil {
		return dbError("save video tracks", err)
	}
	return nil
}

func sameSidecars(a, b []Sidecar) bool {
	if len(a) != len(b) {
		return false
	}
	byPath := make(map[string]Sidecar, len(a))
	for _, item := range a {
		byPath[item.Path] = item
	}
	for _, item := range b {
		other, ok := byPath[item.Path]
		if !ok || other.Language != item.Language || other.Format != item.Format ||
			other.Forced != item.Forced || other.HI != item.HI || other.Size != item.Size {
			return false
		}
	}
	return true
}

func sameWanted(a, b []Wanted) bool {
	if len(a) != len(b) || (len(a) > 0 && !a[0].importedAt.Equal(b[0].importedAt)) {
		return false
	}
	type variant struct {
		language   string
		forced, hi bool
	}
	status := make(map[variant]string, len(a))
	for _, row := range a {
		status[variant{row.Language, row.Forced, row.HI}] = row.Status
	}
	for _, row := range b {
		if current, ok := status[variant{row.Language, row.Forced, row.HI}]; !ok || current != row.Status {
			return false
		}
	}
	return true
}

// replaceSidecars reconciles one video's stored sidecars with the files found on disk, keeping each row's source and match.
// A file whose size changed outside Constellarr was edited by hand, so it is never replaced automatically.
func replaceSidecars(ctx context.Context, tx db.Tx, kind, id string, sidecars []Sidecar) error {
	paths := make([]string, 0, len(sidecars))
	for _, sidecar := range sidecars {
		paths = append(paths, sidecar.Path)
	}
	encodedPaths, err := encode(paths)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM subtitle_sidecars WHERE video_kind = ?1 AND video_id = ?2 AND rel_path NOT IN (SELECT value FROM json_each(?3))`,
		kind, id, string(encodedPaths)); err != nil {
		return dbError("save subtitle sidecars", err)
	}
	for _, sidecar := range sidecars {
		if _, err := tx.Exec(ctx,
			`INSERT INTO subtitle_sidecars (video_kind, video_id, rel_path, root_id, root_path, language, format, forced, hi, source, size, updated_at)
			 VALUES (?1, ?2, ?3, '', '', ?4, ?5, ?6, ?7, ?8, ?9, ?10)
			 ON CONFLICT (video_kind, video_id, rel_path) DO UPDATE
			 SET language = EXCLUDED.language, format = EXCLUDED.format, forced = EXCLUDED.forced,
			     hi = EXCLUDED.hi, size = EXCLUDED.size, updated_at = ?10, download_digest = CASE WHEN size = EXCLUDED.size THEN download_digest ELSE '' END
			 WHERE language <> EXCLUDED.language OR format <> EXCLUDED.format OR forced <> EXCLUDED.forced
			     OR hi <> EXCLUDED.hi OR size <> EXCLUDED.size`,
			kind, id, sidecar.Path, sidecar.Language, sidecar.Format, sidecar.Forced, sidecar.HI, sidecar.Source, sidecar.Size, time.Now().UTC()); err != nil {
			return dbError("save subtitle sidecars", err)
		}
	}
	return nil
}

func (s *Store) UpsertSidecar(ctx context.Context, sidecar Sidecar) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbError("save subtitle sidecar", err)
	}
	defer tx.Rollback(ctx)
	if err := upsertSidecar(ctx, tx, sidecar); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("save subtitle sidecar", err)
	}
	return nil
}

func upsertSidecar(ctx context.Context, tx db.Tx, sidecar Sidecar) error {
	if _, err := tx.Exec(ctx,
		`INSERT INTO subtitle_sidecars (video_kind, video_id, rel_path, language, format, forced, hi, source, size, updated_at, score, matched_by, sync_offset, framerate_corrected,
		     provider_id, file_id, download_digest)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17)
		 ON CONFLICT (video_kind, video_id, rel_path) DO UPDATE
		 SET language = EXCLUDED.language, format = EXCLUDED.format, forced = EXCLUDED.forced, hi = EXCLUDED.hi,
		     source = EXCLUDED.source, size = EXCLUDED.size, updated_at = ?10, score = ?11, matched_by = ?12,
		     sync_offset = ?13, framerate_corrected = ?14, provider_id = ?15, file_id = ?16, download_digest = ?17, upgrade_searched_at = NULL`,
		sidecar.Kind, sidecar.VideoID, sidecar.Path, sidecar.Language, sidecar.Format, sidecar.Forced, sidecar.HI,
		sidecar.Source, sidecar.Size, time.Now().UTC(), sidecar.Score, sidecar.MatchedBy, sidecar.SyncOffset, sidecar.FramerateCorrected,
		sidecar.ProviderID, sidecar.FileID, sidecar.downloadDigest); err != nil {
		return dbError("save subtitle sidecar", err)
	}
	return nil
}

// DeleteSidecar forgets one sidecar; block also keeps its provider file out of the video's later searches.
func (s *Store) DeleteSidecar(ctx context.Context, kind, id, rel string, block bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbError("delete subtitle sidecar", err)
	}
	defer tx.Rollback(ctx)
	if block {
		if _, err := tx.Exec(ctx, `INSERT INTO subtitle_blocklist (video_kind, video_id, provider_id, file_id)
			SELECT video_kind, video_id, provider_id, file_id FROM subtitle_sidecars
			WHERE video_kind = ?1 AND video_id = ?2 AND rel_path = ?3 AND file_id <> ''
			ON CONFLICT DO NOTHING`, kind, id, rel); err != nil {
			return dbError("remove subtitle from searches", err)
		}
	}
	tag, err := tx.Exec(ctx,
		`DELETE FROM subtitle_sidecars WHERE video_kind = ?1 AND video_id = ?2 AND rel_path = ?3`, kind, id, rel)
	if err != nil {
		return dbError("delete subtitle sidecar", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("delete subtitle sidecar", err)
	}
	return nil
}

// SaveImport records the current files even if a scan changed wanted rows during the probe.
func (s *Store) SaveImport(ctx context.Context, kind, id string, sidecars []Sidecar, tracks *trackRecord) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbError("save imported subtitles", err)
	}
	defer tx.Rollback(ctx)
	if tracks != nil {
		if err := saveTracks(ctx, tx, *tracks); err != nil {
			return err
		}
	}
	if err := replaceSidecars(ctx, tx, kind, id, sidecars); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("save imported subtitles", err)
	}
	return nil
}

// MoveSidecars rewrites a video's stored sidecar and probe paths after its file moved along with its subtitles.
func (s *Store) MoveSidecars(ctx context.Context, kind, id, from, to string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbError("move subtitle sidecars", err)
	}
	defer tx.Rollback(ctx)
	sidecars, err := querySidecars(ctx, tx, `WHERE video_kind = ?1 AND video_id = ?2`, kind, id)
	if err != nil {
		return err
	}
	oldStem, newStem := strings.TrimSuffix(from, path.Ext(from)), strings.TrimSuffix(to, path.Ext(to))
	for _, sidecar := range sidecars[videoKey(kind, id)] {
		if !strings.HasPrefix(sidecar.Path, oldStem+".") {
			continue
		}
		if _, err := tx.Exec(ctx,
			`UPDATE OR REPLACE subtitle_sidecars SET rel_path = ?4 WHERE video_kind = ?1 AND video_id = ?2 AND rel_path = ?3`,
			kind, id, sidecar.Path, newStem+strings.TrimPrefix(sidecar.Path, oldStem)); err != nil {
			return dbError("move subtitle sidecars", err)
		}
	}
	// A rename keeps size and modification time, so the probe result stays valid at the new path.
	sep := string(filepath.Separator)
	if _, err := tx.Exec(ctx,
		`UPDATE subtitle_tracks SET file_path = substr(file_path, 1, length(file_path) - length(?3)) || ?4
		 WHERE video_kind = ?1 AND video_id = ?2 AND substr(file_path, -length(?3)) = ?3`,
		kind, id, sep+filepath.FromSlash(from), sep+filepath.FromSlash(to)); err != nil {
		return dbError("move subtitle sidecars", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("move subtitle sidecars", err)
	}
	return nil
}

// ResetWanted clears the search attempts of videos with a new file or subtitle profile so they are searched at once.
func (s *Store) ResetWanted(ctx context.Context, kind string, ids ...string) error {
	encoded, err := encode(ids)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE subtitle_wanted SET attempts = 0, last_attempt_at = NULL, next_attempt_at = NULL, error = ''
		 WHERE video_kind = ?1 AND video_id IN (SELECT value FROM json_each(?2))`, kind, string(encoded)); err != nil {
		return dbError("reset wanted subtitles", err)
	}
	if len(ids) == 1 {
		events.Publish(events.Subtitles, ids[0])
	}
	return nil
}

// RetryUnfound resets failed searches for one profile, titles inheriting the default (""), or all titles (nil).
func (s *Store) RetryUnfound(ctx context.Context, profile *string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE subtitle_wanted SET attempts = 0, last_attempt_at = NULL, next_attempt_at = NULL, error = ''
		 WHERE status IN ('wanted', 'translated') AND error <> '' AND (?1 IS NULL OR coalesce(CASE video_kind
		     WHEN 'movie' THEN (SELECT data->>'subtitleProfileId' FROM movies WHERE id = video_id)
		     WHEN 'episode' THEN (SELECT s.data->>'subtitleProfileId' FROM tv_episodes e JOIN tv_series s ON s.id = e.series_id WHERE e.id = video_id)
		 END, '') IN (?1, CASE WHEN ?1 = (SELECT data->>'defaultProfileId' FROM subtitle_config) THEN '' END))`, profile)
	if err != nil {
		return dbError("reset wanted subtitles", err)
	}
	if tag.RowsAffected() > 0 {
		events.Publish(events.Subtitles, "")
	}
	return nil
}

// Wanted returns persisted wanted rows grouped by kind and id.
func (s *Store) Wanted(ctx context.Context) (map[string][]Wanted, error) {
	return queryWanted(ctx, s.pool, "")
}

func queryWanted(ctx context.Context, q querier, where string, args ...any) (map[string][]Wanted, error) {
	rows, err := q.Query(ctx,
		`SELECT video_kind, video_id, language, forced, hi, status, attempts, last_attempt_at, next_attempt_at, error, imported_at
		 FROM subtitle_wanted `+where+` ORDER BY video_kind, video_id, language`, args...)
	if err != nil {
		return nil, dbError("list wanted subtitles", err)
	}
	defer rows.Close()
	out := map[string][]Wanted{}
	for rows.Next() {
		var item Wanted
		var importedAt *time.Time
		if err := rows.Scan(&item.Kind, &item.VideoID, &item.Language, &item.Forced, &item.HI,
			&item.Status, &item.Attempts, &item.LastAttemptAt, &item.NextAttemptAt, &item.Error, &importedAt); err != nil {
			return nil, dbError("list wanted subtitles", err)
		}
		if importedAt != nil {
			item.importedAt = *importedAt
		}
		key := videoKey(item.Kind, item.VideoID)
		out[key] = append(out[key], item)
	}
	return out, rows.Err()
}

// titlesFrom resolves the (video_kind, video_id) rows of refs to catalog titles without loading the catalog.
func titlesFrom(refs string) string {
	return `WITH refs(video_kind, video_id) AS (` + refs + `)
	SELECT * FROM (
		SELECT 'movie' AS kind, m.id, coalesce(m.data->>'$.metadata.title', '') AS title, coalesce(m.data->>'$.metadata.year', 0) AS year,
			lower(coalesce(m.imdb_id, '')) AS imdb, '' AS series_id, '' AS series_title, '' AS series_imdb, 0 AS season, 0 AS number
		FROM refs JOIN movies m ON m.id = refs.video_id WHERE refs.video_kind = 'movie'
		UNION ALL
		SELECT 'episode', e.id, coalesce(e.data->>'$.title', ''), coalesce(s.data->>'$.metadata.year', 0),
			lower(coalesce(e.data->>'$.imdbId', '')), s.id, coalesce(s.data->>'$.metadata.title', ''), lower(coalesce(s.imdb_id, '')), e.season, e.number
		FROM refs JOIN tv_episodes e ON e.id = refs.video_id JOIN tv_series s ON s.id = e.series_id WHERE refs.video_kind = 'episode'
	)`
}

// Movies come first by title, then episodes in series, season and episode order, so a page never splits that order.
const titleOrder = ` ORDER BY kind DESC, lower(coalesce(nullif(series_title, ''), title)), series_id, season, number, lower(title), id`

func (s *Store) titles(ctx context.Context, refs, suffix string, args ...any) ([]Video, error) {
	rows, err := s.pool.Query(ctx, titlesFrom(refs)+titleOrder+suffix, args...)
	if err != nil {
		return nil, dbError("list subtitle titles", err)
	}
	defer rows.Close()
	out := []Video{}
	for rows.Next() {
		var video Video
		var title, seriesIMDb string
		if err := rows.Scan(&video.Kind, &video.ID, &title, &video.Year, &video.IMDbID, &video.SeriesID, &video.SeriesTitle, &seriesIMDb, &video.Season, &video.Episode); err != nil {
			return nil, dbError("list subtitle titles", err)
		}
		video.Title = title
		if video.Kind == KindEpisode {
			video.Title = episodeLabel(tv.Episode{Season: video.Season, Number: video.Episode, Title: title})
			video.SeriesIMDbID = cmp.Or(seriesIMDb, video.IMDbID)
		}
		out = append(out, video)
	}
	return out, rows.Err()
}

const missingRefs = `SELECT DISTINCT video_kind, video_id FROM subtitle_wanted WHERE status = 'wanted' AND (?1 = '' OR video_kind = ?1)`

// WantedTitles pages the titles of one kind, or of both when kind is empty, that still miss a wanted language.
func (s *Store) WantedTitles(ctx context.Context, kind string, limit, offset int) (WantedPage, error) {
	page := WantedPage{Items: []WantedTitle{}}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM (`+titlesFrom(missingRefs)+`)`, kind).Scan(&page.Total); err != nil {
		return page, dbError("count wanted subtitles", err)
	}
	videos, err := s.titles(ctx, missingRefs, ` LIMIT ?2 OFFSET ?3`, kind, limit, offset)
	if err != nil || len(videos) == 0 {
		return page, err
	}
	refs := make([][2]string, len(videos))
	for i, video := range videos {
		refs[i] = [2]string{video.Kind, video.ID}
	}
	encoded, err := json.Marshal(refs)
	if err != nil {
		return page, err
	}
	wanted, err := queryWanted(ctx, s.pool, `WHERE status = 'wanted' AND (video_kind, video_id) IN (SELECT value->>0, value->>1 FROM json_each(?1))`, string(encoded))
	if err != nil {
		return page, err
	}
	for _, video := range videos {
		page.Items = append(page.Items, WantedTitle{Video: video, Wanted: wanted[videoKey(video.Kind, video.ID)]})
	}
	return page, nil
}

// Attention counts subtitles waiting for review with the first such title, and lists the latest unresolved job failures.
func (s *Store) Attention(ctx context.Context) (Attention, error) {
	const hasTitle = `((video_kind = 'movie' AND EXISTS (SELECT 1 FROM movies WHERE id = video_id))
		OR (video_kind = 'episode' AND EXISTS (SELECT 1 FROM tv_episodes e JOIN tv_series s ON s.id = e.series_id WHERE e.id = video_id)))`
	attention := Attention{Failed: []FailedJob{}}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_outputs WHERE status = 'pending' AND `+hasTitle).Scan(&attention.Review); err != nil {
		return attention, dbError("count subtitle outputs", err)
	}
	first, err := s.titles(ctx, `SELECT DISTINCT video_kind, video_id FROM subtitle_outputs WHERE status = 'pending'`, ` LIMIT 1`)
	if err != nil {
		return attention, err
	}
	if len(first) > 0 {
		attention.ReviewVideo = &first[0]
	}
	jobs, err := s.queryJobs(ctx, `WHERE status = 'failed' AND `+hasTitle+` AND NOT EXISTS (
		SELECT 1 FROM subtitle_jobs later WHERE later.video_kind = subtitle_jobs.video_kind AND later.video_id = subtitle_jobs.video_id
			AND later.kind = subtitle_jobs.kind AND later.language = subtitle_jobs.language
			AND (later.created_at, later.rowid) > (subtitle_jobs.created_at, subtitle_jobs.rowid))
		ORDER BY updated_at DESC LIMIT ?1`, maxJobLimit)
	if err != nil || len(jobs) == 0 {
		return attention, err
	}
	ids := make([]string, len(jobs))
	for i, job := range jobs {
		ids[i] = job.ID
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return attention, err
	}
	videos, err := s.titles(ctx, `SELECT DISTINCT video_kind, video_id FROM subtitle_jobs WHERE id IN (SELECT value FROM json_each(?1))`, "", string(encoded))
	if err != nil {
		return attention, err
	}
	byKey := map[string]Video{}
	for _, video := range videos {
		byKey[videoKey(video.Kind, video.ID)] = video
	}
	for _, job := range jobs {
		if video, ok := byKey[videoKey(job.VideoKind, job.VideoID)]; ok {
			attention.Failed = append(attention.Failed, FailedJob{Job: job, Video: video})
		}
	}
	return attention, nil
}

// ReplaceWanted reconciles wanted rows while preserving attempt counters and backoff.
func (s *Store) ReplaceWanted(ctx context.Context, kind, id string, rows []Wanted) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dbError("save wanted subtitles", err)
	}
	defer tx.Rollback(ctx)
	if err := replaceWanted(ctx, tx, kind, id, rows); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return dbError("save wanted subtitles", err)
	}
	return nil
}

func replaceWanted(ctx context.Context, tx db.Tx, kind, id string, rows []Wanted) error {
	// Keep retry history only while the same file and variant stay in the same state.
	keys := make([][]any, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, []any{row.Language, row.Forced, row.HI, row.Status})
	}
	if len(keys) == 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM subtitle_wanted WHERE video_kind = ?1 AND video_id = ?2`, kind, id); err != nil {
			return dbError("save wanted subtitles", err)
		}
	} else {
		encodedKeys, err := encode(keys)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM subtitle_wanted WHERE video_kind = ?1 AND video_id = ?2
			 AND (imported_at IS NOT ?4 OR (language, forced, hi, status) NOT IN
			      (SELECT value ->> 0, value ->> 1, value ->> 2, value ->> 3 FROM json_each(?3)))`,
			kind, id, string(encodedKeys), optionalTime(rows[0].importedAt)); err != nil {
			return dbError("save wanted subtitles", err)
		}
	}
	for _, row := range rows {
		if _, err := tx.Exec(ctx,
			`INSERT INTO subtitle_wanted (video_kind, video_id, language, forced, hi, status, updated_at, imported_at)
			 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)
			 ON CONFLICT (video_kind, video_id, language, forced, hi) DO NOTHING`,
			kind, id, row.Language, row.Forced, row.HI, row.Status, time.Now().UTC(), optionalTime(row.importedAt)); err != nil {
			return dbError("save wanted subtitles", err)
		}
	}
	return nil
}

// DueWanted lists wanted variants whose retry backoff has elapsed, the most recently imported files first.
func (s *Store) DueWanted(ctx context.Context, limit int) ([]Wanted, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT video_kind, video_id, language, forced, hi, status, attempts, last_attempt_at, next_attempt_at, error
		 FROM subtitle_wanted
		 WHERE status IN ('wanted', 'translated') AND (next_attempt_at IS NULL OR next_attempt_at <= ?2)
		 ORDER BY imported_at DESC NULLS LAST, video_kind, video_id, language, forced, hi
		 LIMIT ?1`, limit, s.now().UTC())
	if err != nil {
		return nil, dbError("list due subtitles", err)
	}
	defer rows.Close()
	out := []Wanted{}
	for rows.Next() {
		var item Wanted
		if err := rows.Scan(&item.Kind, &item.VideoID, &item.Language, &item.Forced, &item.HI,
			&item.Status, &item.Attempts, &item.LastAttemptAt, &item.NextAttemptAt, &item.Error); err != nil {
			return nil, dbError("list due subtitles", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// MarkWantedAttempt records a retry only if the language still has the expected status.
func (s *Store) MarkWantedAttempt(ctx context.Context, item Wanted, status, message string, next time.Time) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE subtitle_wanted SET attempts = attempts + 1, last_attempt_at = ?9, next_attempt_at = ?6,
		 error = ?7, updated_at = ?9
		 WHERE video_kind = ?1 AND video_id = ?2 AND language = ?3 AND forced = ?4 AND hi = ?8 AND status = ?5`,
		item.Kind, item.VideoID, item.Language, item.Forced, status, next.UTC(), truncate(message, maxTextRunes), item.HI, s.now().UTC())
	if err != nil {
		return dbError("update wanted subtitles", err)
	}
	if tag.RowsAffected() > 0 {
		events.Publish(events.Subtitles, item.VideoID)
	}
	return nil
}

// DeferWanted moves a wanted variant's next search without counting an attempt, while its providers are paused.
func (s *Store) DeferWanted(ctx context.Context, item Wanted, message string, next time.Time) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE subtitle_wanted SET next_attempt_at = ?6, error = ?7
		 WHERE video_kind = ?1 AND video_id = ?2 AND language = ?3 AND forced = ?4 AND hi = ?5 AND status IN ('wanted', 'translated')`,
		item.Kind, item.VideoID, item.Language, item.Forced, item.HI, next.UTC(), truncate(message, maxTextRunes))
	if err != nil {
		return dbError("update wanted subtitles", err)
	}
	if tag.RowsAffected() > 0 {
		events.Publish(events.Subtitles, item.VideoID)
	}
	return nil
}

// AutoTranslations reports whether a variant has an automatic translation queued, running or saved, and how many were queued since.
// Failed, skipped and cancelled ones leave the variant to a later search.
func (s *Store) AutoTranslations(ctx context.Context, item Wanted, stamp string, since time.Time) (bool, int, error) {
	var exists bool
	var count int
	if err := s.pool.QueryRow(ctx,
		`SELECT coalesce(max(video_kind = ?1 AND video_id = ?2 AND language = ?3 AND coalesce(payload->>'$.forced', false) = ?4
		     AND payload->>'$.videoStamp' = ?6
		     AND (status IN ('queued', 'running') OR (status = 'done' AND coalesce(result->>'$.cues', 0) > 0))), false),
		     count(*) FILTER (WHERE created_at >= ?5)
		 FROM subtitle_jobs WHERE kind = 'translate' AND payload->>'$.automatic'`,
		item.Kind, item.VideoID, item.Language, item.Forced, since.UTC(), stamp).Scan(&exists, &count); err != nil {
		return false, 0, dbError("count automatic translations", err)
	}
	return exists, count, nil
}

// providerPause is a stored quota or rate-limit pause.
type providerPause struct {
	Until  time.Time
	Reason string
}

// PauseProvider records when a provider may be asked again.
func (s *Store) PauseProvider(ctx context.Context, id string, pause providerPause) error {
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO subtitle_provider_pauses (provider_id, paused_until, reason) VALUES (?1, ?2, ?3)
		 ON CONFLICT (provider_id) DO UPDATE SET paused_until = EXCLUDED.paused_until, reason = EXCLUDED.reason`,
		id, pause.Until.UTC(), pause.Reason); err != nil {
		return dbError("pause subtitle provider", err)
	}
	return nil
}

// ProviderPauses returns the pauses that have not lifted yet, by provider id.
func (s *Store) ProviderPauses(ctx context.Context) (map[string]providerPause, error) {
	rows, err := s.pool.Query(ctx, `SELECT provider_id, paused_until, reason FROM subtitle_provider_pauses WHERE paused_until > ?1`, s.now().UTC())
	if err != nil {
		return nil, dbError("list subtitle provider pauses", err)
	}
	defer rows.Close()
	out := map[string]providerPause{}
	for rows.Next() {
		var id string
		var pause providerPause
		if err := rows.Scan(&id, &pause.Until, &pause.Reason); err != nil {
			return nil, dbError("list subtitle provider pauses", err)
		}
		out[id] = pause
	}
	return out, rows.Err()
}

// ForgetProviderPauses drops the pauses of removed or reconnected providers.
func (s *Store) ForgetProviderPauses(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	encoded, err := encode(ids)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM subtitle_provider_pauses WHERE provider_id IN (SELECT value FROM json_each(?1))`, string(encoded)); err != nil {
		return dbError("forget subtitle provider pauses", err)
	}
	return nil
}

func (s *Store) Event(ctx context.Context, entry HistoryEntry) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO subtitle_history (video_kind, video_id, action, language, message) VALUES (?1, ?2, ?3, ?4, ?5)`,
		entry.Kind, entry.VideoID, entry.Action, entry.Language, truncate(entry.Message, maxTextRunes))
	if err != nil {
		return dbError("save subtitle history", err)
	}
	events.Publish(events.Subtitles, entry.VideoID)
	return nil
}

func (s *Store) History(ctx context.Context, kind, id string, limit int) ([]HistoryEntry, error) {
	if limit <= 0 || limit > maxHistoryLimit {
		limit = maxHistoryLimit
	}
	query := `SELECT id, video_kind, video_id, action, language, message, created_at FROM subtitle_history`
	args := []any{}
	if kind != "" && id != "" {
		query += ` WHERE video_kind = ?1 AND video_id = ?2`
		args = append(args, kind, id)
	} else if kind != "" {
		query += ` WHERE video_kind = ?1`
		args = append(args, kind)
	}
	query += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT %d`, limit)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, dbError("list subtitle history", err)
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var entry HistoryEntry
		if err := rows.Scan(&entry.ID, &entry.Kind, &entry.VideoID, &entry.Action, &entry.Language, &entry.Message, &entry.CreatedAt); err != nil {
			return nil, dbError("list subtitle history", err)
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (s *Store) RecordFailure(ctx context.Context, kind, id, language, provider, message string) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO subtitle_failures (video_kind, video_id, language, provider, message) VALUES (?1, ?2, ?3, ?4, ?5)`,
		kind, id, language, provider, truncate(message, maxTextRunes))
	if err != nil {
		return dbError("save subtitle failure", err)
	}
	return nil
}

// CreateJob stores a queued durable job with its bounded payload.
func (s *Store) CreateJob(ctx context.Context, job Job, payload []byte) (Job, error) {
	if job.ID == "" {
		job.ID = "sub-" + rand.Text()
	}
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	if len(payload) > maxPayloadBytes {
		return Job{}, fmt.Errorf("%w: job payload is too large", ErrInvalid)
	}
	if err := s.pool.QueryRow(ctx,
		`INSERT INTO subtitle_jobs (id, video_kind, video_id, kind, language, status, detail, payload)
		 VALUES (?1, ?2, ?3, ?4, ?5, 'queued', ?6, ?7)
		 RETURNING created_at, updated_at`,
		job.ID, job.VideoKind, job.VideoID, job.Kind, job.Language, job.Detail, string(payload)).
		Scan(&job.CreatedAt, &job.UpdatedAt); err != nil {
		return Job{}, dbError("create subtitle job", err)
	}
	job.Status = "queued"
	events.Publish(events.Subtitles, job.ID)
	return job, nil
}

func (s *Store) Job(ctx context.Context, id string) (Job, error) {
	job, err := scanJob(s.pool.QueryRow(ctx, `SELECT `+jobColumns+` FROM subtitle_jobs WHERE id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, dbError("load subtitle job", err)
	}
	return job, nil
}

func (s *Store) JobPayload(ctx context.Context, id string, dst any) error {
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT payload FROM subtitle_jobs WHERE id = ?1`, id).Scan(&raw); err != nil {
		return dbError("load subtitle job payload", err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("%w: stored job payload is invalid", ErrInvalid)
	}
	return nil
}

func (s *Store) Jobs(ctx context.Context, limit int, activeOnly bool) ([]Job, error) {
	if limit <= 0 || limit > maxJobLimit {
		limit = maxJobLimit
	}
	where := ""
	if activeOnly {
		where = `WHERE status IN ('queued', 'running')`
	}
	return s.queryJobs(ctx, where+` ORDER BY created_at DESC LIMIT ?1`, limit)
}

func (s *Store) queryJobs(ctx context.Context, clause string, args ...any) ([]Job, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+jobColumns+` FROM subtitle_jobs `+clause, args...)
	if err != nil {
		return nil, dbError("list subtitle jobs", err)
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, dbError("list subtitle jobs", err)
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

const jobColumns = `id, kind, video_kind, video_id, language, status, progress, detail, error, result, created_at, updated_at`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var job Job
	var result []byte
	if err := row.Scan(&job.ID, &job.Kind, &job.VideoKind, &job.VideoID, &job.Language, &job.Status,
		&job.Progress, &job.Detail, &job.Error, &result, &job.CreatedAt, &job.UpdatedAt); err != nil {
		return Job{}, err
	}
	if len(result) > 0 && json.Unmarshal(result, &job.Result) != nil {
		job.Result = nil
	}
	return job, nil
}

// StartJob marks a queued job running; false means it was cancelled or already claimed.
func (s *Store) StartJob(ctx context.Context, id string) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`UPDATE subtitle_jobs SET status = 'running', progress = 5, detail = '', error = '', result = NULL, updated_at = ?2
		 WHERE id = ?1 AND status = 'queued'`, id, time.Now().UTC())
	if err != nil {
		return false, dbError("start subtitle job", err)
	}
	return tag.RowsAffected() > 0, nil
}

// UpdateJob records progress or an outcome; a nil result stores none.
func (s *Store) UpdateJob(ctx context.Context, id, status string, progress int, detail, jobError string, result *JobResult) error {
	var encoded any
	if result != nil {
		raw, err := encode(result)
		if err != nil {
			return err
		}
		encoded = string(raw)
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE subtitle_jobs SET status = ?2, progress = ?3, detail = ?4, error = ?5, result = ?7, updated_at = ?6 WHERE id = ?1`,
		id, status, progress, truncate(detail, maxTextRunes), truncate(jobError, maxTextRunes), time.Now().UTC(), encoded)
	if err != nil {
		return dbError("update subtitle job", err)
	}
	events.Publish(events.Subtitles, id)
	return nil
}

// CancelJob marks a pending job cancelled so a queued job is never executed later.
func (s *Store) CancelJob(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE subtitle_jobs SET status = 'cancelled', detail = 'cancelled', updated_at = ?2
		 WHERE id = ?1 AND status IN ('queued', 'running')`, id, time.Now().UTC())
	if err != nil {
		return dbError("cancel subtitle job", err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.Job(ctx, id); err != nil {
			return err
		}
		return fmt.Errorf("%w: job is already finished", ErrConflict)
	}
	return nil
}

// RecoverJobs requeues jobs left running by a previous process.
func (s *Store) RecoverJobs(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx,
		`UPDATE subtitle_jobs SET status = 'queued', progress = 0, detail = 'requeued after restart', updated_at = ?1
		 WHERE status = 'running'`, time.Now().UTC())
	if err != nil {
		return 0, dbError("recover subtitle jobs", err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) SaveOutput(ctx context.Context, output Output) (Output, error) {
	if output.ID == "" {
		output.ID = "subout-" + rand.Text()
	}
	if len(output.Payload) > maxSubtitleBytes*2 {
		return Output{}, fmt.Errorf("%w: subtitle output is too large", ErrInvalid)
	}
	if err := s.pool.QueryRow(ctx,
		`INSERT INTO subtitle_outputs (id, job_id, video_kind, video_id, language, forced, hi, format, origin_path, target_path, payload, status, detail)
		 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, 'pending', ?12)
		 RETURNING created_at`,
		output.ID, output.JobID, output.VideoKind, output.VideoID, output.Language, output.Forced, output.HI,
		output.Format, output.OriginPath, output.TargetPath, output.Payload, truncate(output.Detail, maxTextRunes)).Scan(&output.CreatedAt); err != nil {
		return Output{}, dbError("save subtitle output", err)
	}
	output.Status = "pending"
	return output, nil
}

func (s *Store) Output(ctx context.Context, id string) (Output, error) {
	var output Output
	err := s.pool.QueryRow(ctx,
		`SELECT id, job_id, video_kind, video_id, language, forced, hi, format, origin_path, target_path, payload, status, detail, created_at, applied_at
		 FROM subtitle_outputs WHERE id = ?1`, id).
		Scan(&output.ID, &output.JobID, &output.VideoKind, &output.VideoID, &output.Language, &output.Forced,
			&output.HI, &output.Format, &output.OriginPath, &output.TargetPath, &output.Payload, &output.Status,
			&output.Detail, &output.CreatedAt, &output.AppliedAt)
	if errors.Is(err, db.ErrNoRows) {
		return Output{}, ErrNotFound
	}
	if err != nil {
		return Output{}, dbError("load subtitle output", err)
	}
	return output, nil
}

func (s *Store) Outputs(ctx context.Context, kind, id string) ([]Output, error) {
	query := `SELECT id, job_id, video_kind, video_id, language, forced, hi, format, origin_path, target_path, payload, status, detail, created_at, applied_at
		 FROM subtitle_outputs WHERE status = 'pending'`
	args := []any{}
	if kind != "" && id != "" {
		query += ` AND video_kind = ?1 AND video_id = ?2`
		args = append(args, kind, id)
	}
	query += ` ORDER BY created_at DESC LIMIT 20`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, dbError("list subtitle outputs", err)
	}
	defer rows.Close()
	out := []Output{}
	for rows.Next() {
		var output Output
		if err := rows.Scan(&output.ID, &output.JobID, &output.VideoKind, &output.VideoID, &output.Language,
			&output.Forced, &output.HI, &output.Format, &output.OriginPath, &output.TargetPath, &output.Payload,
			&output.Status, &output.Detail, &output.CreatedAt, &output.AppliedAt); err != nil {
			return nil, dbError("list subtitle outputs", err)
		}
		out = append(out, output)
	}
	return out, rows.Err()
}

func (s *Store) MarkOutputApplied(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE subtitle_outputs SET status = 'applied', applied_at = ?2 WHERE id = ?1 AND status = 'pending'`, id, time.Now().UTC())
	if err != nil {
		return dbError("apply subtitle output", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: output was already reviewed", ErrConflict)
	}
	return nil
}

func (s *Store) DeleteOutput(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM subtitle_outputs WHERE id = ?1`, id)
	if err != nil {
		return dbError("discard subtitle output", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func encode(value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("subtitles: encode configuration: %w", err)
	}
	return raw, nil
}

func videoKey(kind, id string) string {
	return kind + "\x00" + id
}

func dbError(operation string, err error) error {
	return fmt.Errorf("%w: %s: %v", errDatabase, operation, err)
}

func truncate(text string, limit int) string {
	text = strings.TrimSpace(text)
	for len(text) > limit {
		_, size := utf8.DecodeLastRuneInString(text)
		text = text[:len(text)-size]
	}
	return text
}

// optionalTime stores an unknown time as NULL.
func optionalTime(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}
