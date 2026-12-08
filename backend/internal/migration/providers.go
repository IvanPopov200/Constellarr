package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/IvanPopov200/Constellarr/backend/internal/usenet"
)

const maxIndexerInspections = 25

type prowlarrIndexer struct {
	ID             int      `json:"id"`
	Name           string   `json:"name"`
	Enable         bool     `json:"enable"`
	Implementation string   `json:"implementation"`
	DefinitionName string   `json:"definitionName"`
	Protocol       string   `json:"protocol"`
	Priority       int      `json:"priority"`
	IndexerUrls    []string `json:"indexerUrls"`
	Fields         []struct {
		Name  string `json:"name"`
		Value any    `json:"value"`
	} `json:"fields"`
}

func indexerCandidateKey(id int) string { return fmt.Sprintf("%s:%d", AppProwlarr, id) }

// discoverProwlarr lists NZB indexer candidates and torrent indexers for the torrent module.
func (s *Service) discoverProwlarr(ctx context.Context, connection Connection) (snapshot, providerSecrets, error) {
	headers := map[string]string{"X-Api-Key": connection.APIKey}
	var status arrStatus
	if err := s.requestJSON(ctx, connection, http.MethodGet, "/api/v1/system/status", headers, nil, &status); err != nil {
		return snapshot{}, providerSecrets{}, err
	}
	var indexers []prowlarrIndexer
	if err := s.requestJSON(ctx, connection, http.MethodGet, "/api/v1/indexer", headers, nil, &indexers); err != nil {
		return snapshot{}, providerSecrets{}, err
	}
	out := snapshot{Versions: map[App]string{AppProwlarr: status.Version}}
	secrets := providerSecrets{indexers: map[string]indexerSecret{}}
	// Prowlarr priority 1 is searched first, so imports keep that order.
	slices.SortStableFunc(indexers, func(a, b prowlarrIndexer) int { return a.Priority - b.Priority })
	inspected := 0
	masked := false
	for _, indexer := range indexers {
		if !indexer.Enable || inspected >= maxIndexerInspections {
			continue
		}
		protocol := strings.ToLower(strings.TrimSpace(indexer.Protocol))
		if protocol != "usenet" && protocol != "torrent" {
			continue
		}
		inspected++
		name := strings.TrimSpace(indexer.Name)
		if name == "" {
			name = fmt.Sprintf("Indexer %d", indexer.ID)
		}
		if protocol == "torrent" {
			out.Torznab = append(out.Torznab, TorznabPlan{
				Key: indexerCandidateKey(indexer.ID), Source: AppProwlarr, Name: name,
				URL:      fmt.Sprintf("%s/%d/api", connection.URL, indexer.ID),
				Protocol: "torrent", APIKeySet: connection.APIKey != "",
			})
			continue
		}
		detail := indexer
		if len(detail.Fields) == 0 {
			if err := s.requestJSON(ctx, connection, http.MethodGet, fmt.Sprintf("/api/v1/indexer/%d", indexer.ID), headers, nil, &detail); err != nil {
				out.Warnings = append(out.Warnings, sanitize(fmt.Sprintf("Prowlarr indexer %s could not be read: %s", indexer.Name, err.Error()), connection.secrets()))
				continue
			}
		}
		baseURL, _ := prowlarrField(detail, "baseurl")
		if baseURL == "" && len(detail.IndexerUrls) > 0 {
			baseURL = strings.TrimSpace(detail.IndexerUrls[0])
		}
		apiPath, _ := prowlarrField(detail, "apipath")
		apiKey, _ := prowlarrField(detail, "apikey")
		apiKeyMasked := isMaskedSecret(apiKey)
		var notes []string
		if apiKeyMasked {
			apiKey = ""
			masked = true
			notes = []string{"API key hidden by Prowlarr; enter it in Mappings or add disabled"}
		}
		feedURL := newznabURL(baseURL, apiPath)
		if feedURL == "" || (apiKey == "" && !apiKeyMasked) {
			out.Unsupported = append(out.Unsupported, Unsupported{Area: "indexer", Detail: fmt.Sprintf("Prowlarr indexer %q has no readable base URL or API key", name)})
			continue
		}
		key := indexerCandidateKey(indexer.ID)
		out.Indexers = append(out.Indexers, IndexerPlan{
			Key: key, Source: AppProwlarr, Name: name, URL: feedURL,
			APIKeySet: apiKey != "", APIKeyMasked: apiKeyMasked, Notes: notes,
		})
		secrets.indexers[key] = indexerSecret{Name: name, URL: feedURL, APIKey: apiKey, APIKeyMasked: apiKeyMasked}
	}
	if masked {
		out.Warnings = append(out.Warnings, "Prowlarr hides indexer API keys in its API; enter them in Mappings to enable on import, or add them later in Settings → Connections.")
	}
	if len(out.Torznab) > 0 && connection.APIKey == "" {
		out.Warnings = append(out.Warnings, "Prowlarr torrent indexers need an API key to be imported as Torznab sources")
	}
	return out, secrets, nil
}

