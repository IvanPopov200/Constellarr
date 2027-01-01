# Music

The music vertical manages artists, albums, and tracks: metadata from MusicBrainz,
release search through NZBGeek's music categories, built-in Usenet downloads, and
crash-safe imports into configured library roots with ffprobe verification.

## Configuration

Configuration is stored in the database (`music_config`) and managed through
`/api/v1/music/config`. There are no per-user keys; music searches, RSS, and the
connection test use every enabled indexer from the shared download settings whose
categories include audio (`3000`), like movies and TV.

| Setting | Default | Notes |
| --- | --- | --- |
| `rootFolders` | `<DOWNLOAD_DIR>/library/music` | Absolute paths only, at most 32 |
| `folderTemplate` | `{artist}/{album} ({year})` | Tokens below; no file-level tokens |
| `fileTemplate` | `{track:02} {title}` | Multidisc default becomes `{disc}-{track:02} {title}` |
| `importMode` | `copy` | `copy`, `hardlink`, or `move`; hardlink keeps torrent sources seeding |
| `ffprobePath` | `FFPROBE_PATH` or `ffprobe` | Real metadata is preferred; file names are the fallback |
| `musicBrainzURL` | `https://musicbrainz.org/ws/2/` | Official JSON service, configurable host |
| `musicBrainzRateMs` | `1100` | Minimum spacing between all MusicBrainz requests to one host; a 503, 429, dropped connection, or 20 s stall is retried up to three times (after `Retry-After` when sent), within 30 s per lookup |
| `coverArtURL` | `https://coverartarchive.org/` | Empty disables the optional image provider |
| `pollMinutes` | `30` | Feed/monitor interval |
| `searchHours` | `12` | Per-album scheduled search interval |
| `retryFailed` | `true` | Retry wanted albums after a failure with another release |
| `qualityProfiles` | Standard, Lossless, Any audio | Format preference, lossless floor, bitrate floor, cutoff, upgrades |
| `defaultProfileId` | `standard` | Profile used when an artist or album does not name one |

Template tokens: `{artist}` (album artist), `{trackArtist}`, `{album}`, `{year}`,
`{date}`, `{type}`, `{format}`, `{quality}`, `{track}` (`{track:02}` pads), `{disc}`,
`{title}`, `{mbAlbumId}`, `{mbArtistId}`, `{original}`. Values are sanitized, so
`AC/DC` becomes `AC DC` instead of another folder level. Folder templates may use `/`
for nesting; file templates may not.

## API

All routes live below `/api/v1/music` and use JSON. Errors are `{"error": "..."}` with
`400` for invalid input, `404` for unknown IDs, `409` for state conflicts, and `503`
when a provider is not configured.

