# Constellarr

A self-hosted media discovery, acquisition, and management platform for home
servers. Constellarr manages the media workflow; Jellyfin handles playback.

Movies, TV, and music combine metadata catalogs, monitoring, quality profiles,
release selection, and organized libraries. Built-in Usenet and torrent engines
handle acquisition, recovery, extraction, and seeding. Subtitles support provider
search, embedded-track extraction, timing alignment, and optional AI translation.

The workspace also includes requests and approvals, a combined calendar, optional
recommendations, account permissions, migration from existing media services,
metrics and alerts, and database backups. Jellyfin handles streaming and playback;
separate download clients are not required.

## Local development

Install Node.js 22.23.1, Go 1.27+, Python 3, a C compiler, and Make.
Native media processing also uses `par2`, `ffmpeg`/`ffprobe`, and `ffsubsync` 0.5.1.
On macOS, Xcode Command Line Tools provide the compiler; `brew install par2`
provides repair. On Debian/Ubuntu use `build-essential` and `par2`.
`make setup` installs ffsubsync in the ignored `bin/subtitle-tools` virtual
environment, which `make dev` adds to `PATH`. On Linux amd64 and arm64 it also
downloads and verifies LAPSE 2.6.0 with `wget` and `sha256sum`. Use
`make subtitle-tools` to install the helpers separately and `make doctor`
to check all native tools. Docker and native Linux releases include LAPSE.

```sh
make setup
```

This installs dependencies and creates an ignored `.env`. Configure providers in
Settings → Connections, or supply initial
`NZBGEEK_API_KEY`, `USENET_USERNAME`, and `USENET_PASSWORD` values in that local file.
Environment defaults include `NZBGEEK_URL`, `USENET_HOST`, TLS `USENET_PORT`,
`USENET_CONNECTIONS`, and comma-separated `USENET_FALLBACK_HOSTS`, which become
backup servers on the same account. They seed the first indexer and server until
settings are saved. Upgrading from single-source settings keeps an indexer only if
it had a key and a server only if it had a username and password. Add Frugal's bonus host as a fallback only if your account
includes access to it.

```sh
make dev
```

This starts the API at `http://127.0.0.1:8080`, and Vite at
`http://127.0.0.1:5173`. Open Vite, create the first administrator account, test
the source connections, search a movie,
and choose a release to download. Frontend changes reload automatically;
restart `make dev` after backend or `.env` changes. Ctrl+C stops the development
processes.

Adjust `FRONTEND_PORT` or `APP_PORT` in `.env` if a port is occupied.
SQLite stores application state in `config/constellarr.db`. Set `CONFIG_DIR` to a
directory on a local filesystem. Media and downloads can live on NAS shares.
Keep `.env`, `config/`, and `data/` private. Provider credentials stay on the server.

## Server settings

Settings → Connections lists Usenet indexers and news servers in priority order.
Each indexer is any Newznab API with its own key, optional category numbers
(empty means movies 2000 and TV 5000), and an on/off switch. Searches and RSS ask
every enabled indexer at once and merge the results; when two list the same
release title, the higher one is kept and its NZB is fetched from that indexer.
A failing indexer never fails a search: the response comes from the others, and
an `X-Indexer-Failures` header (URL-encoded JSON of `indexer`, `error`, and
`until` while it is skipped) names each indexer that failed or was skipped; the
web app shows it as a notice, with the retry time in the viewer's own time zone.
`X-Indexers-Not-Asked` (a URL-encoded JSON array of names) lists the enabled
indexers whose categories the search did not cover, such as a movies-only indexer
during a music search. The notice keeps a failure while its indexer is only not
asked, and drops it once a later search asks that indexer cleanly or it is removed.
When none answers, the error names them all and the header is sent with it. Errors say what to fix in plain words, such as a rejected API key,
a refused connection, or an untrusted certificate, without echoing the server's text.
A release that was already downloaded keeps that download's ID whichever indexer
lists it, so blocklists and duplicate checks still apply. HTTP 429 with `Retry-After`,
or a Newznab request or download limit (codes 429, 500, 501), pauses that indexer
until the server's time or for an hour; other failures back off from one minute,
doubling up to an hour. Grabs wait only for request limits. Saving a changed URL,
key, or categories, or switching an indexer back on, clears its backoff.
`GET /api/v1/settings` reports each indexer's state as `healthy`, `rate-limited`
until a time, or `failing` with the error.

