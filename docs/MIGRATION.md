# Migration

The migration wizard moves an existing Radarr, Sonarr, Lidarr, Prowlarr, Bazarr,
SABnzbd or NZBGet, Transmission, and Jellyfin setup into Constellarr. The source
applications are only read. Existing media files are registered where they are:
nothing is renamed, hard-linked, copied, or moved, NFO files and subtitles are left
alone, and Jellyfin keeps watching the same folders.

## Runbook

### Before you start

1. Back up what you have: the Radarr, Sonarr, Lidarr, Prowlarr, and Bazarr backup
   zips (System › Backup in each app) and, if Constellarr already has data, a
   Constellarr backup from the Backups page.
2. Let SABnzbd or NZBGet finish its queue and let Radarr and Sonarr import those
   downloads. Queue state is not migrated, and the preview lists anything still
   downloading.
3. Write down the library folders Jellyfin uses (Dashboard › Libraries). Constellarr
   must see the same files.

### Mount the media so hardlinks work

Constellarr hard-links finished downloads into the library, and `link(2)` only
works inside one mount. Mount one host folder that holds both the media and
Constellarr's own data at `/data` (`DOWNLOAD_DIR`), and keep Constellarr's data in a
subfolder of it (`APP_DATA_PATH`). Two separate bind mounts cannot share hardlinks,
even on the same disk.

### CasaOS example

Media lives on the MergerFS pool `/mnt/media` (`movies`, `tv`, `music`, and the old
apps' `downloads`), and app data under `/DATA/AppData`. Jellyfin watches
`/mnt/media/movies`, `/mnt/media/tv`, and `/mnt/media/music`.

In `.env` next to `compose.yaml`:

```sh
DOWNLOAD_DIR=/mnt/media                # mounted at /data inside Constellarr
CONFIG_DIR=/DATA/AppData/constellarr/config  # SQLite database on the local filesystem
APP_DATA_PATH=/data/constellarr        # Constellarr's downloads: /mnt/media/constellarr on the host
APP_BIND=0.0.0.0                       # reachable from phones and other devices on the LAN
ALLOWED_HOSTS=casaos.local             # the names you open Constellarr by, if not an IP address
APP_UID=1000                           # the owner of /mnt/media (the PUID/PGID the old apps use)
APP_GID=1000
```

Inside Constellarr the library roots are then `/data/movies`, `/data/tv`, and
`/data/music`. The old apps report their own paths (`/mnt/media/movies` on the host,
or a container path such as `/movies`), so in step 3 map each source folder to the
matching `/data/...` folder; the preview's path check must show "hardlinks work" for
each. Jellyfin keeps its own mounts and sees the same files under `/mnt/media`. On
MergerFS, hardlinks also need a path-preserving create policy such as
`category.create=epmfs`; otherwise MergerFS refuses them and Constellarr copies.

### The six wizard steps

1. **Connect.** Enter each app's address and API key (NZBGet and Transmission use
   their login). Every app is tested on its own and shows its own result; one bad
   entry never fails the others.
2. **Preview.** Constellarr reads every reachable app and stores a plan. An app that
   cannot be read is named with the reason; the rest of the preview still works.
   Each library folder is checked as Constellarr sees it: visible, readable,
   writable, and on the same mount as the download folder (hardlinks work, do not
   work, or cannot be told on kernels older than 5.8). The preview also lists
   everything that cannot come across (see below).
3. **Mappings.** Map each source folder to the folder Constellarr sees, and map or
   create quality profiles. Every mapped folder is checked again when you leave the
   field. Choose the torrent indexers; every Usenet indexer and news server comes across with its role.
4. **Apply.** Imports run in small batches and show done, skipped, failed, and
   remaining items. Each batch extends the plan's 30-minute lifetime, so a large
   library never expires halfway. The server keeps the plan and your choices
   (never the credentials): if the tab closes, open Migration in any browser and
   choose Continue import. Provider items need the connections entered again only
   if the server restarted meanwhile.
