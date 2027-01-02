# Operations, monitoring, and backups

The operations service owns Prometheus metrics, structured events, alert rules with
history, and managed database backups with a guarded restore path. It is implemented
in `backend/internal/operations` and stores its state in the `operations_*` tables
of the SQLite schema that `downloads.Migrate` applies.

## Wiring

```go
ops, err := operations.New(ctx, pool, operations.Options{
    DataDir:     downloadDirectory,        // defaults to DOWNLOAD_DIR
    Quiesce:     workers.Pause,            // required for live restores
    Resume:      workers.Resume,           // must make services reconnect or restart
    AllowLiveRestore: true,                // explicit opt-in for replacing the live database
    AutoRestart:      true,                // Resume restarts or reconnects services itself
    DownloadSpace:    manager.SpaceStatus, // download-folder usage and any wait for disk space
})
ops.Start(ctx)                             // collection, alerts, webhooks, schedule
ops.Register(mux)                          // /metrics and /api/v1/operations/*
handler := ops.WrapHTTP(mux)               // HTTP request metrics for the whole server
```

The migration ships with the downloads migration set and is applied by the existing
runner, so `downloads.New` (or an equivalent migration step) must run before
`operations.New`. Startup logs `database schema ready` with the schema version and the
migrations that run applied (`applied=[]` when the database was already current).
`operations.New` fails with a clear message when the schema is
missing. `Start` is optional for tests but required for collection, alert evaluation,
webhook delivery, and scheduled backups.

## Permissions

The API security layer (`backend/internal/auth`) protects every route. The operations
routes map to:

- `monitoring.read` (GET only) — `/metrics`, `GET /api/v1/operations/status`, `events`,
  `alerts`, `alerts/config`, and `alerts/history`. A scoped API token with
  `monitoring.read` can scrape `/metrics` with `Authorization: Bearer ...`.
- `settings.write` (write only) — `PUT /api/v1/operations/alerts/config` (rules and
  webhook settings).
- `backups.manage` (read and write) — every `/api/v1/operations/backups*` route,
  including listing, detail, download, import, deletion, schedule changes, and restores.
  Backups contain the settings table with stored credentials, so these routes are
  administrative even for reads.
- Administrator cookie session (`admin` role with `backups.manage` and `users.manage`) —
  `POST /api/v1/operations/updates/install` triggers an in-app native Linux self-update.

The metrics handler itself performs no authentication; the security layer in front of it
does.

## Metrics

`GET /metrics` serves the Prometheus text exposition format:

- Go runtime (`go_*`) and process metrics (`process_*`), including CPU, resident
  memory, and open file descriptors.
- Database pool and health: `constellarr_db_pool_connections{state="total|idle|acquired|max"}`
  (from `database/sql` statistics; `max` is 0 when unlimited),
  `constellarr_db_pool_acquire_empty_total` (acquisitions that waited),
  `constellarr_db_pool_acquire_wait_seconds_total`, and `constellarr_db_up`. The pgx-only
  series `state="constructing"`, `constellarr_db_pool_acquires_total`,
  `constellarr_db_pool_new_connections_total`, and
  `constellarr_db_pool_acquire_duration_seconds_total` were removed with PostgreSQL.
- Transfers: `constellarr_downloads{state}` (Usenet rows only: queued, paused,
  downloading, verifying, repairing, extracting, completed, failed),
  `constellarr_download_bytes_done{state}`, `constellarr_download_bytes_total{state}`,
  `constellarr_jobs_queued`, `constellarr_jobs_active`.
- Torrents: `constellarr_torrents{state}` (queued, metadata, checking, downloading,
  seeding, paused, completed, failed), `constellarr_torrent_bytes_done{state}`,
  `constellarr_torrent_bytes_total{state}`, `constellarr_torrents_queued`,
  `constellarr_torrents_active`, `constellarr_torrents_seeding`. Torrent shadow rows in
  the `downloads` table are excluded from the download gauges, and Usenet rows are
  excluded from the torrent gauges, so nothing is counted twice.
