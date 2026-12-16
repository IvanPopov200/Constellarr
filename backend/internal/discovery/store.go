package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

type querier = db.Querier

type rowScanner interface {
	Scan(dest ...any) error
}

const requestColumns = `id, user_id, media_type, provider, provider_id, title, year, poster, status,
	message, decision_note, decided_by, decided_at, library_id, delivery, created_at, updated_at, seasons`

const recommendationColumns = `id, user_id, model, media_type, input, candidates, warnings,
	accepted_at, accepted_action, accepted_id, created_at`

func isUniqueViolation(err error) bool {
	return db.IsUnique(err)
}

func scanRequest(row rowScanner) (Request, error) {
	var request Request
	var delivery, seasons []byte
	if err := row.Scan(&request.ID, &request.UserID, &request.MediaType, &request.Provider, &request.ProviderID,
		&request.Title, &request.Year, &request.Poster, &request.Status, &request.Message, &request.DecisionNote,
		&request.DecidedBy, &request.DecidedAt, &request.LibraryID, &delivery, &request.CreatedAt, &request.UpdatedAt, &seasons); err != nil {
		return Request{}, err
	}
	if err := json.Unmarshal(seasons, &request.Seasons); err != nil {
		return Request{}, err
	}
	request.Delivery = decodeDelivery(delivery)
	if request.MediaType == MediaMovie || request.MediaType == MediaTV {
		request.Poster = proxiedPoster(request.ProviderID, request.Poster)
	}
	return request, nil
}

func scanRequests(rows db.Rows) ([]Request, error) {
	requests := []Request{}
	for rows.Next() {
		request, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		requests = append(requests, request)
	}
	return requests, rows.Err()
}

func decodeDelivery(raw []byte) Delivery {
	delivery := Delivery{}
	if len(raw) == 0 {
		return delivery
	}
	if err := json.Unmarshal(raw, &delivery); err != nil {
		return Delivery{Phase: PhaseUnknown}
	}
	return delivery
}

func encodeJSON(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", errors.New("discovery: request state could not be encoded")
	}
	return string(raw), nil
}

func (s *Service) requestByID(ctx context.Context, q querier, id string) (Request, error) {
	request, err := scanRequest(q.QueryRow(ctx, `SELECT `+requestColumns+` FROM discovery_requests WHERE id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, errors.New("discovery: requests could not be loaded")
	}
	return request, nil
}

// lockRequest reads one request under a row lock so status transitions cannot race.
func (s *Service) lockRequest(ctx context.Context, q querier, id string) (Request, error) {
	request, err := scanRequest(q.QueryRow(ctx, `SELECT `+requestColumns+` FROM discovery_requests WHERE id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, errors.New("discovery: requests could not be loaded")
	}
	return request, nil
}

func (s *Service) activeRequest(ctx context.Context, q querier, userID, mediaType, providerID string) (Request, error) {
	request, err := scanRequest(q.QueryRow(ctx, `SELECT `+requestColumns+` FROM discovery_requests
		WHERE user_id = ?1 AND media_type = ?2 AND provider_id = ?3
		  AND status IN ('pending', 'approving', 'approved', 'available') LIMIT 1`, userID, mediaType, providerID))
	if errors.Is(err, db.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, errors.New("discovery: requests could not be loaded")
	}
	return request, nil
}

func (s *Service) lastDecidedRequest(ctx context.Context, id, userID, mediaType, providerID string) (string, error) {
	var status string
	err := s.pool.QueryRow(ctx, `SELECT status FROM discovery_requests
		WHERE user_id = ?2 AND media_type = ?3 AND provider_id = ?4 AND id <> ?1
		ORDER BY created_at DESC LIMIT 1`,
		id, userID, mediaType, providerID).Scan(&status)
	if errors.Is(err, db.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("discovery: requests could not be loaded")
	}
	return status, nil
}

func (s *Service) requestList(ctx context.Context, filter ListFilter, actor string, canApprove bool) ([]Request, error) {
	sql := `SELECT ` + requestColumns + ` FROM discovery_requests WHERE true`
	args := []any{}
	add := func(column string, value any) {
		args = append(args, value)
		sql += " AND " + column + " = ?" + strconv.Itoa(len(args))
	}
	scope := actor
	if canApprove {
		scope = filter.UserID
	}
	if scope != "" {
		add("user_id", scope)
	}
	if filter.Status != "" {
		marks := []string{}
		for _, status := range strings.Split(filter.Status, ",") {
			args = append(args, status)
			marks = append(marks, "?"+strconv.Itoa(len(args)))
		}
		sql += " AND status IN (" + strings.Join(marks, ", ") + ")"
	}
	if filter.MediaType != "" {
		add("media_type", filter.MediaType)
	}
	if filter.ProviderID != "" {
		add("provider_id", filter.ProviderID)
	}
	order := "created_at"
	if filter.Sort == "updated" {
		order = "updated_at"
	}
	// The id tie-break keeps pages from overlapping when timestamps match.
	sql += " ORDER BY " + order + " DESC, id DESC LIMIT " + strconv.Itoa(filter.Limit) + " OFFSET " + strconv.Itoa(filter.Offset)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, errors.New("discovery: requests could not be loaded")
	}
	defer rows.Close()
	return scanRequests(rows)
}

