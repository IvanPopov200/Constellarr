package music

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/text/unicode/norm"

	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

const jellyfinReads = 6

// AlbumPlayback names the Jellyfin items that play an album and its tracks.
type AlbumPlayback struct {
	AlbumID string          `json:"albumId"`
	ItemID  string          `json:"itemId"`
	Tracks  []TrackPlayback `json:"tracks"`
}

type TrackPlayback struct {
	// TrackID is absent when the file belongs to no tracklist entry.
	TrackID string `json:"trackId,omitempty"`
	Path    string `json:"path"`
	Disc    int    `json:"disc"`
	Number  int    `json:"number"`
	ItemID  string `json:"itemId"`
}

type ArtistPlayback struct {
	Albums []AlbumPlayback `json:"albums"`
}

type LibraryPlayback struct {
	Albums []HeldAlbum `json:"albums"`
}

// HeldAlbum pairs a library album with one Jellyfin album item that holds its files.
type HeldAlbum struct {
	AlbumID  string `json:"albumId"`
	ArtistID string `json:"artistId"`
	ItemID   string `json:"itemId"`
}

// PlaybackAlbum returns the Jellyfin items that play one album.
func (s *Service) PlaybackAlbum(ctx context.Context, id string) (AlbumPlayback, error) {
	album, err := s.Store.Album(ctx, id)
	if err != nil {
		return AlbumPlayback{}, err
	}
	played, err := s.playback(ctx, []Album{album})
	if err != nil {
		return AlbumPlayback{}, err
	}
	if len(played) == 0 {
		return AlbumPlayback{}, fmt.Errorf("%w: Jellyfin does not have this album yet", ErrNotFound)
	}
	return played[0], nil
}

// PlaybackArtist returns the Jellyfin items that play every album of an artist.
func (s *Service) PlaybackArtist(ctx context.Context, id string) (ArtistPlayback, error) {
	artist, err := s.Store.Artist(ctx, id)
	if err != nil {
		return ArtistPlayback{}, err
	}
	for index := range artist.Albums {
		if artist.Albums[index].Tracks, err = s.Store.Tracks(ctx, artist.Albums[index].ID); err != nil {
			return ArtistPlayback{}, err
		}
	}
	played, err := s.playback(ctx, artist.Albums)
	if err != nil {
		return ArtistPlayback{}, err
	}
	if len(played) == 0 {
		return ArtistPlayback{}, fmt.Errorf("%w: Jellyfin does not have this artist's music yet", ErrNotFound)
	}
	return ArtistPlayback{Albums: played}, nil
}

// PlaybackLibrary returns every library album that Jellyfin holds, once per Jellyfin album item.
func (s *Service) PlaybackLibrary(ctx context.Context) (LibraryPlayback, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return LibraryPlayback{}, err
	}
	albums, err := s.Store.Albums(ctx)
	if err != nil {
		return LibraryPlayback{}, err
	}
	items, err := s.Shared.JellyfinAlbums(ctx, lastImport(albums))
	if err != nil {
		return LibraryPlayback{}, err
	}
	library := LibraryPlayback{Albums: []HeldAlbum{}}
	holders := matchFolders(cfg, albums)
	for _, item := range items {
		if held := holders.albumsIn(item); len(held) > 0 {
			library.Albums = append(library.Albums, HeldAlbum{AlbumID: held[0].ID, ArtistID: held[0].ArtistID, ItemID: item.ID})
		}
	}
	return library, nil
}

// playback matches the present files of the given albums to Jellyfin songs, leaving out albums with none.
func (s *Service) playback(ctx context.Context, albums []Album) ([]AlbumPlayback, error) {
	cfg, err := s.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.Shared.JellyfinAlbums(ctx, lastImport(albums))
	if err != nil {
		return nil, err
	}
	rivals := albums
	if len(cfg.RootFolders) > 1 {
		// Another root may hold a folder with the same relative path, so its albums compete for the Jellyfin item.
		if rivals, err = s.Store.Albums(ctx); err != nil {
			return nil, err
		}
	}
	wanted := map[string]bool{}
	for index := range albums {
		albums[index].Files = slices.DeleteFunc(albums[index].Files, func(file File) bool { return !filePresent(cfg, file) })
		wanted[albums[index].ID] = len(albums[index].Files) > 0
	}
	holders := matchFolders(cfg, rivals)
	songs := make([][]jellyfinSong, len(items))
	itemsOf := map[string][]int{}
	reads, readCtx := errgroup.WithContext(ctx)
	reads.SetLimit(jellyfinReads)
	for index, item := range items {
		held := slices.DeleteFunc(holders.albumsIn(item), func(album *Album) bool { return !wanted[album.ID] })
		if len(held) == 0 {
			continue
		}
		for _, album := range held {
			itemsOf[album.ID] = append(itemsOf[album.ID], index)
		}
		reads.Go(func() error {
			found, err := s.Shared.JellyfinSongs(readCtx, item.ID)
			for _, song := range found {
				songs[index] = append(songs[index], jellyfinSong{JellyfinSong: song, item: item.ID, key: foldPath(song.Path)})
			}
			return err
		})
	}
	if err := reads.Wait(); err != nil {
		return nil, err
	}
	played := []AlbumPlayback{}
	for _, album := range albums {
		var held []jellyfinSong
		for _, index := range itemsOf[album.ID] {
			held = append(held, songs[index]...)
		}
		if result := playAlbum(cfg, album, held); len(result.Tracks) > 0 {
			played = append(played, result)
		}
	}
	return played, nil
}