- Failures: `constellarr_download_failures_total`, `constellarr_import_errors_total`,
  `constellarr_provider_failures_total` (durable event counts).
- Catalog and storage: `constellarr_library_items{kind="movies|series|episodes|artists|albums|tracks"}`,
  `constellarr_storage_free_bytes{volume="data"}`, `constellarr_storage_total_bytes{volume="data"}`
  (last known values survive a failed filesystem probe).
- Alerts and backups: `constellarr_alerts_firing`,
  `constellarr_backup_last_success_timestamp_seconds`.
- HTTP requests through `WrapHTTP`: `constellarr_http_requests_total{method,code}`,
  `constellarr_http_request_duration_seconds{method}` histogram,
  `constellarr_http_in_flight_requests`.

Labels are bounded: states, methods, status codes, and fixed kind values only. Titles,
paths, hosts, and user input never appear in labels or metric help text.

## Events and alerts

`operations_events` is the structured log for download failures, import errors, provider
failures, alerts, backup and restore activity, and webhook failures. Other packages can
record failures directly:

```go
ops.RecordImportError(ctx, "movies", message)
ops.RecordProviderFailure(ctx, "nzbfinder", message)
ops.RecordEvent(ctx, operations.Event{Kind: operations.KindImportError, ...})
```

Failed downloads are detected by polling the `downloads` table, and each job produces
exactly one `download_failed` event; torrent shadow rows in that table are attributed
to `source=torrents`. Media import failures are detected the same way from
`movie_history` and `tv_history` (`type = 'import-failed'`) and from `music_history`
(`type = 'error'` with an `Import failed:` message), with references namespaced per
source so every failure is stored once.

Other packages report failures through the exported hooks:

- `operations.ReportProvider(name, err)` after every indexer, OMDb, TVmaze,
  MusicBrainz, and OpenSubtitles call. A failure is recorded with the running service as a
  `provider_failure` with `source` set to the indexer or provider name, and the provider
  is listed under `providers` in `/api/v1/operations/status` (and in System Health's
  header) until a call to it succeeds. Cancelled calls, titles a provider does not have,
  and calls skipped while an indexer backs off or OMDb's daily quota is paused are not
  failures, so a paused provider stays listed until it answers again; the same failure
  from one provider is recorded at most once a minute. The list lives in memory and
  starts empty after a restart.
- `ops.RecordRequestFailure(ctx, message)` from request approval and delivery failures
  in the requests service; it is recorded as a provider failure with `source=requests`
  and feeds the `provider_failures` rule.
- `ops.RecordImportError(ctx, source, message)` for import failures that are not
  written to a library history table.

Alert rules (persisted in `operations_alert_rules`, state in `operations_alert_state`,
transitions in `operations_alert_events`):

| Rule | Default | Fires when |
| --- | --- | --- |
| `filesystem_low_space` | 10 GiB or 10% free | Free space below either threshold, or downloads paused for disk space |
| `provider_failures` | 3 in 60 minutes | More provider failures than the threshold in the window |
| `download_import_failures` | 3 in 60 minutes | More download/import failures than the threshold |
| `job_stuck` | 120 minutes | Any active job has not progressed for the configured time |
| `db_health` | 2 checks | Consecutive pool health checks fail |

Rules, severities, and webhook settings are read from `GET /api/v1/operations/alerts/config`
and updated with `PUT` on the same route. Active rules are listed by
`GET /api/v1/operations/alerts`, transitions by `GET /api/v1/operations/alerts/history`.

Webhook notifications are optional (URL, secret header, timeout, minimum interval,
recovery switch). One JSON message is sent per transition, repeated notifications are
suppressed for the configured interval, and recovery messages follow the switch.
Delivery failures are logged and recorded without the URL, the secret, or response
bodies.

## Client event stream

`GET /api/v1/events` answers `text/event-stream` to any signed-in cookie session or
bearer token and stays open, so the web app and phone app refetch only what changed
instead of polling. A comment line arrives at least every 20 seconds to keep proxies
from closing an idle stream; a reverse proxy must not buffer the response (the stream
sends `X-Accel-Buffering: no` for nginx).

