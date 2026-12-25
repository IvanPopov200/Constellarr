# Access control

Accounts, sessions, scoped API tokens, roles, permissions, and the audit trail
live in `backend/internal/auth`. The service validates credentials, resolves the
actor for every API request, and enforces a central route permission map before
handlers run.

## Wiring

The auth tables come from the shared migration chain, so the downloads manager
must be created first. `auth.New` verifies the schema and fails with a clear
error when the migration has not run:

```go
manager, err := downloads.New(ctx, pool, settings)  // applies the shared SQLite migrations
if err != nil { return err }
access, err := auth.New(ctx, pool)                  // verifies tables, seeds built-in roles
if err != nil { return err }
access.Register(mux)                                // /api/v1/auth/*, users, roles, audit
access.Start(ctx)                                   // optional: hourly cleanup
defer access.Close()
handler := access.Middleware(mux)                   // protects /api/* and /metrics
```

The shared SQLite migrations define the auth tables. The auth package reapplies
built-in role grants at every start.

`Middleware` passes static assets and `/healthz` through, allows
`/api/v1/auth/status`, `setup`, `setup/jellyfin`, `login`, `jellyfin`, `logout`, `devices`, and
`devices/pair` without credentials, and
requires a valid session or API token for every other `/api` route and for
`/metrics`. Unknown API routes are refused with 404 before any handler runs
(signed-out callers still get 401 first); a mapped route without a handler
returns 404, and a mapped path with an unmapped method returns 405.
Literal patterns win over `{id}` patterns, so `/api/v1/torrents/settings` can
never fall through to `/api/v1/torrents/{id}`. `Require(permission)` adds a
stricter per-handler check where one route needs it.

## Account credentials versus API tokens

Only a cookie session may manage account credentials:

- `GET/POST /api/v1/auth/tokens`, `PUT/DELETE /api/v1/auth/tokens/{id}`
- `PUT /api/v1/auth/password`
- `POST /api/v1/auth/devices/pair/start`

