package torrents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/cardigann"
	"github.com/IvanPopov200/Constellarr/backend/internal/db"
)

var errReconnect = errors.New("the saved tracker connection is missing. Reconnect it with your tracker credentials")

func (s *Service) connectPrivate(ctx context.Context, id string, values map[string]any) (Source, error) {
	def, err := s.definitions.Get(ctx, id)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !def.IsPrivate()) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, err
	}
	cfg, err := def.Configure(values)
	if err != nil {
		return Source{}, invalid(err.Error())
	}
	var session cardigann.Session
	if def.Login != nil {
		session, err = s.cardigann.Login(ctx, def, cfg, session)
	} else {
		_, session, err = s.cardigann.Search(ctx, def, cfg, session, "")
	}
	if err != nil {
		return Source{}, invalid(err.Error())
	}
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return Source{}, ErrInvalid
	}
	cookiesJSON, err := marshalCookies(session)
	if err != nil {
		return Source{}, ErrInvalid
	}
	stored, err := scanSource(s.pool.QueryRow(ctx, `INSERT INTO torrent_sources (id, name, url, definition_id, worker_id, definition_private, definition_config, definition_cookies)
		VALUES (?1, ?2, '', ?3, 0, true, ?4, ?5)
		ON CONFLICT (definition_id) WHERE definition_id <> '' DO UPDATE SET
			worker_id = 0,
			definition_private = true,
			definition_config = EXCLUDED.definition_config,
			definition_cookies = EXCLUDED.definition_cookies,
			updated_at = `+db.Now+`
		WHERE torrent_sources.definition_private OR torrent_sources.worker_id > 0
		RETURNING `+sourceColumns, rand.Text(), def.Name, def.ID, string(cfgJSON), cookiesJSON))
	if errors.Is(err, db.ErrNoRows) {
		return Source{}, ErrConflict
	}
	if err != nil {
		return Source{}, storeError("save private tracker", err)
	}
	return stored.source, s.loadSourceLimits(ctx)
}

func (s *Service) definitionContext(ctx context.Context, source storedSource) (*cardigann.Definition, map[string]any, cardigann.Session, error) {
	def, err := s.definitions.Get(ctx, source.source.DefinitionID)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, cardigann.Session{}, errors.New("indexer definition is not available in the catalog")
	}
	if err != nil {
		return nil, nil, cardigann.Session{}, err
	}
	cfg := map[string]any{}
	if source.defConfig != "" {
		_ = json.Unmarshal([]byte(source.defConfig), &cfg)
	}
	if source.source.Managed && len(cfg) == 0 {
		return nil, nil, cardigann.Session{}, errReconnect
	}
	if len(cfg) == 0 {
		cfg, err = def.Configure(nil)
		if err != nil {
			return nil, nil, cardigann.Session{}, err
		}
	} else {
		if base, _ := cfg["baseUrl"].(string); base == "" {
			cfg["baseUrl"] = def.PrimaryLink()
		}
		if site, _ := cfg["sitelink"].(string); site == "" {
			base, _ := cfg["baseUrl"].(string)
			if !strings.HasSuffix(base, "/") {
				base += "/"
			}
			cfg["sitelink"] = base
		}
	}
	session := unmarshalCookies(source.defCookies)
	return def, cfg, session, nil
}

func (s *Service) testDefinitionSource(ctx context.Context, source storedSource) (SourceTest, error) {
	def, cfg, session, err := s.definitionContext(ctx, source)
	if err != nil {
		return SourceTest{Error: err.Error()}, nil
	}
	if source.source.Managed && def.Login != nil {
		updated, loginErr := s.cardigann.Login(ctx, def, cfg, session)
		if loginErr != nil {
			return SourceTest{Error: loginErr.Error()}, nil
		}
		s.persistCookies(ctx, source, updated)
		return SourceTest{OK: true, Caps: []string{"search"}}, nil
	}
	_, updated, searchErr := s.cardigann.Search(ctx, def, cfg, session, "")
	if searchErr != nil {
		return SourceTest{Error: searchErr.Error()}, nil
	}
	s.persistCookies(ctx, source, updated)
	return SourceTest{OK: true, Caps: []string{"search"}}, nil
}

func (s *Service) definitionSearch(ctx context.Context, source storedSource, query string) ([]SearchResult, error) {
	def, cfg, session, err := s.definitionContext(ctx, source)
	if err != nil {
		return nil, err
	}
	rawResults, updated, err := s.cardigann.Search(ctx, def, cfg, session, query)
	s.persistCookies(ctx, source, updated)
	if err != nil {
		return nil, err
	}
	results := make([]SearchResult, 0, min(len(rawResults), maxResultsPerSource))
	for _, r := range rawResults {
		if len(results) >= maxResultsPerSource {
			break
		}
		title := sanitizeDisplayName(r.Title)
		if title == "" {
			continue
		}
		magnet := strings.TrimSpace(r.Magnet)
		if magnet == "" && r.InfoHash != "" {
			magnet = magnetFromInfoHash(r.InfoHash, title)
		}
		link := strings.TrimSpace(r.Link)
		if link == "" && magnet == "" {
			continue
		}
		guid := firstNonEmpty(r.GUID, link, magnet, title)
		sum := sha256.Sum256([]byte(source.source.ID + "\x00" + guid))
		id := hex.EncodeToString(sum[:])[:20]
		isPrivate := source.source.Managed || r.Private
		s.results.put(id, cachedResult{
			sourceID: source.source.ID,
			url:      link,
			magnet:   magnet,
			private:  isPrivate,
			title:    title,
			expires:  time.Now().Add(resultTTL),
		})
		out := SearchResult{
			ID:        id,
			SourceID:  source.source.ID,
			Source:    source.source.Name,
			Title:     title,
			Size:      r.Size,
			Seeders:   r.Seeders,
			Leechers:  r.Leechers,
			Published: r.Published,
			Category:  sanitizeDisplayName(r.Category),
		}
		if !isPrivate {
			hash := r.InfoHash
			if hash == "" && magnet != "" {
				if parsed, err := parseMagnet(magnet); err == nil {
					hash = parsed
				}
			}
			out.Magnet = magnetFromInfoHash(hash, title)
		}
		results = append(results, out)
	}
	return results, nil
}

func (s *Service) resolveDefinitionDownload(ctx context.Context, source storedSource, rawURL string) ([]byte, string, error) {
	def, cfg, session, err := s.definitionContext(ctx, source)
	if err != nil {
		return nil, "", err
	}
	payload, magnet, updated, err := s.cardigann.ResolveDownload(ctx, def, cfg, session, rawURL)
	s.persistCookies(ctx, source, updated)
	return payload, magnet, err
}

func (s *Service) persistCookies(ctx context.Context, source storedSource, session cardigann.Session) {
	if s.pool == nil || source.source.ID == "" {
		return
	}
	encoded, err := marshalCookies(session)
	if err != nil || encoded == source.defCookies {
		return
	}
	_, _ = s.pool.Exec(ctx, `UPDATE torrent_sources SET definition_cookies = ?2 WHERE id = ?1`, source.source.ID, encoded)
}

func marshalCookies(session cardigann.Session) (string, error) {
	if len(session.Cookies) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(session.Cookies)
	if err != nil {
		return "[]", err
	}
	return string(raw), nil
}

func unmarshalCookies(raw string) cardigann.Session {
	if raw == "" || raw == "[]" {
		return cardigann.Session{}
	}
	var cookies []cardigann.StoredCookie
	if json.Unmarshal([]byte(raw), &cookies) != nil {
		return cardigann.Session{}
	}
	return cardigann.Session{Cookies: cookies}
}
