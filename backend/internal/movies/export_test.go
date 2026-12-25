package movies

import "time"

// AgeJellyfinIndex makes the item index look older and forgets requested scans, so a test need not wait for either.
func (s *Store) AgeJellyfinIndex(age time.Duration) {
	s.jellyfin.mu.Lock()
	defer s.jellyfin.mu.Unlock()
	s.jellyfin.at = s.jellyfin.at.Add(-age)
	jellyfinScanAt.Store(0)
}

// SettleJellyfinIndex waits for a refresh that a lookup started in the background.
func (s *Store) SettleJellyfinIndex() {
	s.jellyfin.rebuild.Lock()
	defer s.jellyfin.rebuild.Unlock()
}
