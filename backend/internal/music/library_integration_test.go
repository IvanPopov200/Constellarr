package music_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/music"
)

func TestMusicCoversAreCachedAndResized(t *testing.T) {
	env := newEnv(t, nil, "Muse", "Absolution")
	ctx := context.Background()
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 400, 400))); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if path.Base(path.Dir(r.URL.Path)) != "0b6b4ba0-d36f-47bd-b4ea-6a5b91842d29" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(cover.Bytes())
	}))
	t.Cleanup(provider.Close)
	cfg := env.libraryConfig(t)
	cfg.CoverArtURL, cfg.MusicBrainzRateMs = provider.URL+"/", 0
	if _, err := env.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Store.SaveArtistWithAlbums(ctx, music.Artist{ID: "artist-1", Name: "Muse"}, []music.Album{
		{ID: "with-art", Title: "Absolution", MusicBrainzID: "0b6b4ba0-d36f-47bd-b4ea-6a5b91842d29"},
		{ID: "without-art", Title: "Showbiz", MusicBrainzID: "1c6b4ba0-d36f-47bd-b4ea-6a5b91842d29"},
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	env.service.Register(mux)
	get := func(target string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		return recorder
	}

	for range 2 {
		if full := get("/api/v1/music/albums/with-art/cover"); full.Code != http.StatusOK || !bytes.Equal(full.Body.Bytes(), cover.Bytes()) {
			t.Fatalf("cover = %d, %d bytes; want the provider image", full.Code, full.Body.Len())
		}
		thumb := get("/api/v1/music/albums/with-art/cover?w=96")
		config, err := jpeg.DecodeConfig(thumb.Body)
		if thumb.Code != http.StatusOK || err != nil || config.Width != 96 {
			t.Fatalf("cover thumbnail = %d %+v %v; want a 96px JPEG", thumb.Code, config, err)
		}
		if missing := get("/api/v1/music/albums/without-art/cover"); missing.Code == http.StatusOK {
			t.Fatalf("an album without art served %d", missing.Code)
		}
	}
	// One fetch per album: the warm cache and the remembered miss never wait on the provider again.
	if requests.Load() != 2 {
		t.Fatalf("provider requests = %d, want 2", requests.Load())
	}
}

func TestMusicScanFlagsImportedFoldersAndKeepsNewRoots(t *testing.T) {
	env := newEnv(t, nil, "Muse", "Absolution")
	ctx := context.Background()
	cfg := env.libraryConfig(t)
	album := env.addAlbum(t, "Muse", "Absolution", true)
	source := filepath.Join(env.dir, "manual", "Muse - Absolution (2003)")
	writeTrackFile(t, filepath.Join(source, "01 - Intro.flac"), 1)
	imported, err := env.service.Import(ctx, music.ImportInput{AlbumID: album.ID, Path: source})
	if err != nil || len(imported.Files) != 1 {
		t.Fatalf("Import = %+v, %v", imported, err)
	}
	candidates, err := env.service.Scan(ctx, "music")
	if err != nil || !slices.ContainsFunc(candidates, func(candidate music.Candidate) bool {
		return candidate.Path == path.Dir(imported.Files[0].Path) && candidate.InLibrary && candidate.MatchedAlbumID == album.ID && candidate.Error == ""
	}) {
		t.Fatalf("scan = %+v, %v; want the imported folder flagged as in the library", candidates, err)
	}

	cfg.RootFolders = append(cfg.RootFolders, music.RootFolder{Path: t.TempDir()})
	saved, err := env.service.SetConfig(ctx, cfg)
	if err != nil || len(saved.RootFolders) != 2 || saved.RootFolders[1].ID == "" {
		t.Fatalf("a folder without an ID was not kept: %+v, %v", saved.RootFolders, err)
	}
	cfg.RootFolders[1].ID = "music"
	if _, err := env.service.SetConfig(ctx, cfg); !errors.Is(err, music.ErrInvalid) {
		t.Fatalf("duplicate root IDs = %v, want ErrInvalid", err)
	}
}