Each event names a topic and carries only ids, never titles, paths, or secrets:

| Event | Data | Needs |
| --- | --- | --- |
| `downloads`, `torrents` | `{"id"}` of the changed job, or `{}` for the whole queue | `downloads.read` |
| `movies`, `tv`, `music` | `{"id"}` of the movie, series, or album or artist | `library.read` |
| `recommendations` | `{}` when this viewer’s Explore or Music picks finish refreshing, including unsuccessful background refreshes | `library.read` for the owning user |
| `subtitles` | `{"id"}` of the subtitle job or video | `subtitles.read` |
| `requests` | `{"id"}` of the request | `requests.read` |
| `alerts` | `{"id"}` of the alert transition | `monitoring.read` |
| `updates` | `{"stage", "targetVersion", "fromVersion", "backupId", "message"}` for in-app native update progress | `monitoring.read` |
| `progress` | `{"topic", "id", "state", "percent", "bytesPerSecond", "remainingSeconds"}`; torrents add `"uploadBytesPerSecond", "uploaded", "peers", "seeds", "seedingSeconds"`; Usenet downloads add `"step"` (`checking`, `joining`, `verifying`, `repairing`, `extracting`, or `importing`) and `"stepPercent"` while they work on something other than fetching | `downloads.read` |
| `resync` | `{}` | — |
| `account` | `{}` | — |
| `signed-out` | `{}` | — |

An event is a hint to refetch that list or item. Services publish one after every state
change they store, and any successful API write publishes its own topic and item, so a
change made from one client reaches the others. A library acquisition change also publishes
its job's `downloads` or `torrents` event, since the job's `link.import` follows it. A change
to the effective transfer policy (`GET /api/v1/downloads/policy`: paused, reason, limit, or
disk-space hold), whether from a request, a schedule window, or the disk hold, publishes one
`downloads` event without an id. Active Usenet and torrent transfers send `progress` at most
once a second per transfer; the newest update is held until the second ends and is dropped
once the transfer changes state. A seeding torrent sends `progress` at most every 5 seconds,
and only when its upload or connected peers and seeds change, so idle seeds stay quiet;
per-file progress stays on `GET /api/v1/torrents/{id}`.

A connection receives only the topics its account or token may read. It rechecks its
credential every 5 seconds. When the account's roles or effective permissions changed,
granted or removed, it sends `account` and filters later events by the new permissions;
clients should read `GET /api/v1/auth/me` again. Once the session or token is revoked,
deactivated, or expired, it sends a final `signed-out` and closes. A recheck that cannot
read the credential keeps the stream open with its last permissions. Each connection has a 64-event buffer; a client
that falls behind gets a single `resync` and should refetch everything it shows. Streams
close when the server shuts down or a restore begins, and clients reconnect.

The web app keeps one stream for all pages. The download and torrent queues refetch on
their topic and on `resync`, apply `progress` in place, and fall back to their previous
polling whenever the stream is not open.

## Backups

Backups live under `<DataDir>/backups/<id>/` (independent of media roots) as
`manifest.json`, `database.dump`, and `files.tar` (configuration files from the data
directory; media, downloads, posters, and probes are excluded). All files are `0600` and
directories `0700`. Since format version 2, `database.dump` is a complete SQLite database
file; the entry keeps its name so archive handling is unchanged.

The manifest records the format version, the database schema version, the database
file SHA-256, the creation time, the origin (`manual`, `scheduled`, `rollback`, `imported`),
the SQLite library version, and the included and excluded data lists shown in the interface.

- `GET /api/v1/operations/backups` — list (manifest read only, so rows show origin and
  size; checksums are re-verified by the detail route and the restore preview).
- `POST /api/v1/operations/backups` — create now. `VACUUM INTO` writes a consistent,
  compacted snapshot while the server keeps running; the copy is switched to rollback
  journal mode (so later read-only checks never change its bytes), passes
  `PRAGMA integrity_check`, `PRAGMA foreign_key_check`, and the expected-table and
  schema-version checks, and only then is hashed and stored.