func (s *Service) insertRequest(ctx context.Context, q querier, request Request) error {
	delivery, err := encodeJSON(request.Delivery)
	if err != nil {
		return err
	}
	seasons, err := encodeJSON(request.Seasons)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO discovery_requests
		(id, user_id, media_type, provider, provider_id, title, year, poster, status, message, library_id, delivery, seasons)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13)`,
		request.ID, request.UserID, request.MediaType, request.Provider, request.ProviderID, request.Title,
		request.Year, request.Poster, request.Status, request.Message, request.LibraryID, delivery, seasons)
	return err
}

func (s *Service) setApproving(ctx context.Context, q querier, id, actor, note string, delivery Delivery) error {
	raw, err := encodeJSON(delivery)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE discovery_requests
		SET status = 'approving', decided_by = ?2, decided_at = ?5, decision_note = ?3, delivery = ?4, updated_at = ?5
		WHERE id = ?1`, id, actor, note, raw, time.Now().UTC()); err != nil {
		return errors.New("discovery: the approval could not be recorded")
	}
	return nil
}

func (s *Service) setDecision(ctx context.Context, q querier, id, status, actor, note, libraryID string, delivery Delivery) error {
	raw, err := encodeJSON(delivery)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE discovery_requests
		SET status = ?2, decided_by = ?3, decided_at = ?7, decision_note = ?4, library_id = ?5, delivery = ?6, updated_at = ?7
		WHERE id = ?1`, id, status, actor, note, libraryID, raw, time.Now().UTC()); err != nil {
		return errors.New("discovery: the decision could not be recorded")
	}
	return nil
}

func (s *Service) setDelivery(ctx context.Context, q querier, id string, delivery Delivery) error {
	raw, err := encodeJSON(delivery)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE discovery_requests SET delivery = ?2, updated_at = ?3 WHERE id = ?1`, id, raw, time.Now().UTC()); err != nil {
		return errors.New("discovery: request state could not be saved")
	}
	return nil
}

func (s *Service) setRejected(ctx context.Context, q querier, id, actor, reason string) error {
	if _, err := q.Exec(ctx, `UPDATE discovery_requests
		SET status = 'rejected', decided_by = ?2, decided_at = ?4, decision_note = ?3, delivery = '{}', updated_at = ?4
		WHERE id = ?1`, id, actor, reason, time.Now().UTC()); err != nil {
		return errors.New("discovery: the decision could not be recorded")
	}
	return nil
}

func (s *Service) setCancelled(ctx context.Context, q querier, id string) error {
	if _, err := q.Exec(ctx, `UPDATE discovery_requests
		SET status = 'cancelled', delivery = '{}', updated_at = ?2 WHERE id = ?1`, id, time.Now().UTC()); err != nil {
		return errors.New("discovery: the cancellation could not be recorded")
	}
	return nil
}