| Method | Route | Purpose |
| --- | --- | --- |
| GET/PUT | `/music/config` | Read or replace configuration |
| POST | `/music/config/test` | Test MusicBrainz, the indexer, and ffprobe |
| GET/POST | `/music/artists` | List artists with their albums; add an artist (MusicBrainz ID or manual name) |
| GET/PUT/DELETE | `/music/artists/{id}` | Artist detail; update monitoring/profile/root/name; delete (`?deleteFiles=true` permanently deletes files and removes the folders that leaves empty) |
| POST | `/music/artists/{id}/monitor` | Set `{monitored, monitorOption}` (`all`, `future`, `missing`, `none`); `all` also monitors the artist's existing albums and `missing` those without files; `future` monitors only albums whose full release date is on or after the day the artist was added |
| POST | `/music/artists/{id}/refresh` | Re-read metadata and pick up new releases |
| GET | `/music/artists/{id}/history` | Artist events, including download and import failures of its albums |
| GET/POST | `/music/albums` | List the album library; add an album for an artist |
| GET/PUT/DELETE | `/music/albums/{id}` | Album detail (tracks + files); update; delete (`?deleteFiles=true` permanently deletes files and removes the folders that leaves empty) |
| POST | `/music/albums/{id}/monitor` | Set `{monitored, profileId}` |
| POST | `/music/albums/{id}/search` | Scored release candidates with quality decisions |
| POST | `/music/albums/{id}/grab` | `{releaseId, override}` queues the download and records ownership |
| POST | `/music/albums/{id}/search/automatic` | Searches once and grabs the release scheduled searches would pick: `202` with `{grabbed: Release, job: Job, considered}`, `200` with `{grabbed: null, considered, reason}` when none fits, `409` while the album has a download in progress |
| POST | `/music/albums/{id}/refresh` | Re-read release metadata and the tracklist of the album's `editionId`, or of the first official release when it has none |
| POST | `/music/albums/{id}/rename` | `{preview}` renders or applies the naming templates |
| GET | `/music/albums/{id}/history` | Album events |
| GET | `/music/albums/{id}/cover` | The imported cover file, else a Cover Art Archive image cached for 30 days under the download directory (a miss is remembered for a day); `?w=` returns a cached thumbnail as for movie posters |
| GET | `/music/albums/{id}/playback`, `/music/artists/{id}/playback`, `/music/playback` | The Jellyfin items that play an album, every album of an artist, or the library; see [Playback items](#playback-items) |
| GET | `/music/history` | Newest events across the library; each keeps the `albumTitle` and `artistName` it was written with, and removals are logged as `removed` |
| GET | `/music/discover?q=&page=` | MusicBrainz artist and album search |
| GET | `/music/search?q=&albumId=` | Manual release search; `albumId` applies the album profile and duplicate checks |
| GET | `/music/wanted` | Monitored albums missing files or below cutoff |
| GET | `/music/calendar` | Album releases within a thirty-day window backwards and one year forwards, with each album's `status` (`import-failed` when the latest failure was the import), a failed album's public `error`, and, when one can be served, its `cover` route |
| POST | `/music/scan` | `{rootId}` lists folder candidates with their catalog match; folders already imported carry `inLibrary` |
| POST | `/music/import` | `{path, albumId?}` imports a folder or file below a music root, the download directory, or a torrent payload folder |
| POST | `/music/sync` | `{force}` runs the automation pass on demand |

## Behaviour

- **Search.** Release search merges the Newznab audio search (`t=music`, category
  `3000`, falling back to a category `3000` search) of every audio indexer with the
  configured torrent indexers. Each indexer goes through the shared layer: one that is
  rate limited or failing is skipped until its backoff ends, a 429 with `Retry-After`
  pauses it until then, and skipped or failed indexers are named in
  `X-Indexer-Failures` on the album and free-text search responses. Half of the pair answering is a success: results are merged, deduplicated,
  and a single provider failure is silent while both failing returns the provider
  errors. Newznab items tagged only with a non-audio category are dropped, for
  indexers that ignore `cat`, and torrent names that look like video or ebooks are
  dropped, so films and shows never leak into music. Releases carry
  `protocol`, `source`, and `seeders`; torrents without seeders are offered but marked
  "the torrent has no seeders" and are never grabbed automatically. Decisions compare
  format, lossless flag, bitrate, size, and the files already imported; with files in
  place only a genuine improvement is allowed, and equal quality is ordered by seeders.
  A rejected release is `overridable` unless it is already downloading or imported, or
  another release for the album is in progress; grab refuses those even with `override`.
- **Monitoring.** The service runs a monitor loop without a browser: it imports
  finished downloads, retries failed albums with another release, refreshes monitored
  artists for new releases, matches the recent audio feed, and runs scheduled searches
  and quality upgrades. Automation grabs the feed or search result it just evaluated
  without searching again; a manual grab must appear in a fresh album search. Failed
  releases are blocklisted automatically.
- **Concurrent writes.** Every writer patches only the fields it owns through
  `PatchAlbum`/`PatchArtistData`, so a slow provider search or refresh can never replace
  an import that landed meanwhile, and an import never overwrites a monitoring, profile,
  or root change. Provider calls always happen outside the database lock; only the merge
  of current state is serialized per album.
- **Ownership.** A grab stores a durable `music_acquisitions` row and marks the
  download `media_type = 'music'`. Movie and TV adoption triggers refuse music
  downloads, and music refuses downloads another library already owns, with the
  original ownership preserved. A removed album's download stays music's, so the album
  added again can grab the same release; when that download's files were already
  imported or swept from the workspace, the grab downloads the release again.
- **Imports.** `copy`, `hardlink` (torrent friendly) and `move` modes stage every file
  through a temp name and publish it without replacing a concurrent arrival. Every
  acquisition import asks `downloads.Manager.ImportMode` for the effective mode, so a
  torrent `move` becomes a `hardlink` and the payload keeps seeding; manual imports
  from a torrent payload folder are protected the same way. Replaced
  originals are set aside until the import succeeds, then permanently deleted; a failed or
  interrupted import puts them back. Importing is idempotent, so an
  interrupted (crashed) import is retried on the next pass and identical files are
  adopted rather than duplicated. Files whose probe shows a video stream are rejected,
  as are symlinks, size changes after planning, and sources naming two albums. Cue
  sheets, `.lrc` lyrics, and rip logs travel next to the imported audio, including
  album-level files. An import
  that keeps failing gives up after three attempts, blocklists the release, and leaves
  the album ready for another candidate; later passes do not try it again.
- **Jellyfin.** After files are imported, upgraded, renamed, or deleted, Jellyfin is asked
  for one library scan, with the connection and request movies and TV use. An automation
  pass asks once for all the albums it imported. A failed request is an
  `integration-failed` event in each album's history and never fails the change itself.
- **Identity.** Tracks match by MusicBrainz recording ID first, then disc/number, then
  a unique normalized title; unmatched files become bonus tracks. Ambiguous files fail
  the import instead of guessing. Multidisc layouts keep their disc number.
- **Cover art.** Source images win; otherwise the configured Cover Art Archive image
  is stored as `cover.jpg`/`cover.png` in the album folder.

## Playback items

Phones stream music from Jellyfin directly, as described in
[ACCESS.md](ACCESS.md#phone-playback). Three routes name the Jellyfin items to play:

- `GET /music/albums/{id}/playback` returns `{albumId, itemId, tracks}`, where each track is
  `{trackId, path, disc, number, itemId}`, ordered by disc and number. `path` is the one in the
  album's `files`; `trackId` is left out when the file belongs to no tracklist entry. When
  Jellyfin split the album into several items, the top `itemId` is the one with the most tracks.
- `GET /music/artists/{id}/playback` returns `{albums}` in that shape, with every album that has
  something to play.
- `GET /music/playback` returns `{albums: [{albumId, artistId, itemId}]}`: each Jellyfin album
  item that holds a library album, to lead from a Jellyfin favourite back to its album page.

Tracks that Jellyfin does not have yet are left out. An album or artist with none answers 404,
and all three answer 409 when Jellyfin is not connected.

Files match by their path below the root folder, since Jellyfin may mount the library
elsewhere; letter case, Unicode normalization, and Windows separators do not matter. When
several folders share a relative path, the mount that ends most like the root folder wins, then
Jellyfin's tags decide. A folder path without the artist's name also needs tags that agree or a
mount that ends like the root folder. Albums without a path match use the MusicBrainz release
group, and remaining tracks the MusicBrainz track ID or the same disc, number, and title. A
match that stays unclear is left out rather than guessed.

Jellyfin's albums come from the item index described in [MOVIES.md](MOVIES.md); songs are read
from Jellyfin per album when asked. The index refreshes in the background, at most once a minute
while a requested scan may still add items, so a new album can need a second request.

## Tests

Unit contract tests (`internal/music/*_test.go`) use `httptest` for MusicBrainz and
Newznab, plus real `ffprobe`/`ffmpeg` fixtures when the helpers are installed (skipped
otherwise). Integration tests create isolated SQLite files.

```sh
go -C backend test ./internal/music/ -count=1 -v
```

## Permissions

The music page and its routes follow the shared permission model; the server rules are
the source of truth and the UI hides what it cannot do.

| Permission | Music capability |
| --- | --- |
| `library.read` | Browse artists, albums, tracks, wanted, calendar, history, Jellyfin playback items, and read-only release search (`GET /music/search`) |
| `library.write` | Add, edit, monitor, refresh, rename, delete, scan, import, sync, the album release search (`POST /music/albums/{id}/search`), grabbing a release (`POST /music/albums/{id}/grab`), and the automatic album search (`POST /music/albums/{id}/search/automatic`) |
| `settings.read` | Read `/music/config`, see the Settings tab, and open Discover/Scan (they need profile and root lists) |
| `settings.write` | Save configuration and run `/music/config/test` |

Album grabs use `library.write`, exactly like movies and TV and the central route rules;
`downloads.write` stays reserved for direct queue controls such as retries and torrent
actions.

A viewer with `library.read` browses the library without any configuration request, so
no settings error appears. Accounts without `library.read` see a short explanation
instead of a failing request.

## Application integration

- `cmd/constellarr` builds the service with `music.New(ctx, pool, manager)`, starts its
  automation, and closes it on shutdown; the service needs no movie store and no browser.
- `internal/api` serves the routes through `service.Register(mux)`; the shared wrapper adds
  host, origin, and content-type checks, and the permission rules gate each route.
- The web app renders `MusicPage` on the music route (library, wanted, calendar, history,
  settings) and mounts `MusicSettings` in the Connections and Storage pages, where
  `<MusicSettings section="connections" />` shows providers, automation intervals, and
  quality profiles while `<MusicSettings section="storage" />` shows roots, naming, import
  mode, and the ffprobe helper. Each card loads its own configuration and hides itself
  without `settings.read`.
- Searches reach a real library through the download manager: usenet grabs use the Newznab
  audio search and torrent grabs use the configured torrent indexers, both recorded as
  music acquisitions before the import runs.
- A selected-album request (`AddReleaseGroup`) monitors only that album: the artist stays
  unmonitored with monitor option `none`, while automation still searches and grabs the
  album because scheduling is album-driven.