- `GET /api/v1/operations/backups/{id}` — detail with both checksums re-verified.
- `GET /api/v1/operations/backups/{id}/download` — tar stream of the three entries.
- `DELETE /api/v1/operations/backups/{id}` — remove one backup.
- `POST /api/v1/operations/backups/import` — upload a tar, tar.gz, or zip archive as
  JSON base64 (up to 64 MB decoded) or a raw request stream. Entry names, duplicates,
  symlinks, path escapes, compression ratios, per-entry and total sizes, manifest
  version, schema version, checksums, and the database file (integrity, references,
  expected tables, schema version) are validated before the archive is stored. The
  stored manifest is relabelled with origin `imported`, whatever origin the archive had.
- `GET|PUT /api/v1/operations/backups/config` — schedule (enabled, interval hours) and
  retention (backup count). Retention prunes the oldest scheduled and manual SQLite
  backups. PostgreSQL backups, rollback copies and imported archives stay available
  until an administrator deletes them.

Backups made by the PostgreSQL releases (format version 1, a custom-format `pg_dump`)
still list and download, so nothing already on disk is lost, but they cannot be imported
or restored: preview reports them as incompatible and restore refuses them. Convert one
with `constellarr-migrate` as described in [sqlite-migration.md](sqlite-migration.md).

No external client tools are needed, and no connection string exists to leak.

List routes answer with one named envelope (`{"backups": []}`, `{"events": []}`), and the
interface unwraps it strictly by name (`frontend/src/lib/operations-envelope.ts`), so a
contract drift raises a visible error instead of silently rendering zero rows. Both sides
are pinned by tests: `TestListRouteEnvelopes` for the JSON shape and
`node --test frontend/src/lib/operations-envelope.test.ts` for the unwrap.

## Restore model

`POST /api/v1/operations/backups/{id}/restore` takes `{"preview": true}` for a plan or
`{"confirm": "<backup id>"}` for execution. The identifier must be typed exactly; a
mismatch is rejected.

A restore is full administration: the API security layer requires `backups.manage` and
`users.manage` in a cookie session (scoped API tokens are refused), because a restore
replaces accounts, sessions, API tokens, and stored provider credentials, and because a
database file carries its own schema, including triggers and views. The interface mirrors
that gate with `useAuth().can('backups.manage') && can('users.manage')`, disables the
restore actions without both permissions, and names the trusted-instance warning in the
confirmation: a backup must come from an instance the operator trusts. The checksum,
manifest, archive, and SQLite checks are integrity and sanity checks, not a security
boundary against a crafted archive.

A live restore refuses to run unless the server configured both a `Quiesce` callback and
`AllowLiveRestore`. Admission happens before any blocking lock, so simultaneous restore
requests are refused with `409` immediately instead of queueing a second restore. The
sequence is:

1. Admit one restore (`maintenance` flag) and reject further requests.
2. Take the exclusive cross-process maintenance lock, a `flock` on
   `<database>.maintenance.lock` beside the SQLite file.
3. Refuse PostgreSQL-format backups, then re-verify checksums, the schema version, the
   expected tables, and referential integrity of the backup file.
4. Call `Quiesce` so every automation worker stops writing.
5. Create a rollback backup of the current database (`origin=rollback`).
6. Copy the backup file beside the live database and re-check the staged copy, including
   `PRAGMA integrity_check` (`DisableRestoreVerification` skips only the integrity check).
7. Replace the live database page by page with SQLite's online backup API from the staged
   copy. The copy runs as one write transaction on the live file: other connections keep
   reading the old data until it commits, and any failure leaves the previous state in
   place. Identifier sequences, indexes, and triggers come from the backup unchanged.
8. Reload operations configuration, record a `restore` event, call `Resume`, and
   respond with `restartRequired: true`, `autoRestart`, the rollback backup identifier,
   and notes. A backup with an older schema version is brought up to date by the
   migrations when services restart.