func (s *Service) setStatus(ctx context.Context, q querier, id, status string, delivery Delivery) error {
	raw, err := encodeJSON(delivery)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE discovery_requests SET status = ?2, delivery = ?3, updated_at = ?4 WHERE id = ?1`,
		id, status, raw, time.Now().UTC()); err != nil {
		return errors.New("discovery: request state could not be saved")
	}
	return nil
}

func (s *Service) addEvent(ctx context.Context, q querier, requestID, actor, action, fromStatus, toStatus, message string) error {
	_, err := q.Exec(ctx, `INSERT INTO discovery_request_events (request_id, actor, action, from_status, to_status, message)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6)`, requestID, actor, action, fromStatus, toStatus, message)
	if err != nil {
		return errors.New("discovery: the audit trail could not be recorded")
	}
	return nil
}

func (s *Service) events(ctx context.Context, requestID string) ([]Event, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, request_id, actor, action, from_status, to_status, message, created_at
		FROM discovery_request_events WHERE request_id = ?1 ORDER BY id LIMIT 200`, requestID)
	if err != nil {
		return nil, errors.New("discovery: the audit trail could not be loaded")
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var event Event
		if err := rows.Scan(&event.ID, &event.RequestID, &event.Actor, &event.Action, &event.FromStatus,
			&event.ToStatus, &event.Message, &event.CreatedAt); err != nil {
			return nil, errors.New("discovery: the audit trail could not be loaded")
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *Service) addComment(ctx context.Context, requestID, userID, body string) (Comment, error) {
	comment := Comment{RequestID: requestID, UserID: userID, Body: body}
	if err := s.pool.QueryRow(ctx, `INSERT INTO discovery_request_comments (request_id, user_id, body)
		VALUES (?1, ?2, ?3) RETURNING id, created_at`, requestID, userID, body).Scan(&comment.ID, &comment.CreatedAt); err != nil {
		return Comment{}, errors.New("discovery: the comment could not be saved")
	}
	return comment, nil
}

func (s *Service) comments(ctx context.Context, requestID string) ([]Comment, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, request_id, user_id, body, created_at
		FROM discovery_request_comments WHERE request_id = ?1 ORDER BY id LIMIT 200`, requestID)
	if err != nil {
		return nil, errors.New("discovery: comments could not be loaded")
	}
	defer rows.Close()
	comments := []Comment{}
	for rows.Next() {
		var comment Comment
		if err := rows.Scan(&comment.ID, &comment.RequestID, &comment.UserID, &comment.Body, &comment.CreatedAt); err != nil {
			return nil, errors.New("discovery: comments could not be loaded")
		}
		comments = append(comments, comment)
	}
	return comments, rows.Err()
}

// approvalsToResume lists interrupted approvals; updated_at keeps the retry from racing the original attempt.
func (s *Service) approvalsToResume(ctx context.Context, olderThan int, limit int) ([]Request, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+requestColumns+` FROM discovery_requests
		WHERE status = 'approving' AND updated_at < ?1
		ORDER BY updated_at LIMIT ?2`, time.Now().UTC().Add(-time.Duration(olderThan)*time.Second), limit)
	if err != nil {
		return nil, errors.New("discovery: requests could not be loaded")
	}
	defer rows.Close()
	return scanRequests(rows)
}

// pendingRequests lists, after one request in creation order, those whose title or seasons the library appears to monitor; it mirrors covers.
func (s *Service) pendingRequests(ctx context.Context, after string, limit int) ([]Request, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+requestColumns+` FROM discovery_requests r
		WHERE r.status = 'pending' AND r.rowid > coalesce((SELECT rowid FROM discovery_requests WHERE id = ?2), 0) AND (
			(r.media_type = 'movie' AND EXISTS (SELECT 1 FROM movies m WHERE m.imdb_id = lower(r.provider_id)
				AND m.data->>'monitored'))
			OR (r.media_type = 'tv' AND EXISTS (SELECT 1 FROM tv_series t WHERE t.imdb_id = lower(r.provider_id) AND t.data->>'monitored'
				AND (r.seasons = '[]' AND coalesce(t.data->>'monitorMode', 'all') <> 'none'
					OR r.seasons <> '[]' AND NOT EXISTS (SELECT 1 FROM json_each(r.seasons) n WHERE
						EXISTS (SELECT 1 FROM tv_episodes e WHERE e.series_id = t.id AND e.season = n.value
							AND NOT e.data->>'monitored' AND coalesce(json_array_length(e.data, '$.files'), 0) = 0)
						OR NOT (EXISTS (SELECT 1 FROM tv_episodes e WHERE e.series_id = t.id AND e.season = n.value)
							AND EXISTS (SELECT 1 FROM tv_automation a WHERE a.name = 'season-' || t.id || '-' || n.value))
						AND n.value NOT IN (SELECT value FROM json_each(t.data, '$.monitoredSeasons'))
						AND coalesce(t.data->>'monitorMode', 'all') NOT IN ('all', 'missing'))))))
		ORDER BY r.rowid LIMIT ?1`, limit, after)
	if err != nil {
		return nil, errors.New("discovery: requests could not be loaded")
	}
	defer rows.Close()
	return scanRequests(rows)
}

func (s *Service) trackedRequests(ctx context.Context, limit int) ([]Request, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+requestColumns+` FROM discovery_requests
		WHERE status IN ('approved', 'available') ORDER BY updated_at LIMIT ?1`, limit)
	if err != nil {
		return nil, errors.New("discovery: requests could not be loaded")
	}
	defer rows.Close()
	return scanRequests(rows)
}

func (s *Service) markTask(ctx context.Context, name string) error {
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO discovery_automation (name, last_run) VALUES (?1, ?2) ON CONFLICT (name) DO UPDATE SET last_run = EXCLUDED.last_run`, name, time.Now().UTC()); err != nil {
		return errors.New("discovery: task state could not be saved")
	}
	return nil
}

