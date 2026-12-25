package movies

import (
	"context"
	"errors"
	"net/url"
	"time"
)

// JellyfinAlbum is one music album item in Jellyfin; Artist and ReleaseGroup are empty when its files are untagged.
type JellyfinAlbum struct {
	ID, Path, Artist, ReleaseGroup string
}

// JellyfinSong is one song of a Jellyfin album; MusicBrainzID is the release track ID its file is tagged with.
type JellyfinSong struct {
	ID, Path, Title, Album, MusicBrainzID string
	Disc, Number                          int
}

// JellyfinAlbums returns every music album in the Jellyfin index; changed is when the caller's files last changed.
func (s *Store) JellyfinAlbums(ctx context.Context, changed time.Time) ([]JellyfinAlbum, error) {
	cfg, err := s.Config(ctx)
	if errors.Is(err, ErrNotFound) || (err == nil && !jellyfinConnected(cfg)) {
		return nil, errJellyfinNotConnected
	} else if err != nil {
		return nil, err
	}
	// Jellyfin may find new music on its own, so an import refreshes the index as a requested scan does.
	if changed.After(time.Unix(0, jellyfinScanAt.Load())) {
		jellyfinScanAt.Store(changed.UnixNano())
	}
	library, err := s.jellyfinItems(ctx, cfg)
	return library.albums, err
}

// JellyfinSongs reads one album's songs from Jellyfin; an album that Jellyfin no longer has holds none.
func (s *Store) JellyfinSongs(ctx context.Context, albumID string) ([]JellyfinSong, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return nil, err
	}
	var songs []JellyfinSong
	gone := false
	err = jellyfinPages(ctx, cfg, url.Values{"ParentId": {albumID}, "IncludeItemTypes": {"Audio"}}, func(item jellyfinMedia) bool {
		// Jellyfin before 10.11 answers for an unknown album with songs of the whole library.
		if gone = item.AlbumID != albumID; gone {
			return false
		}
		song := JellyfinSong{ID: item.ID, Path: item.Path, Title: item.Name, Album: item.Album, Disc: 1,
			MusicBrainzID: providerID(item.ProviderIDs, "MusicBrainzTrack")}
		if item.ParentIndexNumber != nil {
			song.Disc = *item.ParentIndexNumber
		}
		if item.IndexNumber != nil {
			song.Number = *item.IndexNumber
		}
		songs = append(songs, song)
		return true
	})
	if gone || errors.Is(err, errJellyfinBadRequest) {
		// The index is behind Jellyfin, so the next lookups refresh it.
		jellyfinScanAt.Store(time.Now().UnixNano())
		return nil, nil
	}
	return songs, err
}
