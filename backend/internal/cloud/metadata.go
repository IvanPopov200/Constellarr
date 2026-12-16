package cloud

import (
	"net/http"
	"os"
	"strings"
)

// MetadataBase distinguishes a saved third-party proxy from the release default.
func (s *Service) MetadataBase(saved string) (string, bool) {
	if s == nil {
		return "", false
	}
	st := s.current.Load()
	if st.Legacy {
		return "", false
	}
	saved = strings.TrimRight(strings.TrimSpace(saved), "/")
	legacy := strings.TrimRight(strings.TrimSpace(os.Getenv("OMDB_PROXY_URL")), "/")
	managed := saved == "" || st.Removals[saved] != "" || strings.EqualFold(saved, legacy) ||
		strings.EqualFold(saved, s.endpoint) || strings.EqualFold(saved, s.endpoint+"/v1/metadata")
	if !managed {
		return "", false
	}
	if st.Enabled && !st.PendingSync {
		return s.endpoint + "/v1/metadata/", true
	}
	return "", true
}

// RoundTrip checks consent again for long-running jobs that retained an older client.
func (s *Service) RoundTrip(req *http.Request) (*http.Response, error) {
	st := s.current.Load()
	if !st.Enabled || st.PendingSync || req.Method != "GET" || !strings.HasPrefix(req.URL.String(), s.endpoint+"/v1/metadata/") {
		return nil, ErrUnavailable
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+st.Token)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		_ = s.checkRevoked(req.Context(), st, errRevoked)
	}
	return resp, err
}
