package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/IvanPopov200/Constellarr/backend/internal/auth"
)

type folderListing struct {
	Path      string   `json:"path"`
	Parent    string   `json:"parent"`
	Folders   []string `json:"folders"`
	Truncated bool     `json:"truncated"`
}

func folderBrowser(start string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := auth.FromContext(r.Context())
		if !ok || !user.IsAdmin() {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only administrators can browse server folders", "code": "admin_required"})
			return
		}
		path := r.URL.Query().Get("path")
		if path == "" {
			path = start
		}
		if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter an absolute folder path"})
			return
		}
		list, err := listFolders(filepath.Clean(path))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Constellarr cannot open this folder. Check the path, volume mounts, and permissions."})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, list)
	}
}

func listFolders(path string) (folderListing, error) {
	list := folderListing{Path: path, Folders: []string{}}
	if parent := filepath.Dir(path); parent != path {
		list.Parent = parent
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return list, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return list, err
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(256)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			if len(list.Folders) == 1000 {
				list.Truncated = true
				break
			}
			list.Folders = append(list.Folders, entry.Name())
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return list, err
		}
		if list.Truncated || errors.Is(err, io.EOF) {
			break
		}
	}
	slices.Sort(list.Folders)
	return list, nil
}
