# Torrent downloads

Constellarr ships a built-in BitTorrent engine (`backend/internal/torrents`, built on
`github.com/anacrolix/torrent`). No qBittorrent, Transmission or rTorrent installation is
required. Jobs, settings, resume state and indexer sources live in SQLite; payloads stay
on disk under the download directory.

## Indexer catalog and tracker authentication

In the Setup guide or **Settings → Connections**, choose **Browse public indexers**. Internet Archive, Nyaa.si, and The Pirate Bay can be added directly without an API key. The Pirate Bay adapter searches APIBay and uses public peer discovery to download magnet results. For other entries, use the per-indexer Torznab feed from your Prowlarr instance.

The public indexer picker uses Prowlarr's versioned [Cardigann catalog](https://indexers.prowlarr.com/master/12). The list describes trackers and their capabilities. A built-in adapter or a configured Torznab feed performs the actual searches and retrieves the torrent. An existing Prowlarr installation can expose a feed for a tracker it already authenticates to.

Choose **Browse private trackers** to connect an existing tracker account. Select the tracker, enter the credentials requested by its form, then choose **Test and save**. The Constellarr image includes the Prowlarr worker that interprets the tracker definition, submits credentials, and maintains its session. The account must already have access to the tracker. Use **Reconnect** on the saved source to replace expired credentials. Trackers requiring an interactive login challenge can still use a Torznab feed from a configured external indexer manager.

The worker fetches tracker definitions on first use and keeps them under the application data directory. Native development builds can point `PROWLARR_BINARY` at the matching Prowlarr executable and require `openssl` on PATH. The worker runs on loopback. Private tracker credentials and sessions live in `.tracker-worker` under the application data directory. Keep this directory with the Constellarr database when moving servers. For a cold backup, stop the app before copying its data directory so the worker's SQLite files are consistent. A restore from the built-in database backup alone requires reconnecting private trackers on a fresh machine.

## Wiring contract

```go
service, err := torrents.New(ctx, pool, torrents.Options{Directory: downloadDir, Policy: manager.Policy()})
service.Start(ctx)          // starts the coordinator and engine clients
defer service.Close()       // flushes resume state and drops torrents
service.Register(mux)       // adds the routes below under /api/v1
```

Construct the downloads manager first so the shared SQLite schema exists before
the torrent service starts.
`Options.Testing` binds the engine to loopback and disables DHT, trackers and PEX; tests and
local fixtures use it, production does not.

## API

All responses are JSON; errors use `{"error": string}`. Secrets (magnet URIs, torrent
metadata, piece bitmaps and indexer API keys) are never returned.

- `GET /api/v1/torrents?limit=` – queue with live transfer state, on the `/downloads` contract:
  every unfinished torrent, finished ones whose extraction or library import is still pending,
  and failures whose library item was not grabbed again, plus the `limit` latest finished
  ones (default 25, at most 200). A torrent the library grabbed carries
  `link`, the same `{mediaType, libraryId, title, artist, year, poster, episodes, import}`
  as a download; torrents added by hand have none.
- `POST /api/v1/torrents` – add by `{magnet}`, `{torrent: <base64>, filename}`, or
  `{sourceId, resultId}` from a search result.
- `GET /api/v1/torrents/{id}` – `{job, peers}` including files, `link`, and peer connections.
- `POST /api/v1/torrents/{id}/pause|resume|cancel|recheck` – transfer control; recheck clears
  verified pieces and rehashes the data on disk before resuming.
- `PUT /api/v1/torrents/{id}/limits` – `{seedRatioLimit, seedTimeLimitMinutes}`; an omitted
  limit stays as it is, and `null` makes that limit follow the torrent's source and then the
  defaults again.
- `DELETE /api/v1/torrents/{id}?files=true` – keeps files by default.
- `GET /api/v1/torrents/{id}/file?name=` – payload file, or an extracted file once
  preparation finished.