5. **Verify.** Per area: held movies, series, and artists; movies, episodes, and
   albums with a registered file; registered files missing on disk; and titles the
   old app had a file for that Constellarr did not register, listed by name. Every
   folder with a migrated movie or episode file is checked for another unregistered
   video of the same title; Jellyfin versions (`Movie (2010) - 2160p.mkv`), parts
   (`cd1`, `part2`), and extras (`-featurette`, `-behindthescenes`) are not counted.
   Music folders are not checked. A clean migration shows zero folders to review.
   Finish stays disabled while any item is still waiting to be applied.
6. **Finish.** Switch off the old apps' automation and check Constellarr's sources first:
   - Radarr, Sonarr, Lidarr: set RSS sync to 0 and turn off automatic search on
     every indexer, or unmonitor everything.
   - Prowlarr: remove the Radarr, Sonarr, and Lidarr apps so it stops syncing.
   - SABnzbd or NZBGet: let the queue drain and import, then pause it.
   - Transmission: pause every torrent; they are already in Constellarr, paused.
   - Bazarr: stop it.
   - Jellyfin: keep it running.
   - Constellarr: review the torrent indexers imported from Prowlarr under
     Downloads › Torrents › Settings. Automatic searches use every enabled one after
     you finish, so turning off the Usenet indexer alone does not stop torrent grabs.

   Finishing leaves each title without a registered file unmonitored (and lists
   it), releases the hold, and asks Jellyfin for one library scan. It is refused
   while an import has items left; an abandoned import stops blocking 30 minutes
   after its last batch. Its plan is then marked `finished`: the wizard opens on
   Connect for a new run, and neither the plan nor Finish can run again until you
   start a new migration. Keep the old apps installed but stopped until
   Constellarr has run cleanly for a while.

### The hold

Every movie, series, and artist in a migration is held: automatic search, RSS
grabs, upgrades, checks for an artist's new albums, and subtitle searches skip it until you finish, even while some of
its files are still pending, skipped, or failed. Items that already existed in
Constellarr are held too, and their apply message says so. Subtitle automation is
paused for the whole library while anything is held, because Bazarr is still
running until the Finish step. Manual searches still work. The hold lives in the
database, not in the plan, so it survives restarts and expired previews.

