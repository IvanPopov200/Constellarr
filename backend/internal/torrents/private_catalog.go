package torrents

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/trackerworker"
)

type privateTrackerAPI interface {
	Do(context.Context, string, string, any, any) error
	Torznab(int) (string, string)
	HTTPClient() *http.Client
}

type trackerTemplate struct {
	Name               string          `json:"name"`
	Definition         string          `json:"definitionName"`
	Description        string          `json:"description"`
	Language           string          `json:"language"`
	Privacy            string          `json:"privacy"`
	Protocol           string          `json:"protocol"`
	SupportsSearch     bool            `json:"supportsSearch"`
	Implementation     string          `json:"implementation"`
	ConfigContract     string          `json:"configContract"`
	ImplementationName string          `json:"implementationName"`
	URLs               []string        `json:"indexerUrls"`
	Fields             []templateField `json:"fields"`
}

type templateField struct {
	Name     string        `json:"name"`
	Label    string        `json:"label"`
	HelpText string        `json:"helpText,omitempty"`
	Type     string        `json:"type"`
	Hidden   string        `json:"hidden,omitempty"`
	Privacy  string        `json:"privacy,omitempty"`
	Value    any           `json:"value,omitempty"`
	Options  []fieldOption `json:"selectOptions,omitempty"`
}

type fieldOption struct {
	Value any    `json:"value"`
	Name  string `json:"name"`
}

type loginField struct {
	Name     string        `json:"name"`
	Label    string        `json:"label"`
	Type     string        `json:"type"`
	HelpText string        `json:"helpText,omitempty"`
	Options  []fieldOption `json:"options,omitempty"`
	Value    any           `json:"value,omitempty"`
}

type privateEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Language    string `json:"language"`
	Privacy     string `json:"privacy"`
}

var trackerIDSeparators = regexp.MustCompile(`[^a-z0-9._-]+`)
var secretField = regexp.MustCompile(`(?i)(pass|key|cookie|token|csrf|^pid$|^pin$|mamId|2fa|factorAuth)`)

func (t trackerTemplate) id() string {
	return strings.Trim(trackerIDSeparators.ReplaceAllString(strings.ToLower(t.Definition), "-"), "-")
}

func (t trackerTemplate) mirrors() []fieldOption {
	var urls []fieldOption
	for _, raw := range t.URLs {
		u, err := url.Parse(raw)
		if err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" {
			urls = append(urls, fieldOption{Value: raw, Name: raw})
		}
	}
	return urls
}

func (t trackerTemplate) supported() bool {
	if t.Protocol != "torrent" || (t.Privacy != "private" && t.Privacy != "semiPrivate") || !t.SupportsSearch || t.Implementation == "Torznab" || t.id() == "" || len(t.mirrors()) == 0 {
		return false
	}
	for _, f := range t.Fields {
		if f.Hidden == "hidden" {
			continue
		}
		switch f.Type {
		case "select":
			if f.Name != "baseUrl" && len(f.Options) == 0 {
				return false
			}
		case "textbox", "password", "number", "checkbox", "info":
		default:
			return false
		}
	}
	return true
}

func (t trackerTemplate) loginFields() []loginField {
	fields := []loginField{}
	for _, raw := range t.Fields {
		if raw.Hidden == "hidden" || raw.Name == "definitionFile" || strings.Contains(raw.Name, ".") || raw.Type == "info" || raw.Name == "apiurl" {
			continue
		}
		f := loginField{Name: raw.Name, Label: raw.Label, Type: raw.Type, Value: raw.Value, Options: raw.Options, HelpText: raw.HelpText}
		if raw.Name == "baseUrl" {
			f.Label, f.Type, f.Options = "Tracker address", "select", t.mirrors()
			f.Value = f.Options[0].Value
		} else if raw.Type == "password" || raw.Type == "textbox" && (secretField.MatchString(raw.Name) || raw.Privacy == "apiKey" || raw.Privacy == "password") {
			f.Type, f.Value = "password", nil
		}
		fields = append(fields, f)
	}
	return fields
}

