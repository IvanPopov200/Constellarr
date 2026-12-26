package music_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/music"
)

const (
	groupID = "11111111-1111-4111-8111-111111111111"
	trackID = "22222222-2222-4222-8222-222222222222"
)

type jellyfinItem struct {
	ID                string `json:"Id"`
	Name, Type, Path  string
	Album             string            `json:",omitempty"`
	AlbumID           string            `json:"AlbumId,omitempty"`
	AlbumArtist       string            `json:",omitempty"`
	ParentIndexNumber int               `json:",omitempty"`
	IndexNumber       int               `json:",omitempty"`
	ProviderIds       map[string]string `json:",omitempty"`
}

// playbackEnv is a library with its files on disk, connected to a Jellyfin that answers like 10.11.
type playbackEnv struct {
	*env
	movies *movies.Service
	mux    *http.ServeMux
	roots  map[string]string
	items  []jellyfinItem
	// wholeLibrary answers an unknown album like Jellyfin before 10.11.
	wholeLibrary bool
	scans        atomic.Int32
	failScans    atomic.Bool
}

func newPlaybackEnv(t *testing.T, roots ...string) *playbackEnv {
	t.Helper()
	ctx := context.Background()
	e := &playbackEnv{env: newEnv(t, nil, "", ""), mux: http.NewServeMux(), roots: map[string]string{}}
	t.Cleanup(e.service.Close)
	t.Setenv("JELLYFIN_URL", "")
	t.Setenv("JELLYFIN_API_KEY", "")
	service, err := movies.New(ctx, e.pool, e.manager)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	e.movies, e.service.Shared = service, service.Store
	e.service.Register(e.mux)
	cfg, err := e.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RootFolders = nil
	for _, name := range roots {
		e.roots[name] = filepath.Join(t.TempDir(), name)
		cfg.RootFolders = append(cfg.RootFolders, music.RootFolder{ID: name, Path: e.roots[name]})
	}
	if _, err := e.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *playbackEnv) connect(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/Library/Refresh" && r.Header.Get("Authorization") == `MediaBrowser Token="synthetic-key"` {
			e.scans.Add(1)
			if e.failScans.Load() {
				w.WriteHeader(http.StatusInternalServerError)
			}
			return
		}
		query := r.URL.Query()
		found, parent := []jellyfinItem{}, query.Get("ParentId")
		switch {
		case r.URL.Path != "/Items" || r.Header.Get("Authorization") != `MediaBrowser Token="synthetic-key"` || query.Get("Fields") != "Path,ProviderIds":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case query.Get("IncludeItemTypes") == "Movie,Series,Episode,MusicAlbum" && parent == "":
			for _, item := range e.items {
				if item.Type == "MusicAlbum" {
					found = append(found, item)
				}
			}
		case query.Get("IncludeItemTypes") == "Audio" && parent != "":
			known := slices.ContainsFunc(e.items, func(item jellyfinItem) bool { return item.ID == parent && item.Type == "MusicAlbum" })
			if !known && !e.wholeLibrary {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			for _, item := range e.items {
				if item.Type == "Audio" && (!known || item.AlbumID == parent) {
					found = append(found, item)
				}
			}
		default:
			t.Errorf("unexpected Jellyfin query %s", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Items": found, "TotalRecordCount": len(found)})
	}))
	t.Cleanup(server.Close)
	ctx := context.Background()
	cfg, err := e.movies.Store.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.JellyfinURL, cfg.JellyfinAPIKey = server.URL, "synthetic-key"
	if _, err := e.movies.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
}