func lastImport(albums []Album) time.Time {
	var last time.Time
	for _, album := range albums {
		for _, file := range album.Files {
			if file.ImportedAt.After(last) {
				last = file.ImportedAt
			}
		}
	}
	return last
}

// albumFolder is one folder, relative to a library root, that holds files of an album.
type albumFolder struct {
	album     *Album
	root, dir string
}

type folderIndex struct {
	folders map[string][]albumFolder
	groups  map[string]*Album
}

// discFolderPattern names the folders Jellyfin folds into the album above them.
var discFolderPattern = regexp.MustCompile(`(?i)^[-.()\s]*(?:cd|digital media|dis[ck]|vol(?:ume)?|part|act)[-.()\s]*\d+(?:[-.()\s]|$)`)

func matchFolders(cfg Config, albums []Album) folderIndex {
	index := folderIndex{folders: map[string][]albumFolder{}, groups: map[string]*Album{}}
	for i := range albums {
		album := &albums[i]
		if album.MusicBrainzID != "" {
			index.groups[strings.ToLower(album.MusicBrainzID)] = album
		}
		for _, file := range album.Files {
			root, ok := rootByID(cfg, file.RootID)
			if !ok {
				continue
			}
			for dir := path.Dir(slashed(file.Path)); dir != "."; dir = path.Dir(dir) {
				folder, key := albumFolder{album: album, root: root.Path, dir: dir}, foldPath(dir)
				if !slices.Contains(index.folders[key], folder) {
					index.folders[key] = append(index.folders[key], folder)
				}
				if !discFolderPattern.MatchString(path.Base(dir)) {
					break
				}
			}
		}
	}
	return index
}

// albumsIn returns the library albums whose files a Jellyfin album item holds: by folder, then by MusicBrainz release group.
func (index folderIndex) albumsIn(item movies.JellyfinAlbum) []*Album {
	var claims []albumFolder
	best := 0
	parts := strings.Split(slashed(item.Path), "/")
	for start := range parts {
		for _, folder := range index.folders[foldPath(strings.Join(parts[start:], "/"))] {
			// Jellyfin may mount the library elsewhere, so the folder whose full path ends most like the item's wins.
			score := pathScore(item.Path, folder.root, folder.dir)
			if score > best {
				best, claims = score, nil
			}
			if score == best {
				claims = append(claims, folder)
			}
		}
	}
	contested := func() bool {
		return slices.ContainsFunc(claims, func(claim albumFolder) bool {
			return claim.album != claims[0].album && (claim.root != claims[0].root || claim.dir != claims[0].dir)
		})
	}
	disputed := contested()
	claims = slices.DeleteFunc(claims, func(claim albumFolder) bool {
		tagged := tagsAgree(item, *claim.album)
		switch {
		case disputed:
			return tagged <= 0
		case strings.Contains(plainText(claim.dir), plainText(claim.album.ArtistName)):
			return false
		default:
			// A folder that does not name the artist can belong to someone else's album of the same title.
			return tagged < 0 || (tagged == 0 && best/2 <= strings.Count(claim.dir, "/")+1)
		}
	})
	var held []*Album
	if !contested() {
		for _, claim := range claims {
			if !slices.Contains(held, claim.album) {
				held = append(held, claim.album)
			}
		}
	}
	if album := index.groups[strings.ToLower(item.ReleaseGroup)]; len(held) == 0 && album != nil {
		held = append(held, album)
	}
	return held
}

