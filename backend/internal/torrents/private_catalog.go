package torrents

import (
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
)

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

func (s *Service) handlePrivateCatalog(w http.ResponseWriter, r *http.Request) {
	defs, _, err := s.definitions.All(r.Context())
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	entries := make([]privateEntry, 0)
	for _, def := range defs {
		if !def.IsPrivate() {
			continue
		}
		entries = append(entries, privateEntry{
			ID:          def.ID,
			Name:        def.Name,
			Description: def.Description,
			Language:    def.Language,
			Privacy:     def.Type,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if a == b {
			return entries[i].ID < entries[j].ID
		}
		return a < b
	})
	respond(w, http.StatusOK, map[string]any{"entries": entries}, nil)
}

func (s *Service) handlePrivateSchema(w http.ResponseWriter, r *http.Request) {
	def, err := s.definitions.Get(r.Context(), r.PathValue("definition"))
	if errors.Is(err, os.ErrNotExist) || (err == nil && !def.IsPrivate()) {
		respond(w, 0, nil, ErrNotFound)
		return
	}
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	rawFields := def.LoginFields()
	fields := make([]loginField, 0, len(rawFields))
	for _, f := range rawFields {
		opts := make([]fieldOption, 0, len(f.Options))
		for _, o := range f.Options {
			opts = append(opts, fieldOption{Value: o.Value, Name: o.Name})
		}
		fields = append(fields, loginField{
			Name: f.Name, Label: f.Label, Type: f.Type,
			HelpText: f.HelpText, Options: opts, Value: f.Value,
		})
	}
	respond(w, http.StatusOK, map[string]any{"fields": fields}, nil)
}

func (s *Service) handleConnectPrivate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Fields map[string]any `json:"fields"`
	}
	if !decodeBody(w, r, 64<<10, &body) {
		return
	}
	source, err := s.connectPrivate(r.Context(), r.PathValue("definition"), body.Fields)
	respond(w, http.StatusCreated, source, err)
}
