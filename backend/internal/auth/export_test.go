package auth

import "time"

// ExpirePairings ages every outstanding pairing code past its deadline.
func ExpirePairings(s *Service) {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	for code, pending := range s.pairings {
		pending.expires = time.Now().Add(-time.Second)
		s.pairings[code] = pending
	}
}
