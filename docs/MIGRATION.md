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
   database dump (`docker compose exec postgres pg_dump -U constellarr constellarr > constellarr.sql`).
2. Let SABnzbd or NZBGet finish its queue and let Radarr and Sonarr import those
   downloads. Queue state is not migrated, and the preview lists anything still
   downloading.
3. Write down the library folders Jellyfin uses (Dashboard › Libraries). Constellarr
   must see the same files.

### Mount the media so the paths match and hardlinks work

Constellarr hard-links finished downloads into the library, and `link(2)` only
works inside one mount. Give Constellarr one bind mount that holds both its
download folder and the media, ideally at the same path your other apps use, so the
wizard fills in every folder by itself.

CasaOS example: media on the MergerFS pool `/mnt/media` (`movies`, `tv`, `music`,
`downloads`), app data under `/DATA/AppData`. Next to `compose.yaml`, create
`compose.override.yaml`:

```yaml
services:
  app:
    environment:
      DOWNLOAD_DIR: /mnt/media/downloads/constellarr
    volumes:
      - /mnt/media:/mnt/media
  postgres:
    volumes:
      - /DATA/AppData/constellarr/postgres:/var/lib/postgresql
```

The library roots are then `/mnt/media/movies`, `/mnt/media/tv`, and
`/mnt/media/music` inside Constellarr, exactly as Radarr, Sonarr, Lidarr, and
Jellyfin see them on CasaOS. If your apps use container paths such as `/movies` or
`/data/media/movies`, map each one to the matching `/mnt/media/...` folder in step 3.
On MergerFS, hardlinks need a path-preserving create policy such as
`category.create=epmfs`; otherwise MergerFS may refuse them and Constellarr copies.

### The six wizard steps

1. **Connect.** Enter each app's address and API key (NZBGet and Transmission use
   their login). Every app is tested on its own and shows its own result.
2. **Preview.** Constellarr reads every reachable app and stores a plan. An app that
   cannot be read is named with the reason; the rest of the preview still works.
   Each library folder is checked as Constellarr sees it: visible, readable,
   writable, and on the same mount as the download folder (hardlinks). The preview
   also lists everything that cannot come across (see below).
3. **Mappings.** Map each source folder to the folder Constellarr sees, and map or
   create quality profiles. Every mapped folder is checked again when you leave the
   field. Choose the NZB indexer, news server, and torrent indexers.
4. **Apply.** Imports run in small batches. The page shows done, skipped, failed,
   and remaining items. Each batch extends the plan's 30-minute lifetime, so a large
   library never expires halfway. You can use other pages while the tab stays open;
   if the tab closes, open Migration again and choose Continue to resume from the
   plan on the server. Credentials are not stored, so provider items need the
   connections entered again after a restart.
5. **Verify.** Counts per area (held movies, series, and artists; movies, episodes,
   and albums with a registered file; registered files missing on disk) and a check
   of every folder that holds a migrated file: two videos for the same movie, or
   two files for the same episode, are listed as duplicates. Skipped and failed
   items are listed with their reasons. Fix duplicates before you finish.
6. **Finish.** Switch off the old apps' automation, then finish:
   - Radarr, Sonarr, Lidarr: set RSS sync to 0 and turn off automatic search on
     every indexer, or unmonitor everything.
   - Prowlarr: remove the Radarr, Sonarr, and Lidarr apps so it stops syncing.
   - SABnzbd or NZBGet: let the queue drain, then pause it.
   - Transmission: pause every torrent; they are already in Constellarr, paused.
   - Bazarr: stop it.
   - Jellyfin: keep it running.

   Finishing releases the hold and asks Jellyfin for one library scan. Keep the
   old apps installed but stopped until Constellarr has run cleanly for a while.

### The hold

Every movie, series, and artist a migration creates is held: automatic search, RSS
grabs, and upgrades skip it until you finish, even while some of its files are still
pending, skipped, or failed. A registered file counts as present, so its item is
never searched as missing; after you finish, upgrades follow the quality profile as
they did in Radarr or Sonarr. Manual searches still work. The hold lives in the
database, not in the plan, so it survives restarts and expired previews; the
Migration page shows how many items are held until you finish. Items that already
existed in Constellarr and appear in the migration are held too.

### Renaming later

Adopted files keep their names. To use Constellarr's naming, open a movie, series,
or album and choose Rename: it previews every change and applies only when you
confirm. Imported naming patterns are used for new downloads and for that Rename.

## What comes across

- Movies and TV: IMDb identities, metadata, monitoring, tags, root folders, quality
  profiles, unmonitored seasons, naming formats, and existing files under a mapped
  root with the quality Radarr or Sonarr recorded for them. A source profile is
  offered for reuse only when an existing profile decides releases identically:
  the same qualities in the same order, cutoff, upgrade flag, size limits, and
  language, and no custom rules or score thresholds. Otherwise the profile is
  created under a free name such as `HD (sonarr:2)`, existing profiles stay
  untouched, and a rerun reuses the migrated ID.
