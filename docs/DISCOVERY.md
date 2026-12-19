# Discovery: requests, calendar, and recommendations

`backend/internal/discovery` owns media requests, the combined release calendar, and
optional AI recommendations. `backend/internal/discovery/ai` owns the shared
OpenAI-compatible provider used by recommendations and subtitle translation.

## Wiring

`cmd/constellarr/main.go` mounts `discovery.Service` alongside the other API modules,
with authentication, music, shared translation, and operations notification hooks:

```go
requests, err := discovery.New(shutdown, pool, movieLibrary, tvLibrary, discovery.Options{
    Actor: func(r *http.Request) (string, bool) {
        userID, _ := auth.UserID(r.Context())
        return userID, auth.Can(r.Context(), auth.PermRequestsApprove)
    },
    Can:    func(r *http.Request, permission string) bool { return auth.Can(r.Context(), permission) },
    Notify: notifier.RequestDecision,     // decisions, availability, reverted approvals, delivery failures
    UserName: access.DisplayName,         // one bounded lookup per account ID, never a directory dump
    Music:  musicSource{service: musicLibrary},
})
requests.Start(shutdown) // background recovery and library tracking
defer requests.Close()

api.New(pool, api.Services{
    Downloads: manager, Movies: movieLibrary, TV: tvLibrary,
    Modules: []api.Module{access, requests}, Guard: access.Middleware,
})
```

- Every route denies access with `401` while `Options.Actor` is unset and denies every
  extra permission while `Options.Can` is unset, so wiring both hooks is mandatory.
- `Register` mounts all routes under `/api/v1`, including `/ai/*`; `api.New` keeps its
  host, origin, and content-type checks in front of them.
- `Options.UserName` resolves one account ID to a display name for the interface. Responses
  keep the stable `userId`/`decidedBy`/`actor` fields and add `userName`, `decidedByName`,
  and `actorName`; lookups are memoised per response and capped at 250. Fallbacks: the
  automation actor reads `System`, an ID the directory no longer knows reads
  `Deleted user`, an unwired hook or an exhausted budget reads `Unknown user`, and the
  interface shows `You` for the signed-in account. A missing hook never exposes raw IDs.
- `Notify` also fires once when a request's delivery transitions into `failed` (download or
  import), so operations alerts do not repeat on every poll; reverted approvals already
  notify.
- The auth route map in `internal/auth/permissions.go` lists the discovery patterns
  (`requests*` → `requests.read`/`requests.write`/`requests.approve`, `ai/config` and
  `ai/test` → `settings.read`/`settings.write`, `calendar*` → library reads). The
  recommendation entries need this split instead of `library.write` on generate:
  `GET/POST /api/v1/recommendations`, `GET /api/v1/recommendations/{id}` and the base
  of `POST /api/v1/recommendations/{id}/accept` require `library.read`, so a requester
  can generate and read suggestions. `Options.Can` then enforces the branch inside
  `POST .../accept`: `requests.write` to turn a candidate into a request and
  `library.write` to add it to the library. Approval stays behind `requests.approve`.
- `Music: musicSource{service: musicLibrary}` (`cmd/constellarr/music_source.go`) implements
  `discovery.MusicLibrary` over the real music service: `Search` uses the MusicBrainz
  discovery results, `Add` stores exactly the selected release group through
  `music.Service.AddReleaseGroup`, `Status` maps album state to request delivery, and
  `Calendar` forwards the library release calendar for the requested range. Search results report the library's
  real state: an album that is catalogued but still missing files stays `wanted` (and
  requestable), while only albums with files on disk are `available`. While the hook is
  nil, music is reported as unavailable in `GET /requests` (`types`) and `GET /calendar`
  (`sources`), and music requests get `503`; no route invents music results.
- Request approvals add only the requested album: its artist is created (or reused)
  with monitor option `none` and only the album is monitored. Repeats are idempotent,
  including after a restart, and records without a resolvable artist or title are refused
  instead of guessed. The approval also queues the music monitor pass (when the hook
  offers `Sync`), so the selected album is searched without waiting for the next tick;
  catalogued albums without files are reused instead of being added twice.
- Approving a movie or series that is already catalogued without files applies the
  approver's monitoring, TV monitor mode, quality profile, subtitle languages, and folder to
  that entry. Explore adds, accepted recommendations and approvals take `subtitleProfileId`
  like the profile, and `GET /explore/add-options` lists `subtitleProfiles` by id and name.
- `subtitles.Options{Translator: sharedTranslator{service: requests.AI}}`
  (`cmd/constellarr/shared_translator.go`) runs subtitle translation through the same
  stored provider as recommendations. The client is rebuilt per request, so saving a
  configuration applies to the next chunk, and subtitle chunk token/temperature budgets
  stay owned by the subtitle service. Without a configured endpoint or model the adapter
  returns `subtitles.ErrNotConfigured` with the location of the shared settings, so the
  subtitle interface shows an actionable message; a keyless local endpoint is supported.