func (s *Service) insertRecommendation(ctx context.Context, rec Recommendation) error {
	input, err := encodeJSON(rec.Input)
	if err != nil {
		return err
	}
	candidates, err := encodeJSON(rec.Candidates)
	if err != nil {
		return err
	}
	warnings, err := encodeJSON(rec.Warnings)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO discovery_recommendations
		(id, user_id, model, media_type, input, candidates, warnings) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`,
		rec.ID, rec.UserID, rec.Model, rec.MediaType, input, candidates, warnings)
	if err != nil {
		return errors.New("discovery: the recommendation could not be saved")
	}
	return nil
}

func scanRecommendation(row rowScanner) (Recommendation, error) {
	var rec Recommendation
	var input, candidates, warnings []byte
	if err := row.Scan(&rec.ID, &rec.UserID, &rec.Model, &rec.MediaType, &input, &candidates, &warnings,
		&rec.AcceptedAt, &rec.AcceptedAction, &rec.AcceptedID, &rec.CreatedAt); err != nil {
		return Recommendation{}, err
	}
	if err := json.Unmarshal(input, &rec.Input); err != nil {
		return Recommendation{}, errors.New("discovery: the recommendation is unreadable")
	}
	rec.Candidates = []Candidate{}
	if err := json.Unmarshal(candidates, &rec.Candidates); err != nil {
		return Recommendation{}, errors.New("discovery: the recommendation is unreadable")
	}
	rec.Warnings = []string{}
	_ = json.Unmarshal(warnings, &rec.Warnings)
	return rec, nil
}

func (s *Service) recommendation(ctx context.Context, id string) (Recommendation, error) {
	rec, err := scanRecommendation(s.pool.QueryRow(ctx, `SELECT `+recommendationColumns+` FROM discovery_recommendations WHERE id = ?1`, id))
	if errors.Is(err, db.ErrNoRows) {
		return Recommendation{}, ErrNotFound
	}
	if err != nil {
		return Recommendation{}, err
	}
	return rec, nil
}

func (s *Service) recommendations(ctx context.Context, userID string, limit int) ([]Recommendation, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+recommendationColumns+` FROM discovery_recommendations
		WHERE user_id = ?1 ORDER BY created_at DESC LIMIT ?2`, userID, limit)
	if err != nil {
		return nil, errors.New("discovery: recommendations could not be loaded")
	}
	defer rows.Close()
	list := []Recommendation{}
	for rows.Next() {
		rec, err := scanRecommendation(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, rec)
	}
	return list, rows.Err()
}

func (s *Service) markRecommendationAccepted(ctx context.Context, rec Recommendation, action, id string) error {
	candidates, err := encodeJSON(rec.Candidates)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE discovery_recommendations
		SET accepted_at = ?5, accepted_action = ?2, accepted_id = ?3, candidates = ?4 WHERE id = ?1`,
		rec.ID, action, id, candidates, time.Now().UTC()); err != nil {
		return errors.New("discovery: the recommendation could not be updated")
	}
	return nil
}