A bearer token calling any of these receives 403, whatever its scope. Without
that rule a limited token could mint a new token with broader permissions than
it holds, because scope checks are relative to the account's roles. `GET
/api/v1/auth/me` and `GET /api/v1/permissions` stay available to bearer tokens
so integrations can read their own identity and the permission catalog. Bearer
tokens can still call any other route their scopes and roles allow, including
`/api/v1/users` when the account holds `users.manage`.

## Routes and permissions

| Route | Permission |
| --- | --- |
| `GET /api/v1/auth/status` | public: `setupRequired`, `authenticated`, `user` |
| `POST /api/v1/auth/setup` | public until the first account exists |
| `POST /api/v1/auth/setup/jellyfin` | public until the first account exists. Requires a Jellyfin server URL, API key and a Jellyfin administrator |
| `POST /api/v1/auth/login` | public; 400 `the name or password is incorrect`, 429 when rate limited |
| `POST /api/v1/auth/jellyfin` | public alias for the unified login route, 409 `jellyfin_cleartext` when Jellyfin uses plain HTTP on a public address |
| `POST /api/v1/auth/logout` | public; clears the session cookie |
| `POST /api/v1/auth/devices` | public; `{name, password, method, device}` with optional legacy `method` values `local` or `jellyfin`, same checks, errors, limiter, and audit events as the sign-in routes; returns `{user, token, id}` and sets no cookie |
| `POST /api/v1/auth/devices/pair/start` | authenticated cookie session; returns `{code, expiresAt}`, single-use for ten minutes |
| `POST /api/v1/auth/devices/pair` | public; `{code, device}` returns `{user, token, id}` for the account that started pairing; 400 for a used, expired, or unknown code, 429 when rate limited |
| `DELETE /api/v1/auth/devices/current` | bearer token; revokes that token only |
| `GET /api/v1/playback/session` | `library.read`, device token only; returns `{serverURL, userId, accessToken}` for the account's Jellyfin user; 409 `jellyfin_cleartext` when Jellyfin's server URL uses plain HTTP on a public address |
| `POST /api/v1/playback/session` | `library.read`, device token only; `{password}` with the person's Jellyfin password when Quick Connect is off; 400 for a wrong password, 409 `jellyfin_cleartext` for public plain HTTP, 429 when rate limited |
| `GET /api/v1/movies/{id}/playback`, `GET /api/v1/tv/{id}/episodes/{episodeId}/playback` | `library.read`; returns `{itemId}`, 404 when Jellyfin does not have the title, 409 when Jellyfin is not connected |
| `GET /api/v1/music/albums/{id}/playback`, `GET /api/v1/music/artists/{id}/playback`, `GET /api/v1/music/playback` | `library.read`; return the Jellyfin items of an album's tracks, of an artist's albums, or of every album; 404 when Jellyfin has none of the album or artist, 409 when Jellyfin is not connected |
| `GET /api/v1/auth/me`, `GET /api/v1/permissions` | authenticated |
| `PUT /api/v1/auth/password` | authenticated cookie session; revokes all sessions |
| `GET/POST/PUT/DELETE /api/v1/auth/tokens*` | authenticated cookie session, self-scoped |
| `GET/POST/PUT/DELETE /api/v1/users`, `/users/{id}`, `PUT /users/{id}/password` | `users.manage` |
| `POST/DELETE /api/v1/users/{id}/jellyfin` | `users.manage`; links a local account to the Jellyfin user with the same name or unlinks it when disconnected and a local password exists |
| `GET/POST/PUT/DELETE /api/v1/roles`, `/roles/{id}`, `GET /api/v1/audit` | `users.manage` |
| movies, tv, music, calendar, recommendations, posters, library files | `library.read` (GET) / `library.write` (writes, scans, imports, sync, grab, refresh, rename, monitor) |
| `GET /api/v1/home/jellyfin` | `library.read`; the caller's own Jellyfin rows, see [Phone devices](#phone-devices) |
| subtitles, subtitle config, subtitle profiles, subtitle jobs and outputs | `subtitles.read` (GET, streams, downloads) / `subtitles.write` (search, extract, sync, translate, apply, cancel, config, profiles) |
| downloads, releases, torrents, torrent files | `downloads.read` (GET, search, health) / `downloads.write` (create, retry, pause, resume, recheck, limits, delete) |
| `GET /api/v1/requests`, `/requests/discover`, `/requests/{id}` | `requests.read` |
| `POST /api/v1/requests`, `/requests/{id}/cancel`, `/requests/{id}/comments`, `POST /api/v1/recommendations/{id}/accept` | `requests.write` |
| `POST /api/v1/requests/{id}/approve`, `/requests/{id}/reject` | `requests.approve` |
| settings, sources, movie/tv/music config, profiles, watchlists, torrent settings, torrent-sources, `ai/config`, `ai/models` | `settings.read` (GET) / `settings.write` (writes and connection tests) |
| `GET/PUT /api/v1/cloud` | `settings.write` for installation enrollment, preferences and reports |
| `GET/PUT /api/v1/cloud/personalization` | `library.read` for the caller's own Explore preference |
| `GET /api/v1/operations/alerts/config` | `monitoring.read`; `PUT` uses `settings.write` |
| migration plans, preview, connection tests, path checks, apply, active import, status, finish | `migration.manage` |
| `GET/POST/PUT/DELETE /api/v1/operations/backups`, config, import, download, restore | `backups.manage` (`restore` also requires `users.manage` in a cookie session) |
| `POST /api/v1/operations/updates/install` | `admin` role (`backups.manage` + `users.manage`) in a cookie session |
| health, `/metrics`, operations status, events, alerts, alert history | `monitoring.read` |

The map is the single source of truth in `internal/auth/permissions.go` and
mirrors the routes registered across `internal/api` and the service packages
under `internal/*`. A unit test re-scans those packages and fails when a
registered route has no rule, so a new endpoint cannot ship unprotected.

No module registers these paths today, so they stay denied until a rule is
added: `/api/v1/downloads/{id}` (GET, DELETE), `/api/v1/releases/{id}`,
bare `/api/v1/migration` or plan creation without `/preview`, alert acknowledgement or mute
routes, `/api/v1/torrents/sources*` (renamed to `/api/v1/torrent-sources`),
`/api/v1/subtitles/{kind}` without an id, and any `/api/v1/system` or
`/api/v1/metrics` alias of the operations routes.

## Refusals

Every 403 (and 409 `jellyfin_cleartext`) answers `{error, code}`, and `permission_denied` also names the
missing permission, so clients can explain a refusal without parsing `error`:

```json
{"error": "permission denied", "code": "permission_denied", "permission": "library.read"}
```

| `code` | Meaning |
| --- | --- |
| `permission_denied` | the account or token lacks `permission`; only an administrator can grant it |
| `session_required` | the route manages account credentials and needs a browser session, not a bearer token |
| `device_token_required` | Jellyfin playback is only given to a phone's device token; sign in on the phone with a password or pairing code |
| `account_disabled` | the Constellarr account is disabled |
| `jellyfin_user_disabled` | Jellyfin refused the user as disabled |
| `jellyfin_cleartext` | (409) the configured Jellyfin server URL uses unencrypted HTTP on a public address; configure HTTPS in Settings → Connections |
| `builtin_role` | built-in roles cannot be changed or deleted |
| `admin_required` | only administrators may browse server folders or install native updates |
| `host_not_allowed`, `cross_site_request`, `origin_not_allowed` | the request's host, `Sec-Fetch-Site`, or `Origin` was refused |

## Permissions and roles

`library.read`, `library.write`, `downloads.read`, `downloads.write`,
`requests.read`, `requests.write`, `requests.approve`, `subtitles.read`,
`subtitles.write`, `settings.read`, `settings.write`, `users.manage`,
`migration.manage`, `backups.manage`, `monitoring.read`.

Built-in roles are immutable and re-seeded from code at every start:

- `admin`: every permission.
- `operator`: every permission except `users.manage`, `migration.manage`, and `backups.manage`.
- `requester`: `library.read`, `requests.read`, `requests.write`.
- `viewer`: `library.read`, `downloads.read`.

Custom roles hold any subset of the catalog, users may hold several roles, and
permissions are the union of their roles. Disabling or deleting an account
revokes its sessions and tokens. The last active administrator cannot be
disabled, demoted, or deleted; concurrent account mutations are serialized by a SQLite write transaction. Built-in roles cannot be renamed,
edited, or deleted, and a role still assigned to users cannot be deleted.

## Linked Jellyfin accounts

Connecting Jellyfin through Settings or applying a migration plan containing
Jellyfin also requires `users.manage`. The server imports users immediately and
syncs every 15 minutes. New users receive the configured default role. When
names collide, an administrator must confirm the link in Users & access.
Creating, renaming, disabling, resetting the password of or deleting a linked
account changes it in Jellyfin too. Deletion removes Jellyfin watch history.

The browser and phone share one sign-in flow. With Jellyfin connected, existing
local accounts can sign in to provision a missing Jellyfin user. Linked accounts
use Jellyfin credentials. Administrators with a cached password can still sign
in if Jellyfin is unreachable or returns a server error. A rejected password
never triggers this fallback. Switching Jellyfin servers clears old links and
ends sessions and tokens for accounts that had no local password.

## Sessions and API tokens

- Sessions use the HttpOnly `constellarr_session` cookie (SameSite=Lax, Path=/,
  30-day expiry). Only the SHA-256 hash of the token is stored. `Secure` is set
  for direct TLS or when `AUTH_SECURE_COOKIES=true` (or
  `auth.WithSecureCookies(true)`); forwarded headers are never trusted.
- Sign-in returns 400 for bad credentials, 401 for a missing or invalid session
  on protected routes, 403 for a missing permission or a bearer token on an
  account-credential route, and 429 with `Retry-After` after 8 failed attempts.
- 401 always means the credential was rejected: unknown, revoked, or expired, or
  its account is disabled. When the session or token cannot be looked up, for
  example while the database is locked, protected routes answer 503 with a
  generic message instead, so clients keep the credential and retry. Public
  routes treat such a request as signed out.
- Rate limits are tracked per account name and per client address in two bounded
  maps. At capacity the limiter drops expired entries first and then the newest
  entry, so rotating usernames or addresses cannot flush an existing block or
  grow memory without limit.
- Password changes and administrator password resets update the hash and revoke
  every session and device token of that account. Sign-out deletes the session row.
- API tokens are named, carry an expiry or none, and their plaintext value
  (`ctlr_…`) is returned once at creation. A token's effective permissions are
  the intersection of its stored scope and the owner's current role grants, so
  removing a role immediately narrows every token of that account. A token
  cannot be created or updated with permissions the owner does not hold;
  omitting `permissions` defaults to the owner's full set.

## Phone devices

The phone app gets its own token in one of two ways. Signing in on the phone
calls `POST /api/v1/auth/devices` with the account name, password and the
name the phone gives itself. Pairing starts in the browser on
**Settings → Connect a phone**, which shows a QR code and the same link as text,
`constellarr://connect?server=<address>&code=<code>`; the app sends the code to
`POST /api/v1/auth/devices/pair`. The address may include a base path, such as
`http://nas:8080/Media%20Archive`, and follows the phone app's RFC 3986 rule: each
segment is checked after decoding and must not be empty, `.`, or `..`, or contain
`/`, `\`, control characters, or invalid UTF-8 escapes; escapes of unreserved
characters are decoded, other escapes are kept with uppercase hex, and raw
characters a path segment cannot hold are percent-encoded. Pairing codes live in memory, so a restart
discards them, and starting again replaces the account's earlier code. Failed
codes count against the client address in the sign-in limiter.

A device token is named for the device, never expires, and carries whatever the
account currently holds, so role changes apply to it at once. Device tokens are
listed with `device: true` by `GET /api/v1/auth/tokens` and appear as devices
on Connect a phone and in Users & Access, with their last use and a revoke
action. Signing out on the phone calls `DELETE /api/v1/auth/devices/current`
with the bearer token. Changing or resetting the password revokes every device
token, as disabling or deleting the account revokes every token. A manually
created API token still works in the app's token field.

An open `GET /api/v1/events` stream sends `account` when a recheck finds the
account's roles or permissions changed, granted or removed, and a final
`signed-out` before it closes for a revoked token or disabled account (see
[Operations](OPERATIONS.md#client-event-stream)).

`GET /api/v1/home/jellyfin` returns the signed-in account's Jellyfin
**Continue watching** and **Next up** rows as `{continueWatching, nextUp}`,
read with the server's Jellyfin API key for the account's linked Jellyfin
user. Each item has `id`, `mediaType` (`movie` or `tv`), `title`, optional
`episodeTitle`, `season`, `episode`, `year`, `progress` (percent) and
`minutesLeft` for items in progress, `image`, `url`, and `libraryId` when a
library title shares its IMDb ID (resolved through TMDB when Jellyfin knows the
title only by TMDB or TVDB ID; a few uncached lookups run per request and the
rest resolve on later requests). `season` 0 holds specials; `season` and `episode`
are absent when Jellyfin has no numbering. On both rows `id` identifies the Jellyfin
item. For TV, `libraryId` identifies the Constellarr series and `episodeId` identifies
its episode when the season and episode numbers match a local record. Movies and
unmatched or unnumbered episodes omit `episodeId`. `url` and Jellyfin `image` addresses
use only the configured public Jellyfin URL and are empty without one; the
server URL is never sent to clients. Matched cards still open their library
title without a public URL. The response arrives within a few seconds even when
Jellyfin or TMDB is slow. Both rows are empty when Jellyfin is not
connected or the account has no linked Jellyfin user. When Jellyfin's server URL uses plain HTTP on a public address, the route answers 409 `jellyfin_cleartext`; any other Jellyfin failure keeps
whatever rows still answered and still returns 200; administrators also
receive an `error` explaining it.

## Phone playback

The phone app plays the original file straight from Jellyfin as the person who
is signed in, so resume positions and watched state land on their Jellyfin
account. It needs three things, all from Constellarr:

- `GET /api/v1/playback/session` returns `{serverURL, userId, accessToken}`.
  `serverURL` is the Jellyfin public URL from Settings → Connections, so it must
  be an address phones reach; like Home, playback never hands out the server URL.
- `GET /api/v1/movies/{id}/playback` and
  `GET /api/v1/tv/{id}/episodes/{episodeId}/playback` return the Jellyfin
  `{itemId}` to play, or 404 when Jellyfin does not have the title yet.
  `GET /api/v1/music/albums/{id}/playback` and `GET /api/v1/music/artists/{id}/playback`
  do the same for every track at once; see [MUSIC.md](MUSIC.md#playback-items).
- The app then calls Jellyfin directly with the token, for example
  `GET {serverURL}/Items/{itemId}/PlaybackInfo?userId={userId}`.

Constellarr keeps one Jellyfin access token per account, stored in SQLite like the
server's other secrets, never written to logs or the audit trail, and left out of
backups. A restore keeps the live database's tokens queued for revocation, since
Jellyfin still accepts them, and the next session obtains a new one. Each account
plays as its own Jellyfin device, `constellarr-<Jellyfin user ID>`, so progress
always lands on the right Jellyfin user. A token belongs to the server URL that
issued it: after the Jellyfin connection moves to another server, the old token
is ended there and the next session obtains one from the new server. Only device
tokens receive it: a browser session gets 403, and so does a manually created API
token. The session answers 409 with a reason when Jellyfin is not connected, has no
public URL, or the account has no linked Jellyfin user, 409 with
`code: "jellyfin_cleartext"` when Jellyfin's server URL uses plain
HTTP on a public address, and 502 when Jellyfin cannot be reached. Constellarr
never sends a Jellyfin password, user token, or API key over plain `http://` to
a public address: `https://` is always allowed, while plain `http://` is
allowed only for private IPv4 (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`,
`127.0.0.0/8`, `100.64.0.0/10`), private IPv6 (`::1`, `fc00::/7`, `fe80::/10`,
and IPv4-mapped private IPv6), `localhost`/`*.localhost`, `*.local`, `*.ts.net`,
and single-label local/Docker hostnames such as `jellyfin`.

The token comes from one of three places:

1. A Jellyfin sign-in, in the browser or on the phone, obtains one when the account
   has none for the connected server.
2. Otherwise Constellarr starts a Quick Connect request and approves it for the
   linked Jellyfin user with the server's API key (checked against Jellyfin
   10.10), so a local account linked to Jellyfin needs no second sign-in.
3. When Jellyfin's Quick Connect is off, the session answers 409 with
   `passwordRequired: true`. The app then sends the person's Jellyfin password
   once with `POST /api/v1/playback/session`. The password is never stored, and
   wrong passwords count in a playback limiter of their own, per account and
   address, so they never block signing in. When Jellyfin refuses the API key,
   the session answers 502 saying so rather than asking for a password.

Each session request checks the stored token with Jellyfin and replaces it when
Jellyfin no longer accepts it. Jellyfin keeps one token per device, so a
replacement ends the previous token; the app should ask for the session again
when Jellyfin answers 401. Requests for one account run one at a time, and a token
is kept only if the account is still active and linked to the same Jellyfin user
when it arrives; otherwise it is ended and the session answers 409.

Disabling, deleting, or unlinking an account ends its token in Jellyfin, as do
signing a phone out, changing or resetting the password, and the user sync when
Jellyfin disables or deletes the user; the account's other phones obtain a new
token on their next session request. Tokens are ended in the background, so these
actions never wait on Jellyfin. When the connected server cannot be reached, the
token is kept only for revocation and the Jellyfin user sync retries every 15
minutes and at startup; a server Constellarr is no longer connected to gets one
attempt. Shutdown cancels a logout in progress and keeps its token queued.
Successful token handouts and wrong Jellyfin passwords are audited as
`playback.jellyfin`.

## Setup

`GET /api/v1/auth/status` reports `setupRequired` until the first account exists.
`POST /api/v1/auth/setup` claims it inside one write transaction, so concurrent first-run requests cannot both succeed; later attempts return
409. The first account becomes an active administrator and is signed in. There is
no default password and no authentication bypass. Deployments beyond a trusted
network should complete setup immediately.

## Audit

Every authenticated non-GET request on a route that does not record its own
event is audited by the middleware with the HTTP method, the matched route
pattern (no ids or query strings), and the response status, for example
`{action: "POST", target: "/api/v1/downloads", outcome: "202"}`. Query strings,
bodies, and secrets are never recorded.

`GET /api/v1/audit?limit=200` returns the newest `{at, actorId, actorName,
action, target, outcome}` entries: setup, sign-in success and failure, sign-out,
password changes, account, role, and token mutations, and device sign-in,
pairing, and revocation. Routes in the auth,
users, and roles groups record their specific events and are not double-audited.
Other services record their own administrative writes with the exported hook,
which takes the actor from the request context:

```go
access.Audit(r.Context(), "settings.update", "usenet", "success")
```

Other services read the actor with `auth.FromContext(ctx)`, `auth.UserID(ctx)`,
`auth.Can(ctx, permission)`, or `principal.Can(permission)`; `principal.IsAdmin()`
is available for administrator-only behavior. Requests remains responsible for
filtering its own records to the caller unless `requests.approve` is held.

## Tests

`backend/internal/auth/auth_test.go` covers the route map, the registered-route
scan, built-in roles, password hashing, and the limiter including username-churn
evasion. The integration suite creates an isolated SQLite database for each test.

```sh
go -C backend test ./internal/auth/ -count=1
```

It covers setup racing, sign-in and session lifecycle, cookie security modes,
scoped, expired, and cross-account tokens, bearer-token credential escalation
attempts, phone sign-in with local and Jellyfin accounts, pairing codes, device
self-revocation, disabled accounts, password rotation, the concurrent
last-administrator guard, custom roles, mutation auditing, and unauthenticated
access attempts. It also runs the real startup path with `downloads.New` before
`auth.New`.