// album saves a library album; a file is "root:path" and lands on disk, unless it starts with "missing ".
func (e *playbackEnv) album(t *testing.T, album music.Album, files ...music.File) {
	t.Helper()
	ctx := context.Background()
	album.ArtistID = "by-" + strings.ReplaceAll(album.ArtistName, "ö", "o")
	if _, err := e.service.Store.SaveArtist(ctx, music.Artist{ID: album.ArtistID, Name: album.ArtistName}); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		rel, missing := strings.CutPrefix(file.Path, "missing ")
		file.RootID, file.Path, _ = strings.Cut(rel, ":")
		file.ImportedAt = time.Now()
		if target := filepath.Join(e.roots[file.RootID], file.Path); !missing {
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("audio"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		album.Files = append(album.Files, file)
	}
	if _, err := e.service.Store.SaveAlbum(ctx, album); err != nil {
		t.Fatal(err)
	}
}

// holds adds a Jellyfin album at a folder with its songs, given as "file name" or "file name|disc|number|title|album".
func (e *playbackEnv) holds(id, folder, artist, group string, songs ...string) {
	item := jellyfinItem{ID: id, Type: "MusicAlbum", Path: folder, AlbumArtist: artist}
	if group != "" {
		item.ProviderIds = map[string]string{"MusicBrainzReleaseGroup": group}
	}
	e.items = append(e.items, item)
	separator := "/"
	if strings.Contains(folder, `\`) {
		separator = `\`
	}
	for index, song := range songs {
		parts := append(strings.Split(song, "|"), "", "", "", "")
		entry := jellyfinItem{ID: fmt.Sprintf("%s-%d", id, index+1), Type: "Audio", AlbumID: id, Path: folder + separator + parts[0], Name: parts[3], Album: parts[4]}
		fmt.Sscan(parts[1], &entry.ParentIndexNumber)
		fmt.Sscan(parts[2], &entry.IndexNumber)
		e.items = append(e.items, entry)
	}
}

func (e *playbackEnv) get(t *testing.T, path string, status int) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	e.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/music"+path+"/playback", nil))
	if recorder.Code != status {
		t.Fatalf("GET %s/playback = %d %s, want %d", path, recorder.Code, recorder.Body, status)
	}
	return strings.TrimSpace(recorder.Body.String())
}

// songs lists an album's item and its tracks as "disc.number=item".
func (e *playbackEnv) songs(t *testing.T, id string) string {
	t.Helper()
	var album music.AlbumPlayback
	if err := json.Unmarshal([]byte(e.get(t, "/albums/"+id, http.StatusOK)), &album); err != nil {
		t.Fatal(err)
	}
	listed := []string{album.ItemID}
	for _, track := range album.Tracks {
		listed = append(listed, fmt.Sprintf("%d.%d=%s", track.Disc, track.Number, track.ItemID))
	}
	return strings.Join(listed, " ")
}

func song(path string, disc, number int, title string) music.File {
	return music.File{Path: path, Disc: disc, Number: number, TrackTitle: title}
}

func TestPlaybackNamesTheJellyfinItemOfEachTrack(t *testing.T) {
	e := newPlaybackEnv(t, "music")
	// Two discs, listed out of order, with a tracklist; one track is not in Jellyfin yet and one file has gone.
	e.album(t, music.Album{ID: "absolution", ArtistName: "Muse", Title: "Absolution", Tracks: []music.Track{
		{ID: "t-intro", Disc: 1, Number: 1, Title: "Intro"}, {ID: "t-time", Disc: 1, Number: 2, Title: "Time"}, {ID: "t-late", Disc: 2, Number: 1, Title: "Late"},
	}},
		song("music:Muse/Absolution (2003)/2-01 Late.flac", 2, 1, "Late"),
		song("music:Muse/Absolution (2003)/1-02 Time.flac", 1, 2, "Time"),
		song("music:Muse/Absolution (2003)/1-01 Intro.flac", 1, 1, "Intro"),
		song("music:Muse/Absolution (2003)/2-02 New.flac", 2, 2, "New"),
		song("missing music:Muse/Absolution (2003)/2-03 Gone.flac", 2, 3, "Gone"))
	// Untagged files, adopted in disc folders and without a tracklist.
	e.album(t, music.Album{ID: "bare", ArtistName: "Muse", Title: "Bare"},
		song("music:Muse/Bare (2001)/CD 2/01 Second.flac", 2, 1, ""), song("music:Muse/Bare (2001)/CD 1/01 First.flac", 1, 1, ""))
	e.album(t, music.Album{ID: "empty", ArtistName: "Nobody", Title: "Nothing"})

	for _, path := range []string{"/albums/absolution", "/artists/by-Muse", ""} {
		if body := e.get(t, path, http.StatusConflict); !strings.Contains(body, "Connect Jellyfin in Settings") {
			t.Fatalf("GET %s/playback without Jellyfin = %s", path, body)
		}
	}
	e.connect(t)
	if body := e.get(t, "", http.StatusOK); body != `{"albums":[]}` {
		t.Fatalf("an empty Jellyfin must give an empty list, got %s", body)
	}
	if body := e.get(t, "/albums/absolution", http.StatusNotFound); !strings.Contains(body, "Jellyfin does not have this album yet") {
		t.Fatalf("an album Jellyfin lacks = %s", body)
	}

	// Jellyfin mounts the library elsewhere, and also holds a similar folder that the library does not know.
	e.holds("jf-decoy", "/media/tunes/Muse/Absolution (2003) Bonus", "Muse", "", "9-09 Other.flac|9|9|Other|Absolution")
	e.holds("jf-absolution", "/media/tunes/Muse/Absolution (2003)", "Muse", "",
		"2-01 Late.flac|2|1|Late|Absolution", "1-01 Intro.flac|1|1|Intro|Absolution", "1-02 Time.flac|1|2|Time|Absolution",
		"2-03 Gone.flac|2|3|Gone|Absolution")
	e.holds("jf-bare", "/media/tunes/Muse/Bare (2001)", "", "", "CD 1/01 First.flac", "CD 2/01 Second.flac")
	if err := e.movies.Store.RefreshJellyfinIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	absolution := `{"albumId":"absolution","itemId":"jf-absolution","tracks":[` +
		`{"trackId":"t-intro","path":"Muse/Absolution (2003)/1-01 Intro.flac","disc":1,"number":1,"itemId":"jf-absolution-2"},` +
		`{"trackId":"t-time","path":"Muse/Absolution (2003)/1-02 Time.flac","disc":1,"number":2,"itemId":"jf-absolution-3"},` +
		`{"trackId":"t-late","path":"Muse/Absolution (2003)/2-01 Late.flac","disc":2,"number":1,"itemId":"jf-absolution-1"}]}`
	bare := `{"albumId":"bare","itemId":"jf-bare","tracks":[` +
		`{"path":"Muse/Bare (2001)/CD 1/01 First.flac","disc":1,"number":1,"itemId":"jf-bare-1"},` +
		`{"path":"Muse/Bare (2001)/CD 2/01 Second.flac","disc":2,"number":1,"itemId":"jf-bare-2"}]}`
	if got := e.get(t, "/albums/absolution", http.StatusOK); got != absolution {
		t.Fatalf("album playback = %s\nwant %s", got, absolution)
	}
	if got, want := e.get(t, "/artists/by-Muse", http.StatusOK), `{"albums":[`+absolution+`,`+bare+`]}`; got != want {
		t.Fatalf("artist playback = %s\nwant %s", got, want)
	}
	if got, want := e.get(t, "", http.StatusOK), `{"albums":[{"albumId":"absolution","artistId":"by-Muse","itemId":"jf-absolution"},{"albumId":"bare","artistId":"by-Muse","itemId":"jf-bare"}]}`; got != want {
		t.Fatalf("library playback = %s\nwant %s", got, want)
	}
	for _, path := range []string{"/albums/unknown", "/artists/unknown", "/artists/by-Nobody", "/albums/empty"} {
		e.get(t, path, http.StatusNotFound)
	}

	// The index still lists an album that Jellyfin has replaced since, so its old item must not be named.
	e.items = []jellyfinItem{{ID: "moved", Type: "Audio", AlbumID: "jf-new", Path: "/media/tunes/Muse/Absolution (2003)/1-01 Intro.flac"}}
	e.get(t, "/albums/absolution", http.StatusNotFound)
	e.wholeLibrary = true
	e.get(t, "/albums/absolution", http.StatusNotFound)
}

func TestPlaybackMatchesAwkwardLibraries(t *testing.T) {
	e := newPlaybackEnv(t, "music", "second")
	// Jellyfin splits an album whose files sit in two folders; the item with the most tracks leads.
	e.album(t, music.Album{ID: "split", ArtistName: "Muse", Title: "Split"},
		song("music:Muse/Split Bonus (2010)/01 One.flac", 1, 1, "One"), song("music:Muse/Split (2010)/02 Two.flac", 1, 2, "Two"), song("music:Muse/Split (2010)/03 Three.flac", 1, 3, "Three"))
	e.holds("jf-bonus", "/media/music/Muse/Split Bonus (2010)", "Muse", "", "01 One.flac|1|1|One|Split")
	e.holds("jf-split", "/media/music/Muse/Split (2010)", "Muse", "", "02 Two.flac|1|2|Two|Split", "03 Three.flac|1|3|Three|Split")
	// Windows separators, another letter case, and decomposed accents.
	e.album(t, music.Album{ID: "debut", ArtistName: "Björk", Title: "Début"}, song("music:Björk/Début (1993)/01 Crying.flac", 1, 1, "Crying"))
	e.holds("jf-debut", `D:\Music\bjo`+"\u0308"+`rk\De`+"\u0301"+`but (1993)`, "Björk", "", "01 crying.FLAC|1|1|Crying|Début")
	// Both roots hold the same relative path; the mount that resembles the root tells them apart.
	for _, root := range []string{"music", "second"} {
		e.album(t, music.Album{ID: "same-" + root, ArtistName: "Twin", Title: "Same"}, song(root+":Twin/Same (2001)/01 One.flac", 1, 1, "One"))
		e.album(t, music.Album{ID: "half-" + root, ArtistName: "Twin", Title: "Half"}, song(root+":Twin/Half (2002)/01 One.flac", 1, 1, "One"))
		e.album(t, music.Album{ID: "blur-" + root, ArtistName: "Twin", Title: "Blur"}, song(root+":Twin/Blur (2003)/01 One.flac", 1, 1, "One"))
		e.holds("jf-same-"+root, "/media/"+root+"/Twin/Same (2001)", "Twin", "", "01 One.flac|1|1|One|Same")
		e.holds("jf-blur-"+root, "/mnt/disk-"+root+"/Twin/Blur (2003)", "Twin", "", "01 One.flac|1|1|One|Blur")
	}
	e.holds("jf-half", "/media/music/Twin/Half (2002)", "Twin", "", "01 One.flac|1|1|One|Half")
	// Folders without the artist's name: tags decide, and an untagged stranger does not count.
	e.album(t, music.Album{ID: "hits-queen", ArtistName: "Queen", Title: "Greatest Hits"}, song("music:Greatest Hits/01 Intro.flac", 1, 1, "Intro"))
	e.album(t, music.Album{ID: "hits-abba", ArtistName: "ABBA", Title: "Greatest Hits"}, song("second:Greatest Hits/01 Intro.flac", 1, 1, "Intro"))
	e.holds("jf-abba", "/mnt/a/Greatest Hits", "ABBA", "", "01 Intro.flac|1|1|Intro|Greatest Hits")
	e.holds("jf-queen", "/mnt/b/Greatest Hits", "Queen", "", "01 Intro.flac|1|1|Intro|Greatest Hits")
	e.album(t, music.Album{ID: "live", ArtistName: "Queen", Title: "Live"}, song("music:Live/01 Intro.flac", 1, 1, "Intro"))
	e.holds("jf-live", "/mnt/c/Live", "", "", "01 Intro.flac")
	e.holds("jf-live-abba", "/media/music/Live", "ABBA", "", "01 Intro.flac|1|1|Intro|Live")
	// Unrelated paths: MusicBrainz finds the album and one track, position and title another; a different title does not count.
	e.album(t, music.Album{ID: "tagged", ArtistName: "Queen", Title: "Tagged", MusicBrainzID: groupID, Tracks: []music.Track{
		{ID: "t-1", Disc: 1, Number: 1, Title: "Eins", MusicBrainzID: trackID}, {ID: "t-2", Disc: 1, Number: 2, Title: "Zwei"}, {ID: "t-3", Disc: 1, Number: 3, Title: "Drei"},
	}}, song("music:Queen/Tagged (1980)/01 Eins.flac", 1, 1, ""), song("music:Queen/Tagged (1980)/02 Zwei.flac", 1, 2, ""), song("music:Queen/Tagged (1980)/03 Drei.flac", 1, 3, ""))
	e.holds("jf-tagged", "/old/q/tagged", "Queen", strings.ToUpper(groupID), "a.flac|1|3|Other Song|Tagged", "b.flac|1|2|Zwei|Tagged", "c.flac|1|9|One|Tagged")
	e.items[len(e.items)-1].ProviderIds = map[string]string{"MusicBrainzTrack": strings.ToUpper(trackID)}
	// One folder for two albums: a missing song must not become its namesake from the other album.
	e.album(t, music.Album{ID: "loose-one", ArtistName: "Loose", Title: "One"}, song("music:Loose/One - 01 Intro.flac", 1, 1, "Intro"), song("music:Loose/One - 02 End.flac", 1, 2, "End"))
	e.album(t, music.Album{ID: "loose-two", ArtistName: "Loose", Title: "Two"}, song("music:Loose/Two - 01 Intro.flac", 1, 1, "Intro"))
	e.holds("jf-loose", "/media/music/Loose", "Loose", "", "Two - 01 Intro.flac|1|1|Intro|Two", "One - 02 End.flac|1|2|End|One")
	e.connect(t)

	for id, want := range map[string]string{
		"split":       "jf-split 1.1=jf-bonus-1 1.2=jf-split-1 1.3=jf-split-2",
		"debut":       "jf-debut 1.1=jf-debut-1",
		"same-music":  "jf-same-music 1.1=jf-same-music-1",
		"same-second": "jf-same-second 1.1=jf-same-second-1",
		"half-music":  "jf-half 1.1=jf-half-1",
		"hits-queen":  "jf-queen 1.1=jf-queen-1",
		"hits-abba":   "jf-abba 1.1=jf-abba-1",
		"tagged":      "jf-tagged 1.1=jf-tagged-3 1.2=jf-tagged-2",
		"loose-one":   "jf-loose 1.2=jf-loose-2",
		"loose-two":   "jf-loose 1.1=jf-loose-1",
	} {
		if got := e.songs(t, id); got != want {
			t.Errorf("%s = %s, want %s", id, got, want)
		}
	}
	// Jellyfin holds only the other root's copy, copies it cannot tell apart, or another artist's album.
	for _, id := range []string{"half-second", "blur-music", "blur-second", "live"} {
		e.get(t, "/albums/"+id, http.StatusNotFound)
	}
	var library music.LibraryPlayback
	if err := json.Unmarshal([]byte(e.get(t, "", http.StatusOK)), &library); err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, held := range library.Albums {
		if listed[held.ItemID] != "" {
			t.Errorf("%s is listed twice", held.ItemID)
		}
		listed[held.ItemID] = held.AlbumID
	}
	for item, album := range map[string]string{"jf-bonus": "split", "jf-split": "split", "jf-same-second": "same-second", "jf-tagged": "tagged", "jf-queen": "hits-queen", "jf-live": "", "jf-live-abba": "", "jf-blur-music": ""} {
		if listed[item] != album {
			t.Errorf("Jellyfin album %s leads to %q, want %q", item, listed[item], album)
		}
	}
}

func TestMusicFileChangesAskJellyfinForOneScan(t *testing.T) {
	ctx := context.Background()
	e := newPlaybackEnv(t, "music")
	for _, title := range []string{"One", "Two", "Three"} {
		e.album(t, music.Album{ID: strings.ToLower(title), ArtistName: "Muse", Title: title, Year: 2003})
	}
	source := func(folder, title string, seed int) string {
		dir := filepath.Join(e.dir, folder)
		writeTrackFile(t, filepath.Join(dir, "01 - "+title+".wav"), seed)
		writeTrackFile(t, filepath.Join(dir, "02 - "+title+" Again.wav"), seed+1)
		return dir
	}
	importFolder := func(album, folder string, seed int) {
		t.Helper()
		if _, err := e.service.Import(ctx, music.ImportInput{AlbumID: album, Path: source(folder, "Song", seed)}); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(job, album string, seed int) {
		t.Helper()
		source(filepath.Join("downloads", job, "output"), "Song", seed)
		if _, err := e.pool.Exec(ctx, `INSERT INTO downloads (id, release_id, title, nzb, status, files) VALUES (?1, ?1, ?1, X'00', 'completed', '[]')`, job); err != nil {
			t.Fatal(err)
		}
		if err := e.service.Store.SaveAcquisition(ctx, music.Acquisition{AlbumID: album, JobID: job, ReleaseID: job, Status: "queued"}); err != nil {
			t.Fatal(err)
		}
	}
	pass := func(want int) {
		t.Helper()
		if imported, err := e.service.SyncDownloads(ctx); err != nil || imported != want {
			t.Fatalf("SyncDownloads = %d, %v, want %d", imported, err, want)
		}
	}
	rename := func(preview bool, want int) {
		t.Helper()
		if result, err := e.service.Rename(ctx, "one", preview); err != nil || len(result.Files) != want {
			t.Fatalf("Rename = %+v, %v, want %d files", result, err, want)
		}
	}
	scanned := func(want int32, after string) {
		t.Helper()
		if got := e.scans.Swap(0); got != want {
			t.Fatalf("%s asked Jellyfin for %d scans, want %d", after, got, want)
		}
	}
	failures := func(album string) (messages []string) {
		t.Helper()
		history, err := e.service.History(ctx, album)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range history {
			if event.Type == "integration-failed" && (album != "" || event.AlbumID == "one") {
				messages = append(messages, event.ArtistName+": "+event.Message)
			}
		}
		return messages
	}

	importFolder("one", "before", 1)
	if noted := failures("one"); len(noted) != 0 {
		t.Fatalf("an import without Jellyfin noted %q", noted)
	}
	e.connect(t)
	finish("job-two", "two", 10)
	finish("job-three", "three", 20)
	pass(2)
	scanned(1, "a pass that imported two albums")
	pass(0)
	scanned(0, "a pass that imported nothing")
	importFolder("one", "better", 30)
	scanned(1, "an upgrade of two files")
	rename(false, 0)
	if _, err := e.service.UpdateAlbum(ctx, "one", music.Album{Title: "One More"}); err != nil {
		t.Fatal(err)
	}
	rename(true, 2)
	scanned(0, "a rename that moved nothing and a preview")
	rename(false, 2)
	scanned(1, "a rename of two files")

	e.failScans.Store(true)
	finish("job-two-better", "two", 40)
	finish("job-three-better", "three", 50)
	pass(2)
	scanned(1, "a pass while Jellyfin fails")
	for _, album := range []string{"two", "three"} {
		if noted := failures(album); len(noted) != 1 || noted[0] != "Muse: Jellyfin refresh failed: Jellyfin returned HTTP status 500" {
			t.Fatalf("%s history notes %q", album, noted)
		}
	}
	if err := e.service.RemoveAlbum(ctx, "two", false); err != nil {
		t.Fatal(err)
	}
	scanned(0, "a removal that keeps the files")
	if err := e.service.RemoveAlbum(ctx, "one", true); err != nil {
		t.Fatal(err)
	}
	scanned(1, "a removal of two files")
	if noted := failures(""); len(noted) != 1 || !strings.HasPrefix(noted[0], "Muse: Jellyfin refresh failed") {
		t.Fatalf("the library history notes %q for the removed album", noted)
	}
	if err := e.service.RemoveArtist(ctx, "by-Muse", true); err != nil {
		t.Fatal(err)
	}
	scanned(1, "a removal of an artist's files")
}
