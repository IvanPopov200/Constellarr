package torrents

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/IvanPopov200/Constellarr/backend/internal/trackerworker"
	"github.com/jackc/pgx/v5"
)

const workerIndexers = "/api/v1/indexer"

type workerIndexer struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Definition string `json:"definitionName"`
}

func workerName(definition string) string { return "Constellarr - " + definition }
func workerPath(id int) string            { return workerIndexers + "/" + strconv.Itoa(id) }
func (i workerIndexer) matches(id string) bool {
	return i.ID > 0 && i.Name == workerName(id) && (trackerTemplate{Definition: i.Definition}).id() == id
}

var errReconnect = errors.New("the saved tracker connection is missing. Reconnect it with your tracker credentials")

// Check ownership before using a numeric worker ID, which can change after restoring either database.
func (s *Service) ownedPrivateTracker(ctx context.Context, source storedSource) (json.RawMessage, error) {
	if s.privateTrackers == nil {
		return nil, errWorkerUnavailable
	}
	var raw json.RawMessage
	if err := s.privateTrackers.Do(ctx, "GET", workerPath(source.workerID), nil, &raw); err != nil {
		if errors.Is(err, trackerworker.ErrNotFound) {
			return nil, errReconnect
		}
		return nil, err
	}
	var row workerIndexer
	if json.Unmarshal(raw, &row) != nil || row.ID != source.workerID || !row.matches(source.source.DefinitionID) {
		return nil, errReconnect
	}
	return raw, nil
}

func managedFeedURL(base, target *url.URL) bool {
	if base.Scheme != target.Scheme || !sameOrigin(base, target) || target.User != nil {
		return false
	}
	prefix := strings.TrimSuffix(base.Path, "/api")
	return target.EscapedPath() == base.EscapedPath() || target.EscapedPath() == prefix+"/download" || target.EscapedPath() == "/api/v1/indexer"+prefix+"/download"
}

func (s *Service) testPrivateSource(ctx context.Context, source storedSource) (SourceTest, error) {
	raw, err := s.ownedPrivateTracker(ctx, source)
	if err == nil {
		err = s.privateTrackers.Do(ctx, "POST", workerIndexers+"/test", raw, nil)
	}
	if err != nil {
		return SourceTest{Error: err.Error()}, nil
	}
	return SourceTest{OK: true, Caps: []string{"search"}}, nil
}

// Keep the lock across both stores. A named remote record can be reclaimed if a previous request lost its response.
func (s *Service) connectPrivate(ctx context.Context, id string, values map[string]any) (Source, error) {
	t, err := s.privateTemplate(ctx, id)
	if err != nil {
		return Source{}, err
	}
	t, err = t.configure(values)
	if err != nil {
		return Source{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Source{}, storeError("connect private tracker", err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, workerName(id)); err != nil {
		return Source{}, storeError("lock tracker", err)
	}

	var remote []workerIndexer
	if err = s.privateTrackers.Do(ctx, "GET", workerIndexers, nil, &remote); err != nil {
		return Source{}, err
	}
	var workerID int
	for _, row := range remote {
		if row.matches(id) {
			workerID = row.ID
			break
		}
	}
	var profiles []struct {
		ID int `json:"id"`
	}
	if err = s.privateTrackers.Do(ctx, "GET", "/api/v1/appprofile", nil, &profiles); err != nil {
		return Source{}, err
	}
	if len(profiles) == 0 || profiles[0].ID <= 0 {
		return Source{}, errors.New("the private tracker worker has no search profile")
	}
	name := t.Name
	t.Name = workerName(id)
	request := struct {
		trackerTemplate
		ID       int  `json:"id,omitempty"`
		Profile  int  `json:"appProfileId"`
		Priority int  `json:"priority"`
		Enable   bool `json:"enable"`
		Redirect bool `json:"redirect"`
	}{t, workerID, profiles[0].ID, 25, true, false}

	// The enabled create/update endpoint authenticates to the tracker before it saves.
	if workerID == 0 {
		var saved workerIndexer
		if err = s.privateTrackers.Do(ctx, "POST", workerIndexers, request, &saved); err != nil {
			return Source{}, err
		}
		if !saved.matches(id) {
			return Source{}, errors.New("the private tracker worker returned an unexpected connection")
		}
		workerID = saved.ID
	} else if err = s.privateTrackers.Do(ctx, "PUT", workerPath(workerID), request, nil); err != nil {
		return Source{}, err
	}
	stored, err := scanSource(tx.QueryRow(ctx, `INSERT INTO torrent_sources (id,name,url,definition_id,worker_id) VALUES ($1,$2,'',$3,$4)
		ON CONFLICT (definition_id) WHERE definition_id <> '' DO UPDATE SET worker_id=EXCLUDED.worker_id, updated_at=now()
		WHERE torrent_sources.worker_id>0 RETURNING `+sourceColumns, rand.Text(), name, id, workerID))
	if err != nil {
		return Source{}, storeError("save private tracker", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return Source{}, storeError("commit private tracker", err)
	}
	return stored.source, s.loadSourceLimits(ctx)
}

func (s *Service) deletePrivateSource(ctx context.Context, current storedSource) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return storeError("remove private tracker", err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, workerName(current.source.DefinitionID)); err != nil {
		return storeError("lock tracker", err)
	}
	current, err = scanSource(tx.QueryRow(ctx, `SELECT `+sourceColumns+` FROM torrent_sources WHERE id=$1 FOR UPDATE`, current.source.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return storeError("load private tracker", err)
	}
	if _, err = s.ownedPrivateTracker(ctx, current); err == nil {
		err = s.privateTrackers.Do(ctx, "DELETE", workerPath(current.workerID), nil, nil)
	}
	if err != nil && !errors.Is(err, errReconnect) && !errors.Is(err, trackerworker.ErrNotFound) {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM torrent_sources WHERE id=$1`, current.source.ID); err != nil {
		return storeError("remove private tracker", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return storeError("commit tracker removal", err)
	}
	return s.loadSourceLimits(ctx)
}