- `GET /api/v1/torrents/search?q=&source=` – search results from the selected torrent sources.
- `GET /api/v1/torrent-sources/catalog` – public torrent indexer metadata, including categories and whether a built-in adapter is available.
- `GET /api/v1/torrent-sources/private-catalog` lists the supported private and semi-private trackers.
- `GET /api/v1/torrent-sources/private-catalog/{definition}` returns the configuration form. Send `POST` to `/api/v1/torrent-sources/private-catalog/{definition}/connect` with `{"fields": {...}}` to authenticate and save or reconnect a tracker.
- `GET|POST /api/v1/torrent-sources`, `PUT|DELETE /api/v1/torrent-sources/{id}`,
  `POST /api/v1/torrent-sources/{id}/test` – Torznab source configuration:
  `{name, url, apiKey, categories, enabled, minSeeders, seedRatioLimit, seedTimeLimitMinutes}`.
  For a built-in source, send `definitionId` (`internetarchive`, `nyaasi`, or `thepiratebay`) and omit the API key and URL.
  On update an empty `apiKey` and omitted `minSeeders` or seed limits keep the stored values;
  `null` clears a seed limit override. Sources report their RSS health as `rssCheckedAt`,
  `rssRetryAt` and `rssError`.
- `GET|PUT /api/v1/torrents/settings` – engine settings, including
  `privateSeedRatioLimit` and `privateSeedTimeLimitMinutes`; omitting them keeps the stored values.
- `GET /api/v1/torrents/health` – engine state for dashboards and health checks.

## Seeding, limits and resume

A download becomes `seeding` once its pieces are complete and `completed` when its seed rule
is met; the files stay on disk. The ratio is uploaded bytes over the torrent size and the
seed time counts only time spent seeding, not paused. Both survive restarts: the upload total
and seed time are saved with the job, and transfers or seeding interrupted by a restart start
again on their own. Seeding resumes as `seeding`, trusting its verified pieces, so imports keep
treating it as complete; a seeding torrent never downloads again, even if its files were
removed from disk. Seeding torrents do not count toward the active-torrent limit, so a long
private seed never keeps new downloads queued.

- Public torrents stop as soon as either limit is reached (`seedRatioLimit` and
  `seedTimeLimitMinutes`, default ratio 1 and no time limit). `0` disables that limit;
  both `0` stops seeding when the download completes.
- Private torrents (flagged private by the feed, the torrent file, Transmission, or their
  metadata) seed until **both** limits are reached: `privateSeedRatioLimit` and
  `privateSeedTimeLimitMinutes`, default ratio 1.0 and 14 days. A fast ratio never ends a
  private torrent early, and the public limits never apply to it. `0` means that limit is
  already met.
- A Torznab source can override the ratio, the seed time, or both for the torrents it
  supplies, and a torrent can carry its own limits. The most specific value wins for each
  limit: torrent, then source, then the default for its privacy. Jobs report the effective
  `seedRatioLimit`, `seedTimeLimitMinutes`, `seedRule` (`both` or `either`), and where each
  limit comes from as `seedRatioFrom` and `seedTimeFrom` (`torrent`, `source` or `default`),
  so changing a default applies to every job that follows it.

When upgrading, every private torrent drops the limits earlier versions copied into it and
follows the private rule; torrents whose metadata is private but were not flagged yet are
flagged first. Public torrents whose limits still match the public defaults follow them; other
public torrents keep their limits. Seed time recorded before the upgrade only counts once it
was saved, so a torrent seeding during the upgrade starts its seed time again (the safe
direction for private trackers).

Pause keeps the torrent attached but disallows transfers. Verified pieces are
persisted per job (`piece_bits`), so a restarted engine resumes without rehashing and a
recheck re-verifies data that was changed outside Constellarr.

## Automatic grabs

Torznab sources join the indexer RSS poll that movie and TV automation already run: each
poll asks every enabled source for its recent releases (a search without a query), and the
results are matched and grabbed exactly like Newznab RSS items. A poll reuses the feed for 10
minutes so movie and TV automation share one request. A failing source backs off on its own,
from 15 minutes doubling up to 6 hours, or for as long as a `Retry-After` header asks (up to a
day); other sources keep polling. A source that answered HTTP 429 is also left out of
automatic movie, TV and music searches until its backoff ends; manual searches still reach it.
A Torznab error document (sent by many indexers with HTTP 200) is reported with its
description. The backoff is stored with the source, so a restart does not hammer a
rate-limited indexer, and saving a source leaves it alone. A poll in which every source failed
is not reused.

Each source has a minimum seeder count (default 1). RSS results and the searches behind
movie, TV and music acquisition drop releases with fewer seeders; results whose feed carries
no seeder count are kept. The Torrents page search shows every result so people can judge
for themselves.

Cancel keeps the job, downloaded files, and verified pieces, and stops it until explicitly
resumed. Global download holds keep unfinished torrents queued while completed torrents
can keep seeding. Individual pauses and cancellations survive global resume and restarts.