- `ai.Service.Secret` exposes the stored provider configuration including the API key for
  in-process clients and must never be serialized; HTTP responses use `GetConfig`.
- `requests.AI` is the shared provider service: `ai.Service` exposes `GetConfig`,
  `SetConfig`, `Client`, `ConfiguredClient`, `Test`, `Models`, and `Complete` for
  subtitle translation. `ai.NewClient(cfg)` builds a standalone `*ai.Client`.

## Requests API

Display fields: `userName`, `decidedByName`, `actorName`, and comment `userName` carry names
only; account IDs stay unchanged in `userId`, `decidedBy`, and `actor`. The list query `q`
matches titles, provider IDs, stable account IDs, resolved names, and messages, scanning at
most 600 newest requests before the in-memory name match.

| Route | Purpose |
| --- | --- |
| `GET /api/v1/requests` | Own requests, newest first; approvers see every request. Filters by `status` (comma-separated), `type`, `provider`, `q`, approvers' `user`, and `limit` (1–200, default 100) with `offset`; `sort=updated` orders by the last status or delivery change. Returns `types`, `canApprove`, and `permissions`. |
| `POST /api/v1/requests` | Submit a request, with optional `seasons` for a series. `201` on create, `200` with the existing active request, widened if needed, on a repeat. |
| `GET /api/v1/requests/discover` | Metadata search for requests (`type`, `q`, `page`). |
| `GET /api/v1/requests/{id}` | Request with comments, audit events, and `canApprove`. |
| `POST /api/v1/requests/{id}/approve` | Approver decision with profile, root, monitoring, and note edits. A season request's response lists any `deferredSeasons`. |
| `POST /api/v1/requests/{id}/reject` | Approver decision with a required reason. |
| `POST /api/v1/requests/{id}/cancel` | Requester withdraws a pending request. |
| `POST /api/v1/requests/{id}/comments` | Bounded plain-text comment. |

Request lifecycle: `pending -> approving -> approved -> available`, plus `rejected`
and `cancelled` (both allow the same media to be requested again). The active request
is unique per user and media through a partial index, so concurrent submissions cannot
duplicate; a duplicate submission returns the existing request instead of an error.
A request starts as `available` only when the library already has the media's files;
a catalogued title without files stays `pending` for an approver. Upgrading reopens
requests an older build marked `available` without files or an approver, recording a
`reopened` event.

Approval is idempotent and never claims success early: the request moves to
`approving` under a row lock, the owning module's `Add` runs outside that lock, and
only a successful add records `approved` with the exact library ID. Failures keep the
request in `approving`, store a sanitized reason with the attempt count, and the
background pass resumes the add (idempotent through the module's identity lookup; an existing unmonitored item is
monitored when the approval asks for monitoring) or,
after five failed attempts, returns the request to `pending` with the reason. A
successful approval queues one monitor/search pass in the owning module, and the
background pass maps the library item's state onto `delivery` (phase, job progress,
episode counts, sanitized error) until the media is `available`. When the item is
removed, `delivery` reads `removed`; once the same title is added again, the request
follows its new library ID.

Season requests: a series request takes an optional `seasons` list in `POST /requests` and
`POST /explore` (`action: request`). Leaving it out asks for the whole series, including
seasons that air later. A list names regular seasons TMDB currently lists for the series;
it is stored sorted without repeats and returned as `seasons` on requests (`[]` for the
whole series) and as `requestSeasons` on Explore cards. An empty list, season `0`, a
season TMDB does not list, or seasons on a movie get `400`; without TMDB configured a
season list gets `503`, and a TMDB failure `502`, while whole-series requests still work.
Every listed season is not the whole series: later seasons need another request.
Repeating a submission while a request is active widens it to the union of both
(the whole series absorbs any list) and returns `200` with it; one that adds nothing returns
it unchanged. Widening an `approved` or `available` request returns it to `pending` for
review with its decision cleared, keeping the earlier decision in its audit events;
widening one that is `approving` gets `409`.