func newznabURL(baseURL, apiPath string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	apiPath = strings.Trim(apiPath, "/")
	if apiPath != "" && !strings.HasSuffix(base, "/"+apiPath) {
		base += "/" + apiPath
	}
	return base
}

func prowlarrField(indexer prowlarrIndexer, name string) (string, bool) {
	for _, field := range indexer.Fields {
		if strings.EqualFold(field.Name, name) {
			value, _ := field.Value.(string)
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

type sabServer struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayname"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Connections int    `json:"connections"`
	SSL         int    `json:"ssl"`
	Enable      int    `json:"enable"`
	Priority    int    `json:"priority"`
}

type sabConfig struct {
	Status *bool  `json:"status"`
	Error  string `json:"error"`
	Config struct {
		Servers []sabServer `json:"servers"`
	} `json:"config"`
}

// newsServer is one enabled server read from a download client; rank orders servers, and servers ranked after the best are backups.
type newsServer struct {
	key, name, host    string
	port, connections  int
	username, password string
	usernameMasked     bool
	passwordMasked     bool
	tls                bool
	rank               int
	notes              []string
}

// newsSnapshot turns download client servers into plan entries in priority order.
func newsSnapshot(app App, servers []newsServer) (snapshot, providerSecrets, error) {
	if len(servers) == 0 {
		return snapshot{}, providerSecrets{}, fmt.Errorf("%w: %s has no enabled news server with a host", ErrInvalid, app)
	}
	slices.SortStableFunc(servers, func(a, b newsServer) int { return a.rank - b.rank })
	out := snapshot{}
	secrets := providerSecrets{usenet: map[string]usenetSecret{}}
	for _, server := range servers {
		connections := min(max(server.connections, 1), usenet.MaxConnections)
		out.UsenetSources = append(out.UsenetSources, UsenetPlan{
			Key: server.key, Source: app, Name: firstNonEmpty(server.name, server.host), Host: server.host, Port: server.port,
			UsernameSet: server.username != "", UsernameMasked: server.usernameMasked, PasswordMasked: server.passwordMasked,
			Connections: connections, TLS: server.tls, Backup: server.rank > servers[0].rank, Notes: server.notes,
		})
		secrets.usenet[server.key] = usenetSecret{
			Host: server.host, Port: server.port, Username: server.username, UsernameMasked: server.usernameMasked,
			Password: server.password, PasswordMasked: server.passwordMasked, Connections: connections,
		}
	}
	return out, secrets, nil
}

// isMaskedSecret detects asterisk placeholders such as Prowlarr's "********", SABnzbd's "**********", and NZBGet's "***".
func isMaskedSecret(secret string) bool {
	p := strings.TrimSpace(secret)
	return p != "" && strings.Trim(p, "*") == ""
}

func (s *Service) discoverSABnzbd(ctx context.Context, connection Connection) (snapshot, providerSecrets, error) {
	var config sabConfig
	query := url.Values{"mode": {"get_config"}, "output": {"json"}, "apikey": {connection.APIKey}}
	if err := s.requestJSON(ctx, connection, http.MethodGet, "/api?"+query.Encode(), nil, nil, &config); err != nil {
		return snapshot{}, providerSecrets{}, err
	}
	if config.Status != nil && !*config.Status {
		return snapshot{}, providerSecrets{}, &upstreamError{app: AppSABnzbd, status: http.StatusUnauthorized, reason: firstNonEmpty(config.Error, "authorization failed; check the API key")}
	}
	// SABnzbd priority 0 is the highest; lower priorities only fetch what higher ones lack.
	var servers []newsServer
	masked := false
	for i, server := range config.Config.Servers {
		host := strings.TrimSpace(server.Host)
		if host == "" {
			host = strings.TrimSpace(server.Name)
			if splitHost, _, err := net.SplitHostPort(host); err == nil && splitHost != "" {
				host = splitHost
			}
		}
		if server.Enable == 0 || host == "" {
			continue
		}
		username := server.Username
		usernameMasked := isMaskedSecret(username)
		if usernameMasked {
			username = ""
			masked = true
		}
		password := server.Password
		passwordMasked := isMaskedSecret(password)
		var notes []string
		if passwordMasked {
			password = ""
			masked = true
		}
		if usernameMasked || passwordMasked {
			notes = []string{"password hidden by SABnzbd; enter it in Mappings or add disabled"}
		}
		servers = append(servers, newsServer{
			key: fmt.Sprintf("%s:%d", AppSABnzbd, i+1), name: firstNonEmpty(server.DisplayName, server.Name), host: host, port: server.Port,
			connections: server.Connections, username: username, usernameMasked: usernameMasked,
			password: password, passwordMasked: passwordMasked, tls: server.SSL != 0, rank: server.Priority, notes: notes,
		})
	}
	out, secrets, err := newsSnapshot(AppSABnzbd, servers)
	if err == nil && masked {
		out.Warnings = append(out.Warnings, "SABnzbd hides news server passwords in its API; enter them in Mappings to enable on import, or add them later in Settings → Connections.")
	}
	return out, secrets, err
}

type nzbgetEnvelope struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (s *Service) discoverNZBGet(ctx context.Context, connection Connection) (snapshot, providerSecrets, error) {
	var version nzbgetEnvelope
	if err := s.requestJSON(ctx, connection, http.MethodPost, "/jsonrpc", nil, map[string]any{"method": "version"}, &version); err != nil {
		return snapshot{}, providerSecrets{}, err
	}
	if version.Error != nil {
		return snapshot{}, providerSecrets{}, &upstreamError{app: AppNZBGet, reason: firstNonEmpty(version.Error.Message, "the RPC request was rejected")}
	}
	var config nzbgetEnvelope
	if err := s.requestJSON(ctx, connection, http.MethodPost, "/jsonrpc", nil, map[string]any{"method": "config"}, &config); err != nil {
		return snapshot{}, providerSecrets{}, err
	}
	if config.Error != nil {
		return snapshot{}, providerSecrets{}, &upstreamError{app: AppNZBGet, reason: firstNonEmpty(config.Error.Message, "the configuration could not be read")}
	}
	var entries []struct {
		Name  string `json:"Name"`
		Value string `json:"Value"`
	}
	if err := json.Unmarshal(config.Result, &entries); err != nil {
		return snapshot{}, providerSecrets{}, fmt.Errorf("%w: NZBGet returned an unexpected configuration payload", ErrInvalid)
	}
	values := make(map[string]string, len(entries))
	for _, entry := range entries {
		values[entry.Name] = entry.Value
	}
	// NZBGet level 0 servers are main servers; higher levels only fill articles the lower levels lack.
	var servers []newsServer
	masked := false
	for n := 1; values[fmt.Sprintf("Server%d.Host", n)] != "" || values[fmt.Sprintf("Server%d.Active", n)] != ""; n++ {
		value := func(field string) string { return strings.TrimSpace(values[fmt.Sprintf("Server%d.%s", n, field)]) }
		port, portErr := strconv.Atoi(value("Port"))
		connections, _ := strconv.Atoi(value("Connections"))
		level, _ := strconv.Atoi(value("Level"))
		if !strings.EqualFold(value("Active"), "yes") || value("Host") == "" || portErr != nil || port < 1 || port > 65535 {
			continue
		}
		username := value("Username")
		usernameMasked := isMaskedSecret(username)
		if usernameMasked {
			username = ""
			masked = true
		}
		password := values[fmt.Sprintf("Server%d.Password", n)]
		passwordMasked := isMaskedSecret(password)
		if passwordMasked {
			password = ""
			masked = true
		}
		var notes []string
		if usernameMasked || passwordMasked {
			notes = []string{"credentials hidden by NZBGet; enter them in Mappings or add disabled"}
		}
		servers = append(servers, newsServer{
			key: fmt.Sprintf("%s:%d", AppNZBGet, n), name: value("Name"), host: value("Host"), port: port, connections: connections,
			username: username, usernameMasked: usernameMasked, password: password, passwordMasked: passwordMasked,
			tls: strings.EqualFold(value("Encryption"), "yes"), rank: level, notes: notes,
		})
	}
	out, secrets, err := newsSnapshot(AppNZBGet, servers)
	if err == nil && masked {
		out.Warnings = append(out.Warnings, "NZBGet hid news server credentials (a restricted account cannot read them); use your ControlUsername and ControlPassword, or enter them in Mappings or Settings → Connections.")
	}
	return out, secrets, err
}

// refreshProviderSecrets re-reads provider credentials and keeps the plan usable after a restart.
func (s *Service) refreshProviderSecrets(ctx context.Context, plan *Plan, connections []Connection) *secretEntry {
	secrets, err := s.discoverProviderSecrets(ctx, connections)
	if err != nil || (len(secrets.indexers) == 0 && len(secrets.usenet) == 0 && secrets.subtitle == nil) {
		return nil
	}
	current := s.secrets.get(plan.ID, s.now())
	if current == nil {
		current = &secretEntry{expires: plan.ExpiresAt}
	}
	current.connections = connections
	current.providers = secrets
	current.expires = s.now().Add(s.ttl)
	s.secrets.put(plan.ID, *current)
	return current
}

// providerWorkPending reports whether the batch needs credentials the in-memory entry lost.
func providerWorkPending(plan *Plan, pending []PlanItem, entry *secretEntry) bool {
	for _, item := range pending {
		switch item.Kind {
		case itemIndexer:
			if len(entry.providers.indexers) == 0 {
				return true
			}
		case itemUsenet:
			if len(entry.providers.usenet) == 0 {
				return true
			}
		case itemSubtitleProvider:
			if entry.providers.subtitle == nil && plan != nil && plan.Subtitles != nil {
				for _, provider := range plan.Subtitles.ProviderPlans {
					if provider.UsernameSet || provider.PasswordSet {
						return true
					}
				}
			}
		case itemTorznab:
			if _, ok := connectionFor(entry.connections, AppProwlarr); !ok {
				return true
			}
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
