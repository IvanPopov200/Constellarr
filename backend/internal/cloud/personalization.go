package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
)

var ErrPersonalization = errors.New("Cloud recommendations are off for this viewer")

func (s *Service) Personalization(ctx context.Context, actor string) (Personalization, error) {
	var pref Personalization
	if s == nil || actor == "" {
		return pref, nil
	}
	st := s.current.Load()
	if !st.Enabled || !st.AI {
		return pref, nil
	}
	pref.Available = st.AIAvailable && !st.PendingSync
	if err := s.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM cloud_personalization WHERE user_id=?)", actor).Scan(&pref.Enabled); err != nil {
		return Personalization{}, errStore
	}
	return pref, nil
}

func (s *Service) SetPersonalization(ctx context.Context, actor string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if actor == "" {
		return ErrInvalid
	}
	query := "DELETE FROM cloud_personalization WHERE user_id=?"
	if enabled {
		pref, err := s.Personalization(ctx, actor)
		if err != nil {
			return err
		}
		if !pref.Available {
			return ErrPersonalization
		}
		query = "INSERT OR IGNORE INTO cloud_personalization(user_id) VALUES (?)"
	}
	if _, err := s.pool.Exec(ctx, query, actor); err != nil {
		return errStore
	}
	return nil
}

var genreName = regexp.MustCompile(`^[\pL\pN &+./,'’-]{1,40}$`)

func (s *Service) Recommend(ctx context.Context, actor string, genres []string, count int) (string, error) {
	st := s.current.Load()
	pref, err := s.Personalization(ctx, actor)
	if err != nil {
		return "", err
	}
	if !pref.Available || !pref.Enabled {
		return "", ErrPersonalization
	}
	selected := []string{}
	for _, genre := range genres {
		if genreName.MatchString(genre) {
			selected = append(selected, genre)
			if len(selected) == 10 {
				break
			}
		}
	}
	body := map[string]any{"genres": selected, "count": min(count, 10), "mediaType": "any"}
	var reply json.RawMessage
	if err := s.request(ctx, st, "POST", "recommendations", body, &reply); err != nil {
		return "", s.checkRevoked(ctx, st, err)
	}
	return string(reply), nil
}