`Resume` must make services reconnect and reload caches, or
trigger a process restart. Set `Options.AutoRestart` when `Resume` restarts or
reconnects services by itself; the restore preview and result then report
`autoRestart: true` and the interface waits for the server to come back, refreshes the
session, and reloads data instead of telling an operator to restart manually. The
response still reports `restartRequired: true` so no client keeps stale pool or schema
assumptions. During the restore the operations collector pauses, and no request-supplied
path or SQL is ever used: the target is the open database file, and the backup directory
is resolved from the managed backup root with strictly validated identifiers.

Backup creation, import, and restore requests lift the server's global read and write
deadlines through `http.ResponseController` for the duration of `BackupTimeout` or
`RestoreTimeout`, and the interface uses matching request timeouts, so long copies are
not cut off by the default HTTP timeouts.

All application settings live in the restored database. Extra configuration files in
`files.tar` remain available in the downloaded archive for manual recovery; live restore
does not overwrite files in the data directory.

## Interface

- `#system` mounts `OperationsPage` (title "System"): status, queues, library and
  failure counters, metrics pointer, recent events, and `AlertsPanel`.
- `#backups` mounts `BackupPanel`: schedule, list, create, download, import, delete, and
  the guarded restore dialog (preview, typed confirmation, included/excluded data,
  rollback copy, trusted-instance warning, automatic reconnect).
- `AlertsPanel` reads active alerts and history with `monitoring.read`. It only calls
  `/api/v1/operations/alerts/config` when the session has `settings.read`, and the rule
  and webhook editors plus the save action require `settings.write`; without those
  permissions it renders a read-only view instead of triggering `403` responses.
- Every backup route, including reads and downloads, requires `backups.manage`;
  restoring additionally requires `users.manage` in a cookie session, and `BackupPanel`
  disables and explains the restore actions when either permission is missing.

## Updates

`watchUpdates` checks GitHub releases every six hours; **Check now** checks at once.
The Updates tab follows the stable or nightly channel and reports `install`, stamped at
build time into `operations.Install`: `docker` for images built by the release workflow,
`native` for release archives, and `source` for anything else. Only release builds
compare versions; a source build's `git describe` version does not order against
releases, so it always shows how to update from source instead. Docker installs see
the release notes link, a backup button, the `CONSTELLARR_VERSION` line to set in `.env`
for the shown release, and the pull and restart command; Constellarr has no Docker
socket access and never updates Docker containers itself.

On native Linux installs (`install == "native"`), an administrator can install the
checked release directly from **System → Updates** via
`POST /api/v1/operations/updates/install` (requiring an administrator cookie session).
Only checked releases on the active channel are accepted (never user-supplied URLs),
concurrent installs return `409`, and releases with a manual step refuse automatic
install on both the backend and UI. Progress (`downloading`, `verifying`, `unpacking`,
`backing_up`, `switching`, `restarting`, `completed`, `failed`) is reported in
`GET /api/v1/operations/updates` (`installStatus`) and streamed live over the `updates`
topic on `GET /api/v1/events`.

The self-update runs completely rootless as the `constellarr` user, which owns only
`/opt/constellarr` (while `/etc/constellarr`, `/usr/local/libexec/constellarr-update-guard`,
and the systemd unit stay root-owned):
Constellarr downloads `SHA256SUMS` and `constellarr-<version>-linux-<arch>.tar.gz` from
trusted HTTPS release hosts, verifies the SHA-256 digest, safely unpacks into a fresh
release folder under `/opt/constellarr/releases` (rejecting links and path escapes),
validates `bin/constellarr -version` against the exact target version,
prepares `subtitle-tools` cleanly in a fresh venv, creates a pre-update `rollback` backup,
writes `.pending-update` and `.update-handoff`, atomically swaps
`/opt/constellarr/current`, and exits with status `75` so systemd restarts into the new
binary (`Type=notify`, `TimeoutStartSec=90`, `RestartForceExitStatus=75`, `SuccessExitStatus=75`).
Once the new process has SQLite ready, its HTTP listener bound, and `ConfirmNativeUpdate`
confirms the running version matches `target_version`, it clears `.pending-update`, prunes
releases older than current + 1 previous, and notifies systemd `READY=1`. If the new binary
crashes or times out before becoming ready, `ExecStopPost=/usr/local/libexec/constellarr-update-guard`
automatically restores `/opt/constellarr/current` to the previous release, removes the broken
release folder, restores the pre-update database offline if the failed startup migrated its
schema, records `.last-update-error` (including the pre-update backup ID), and lets systemd
restart the previous version cleanly. Manual CLI commands remain available as a fallback.

