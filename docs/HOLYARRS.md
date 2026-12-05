# HolyArrs: setup, Explore, and data provenance

Research for Constellarr. Reference:
[`HolyArrs/HolyArrs@e1ad12bd`](https://github.com/HolyArrs/HolyArrs/tree/e1ad12bd64927a9a381a6673d559e6842ad27d94),
release 1.3.27 (2026-12-04). Links are pinned to that commit. HolyArrs is
AGPL-3.0 ([LICENSE](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/LICENSE)).
No code or assets are copied.

## 1. Open engine, hosted metadata

The Explore recommendation engine is **open and auditable**: `suggest` and
`discover` are ordinary Go packages holding seed weights, scoring, page assembly
and caches. Three levels of provenance matter:

- **Open**: the row engine, client routes, setup and import.
- **Client-declared**: sources the app names but does not implement, such as
  ListenBrainz/Deezer music trends or streaming-top `source` values.
- **Hosted and unpublished**: the metadata server's aggregation, feed selection
  and refresh jobs. The docs state "the server code is not in this repo"
  ([api L72-L76](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/dev/api.md#L72-L76)).

HolyArrs does not download by itself: it hands releases to qBittorrent,
Transmission, Deluge, rTorrent, aria2, SABnzbd or NZBGet, with a built-in
downloader planned later
([README L180-L191](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/README.md#L180-L191)).
That opposes Constellarr's built-in torrent/Usenet requirement.

## 2. Setup and import

### 2.1 First run and wizard

The first visitor becomes owner; there is no setup code or default password. The
owner insert runs in one transaction, so concurrent first runs cannot both win
([setup_owner.go L62-L72](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/accounts/setup_owner.go#L62-L72)).
Unattended installs create the owner and API key from env vars and secret files
([first-run L42-L75](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/start/first-run.md#L42-L75)).
The wizard stays open until `this_app.first_run_done` is `1`, and can be skipped
or reopened from a Finish setup card
([setup/service.go L27-L30](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/setup/service.go#L27-L30),
[first-run L32-L37](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/start/first-run.md#L32-L37)).

Code order after sign-in: `server` → `parts` → `folders` → `sources` →
`downloads` → `subtitles` → `access` → `done`
([welcome-steps.ts L1-L8](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/lib/setup/welcome-steps.ts#L1-L8)).
`server` appears only after a Plex/Jellyfin/Emby sign-in; `subtitles` only while
that part is on and the app may touch files
([L34-L37](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/lib/setup/welcome-steps.ts#L34-L37)).
`parts` is the fork: **Start fresh** continues through media, downloader and
source; **Bring my apps** reads other apps first and skips a found downloader or
source ([first-run L20-L30](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/start/first-run.md#L20-L30)).
Each step pushes history, so reload keeps `?step=`
([welcome/+page.svelte L58-L92](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/routes/welcome/+page.svelte#L58-L92)).

### 2.2 Import and safety

Four steps: **Read your apps** (address + key, or backup), **What to import**,
**Import** (check first, then confirm; runs in background), **Done** (per-group
results and **Undo this import**)
([migrate L18-L26](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/migrate/index.md#L18-L26)).
Suggested order: Radarr/Sonarr, then Lidarr/Prowlarr/Bazarr, then
qBittorrent/SABnzbd, then Seerr/Overseerr; all at once is allowed.

The safety model is the strongest part to study. Reading changes nothing in
HolyArrs or the old app
([what-is-read L8](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/migrate/what-is-read.md#L8)).
A backup database is opened on a copy with
`mode=ro&immutable=1&_pragma=query_only(1)`, and non-SQLite files are refused
([backup_files.go L342-L360](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/migrate/backup_files.go#L342-L360)).
A read never keeps a key, password, token or cookie; typed keys stay encrypted
for that address only
([what-is-read L54-L70](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/migrate/what-is-read.md#L54-L70)).
Media files never move; undo removes only records the import added
([migrate L57-L62](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/migrate/index.md#L57-L62)).

### 2.3 Cutover

No coordinated switchover exists. The model is side-by-side until the operator
trusts it: "run both side by side until you trust it"
([README L176](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/README.md#L176));
old apps "keep running until you turn them off"
([FAQ L18-L20](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/help/faq.md#L18-L20)).
Imported Sources and Downloaders arrive paused with local-network access off;
secrets are retyped, checked, then resumed
([migrate L39-L53](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/migrate/index.md#L39-L53)),
using a separate `holyarrs` category so they do not pick up old downloads
([sonarr-radarr L42-L43](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/migrate/sonarr-radarr.md#L42-L43)).

Constellarr differs: its Finish step expects the operator to work through a
checklist and disable old automation **in the old apps**; Constellarr does not
switch those apps off. Finish then leaves titles without registered files
unmonitored, releases the database hold, and asks Jellyfin for one scan
([MIGRATION L93-L110](../docs/MIGRATION.md#L93-L110)). The hold is durable and
skips automatic search, RSS, upgrades and subtitle searches while anything is
held ([L112-L120](../docs/MIGRATION.md#L112-L120)).

## 3. Explore UI and request path

`/explore` asks `/api/v1/explore/head` once, then
`/api/v1/explore/tail?page=n` on scroll. The head carries `type`, `building`,
`seeds`, `tail_cap`, `tail_rows`, `hero`, `head` and `taste`
([explore/+page.svelte L343-L374](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/routes/explore/+page.svelte#L343-L374),
[explore-server.ts L17-L25](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/lib/discover/explore-server.ts#L17-L25)).
While the pool builds, the page polls head every 5 s (24 tries); an empty hero
polls every 3 s (24 tries) behind a same-size placeholder. Back restores rows
kept in memory 10 minutes. The tail loads four rows per page when a sentinel is
within 1.5 screens
([explore/+page.svelte L55-L57](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/routes/explore/+page.svelte#L55-L57),
[L363-L415](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/routes/explore/+page.svelte#L363-L415)).

**Hero.** Up to six titles not in the Library, from Trending then Trending on
streaming, gated on a known trailer, logo and backdrop; art-only titles top it
up when trailers are off or too few pass
([explore_head.go L213-L214](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_head.go#L213-L214),
[L320-L359](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_head.go#L320-L359)).
Rank is source position plus a small taste boost, with the top ten shuffled per
member/day and movie/show alternated on All
([hero.go L97-L145](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/hero.go#L97-L145)).
A fresh install fetches up to 12 missing art picks and waits at most 4 s
([hero_first.go L19-L23](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/hero_first.go#L19-L23));
the frontend falls back to the first pictured loaded cards
([hero-fallback.ts L3-L4](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/lib/discover/hero-fallback.ts#L3-L4)).

**Rows, filters, details.** Type tabs are All/Movies/Shows/Music in `?type=` and
`localStorage`; switching clears a genre
([explore/+page.svelte L87-L120](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/routes/explore/+page.svelte#L87-L120)).
Genre is URL state (`?genre=`), not a route; Back restores tab, scroll and row
offsets ([explore-genre.svelte.ts L19-L90](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/lib/discover/explore-genre.svelte.ts#L19-L90)).
Cards open `/title/{kind}/{tmdb}`; metadata and the local library lookup load in
parallel, so a Library title opens from its stored record when metadata is down
([title/+page.svelte L1-L12](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/routes/title/%5Bkind%5D/%5Btmdb%5D/+page.svelte#L1-L12),
[title-details.ts L138-L175](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/frontend/src/lib/metadata/title-details.ts#L138-L175)).

**API.** `GET /api/v1/explore/head`, `GET /api/v1/explore/tail?page=n`, sliced
views such as `/explore/top`, `/explore/genre`, `/explore/new`,
`/explore/browse`, and `GET /api/v1/metadata/{kind}/{tmdb_id}`
([routes.go L127-L150](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/routes.go#L127-L150)).
`discover` is read-only; its buttons call requests/movies/shows/music
([discover/doc.go L1-L5](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/doc.go#L1-L5)).

## 4. Ranking: open and deterministic

Every row maps to an allowed TMDB path: weekly trending, upcoming/on-the-air,
now playing, discover, recommendations then similar, collection or person
credits ([explore_source.go L37-L42](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/explore_source.go#L37-L42),
[lister.go L34-L170](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/lister.go#L34-L170)).
Each list is capped at 40 items before the Library join drops Never-add and
hidden titles ([discover.go L62-L63](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/discover.go#L62-L63)).
Row catalog and minimums are fixed in Go
([rows.go L13-L74](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/rows.go#L13-L74)).
Head order: All is Top on streaming, Top picks, Trending, Because you have,
Best, Because you asked, Household; Movies adds Collection and Cinemas; Shows
adds New seasons and Returning
([page.go L26-L33](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/page.go#L26-L33)).

**Seeds and affinity.** A Library title weighs `1.0` if added within 365 days,
else `0.5`. The member's own ask weighs `2.0`; another adult's ask `0.5`. A Kid
is seeded only by their own asks, and a Kid's ask never seeds an adult. Every
weight is multiplied by `exp(-days/120)`; a future date counts as now
([seeds.go L71-L87](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/seeds.go#L71-L87),
[L197-L235](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/seeds.go#L197-L235)).
A profile is a genre weight vector, a people set and the median seed year.
Affinity is `0.5 * genre cosine + 0.3 * people match + 0.2 * era proximity`,
where era is `clamp(1 - |item.year - profile.year| / 40)`; a negative seed takes
genre weight away at half strength.

**Scores.** Top picks is `0.45 affinity + 0.20 shrunk rating + 0.15 popularity +
0.10 freshness + 0.10 household`; because have/asked is `0.50 similarity + 0.20
rating + 0.15 affinity + 0.15 popularity`; Best is `0.60 rating + 0.25 affinity
+ 0.15 popularity`; Trending keeps upstream order with a 15% taste tilt and its
top 3 fixed ([rows.go L217-L248](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/rows.go#L217-L248),
[L171-L215](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/rows.go#L171-L215)).
Ratings are shrunk toward 6.5 with a 500-vote prior
([L333-L339](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/rows.go#L333-L339)).
Row order is `0.40 seed weight + 0.30 mean top-8 item score + 0.15 freshness +
0.15 type prior`, multiplied by a per-member/per-day jitter of 0.95 to 1.05
([L258-L266](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/rows.go#L258-L266),
[page.go L278-L289](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/page.go#L278-L289)).

**Cold start.** Fewer than three seeds: Top on streaming, Trending, Best, two
popular-genre rows and Classics; the tab's own rows slot in after the charts. A
Kid gets a seven-row family order
([page.go L35-L43](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/page.go#L35-L43),
[L219-L239](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/page.go#L219-L239)).

**Limits.** 12 head rows (Kid 7), first 8 rows show a title at most once, 4 rows
per tail page, 20 cards per row, at most twice per page and at least 4 rows
apart, one per franchise. Tail cap is 8 rows under 3 seeds, 20 for 3–9, 40 for
10+ ([page.go L9-L24](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/page.go#L9-L24),
[L84-L155](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/page.go#L84-L155),
[seeds.go L112-L125](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/seeds.go#L112-L125)).
This is personalized rule-based ranking, not collaborative filtering and not a
learned model. Explore tracks no watching; it reads Library, asks and charts
([explore L19](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/discover/explore.md#L19)).

## 5. Builds, caches and failures

| Concern | Behavior |
| --- | --- |
| Outside calls per build | At most 30 member-specific; shared lists separate; cached lists free ([build.go L14-L25](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/build.go#L14-L25)) |
| Build workers | 3, one shared paced limiter; 1 in low-memory mode ([explore_pool.go L37-L41](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_pool.go#L37-L41)) |
| Rebuild and page TTL | Rebuild 10 min after the last title add; assembled page 10 min per member/switch ([L29-L33](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_pool.go#L29-L33)) |
| List TTLs | Trending 6 h; upcoming 12 h; best 24 h; similar 24 h; discover 12 h; person 24 h; weekly 7 d; collection 24 h ([L48-L56](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_pool.go#L48-L56)) |
| Retention | Pools 2 days; titles 30 days; view counts 90 days ([L371-L400](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_pool.go#L371-L400)) |

The pool job ticks every 5 s: daily rollover, due builds while a slot is free,
woken by asks and adds
([L285-L330](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_pool.go#L285-L330)).
A cold request never waits on outside calls: it builds from Library, asks and
cached lists, queues the real build, and returns `building: true`
([explore_head.go L35-L91](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_head.go#L35-L91)).
Pools are one JSON document per member/switch/day with `stale` and `due` columns
([0048_explore.sql L1-L14](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/core/database/migrations/main/0048_explore.sql#L1-L14)).

## 6. Where the data comes from

| Data | Behavior | Verifiable? |
| --- | --- | --- |
| Explore rows | Local engine over allowed TMDB paths; 40-item cap; no feed injection | Yes, open code ([explore_source.go L37-L42](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/explore_source.go#L37-L42)) |
| Trending / similar | Weekly TMDB trending; recommendations then similar for a seed. "Trending on streaming" is a server list, not box office | Paths yes; streaming contents no ([lister.go L42-L66](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/lister.go#L42-L66)) |
| TMDB transport | Three modes: **server** (default hosted proxy `https://api.holyarrs.com/v1/tmdb`), **own keys** (TMDB directly with the saved key), **off**. Env `HOLYARRS_TMDB_KEY` goes direct in every mode but off; **in default server mode**, a saved key routes direct for one minute while the server is down, then the server is retried | Yes, client ([hosted_service.go L104-L113](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/hosted_service.go#L104-L113), [own_keys.go L117-L131](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/own_keys.go#L117-L131), [fallback.go L87-L130](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/fallback.go#L87-L130)) |
| TMDB cache | 6 h memory TTL, 50 ms requests, 250 ms fetch-ahead, 7 days stale disk, 404 for 1 h, batch ≤40 reads | Yes, client ([tmdb.go L46-L57](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/tmdb.go#L46-L57)) |
| Artwork | Posters/backdrops from `image.tmdb.org`; logos/banners/wide backgrounds from the server's `/v1/img/`; wide-card pick kept 7 days per title/language | Client + docs; server store no ([server_extras.go L13-L63](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/server_extras.go#L13-L63), [cardart.go L23-L35](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/cardart.go#L23-L35)) |
| Trailers | Server pick, TMDB videos, YouTube direct address, embed, backdrop. Key 30 days; miss 10 min; unplayable 7 days; 4 alternates; 20 lookups every 5 min | Client + docs; server pick no ([trailers L38-L66](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/library/trailers.md#L38-L66), [trailer_stream.go L30-L45](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/trailer_stream.go#L30-L45)) |
| Ratings | Server model carries IMDb/RT/Metacritic/Letterboxd/Trakt; own OMDb key ~20 titles per 30 min, each weekly, 12 h after refusal; Trakt 50 per 30 min | Client + docs; hosted values no ([server_extras.go L24-L38](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/server_extras.go#L24-L38), [metadata L22-L32](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/library/metadata.md#L22-L32)) |
| Streaming tops | One list per service/region; `source` is `streaming-availability` or `tmdb-popular` (Peacock); app keeps 12 h, failures 5 min, max 10 cards | Client-declared only ([service_top.go L22-L24](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/service_top.go#L22-L24)) |
| Music trends | Server only; model comment names ListenBrainz weekly global and Deezer country charts; no direct fallback | Client comment only ([music_trend.go L27-L36](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/music_trend.go#L27-L36), [outside-hosts L62](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/run/outside-hosts.md#L62)) |
| AI | Explore ranking itself has no LLM: `suggest` and `discover` contain no prompt, embedding or model call. A held-back MCP plugin separately lets an external AI app read library/calendar/downloads and optionally ask for a title; subtitle translation elsewhere uses an OpenAI-compatible provider | Yes, open code ([ai L10-L12](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/docs/reference/ai.md#L10-L12), [translator.go L17-L20](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/subtitles/translator.go#L17-L20)) |

## 7. Constellarr gap

Discovery today is requests, calendar and optional AI recommendations, not a
browse engine. Constellarr has OMDb identity/search, TVmaze episodes (500 ms
spacing), MusicBrainz music (1,100 ms spacing), a built-in torrent/Usenet
pipeline and PostgreSQL. It has no browse, trending or similar rows, no
backdrops beyond the OMDb poster, and no trailers. HolyArrs's reference is an
open rule engine over TMDB lists plus a hosted image/trailer/rating layer.
Evidence: [MOVIES L38-L62](../docs/MOVIES.md#L38-L62),
[TV L36-L64](../docs/TV.md#L36-L64),
[MUSIC L14-L23](../docs/MUSIC.md#L14-L23),
[DISCOVERY L134-L159](../docs/DISCOVERY.md#L134-L159).

The frontend "Recommendations" page is the AI panel, not a browse page
([App.tsx L138-L145](../frontend/src/App.tsx#L138-L145)). The gap is a read-only
discovery surface with a catalog source, while keeping OMDb identity, TVmaze
episodes, MusicBrainz music and the built-in transfer pipeline.

## 8. Practical adaptations

Proposals, not commitments or a roadmap.

**8.1 Read-only Explore with local rows first.** Add an Explore page beside
Requests and Calendar. Start with rows needing no new provider: Recently added,
Coming soon from the existing calendar, and Your requests / waiting for
approval. Discovery must never write; Ask/Add calls the existing request or
monitor path
([discover/doc.go L1-L5](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/doc.go#L1-L5)).
Serve cold pages from local/cached data, queue the build, and return a
`building` flag the UI can poll
([explore_head.go L35-L91](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_head.go#L35-L91)).
Similarity, genre, decade and person rows need a catalog source; OMDb search is
title-based and cannot honestly fake them.

**8.2 Optional TMDB read token for browse rows.** The smallest credible source
is an optional TMDB read token used only for discovery lists; OMDb stays the
identity provider for requests. TMDB supplies weekly trending, discover filters,
recommendations, similar, person credits and images
([explore_source.go L37-L42](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/explore_source.go#L37-L42)).
It is one optional credential, not a hosted account, and must show TMDB
attribution ("This product uses the TMDB API but is not endorsed or certified by
TMDB", [tmdb.go L27-L28](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/metadata/tmdb.go#L27-L28)).
When unconfigured, provider-dependent rows are omitted with an explanation.

**8.3 Reuse the explainable ranking rules.** Start simpler: genre/people/era
affinity with a 120-day fade, rating shrunk toward a 500-vote prior, normalized
popularity, exponential freshness, row priors and a per-user/per-day jitter. Keep
20 cards per row, 12 head rows, 4 rows per tail page, a title at most twice per
page and at least four rows apart, one per franchise
([seeds.go L71-L87](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/seeds.go#L71-L87),
[rows.go L217-L266](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/rows.go#L217-L266),
[page.go L84-L155](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/suggest/page.go#L84-L155)).
Re-express the rules in Constellarr's Go style; do not copy code.

**8.4 Cache and build in the background.** Cache lists with HolyArrs-like TTLs
(trending 6 h, similar 24 h, discover 12 h, person/collection 24 h), build at
most 30 member-specific outside calls per pool, debounce rebuilds after title
adds, and keep an assembled page about 10 minutes
([explore_pool.go L29-L56](https://github.com/HolyArrs/HolyArrs/blob/e1ad12bd64927a9a381a6673d559e6842ad27d94/app/backend/internal/discover/explore_pool.go#L29-L56)).
Store cached lists and daily pools in PostgreSQL and rebuild only missing or
stale pools on restart; start with one build per user/scope.

**8.5 Keep AI optional and acquisition built in.** Keep AI as an assistant, not
the ranking engine: explain a row, turn plain language into filters, or suggest
only when asked. Verified candidates only; unverified ones cannot be accepted
([recommendations.go L452-L454](../backend/internal/discovery/recommendations.go#L452-L454)).
A server with no AI configured must still have a working Explore. Card actions
end in a Constellarr request/approval or monitor, then indexer search and the
existing torrent/Usenet engine—never in qBittorrent/SABnzbd configuration or a
HolyArrs service call. Do not adopt the hosted metadata server as a runtime
dependency, the external downloader requirement, or Svelte components/CSS/art.