Each news server has its own host, port, TLS switch, account, connection count,
and a backup flag. Every enabled primary server gets its own connections and
shares the download; an article missing on one server is asked for on every other
server in list order, primaries first. Backup servers, such as block accounts,
open connections only for articles every primary lacks.

Edits wait for the save bar. Test on a row or in its dialog checks the values on
screen without saving them; a blank key or password uses the saved one, but only
for the same indexer URL, or the same server host, port, username, and TLS. A news
server test gives up after 30 seconds; a server that never answers usually means
the TLS switch does not match the port. Changes
apply to new operations; active downloads keep the configuration they started with.

Saved connection settings live in SQLite and take precedence over environment
defaults on restart. Keys and passwords are never returned by the API.
Changing a metadata or Jellyfin server requires supplying its key again.
Connections also configures OMDb metadata and poster access, optional Jellyfin
refresh and Open in Jellyfin links, and an import webhook. Storage & Paths manages movie, TV, and music root folders,
naming templates, and copy, move, or hardlink imports. Root paths refer to the
server filesystem; mount NAS media folders into the app container before adding
their paths. Music → Settings also provides its catalog and automation settings.
`DOWNLOAD_DIR` remains deployment configuration. System Health shows metrics,
events, and alerts. A custom AI provider is shared by recommendations and subtitle
translation. [Constellarr Cloud](#constellarr-cloud) offers optional hosted metadata,
Explore picks and diagnostic advice.
For access through a custom hostname, set `ALLOWED_HOSTS` to a comma-separated
list of exact names. Localhost and IP addresses work by default.

## Connect a phone

The phone app runs on Android and iOS. Sign in from the app with your Constellarr or Jellyfin name
and password, or open **Settings → Connect a phone**, check the server address the phone will use,
and scan the pairing code. The code works once and expires after ten minutes. A `localhost`
address will not reach your server from a physical phone; use a LAN or VPN address.

Each phone gets its own token with your account's permissions. Phones are listed on Connect a phone
and in Users & Access with when each was last used, and can be revoked there. Signing out in the app
revokes its token, and changing your password signs every phone out. An API token created in
Users & Access also works in the app's token field.

## Movie library

Add movies through metadata search, an IMDb ID, or manual title/year entry when
metadata is unavailable. Enable Cloud or configure your own OMDb connection for
IMDb ratings, release dates, directors, cast, genres, runtime, and posters. Missing
metadata stays unknown; saved metadata remains browsable offline. Poster requests
are proxied and cached by the server so provider credentials stay private.
A free OMDb key allows 1,000 requests a day: scheduled refreshes look up recent
and upcoming movies daily and settled ones weekly, repeated searches are cached
for an hour, and when OMDb reports its daily limit, lookups pause until the next
UTC day with the reason shown under Connections.

The library supports poster and table views, metadata sorting and filters, tags,
collections, and bulk editing. New movies are monitored and use manual release
selection by default: a monitored title waits in Wanted until you choose a release
with **Choose release** or turn on **Download automatically** for it. Movies with
automatic downloads are searched on the server, with RSS polling and scheduled
searches continuing after browser closure or restart. Upgrades below the profile
cutoff are wanted only for monitored movies.
Quality profiles order allowed qualities best first, set an upgrade cutoff,
limit size/language, and score or reject release patterns. Interactive search
explains rejected releases and allows an explicit override of quality rules.

Completed downloads import as soon as they finish; the queue shows **Importing**
until the library holds the file. The default destination is
`<DOWNLOAD_DIR>/library/movies`; hardlinks avoid duplicating media when both paths
share a filesystem and fall back to copying across filesystems. Move imports
delete source media after successful publication. A file that an import replaces is
permanently deleted once the new one is in place. **Delete file** on a movie or episode
permanently deletes that file and its subtitles, keeps the title, and stops monitoring it.
Removing a title leaves its files alone unless you also choose to delete them.
Scan existing roots to
match and import local files, or preview a rename before applying it. A scan treats a
hard link of a catalog file as already imported, so a linked import is not offered twice.

Movies also includes wanted and calendar views, an iCalendar export, history,
failed-release blocking, and watchlist imports with scheduled synchronization. A
watchlist can monitor the movies it adds; they download on their own only when its
**Download automatically** switch is on.
Optional NFO sidecars, Jellyfin refresh, and webhook notifications run after imports.
See [the movie-management scope](docs/MOVIES.md) for the shared package boundaries.

## TV library

Add series through metadata search or manual entry. Series, seasons, and individual
episodes can be monitored independently. Choose all, future, missing, existing,
first-season, latest-season, or no episodes when adding or editing a series.
Once OMDb is configured, episode lists, specials, and announced air dates come from
TVmaze, which needs no key of its own; OMDb supplies the series identity, ratings,
and poster. Series TVmaze does not know or numbers by year fall back to OMDb seasons, loaded in bounded batches that resume after
restarts. Set `TVMAZE_URL` to another TVmaze-compatible base URL, or to `off` to
use only OMDb.

TV shares the metadata and Jellyfin connections with Movies. Both workspaces
can edit the same quality profiles. TV storage and naming are separate; the default root is
`<DOWNLOAD_DIR>/library/tv`, with a folder per series and season.
Interactive searches support episodes and season packs, show rejection reasons,
and queue built-in Usenet or torrent downloads. Server-side RSS and scheduled searches acquire
aired, monitored episodes and apply the selected upgrade cutoff.

Imports match episode numbers or a unique air date, preserve unrelated episodes,
and permanently delete the files they replace. Scans and manual matching handle
existing libraries and ambiguous files. Specials can be added manually when the
metadata provider lacks them, and removed again while they have no file; absolute
episode numbering requires manual matching.
TV includes wanted episodes, an air-date calendar with iCalendar export, history,
rename previews, and Jellyfin-compatible series and episode NFO files.
See [the TV-management scope](docs/TV.md).

## Music, subtitles, and discovery

- [Music](docs/MUSIC.md): MusicBrainz artist and album discovery, track metadata,
  quality profiles, monitored releases, imports, scanning, and naming.
- [Subtitles](docs/SUBTITLES.md): OpenSubtitles search, language profiles, wanted
  automation, embedded extraction, offset and frame-rate correction, audio or
  reference alignment, and reviewed AI translations. Translation uses the
  OpenAI-compatible provider configured in Connections.
- [Requests and discovery](docs/DISCOVERY.md): movie, series, and album requests
  with approval and status tracking, a combined calendar, and optional AI recommendations.

AI features are optional. Existing catalogs, search, downloads, and automation
continue to work without an AI provider.

## Accounts and administration

Create an administrator on the first visit. When Cloud is available, review the
offer and choose whether to enable it. Either choice leads to **Start fresh**
or **Import from existing apps**. Fresh setup walks through the sources for your selected
download methods and the folders for your library. The folder picker shows paths
as the Constellarr container sees them. Mount any host media directories into the
container before choosing them.

When importing, select the apps you run. If they share a host, enter its address
once to fill in their default service URLs. You can edit individual ports or URL
prefixes before testing connections and mapping library paths. Home also links
to the setup guide for administrators who want to revisit it.

Monitored titles wait in Wanted until you choose a release or turn on automatic
downloads. Users & Access manages
accounts, built-in or custom roles, personal API tokens, and an audit trail.
Permissions apply to both the interface and API. Native clients and scripts use
scoped bearer tokens; browser sessions use an HTTP-only cookie.

[Migration](docs/MIGRATION.md) tests source connections, previews selected imports
and path mappings, and records resumable import progress. Review paths before
applying a plan so existing media remains available to both installations.

[System and backups](docs/OPERATIONS.md) provides Prometheus metrics, alert rules,
webhook delivery, scheduled database backups, backup import, and verified restores.
A restore pauses automation and reloads services afterward. Media files require
their own backup; database backups preserve catalog state and credentials.

## Downloads and storage

`DOWNLOAD_DIR` is the host folder mounted at `/data` (default `./data`), and
`APP_DATA_PATH` is where Constellarr keeps its data inside that mount (default
`/data`). To let imports hardlink instead of copy, mount one host folder that holds
both downloads and media, for example `DOWNLOAD_DIR=/mnt/media` with
`APP_DATA_PATH=/data/constellarr` and library roots `/data/movies` and `/data/tv`;
two separate bind mounts cannot share hardlinks even on the same disk. The web
interface listens on localhost; set `APP_BIND=0.0.0.0` (with `ALLOWED_HOSTS` for
named hosts) to reach it from phones and other devices on your network. Jobs use
`data/downloads/<job-id>/input` for verified article caches and assembled files,
and `data/downloads/<job-id>/output` for extracted media. That `downloads` folder
belongs to Constellarr alone: never point another download client or library at it.
SQLite stores the NZB, queue, processing state, and output manifest. Versioned
SQL migrations run at startup; every version not yet recorded is applied, even one
numbered below the newest. One job runs at a time; duplicate release selections reuse its job.
Pause, resume, or cancel jobs from the queue. Resuming or retrying a job reuses
verified article parts, and its progress starts from them rather than from zero.
A release missing articles without enough repair data fails the same way on every
retry, so a failed job grabbed for the library also offers **Choose another release**.
A failure counts on the Downloads badge and Home until it is retried or dismissed,
or until a newer download is grabbed for the same movie, album, or episodes.
"Active" on the Downloads badge and in System Health counts running work only;
the queue lists queued and paused jobs too. Paused and cancelled jobs stay stopped after restarts, while
interrupted active jobs recover automatically.

Settings › Storage & paths controls how long finished downloads keep their working
files (0 hours by default) and how much space downloads leave free (1 GB by default).
Once a Usenet job completes, its article cache and assembled files are removed; once
its movie, episode, or album import finishes or is superseded, the extracted output
goes too. Output stays while an import is pending, has failed, or waits for a manual
import; paused jobs keep everything. Cancelled jobs keep their working files for a
day and failed jobs for a week, or for the retention period if that is longer, so a
retry can reuse them. A sweep at startup and every five minutes also removes
workspaces whose job no longer exists once nothing in them has changed for a day.
The sweep only touches folders named like Constellarr job IDs, so anything else in
`downloads` is left alone. Removal renames a workspace into a
`.constellarr-trash-*` folder before deleting it, so an interrupted sweep finishes
on the next pass; links and library files outside the download folder are never
followed or touched. Torrent payloads are not swept or preflighted yet.

Before a transfer, before assembly, and before extraction, a Usenet job checks that the
disk can hold the rest of its expected footprint (about three times the release
size, less what is already on disk) plus the free-space reserve. If it cannot, the
job returns to the queue and every download pauses with the reason, such as
"3.1 GB free, needs 8.4 GB"; downloads resume by themselves once space returns.
A step that hits a full disk, or fails while the disk cannot hold the rest of the
job, waits the same way instead of failing.
The low-space alert fires while downloads wait for space. `GET /api/v1/downloads/storage`
reports the settings, free and total space, the size of Usenet workspaces and torrent
data, and any space hold, and needs `settings.read`; System Health shows the same
usage and hold.

**Speed & schedule** on either download page controls one shared download cap
across Usenet and torrents. Choose a fixed rate or a percentage of your entered
connection speed. Weekly windows can allow full speed, apply a limit, or pause
downloads. Choose to pause outside those windows for overnight-only
downloading. Windows use the saved timezone, support overnight periods, and may
not overlap; an unnamed window is called "Window 2" and so on by its current position, and
a new one starts where the last one ends. Setting a cap applies it from that moment,
without a burst saved up while downloads were unlimited, and an idle cap saves at most
one second of its rate for the next download. A Usenet job's `bytesPerSecond` is
its network speed over the last few seconds, counted as the cap lets bytes through,
so the queue never shows whole finished segments as a burst past the cap. A global pause takes precedence; resuming returns to the schedule
and keeps individually paused jobs stopped. Completed torrents can continue
seeding under their separate upload and seeding limits.

[Torrents](docs/TORRENTS.md) supports magnets, `.torrent` files, Torznab sources with
RSS polling and minimum seeders, pause/resume/recheck, bandwidth limits, and seeding
rules. Private torrents seed until both a ratio and a minimum time are reached (1.0 and
14 days by default), with overrides per source and per torrent. Built-in Cardigann definitions handle both public indexers and private tracker accounts directly in Constellarr. Use **Browse public indexers** or **Browse private trackers** in Setup or Settings → Connections. Torrent library imports
keep the seeding payload in place, using hardlinks or copies. Public and private
torrents use separate listeners; private transfers disable DHT and peer exchange.

Use the application backup for a consistent SQLite snapshot. When moving the
installation, stop the app before copying its entire config and download directories.
Include imported library files in backups.
Earlier versions moved replaced and removed files to a `.recycle` folder in each library
root. Nothing uses those folders any more; check them and delete them to free the space.
Encrypted archives are currently unsupported.

## Verification

```sh
make check
make test-integration
```

Checks cover frontend lint/build, Go vet/tests, indexer and TLS NNTP contracts,
local torrent peers, metadata, media imports, subtitle helpers and providers,
AI response validation, permissions, migration, backup recovery, and webhooks.
Database tests create disposable SQLite files. `make media-fixture` creates a synthetic
video for the real subtitle-helper tests; CI installs and exercises these helpers.
This keeps recovery tests separate from the running application. Real-service checks use local
credentials and are deliberately outside the automated suite.
CI also exercises conversion from PostgreSQL and builds the container.

### Browser onboarding and downloads

Run `make test-e2e` with Docker Compose, Bash and the project's Node.js version.
The first run builds the production image and downloads Chromium. On a minimal
Linux host, install Chromium's system libraries with
`cd tests/e2e && npm ci && npx playwright install-deps chromium`.

The test opens Chromium against two fresh SQLite installations. It completes the
Setup guide on one and imports a library from mock Radarr, Prowlarr, SABnzbd and
Jellyfin on the other. On each installation it selects a torrent and an NZB in
the UI, checks the imported files against their SHA-256 hashes, restarts the
application, and checks the session, active torrent and queue again. The fixture
generates short videos and serves them through a BitTorrent peer and an NNTP
server. Each run uses its own Compose project, loopback port and temporary
directories, independent of the development installation.

Use `E2E_KEEP=1 make test-e2e` to leave a failed installation running. Open the
printed URL and use the generated login in that installation's `admin.txt`. Its
directory contains the SQLite database under `config/`, the media under `data/`,
and `compose.log`. Browser failures also save a screenshot, an accessibility
snapshot and a Playwright trace. Open the trace with
`tests/e2e/node_modules/.bin/playwright show-trace /path/to/trace.zip`.
Use the printed `compose down --rmi local` command to stop the retained containers.
Successful runs clean up automatically. CI runs the same command and attaches
browser failure diagnostics to the workflow run.

Add UI components from `frontend/` with `npx shadcn@latest add <component>`.

## Install on Debian or Ubuntu

The native install is the recommended way to run Constellarr on Debian 12 or newer
and Ubuntu 22.04 or newer, on amd64 or arm64; Docker below is the alternative.
Download `SHA256SUMS` and the release archive for your architecture (amd64 or arm64) from a
[release](https://github.com/IvanPopov200/Constellarr/releases), then run (substituting the archive filename you downloaded):

```sh
archive=constellarr-v0.1.0-linux-amd64.tar.gz
awk -v f="$archive" '$2 == f' SHA256SUMS | sha256sum -c - &&
tar xzf "$archive" &&
sudo "./${archive%.tar.gz}/install.sh"
```

`install.sh` installs `curl`, `par2`, `ffmpeg`, Python, and ICU from apt, creates the
`constellarr` system user, and sets up a Python environment for the subtitle tools.
It enables `constellarr.service`, which restarts on failure and starts at boot.
Open `http://127.0.0.1:8080` to create the administrator.

| Path | Contents |
| --- | --- |
| `/opt/constellarr/current` | The running release, a link into `/opt/constellarr/releases` (owned by `constellarr` for rootless in-app updates) |
| `/etc/constellarr/constellarr.env` | Settings, including `HTTP_ADDR`, `DOWNLOAD_DIR`, and the variables in `.env.example` (root-owned) |
| `/var/lib/constellarr` | The database and private configuration (mode 700) |
| `/srv/constellarr` | Downloads, the default library folders, and backups |

Set `HTTP_ADDR=:8080` to use the web interface from other devices, then run
`sudo systemctl restart constellarr`. If you set `DOWNLOAD_DIR` or library folders
outside `/srv/constellarr`, create those directories owned or writable by the
`constellarr` user.

To update a native installation, an administrator can click **Install** in
**System → Updates**. Constellarr downloads `SHA256SUMS` and the release archive
for the server's architecture, verifies the checksum, stages the release and its
subtitle tools under `/opt/constellarr/releases`, creates a pre-update rollback
backup in **Settings → Backups**, atomically swaps `/opt/constellarr/current`,
and restarts through systemd without root privileges. If the new release fails
or times out before becoming ready, `/usr/local/libexec/constellarr-update-guard`
automatically rolls `/opt/constellarr/current` back to the previous release,
restores the pre-update database offline if the failed startup changed the schema,
and records the reason (including the pre-update backup ID) in **System → Updates**.
Releases whose notes include a `### Manual step` heading skip automatic install and
show the manual steps instead. You can also update from the server command line by
creating a backup in **Settings → Backups** and running the newer release's
`install.sh`; it keeps settings and data, checks readiness before finishing, saves
the previous unit to `/etc/constellarr/constellarr.service.prev`, and keeps the
previous release in `/opt/constellarr/releases` for rollback. To roll back
manually, point `/opt/constellarr/current` at the previous release directory,
restore `/etc/constellarr/constellarr.service.prev` to
`/etc/systemd/system/constellarr.service` if it changed, run
`sudo systemctl daemon-reload && sudo systemctl restart constellarr`, and restore
your pre-upgrade backup in `/var/lib/constellarr` if the newer release changed the
database schema. Logs are in `journalctl -u constellarr`.

## Install with Docker

Each release publishes `ghcr.io/ivanpopov200/constellarr` for linux/amd64 and
linux/arm64, tagged with its version. Download `compose.yaml` from a
[release](https://github.com/IvanPopov200/Constellarr/releases) into a new directory
and run:

```sh
mkdir -p config data
(umask 077; printf 'APP_UID=%s\nAPP_GID=%s\n' "$(id -u)" "$(id -g)" > .env)
docker compose up -d --wait
```

A release's `compose.yaml` runs that release; `CONSTELLARR_VERSION` in `.env`
selects another. The other settings in `.env.example` apply as well.

To update, create a backup in **Settings → Backups**, then set the new version in
the `.env` next to `compose.yaml`, for example `CONSTELLARR_VERSION=v0.2.0` (add the
line if it isn't there), and run:

```sh
docker compose pull && docker compose up -d --wait
```

When a release is available, **System → Updates** shows the line to set and the
command for that release, and warns when a release needs a manual step first. A
`CONSTELLARR_VERSION` exported in your shell overrides `.env`, so unset it first.
Constellarr never controls Docker itself.

### Switch from a loaded image

Releases up to v0.1.0-alpha.9 were installed with `docker load`, and their
`compose.yaml` names the local `constellarr:<version>` image, which
`docker compose pull` cannot fetch. Switch once to the registry:

1. Create a backup in **Settings → Backups** and save the current configuration,
   which includes secrets from `.env`, to a private temporary file:
   `before=$(mktemp) && docker compose config > "$before"`.
2. Replace `compose.yaml` with the one attached to the new release. Keep `.env` and
   any `compose.override.yaml`; they apply unchanged. Copy over any edits you made
   to the old `compose.yaml`, such as extra volumes.
3. Compare with `docker compose config | diff "$before" -`. Check that the volumes,
   ports, and settings still match; the `image` line is expected to change. Then
   run `rm -f "$before"`.
4. Update as above with the new release's version.

For an offline installation, also download `constellarr-linux-amd64.tar.gz` and
`SHA256SUMS`, run `sha256sum --ignore-missing -c SHA256SUMS` and
`docker load -i constellarr-linux-amd64.tar.gz`, then start Compose without pulling.

## Production build

For an existing PostgreSQL installation, follow the [SQLite migration guide](docs/sqlite-migration.md)
before starting the new version. Keep the PostgreSQL volume until you have verified the conversion.

To build the image from source for a new installation, copy `.env.example` to `.env`. Set `APP_UID` and `APP_GID` to
the account that owns your media folders. Create the config and download directories
as that account. The default paths are shown below.

```sh
mkdir -p config data
chmod 700 config
docker compose up -d --build --wait
```

Compose runs one Constellarr container with persistent storage. Open
`http://127.0.0.1:8080`. HTTP is bound to localhost; torrent listeners expose TCP
and UDP ports 51413 and 51414, configurable with `TORRENT_PORT` and
`TORRENT_PRIVATE_PORT`. `make down` stops the app. Its database stays in the mounted
config directory.
Stop `make dev` before switching to `make up`; both use the same API port.

The image includes the compiled React frontend, Go API, media and subtitle
helpers, and the PostgreSQL conversion utility.
It runs unprivileged, using `APP_UID`/`APP_GID` for access to bind-mounted media.
Local development setup chooses your current user; set those IDs explicitly
when deploying onto a NAS with a different media owner. That account needs write access to
the folders inside your libraries too, or deletes and upgrades there fail. Folders made by
apps that ran as root usually need `chown`.

`make build` produces `bin/constellarr` for native deployment. Supply
provider settings and `DOWNLOAD_DIR`. Use `DATABASE_PATH` to override the default
`config/constellarr.db` location. Run it with the
native helpers on `PATH`. The fast yEnc decoder uses CGo; no Node runtime is required by the
built application. Dependency notices are in `THIRD_PARTY_NOTICES.md`.

## Layout

```text
frontend/         React, TypeScript, Vite, shadcn/ui, Tailwind
backend/          Go API, queue, migrations, indexer, Usenet, media processing
api/              Generated TypeScript types for the API's JSON bodies
scripts/          Local environment setup and development runner
compose.yaml      Single-container Constellarr distribution
```

[API types](docs/API-TYPES.md) describes the generated request and response types that
the web and phone apps check against, and how the phone app pulls them for a release.

`GET /api/v1/health` reports SQLite readiness; `GET /healthz` reports process
liveness. `GET` and `PUT /api/v1/settings` read and save the indexer and news server lists;
a `PUT` that sends back the `revision` it loaded gets HTTP 409, and saves nothing, when the lists
changed since, so a stale tab cannot drop entries saved elsewhere;
`POST /api/v1/sources/test` tests every saved source, or one submitted `indexer` or
`server` without saving it.
`/api/v1/sources`, `/releases`, and `/downloads` expose the first
workflow. `GET /api/v1/downloads` returns every unfinished job and unresolved failure plus the most recently
finished ones (`limit`, default 50, at most 200), ordered by `finishedAt`, so a failure
stays visible however many jobs finish after it. A failure is resolved by a retry, by
`POST /api/v1/downloads/{id}/cancel`, which dismisses it, or by a newer grab for the same
library item, which marks it `replaced`; `before=<finished job id>` pages further back
through finished jobs, and `protocol=usenet|torrent` (default `usenet`) selects
the queue. `PUT /api/v1/downloads/order` with `{"ids": [...]}` puts those Usenet jobs first
in the queue in that order and reports each one's place as `queuePosition`; jobs left out
follow in the order they were added, and a transfer under way gives way to a queued job
moved ahead of it, then resumes where it stopped. Each job grabbed for the library carries a `link` naming the movie,
series episodes, or album, its title, and a local artwork URL. Errors come back as
`{"error": "..."}` with one readable sentence. `/api/v1/movies`, `/movie-profiles`, `/movie-config`, and `/movie-watchlists`
expose catalog, profiles, import settings, and watchlists. `/api/v1/tv` and `/tv-config`
expose series, episode monitoring, searches, imports, and TV settings.
Completed file endpoints support HTTP range requests. Unknown API
routes return JSON errors; production browser routes use the embedded frontend.

## Constellarr Cloud

Cloud is optional. Enable it in setup or **Settings → Connections** to use TMDB
and OMDb without managing keys. An installation credential stays on the server.
Cloud receives metadata lookups, including search terms and IDs, for both
interactive searches and scheduled refreshes. The service keeps a shared cache
and counts requests for quotas and service statistics.

You can independently enable three options. All start off.

- **Cloud AI** lets viewers enable **Cloud recommendations** in Explore. The
  server derives top genres locally. The recommendation request contains only
  those genres, the media type and result count. A configured custom AI provider
  takes priority. Watch Tonight, music suggestions and subtitle translation still
  require your own provider.
- **Automatic error reporting** groups new failures into codes and counts locally.
  With Cloud AI also enabled, the server asks for troubleshooting advice by code.
  You can read suggestions and inspect the last report in Connections. Raw logs,
  titles, paths and credentials stay out of reports.
- **Usage statistics** shares the server OS, CPU architecture and current completed
  and failed download counts.

**Sync Cloud** in System Jobs retries pending changes and sends eligible reports
every five minutes. It also runs at startup. Turning Cloud off stops its use locally
and requests removal of the installation's data. If offline, the server retains
the credential to retry removal. Disconnect before switching endpoint. A different
endpoint requires fresh enrollment and cannot receive the old credential.
Restore the previous endpoint to complete any outstanding deletion there.

### Hosting and migration

Deploy the [Cloud service](https://github.com/IvanPopov200/constellarr-omdb-proxy#deployment)
before directing new clients to it. Its operator dashboard lives at `/admin/`.
Keep the administrator and upstream provider secrets on that service. See its
[data handling guide](https://github.com/IvanPopov200/constellarr-omdb-proxy#data-handling)
for deletion, retention and shared caches.

Set `CONSTELLARR_CLOUD_URL` to the service's public HTTPS address and restart
Constellarr. Loopback HTTP works for local testing. The existing `OMDB_PROXY_URL`
build argument and release repository variable provide the default address.
Without an address setup skips the offer. Upgrades keep previous metadata settings
without enrolling in AI, diagnostics or analytics. Select **Use my own providers**
in Connections to stop using the previous shared proxy.

Personal TMDB and OMDb keys work directly. A custom metadata proxy can still be
set in Connections or through `OMDB_URL` before first startup. Leave the key
empty for a tokenless proxy. These providers work independently of Cloud.

## License

Constellarr is licensed under the [GNU Affero General Public License, version 3](LICENSE).
Bundled third-party components keep their own licenses, listed in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

Issues and pull requests are welcome. By contributing, you agree to release your
changes under the same license.