A release whose notes contain a Markdown heading of any level that starts with
"Manual step" (for example `### Manual step before updating`) is flagged. Other
headings, such as "Upgrade from alpha.8", are not. Every flagged release newer than the
running version, up to the newest on the channel, is listed above the commands, so
skipping several releases still surfaces each step. A release build follows GitHub's
release pages until it sees the running version's tag, for at most ten pages; a source
build reads the first page only. Checks run every six hours or on demand, well within
GitHub's 60 unauthenticated requests an hour; a rate-limited answer pauses checks until
the limit resets.

A `v*` tag builds linux/amd64 and linux/arm64 and pushes the image by digest only. The
workflow tests that digest from a fresh Compose installation while signed out of the
registry, then tags it with the version and attaches `compose.yaml` (which defaults
to that version), the amd64 image archive for offline installs, and `SHA256SUMS` to
the release draft. Runs for the same tag queue, the tag is written only while the
registry reports it missing, and any other registry error fails the run, so a version
tag only ever names one tested image; re-running the workflow reuses it. There are no
moving `latest` or `nightly` tags: the Updates tab channels choose which release to
offer, and updating sets that release's version in `.env`.
The first push creates the GHCR package as private; make it public in its package
settings and re-run the workflow, since the signed-out smoke test cannot pull it before then.

## Configuration notes

- The embedded frontend needs no compressing proxy: text assets are gzipped once at
  startup and sent to clients that accept gzip. Hashed `assets/*` files are cached for a
  year as immutable, `index.html` is `no-cache`, other public files for a week, and every
  file carries a content ETag so revalidation answers 304.

- `Options.DataDir` defaults to `DOWNLOAD_DIR`; backups are created under
  `<DataDir>/backups` and never inside media roots.
- `Options.AutoRestart` reports that `Resume` restarts services; the main server wires
  it together with `AllowLiveRestore` and the `Quiesce`/`Resume` pair.
- `Options.MonitorInterval` defaults to 15 seconds, `BackupTimeout` and `RestoreTimeout`
  to 30 minutes and bound both the database copy and the extended HTTP deadlines.
- Webhook URLs must be absolute HTTP(S) URLs without embedded credentials; the secret
  is write-only in API responses (`secretConfigured` only) and is stored in the
  `operations_config` table. Redirects are followed only within the configured origin,
  so the secret header can never reach another host (`CheckRedirect` is installed on the
  client the service builds, including when `Options.HTTPClient` is supplied).
- The webhook client uses a finite timeout, reads at most 4 KB of the response, and
  never logs response bodies.

## Verification

- `go test ./internal/operations/` covers archive validation (path escapes, symlinks,
  duplicate and unknown entries, corruption, tar/zip/gzip bombs), manifest validation,
  checksum tampering, alert evaluation and transitions, webhook payload/secret/rate
  limit/recovery handling, webhook redirect refusal across origins, metrics exposition
  and label bounds, the list-route JSON envelopes, API validation, backup
  creation/import/deletion, retention, scheduled backups, media import failure events,
  Usenet/torrent metric separation, concurrent restore admission, canceled restore
  requests, HTTP deadline extension, refusal of PostgreSQL-format backups, and a full
  snapshot-and-restore round trip. Every test uses its own temporary SQLite file.
- `frontend`: `npm run lint` and `npm run build` cover `OperationsPage`, `AlertsPanel`,
  and `BackupPanel`; `node --test src/lib/operations-envelope.test.ts` runs the list
  envelope regression against the shapes the Go handlers send.