Approving a season request first loads the episode lists of its seasons from the metadata
provider, then monitors every episode of those seasons, including episodes that load later;
`monitored` and `monitorMode` in the approval are ignored. On a series that monitored
nothing it monitors only those seasons, otherwise it only adds them. Approved seasons are
listed in the series' `monitoredSeasons`.
Each season loads on its own within 20 seconds in all, without holding up other edits of
the series. A season that fails or runs out of time is still approved and monitored, and
later refreshes load it; the approval response lists such seasons in `deferredSeasons`,
which appears only there.
Automatic downloads: adding a new series, or a catalogued one that was unmonitored, sets
`autoDownload` from the approval (`true` for `search: auto`, `false` for `manual`); a
season approval on a series that was already monitored leaves it as it was. With
`search: auto` the approval searches its loaded seasons once, straight away, whatever
`autoDownload` says. Later searches, including for a season the provider did not list yet at approval,
follow the series' own `autoDownload` setting like any other monitored episode.
Choosing a series-wide monitor mode, through a whole-series approval (even with
`monitored: false`), a series edit that sends `monitoredSeasons: []`, or a bulk edit,
replaces the approved seasons; a bulk edit that keeps the mode of a series without approved
seasons keeps episodes monitored or unmonitored by hand, and other series edits keep them.
A season request is fulfilled by an approval or by the library only when, in each of its
seasons, every known episode is monitored or has a file on disk; a season whose episode list
has not loaded yet also needs its approval or a series mode that monitors every episode
(`all` or `missing`). An approval credits its approver only for requests sharing a season
with it, or for every covered request when it is a whole-series approval; the library
fulfils the others on its next pass. It becomes `available` once each requested season's episode list has
loaded and every episode in it has a file.

## Explore API

Explore reads TMDB through Cloud, a custom proxy or a personal key and needs `library.read`.
Cards carry `tmdbId`, the `imdbId` when known, and the caller's `libraryId`,
`libraryStatus`, `progress`, `requestId`, `requestStatus`, `requestNote`, and `requestSeasons`.

| Route | Purpose |
| --- | --- |
| `GET /api/v1/explore` | Cached rows of cards for a `region`. |
| `GET /api/v1/explore/search` | `{ "cards": [...] }` for `q`, limited to `type=movie` or `type=tv` when given; at most 20 cards. |
| `GET /api/v1/explore/title` | One title by `type` and `tmdb` (or `imdb`): `card`, `metadata` (runtime in minutes, as on library pages; a series uses its episode length), `seasons` (`number` and `name`, `0` for specials), and TMDB extras. |
| `GET /api/v1/explore/title/rows` | Related-title rows for `type` and `tmdb`. |
| `POST /api/v1/explore` | Request a title (with optional `seasons` for a series), or add it with `library.write` (`search`: `auto` or `manual`). |

## Calendar API

`GET /api/v1/calendar` merges the movie, TV, and optional music calendars sorted by
date. Query parameters: `from` and `to` as `YYYY-MM-DD` (default today plus 180 days,
maximum span 730 days, at most 1000 entries), `types` (`movie,tv,music`) and `sources`
(`movies,tv,music`). Dates stay date-only; no time zone shifting is applied.
`truncated` is true when the range held more than 1000 entries and later ones were left out.
TV entries carry `episodeId` and, when TVmaze lists an air time, `airsAt` as an RFC 3339
instant. Movie entries carry `release` (`cinema`, `digital`, or `physical`) with one
`movie-<imdbId>-<release>` (or `movie-<id>-<release>`) entry per known TMDB release date
inside the window, replacing OMDb's single `released` date once TMDB knows at least one;
movies without stored TMDB release dates keep the single OMDb entry without `release`.
Music entries carry the album `status` (`import-failed` when the latest failure was the import) and, when it has a cover file or a MusicBrainz ID, its cover as `poster`. Failed entries
carry `error`: the failure itself only when it is one of Constellarr's fixed public
sentences (such as "The download contains no movie video"), otherwise "The download
failed" or "The import failed" with a pointer to the history, so paths and hosts never leak.
`GET /api/v1/calendar.ics` renders the same selection as an iCalendar feed with
CRLF folding at 75 octets, escaped text, date-only events, and stable
`discovery-<identity>@constellarr` UIDs.

## Cloud settings

`GET /api/v1/cloud` returns the endpoint, enrollment and consent state,
optional service choices, last successful report and current advice. Both
installation routes require `settings.write`. The client must display the
policy and obtain explicit agreement before submitting its version.

`PUT /api/v1/cloud` replaces the installation choices. To enable metadata alone
under policy version 1, send the following body.

```json
{"enabled":true,"policy":1,"ai":false,"diagnostics":false,"analytics":false}
```

Send `{"enabled":false}` to decline or disconnect. A saved change can return
`pendingSync` or `pendingRemoval` while the service is unreachable. The server
pauses hosted requests until the change reaches Cloud. Neither response exposes
the installation credential. Repeated reports reuse a persisted ID across restarts.

`GET /api/v1/cloud/personalization` reports `available` and `enabled` for the
signed-in viewer. `PUT` takes `{"enabled":true}` or `{"enabled":false}` and
returns the same view. Both routes require `library.read`. Turning Cloud AI
off clears every local viewer opt-in. The shared AI settings still control the
custom provider, which takes precedence in Explore. Only Explore can use the
hosted recommendations endpoint, and only with both installation and viewer
opt-in. Candidate verification and history filtering run locally using the
configured metadata sources.

