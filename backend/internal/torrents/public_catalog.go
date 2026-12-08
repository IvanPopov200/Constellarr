package torrents

import (
	"net/http"
	"sort"
	"strings"
)

type publicCatalogEntry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Language    string   `json:"language"`
	Website     string   `json:"website"`
	Categories  []string `json:"categories"`
	Direct      bool     `json:"direct"`
}

type publicCatalog struct {
	Entries []publicCatalogEntry `json:"entries"`
	Stale   bool                 `json:"stale"`
}

func (s *Service) handlePublicCatalog(w http.ResponseWriter, r *http.Request) {
	defs, stale, err := s.definitions.All(r.Context())
	if err != nil {
		respond(w, http.StatusOK, publicCatalog{}, err)
		return
	}
	entries := make([]publicCatalogEntry, 0)
	for _, def := range defs {
		if def.IsPrivate() {
			continue
		}
		cats := def.CategoryGroups()
		if cats == nil {
			cats = []string{}
		}
		entries = append(entries, publicCatalogEntry{
			ID:          def.ID,
			Name:        def.Name,
			Description: def.Description,
			Language:    def.Language,
			Website:     def.PrimaryLink(),
			Categories:  cats,
			Direct:      true,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if a == b {
			return entries[i].ID < entries[j].ID
		}
		return a < b
	})
	respond(w, http.StatusOK, publicCatalog{Entries: entries, Stale: stale}, nil)
}