func (f loginField) accepts(value any) bool {
	switch f.Type {
	case "select":
		return slices.ContainsFunc(f.Options, func(o fieldOption) bool { return o.Value == value })
	case "textbox", "password":
		v, ok := value.(string)
		return ok && len(v) <= 16384
	case "checkbox":
		_, ok := value.(bool)
		return ok
	case "number":
		_, ok := value.(float64)
		return ok
	}
	return false
}

func (t trackerTemplate) configure(values map[string]any) (trackerTemplate, error) {
	allowed := map[string]loginField{}
	for _, f := range t.loginFields() {
		allowed[f.Name] = f
	}
	for name, value := range values {
		f, ok := allowed[name]
		switch value.(type) {
		case string, float64, bool:
		default:
			return t, invalid("invalid tracker setting")
		}
		if !ok || !f.accepts(value) {
			return t, invalid("invalid tracker setting")
		}
	}
	t.Fields = slices.Clone(t.Fields)
	for i := range t.Fields {
		f := &t.Fields[i]
		if val, ok := values[f.Name]; ok {
			f.Value = val
		} else if f.Name == "baseUrl" {
			f.Value = allowed[f.Name].Value
		}
	}
	return t, nil
}

type privateCatalogCache struct {
	mu      sync.Mutex
	expires time.Time
	index   map[string]trackerTemplate
}

var errWorkerUnavailable = errors.New("private tracker worker is unavailable. Check that the bundled worker is installed and running")

func (s *Service) privateTemplates(ctx context.Context) (map[string]trackerTemplate, error) {
	if s.privateTrackers == nil {
		return nil, errWorkerUnavailable
	}
	c := &s.privateCatalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.index, nil
	}
	var templates []trackerTemplate
	if err := s.privateTrackers.Do(ctx, "GET", "/api/v1/indexer/schema", nil, &templates); err != nil {
		return nil, err
	}
	index := make(map[string]trackerTemplate)
	for _, t := range templates {
		if t.supported() {
			index[t.id()] = t
		}
	}
	if len(index) == 0 {
		return nil, errors.New("the private tracker catalog is not ready. Try again shortly")
	}
	c.index, c.expires = index, time.Now().Add(5*time.Minute)
	return index, nil
}

func (s *Service) privateTemplate(ctx context.Context, id string) (trackerTemplate, error) {
	catalog, err := s.privateTemplates(ctx)
	if err != nil {
		return trackerTemplate{}, err
	}
	t, ok := catalog[id]
	if !ok {
		return t, ErrNotFound
	}
	return t, nil
}

func (s *Service) handlePrivateCatalog(w http.ResponseWriter, r *http.Request) {
	templates, err := s.privateTemplates(r.Context())
	entries := make([]privateEntry, 0, len(templates))
	for id, t := range templates {
		privacy := t.Privacy
		if privacy == "semiPrivate" {
			privacy = "semi-private"
		}
		entries = append(entries, privateEntry{id, t.Name, t.Description, t.Language, privacy})
	}
	sort.Slice(entries, func(i, j int) bool { return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name) })
	respond(w, http.StatusOK, map[string]any{"entries": entries}, err)
}

func (s *Service) handlePrivateSchema(w http.ResponseWriter, r *http.Request) {
	t, err := s.privateTemplate(r.Context(), r.PathValue("definition"))
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"fields": t.loginFields()}, nil)
}

func (s *Service) handleConnectPrivate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Fields map[string]any `json:"fields"`
	}
	if !decodeBody(w, r, 64<<10, &body) {
		return
	}
	source, err := s.connectPrivate(r.Context(), r.PathValue("definition"), body.Fields)
	if errors.Is(err, trackerworker.ErrSettingsRejected) {
		err = invalid(err.Error())
	}
	respond(w, http.StatusCreated, source, err)
}
