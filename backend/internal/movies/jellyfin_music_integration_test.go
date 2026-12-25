package movies_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
)

func TestImportedAlbumPlaysBeforeTheJellyfinIndexIsDue(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, "")
	var scanned atomic.Bool
	var listings atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"Items":[]}`
		switch query := r.URL.Query(); {
		case r.URL.Path == "/Library/Refresh":
			// Jellyfin finds the new files only because it was asked to scan.
			scanned.Store(true)
		case query.Get("ParentId") == "jf-album":
			body = `{"Items":[{"Id":"jf-song","Type":"Audio","AlbumId":"jf-album","Path":"/media/music/Muse/Absolution (2003)/01 Intro.flac"}]}`
		case strings.Contains(query.Get("IncludeItemTypes"), "MusicAlbum"):
			listings.Add(1)
			if scanned.Load() {
				body = `{"Items":[{"Id":"jf-album","Type":"MusicAlbum","Path":"/media/music/Muse/Absolution (2003)"}]}`
			}
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	cfg := env.config(t)
	cfg.JellyfinURL, cfg.JellyfinAPIKey = server.URL, "synthetic-key"
	env.saveConfig(t, cfg)

	library, err := music.New(ctx, env.pool, env.manager)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(library.Close)
	library.Shared = env.service.Store
	settings, err := library.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.FFprobePath = filepath.Join(t.TempDir(), "absent")
	if _, err := library.SetConfig(ctx, settings); err != nil {
		t.Fatal(err)
	}
	artist, err := library.AddArtist(ctx, music.AddArtistInput{Name: "Muse"})
	if err != nil {
		t.Fatal(err)
	}
	album, err := library.AddAlbum(ctx, music.AddAlbumInput{ArtistID: artist.ID, Title: "Absolution", Year: 2003})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	library.Register(mux)
	// Each lookup settles, so any index refresh it started is done before the next one.
	play := func(status int, listed int32) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/music/albums/"+album.ID+"/playback", nil))
		env.service.Store.SettleJellyfinIndex()
		if recorder.Code != status || listings.Load() != listed {
			t.Fatalf("playback = %d %s after %d index listings, want %d after %d", recorder.Code, recorder.Body, listings.Load(), status, listed)
		}
		return recorder.Body.String()
	}

	play(http.StatusNotFound, 1)
	const age = 2 * time.Minute
	if age >= movies.JellyfinIndexInterval {
		t.Fatal("the index must be younger than its normal age")
	}
	env.service.Store.AgeJellyfinIndex(age)
	play(http.StatusNotFound, 1)

	source := filepath.Join(env.directory, "manual", "01 - Intro.flac")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Import(ctx, music.ImportInput{AlbumID: album.ID, Path: filepath.Dir(source)}); err != nil {
		t.Fatal(err)
	}
	// The first lookup still answers from the old index and refreshes it in the background.
	play(http.StatusNotFound, 2)
	if body := play(http.StatusOK, 2); !strings.Contains(body, `"itemId":"jf-song"`) {
		t.Fatalf("playback after the import = %s", body)
	}
}