- Music (Lidarr): artists and albums with MusicBrainz identities, monitoring,
  quality profiles mapped onto the music format list, root folders, naming, and
  track files registered in place with Lidarr's format, disc, and track number.
- Indexers: every enabled Prowlarr indexer is listed. One NZB indexer is selected
  for Usenet search; torrent indexers become Torznab sources.
- News servers: one primary SABnzbd or NZBGet server; other servers are added as
  fallback hosts only when they use the same account.
- Subtitles (Bazarr): language profiles, the default profile, score cutoff, search
  cadence, sync offset limit, and the OpenSubtitles account.
- Torrents (Transmission): bandwidth, queue, DHT/PEX, and seeding limits. Torrents
  are added paused with their magnet link; existing data is hard-linked into the
  torrent job directory only after every file matches by name and size, otherwise
  the item asks for an explicit redownload.
- Jellyfin: the connection, used for the single scan when you finish. Imports during
  a migration never ask Jellyfin to rescan.

## What cannot come across

The preview lists these instead of dropping them silently:

- Custom formats and their scores (a profile that scores formats is named).
- Radarr's per-movie minimum availability; Constellarr applies its own setting.
- Radarr and Sonarr delay profiles.
- Movies and series without an IMDb ID, and items without a root folder.
- Sonarr specials and episode files whose names Constellarr cannot number (per
  series, with an example); they stay on disk but are not registered.
- Anime and daily series, which Constellarr numbers by season and episode only.
- Downloads still in the SABnzbd or NZBGet queue.
- Lidarr artist tags, albums without a MusicBrainz ID, per-album profiles, and the
  multi-disc track format.
- Bazarr providers without a Constellarr adapter, its upgrade schedule, and its
  alignment threshold.
- Private tracker passkeys, which Transmission's RPC cannot export.
- Download history, blocklists, and manual import records.

## API

| Call | Purpose |
| --- | --- |
| `POST /api/v1/migration/connections/test` | One result per app: `ok`, `version`, or a one-sentence `error`. Only an empty or oversized list is a `400`. |
| `POST /api/v1/migration/preview` | Stores a plan and returns counts, folders with `check`, warnings, and `unsupported`. Sources that failed carry `error`; the call fails only when no source can be read. |
| `POST /api/v1/migration/paths/check` | `{"paths": [...]}` returns `visible`, `readable`, `writable`, `hardlinks`, and `problem` per folder. It never writes. |
| `GET /api/v1/migration/plans/{id}` | The plan with totals, failures, and skipped items. |
| `POST /api/v1/migration/plans/{id}/apply` | Applies one bounded batch and extends the plan's expiry. |
| `GET /api/v1/migration/status` | Verify: held items, registered and missing files, and duplicates per area. |
| `POST /api/v1/migration/finish` | Releases every hold and requests one Jellyfin scan. |

Errors are single sentences. Expired plans return `410`. Apply is idempotent per
item (`done`, `failed`, `skipped`), a crashed apply is reclaimed after two minutes,
and `retryFailed` resets failed items. Skipped items need a new preview once their
mapping is fixed. Repeating a migration does not duplicate catalog entries,
profiles, files, torrent jobs, or subtitle profiles.

## Credentials

Connection credentials and discovered provider secrets live in server memory for
the life of the plan. They are never written to the plan, database, logs, or API
responses, and every message is sanitized. Requests that carry credentials never
follow a cross-origin redirect or a scheme downgrade.

## Integration

`migration.New(ctx, pool, migration.Options{Movies, TV, Music, Subtitles, Torrents, Downloads})`
returns the service and `Register(mux)` adds the routes. Plans live in
`downloads/migrations/008_migration.sql`; holds live in
`021_migration_holds.sql` and are read by `movies.HeldByMigration` in the movie,
TV, and music automation loops. Files are registered through `library.Adopt` via
`movies.Service.Adopt`, `tv.Service.Adopt`, and `music.Service.Adopt`.

## Verification

- `go -C backend test ./internal/migration/...` runs adapter contract tests with
  sanitized fixtures.
- With `TEST_DATABASE_URL`, integration tests cover the full wizard, idempotency,
  bad mappings, expired plans, concurrent applies, restarts, bounded batches, and
  torrent reuse. `TestMigrationAdoptsFilesInPlaceAndHoldsAutomationUntilFinished`
  compares the library folders before and after (every entry, inode, size, and
  modification time), checks that the original inode is the one registered, that
  NFO files and subtitles are untouched in hardlink mode with NFO writing on, that
  held items are not searched until finish, and that Jellyfin is asked to scan
  exactly once.
- `MIGRATION_LIVE_SOURCES=/path/private.json go -C backend test ./internal/migration -run TestLiveSourceContracts`
  checks adapters against real applications and keeps credentials outside the
  repository.