func (s *Service) updateRecommendationCandidates(ctx context.Context, id string, list []Candidate) error {
	raw, err := encodeJSON(list)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE discovery_recommendations SET candidates = ?2 WHERE id = ?1`, id, raw); err != nil {
		return errors.New("discovery: the recommendation could not be updated")
	}
	return nil
}

func (s *Service) latestRecommendationForTypes(ctx context.Context, userID string, mediaTypes []string) (*Recommendation, error) {
	marks := make([]string, len(mediaTypes))
	args := make([]any, 0, len(mediaTypes)+1)
	args = append(args, userID)
	for i, mediaType := range mediaTypes {
		args = append(args, mediaType)
		marks[i] = "?" + strconv.Itoa(i+2)
	}
	rec, err := scanRecommendation(s.pool.QueryRow(ctx, `SELECT `+recommendationColumns+` FROM discovery_recommendations
		WHERE user_id = ?1 AND media_type IN (`+strings.Join(marks, ", ")+`)
		ORDER BY created_at DESC LIMIT 1`, args...))
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Service) recordDismissal(ctx context.Context, userID, mediaType, titleKey, title, providerID string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO discovery_dismissals (user_id, media_type, title_key, title, provider_id, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6)
		ON CONFLICT (user_id, media_type, title_key) DO UPDATE SET title = EXCLUDED.title, provider_id = EXCLUDED.provider_id, created_at = ?6`,
		userID, mediaType, titleKey, title, providerID, time.Now().UTC())
	if err != nil {
		return errors.New("discovery: dismissal could not be recorded")
	}
	return nil
}

func (s *Service) dismissals(ctx context.Context, userID string, mediaTypes []string, limit int) ([]string, map[string]bool, error) {
	marks := make([]string, len(mediaTypes))
	args := make([]any, 0, len(mediaTypes)+2)
	args = append(args, userID)
	for i, mediaType := range mediaTypes {
		args = append(args, mediaType)
		marks[i] = "?" + strconv.Itoa(i+2)
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, `SELECT media_type, title_key, title, provider_id FROM discovery_dismissals
		WHERE user_id = ?1 AND media_type IN (`+strings.Join(marks, ", ")+`)
		ORDER BY created_at DESC LIMIT ?`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, map[string]bool{}, err
	}
	defer rows.Close()
	titles := []string{}
	keys := map[string]bool{}
	for rows.Next() {
		var mediaType, titleKey, title, providerID string
		if err := rows.Scan(&mediaType, &titleKey, &title, &providerID); err != nil {
			return nil, map[string]bool{}, err
		}
		keys[mediaType+"\x00"+titleKey] = true
		if providerID != "" {
			keys[mediaType+"\x00id:"+strings.ToLower(providerID)] = true
		}
		if title != "" {
			titles = append(titles, title)
		}
	}
	return titles, keys, rows.Err()
}

func (s *Service) userJellyfinID(ctx context.Context, userID string) string {
	var jellyfinID string
	_ = s.pool.QueryRow(ctx, `SELECT coalesce(jellyfin_id, '') FROM auth_users WHERE id = ?1`, userID).Scan(&jellyfinID)
	return strings.TrimSpace(jellyfinID)
}