Each hold also records what the old app had on disk: Radarr's file, Sonarr's
episode files (from Sonarr's own episode links), or Lidarr's albums with tracks.
A registered file counts as present, so its item is never searched as missing.
Anything the old app owned that Constellarr did not register (the files option was
off, the file was not at the mapped path, it was a symlink or empty, or the app's
file list could not be read) is set to unmonitored at Finish instead of being
searched, so a second copy is never downloaded next to the original. Fix the
mapping and apply again to register it, or monitor it yourself later.

### Renaming later

Adopted files keep their names. To use Constellarr's naming, open a movie, series,
or album and choose Rename: it previews every change and applies only when you
confirm. Imported naming patterns are used for new downloads and for that Rename.

## What comes across

- Movies and TV: IMDb identities, metadata, monitoring, tags, root folders, quality
  profiles, naming formats, and existing files under a mapped
  root with the quality Radarr or Sonarr recorded for them. Episode files, specials
  included, are numbered by the episodes Sonarr links them to, not by file name.
  Sonarr's monitoring is copied episode by episode, specials included, onto the
  episodes Constellarr's episode list has when the series is added. If that list
  lacks a regular episode Sonarr leaves unmonitored, the series stops monitoring new
  episodes automatically, and its import line says so, so the episode cannot be
  searched once it is listed; change the series' monitoring after checking it. If
  Sonarr's episodes could not be read, the series is unmonitored at Finish. A source profile is
  offered for reuse only when an existing profile decides releases identically:
  the same qualities in the same order, cutoff, upgrade flag, size limits, and
  language, and no custom rules or score thresholds. Otherwise the profile is
  created under a free name such as `HD (sonarr:2)`, existing profiles stay
  untouched, and a rerun reuses the migrated ID.
- Music (Lidarr): artists and albums with MusicBrainz identities, monitoring,
  quality profiles mapped onto the music format list, root folders, naming (the
  album folder in Lidarr's track format joins the folder template), and track
  files registered in place with Lidarr's format, disc, and per-disc track
  number. An unusable track is skipped without keeping the rest of its album out.
  Each album uses the MusicBrainz edition selected in Lidarr, so track titles match
  the files, and an album already in Constellarr switches to it when its files are
  registered. Lidarr's Monitor New Albums setting becomes `New releases`, or `Nothing`
  when it is off, so older releases Lidarr does not list are added unmonitored. An
  unmonitored artist's albums arrive unmonitored, because Lidarr does not search them.
- Indexers: every enabled Prowlarr Usenet indexer with a readable URL and API key
  is added in Prowlarr priority order after the existing indexers; for one with the
  same URL only the API key is refreshed, so names, categories, and on/off switches
  edited in Constellarr stay. Torrent indexers are offered as
  Torznab sources for the built-in torrent module and can be multi-selected.
- News servers: every enabled SABnzbd and NZBGet server is added with its own
  account, port, TLS, and connection count. Servers with the best SABnzbd priority
  or NZBGet level 0 are primaries; the rest become backup servers. For a server with
  the same host, port, and username only the password is refreshed. If the download
  client's server list changed since the preview, that server fails with a request
  to preview again instead of mixing two servers' settings.
- Subtitles (Bazarr 1.x, using the Bazarr 1.5 API) include language profiles, the
  default profile, score cutoff, search cadence, sync offset limit and OpenSubtitles
  account. Profiles keep forced flags and map hearing-impaired flags to `prefer`.
  Audio exclusion for any language enables the rule for the whole profile. The
  preview flags profiles where only some languages excluded audio. A profile's cutoff
  language becomes the number of languages that stop searching (Bazarr's "any
  language" cutoff stops after one). If the profile list cannot be read, the
  preview fails rather than importing Bazarr without its profiles.
- Torrents (Transmission): bandwidth limits, queue size, DHT/PEX, and seeding
  limits are applied to public torrents; private torrents keep Constellarr's
  private-tracker rule. A torrent's own Transmission ratio or idle limit becomes its
  own seed ratio or seed time (Transmission's per-torrent "unlimited" becomes the
  largest limit, ratio 1000 or 365 days), and Transmission's private flag keeps it
  off DHT and PEX. Running the import again only fills in limits a torrent does not
  have yet, so limits changed in Constellarr are kept. Torrents are imported paused with their magnet link, and
  existing data is hard-linked into the torrent job directory only after every
  file verifies by name and size; otherwise the item asks for an explicit
  redownload instead of silently losing progress.
- Jellyfin: the connection, used for the single scan when you finish. Imports during
  a migration never ask Jellyfin to rescan.

## What cannot come across

The preview lists these instead of dropping them silently:

- Custom formats and their scores (a profile that scores formats is named).
- Radarr's per-movie minimum availability; Constellarr applies its own setting.
- Radarr and Sonarr delay profiles.
- Movies and series without an IMDb ID, and items without a root folder.
- Episode files Sonarr does not link to any episode (per series, with an example);
  they stay on disk but are not registered.
- Anime and daily series: their files come across, but Constellarr searches new
  episodes by season and episode number only.
- Downloads still in the SABnzbd or NZBGet queue.
- Lidarr artist tags, albums without a MusicBrainz ID, per-album profiles, and the
  multi-disc track format.
- Bazarr providers without a Constellarr adapter, its upgrade schedule, and its
  alignment threshold when that threshold is switched on.
- Private tracker passkeys, which Transmission's RPC cannot export.
- Download history, blocklists, and manual import records.

## API

| Call | Purpose |
| --- | --- |
| `POST /api/v1/migration/connections/test` | One result per app: `ok`, `version`, or a one-sentence `error`. Only an empty or oversized list is a `400`. |
| `POST /api/v1/migration/preview` | Stores a plan and returns counts, folders with `check`, warnings, and `unsupported`. Sources that failed carry `error`; the call fails only when no source can be read. |
| `POST /api/v1/migration/paths/check` | `{"paths": [...]}` returns `visible`, `readable`, `writable`, `hardlinks`, and `problem` per folder. It never writes. |
| `GET /api/v1/migration/plans/{id}` | The plan with totals, failures, and skipped items. |
| `POST /api/v1/migration/plans/{id}/apply` | Applies one bounded batch and extends the plan's expiry. `409` once the migration is finished. |
| `GET /api/v1/migration/active` | Cheap: the hold count, whether an import has items left, and the latest started, unfinished plan with its saved choices (no credentials), for resuming. |
| `GET /api/v1/migration/status` | Verify: held items, registered and missing files, unregistered titles, and folders to review per area. It reads the disk, so the wizard loads it only on Verify and Finish. |
| `POST /api/v1/migration/finish` | Unmonitors unregistered titles, releases every hold, requests one Jellyfin scan, and marks started plans `finished`. `409` while an import has items left, or when nothing is held and every plan is finished. |

Errors are single sentences. Expired plans return `410`. Apply is idempotent per
item (`done`, `failed`, `skipped`), a crashed apply is reclaimed after two minutes,
and `retryFailed` runs failed and skipped items again, so files skipped because
their movie, series, or album failed are registered once a retry imports it. A
skip caused by a mapping needs a new preview once the mapping is fixed. Repeating a migration does not duplicate catalog entries,
profiles, files, torrent jobs, or subtitle profiles.

## Credentials

Connection credentials and discovered provider secrets live in server memory for
the life of the plan. They are never written to the plan, database, logs, or API
responses, and every message is sanitized. Requests that carry credentials never
follow a cross-origin redirect or a scheme downgrade.

## Integration

`migration.New(ctx, pool, migration.Options{Movies, TV, Music, Subtitles, Torrents, Downloads})`
returns the service and `Register(mux)` adds the routes. The shared database stores migration plans
and holds. The `holds` package checks holds for the movie,
TV, and music automation loops and the subtitle scheduler. Files are registered through `library.Adopt` via
`movies.Service.Adopt`, `tv.Service.Adopt`, and `music.Service.Adopt`.

## Verification

- `go -C backend test ./internal/migration/...` runs adapter contract tests with
  sanitized fixtures.
- Integration tests cover the full wizard, idempotency,
  bad mappings, expired plans, concurrent applies, restarts, bounded batches, and
  torrent reuse. `TestMigrationAdoptsFilesInPlaceAndHoldsAutomationUntilFinished`
  compares the library folders before and after (every entry, inode, size, and
  modification time), checks that the original inode is the one registered, that
  NFO files and subtitles are untouched in hardlink mode with NFO writing on, that
  held movies, episodes, and albums are not searched until finish, that versions
  and extras are not reported as duplicates, that titles the old apps owned but
  Constellarr did not register are unmonitored rather than searched after finish,
  and that Jellyfin is asked to scan exactly once.
  `TestMigrationPathCheckResumeAndFinishGuard` covers the path check, the expiry
  extension, the `409` from finishing mid-import, resuming from the server, and
  that a finished plan is neither resumed nor applied again.
  The subtitles package checks that a hold pauses subtitle searches.
- `MIGRATION_LIVE_SOURCES=/path/private.json go -C backend test ./internal/migration -run TestLiveSourceContracts`
  checks adapters against real applications and keeps credentials outside the
  repository.