// tagsAgree compares Jellyfin's tags with an album: 1 when they name it, -1 when they name another, and 0 when they do not say.
func tagsAgree(item movies.JellyfinAlbum, album Album) int {
	same := plainText(item.Artist) == plainText(album.ArtistName)
	if item.ReleaseGroup != "" && album.MusicBrainzID != "" {
		same = strings.EqualFold(item.ReleaseGroup, album.MusicBrainzID)
	} else if plainText(item.Artist) == "" {
		return 0
	}
	if same {
		return 1
	}
	return -1
}

type jellyfinSong struct {
	movies.JellyfinSong
	item, key string
}

// playAlbum gives each file its Jellyfin song: by path, then by MusicBrainz track, then by disc, number and title.
func playAlbum(cfg Config, album Album, songs []jellyfinSong) AlbumPlayback {
	type entry struct {
		TrackPlayback
		file  File
		track Track
		key   string
	}
	entries := make([]entry, 0, len(album.Files))
	for _, file := range album.Files {
		track := trackOf(album, file)
		entries = append(entries, entry{file: file, track: track, key: "/" + foldPath(file.Path), TrackPlayback: TrackPlayback{
			TrackID: track.ID, Path: file.Path, Disc: max(cmp.Or(track.Disc, file.Disc), 1), Number: cmp.Or(track.Number, file.Number)}})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		return cmp.Or(a.Disc-b.Disc, a.Number-b.Number)
	})
	score := func(matched bool) int {
		if matched {
			return 1
		}
		return 0
	}
	used := map[string]bool{}
	itemOf := make([]string, len(entries))
	for _, match := range []func(entry, jellyfinSong) int{
		func(e entry, song jellyfinSong) int {
			if !strings.HasSuffix(song.key, e.key) {
				return 0
			}
			root, _ := rootByID(cfg, e.file.RootID)
			return pathScore(song.Path, root.Path, e.file.Path)
		},
		func(e entry, song jellyfinSong) int {
			return score(song.MusicBrainzID != "" && strings.EqualFold(song.MusicBrainzID, e.track.MusicBrainzID))
		},
		func(e entry, song jellyfinSong) int {
			title := plainText(song.Title)
			return score(e.Number > 0 && song.Number == e.Number && max(song.Disc, 1) == e.Disc &&
				title != "" && (title == plainText(e.track.Title) || title == plainText(e.file.TrackTitle)) &&
				// One folder may hold several albums, so a song tagged with another album does not count.
				(song.Album == "" || plainText(song.Album) == plainText(album.Title)))
		},
	} {
		for index := range entries {
			if entries[index].ItemID != "" {
				continue
			}
			best := 0
			for _, song := range songs {
				if found := match(entries[index], song); found > best && !used[song.ID] {
					best, entries[index].ItemID, itemOf[index] = found, song.ID, song.item
				}
			}
			used[entries[index].ItemID] = true
		}
	}
	played := AlbumPlayback{AlbumID: album.ID, Tracks: []TrackPlayback{}}
	listed, counts := map[string]bool{}, map[string]int{}
	for index, e := range entries {
		if e.ItemID == "" || listed[e.TrackID] {
			continue
		}
		listed[e.TrackID] = e.TrackID != ""
		played.Tracks = append(played.Tracks, e.TrackPlayback)
		if counts[itemOf[index]]++; counts[itemOf[index]] > counts[played.ItemID] {
			played.ItemID = itemOf[index]
		}
	}
	return played
}

// trackOf returns the tracklist entry of a file, or an empty track when it belongs to none.
func trackOf(album Album, file File) Track {
	var placed Track
	for _, track := range album.Tracks {
		if track.File != nil && track.File.Path == file.Path {
			return track
		}
		if file.Number > 0 && track.Number == file.Number && max(track.Disc, 1) == max(file.Disc, 1) {
			placed = track
		}
	}
	return placed
}

func slashed(value string) string {
	return strings.ReplaceAll(value, `\`, "/")
}

// foldPath makes paths comparable across Windows separators, letter case, and Unicode normalization.
func foldPath(value string) string {
	return strings.ToLower(norm.NFC.String(slashed(value)))
}

func plainText(value string) string {
	return normalizeText(norm.NFC.String(value))
}

// pathScore counts the trailing path parts a Jellyfin path shares with a library path, and prefers an exact spelling.
func pathScore(jellyfin, root, rel string) int {
	theirs, ours := strings.Split(foldPath(jellyfin), "/"), strings.Split(foldPath(path.Join(root, slashed(rel))), "/")
	shared := 0
	for shared < min(len(theirs), len(ours)) && theirs[len(theirs)-1-shared] == ours[len(ours)-1-shared] {
		shared++
	}
	if strings.HasSuffix(slashed(jellyfin), "/"+slashed(rel)) {
		return 2*shared + 1
	}
	return 2 * shared
}
