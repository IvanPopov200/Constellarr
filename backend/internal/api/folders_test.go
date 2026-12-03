package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFolderListing(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"TV", "Movies"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := listFolders(dir)
	if err != nil || result.Parent != filepath.Dir(dir) || result.Path != dir || !slices.Equal(result.Folders, []string{"Movies", "TV"}) {
		t.Fatalf("listing = %+v, error %v", result, err)
	}
	if _, err := listFolders(file); err == nil {
		t.Fatal("a file must not be opened as a directory")
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/storage/folders", nil)
	w := httptest.NewRecorder()
	folderBrowser(dir)(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unprivileged folder listing returned %d", w.Code)
	}
}