## AI configuration and recommendations API

Explore and Music check for new picks when the current batch is a day old.
With a custom AI provider, a batch with fewer than three usable picks becomes
eligible after one hour. If an automatic request fails, the server waits an
hour before trying again for that user and section. Manual refresh stays available.

| Route | Purpose |
| --- | --- |
| `GET /api/v1/ai/status` | Reports whether a custom AI provider is configured for any `library.read` caller without exposing settings. |
| `GET/PUT /api/v1/ai/config` | Read (redacted) or write base URL, model, token budget, temperature, and the write-only API key. |
| `POST /api/v1/ai/test` | Connection test: `/models` when supported, otherwise a one-token completion. |
| `GET /api/v1/ai/models` | Optional model list from the provider. |
| `GET /api/v1/explore/tailored` | Caller's personalized movie/TV picks backed by Jellyfin history, library, requests, and dismissals; triggers background refresh when stale. |
| `POST /api/v1/explore/tailored/refresh` | Generates a fresh TMDB-verified batch for Explore right away. |
| `GET /api/v1/music/recommendations` | Caller's MusicBrainz-verified album suggestions backed by library artists, Jellyfin listening history, and dismissals. |
| `POST /api/v1/music/recommendations/refresh` | Generates a fresh MusicBrainz-verified album batch right away. |
| `POST /api/v1/home/watch-tonight` | Picks up to 3 available titles from the caller's own library (preferring unwatched in Jellyfin) for a mood or prompt. |
| `POST /api/v1/recommendations` | Generate candidates from a bounded taste summary. |
| `GET /api/v1/recommendations` | Recent runs for the caller; returns `permissions` for the interface. |
| `GET /api/v1/recommendations/{id}` | One stored run. |
| `POST /api/v1/recommendations/{id}/accept` | `request` needs `requests.write`, `add` needs `library.write`, for one verified candidate. |
| `POST /api/v1/recommendations/{id}/dismiss` | Hides one candidate and records it in `discovery_dismissals` so future runs avoid it. |

The base URL must be an absolute `http`/`https` URL without credentials, query, or
fragment. Redirects stay on the configured origin, responses are limited to 1 MiB, and
requests time out after 60 seconds. Provider failures are redacted: no key, prompt, or
model output reaches an error response. The API key is optional so a private local
endpoint works without one; `apiKeyConfigured` always reports whether a key is stored,
and no provider call is made without a base URL and model.

Recommendations summarize genres and titles the user selects plus, when they choose it,
their own request history. The prompt is capped at 4000 characters and asks for strict
JSON: `{"candidates":[{"title","mediaType","year","reason"}]}`. Every candidate is then
resolved against the configured metadata provider or the music hook; confirmed
candidates carry the provider ID, unconfirmed ones stay `verified: false` with an empty
ID and cannot be accepted. Results are stored with model, inputs, candidates, warnings,
and the accepted action.

## Frontend

- `RequestsPage` (`requests-page.tsx`): filters, the approver queue, quick approve,
  detail dialog with approve/reject forms, comments, and the audit trail.
- `NewRequestDialog`: metadata search and submission.
- `CalendarPage` + `CalendarMonth`: upcoming, list, and month views with type filters,
  date bounds, and the `.ics` link.
- `ExplorePage` + `RecommendationsShowcase`: surfaces saved AI recommendations inline
  alongside TMDB discovery rails.
- `AIProviderSection` (`recommendations-ai-settings.tsx`): provider configuration under
  Settings › Connections.
- `frontend/src/lib/discovery-api.ts` holds the typed client and the display helpers.
- The request list and detail dialog show names (with `You` for the signed-in account) and
  never print internal IDs as prose; the catalog action is labelled for its section
  (`Open Movies`, `Open TV Shows`, `Open Music`). Per-title deep links need a hook in the
  movie or TV page, which those modules own today.
- The approval notice reflects the monitoring choice: monitored approvals say the library
  searches and imports the title, unmonitored approvals say nothing runs until it is
  monitored.
- `AISettings` renders read-only without `settings.read`, disables its fields and hides
  save/test/model controls without `settings.write`, and reports "Configured" from the
  endpoint and model alone; the stored key is surfaced as a separate badge. It is the only
  AI credentials form; Connections shows the "Allow subtitle translation" switch beside it.

## State and tests

The shared SQLite schema stores `discovery_requests`, `discovery_request_events`,
`discovery_request_comments`, `discovery_ai_config`, `discovery_recommendations`, and
`discovery_automation`. Integration tests use a disposable SQLite database per test; they cover request ownership, dedupe, approval races,
failed-approval recovery, the calendar contract and ICS escaping, AI configuration
redaction, malformed model output, and upstream timeouts.