DHT, PEX, the listening port, upload cap (shared by public and private torrents), active-download
count and the public and private seed limits are stored in `torrent_settings`. The platform download cap and weekly schedule are shared
with Usenet through **Speed & schedule**. Upload limits and active-download count apply immediately; a
listening port, DHT or PEX change is reported with `restartRequired: true` and applies the
next time the engine starts. Private torrents run on a dedicated client without DHT or PEX
and listen on the next port after the configured one.

## Safety

- Torrent file paths are validated on add: absolute paths, `..`, backslashes, control
  characters, duplicate names and case-insensitive collisions are rejected, and the job
  fails before anything is written. Symlinked job directories are refused.
- Payloads are stored per info hash below `<download-dir>/torrents/<infohash>/`; deleting a
  job only ever removes that directory, and only when `files=true`.
- Imports use the shared library pipeline. `ImportMode()` returns `hardlink`, so library
  imports never move files that are still seeding; `CompletedJobs`, `DownloadJob`,
  `OutputDirectory` and `OpenFile` expose finished torrents in the same shape as Usenet
  downloads for the movie, TV and music importers.
- Torznab result identifiers are opaque server-side handles. Download URLs and API keys
  stay on the server, are redacted from errors, and source fetches have bounded size and
  timeouts. A source API key is only attached to requests for the indexer's own origin
  (scheme, host and port, allowing an HTTP to HTTPS upgrade); download links on another
  host and cross-origin redirects are fetched without it, and a redirect that would carry
  the parameter to another origin has it stripped.
- Feed magnets keep their original tracker list (including private-tracker passkeys) in the
  server-side result cache only. The search response exposes at most a tracker-free magnet
  for public results and no magnet for results the feed marks private, so passkeys never
  reach the browser or an error message.
- Magnets that carry trackers resolve their metadata on the client without DHT or PEX, so
  private swarms never announce their info hash early. A result the feed marks private is
  pinned to that client from the first attach, before and after its metadata arrives, even
  when the metadata carries no private flag. A magnet
  without trackers uses the public client for DHT discovery, which keeps pasted trackerless
  magnets working as a public choice; a private result without a tracker cannot reach its
  swarm and is refused with a message to supply the torrent file instead. Torrents whose
  metadata arrives as private stay on the dedicated private client.

## Archive downloads

A completed payload that only contains RAR or ZIP archives is extracted through the shared
media pipeline (`internal/media`, the same code Usenet downloads use) into
`<download-dir>/torrents/processed/<infohash>/`, leaving the seeding payload untouched; the
importers then read the extracted directory. Payloads that already contain playable media
are imported in place, so large loose files are never duplicated. Extraction runs on a
single bounded background worker outside request handlers and its state
(`pending`, `running`, `completed`, `failed`, `skipped`) is stored per job in
`torrent_processing`; interrupted extractions resume after a restart and a failed one is
retried through the existing resume/retry route. Until preparation completes the downloads
bridge reports `extracting` (and `failed` with the reason if extraction fails), so the
movie, TV and music importers never read a half-prepared directory. `GET .../torrents/{id}`
exposes the state as `processing` for the UI.

## Permissions and UI

The Torrents page mirrors the API permissions: `downloads.read` shows the queue, details and
search; `downloads.write` enables adding, pause, resume, cancel, recheck, retry, limits and delete;
`settings.read` shows engine settings and Torznab sources; `settings.write` changes them. A
role without a permission never issues the matching request, so a read-only viewer sees
values instead of errors. Engine health (`GET /api/v1/torrents/health`) is registered by the
auth layer under `downloads.read`, so the health line is shown to roles that can read the
queue.

## Operations

Docker exposes the BitTorrent listening port (TCP and UDP, default 51413) in addition to the
HTTP port, and reuses the existing download volume. Archive extraction needs free space for
the extracted media next to the seeding payload (the original archives are kept) and uses the
bundled `par2` helper when a payload ships PAR2 data; payloads without PAR2 verify and
extract without it. Integration tests use a fresh SQLite file for each installation. Constellarr only
supports BitTorrent v1 magnets. Trackers on a user's own network are allowed for Torznab
sources, so a LAN Prowlarr or indexer works without exposing the API. The engine depends on
`github.com/anacrolix/torrent` and its DHT package, both MPL-2.0 (not AGPL); they are linked
into the binary, so third-party notices must retain the MPL text.
