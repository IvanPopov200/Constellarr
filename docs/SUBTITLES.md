# Subtitles

The subtitle service inventories sidecar files for catalog movies and episodes,
searches and downloads from subtitle providers, synchronizes timing with
`ffsubsync` and LAPSE, translates with an OpenAI-compatible service, and persists wanted
state, jobs, history, and failures so automation works without a browser.

Backend package: `backend/internal/subtitles`
Schema: `backend/internal/downloads/migrations/`
Frontend: `frontend/src/lib/subtitles-api.ts`, `frontend/src/components/subtitles-*.tsx`, `frontend/src/components/subtitle-languages.tsx`

## Integration

The server owns lifecycle wiring and route registration:

```go
subtitlesService, err := subtitles.New(ctx, pool, subtitles.Options{
    Movies: movieLibrary, // *movies.Service, optional
    TV:     tvLibrary,    // *tv.Service, optional
})
if err != nil {
    return err
}
subtitlesService.Start(ctx)      // durable job worker + recurring scanner/search
defer subtitlesService.Close()
subtitlesService.Register(mux)   // routes below /api/v1
```

- `New(ctx, pool, opts)` seeds `subtitle_config` and a default `en` language profile.
  `none` is reserved: `SaveProfile` refuses it as a profile id.
  It must run after the shared migrations are applied (`downloads.New` runs them).
- `Options.Catalog` overrides the movie/TV adapters and `Options.Translator` injects a
  shared AI provider; `Service.SetTranslator` replaces it at runtime. Without one,
  translation reports that the shared AI provider needs setting up.
- `Start` recovers jobs left `running` by a previous process, then runs one job at a time
  and checks the scan/search schedule every 30 seconds. `Close` cancels the worker and
  any running helper process group.
- `api.New` enforces host, origin, and content-type checks before the
  handlers registered by `Register`.

## Sidecar rules

Sidecars sit next to the video and share its stem:

- `video.en.srt`, `video.pt-BR.forced.srt`, `video.en.hi.vtt`, `video.en.sdh.ass` (`sdh` is an `hi` alias)
- `video.srt` is tracked as a language-less sidecar and never satisfies a wanted language
- Languages are canonicalized to BCP-47 with `golang.org/x/text/language`, including ISO 639-2/3
  and bibliographic aliases (`eng` -> `en`, `gre` -> `el`, `rum` -> `ro`, `chi` -> `zh`), while
  region and script subtags are preserved (`pt_br` -> `pt-BR`, `zh-Hans` stays `zh-Hans`)
- A file satisfies its language under the language's hearing-impaired preference: `require`
  needs a HI file, `avoid` refuses one, and `any` or `prefer` take either; forced subtitles stay
  an exact variant
- With **Count subtitles inside the video file** on (`embeddedSubtitles`, the default), an
  embedded subtitle track of any codec, image-based included, satisfies its language under
  the same forced and HI rules. Tracks without a recognised language tag never count
- Recognized formats: `.srt`, `.vtt`, `.ass`, `.ssa`; see [Text encodings](#text-encodings)
- Writes stage a temporary file, validate it, recycle the previous file into `root/.recycle`,
  then rename into place; a failed rename restores the recycled file
- Paths are resolved through `os.Root` and pinned, so traversal, symlinks, absolute
  paths, and files that do not belong to the video are rejected

Sidecar name helpers: `ParseSidecarName(videoRel, name)`,
`SidecarFileName(videoRel, language, forced, hi, format)`, `ValidateSidecarPath`,
`ResolveRelativePath`, `NormalizeLanguage`. During a rename, `library.Import` moves the sidecars on disk
and the subtitle service updates the stored paths.

## Providers

Providers are set up in Settings › Connections as one ordered list, like Usenet indexers:
add one from the registered types, edit it in a dialog built from the type's declared
fields, test a row, reorder, or remove it, and save with the page's save bar. Rows show
health from `GET /subtitles/providers`: paused until a time with its reason (for example
"Paused until 02:00 · daily limit reached"), rate limited, failing with the last error, or the
downloads left today.

A quota (HTTP 402/406 or `quota_exceeded`) or rate limit (HTTP 429) pauses that provider
until the time given by `reset_time_utc` or `Retry-After`. Without a valid reset time, a rate limit lasts one hour
and a quota lasts until the next UTC midnight. The pause survives restarts in
`subtitle_provider_pauses`. Searches skip the provider and warn about it. Queued downloads
and connection tests for that account report the pause without contacting it. Other accounts
keep working. Changing or removing the provider's connection settings clears its pause.
When all providers for a video are already paused, **Try another** keeps the current file.

Each type in `providerTypes` (`provider.go`) declares an id, display name, one-line
description, whether it covers movies, TV, or both, and its settings fields (key, label,
secret, required, optional default). `GET /subtitles/provider-types` lists them. A provider
stores `settings` as a key/value map; validation, defaults, `secretsSet` in responses, and
whether a provider counts as configured (every required field set) come from the declaration.
Secret settings are never returned. A blank secret keeps the stored value for the same
provider ID, type and destination. When changing endpoints, re-enter required credentials.
Blank optional secrets are dropped. Tests update health only for matching saved settings.
`POST /subtitles/providers/test` tests one draft without saving. `POST /subtitle-config/test`
tests every enabled saved provider.
Search and download ask enabled, configured providers that cover the video's kind, in saved
order. The list holds up to 64 rows. Removing every provider leaves the list empty.
Only a configuration saved before any provider existed gets the default OpenSubtitles row.

OpenSubtitles.com, SubDL, Subsource, Subs.ro, SubX, BetaSeries, Prijevodi-Online and Jimaku each need
an API key, Assrt needs an API token, Titlovi needs a username and password, HDBits needs a
username and passkey, Legendas.net needs an email and password, Napisy24 needs a
username (or email) and password for downloads, Pipocas.tv and LegendasDivx need a username and password,
Titulky.com needs the username and password of an account with VIP access, and Karagarga needs separate site and
forum accounts.
Subs.sab.bz, Subsunacs, Subvault, Subtis, Wizdom, NapiProjekt, SuperSubtitles,
Subtitulamos.tv, TVsubtitles.net, Titrari.ro, Subtitrari-noi.ro, GreekSubs, GreekSubtitles, Vladoon Mooo, Bayflix,
Nekur, subtitri.id.lv, Sous-Titres.eu, SubSynchro, SubClub.eu, Subf2m, YIFY Subtitles, SubtitleCat, AnimeKalesi, AnimeSub.info, AnimeTosho and TsukiHime need no account.
Subsarr needs no account, only the address of your own Subsarr server.
SubsDump needs the address of your own SubsDump server and, only if that server sets one, its API key.
Whisper needs the address of your own whisper-asr-webservice server and, only if that server sets one, its API key.
Subvault, BetaSeries, Subtitulamos.tv, TVsubtitles.net and AnimeKalesi cover TV only, and Subtis, Nekur, subtitri.id.lv,
SubSynchro, Karagarga and YIFY Subtitles cover movies only. The others cover movies and TV. OpenSubtitles.com REST (`type: "opensubtitles"`) has an API
key (required), username/password, and an endpoint. Rows saved before the registry kept
`endpoint`, `username`, `password`, and `apiKey` at the top level; they load into `settings`
unchanged. Search reuses catalog IMDb
identifiers (`imdb_id` for movies, `parent_imdb_id` + season/episode for episodes) with a
title fallback. Downloads are bounded (8 MiB), undecodable or unparseable payloads are
rejected, and quota (HTTP 406), rate limit (HTTP 429), and authentication failures map to
typed errors with credential-free messages. Tokens are cached in memory and refreshed once
after a 401.

SubDL, Subsource, Subs.ro, SubX, BetaSeries, Assrt, Prijevodi-Online, Titlovi, HDBits, Legendas.net, Subtis, Wizdom, NapiProjekt, SuperSubtitles, Subtitulamos.tv, TVsubtitles.net, Titrari.ro, Subtitrari-noi.ro, GreekSubs, GreekSubtitles, Vladoon Mooo, Bayflix, Nekur, subtitri.id.lv, Sous-Titres.eu, SubSynchro, SubClub.eu, Pipocas.tv, LegendasDivx, Titulky.com, Karagarga, Subf2m, YIFY Subtitles, SubtitleCat, AnimeKalesi, AnimeSub.info, AnimeTosho, Jimaku, TsukiHime, Subsarr and SubsDump share one request path.
API keys go in headers. Titlovi takes the account credentials and session token in query parameters,
and HDBits takes its passkey in JSON bodies and in the `getdox.php` query.
Transport errors drop the request URL, so they cannot quote query secrets.
Each account has a limiter that outlives the short-lived client built for every search and
download. Bodies are bounded, and HTTP 401/403 map to a credential-free "rejected the API key"
error. Download identifiers are validated and path-escaped below the configured endpoint, and
downloads go through the shared archive and encoding handling below. The first four search by
IMDb ID. SubDL, Subsource and SubX can fall back to a title search.
TMDB IDs are not used because the catalog does not store them. Results carry BCP-47 languages,
release names, and the hearing-impaired and forced flags when the provider reports them.
Opt-in live checks run with `TEST_SUBDL_API_KEY` or `TEST_SUBSOURCE_API_KEY`. The contract
fixtures are in `backend/internal/subtitles/testdata/`.

#### SubDL

`type: "subdl"`. Settings are an API key (required) and an endpoint (default
`https://api.subdl.com`). The adapter uses the [v2 API](https://subdl.com/developers),
the [subtitle response example](https://subdl.com/api-doc) and the
[language codes](https://subdl.com/api-files/language_list.json).

- Auth: `Authorization: Bearer <key>`. The legacy `?api_key=` query is not used.
- Search: `GET /api/v2/subtitles/search` with `imdb_id` or `film_name`, `type=movie|tv`,
  `season`, `episode`, `languages` (SubDL codes such as `EN` or `BR_PT`), `unpack=0`, and
  `subs_per_page=30`. Results without an `n_id` are skipped. Episodes keep matching
  episodes and season packs that cover them (`full_season`, `episode_from`/`episode_end`).
- Download: `GET /api/v2/subtitles/{n_id}/download?format=zip`. `n_id` must match
  `[A-Za-z0-9_-]{1,128}`.
- Test: `GET /api/v2/me`, which does not count against the search quota. It reports the plan
  and downloads left today.
- A free key allows 2,000 searches and 50 downloads a day. A response with
  `error.code` set to `quota_exceeded` pauses the provider until the next UTC midnight
  unless the server supplies a retry time.
  No per-second limit is documented, so Constellarr sends at most one request a second
  per account.
- Uncertain: v2 publishes no sample subtitle search response. The decoder reads the v1
  fields (`release_name`, `name`, `hi`, `fps`, `season`, `episode`, `full_season`) plus
  `n_id`, `language` (code) and `lang` (name). A result without a language counts as the
  requested language only when a single language was searched. SubDL reports no forced flag.
  The HTTP status for quota errors and the format of `X-RateLimit-Reset` are not documented,
  and `X-RateLimit-*` headers are ignored. A download that redirects to another origin, such
  as `dl.subdl.com`, is refused to protect the key.

#### Subsource

`type: "subsource"`. Settings are an API key (required) and an endpoint (default
`https://api.subsource.net/api/v1`). Source: <https://subsource.net/api-docs>. Parameter
tables and examples come from the page's published scripts, including its language values.

- Auth: `X-API-Key: <key>`.
- Search: `GET /movies/search?searchType=imdb&imdb=tt…&type=movie|series[&season=N]`, or
  `searchType=text&q=…` (with `year` for movies) as the fallback. Series have one entry per
  season. Constellarr then calls `GET /subtitles?movieId=…&language=…&sort=popular&limit=…`
  once per wanted language, using values such as `english` or `brazilian_portuguese`.
  `foreignParts` sets forced, `hearingImpaired` sets HI, and the rating is good/total
  votes on a 10-point scale. Episodes keep subtitles whose release names match the episode,
  are a pack for the season, or carry no episode.
- Download: `GET /subtitles/{id}/download` returns a ZIP. `id` must be a positive integer.
- Test: `GET /subtitles/recent?limit=1`, one request.
- Limits: a free key allows 60 requests a minute, 1,800 an hour and 7,200 a day. Constellarr
  sends at most one request every two seconds per account. A search costs one request plus
  one per language.
- Uncertain: the error body format and the rate-limit header names are not documented. Every
  429 is treated as a rate limit that honors `Retry-After` and otherwise lasts one hour, and
  401/403 mean a rejected key.

#### Subs.sab.bz and Subsunacs

Both take part in **Find**, **Try another**, scheduled searches, upgrades and **Search
missing**. The only setting is the site address. Subs.sab.bz
(`subssabbz`) defaults to `http://subs.sab.bz`, so searches and downloads travel
unencrypted. Subsunacs (`subsunacs`) defaults to `https://subsunacs.net`.

Both use the same goquery parser in `bulgarian.go`. The `htmlSites` table holds the
form fields and CSS selectors. The Cardigann executor produces torrent results that
lack the subtitle release notes and frame rates used for scoring.

- Languages: Bulgarian and English only. A search for any other language returns nothing
  without contacting the site.
- Search: one windows-1251 form `POST` per language (`/index.php` with `act=search`, `movie`,
  `yr` and `select-language`; `/search.php` with `m`, `y` and `l`). A movie uses its title and
  year. An episode uses `Title 02 03` (season and episode), and rows whose title or release
  name another episode are dropped. If the second language fails, the first language's
  results remain available alongside a warning.
- The parser prefers a dotted release name in the uploader's notes and falls back to
  the listing title when the notes are empty. It skips explicitly unsupported formats
  such as MicroDVD SUB. FPS and download counts come from their columns.
- For automatic downloads, the listing must match the movie title and year or the
  series, season and episode. Conflicting IMDb IDs, cuts or known frame rates rule
  out a match. For episodes, Subs.sab.bz links are compared with the series IMDb ID.
- A matching IMDb link or an exact release file name can verify a listing. File names
  must include a release group. Constellarr ignores punctuation and case when comparing
  the video name with the release names in the uploader's notes. The score cutoff still
  applies. A file name match appears as `release`.
- For season packs and ambiguous listings, automatic searches can check up to two
  archives per site for a subtitle named after the video. The provider timeout may
  allow fewer checks. When an archive file verifies a match, only that file can be
  saved. Constellarr caches up to eight downloads for 15 minutes to avoid repeat requests.
  **Find** and **Try another** skip these archive checks while searching.
- Download: `GET /index.php?act=download&attach_id={id}` (a RAR or ZIP) or
  `GET /subtitles/{slug-id}/` (a ZIP). IDs are validated before any request. A web page
  instead of a file is reported as a removed subtitle.
- Test: loads the home page and checks the search form is there.
- Politeness: requests carry the Constellarr user agent and no cookies. Each site gets at most
  one request every ten seconds, across all providers pointing at it. HTTP 429 pauses like any
  other rate limit. A Cloudflare challenge (`cf-mitigated: challenge`) is reported and never
  bypassed.
- [Yavka](https://yavka.net/subs.php) announced its shutdown for November 30, 2026.
  It returned HTTP 503 in December, so it is unavailable in Connections.

#### Subvault

`type: "subvault"`, TV episodes only. Subvault was formerly Gestdown. The only setting is the
API endpoint (default `https://api.subvault.tv`). No account or key is needed. Routes and
response fields come from the service's public API, its published source
(`Belphemur/AddictedProxy`) and a few public sample requests made in December 2026.

Subvault supports lookup by TVDB ID and title. Constellarr stores IMDb IDs, so it searches
by series title with `GET /shows/search/{title}`. Shorter titles (under three characters)
are skipped.
Constellarr checks the season and matches titles regardless of punctuation or case. A provider
name like `The Office (US)` can match either the full title or `The Office`. The year comes
from a suffix like `(2005)` or from `releaseYear` in `GET /media/{id}/details` for up to three
candidates. Constellarr caches the decision by endpoint, title, year and season for six hours.

Exactly one show matching the year qualifies for automatic downloads when a release field
agrees and the score reaches the cutoff. A single unqualified title with an unknown year
can appear in manual searches. Ambiguous or conflicting matches return no results.
Uncatalogued season packs (`sp_…_ep_N`) might lack the episode, so they also stay manual.
Manual-only results cannot replace machine translations.

- `GET /subtitles/get/{show}/{season}/{episode}/{language}` runs once per requested language.
  Subvault matches BCP-47 tags exactly, so `pt` excludes `pt-BR`. Results must be complete
  and match the requested season and episode. Constellarr uses `release` or `version` for
  scoring and reads `hearingImpaired` and `downloadCount`. Subvault supplies no forced flag
  or frame rate.
- `GET /subtitles/download/{id}` accepts a Base62 subtitle ID, a pack entry
  `sp_{pack}_entry_{entry}` or a pack episode `sp_{pack}_ep_{n}`. Constellarr ignores
  `downloadUri` and refuses whole packs.
- Test checks the API version with `GET /application/info`. Requests use the Constellarr
  user agent without credentials and share a limit of one per second per endpoint.
- HTTP 429 honors `Retry-After`. Searches treat unsupported languages (HTTP 423) and missing
  shows, details or subtitles (HTTP 404) as empty results so automatic translation can
  still run. A 404 during download reports a removed file. Constellarr reports HTTP 401,
  403 and browser challenges directly.

Run the optional live check from `backend/` with
`TEST_SUBVAULT=1 go test ./internal/subtitles/ -run TestSubvaultRealService`.

#### Subs.ro

Choose `subsro` and enter an API key from your [Subs.ro account](https://subs.ro/api).
The default endpoint is `https://api.subs.ro/v1.0`. Constellarr sends the key in the
`X-Subs-Api-Key` header and refuses redirects to another origin. Test checks `GET /quota`
and reports the remaining daily allowance. An anonymous quota means the key was rejected.

- Search uses `GET /search/imdbid/tt…?language=…` for each requested language the site offers
  (`ro`, `en`, `ita`, `fra`, `ger`, `ung`, `gre`, `por`, `spa`). Each result must match
  the IMDb ID, movie or series type and language. Titles without an IMDb ID are skipped.
- Episodes use the series ID. Subs.ro omits season and episode fields, so Constellarr
  checks titles like `Pluribus - Sezonul 1` and release names in the description.
  A release for a single matching episode can qualify for automatic download.
  Season packs and multi-episode releases stay manual. Results with no season evidence
  are skipped.
- Downloads use `GET /subtitle/{id}/download` with the numeric ID. Constellarr ignores links
  in results and selects the requested episode from an archive.
- Subs.ro documents a daily quota. Constellarr treats HTTP 429 as a pause until the next UTC
  midnight unless the server supplies `Retry-After`.

#### SubX

Choose `subx` and enter a key from your [SubX profile](https://subx-api.duckdns.org/docs/).
The default endpoint is `https://subx-api.duckdns.org`. Constellarr sends the key in the
`Authorization` header as a bearer token. Test spends one search because the public health
check requires no credentials.

- SubX serves Spanish subtitles from the Subdivx archive. Results use `es` because the API
  does not specify a regional variant. Searches for other languages skip SubX.
- `GET /api/subtitles/search` requests up to 200 matches by IMDb ID and video type.
  Without an ID Constellarr searches by title and available release or premiere year,
  then keeps exact title matches for manual selection.
- Episode searches include the season. Constellarr keeps the requested episode and
  season packs with a null episode number. Packs require manual selection.
- `GET /api/subtitles/{uuid}/download` returns a subtitle or an archive.
  HTTP 429 pauses requests and honors `Retry-After`.

Constellarr sends at most one request per second per key to each of these two providers.
Both use release names from the uploader's description. Automatic downloads require a
dotted release name such as `Film.2020.1080p.WEB-DL-GRP`. Other descriptions appear
in Find for manual selection.

#### BetaSeries

Choose `betaseries` and enter an API key from your
[BetaSeries developer account](https://developers.betaseries.com/). The default endpoint is
`https://api.betaseries.com`. Constellarr sends the key in the `X-BetaSeries-Key` header and
`v=3.0`, following the [request guide](https://developers.betaseries.com/docs/getting-started/making-requests/)
and the [OpenAPI description](https://developers.betaseries.com/openapi.json). Test looks up a
well-known series. BetaSeries reports errors as HTTP 400 with an `errors` list. Code 1001
means a missing or wrong key. Code 4001 means an unknown series or episode, which yields
an empty search and leaves provider health unchanged.

- BetaSeries covers TV episodes in English (`VO`) and French (`VF`). `VOVF` files and the
  closed `seriessub` source are skipped. Other languages skip BetaSeries.
- Search uses the catalog’s IMDb ID to resolve the series with
  `GET /shows/display?imdb_id=tt…`, checks the returned IMDb ID, then reads
  `GET /shows/episodes?id=…&season=N&episode=M&subtitles=1`. Results must belong to the
  requested season and episode. A file named for another episode is dropped. A file named
  for exactly this episode can qualify for automatic download. Season archives and
  unnamed files stay manual. Episodes without a series IMDb ID are not searched.
- The download ID is `{episode id}-{subtitle id}`. Download lists
  `GET /subtitles/episode?id=…` again for a current link and never stores links.
- The OpenAPI description does not define the subtitle object. Constellarr reads `id`,
  `language`, `source`, `file` and `url`. A link to a host outside BetaSeries is refused.

#### Assrt

Choose `assrt` and enter the API token from your [Assrt user panel](https://assrt.net/api/doc/).
The default endpoint is `https://api.assrt.net/v1`. Constellarr sends the token as an
`Authorization` bearer token, never as `?token=`. Test reads `GET /user/quota`.
Assrt starts every token at 20 requests a minute, counted per token and per IP. All Assrt
rows on one endpoint therefore share one request every three seconds. Status 20001 or
1 means a rejected token, 30900 pauses Assrt for a minute, and 101 (a short keyword) is an
empty search. Assrt returns these codes in JSON with HTTP 200, 4xx or 5xx.

- Assrt has no IMDb lookup. `GET /sub/search?q=…&cnt=15&filelist=1` searches for
  `Title Year` or `Series SxxEyy` with punctuation removed. Episodes with no results fall
  back once to the bare series title to reach season packs. A search makes at most two
  requests, and file lists arrive with the results, so search sends no detail requests.
- A result must contain the title in its video or native name. Movies whose names
  carry only other years are dropped. Episode results must name the requested season
  and episode, or be a pack that contains a file for it. Files for other episodes are dropped.
- Each subtitle file becomes a result. The file name sets its language. `chs`/`sc`/`简体`
  is `zh-Hans`, `cht`/`tc`/`繁体` is `zh-Hant`, and `eng`, `jpn`, `kor` are English,
  Japanese and Korean. Otherwise `m_langn` or `langlist` (`langchs`, `langcht`, `langeng`,
  `langjap`/`langjpn`, `langkor`) applies. A file with two languages, such as `chs&eng`,
  or a result with several listed languages is bilingual. `langdou` results with no
  other language are skipped.
- Automatic download requires a single-language file from a dotted release name that
  starts with the movie title and year, or matches the series title and exact episode. Season packs,
  bilingual files, results users voted machine-translated, and weaker title matches
  stay in Find for manual selection.
- The download ID is the subtitle ID, plus `-` and 16 hex digits of the file name's
  SHA-256 for a file inside a pack. Assrt link signatures expire, so Download calls
  `GET /sub/detail?id=…` once and fetches the link it returns. If Assrt cannot extract
  one file and redirects to its failure page (including HTTP 493), Constellarr fetches the archive
  once and keeps that file. Archives whose member names are not UTF-8 then fail.

#### Prijevodi-Online

Choose `prijevodionline` and enter an API key (`po_…`) from your Prijevodi-Online account.
The default endpoint is `https://www.prijevodi-online.org/api/v1`. Constellarr sends the key
as an `Authorization` bearer token. Catalog and translation lists answer anonymous requests, so Test reads
`GET /auth/me` and requires a signed-in member whose key may download translations.

- The supported languages are `hr`, `sr` (Serbian Latin, `sr-Latn`), `sr-cyr` (`sr-Cyrl`), `bs`, `cnr`, `mk`
  and `en`. Mixed (`mix`) and unknown (`??`) rows are skipped. A search for `sr` lists both
  scripts. Use `sr-Latn` or `sr-Cyrl` to select one script.
- For movies, `GET /movies?search=…` (one page of 50) must return the catalog IMDb ID, or exactly
  one movie with the same title or original title and release year. A different IMDb ID never
  matches. The `imdbId` filter is ignored by the API and not used. Then
  `GET /translations/movies?movieId=…&perPage=100` lists translations.
- For TV, `GET /series?search=…` resolves the series the same way with its premiere year,
  `GET /series/{id}/episodes` (one response for the whole series) finds the exact season and
  episode, and `GET /translations/series?episodeId=…&perPage=100` lists its translations.
  Rows whose release names another episode are dropped. There are no season packs.
- Lists stop after three pages of 100. Release names come from the movie row's `title` or
  the episode row's `name` and description, with `hearingImpaired`, `fps` and download counts.
  Results for a verified title can download automatically when their release agrees with the
  video. Machine-translated rows stay manual.
- A ticket for an unpurchased paid translation spends account tokens without confirmation.
  The API has no option to prevent a charge when issuing a ticket. Constellarr lists
  and downloads a translation only when the row is `approved`, published, not revoked, has a
  file, and is either `isPurchased` or `behindTokens: false` with a `price` of null or 0.
  Constellarr skips results without sufficient evidence of access.
- Download IDs are `movie-{id}` or `series-{id}`. Download reads
  `GET /translations/{movies|series}/{id}` for the title, then that title's list again, and
  checks the exact row before it requests a ticket. A forged or stale ID for a paid, revoked,
  unpublished or unlisted translation fails without a ticket. Download sends
  `POST /downloads/ticket` once and then `GET …/{id}/download?ticket=…` once with the key.
  Constellarr refuses redirects and does not retry either request. A refusal for `cooldown` or
  `daily_cap` pauses the provider until it lifts. A captcha, consent or block refusal is
  reported and never bypassed.
- The price could change between the check and ticket issuance. If the site reports a
  charge in `tokensSpent`, Constellarr reports the unexpected charge, stops the download
  and pauses the provider until midnight UTC. It cannot reverse the charge.
- Serbian results retain their script for archive selection and decoding.

#### Titlovi

Choose `titlovi` and enter your Titlovi.com username and password. The account needs
API access. The default endpoint is `https://kodi.titlovi.com/api/subtitles`. Parameters and
fields follow the Kodi add-ons
[service.subtitles.titlovi](https://github.com/deklica/service.subtitles.titlovi) and
[service.subtitles.titlovi-com-official](https://github.com/tturkalj/service.subtitles.titlovi-com-official).
Use HTTPS and avoid logging query strings at a proxy.

- Signing in with `POST /gettoken?username=…&password=…&json=true` returns `Token`, `UserId` and
  `ExpirationDate`. Tokens are cached in memory per endpoint and account until two hours
  before they expire (at most six hours), and a refused token is replaced once. Test always
  signs in afresh. HTTP 401 means wrong credentials, and 403 means an unverified account or
  disabled API access. Titlovi API requests never follow redirects, so the query cannot reach
  another host.
- Search reads `GET /search?query=…&lang=…&type=…&token=…&userid=…&json=true` for up to three
  pages (`pg`). Movies ask for types 1 (movie) and 3 (documentary). Episodes ask for type 2
  with `season` and `episode=0` and `episode=N` to include season packs. The API calls the
  languages `English`, `Srpski` (`sr-Latn`), `Cirilica` (`sr-Cyrl`), `Hrvatski`, `Bosanski`,
  `Slovenski` and `Makedonski`.
- Results carry no IMDb ID. The title, or a name after ` aka `, must contain the catalog
  title. Movies with another year are dropped. Automatic download needs the exact title and
  the movie's year, or the exact title, season and episode. Season packs (`Episode` 0) and
  longer titles stay manual. Titlovi reports no hearing-impaired or forced flag.
- Download IDs are `{type}-{id}`, plus `-latn` or `-cyrl` for Serbian. Download fetches
  `https://titlovi.com/download/?type=…&mediaid=…` without credentials and ignores the
  result's `Link`. A custom endpoint serves files from its own origin. A tiny page instead of
  a file reports a removed subtitle. Serbian results retain their script for archive selection and decoding.

#### HDBits

Choose `hdbits` and enter your HDBits.org username and passkey. The default site URL is
`https://hdbits.org`. Constellarr uses the JSON API that Bazarr, Prowlarr and Jackett use.
Each API request sends `username` and `passkey` in a JSON body. HDBits reports
failures in a `status` field, usually with HTTP 200. Status 4 or 5 means the credentials were
rejected. Other nonzero statuses are reported with their message, and HTTP 403 means the query
limit was reached. Test sends `POST /api/test`. The subtitle provider downloads only
subtitle files and leaves the built-in tracker settings unchanged.

- Movie searches send `POST /api/torrents` with `imdb.id` and categories 1 (movie) and 3
  (documentary). If no torrent matches, Constellarr searches by title. Episodes first try the series IMDb ID
  with category 2 (TV). The catalog has no TVDB IDs. HDBits can refuse IMDb lookups for TV
  (status 9) or titles it has not imported (status 8). When it does, or when nothing matches,
  episodes search the text `{series} SxxEyy`.
- Torrents with another IMDb ID are dropped. A movie torrent without the same IMDb ID needs the IMDb title and year
  on HDBits, or a name that begins with the title and year. TV torrents must match the series
  by IMDb ID or title, and the torrent name must identify the requested episode or its season pack.
- Constellarr makes at most one `POST /api/subtitles` per torrent, and at most eight per search. It reads
  single episodes before packs. Within each group it prioritizes matching release group, source and resolution.
  A nonzero status for one torrent skips that torrent. Credential, limit and transport failures end the search.
- Only `.srt`, `.ass`, `.ssa`, `.zip` and `.rar` files count. Extras, commentary and lyrics are
  skipped. The `forced` tag marks a forced track. HDBits and Legendas.net recognize `SDH`
  and `hearing impaired` in release names. They also recognize `CC` in HDBits subtitle titles
  and Legendas.net comments. HDBits uses some country codes, so `uk` is English (`en`),
  `br` is `pt-BR`, `gr` is Greek (`el`) and `se` is Swedish (`sv`). Other codes are read as
  language tags.
- The torrent name is the release. Subtitles from a verified single-episode or movie torrent
  can download automatically when their release agrees with the video. Season packs and
  multi-episode torrents require a subtitle that identifies one episode. An archive named
  for multiple episodes stays manual even if its title names just one. A different episode
  in either the subtitle title or its file name rules out the result.
- The download ID is the numeric subtitle ID. Download fetches `/getdox.php?id=…&passkey=…`
  from the configured site. HDBits requests never follow redirects, because Go resends a `POST`
  body on HTTP 307 and 308 and the download carries the passkey. Errors do not include the passkey,
  and transport errors drop the URL. A page or JSON reply in place of a file reports that the passkey
  was refused or that the subtitle is gone.

#### Legendas.net

Choose `legendasnet` and enter your Legendas.net email and password. The default endpoint is
`https://legendas.net/api/v1`, following the
[official API reference](https://desenvolvedor.legendas.net/reference/login). Legendas.net
has only Brazilian Portuguese (`pt-BR`), so a `pt` or `pt-BR` request uses it.

- Signing in with `POST /login` and a JSON `email` and `password` returns a one-hour bearer
  `access_token`. Constellarr caches it in memory per endpoint and account for 50 minutes. A
  refused token is replaced once, and Test always signs in afresh. Test reports the 15-a-day
  limit for free accounts (`user_type` 0). HTTP 401 at sign-in means wrong credentials or an inactive account.
  Requests never follow redirects, so neither the password body nor the token can reach another host.
- Constellarr spaces sign-ins at least 10 seconds apart and searches at least 2 seconds apart
  per endpoint. It also spaces downloads at least 5 seconds apart per account, applying the
  [movie download limit](https://desenvolvedor.legendas.net/reference/downloadmovie) to TV as well.
- Search reads `GET /search/movie` or `GET /search/tv` with `tv_season` and `tv_episode`,
  two pages of 25 at most. It first passes `imdb_id` (the series ID for episodes). The site's IMDb lookup can
  miss titles it has, so an empty answer is followed by a `name` search. Hits carry a TMDB
  ID but no year, language or IMDb ID.
- An exact release file name verifies a result even when several titles match. Otherwise,
  automatic selection needs a single TMDB ID among the candidates and either an IMDb match
  or a movie release that starts with the title and year. Other title matches stay manual.
  Episodes must match the season and episode exactly at search and download time. A comment or release containing `forced`
  or `foreign` marks a forced track.
- Download IDs are `m-{tmdb}-{id}` or `t-{tmdb}-{season}-{episode}-{id}`. Download repeats
  the search by TMDB ID (and episode) for up to four pages, stopping as soon as it finds
  the exact subtitle and its `path`. The path must be below `{endpoint}/download/movie/` or `/download/tv/`, keep
  the same `legenda_id`, and contain no `.` or `..` segments. Each segment is escaped again,
  including subfolders. A path outside that folder or on another host is refused.
- A spent daily quota comes back as HTTP 200 JSON with a message that names the account's
  email. Constellarr reports it as a quota without quoting it and pauses the provider until
  the next midnight in Brasília time (UTC−3). The site does not document the time zone. Other JSON
  replies are reported as a notice instead of a subtitle, and HTTP 404 means the subtitle is gone.

#### Subtis

Choose `subtis` for Spanish movie subtitles. The only setting is the API endpoint (default
`https://api.subt.is/v1`), and no account is needed. An `es` request of any region uses it, and
results are plain Spanish (`es`). Requests are spaced at least half a second apart per endpoint.

- Search sends only the video's base file name with its extension, never library folders. It tries
  `GET /subtitle/find/file/hash/{hash}` with the lowercase OpenSubtitles hash (skipped for files under
  64 KiB), `/subtitle/find/file/bytes/{size}` with the catalog size, `/subtitle/find/file/name/{name}`
  and finally the fuzzy `/subtitle/file/alternative/{name}`. Search stops at the first matching movie.
  A 404 reporting a missing subtitle counts as a miss, as does a filename the fuzzy lookup cannot parse.
- Answers with `is_valid: false`, a title `type` other than `movie`, another IMDb ID, or a
  `title_file_name` or `subtitle_file_name` that names another year after the title are dropped.
  Without both IMDb IDs, the title and year must match. The fuzzy lookup has returned the right
  title with a sequel's files, so these checks also apply to it.
- A hash answer counts as a hash match. A size or name answer can download automatically only with
  the same IMDb ID and a `title_file_name` equal to the video's file name. Fuzzy answers stay manual and
  never get hash credit.
- The download ID is the numeric `subtitle.id`. Download fetches `GET /subtitle/link/{id}` from the
  configured endpoint and ignores `subtitle_link`. API requests never leave the endpoint's origin.
  The official API's download may redirect only to HTTPS
  `yelhsmnvfyyjuamxbobs.supabase.co/storage/v1/object/public/subtitles/`, with no port or
  `..` segments. A custom endpoint serves files only from its own origin.
- Test looks up the all-zero hash and needs the JSON not-found answer.

#### Wizdom

Choose `wizdom` for Hebrew (`he`) movie and episode subtitles. The only setting is the site URL
(default `https://wizdom.xyz`), and no account is needed. Requests are spaced at least one second
apart per site and never follow a redirect to another origin.

- Search needs the movie's IMDb ID, or the series IMDb ID for episodes, and reads
  `GET /api/releases/{imdb}`. Wizdom has no title search and Constellarr adds no TMDB lookup,
  so titles without an IMDb ID are skipped. HTTP 404 or 500 means no subtitles. A reply whose `imdb`
  is another title is an error.
- Movies list `subs` directly. Episodes read `subs` by season and then episode, as objects keyed by
  number or arrays indexed by number. The `version` is the release; without one, resolution,
  format, codec and group are joined.
- Movie releases that name another year after the title are dropped. Episode releases that name
  another episode are dropped. Only a release that names exactly the requested episode can download
  automatically, and season packs or releases without an episode stay manual.
- The download ID is the numeric `id`. Download fetches `GET /api/files/sub/{id}` from the configured
  site, without a Referer. The ZIP goes through the shared archive handling. When it holds
  UTF-8 and Windows-1255 copies, both decode to the same UTF-8 text. A page, JSON or an empty body
  reports a removed subtitle.
- Test lists the subtitles of `tt0133093` and needs a reply naming that ID.

#### NapiProjekt

Choose `napiprojekt` for Polish (`pl`) movie and episode subtitles matched to the exact video file.
The only setting is the API endpoint (default `https://napiprojekt.pl/unit_napisy/dl.php`), and no
account is needed. Requests are spaced at least one second apart per endpoint and never follow a
redirect to another origin.

- NapiProjekt computes its file identifier only for Polish searches. It opens the video below its
  library root and hashes the first 10 MiB (or the whole shorter file) as lowercase MD5 once per
  search. It skips files when it cannot read the full sample.
- Search sends `GET {endpoint}` with the public file request fields `v=dreambox`, `kolejka=false`,
  empty `nick` and `pass`, `napios=Linux`, `l=PL`, the hash as `f` and the protocol's short
  secondary identifier as `t`. Titles, paths and file names are never sent. `NPc0` is a miss.
- The reply is the subtitle itself. It is decoded as UTF-8 or Windows-1250 and must parse as a
  subtitle before it is listed. MicroDVD `{start}{end}` lines are converted to SRT, with `|` as a
  line break and `{y:i}`-style tags removed. A leading `{1}{1}23.976` line sets the frame rate.
  Otherwise the stored probe's frame rate is used. Without either, the subtitle is not listed.
  Archives, HTML, other formats (such as MPL2) and malformed replies are errors, never matches.
- The file hash identifies the result across searches, downloads and blocklist entries.
  Search keeps no subtitle text. Download asks for the same hash again and repeats the checks
  and conversion with the current frame rate. A later `NPc0` reports the subtitle as removed.
- The catalog search on `www.napiprojekt.pl` is behind a browser check, so title search and the
  author filters are not supported.
- Test asks for the all-zero hash and needs the `NPc0` miss.

#### Napisy24

Choose `napisy24` for Polish and English movie and episode subtitles. Enter your Napisy24
username or email and password in Connections. The default site URL is `https://napisy24.pl`.
The [site rules](https://napisy24.pl/regulamin) require approval for bulk downloads, and
[developer API access](https://forum.napisy24.pl/viewtopic.php?t=142) requires application
registration. Constellarr uses the website for individual titles.

- **Find** and **Try another** can search Napisy24. Bulk and scheduled searches, upgrades and
  automatic replacement of machine translations skip it, even with `autoDownload` enabled.
- Search submits the title for a movie or `Title S01E02` for an episode to `/szukaj` without
  signing in. Each result must have a numeric ID, a UTF-8 SubRip link, a Polish or English
  flag and an exact title match. Movies need a matching year unless a year is missing and
  the IMDb IDs match. Conflicting IMDb IDs disqualify a movie. Episodes must match a single
  season and episode number because the site may list the episode’s IMDb ID instead of the
  series ID. When a subtitle lists multiple releases, Constellarr scores the one that best
  matches the video.
- **Test** and each download start a fresh session. Constellarr submits the site's sign-in
  form to `/cb-login` over HTTPS (loopback HTTP is allowed for testing). It checks for a
  logout control and the absence of the sign-in field. The session ends after the operation.
- Downloads use `/download?napisId=<id>&typ=sru`. ZIP archives and raw subtitles go through
  the shared archive and encoding checks. A web page returned as a download raises an error.
  Requests to the site are paced three seconds apart and redirects must stay on the same origin.

#### SuperSubtitles

Choose `supersubtitles` for Hungarian (`hu`) and English movie and episode subtitles from
feliratok.eu. The only setting is the site URL (default `https://feliratok.eu`), and no account is
needed. Requests are spaced at least two seconds apart per site and never follow a redirect to
another origin.

- Episodes look up the series with `GET /index.php?action=autoname&nyelv=0&term=<title>`. Exactly
  one listed show must have the series title, ignoring case and punctuation. A listed year that
  differs from the library's drops a show, and the year picks between shows that share a name.
  Otherwise the episode is skipped.
- `GET /index.php?action=xbmc&sid=<id>&ev=<season>&rtol=<episode>` lists the episode's subtitles,
  as an object keyed by row number or an array. When it lists nothing, the whole season is read
  again without `rtol`. `Magyar` is Hungarian and `Angol` is English. Rows must have a numeric
  `felirat`, the season in `evad`, and the episode in `ep` unless `evadpakk` marks a season pack.
  Rows whose name (`Show - 2x03 (release)`) or file name (`fnev`) points at another episode are
  dropped. Rows repeating an ID add releases to it.
- Movies read the first page of `GET /index.php?search=<title>&tab=film`. Each row's original title
  (`Title (Alternative) (year) (releases)`) must match the title or an alternative exactly, and
  the year must match when the library has one, which excludes sequels and remakes. The download
  link must be the relative `index.php?action=letolt` link with a numeric `felirat`. Rows for
  episode files are skipped. Subtitles marked `szinkronoshoz` (for the dubbed version) or named
  forced are listed as forced.
- When a subtitle lists several releases, Constellarr scores the one that best matches the video.
  Single episodes and movies matched with the year can download automatically after release
  agreement. Season packs and movies without a library year stay manual.
- Download sends `GET /index.php?action=letolt&felirat=<id>` to the configured site. Raw subtitles,
  ZIP and RAR archives go through the shared archive and encoding checks, which keep only the
  requested episode from a pack. A web page or an empty body reports a removed subtitle.
- Test looks up `Breaking Bad` and needs a non-empty list.

#### Subtitulamos.tv

Choose `subtitulamos` for English and Spanish TV episode subtitles. The only setting is the site
URL (default `https://www.subtitulamos.tv`), and no account is needed. Requests are spaced at
least one second apart per site and never follow a redirect to another origin.

- Search sends `GET /search/query?q=<series>`. Exactly one `show_name` must match the series title,
  with the year deciding between same-named shows as for SuperSubtitles. `GET /shows/<id>` opens
  an episode page. If the season and episode in `#season-choices` and `#episode-choices` are not
  selected, Constellarr follows only same-site `/episodes/<id>/<slug>` links. The final page must
  name the show and show the requested `(SxE)` numbers.
- `English` is `en`, `Español (España)` is `es-ES` and `Español (Latinoamérica)` is `es-419`; other
  languages are skipped. A version is listed only with a single `/subtitles/<id>/download` link and,
  if it has a progress bar, 100% progress. The version name lists release groups separated by `/`.
- Episodes are verified on the page, so results can download automatically after release agreement.
- Download sends `GET /subtitles/<id>/download`. A web page or an empty body reports a removed
  subtitle.
- Test searches for `The Last Ship` and needs a non-empty list.

#### TVsubtitles.net

Choose `tvsubtitles` for TV episode subtitles in many languages. The only setting is the site URL
(default `http://www.tvsubtitles.net`), and no account is needed. Searches and downloads travel
unencrypted on the default HTTP connection. Requests are
spaced at least two seconds apart per site and never follow a redirect to another origin.

- Search reads the show list at `GET /tvshows.html` and keeps it for 12 hours per site. Exactly one
  listed show must have the series title, with the first year in the list's year column deciding
  between same-named shows as for SuperSubtitles. If the site lists a `(US)`, `(UK)` or `(AU)` version and
  the library title omits that qualifier, the year must identify the series.
- `GET /tvshow-<id>-<season>.html` lists the season. Exactly one row must be numbered
  `<season>x<episode>` and link to `episode-<id>.html`. The episode page must link back to the same
  show and season, and its heading must name the show and episode.
- Each subtitle has a `/subtitle-<id>.html` link around `div.subtitlen`. Its heading must name the
  show and the same episode. The flag identifies the language using the site's codes.
  `br` is `pt-BR`, `gr` is `el`, `ua` is `uk`, `cn` is `zh`, `jp` is `ja` and `cz` is `cs`. The `rip` and
  `release` fields form the release (`HDTV-GROUP`), falling back to the heading's label.
- Episodes are verified on the pages, so results can download automatically after release
  agreement.
- Download sends `GET /download-<id>.html`. That page assigns the file link to `document.location`
  from quoted string parts. Constellarr reads only that literal form and never runs the script.
  It waits the page's one second, then fetches the link only if it names a ZIP file directly under
  `files/` on the configured site. Anything else, or a response that is not a ZIP archive, raises
  an error. The archive goes through the shared archive and encoding checks, which keep only the
  requested episode.
- Test reads the show list and needs at least one show.

#### Titrari.ro and Subtitrari-noi.ro

Choose `titrari` for Romanian and English subtitles, or `subtitrarinoi` for Romanian ones, for movies
and TV episodes. The only setting is the site URL (default `https://www.titrari.ro` and
`https://www.subtitrari-noi.ro`), and no account is needed. Both search by the movie's IMDb ID, or the
series' for an episode, so titles without one are not searched. Requests are spaced at least five
seconds apart for Titrari and two seconds for Subtitrari-noi per site, and never follow a redirect to
another origin.

- Titrari reads the advanced search page name from the home page's `Cautare avansata` link and keeps
  it for a day. It then sends `GET /?page=<name>&z5=<IMDb digits>&z8=<language>` with the site's other
  filters left open. `z8` is `1` for Romanian, `2` for English and `-1` for both, so one request
  covers every wanted language. Movies use the first 20 results. Episode searches read a second page when the site
  has one. A `get.php?id=<n>` link marks each subtitle. The same row must carry exactly one IMDb
  title link, through the site's `redirect.php?url=` link, and it must equal the wanted ID. It also
  needs exactly one language flag (`flags/1.gif` Romanian, `flags/2.gif` English). The following rows give
  the frame rate, download count, disc count and the uploader's comment. Movies on more than one
  disc are skipped. HTTP 429, or HTTP 404 with a "Too many requests" page, pauses the provider.
- Subtitrari-noi posts its own search form to `POST /paginare_filme.php` with
  `cautare` and `query_q` set to the IMDb digits, `X-Requested-With: XMLHttpRequest` and the
  site as `Referer`. Each `div#round` is one subtitle. Its download link must start with
  `<id>-`, which must also be the ID of its details link. The item needs the `steag_ro.gif` flag and
  exactly one IMDb link, which must equal the wanted ID. The uploader's note is the block after the
  item's `#bottom` spacer. Download links can embed another address, so only the numeric ID is kept.
  Download requests `GET /<id>-`, which the site serves whatever follows the dash.
- The release is the dotted release name in the comment that best agrees with the video, or the
  comment's first line. Neither site marks forced or hearing-impaired subtitles.
- An episode listing that names only the wanted episode, such as `S02E03` or `Sezonul 2 Episodul 3`,
  counts as an IMDb match. A listing for the wanted season (`Sezonul 2`, `S02`, `Sezoanele 1-5`), or
  one that names no season, is a season archive. It is shown with download ID `<id>:pack` and is
  never downloaded automatically from the listing alone. Listings that name only other seasons or
  episodes are left out. If no available episode listing matches the release, automatic search checks
  up to two season archives for a file named for that exact episode (`SxxEyy`). It skips known frame
  rate mismatches and tries the best matching releases first. Files named only for the episode inherit
  the listing’s release. The queued download reuses the archive for 15 minutes and extracts only the chosen file.
- Download takes the numeric ID only and refuses a web page. A season archive must be a ZIP or RAR
  archive. A lone subtitle without an episode in its name is refused. Shared archive checks select
  the requested episode.
- Test reads the Titrari home page's search link, or searches Subtitrari-noi for a well-known movie.

#### GreekSubs and GreekSubtitles

Choose `greeksubs` for Greek subtitles, or `greeksubtitles` for Greek and English ones, for movies and
TV episodes. The only setting is the site URL (default `https://greeksubs.net` and
`https://gr.greek-subtitles.com`), and no account is needed. Requests are spaced at least two seconds
apart per site.

- GreekSubs reads `GET /en/view/<IMDb ID>`, the movie's page or the series' page, whose canonical link
  must name the same ID. HTTP 404 means the site has no page for it. A series page links each episode
  page as `Season N Episode M`. Exactly one such link on the configured site must name the wanted
  episode. Season packs, other hosts and ambiguous links are ignored. The episode page must have the
  same canonical ID, a `Season N | Episode M` heading for the wanted episode and a link back to the
  series. Each Greek (`alt="el"`) row's `downloadMe('<id>')` button gives the subtitle ID. The row also
  gives the download count and release name. Movie rows naming an episode, and episode rows naming
  another episode, are left out. The download ID is `<page IMDb ID>/<subtitle ID>`.
- A GreekSubs download reads that page again in a fresh cookie session for its one-use `secCode`,
  checks the subtitle is still listed, and requests `GET /dll/<subtitle ID>/0/<secCode>` with the page as
  `Referer`. Redirects must stay on the site, and a web page in place of a file is refused. The code is
  never stored, logged or quoted in errors. If the site returns its download form, Constellarr
  submits only the four download fields to the same URL in the same session.
- GreekSubtitles reads the first page of `GET /search.php?name=<title> <year>` for a movie, or
  `<series> SxxEyy` for an episode. Each `td.latest_name` cell's first link must point to
  `subtitles.gr/subtitles/<slug>/<id>/`. The flag file names `el.gif` and `en.gif` identify Greek
  and English. The link's title attribute is ignored. The listing must name the title and,
  for a movie, the wanted year and no episode. For an episode it must name only the wanted episode.
  It is an exact match when it starts with the title, followed by the year or `SxxEyy`, with an
  optional matching year before `SxxEyy`. Other listings, and every movie without a year, are only
  shown for manual download. Listings whose download ID (`<id>/<slug>`) exceeds 128 bytes are skipped.
- A GreekSubtitles download requests `GET /getp.php?id=<id>` with the detail page as `Referer`.
  For the default site this goes to `https://www.greeksubtitles.info`, with
  `https://www.subtitles.gr/subtitles/<slug>/<id>/` as `Referer`. A custom site URL serves both
  itself. The file host redirects to its `/subs/` folder over plain HTTP. Constellarr follows only
  that folder on the same host, over HTTPS when the site uses HTTPS. The result must be a ZIP or RAR
  archive.
- Test reads a well-known movie's GreekSubs page and its download code, or searches GreekSubtitles
  for a well-known movie.

#### Vladoon Mooo and Bayflix

Choose `vladoonmooo` or `bayflix` for Bulgarian subtitles for movies and TV episodes. Neither is
enabled until it is added. The only setting is the site URL (default `https://vladoon.com/subs`,
where the older `vladoon.mooo.com/subs` now redirects, and `https://bayflix.sb`), and no account is
needed. Requests are spaced at least two seconds apart per site, send the site as `Referer` and ask
for JSON, and redirects must stay on the configured origin.

- Vladoon Mooo reads `GET /search-subtitles?q=<title>` for a movie, or `q=<series> SxxEyy` for an
  episode, and keeps `results` of the same `type` (`movie` or `tv`). A listing's `imdb_id` must equal
  the movie's or the series' ID. When either side lacks one, `original_title` or `title` must be
  exact and, for a movie, the year must match. If a search without an IMDb ID finds different IMDb IDs,
  every result stays manual. An episode listing must give the wanted `season` and either the wanted
  `episode` or an `episode_start`–`episode_end` range holding it. A range, or a listing without
  episodes, is a season pack. Listings whose `release_names` (one name or a list) all name other
  episodes are left out, and the release that best fits the video is shown. Constellarr ignores the
  title's `rating`. Downloads request `GET /download/<id>`, a ZIP archive.
- Bayflix reads `GET /api/subtitles/search?title=<title>`, with the series title for an episode, and
  reads its JSON list. The `title`, without an episode marker or a trailing year, must be exact, and a
  `media_type` of the other kind is left out. A movie listing must not name an episode or more than
  one CD (`CDs: N` in `description`), and its `release_date` year may differ by one at most. It is
  an exact match only with the same year. Without a year it is manual. An episode listing must name
  `SxxEyy` or `NxMM` for the wanted episode in its title, `release_name` (one name or a list) or
  `description`. It is exact when it names no other episode, and a pack otherwise. Season-only
  listings are left out. `FPS: N` in `description` gives the frame rate. Downloads request
  `GET /api/subtitles/download/<_id>`. A listed `subtitle_link` is used only when it is a plain path
  on the configured site, without a query, and is otherwise ignored for the ID route. The saved
  download ID is that path, so queued jobs never depend on another host or a session.
- An episode pack from either site is shown for manual download. An unattended search reads at most
  two pack archives, only when no episode listing fits the video's release, and pins the file named
  for the wanted episode. Automatic installation requires a file named for that exact episode.
- Test searches a well-known movie and needs at least one listing. HTTP errors are reported as is.
  The Bayflix contract follows the protocol other clients use and is covered by local fixtures only.
  Its public API answered HTTP 522 during development, so current availability is unconfirmed.

#### Nekur and subtitri.id.lv

Choose `nekur` or `subtitriid` for Latvian movie subtitles. Neither is enabled until it is added. The
only setting is the site URL (default `https://subtitri.nekur.net`, and `https://subtitri.do.am`, where
subtitri.id.lv is served), and no account is needed. Requests are spaced at least two seconds apart per
site and send the site as `Referer`, and redirects must stay on the configured origin.

- Nekur's search returned HTTP 500 during verification, so Constellarr reads the site's alphabetical
  list. It uses `GET /filmu-subtitri/<letter>/` for A–Z and `/filmu-subtitri/0/` for digits.
  Titles beginning with other letters are skipped. Each `td.title > a` must link
  `/filmu-subtitri/download/<32 lowercase hex>` on the configured site. The link text is the title, with
  the year in `.year` and other names, separated by ` / `, in `.original`. `td.fps` gives the frame
  rate. Downloads request that route, which returns a ZIP archive.
- subtitri.id.lv reads `GET /search/?q=<title>` in a cookie session. The site first redirects to the same
  address with `_ck=1`. Only `.eTitle` links named exactly like the movie (any ` / ` part) and pointing
  to a `/load/…-<entry ID>` page on the site are opened, at most three. A page gives its names in
  `.main-header`, the year in `#film-page-year`, the IMDb link in `#actors-page` and the download link
  `a.hvr`, which must be `/load/0-0-0-<entry ID>-20`. The download ID is the page route after `/load/`.
  A queued download can open that page in a fresh session, confirm the archive link and request the
  archive with the page as `Referer`.
- A listing's IMDb ID must equal the movie's. When either side lacks one, a listed name must be exact
  and the year must match. Conflicting IMDb links never match. If a search without an IMDb ID finds
  different IMDb IDs, every result stays manual.
- Neither site lists release names, so every result is shown for manual download with the title and
  year. An unattended search reads at most two archives of identified listings, skipping blocked files
  and known frame rate mismatches. It pins a file whose name starts with the exact title and year and
  agrees with the video's release, without another cut, a forced track or the wrong hearing-impaired
  variant. The queued download reuses the archive for 15 minutes and extracts only that file.
- Test reads Nekur's `t` list, or searches subtitri.id.lv for a well-known movie, and needs at least
  one listing. Tests use synthetic listings and archives.

#### Sous-Titres.eu and SubSynchro

Choose `soustitreseu` for French and English movie and TV subtitles, or `subsynchro` for French movie
subtitles. Neither is enabled until it is added. The only setting is the site URL (default
`https://www.sous-titres.eu` and `https://www.subsynchro.com`), and no account is needed. Requests are
spaced at least two seconds apart per site and send the site as `Referer`, and redirects must stay on the
configured origin.

- Sous-Titres.eu reads `GET /search.html?q=<title>`. A movie needs a `li.film > h3 > a` link to
  `/films/<name>.html` whose title, or French name after ` - `, is exact and whose `(year)` matches. A
  series needs a `li.serie` link to `/series/<name>.html` with the exact title. When two such pages
  are found, at most two are read and every result stays manual, because the site gives series no year.
- A title page lists `a.subList` links to `download/<token>/<archive name>` in the same folder, with
  `.lang img` alt `fr` or `en`. A bilingual archive lists both and gives one result per language. For
  episodes, `.episodenum` is `1×07` or `S1` for a season. The archive name must start with the series
  title followed by that episode or season, as in `Show.Name.1x07` or `Show.Name.S01`, which rules out
  spin-offs such as minisodes listed alongside. A season listing is a pack, and its archive must show
  which episode each file is for.
- The download ID is the folder, token and escaped archive name, with `:pack` for a season and `:fr` or
  `:en` for a bilingual archive. Downloads rebuild `/<folder>/download/<token>/<name>` from it alone.
  Listings whose ID would exceed 128 bytes are left out.
- A movie archive named for the exact title and year, or an episode archive for that episode, is
  identified. It is downloaded automatically when its name agrees with the video's release.
  Otherwise, an unattended search reads at most two archives, episode archives before season packs. It
  pins a file for the single episode, or a file named for the movie when the archive name is not. A
  bilingual archive's file must be tagged with the requested language, as in `.fr.srt`. This also
  applies to manual downloads.
- SubSynchro reads `GET /include/ajax/subMarin.php?title=<title>&year=<year>`. The site answers
  `{"status":200,"data":[...]}`, or an empty body for an unknown title. Each entry must have the exact
  French or original title (`titre`, also before ` - `, or `titre_original`) and the year in `date`.
  `telechargement` must be `/telecharger-le-fichier-<id_fichier>-<slug>.html` on the configured site. The
  download ID is `<id_fichier>-<slug>`. `release` (or `filename`) gives the release and `nb` the
  downloads.
- A SubSynchro release that starts with the exact title followed by the year, or by a word that is no
  year, is identified. A listed `.zip`, or a release naming another year, stays manual until an
  unattended search reads it. It reads at most two archives, and none when an exact listing already
  agrees with the video's release, then pins a file named for the title and year with an agreeing
  release. A queued SubSynchro download opens the movie listing in a fresh session and checks that
  the file is still listed before requesting it. Some links return HTTP 200 with a blank page or a
  notice. These downloads fail with a clear message and the response is never cached.
- Both providers reuse archives checked in the last 15 minutes without another request. Test searches
  a well-known title and needs at least one listing. Tests use synthetic listings and archives.

#### SubClub.eu

Choose `subclub` for Estonian movie and TV subtitles. It is not enabled until it is added. The only
setting is the site URL (default `https://www.subclub.eu`), and no account is needed. Requests are spaced
at least two seconds apart per site and send `<site>/jutud.php` as `Referer`. The site refuses downloads
with only its root as `Referer`. Redirects must stay on the configured origin.

- Movies use `GET /jutud.php?otsing=<title>`. Episodes use the form the site's own search help gives,
  `otsing=<series> 01x02`. Rows are the direct rows of `table#tale_list`. The second cell links
  `down.php?id=<archive ID>` on the configured site with the text `Title (year)` or
  `Title (year) [01x02]`. Both the displayed title and an optional `(Orig: …)` title can match.
  The fourth cell holds the IMDb link (`tt0000000` means none), the fifth the
  views and the seventh the frame rate, which may be blank or list several rates. When no movie row
  matches, the page's own next link is followed once, to page 2 of the same search.
- A movie row's IMDb ID must equal the movie's. When either side lacks one, the title must be exact and
  the year must match. An episode row must name the exact series title and the wanted season and episode,
  and its IMDb ID must not differ from the series'. Conflicting IMDb links never match. If a search without an IMDb
  ID finds different IMDb IDs, every result stays manual.
- For at most four matching rows, `GET /subtitles_archivecontent.php?id=<archive ID>` (64 KiB at most)
  lists the archive's files as `../down.php?id=<archive ID>&filename=<base64 name>` links. Only links on
  the configured site for that same archive with a plain `.srt`, `.vtt`, `.ass` or `.ssa` name are used,
  at most 20 per archive. Files tagged with another language and files for another episode are left out.
- The download ID is `<archive ID>/<file name>`, and `GET /down.php?id=<archive ID>&filename=<base64>`
  returns that file. Files whose ID would exceed 128 bytes are left out. A file named for the exact
  title and year, or for the single episode, is identified and downloaded automatically when its name
  agrees with the video's release. Other names stay manual.
- An empty list or a supported file without a usable direct link allows fallback to the whole archive.
  Lists containing only unsupported formats are skipped. The download ID is `<archive ID>`, and
  `GET /down.php?id=<archive ID>` returns the archive, often RAR. An unattended search reads
  at most two such archives, none when an eligible file already agrees with the video's release. It
  pins a file named for the title and year, or the single episode, that agrees with the video's release,
  without another cut, a forced track or the wrong hearing-impaired variant. Rows listing several frame
  rates stay manual.
- Removed archives can return HTTP 404 and removed files can return `Faili ei leitud.`. Both fail with
  a clear message. Archives checked in the last 15 minutes are reused without another request. Test
  searches a well-known title and needs at least one row. Tests use synthetic pages and archives.

#### Pipocas.tv

Choose `pipocas` for Portuguese, Brazilian Portuguese, English and Spanish movie and TV subtitles. It is not
enabled until it is added. Enter your Pipocas.tv username and password in Connections; the password is saved
as a secret. The default site URL is `https://pipocas.tv`, and sign-in needs HTTPS (loopback HTTP is allowed
for testing). Search and download pages are for signed-in members only.

- Sign-in reads `GET /login`, takes the `_token` of the form with a password field (or the `csrf-token` meta tag)
  and posts `_token`, `username` and `password` back to `/login` in a new cookie jar. The form must post to `/login`
  on the configured site. A page that still shows the sign-in form or `Cria uma conta` means the credentials were
  rejected; Constellarr then makes no further sign-in attempts with those credentials for 15 minutes unless **Test** runs.
  Test always signs in afresh. If the response lacks a logout link, Constellarr also checks access to the
  members-only subtitle page. A session is reused for up to an hour across searches and downloads. If a
  request is redirected to the sign-in page or gets HTTP 419, Constellarr signs in again once. Cookies stay in memory
  and redirects must stay on the configured origin.
- Searches are spaced at least five seconds apart per site, as in Bazarr. Sign-ins, subtitle pages and downloads
  are spaced one second apart. Each wanted language runs one search, `GET /legendas?t=rel&l=<filter>&page=1&s=<terms>`,
  where the terms are the movie title or `Series S01E02`. `pt` and `pt-PT` use the `portugues` filter (labelled
  `pt-PT`), `pt-BR` uses `brasileiro`, `en` uses `ingles` and `es` uses `espanhol`. Regional English and Spanish
  requests such as `es-MX` are not searched, because the site does not name the region.
- Results are `a.text-dark.no-decoration` links to `/legendas/info/<id>` on the configured site. A subtitle listed
  under two language filters is left out. One search opens at most ten subtitle pages, taking the top results
  from each language first. These pages give the release
  (`h3.title span.font-normal`), the hits (`span.hits.hits-pd div`) and a same-site `/legendas/download/<id>` link.
- A movie release must start with the exact title followed by the movie's year or by a word that is not a year,
  and must not name an episode. An episode release must name the wanted season and include the episode, and
  any series title it names must be exact. An explicit series year must agree with the catalog when known.
  A movie release with the title and year, or an episode release with the
  series title and only the wanted episode, is identified and can be downloaded automatically when it agrees with
  the video's release. Releases without the year or series title, and season packs, stay manual.
- The download ID is the download link's ID (letters, digits, `_` and `-`, at most 64 characters), so a queued job
  or a fresh process only needs to sign in and request `/legendas/download/<id>`. ZIP and RAR archives and raw
  subtitles go through the shared archive and encoding checks. A web page returned in place of the subtitle fails,
  and HTTP 404 means the subtitle is gone.
- The sign-in form and public sign-in redirect were checked against the live site. No account was available, so
  the signed-in search, subtitle and download pages are tested only with synthetic pages built from the Bazarr
  provider's selectors.

#### LegendasDivx

Choose `legendasdivx` for European and Brazilian Portuguese movie and TV subtitles. It is not enabled until it is
added. Enter your LegendasDivx username and password in Connections; the password is saved as a secret. The default
site URL is `https://www.legendasdivx.pt`, and sign-in needs HTTPS (loopback HTTP is allowed for testing). Search
and download pages are for signed-in members only.

- Sign-in reads the forum's `GET /forum/ucp.php?mode=login` in a new cookie jar. The form with a password field must
  post to `ucp.php?mode=login` on the configured site and carry a 32-character `sid`. Its hidden fields (`sid` and
  both `redirect` values), `username`, `password` and the `login` button are posted to `/forum/ucp.php?mode=login`.
  The site signs the account in when its phpBB `<prefix>_u` cookie holds a user ID other than the anonymous `1`;
  otherwise the credentials count as rejected and Constellarr makes no further sign-in attempts with them for
  15 minutes unless **Test** runs. Test always signs in afresh and spends no searches. A session is reused for up to an hour.
  A members' page answered with a sign-in prompt signs in again once. Cookies stay in memory, and redirects must
  stay on the configured origin.
- Every request, including sign-in, is spaced at least one second apart per site, as in Bazarr. Pages in ISO-8859-15
  are decoded; UTF-8 pages are read as they are.
- Each wanted language runs one search, `GET /modules.php?name=Downloads&file=jz`, and only the first page of
  results is read. `pt` and `pt-PT` use the Portugal filter 28, labelled `pt-PT`, and `pt-BR` uses the Brazil filter 29.
  Movies search `d_op=search&op=_jz00&form_cat=<filter>` with the IMDb ID as `query`, or the title without one.
  Episodes with a series IMDb ID search `d_op=jz_00&faz=pesquisa_episodio&idioma=<filter>&imdb=<digits>&temporada=<season>&episodio=<episode>`;
  without one, they use the movie search with `"series" s01e02` and the season and episode.
- Each `div.sub_box` gives the language from its `Idioma:` flag (`portugal` or `brazil`; other flags are skipped), the
  hits, the frame rate, the description (`td.td_desc.brd_up`) and the `div.sub_footer a.sub_download` link. A
  subtitle listed under both languages is left out.
- The page's `<!--pesquisas: N-->` counter reports the account's searches today. At 145 of the site's 150, as in
  Bazarr, the page's results are kept, no further language is searched, and the provider pauses as for a daily quota.
- The release is the description line or word that names the title. A movie needs the exact title followed by the
  movie's year, and an episode the exact series title with only the wanted episode, to be identified for unattended
  downloads when it agrees with the video's release; a different frame rate keeps it manual. A description that names
  the title with another year, or another season or episode, is left out. A release without the year or series title,
  a season pack, and a subtitle found by IMDb ID whose description does not name the title stay manual.
- The download link must be `/modules.php?name=Downloads&d_op=getit&lid=<number>` on the configured site.
  The only optional parameter is `username`, which must match the configured account. The download ID is the
  number, prefixed with `u` when the request needs the username. Queued jobs read it from the account at download
  time. ZIP and RAR archives and raw subtitles go through the shared archive and encoding checks.
  The site's HTTP 200 `Limite de downloads diário atingido` page pauses the provider until the daily quota resets;
  any other web page in place of the subtitle fails, and HTTP 404 means the subtitle is gone. An error page mentioning
  `bloqueado` pauses the provider for a day.
- The public sign-in form and signed-out search response were checked against the live site. No account was
  available. Signed-in tests use synthetic pages based on the Bazarr provider's selectors and the download
  route used by the [Kodi integration](https://github.com/highlandr/service.subtitles.legendasdivx/blob/Matrix/service.py#L474).

#### Titulky.com

Choose `titulky` for Czech (`cs`) and Slovak (`sk`) movie and TV subtitles. It is disabled until added in Connections.
Enter the username and password of a Titulky.com account with VIP access. The password is saved as a secret.
The default site URL is `https://premium.titulky.com`, and sign-in needs HTTPS (loopback HTTP is allowed for testing).

- Sign-in posts `LoginName` and `LoginPassword` to `/` with the site as Referer and leaves `PermanentLog` unticked.
  Success requires a cookie and an HTTP 302 redirect with `msg_type=i`. A notice mentioning `omezené` means
  the account lacks VIP access. A sign-in error with `msg_type=e` indicates rejected credentials.
  Constellarr waits 15 minutes before retrying rejected credentials or accounts without VIP access unless **Test**
  runs. Test always signs in afresh and reports VIP access. A session is reused for up to an hour. A sign-in
  prompt (`přihlašte`) or a page missing the expected listing, subtitle details and logout link triggers one
  new sign-in attempt. A notice mentioning `omezené`
  during a session means VIP access has lapsed. Cookies stay in memory, and redirects must stay on the configured origin.
- Every request, sign-ins included, is spaced at least one second apart per site. HTTP 429 pauses the provider.
- Searches need the movie's IMDb ID or the series IMDb ID for episodes. Each search sends one
  `GET /?action=serial&step=<season, or 0 for movies>&id=<IMDb digits with leading zeros>`. Redirects to the site's own
  title ID are followed. Each `h5` heading in `form.cloudForm` identifies an episode number (empty or zero for movies).
  Only `div.row` entries marked `pbl1` (approved) or `pbl0` (unapproved) under the requested heading are read.
  Each entry needs exactly one language, indicated by a `flag-CZ` or `flag-SK` image.
  The release is the text of the row's `./?action=detail&id=<number>` link
  on the configured site, and `???` means no release. A subtitle listed twice with different details is left out.
- Approved rows come first. When the video's frame rate is known, one search opens at most ten subtitle pages
  (`/?action=detail&id=<number>`) and reads the `div.ulozil` holding the `img/ico/Movieroll.png` icon, such as
  `23,976 fps`. A missing frame rate is treated as unknown. Rows beyond the ten-page limit and rows with a
  conflicting frame rate stay manual. If the site rate-limits a detail request, earlier results remain available.
- An episode release that names another season or episode is left out. One that names another series, a season pack
  or more than one episode stays manual. Movie releases naming an episode or a conflicting title and year
  stay manual. Unapproved rows always stay manual. Other rows are identified by the
  site's IMDb listing and can be downloaded automatically when they agree with the video's release.
- The download ID is the listed number, so a queued job or a fresh process only needs to sign in and request
  `/download.php?id=<number>` with the subtitle page as Referer. ZIP and RAR archives and raw subtitles go through the
  shared archive and encoding checks. A web page returned in place of the subtitle fails, and HTTP 404 means the
  subtitle is gone. An archive containing only an unsupported file fails the shared archive check. It does
  not establish that the account has reached a download limit.
- The public sign-in form and signed-out season page were checked against the live site. No VIP account was
  available, so the sign-in answers and the signed-in season, subtitle and download pages are tested only with
  synthetic pages built from the Bazarr provider's selectors.

#### Karagarga

Choose `karagarga` for English (`en`) movie subtitles. It is disabled until added in Connections. Karagarga signs in
to two origins with their own accounts: enter the site username and password and the forum username and password.
Both passwords are saved as secrets, and neither account's credentials are ever sent to the other origin. The default
site URL is `https://karagarga.in` and the forum URL `https://forum.karagarga.in`; both need HTTPS (loopback HTTP is
allowed for testing).

- The site sign-in reads `GET /login.php` in a new cookie jar. The form holding `login[password]` must post to
  `/login.php` on the site (its usual blank action does). Its hidden fields, with the `login[_token]` it carries (or the
  page's `csrf-token` meta tag when the field is empty), `login[username]` and `login[password]` are posted to
  `/login.php` with the site's Origin and the sign-in page as Referer. The session counts as signed in when the site
  sets a non-empty `pass` cookie and the answer no longer shows the sign-in form.
- The forum sign-in reads `GET /index.php?app=core&module=global&section=login` in its own cookie jar. The form holding
  `ips_password` must post to `/index.php` on the forum with `app=core&module=global&section=login&do=process` (a
  session `s` parameter is allowed and not sent back). Its current `auth_key`, `ips_username`, `ips_password` and
  `rememberMe=1` are posted to `/index.php?app=core&module=global&section=login&do=process` with the forum's Origin and
  sign-in page as Referer. The session counts as signed in when the forum sets `session_id` and a non-zero `pass_hash`
  and the answer no longer shows the sign-in form. A static `auth_key` is never used.
- An answer that still shows the sign-in form, or HTTP 401 or 422, means the credentials were rejected; Constellarr
  then makes no further sign-in attempts with them for 15 minutes unless **Test** runs. A sign-in form with a CAPTCHA
  fails with a clear message and is not worked around. Test always signs in afresh to both origins. Each session is
  reused for up to an hour. A page answered with the sign-in form, or HTTP 419, signs that origin in again once.
  Cookies stay in memory, and redirects must stay on the origin they started from.
- Every request, sign-ins included, is spaced at least one second apart per origin. HTTP 429 pauses the provider.
- Searches need the movie title and year. Each search sends `GET /pots.php?search=<title>&status=completed` to the
  site. In the `table[cellspacing=5]`, only rows with 11 cells are read: cell 2 must be `Title (Year)` (or
  `Title / Other title (Year)`) with the exact title and year, cell 6 must be `English`, and cell 10 must be marked
  approved and link to a forum topic as `index.php?showtopic=<number>` or `/topic/<number>-<slug>/` on the configured
  forum. A session parameter `s` is discarded. At most three topics are opened, each as `GET /index.php?showtopic=<number>`.
- In each `div.post.entry-content`, a `p`, `li.attachment` or `div` holding a `span.desc.lighter` download count and a
  link with a `strong` release name gives one subtitle. The link must be the forum's
  `index.php?app=core&module=attach&section=attach&attach_id=<number>` route; a session `s` parameter is dropped and
  any other parameter or origin leaves the link out.
- A release that starts with the exact title followed by the movie's year, and names no other cut, is identified by the
  approved request and can be downloaded automatically when it agrees with the video's release. Other releases stay
  manual.
- The download ID is `<topic>-<attachment>`, so a queued job or a fresh process only needs to sign in to the forum and
  request the attachment route with the topic as Referer. ZIP and RAR archives and raw subtitles go through the shared
  archive and encoding checks. A web page returned in place of the subtitle fails, and HTTP 404 means the subtitle is
  gone.
- The public sign-in forms of the site and forum were checked against the live origins; neither shows a CAPTCHA. No
  account was available, so the sign-in answers, the cookies that prove a session, and the signed-in request table,
  topic and attachment pages are tested only with synthetic pages built from the Bazarr provider's selectors. Before
  relying on it, sign in with real accounts and confirm that **Test** succeeds and that a search lists attachments.

#### Subf2m

Choose `subf2m` for movie and TV subtitles in many languages. It is disabled until added in Connections. The only
setting is the site URL (default `https://subf2m.co`), and no account is needed. Requests are spaced at least one second
apart per site and send only Constellarr's normal user agent. HTTP 429 pauses the provider, and results read before it
are kept.

- Each search sends `GET /subtitles/searchbytitle?query=<title>&l=` with the movie title or the series title. Each
  `li div.title a` linking `/subtitles/<title path>` on the configured site is a listed title. A movie needs
  `Title (Year)` with the exact title and year. An episode needs the exact series title and the wanted season, written
  `Series - First Season (2008)` or `Series - Season 1 (2008)`. Ordinals run to Twentieth. A season's year is its own
  and is not compared. The site can list the same title more than once, sometimes first as an empty page, so at most
  three titles are checked in order. Each language stops at its first usable match. If an IMDb ID is available,
  the search continues past unidentified pages to look for a confirmed match.
- For each listed title, `GET /subtitles/<title path>/<language>` is read for each wanted language, spelled as the
  site spells it, including `english`, `farsi_persian`, `arabic`, `albanian`, `bengali`, `brazillian-portuguese` (`pt-BR`),
  `bulgarian`, `burmese`, `chinese-bg-code` (`zh`), `croatian`, `czech`, `danish`, `dutch`, `estonian`, `finnish`,
  `french`, `german`, `greek`, `hebrew`, `hungarian`, `icelandic`, `indonesian`, `italian`, `japanese`, `korean`,
  `kurdish`, `latvian`, `lithuanian`, `macedonian`, `malay`, `malayalam`, `mongolian`, `norwegian`, `polish`,
  `portuguese`, `romanian`, `russian`, `serbian`, `slovak`, `slovenian`, `spanish`, `swedish`, `thai`, `turkish`,
  `ukranian`, `urdu` and `vietnamese`. Both `pt` and `pt-PT` select European Portuguese.
  A missing language page means no subtitles in that language. A missing search endpoint reports an error.
- The IMDb link in the page's `div.header h2` identifies the movie, or the series for a season page. A page naming
  another IMDb title, or several, is skipped. Each `li.item` gives one subtitle. Its `a.download.icon-download` must
  link `/subtitles/<title path>/<language>/<number>` for the same title and language. Language pages can list other
  languages, so the link decides the language. The `ul.scrolllist li` entries are the releases, and the
  `div.comment-col p` note is used when none is listed. `SDH` or `hearing impaired` there marks the subtitle HI. A forced or
  foreign marker identifies forced subtitles.
- A movie row whose releases all name episodes is left out. An episode row whose releases name only other seasons,
  episodes or series is left out. One whose releases all name only the wanted episode is exact. Any other episode row
  is a season pack whose download ID ends in `:pack`, and only a file named for the episode is taken from its archive.
  An archive with one file that names no episode is refused.
- Only rows on a page whose IMDb link matches the video's can be downloaded automatically. A movie row with releases
  naming the exact title and year or an exact episode row must also agree with the video’s release. Otherwise,
  an unattended search checks at most two movie or season archives. It pins a file
  named for the title and year, or for the single episode, that agrees with the video's release. Rows on a page
  without an IMDb link, and searches without the wanted IMDb ID, stay manual.
- The download ID is `<title path>/<language>/<number>`, so a queued job or a fresh process can rebuild every request.
  A download reads `GET /subtitles/<title path>/<language>/<number>`, whose `a#downloadButton` must link exactly
  `/subtitles/<title path>/<language>/<number>/download` on the configured site, then fetches that route. On the
  default site only, that request may redirect over HTTPS to `isubcdn.com`, the site's file host; no other host,
  port, plain HTTP redirect or other request may leave the site, and a custom site URL stays on its own origin.
  ZIP and RAR archives and raw subtitles go through the shared archive and encoding checks. Archives checked in the
  last 15 minutes are reused without another request. Test searches a well-known title and needs one listed title.
- The search, language and subtitle pages and the redirect to a ZIP file on `isubcdn.com` were checked against the
  live site with a normal user agent and TLS verification. Tests use synthetic pages and archives.

#### YIFY Subtitles

Choose `yifysubtitles` for movie subtitles in many languages. It is disabled until added in Connections. The only
setting is the site URL (default `https://yifysubtitles.ch`), and no account is needed. Requests are spaced at least
two seconds apart per site and send Constellarr's normal user agent, an HTML `Accept` header and the `Referer` a
browser would send. Redirects must stay on the configured site. HTTP 429 pauses the provider, a Cloudflare challenge
(`cf-mitigated: challenge`) is reported and never bypassed, and other HTTP 401 or 403 answers are reported as refusals.

- Only movies with an IMDb ID are searched, with `GET /movie-imdb/<IMDb ID>` and the site's home page as Referer.
  HTTP 404 means the site has no page for the movie. The page's IMDb link must name the same movie; a page naming
  another is skipped, and one without an IMDb link, such as a challenge page, is reported as an error.
- Each `table.other-subs tbody tr` is one subtitle. Its link must be `/subtitles/<slug>-yify-<number>` on the
  configured site. The `.sub-lang` name, lowercased with other characters turned into underscores, uses Subsource's
  language names, such as `farsi_persian`, `big_5_code` (`zh-Hant`) and `chinese_bg_code` (`zh-Hans`). Both
  `Brazilian Portuguese` and `Brazillian Portuguese` mean `pt-BR`, and plain `Portuguese` means `pt-PT`. Unknown
  languages are skipped. A request for `pt` includes both regions, while `pt-BR` and `pt-PT` exclude each other.
  `span.hi-subtitle` marks the subtitle HI even if the only subtitle in the archive lacks a filename marker.
  The rating cell becomes the result's rating.
- The link text lists one release per line. Constellarr skips episode names and scores the remaining release that
  agrees most with the video. Automatic searches skip rows that conflict with the profile's HI requirement before
  checking archives.
- Only rows on the matching IMDb page can be downloaded automatically. A row whose best release names the exact title
  and year must also agree with the video's release. Otherwise, an unattended search checks at most two archives
  and pins a file named for the title and year that agrees with the video's release.
- The download ID is `<IMDb ID>/<slug>-yify-<number>`. A download reads `GET /subtitles/<slug>-yify-<number>` with the
  movie page as Referer, whose `a.download-subtitle` must link exactly `/subtitle/<slug>-yify-<number>.zip` on the
  configured site, then fetches that archive with the subtitle page as Referer. HTTP 404 reports a removed subtitle.
  The ZIP goes through the shared archive and encoding checks, which pick the subtitle file for the video and skip
  other files. Archives checked in the last 15 minutes are reused without another request. Test reads a well-known
  movie's page and needs its IMDb link and at least one listed subtitle.
- In December 2026 the movie, subtitle and ZIP routes were checked against the live site with a normal user agent and
  TLS verification and answered without a challenge. Tests use synthetic pages and archives.

#### SubtitleCat

Choose `subtitlecat` for movie and TV subtitles in many languages. It is disabled until added in Connections, and no
account is needed. The settings are the site URL (default `https://www.subtitlecat.com`) and **Machine translations**,
`exclude` (the default) or `include`. Requests are spaced at least one second apart per site and send only
Constellarr's normal user agent. A search sends one search request and reads at most five release pages, so it makes
at most six requests. HTTP 429 pauses the provider, and results read before it are kept.

- SubtitleCat machine translates each uploaded subtitle into many languages and serves the translations like the
  upload. The search page names the uploaded language of each release, as in `(translated from English)`. Only the
  language with that English name is treated as the original. A release without that note, or with a name that
  matches no link or more than one link in the same language, has no verified original. As in Bazarr, other languages are
  machine translations and are excluded by default. With `include`, they are listed with
  `[machine translated from <language>]` (or `from an unknown language`) after the release. They stay manual
  and never replace a machine translation, so they never satisfy a profile automatically.
- Each search sends `GET /index.php?search=<title> <year>` for a movie, or `<series> S01E02` for an episode. The first
  link in each search row must point to `subs/<number>/<release>.html` on the configured site and name that release.
  Multiple releases can share a numeric folder. The site can list unrelated recent uploads, so a movie release
  must start with the exact title. A sequel number or a different year after a longer title rules it out.
  It must not name an episode. An episode release must name the exact series, the wanted season and the episode or a
  season pack. Unless translations are included, only releases uploaded in a wanted language are read. Pages are
  read in this order: wanted upload language, exact identity, and then release agreement with the video.
- A release page lists one `div.sub-single a#download_<language>` per language. Its link must be exactly
  `/subs/<number>/<release>-<language>.srt` on the configured site. The number often differs from the page's, even for
  the uploaded language. Language codes such as `en`, `pt` and `zh-CN` are kept with their region, and only codes
  matching a requested language and any requested region are listed. `SDH` or `hearing impaired` in the release marks it HI, and a forced or
  foreign marker marks it forced. The site lists no frame rate.
- Only an original whose release names the exact title and year, or the exact series and only the wanted episode,
  can be downloaded automatically, and only when its release agrees with the video's and names no other cut. Season
  packs, releases without a year, other cuts and translations stay manual.
- The download ID is `<page number>/<release>/<language>`, at most 128 bytes, so a queued job or a fresh process can
  rebuild every request. A download rereads the release page, requires the language's link to be that release's
  `.srt` route on the configured site, and fetches it. A missing page or link reports that SubtitleCat no longer
  has the subtitle, and a web page instead of the file is refused. Redirects may only change the numeric folder
  on the same site. The release name cannot contain path separators, queries or escapes. Files go through the
  shared encoding and subtitle checks. Test searches a well-known title and needs one listed release.
- The search and release pages and both original and translated files (HTTP 200, `application/octet-stream`, timed
  SubRip) were checked against the live site with a normal user agent and TLS verification. Tests use synthetic pages.

#### AnimeKalesi

Choose `animekalesi` for Turkish anime episode subtitles. It is disabled until added in Connections, and no account
is needed. The only setting is the site URL. Use the default `https://animekalesi.com` because the `www` host
redirects to a different origin. Requests are spaced at least one second apart per site and use Constellarr's
normal user agent. A search reads at most three pages covering the series list, season and episode.

- **Find** and **Try another** can search AnimeKalesi. The site lists no release, group or frame rate for an
  episode, so results are shown as `<series> <number>. Bölüm (S01E02)` with a title match. Bulk and scheduled
  searches, upgrades and automatic replacement of machine translations skip it, even with `autoDownload` enabled.
- Search reads `GET /tum-anime-serileri.html` and needs exactly one `ul.namelist li a` named like the series,
  linking `/anime_tanitim-<number>-<slug>.html` on the configured site. It then reads
  `/bolumler-<number>-<slug>.html`, with `?sezon=<season>` after season 1. The `h1` must read
  `<series> <season>. Sezon Bölümleri`, and only links in `div#elList ul#sezon<season>` count. A single list
  without a season ID headed `<series> Bölümleri` is eligible only for season 1. Each episode link must use
  the series slug in `/indir_bolum-<episode ID>-<slug>-<number>-bolum.html` and read `<series> <number>. Bölüm`.
- The site numbers episodes across seasons (season 2 can start at episode 27), so the wanted episode is the season's
  nth episode in numerical order. Season 1 must start at 1. A gap, repeated number, unreadable episode row or
  list shorter than the requested episode gives no result. Season splits that differ from the library's can
  still name another episode, so check the displayed episode number before downloading.
- The episode page's Turkish button, `div#main article div.card.epcard a.btn.green[data-alt-penceresi]`, must link
  `/sa-<episode ID>-indir` for the same episode. Video (`/s-…`) and other links are never followed.
- The download ID is `<episode ID>/<slug>-<number>-bolum`, so a queued job or a fresh process can rebuild every
  request. A download opens the episode page in a new in-memory cookie session, confirms the button and fetches the
  file with the page as `Referer`. Without that session the site redirects; the redirect is not followed and the
  download fails with an explanation. Page redirects must stay on the configured origin and land on a series list,
  season list or episode page. A missing page or button reports that AnimeKalesi no longer has the subtitle, and a
  web page instead of the file is refused. Files go through the shared encoding and subtitle checks.
- Test reads the series list and needs one series.
- The series list, season lists, episode page and the gzip-encoded UTF-8 SubRip file (HTTP 200,
  `application/octet-stream`) were checked against the live site with a normal user agent and TLS verification.
  Tests use synthetic pages.

#### AnimeSub.info

Choose `animesubinfo` for Polish anime movie and episode subtitles. It is disabled until added in Connections, and no
account is needed. The only setting is the site URL, `https://animesub.info` by default. Requests are spaced at least
one second apart per site and use Constellarr's normal user agent. A search reads one search page, at most nine title
list pages and at most three subtitle pages.

- Search reads `GET /szukaj?q=<title>` and needs exactly one result card with an `h2` named like the title and the kind
  `Film` for movies or `Serial TV` for episodes, linking `/anime/<slug>` on the configured site. The title page's `h1`
  must repeat the name and its `Typ` entry the kind. Only the first search page is read.
- The site numbers episodes from the series start (`Odcinek 101`) and states no year. Only season 1 episodes are
  searched, because later seasons cannot be mapped onto that numbering without guessing. The title list holds 20 rows
  a page in episode order, so an episode search reads the first page and then halves the remaining pages through the
  list's own `?page=` links, adding the neighbouring page when the episode starts or ends a page. A film reads only
  its first page and takes `Special` and `Odcinek 1` rows.
- Each row must link `/anime/<slug>/napisy/<subtitle>/pobierz` once. The subtitle slug must match the label
  `Odcinek <number>` or `Special`. Constellarr reads the subtitle pages for the three most downloaded results.
  Their headings must name the title and episode or `Special`, and the pages must still link the listed files.
  The pages provide the file name and format (`Advanced SSA (.ass) · 39 KB`), and the notes under `Opis`
  give the release when they quote exactly one video file name and the frame rate when they state exactly one value
  such as `23,976FPS`. Links in the notes and elsewhere are never followed.
- An automatic download needs a quoted release naming the exact series and only the wanted episode, or the exact
  movie title and year. The release must match the video without a conflicting cut or frame rate. The film listing
  alone gives no year. Results without enough evidence remain available in Find and Try another.
- The download ID is `<slug>/<subtitle>`, so a queued job or a fresh process can rebuild every request. A download
  rereads the subtitle page, which must still link the file, and fetches `/pobierz`. Text files are read as UTF-8 or
  Windows-1250. MicroDVD files, which count video frames, become SubRip with the frame rate the page states (or the
  file's own `{1}{1}` line), and are refused with an explanation when neither states one. Redirects must stay on the
  configured origin and land on a search, title or subtitle page. File redirects return an error.
  A missing page or file link reports that AnimeSub.info no longer has the subtitle, and a web page instead
  of the file is refused.
- Test searches for `Naruto` and needs one listed title.
- Search, title list pages (including `?page=` navigation), subtitle pages and the `application/octet-stream` ASS and
  MicroDVD files were checked against the live site with a normal user agent and TLS verification. Tests use synthetic
  pages.

#### AnimeTosho

Choose `animetosho` for subtitle tracks that AnimeTosho extracts from anime movie and episode releases. Bazarr's
Animetosho and AnimeTosho.net entries cover one service. Its old `feed.animetosho.org` host no longer resolves.
It is disabled until added in Connections, and no account is needed. The only setting is the API URL,
`https://feed.animetosho.net` by default. Feed, release and file requests share one pace of at least one second per
API URL and use Constellarr's normal user agent. A search reads at most two feed pages and three releases.

- Search reads `GET /feed/json?q=<title> S01E02&limit=25` for an episode or `q=<title>` for a movie. If an episode
  search finds no unblocked full subtitle and has release requests left, it tries the series title alone to find
  season packs. Only `complete` releases count. Leading `[Group]` tags are ignored. An episode release must name
  the series and season and either cover the season or include the episode. A movie release must start with
  the title and have a matching year or no year. Movies naming the right year take priority. Within each search,
  closer release matches come first, with ties in feed order.
- Each release is read with `GET /json?show=torrent&id=<release>`. Exactly one listed file must match
  the series, season and only that episode, or the movie title. Two such files skip the release. A
  single-file release lists its tracks on the release, and a pack lists them on each file, so only the matching
  file's own tracks are used. Episodes numbered from the series start (`Show 989`) are not matched, because no
  season can be read from them without guessing.
- Only `subtitle` attachments in SRT, ASS, SSA or WebVTT are offered, and only when the track states its
  `language_code` (ISO 639-2, such as `eng`, `fre` or `ger`). A Portuguese track labelled `[BR]` or `Brazil` is
  `pt-BR`. Tracks marked `forced` or labelled forced, foreign, signs or signs and songs count as forced. A track labelled `CC`,
  `SDH` or hearing impaired is HI.
- An automatic download needs the matched file to name the exact series and only the episode, or the exact movie
  title and year, without a conflicting cut, and the shared score must find release agreement with the video. Other
  results remain available in Find and Try another.
- The download ID is `<release>/<file>/<track>`, so a queued job or a fresh process can rebuild every request. A
  download rereads the release, which must still list the track for the same file, and fetches its link without the
  `?filename=` label. With the default API URL, links must use HTTPS on `storage.animetosho.net/attachments/<hex>/<hex>.xz`.
  A custom API URL must serve the same routes from its own origin. Redirects must stay on those routes, and feed
  redirects on `/feed/json` and `/json` of the API URL. Torrent, media and other links in the feed are never followed.
  Files are XZ compressed and are unpacked in process as a single stream with a 16 MiB dictionary and at most 8 MiB of
  output. A missing release, track or file reports that AnimeTosho no longer has the subtitle.
- Test searches the feed for `Naruto` and needs one listed release.
- The feed, release details (single files with tracks on the release, packs with tracks on each file) and XZ ASS
  and SRT files from `storage.animetosho.net` were checked against the live service with a normal user agent and TLS
  verification. Tests use invented releases and files.

#### TsukiHime

Choose `tsukihime` for subtitle tracks that TsukiHime extracts from anime movie and episode releases. It is disabled
until added in Connections, and no account is needed. The only setting is the API URL, `https://api.tsukihime.org/v1`
by default. API and file requests share one pace of at least one second per API URL and use Constellarr's normal user
agent. A search makes at most five requests: one catalog search, one release list and three release details.

- Search reads `GET /animes?q=<title>&limit=20&is_movie=1` for a movie or `is_movie=0` for a series. Search does not
  use AniDB, AniList or other IDs. An anime counts only when its kind matches and its `title` or `english_title` is the
  title, ignoring case and punctuation. For season 2 and later, the name must add `<n>`, `Season <n>`, `S<n>` or
  `<n>th Season`, with the right ordinal, and Constellarr never guesses episode offsets. A movie's `release_year` must
  match the movie's year when both are known. When a first season's title matches more than one anime, only the one
  from the series year counts. A title that still matches more than one anime finds nothing.
- Releases are listed with `GET /animes/<id>/episodes/<episode>?limit=50`, or `GET /animes/<id>?limit=50` for a
  movie. The response must name the same anime and episode, or a movie. Only `completed` releases for that episode
  with a wanted language in `sublangs` count. A release whose name gives another title, season, episode or year is
  skipped, since the catalog can list specials such as mini anime under an episode. Release names giving the title
  with the season and episode, or the title and year, come first, then closer matches with the video, with ties in API
  order. Leading `[Group]` tags are ignored.
- The best three are read with `GET /torrents/<release>`, which must still be `completed` and name the same anime and
  episode. Exactly one video file with subtitle tracks must match. A movie file must name the movie. For a single
  episode file with an abbreviated title, the release name can supply the full title. Explicit specials such as
  `S00E02` and conflicting season or episode numbers rule the file out.
  Absolute numbers, such as `Title - 30` for the second season's fifth episode, are skipped.
- Only attachments of type `1` in SRT, ASS, SSA or WebVTT with a recognized `info.lang` are offered.
  If a recognized language name in the track label contradicts that code, the track is offered under the
  label's language for manual selection only.
  Fonts and other attachment types are skipped, as are tracks with `cached: 0`, which are not extracted yet. Mirrored
  tracks omit `cached`. Portuguese marked `BR` or Brazil is `pt-BR`. Spanish marked `419`, `MX`, Latin or LatAm is
  `es-419`, and `ES` or Spain is `es-ES`. Chinese marked `Hant`, `TW`, `HK` or traditional is `zh-Hant`, and `Hans`,
  `CN`, `SG` or simplified is `zh-Hans`. Other regions are dropped. Tracks with a non-zero `forced`, or named forced,
  foreign, signs or signs and songs, count as forced. A track named `CC`, `SDH` or hearing impaired is HI. Each track's
  name is shown with the file name, so tracks in one language from different sources stay distinguishable.
- An automatic download needs the title with the season and only the episode, or the title and year, in the file or
  release name, without a conflicting cut. A first season may leave the season unstated. The shared score must also
  find release agreement with the video. Other results remain available in Find and Try another, including later
  season files that state no season.
- The download ID is `<release>/<file>/<track>`, so a queued job or a fresh process can rebuild every request. A
  download rereads the release, which must still be completed and list the same cached text track on the same file.
  Links in API responses are never followed, and torrents and media are never fetched. The file comes from
  `/attach/<ID>/<id>.xz`, or `/tosho/attach/<ID>/<id>.xz` for releases with `animetosho: true`, where `<ID>` is the
  attachment ID in eight uppercase hexadecimal digits and `<id>` is the decimal ID. With the default API URL, files
  use HTTPS on `storage.tsukihime.org`. A custom API URL must serve those routes from its own origin, below the API
  URL without its trailing `/v1`. API redirects must stay on the API's catalog and release routes, and file redirects
  on the storage routes. Files are unpacked like AnimeTosho's. A missing release, track or file reports that TsukiHime
  no longer has the subtitle. Error messages use only the status, never response bodies or URLs.
- Test searches the catalog for `Naruto` and needs one listed anime.
- Live checks covered the [API description](https://api.tsukihime.org/openapi.json), movie and episode searches,
  multiple seasons, and mirrored SRT and ASS downloads. Tests use invented anime, releases and files.

#### Jimaku

Choose `jimaku` for Japanese subtitles from Jimaku.cc, which lists one entry per anime or live-action movie or season.
It is disabled until added in Connections. It needs the API key from a free Jimaku account's page, sent as the raw
`Authorization: <key>` header (no `Bearer` prefix) on API requests only. The API URL is `https://jimaku.cc/api` by
default. API and file requests share one pace of at least one second per API key and use Constellarr's normal user
agent. A search makes at most three requests.

- Search reads `GET /entries/search?query=<title>&anime=true` and then `anime=false`. For season 2 and later, the
  query is `<title> <season>`. Results are fuzzy, so an entry counts only when it is not `unverified`, its `anime`
  flag matches the search, its `movie` flag matches the video's kind, and its `name`, `english_name` or
  `japanese_name` is the title. For season 1, the name may also add `1`, `Season 1`, `S1` or `1st Season`.
  For later seasons, the name must add `<n>`, `Season <n>`, `S<n>` or `<n>th Season`, with the right ordinal.
  Constellarr never guesses episode offsets. A title that matches more than one entry, including an anime and a
  live-action entry, finds nothing. Search does not use AniList or TMDB IDs.
- Files are listed with `GET /entries/<id>/files?episode=<n>`, or without `episode` for a movie. The API's episode
  filter is a guess from file names, so each name is checked again. A name with `SxxEyy` must match the season and
  only that episode. Without one, a name with season wording such as `Season 2` or `S2` must match the season. The
  name's episode numbers, such as `- 05`, `[05]`, `E05`, `05v2` or `第05話`, must be only the wanted episode. Title
  numbers, years, resolutions, codecs, bit depths and audio channels are not read as episodes. A file for another
  season or episode is skipped. A file without an episode number is offered only in Find and Try another. A movie
  file naming another year, or naming an episode, is skipped.
- Only SRT, ASS, SSA and WebVTT files, and ZIP or RAR archives, between 500 bytes and 8 MiB are offered. For an
  episode, an archive is offered only when its name names the episode. 7z and other archives are skipped, along
  with WhisperAI or other AI-generated files. Files whose last tag group, such as `.en` or `[JPSC]`, lists another
  language, alone or with Japanese, are also skipped. All results are Japanese. A name tagged `CC`, `SDH` or hearing
  impaired is HI, and one tagged forced, foreign or signs is forced.
- An automatic download needs a file naming only the wanted episode, or the movie's year, without a conflicting cut.
  The shared score must also find release agreement with the video. Other results remain available in Find and Try
  another.
- The download ID is `<entry>/<digest>`, where the digest is the first 128 bits of the file name's SHA-256 in hex. It
  stays short for long Japanese names, and a queued job or a fresh process can rebuild every request. A download
  relists the entry's files without `episode`, and the same name must still be listed. Its `url` must be exactly
  `<site>/entry/<entry>/download/<name>` on the API URL's origin. `<site>` is the API URL without its trailing
  `/api`, so the default is `https://jimaku.cc`. A custom API URL must serve files the same way. The file is fetched
  from that route without the API key. Links with credentials, queries or fragments, links for another entry,
  links on other origins, and redirects of any API or file request are refused. A missing entry or file reports that
  Jimaku no longer lists the subtitle, and a web page instead of the file is refused.
- HTTP 401 and 403 report a rejected API key. Error messages use only the status, never response bodies or URLs.
  Each response's `x-ratelimit-remaining`, `x-ratelimit-reset-after` (seconds, which may be fractional) and
  `x-ratelimit-reset` (UNIX time) headers are read. When none remain or HTTP 429 arrives, the API key's requests
  wait for the reset, or five seconds when none is given. A request that gets HTTP 429 is repeated once after a wait
  of up to ten seconds. A longer wait pauses the provider until the reset, which is capped at one day.
- Test searches `Naruto` and needs the API key to be accepted.
- Live checks covered the [API description](https://jimaku.cc/api/openapi.json), the anonymous HTTP 401 with
  rate limit headers, and two public SRT downloads. Authenticated search and file listing were tested with
  invented entries and files.

#### Subsarr

Choose `subsarr` for movie and TV subtitles from a Subsarr server you already run, a self-hosted archive of Subscene
subtitles. It is optional and disabled until added in Connections. Its only setting is the required server URL, the
base address that serves `/api/v1`, with no default and no public fallback. A path such as
`https://proxy.example/subsarr` behind a reverse proxy is kept. Saving rejects a URL that is not http(s), carries
credentials, a query or a fragment, or already ends with `/api/v1`. A row without a URL can be saved as a draft but is
not configured: it is never searched, tested or downloaded from and sends no requests. Subsarr has no account, so no
credentials are sent. Requests to one server are paced at least half a second apart, use Constellarr's normal user
agent and refuse redirects to another origin.

- Test reads `GET /api/v1/info` and needs its `name` to be `subsarr`.
- Search reads `GET /api/v1/languages` once to find the exact spelling used by the archive. For example, the
  server treats `english` and `English` as different filters. Regions other than Brazilian Portuguese search
  the base language.
- Each available language gets up to two requests to `GET /api/v1/subtitles/search`, each limited to 100 results.
  Movies use `imdb_id` alone because the importer leaves the year field at zero. Constellarr checks years in
  titles and releases locally. Episodes use the series' IMDb ID with `season` and `episode`.
  When there is no IMDb ID or no usable match, the provider searches by title with the same episode filters.
- The server's episode filter is a text match such as `S01E02` in the releases or file name, so every result is
  checked again. `releases` may be a list, a string or null, and the file name stem counts as a release. Results with
  another IMDb ID, an ID that is not a UUID, another language, a Subscene title naming another season or year, a
  movie release naming an episode or another year, or an episode release naming another season or episode are
  skipped, as are unsupported formats such as SUB and empty ZIP listings. Title matching recognizes years and
  seasons in both original and imported names, such as `Show - First Season`, `Show First Season` and `Show Season 13`.
  `hi` and an SDH tag mark hearing-impaired subtitles, and a forced or foreign tag marks forced ones.
- Automatic downloads require a matching IMDb ID or an exact title with no competing IMDb IDs. A movie without
  a matching ID also needs a matching year in the title or a release. An episode must be identified individually.
  Constellarr scores the best matching release against the video and checks the file name for conflicting details.
  Conflicting cuts, season packs and multi-episode releases remain manual in Find and Try another.
- Downloads use `GET /api/v1/subtitles/<id>/download` below the configured URL with the listed UUID. The search's
  `download_url` is never used. A missing subtitle reports that Subsarr no longer has it, a web page or JSON document
  instead of a file is refused, and errors give only the HTTP status, never response bodies.
- Movie and episode searches and downloads were verified against a local Subsarr server with invented
  V1 and V2 archives. The automated tests use sanitized fixtures.

#### SubsDump

Choose `subsdump` in Connections to search a self-hosted SubsDump archive of Subscene subtitles. Enter the base
address that serves `/api/v1`, including any reverse proxy path such as `https://proxy.example/subsdump`. Constellarr
has no default server or public fallback. You can save a draft without an address. It sends no requests until
configured. Use HTTP or HTTPS and omit credentials, queries, fragments and the `/api/v1` suffix.

If your server requires an API key, Constellarr stores it as a secret and sends it in the `X-API-Key` header.
Changing the server URL requires entering the key again. Constellarr refuses redirects to another origin and
spaces requests at least half a second apart.

- Test reads `GET /api/v1/info`. It needs the name `SubsDump`, API version `v1` and a server that has finished
  preparing its archive, and reports whether the server requires the API key. HTTP 401 or 403 reports that the key is
  missing or rejected, and HTTP 503 that the server is still preparing its archive.
- Languages use the server's ISO 639-3 codes, such as `eng` and `fas`, and `por-BR` for Brazilian Portuguese. Other
  regions search the base language, and languages the server does not list are skipped without a request.
- Each language gets up to two requests, each limited to the first 100 results. Movies with an IMDb ID use
  `GET /api/v1/movies/<imdb>/subtitles` and episodes with the series' IMDb ID use
  `GET /api/v1/series/<imdb>/seasons/<season>/episodes/<episode>/subtitles`. Without an ID, or when it finds nothing
  usable, the provider searches `GET /api/v1/subtitles` by title with `media_type`, the year or the season and episode.
  The server uses the video file name and movie year to rank results. Season zero is supported for specials.
- The response's media year, season and episode repeat the request, and a title search matches every title that
  starts with the given text. Constellarr therefore ignores those fields and checks each record's own IMDb ID, title,
  language and releases. The server finds `S01E2` inside `S01E20`, so every release is parsed again. Records without an
  available archive, with another IMDb ID or language, a title naming another season or year, a movie release naming an
  episode or another year, or only releases naming other episodes are skipped. Title matching recognizes years and
  seasons as Subsarr does. `hearing_impaired` and an SDH tag mark hearing-impaired subtitles, and a forced or foreign
  tag marks forced ones.
- Automatic downloads require a matching IMDb ID or an exact title with no competing IMDb IDs. A movie without
  a matching ID also needs a matching year in the title or a release. Every release of an episode must name that
  episode alone. Constellarr scores the best matching release against the video and checks it for conflicting details.
  Conflicting cuts, season packs and records that also list other episodes remain manual in Find and Try another.
- Downloads use `GET /api/v1/subtitles/<id>/archive` below the configured URL, with the numeric ID from the search.
  Constellarr ignores links from the response and picks the matching episode from the original ZIP. The server's
  `content` route can select a larger file belonging to another episode. Constellarr rejects non-ZIP downloads
  and reports missing or unusable archives without exposing error response bodies.
- The v1 HTTP routes were verified locally with the upstream application, an in-memory set of invented records
  and test ZIP files. Automated tests use sanitized fixtures.

#### Whisper

Choose `whisperai` in Connections to generate subtitles from a video's own audio with your own
[whisper-asr-webservice](https://github.com/ahmetoner/whisper-asr-webservice) server, as Bazarr's Whisper provider
does. **Downloading a Whisper result sends that audio track to the server.** Generating a feature film can take a
long time, especially on a CPU. Constellarr has no default server, installs no model and does not need this service.
Enter the address that serves `/asr`, including any reverse proxy path such as `https://proxy.example/whisper`. Use
HTTP or HTTPS and omit credentials, queries and fragments. You can save a draft without an address. It sends no
requests until configured. If the server sets `API_KEY`, Constellarr stores the key as a secret and sends it in the
`X-API-Key` header. Changing the server URL requires entering the key again. Constellarr follows no redirects, so
neither audio nor the key can reach another address. The transcription timeout bounds each generation and defaults
to 180 minutes (5 to 1440).

- Whisper is available in **Find** only. Scheduled and bulk searches, upgrades and **Try another** never use it, and
  Find lists choices from the stored audio track information without contacting the server.
- Results are labelled "Generated by Whisper" and name the audio track and task. An audio track tagged with the
  wanted language is transcribed. English can also be translated from another tagged track when no track is tagged
  English. Whisper translates only into English. Untagged tracks, and tracks tagged `mul`, `mis`, `zxx`, `sgn` or
  `art`, are offered with language detection. You can select an untagged original track for English translation
  even if another track is tagged English. Tracks in unsupported languages are skipped. A video
  whose tracks were never probed gets one result that chooses the track when downloading. Results use the base
  language without a region and are never forced or hearing-impaired.
- The download job probes the job's own library video again and accepts only a result that the current audio tracks
  still offer for the requested language. Changed tracks, other languages, regions, forced or hearing-impaired
  requests are refused before any audio is sent. The download extracts the chosen track with ffmpeg into a temporary
  16 kHz mono WAV file, streams it to `POST /asr?task=…&language=…&output=srt&encode=true` as `audio.wav`, and deletes
  it afterwards. Detection first sends a 30-second raw PCM clip from a third of the way into the track to
  `POST /detect-language?encode=false`. It then transcribes matching audio or translates it into English, and
  otherwise fails without installing a wrong-language subtitle. Detection below 50% confidence also fails.
- The response must be SRT of at most 8 MiB with at least one cue. Generated subtitles skip automatic timing and are
  not upgrade candidates. Removing one blocks only that track and task for the video.
- Test sends `POST /detect-language` without audio. The service checks the API key before rejecting the missing
  file with HTTP 422. A service without `API_KEY` accepts any key, so Test reports that the key was accepted or is
  not needed. HTTP 401 or 403 reports a rejected key, HTTP 503 a busy server or one still loading its model.
  Errors come from the status alone and never include the address, response bodies or file paths.
- Local tests against the upstream service with the tiny model verified transcription of synthetic speech,
  language detection and selection of a second audio track. Automated tests use a local fixture and generated tones.

The official APIs can link to files on the provider’s own domain, including hosts such
as `www.betaseries.com`, `file0.assrt.net` and `titlovi.com`, and the default Subf2m site redirects its file downloads to `isubcdn.com`. Custom endpoints can serve files only
from their own origin. This also applies to redirects. For HTTPS endpoints, Constellarr upgrades
plain HTTP links to HTTPS and refuses plain HTTP redirects. Requests for these file links omit account credentials, and errors never include link parameters. Constellarr never downloads from a URL
supplied by the client.

### Provider archives

Before timing and publishing, `prepareDownload` reads ZIP and RAR archives in memory.
Limits are 200 members, 8 MiB per member and 64 MiB unpacked in total. Nested archives
are rejected. Archive paths are never used as destinations on disk.

For episodes, Constellarr looks for a matching season and episode among the
`.srt`, `.vtt`, `.ass` and `.ssa` files. It accepts an unnumbered subtitle only when
it is the sole candidate. It skips conflicting language tags and forced tracks for
full-dialogue requests. A three-letter code without a two-letter equivalent or
`DV` can also be part of a title or release, so it only counts as a language when
requested. For Serbian, the selector skips files marked for the other script and prefers
names marked for the requested script, such as `.cyr.`, `.cir.` or `.lat.`.
A standalone `.sdh` indicates hearing-impaired subtitles unless the
requested language is Southern Kurdish (`sdh`). It prefers matching forced and hearing-impaired flags,
then a language tag, an exact video name and finally the closest release match. The upgrade digest covers
the bytes saved to disk.

### Text encodings

Downloads, uploads, timing, translation and preview use the same decoder. A byte-order
mark (BOM) selects UTF-8 or UTF-16 LE/BE. Without a BOM, valid UTF-8 is preserved.
For other text the subtitle language determines the legacy code page. A provider’s Serbian script tag determines the code page even for a generic `sr` request.

| Languages | Code page |
| --- | --- |
| bg, be, mk, ru, sr, sr-Cyrl, uk | Windows-1251 |
| bs, cnr, cs, hr, hu, pl, ro, sk, sl, sr-Latn | Windows-1250 |
| el / tr / he | Windows-1253 / 1254 / 1255 |
| ar, fa | Windows-1256 |
| et, lt, lv / vi / th | Windows-1257 / 1258 / 874 |
| Western European (en, fr, de, es, it, pt, nl, Nordic, ca, …) | Windows-1252 |
| zh / ja / ko | GB18030 / Shift_JIS / EUC-KR |

Sidecars take their language from the filename. Non-UTF-8 text without a BOM needs
a known code page. The decoder rejects NUL bytes, replacement characters and files
over 8 MiB before or after decoding. Saved subtitles use UTF-8 without a BOM and
LF line endings. Timing helpers read private decoded copies. Reading or previewing
a sidecar leaves the original intact until a tool saves a result.

### Matching

Every search also sends the video's OpenSubtitles hash (`moviehash`: the file size plus the
64-bit little-endian word sums of its first and last 64 KiB) when the file is readable and at
least 64 KiB, and reads the provider's `moviehash_match` flag.

Results score from 0 to 100, and each carries `matchedBy`, shown beside the score in Find:

- `hash`: the provider matched the file's hash. The score is 100.
- `release`: the release group, source, resolution, or edition parsed from the result's
  release name (or file name) agrees with the video's file name.
- `title`: the result is for the movie or episode, with no release evidence.

Language, region, the forced flag and the hearing-impaired filter determine eligibility.
Release agreement earns most points (group 25, source 15, resolution 10, edition 10).
A different edition costs 40 points. A frame rate mismatch costs another 40 when
both rates are known.
Format and region add a few points. `any` gives both kinds of subtitles equal weight.
`prefer` adds 10 points for hearing-impaired files and breaks ties between hash matches
before downloads and rating. The stored probe supplies the video frame rate. Searching never starts
ffprobe, so a file probed before frame rates were recorded counts its frame rate as unknown
until the file changes.

To fill a missing language automatically, a result must reach `cutoffScore` (default 60)
and match the video hash or have at least one agreeing release field plus a verified
IMDb ID. Subs.sab.bz and Subsunacs also accept an exact release file name in place of
the IMDb ID, and Subvault accepts a series matched by title and year. Subs.ro and SubX
results need a dotted release name in the description. BetaSeries results need a file
named for the episode, and Assrt results need the release evidence described above.
Prijevodi-Online results need the title verified by IMDb ID or title and year, and Titlovi
results need the exact title with the movie's year or the exact episode. HDBits results need a
verified torrent as described above, and season pack subtitles must name the episode.
Legendas.net results need a single TMDB title found by IMDb ID, a release with the title and year,
or the video's exact file name. Pipocas.tv results need a release with the exact title and movie year, or the
exact series title and only the episode. LegendasDivx results need the same, read from the subtitle's description.
Titulky.com results need an approved listing found by IMDb ID under the wanted episode heading, with a release that
names no other year, title or episode. Karagarga results need an approved English request with the exact title and
year, and an attachment named for the title and year with no other cut.
Subtis results need a hash match, or the IMDb ID and the
video's exact file name. Wizdom results need the IMDb ID and, for episodes, a release naming the
episode. NapiProjekt results are always hash matches. Napisy24 results are never downloaded
automatically. SuperSubtitles results need one show matched by exact title (and year where it
decides) and the single episode, or the exact movie title and year. Subtitulamos.tv and
TVsubtitles.net results need one show matched by exact title and the episode verified on its page.
Titrari.ro and Subtitrari-noi.ro results need the IMDb ID and either a listing naming only the
episode or a season archive holding a file named for it. GreekSubs results need the exact IMDb page,
and for episodes the one linked page verified for the episode. GreekSubtitles results need a listing
that starts with the exact title followed by the year, or by the single episode. Vladoon Mooo results
need the IMDb ID, or an exact title and movie year when no ID is listed, and either a listing for only
the episode or a season archive holding a file named for it. Bayflix results need the exact title and
movie year, or the exact series title and a listing naming only the episode or an archive file named
for it. Nekur and subtitri.id.lv results need the IMDb ID, or the exact title and year, and an archive
file named for the title and year with an agreeing release. Sous-Titres.eu results need the exact title
and movie year, or the exact series title and the episode or its season, and an archive named for them
or a verified file in it. SubSynchro results need the exact title and year and a release named for them. SubClub.eu results need
the IMDb ID, or the exact title and movie year, or the exact series title and episode, and a listed file or a
verified archive file named for them. Subf2m results need a page whose IMDb link matches the video's, and a
listed release for the movie or only the episode, or a verified archive file named for them. YIFY Subtitles results
need the movie page whose IMDb link matches the video's, and a listed release or verified archive file named for the
title and year. SubtitleCat results
need the uploaded original, not a machine translation, with a release naming the exact title and year or the
exact series and only the episode. AnimeKalesi results are never downloaded automatically. AnimeSub.info results need
subtitle notes naming one video release of the exact series and only the episode, or of the exact title and year.
AnimeTosho results need the release's one matching file to name the exact series and only the episode, or the exact
title and year. Jimaku results need the one verified entry for the title and season, and a file naming only the
episode, or the movie's year. TsukiHime results need the one catalog anime for the title and season, and a release or
file naming its title with the season and only the episode, or the title and year. Upgrading preserves
stored cutoffs except for the old default of 55, which
becomes 60, and values above 100, which become 100. A provider download stores its `score` and `matchedBy` with the sidecar,
where they survive rescans and renames. Automatic timing keeps them. Another save to the
same path, such as a manual sync, upload, or extraction, clears them.

### Removed results and upgrades

Provider downloads store their `providerId` and `fileId`. Retiming keeps that identity so
deleting the file still blocks it. Migration 049 recovers the identity of earlier downloads
from the latest finished job that installed them at the same path. Those files lack an
original content digest and are never upgraded.

- Deleting a provider download adds that provider file to the video's `subtitle_blocklist`.
  Automatic searches, upgrades and **Try another** skip it. A manual search returns it under
  `removed` instead of `results`, and Find shows it dimmed as **Removed earlier** with **Allow
  again**. Downloading it is refused (409) until it is allowed again. Removing the video drops
  its list. The list belongs to the video, so it survives renames, rescans and a replaced file.
- **Try another** removes the download the same way, recycles it, and searches that language
  variant again. It queues the best remaining result at or above `cutoffScore`, even when
  automatic downloads are off. If nothing qualifies, it says so and leaves the language
  missing. The wanted row records the search so the scheduler does not repeat it at once.
- `upgradeDays` defaults to 7, accepts up to 30 days, and turns upgrades off at 0. Starting
  the day after a provider download, including a selection in Find, the scheduler checks
  the variant at most once a day. It remembers the last check across restarts. A hash beats
  a release, which beats a title. Only a strictly better eligible match replaces a download.
  The old file goes to the recycle folder even when the new one has a different format.
  Replacements record an `upgraded` history entry. A hash match ends the search. Other
  replacements start a new window.
- Automatic work never overwrites a subtitle placed by hand, uploaded, extracted or saved
  after review. A queued upgrade checks the original provider identity and file content
  before downloading and again before publishing, so same-size edits are safe. Automatic
  downloads also check for files saved at the target path while the job was waiting.
  If the file changed, the job finishes as `kept ...` without writing.

## Synchronization

### Automatic timing

**Sync timing automatically** under Profiles → Subtitle languages is on by default.
With `autoSync` on, a provider download that did not match by file hash is aligned to the video's
audio in the same job. The job reports `Downloading`, then `Syncing`. It uses the `audio` mode
below with the configured `maxOffsetSeconds`, `minScore` and `qualityMaxOffsetSeconds`
guards. Only cue timing changes. The sidecar keeps its format, dialogue and match details
and records `syncOffsetSeconds` and `framerateCorrected`. The title's subtitle list shows them,
for example "Synced −1.2 s".

Forced subtitles are too sparse to align, so they keep their timing, as do downloads when
`ffsubsync` or `ffmpeg` is unavailable. A rejected or failed alignment keeps the downloaded
file as it was. In each case the download still succeeds, and its history entry and the
job's `result.syncSkipped` give the reason. Subtitles already on disk are not synced.

### Advanced timing

For subtitles from a different release, open **Timing → Reference** on the file to
correct. Pick another subtitle that already matches the video, turn on **Advanced
timing**, then choose **Preview timing**. The reference can be in any language.
To use an embedded subtitle, extract and save it first. Check the shifts near
scene changes before choosing **Save**. The reference stays untouched.

The API accepts `mode: "advanced"`, `path`, and `referencePath` on the sync endpoint.
Advanced timing always stages changes for review, even if `preview` is false.
If the timing gain is too small, the job finishes without creating a preview.
An unreliable match fails with a reason. Saving checks for edits to the original
dialogue and formatting. No AI or cloud access is needed.

Constellarr gives local helpers numbered SRT copies containing only timestamps
and cue labels. It compares standard ffsubsync, a frame rate search, split
alignment for different cuts, and confident LAPSE results when available.
A nonzero minimum ffsubsync score excludes LAPSE because its scores use a
different scale. All attempts share the configured timeout.

Candidates must keep every cue in order and respect the offset and frame rate
limits. The comparison samples dialogue across the track, measures the distance
to nearby reference cue starts, and refines small shifts where neighboring
samples agree. At least 60% of sampled starts must fall within one second, and
the mean error capped at two seconds per sample must improve by at least 80 ms.
Only timestamps in the original document change. This method needs full,
ordered dialogue tracks within six hours. Sparse forced tracks and unrelated
cuts may lack enough matching dialogue.

### Other timing modes

`offset` and `fps` rewrite timestamp fields in-process. `audio` and `reference`
run `ffsubsync` with a video/audio reference or a reference subtitle. Helpers
use fixed arguments through `exec.CommandContext`, a configurable timeout,
process group cancellation, and 64 KiB of captured output.

```
ffsubsync <reference> -i <input> -o <output> --max-offset-seconds N --output-encoding utf-8
  [--skip-sync-on-low-quality --min-score S --quality-max-offset-seconds Q]
  [--max-framerate-deviation D] [--no-fix-framerate --skip-infer-framerate-ratio] [--gss] [--vad M] [--ffmpeg-path DIR]
```

- `maxOffsetSeconds` bounds the search; `minScore` and `qualityMaxOffsetSeconds` enable the
  low-quality guard. A rejected alignment fails the job and nothing is published, even though
  ffsubsync still writes an unmodified output file on rejection.
- `audioStream` is optional: omitted or negative means automatic. An explicit index extracts
  that embedded audio track with ffmpeg (bounded by `sync.audioReferenceSeconds`) first.
- `audioStream >= 0` extracts a bounded mono 16 kHz WAV with `ffmpeg` first, then syncs
  against it; otherwise the video is passed directly for VAD.
- `ffmpeg`/`ffprobe` also power `GET .../streams` and embedded subtitle extraction
  (`-map 0:s:N -f srt`). Temporary files live in the system temp directory and are removed.
- Scans and `GET .../streams` reuse stored audio and subtitle tracks until the file's path,
  size or modification time changes. With embedded counting enabled, each scan probes up
  to 50 files. Missing variants stay `pending` until the file is checked, so automatic searches
  wait for that check. Failed probes wait 24 hours before retrying. Without `ffprobe`, the streams
  endpoint returns an empty list and only sidecars count.
- Embedded stream variants come from the stream disposition plus title tokens (`SDH`, `HI`,
  `hearing impaired`, `forced`), so extracting an English SDH track stages `video.en.hi.srt`
  and a forced Korean track writes `video.ko.forced.srt`; the flags survive preview, apply, and
  direct extraction alike.
- When `ffsubsync` is missing, the service returns an actionable unavailable error naming
  the helper path setting; it never reports a fake success.
- Provider requests carry a finite client timeout, and a redirect that would replay the
  `Api-Key`/`Authorization`/`X-API-Key`/`X-Subs-Api-Key`/`X-BetaSeries-Key` header to another origin is refused (same-origin redirects such as
  signed download links still work).
- Verified against the bundled real helper `ffsubsync 0.5.1` plus `ffmpeg 9.0.2`: reference
  sync, the default `subs_then_webrtc` VAD, an explicit `--vad webrtc` audio pass,
  `--ffmpeg-path`, low-quality rejection, and embedded stream extraction/audio extraction on a
  1080p MKV. ffsubsync's rich logger hard-wraps long warnings, so metric and low-quality
  parsing normalizes the log before matching. `--vad` accepts the 0.5.x names including
  `subs_then_webrtc`, `subs_then_auditok`, and `subs_then_silero`.

## Translation

Translation uses the shared OpenAI-compatible provider configured once under
Connections → AI (`/api/v1/ai/config`). The server injects it through
`subtitles.Options{Translator: ...}` (see `cmd/constellarr/shared_translator.go`); an injected
translator always wins. `ai.enabled` is the "Allow subtitle translation" switch, shown under
the AI provider in Settings › Connections: it saves without any endpoint or model of its own,
the page keeps it off until a shared provider exists, and the service refuses to queue or run a
translation while it is off. The translation budgets and chunking keep their stored values and
defaults without a screen of their own. The Translate tab says which of the two is missing. The old
`ai.baseURL`/`ai.apiKey`/`ai.model` fields are still accepted from older clients but are
dropped: they are neither returned nor stored.

Cues are chunked by characters and count; the model must return
`{"language": "...","cues":[{"id","text"}]}`.

Integrity rules enforced before anything is saved:

- every requested cue ID appears exactly once; extra, duplicate, or missing cues are rejected
- the reported language must match the requested language (region-tolerant)
- timestamps and cue order are never sent to the model and are byte-identical in the output;
  only cue text fields are replaced, so formatting outside the text stays byte-exact
- inline markup (`<i>`, `{...}`) and uppercase bracketed labels such as `[MUSIC]` must survive
- invalid replies are retried at most twice with a corrective instruction, then the job fails
  closed with no partial output

Budgets (`ai.maxRequests`, `ai.maxTotalTokens`, `ai.maxTokens`, `ai.maxCharacters`) abort a
job when exceeded. Translations started by hand are staged as `subtitle_outputs` and must be applied
through `POST /api/v1/subtitles/outputs/{id}/apply` (atomic publish with recycle) or discarded.

### Automatic translation

In Connections, configure the shared AI provider and turn on **Allow subtitle translation**
before enabling **Translate when nothing is found** (`ai.autoTranslate`, off by default).
Starting with the third automatic search attempt for a missing language, Constellarr can
queue a translation if the search finds no usable result. A search that returns only
provider errors cannot trigger a translation. If all providers are paused, the search
waits without counting an attempt.

Constellarr looks for a text subtitle in another language, trying the profile's languages
in order, then English, then any other language. A sidecar takes priority over an embedded
track of equal rank. FFmpeg extracts embedded text tracks to a private temporary file.
The source must match the forced flag and hearing-impaired requirements. Image subtitles
and machine translations are ineligible.

The daily limit (`ai.autoDailyLimit`) defaults to 20 automatic jobs and accepts 1 to 1000.
Each job counts on the UTC day it enters the queue, even if it later fails, skips work or
is cancelled. The usual translation budgets also apply. When the daily limit is reached,
the next search checks again. Manual translations still require review.

The job checks that automatic translation is enabled and the language is still missing.
It saves the result beside the video with source `translated`, shown as **Machine translated**
on the title page. Deleting the translation prevents automatic translation of that variant
again for the same video file. A replacement import can qualify again.

A machine translation counts as present for the profile cutoff and the Wanted list.
Automatic searches continue on the usual schedule. With automatic downloads enabled,
a provider result that meets `cutoffScore` can replace the translation regardless of match
class or upgrade window. Results from Subs.sab.bz, Subsunacs, Subvault, Subs.ro, SubX,
BetaSeries, Assrt, Prijevodi-Online, Titlovi, HDBits, Legendas.net, Subtis, Wizdom and SuperSubtitles
must still be verified.
Constellarr checks the file digest before replacement to protect edits and moves the
original translation to the recycle folder.

## Subtitle languages per title

Movies and series store their subtitle selection in `subtitleProfileId`. An empty value follows
the default profile (`defaultProfileId`, else the first profile). A profile ID selects that
profile, and `none` turns subtitles off. Episodes always
use their series' choice, including episodes imported later. The catalog adapter passes the
choice with each video, so scans, imports and manual searches derive the wanted rows from it.

Changing a title's choice calls `SubtitleProfileChanged` through `movies.LibraryObserver`,
which recomputes the wanted rows of every affected video with a file at once; `none` clears
them, and searching such a title needs explicit languages. A profile that a movie or series
selects cannot be deleted (409).

The web UI edits profiles under **Profiles → Subtitle languages** in Movies and TV, together with
the default profile, **Download subtitles automatically** (on sets `enabled`, `autoSearch` and
`autoDownload`; off clears `autoSearch`), **Minimum match score** (`cutoffScore`), **Look for better subtitles for**
(`upgradeDays`), **Sync timing automatically** (`autoSync`) and **Count subtitles inside the video file**. A **Subtitles** select sits beside the quality profile in the
movie and series settings, both add dialogs, the Explore and request add options, and the movie
bulk edit.

For existing API clients, `status=unmonitored` still selects titles with subtitles off.
The library and detail responses derive `monitored` from the title's selection.

Migration 046 replaces the per-video `subtitle_assignments` table. An existing profile with the
reserved ID `none` gets a new ID and keeps its references. A movie keeps its assigned
profile, or `none` when the assignment was unmonitored. A series takes the most common choice
among its assigned episodes, counting an unmonitored episode as `none`. Ties prefer a profile
over `none`, then the lowest profile id (an empty id, the default, sorts first). Titles
without assignments keep the default. Wanted rows marked `ignored` are dropped and the first
scan after startup recomputes the rest.

## Title pages

Subtitles are managed where the title lives; the URL stays on the movie or series.

- A movie's Library tab lists its subtitles under the main file: one row per embedded track
  and sidecar with language, forced/HI flags and origin, then each missing wanted variant
  (`Missing`, next try, and the last failure in red), then running subtitle work with progress.
  **Manage subtitles** and the **Subtitles** menu item open the subtitle sheet in place to find,
  upload, download, delete, retime, translate or extract; closing it returns focus to the control
  that opened it.
- A series' episode rows with a file show their subtitle languages (`CC EN BG`) and mark missing
  ones. All episodes load through one `GET /subtitles/series/{id}` request. An episode's menu opens
  the same sheet, and the series and season menus offer **Search missing subtitles**.
- Uploads accept `.srt`, `.vtt`, `.ass` and `.ssa` with a language and forced/HI choices. The file
  is validated and published like a provider download (`video.language[.forced][.hi].ext`,
  replacing and recycling an existing file of that variant).
- Deleting a sidecar moves it into `root/.recycle` like a replaced file, removes its row,
  recomputes wanted variants and records a `deleted` history entry. A deleted language that the
  profile still wants can be downloaded again by automation, but never the same provider file.
- A provider download offers **Try another**, which swaps it for the next best match at or above the cutoff
  and follows the download in the sheet.

## Wanted and Home

Movies › Wanted and TV › Wanted switch between **Releases** and **Subtitles**. Subtitles lists
titles that still miss a wanted language (movies by title, episodes under their series), with
the missing variants and the next try or the last failure; a row opens the subtitle sheet on
Find in place. Its count joins the Wanted tab's count. Lists page 50 titles at a time through
`GET /subtitles/wanted` and reload on the `subtitles` event topic, so saving a subtitle updates
both tabs.

Home › Needs attention shows **N subtitles to review** for staged outputs, linking to the first
title. It also shows failed subtitle tasks, with the first three visible and an option to show
more. A later task of the same kind for that video and language replaces the earlier failure.
`GET /subtitles/attention` returns up to 50 failures, newest first.

The scan is the **Subtitle scan and search** job in System health, where it can also be run by
hand. Scan, search and retry intervals, provider timeout, translation limits, timing tuning and
helper paths keep their stored values and defaults; helpers are found on `PATH` when no path is
set. Old links keep working: `#subtitles` opens Movies › Wanted › Subtitles,
`#subtitles?kind=movie&id=X` opens that movie with its subtitle sheet, and
`#subtitles?kind=episode&id=X` opens the episode's series.

## Automation

The movie and TV services report library changes through `movies.LibraryObserver`, which
`cmd/constellarr` wires to the subtitle service:

- An imported or replaced file is reconciled in the background (sidecars, embedded tracks,
  wanted rows), its earlier search attempts are cleared, and its wanted variants are searched
  at once. The import never waits for this or for a provider.
- A rename rewrites the stored sidecar paths and keeps the probe result for the moved file.
- Removing a movie, series or hand-added episode deletes its subtitle rows; files stay on disk.
- A changed subtitle choice recomputes wanted rows at once, as described above.

Each saved subtitle (provider download, sync, extraction, applied review) adds a
`subtitle-saved` entry to the movie's or series' history and asks Jellyfin to rescan, like an
import; a failed refresh is recorded as well.

`Start` schedules a library scan every `scanMinutes` (default 1440, stored values are kept)
to reconcile drift, and searches due wanted variants. A running migration blocks every
automatic search, import-triggered ones included.
Each profile requests one subtitle per language and an additional forced track when
`languages[].forced` is set. The cutoff stops searches once enough languages are satisfied.
The `hearingImpaired` preference applies to full dialogue. Forced tracks can be plain
or hearing-impaired. For full subtitles, the default `any` accepts both kinds,
`prefer` favors hearing-impaired results, `avoid` excludes them and `require` accepts
only those results. Existing `hi: true` choices load as `prefer`. Hearing-impaired files
keep the `.hi` suffix.

New profiles enable `skipAudioLanguages`. Existing profiles keep it off unless selected.
A matching audio language suppresses full subtitles but leaves forced subtitles eligible.
Audio matching uses the base language, ignores untagged tracks and works even when
embedded subtitles do not count. Both rules share the same stored track probe.

With `autoDownload` enabled, Constellarr queues the highest-scoring eligible result
that reaches `cutoffScore`. A variant with no usable result is
searched again after `retryMinutes` (default 60), then 6 hours, a day, and weekly after that.
A new file, a change to the selected language profile, or a newly available provider resets
the wait. While every provider for a video is paused, its variants wait for the first one to
resume without counting an attempt. Due variants are searched newest import first
(`subtitle_wanted.imported_at`, the latest import time of the title's files). Wanted rows
are recomputed on every scan, and `satisfied`/`cutoff`/`ignored` variants are not searched;
`translated` variants are, as described under Automatic translation.

## HTTP API

All routes are below `/api/v1`. Errors use `{"error": "..."}`; typed failures map to 400
(invalid/unsafe), 404, 409 (conflict/not configured/budget), 422 (cue integrity, language,
low-quality alignment), 429 (quota/rate limit), 503 (missing helper), 504 (timeout).

| Method | Route | Purpose |
| --- | --- | --- |
| POST | `/subtitles/scan` | start an inventory scan (202; 409 when one is running) |
| GET | `/subtitles/wanted` | `{items, total}`: titles missing wanted variants with those variants; `kind` (`movie`, `episode`, both when empty), `limit` (1–200, default 50), `offset` |
| GET | `/subtitles/attention` | `{review, reviewVideo, failed}`: staged outputs awaiting review and unresolved failed jobs |
| GET | `/subtitles/history` | history; optional `kind`, `id`, `limit` |
| GET | `/subtitles/jobs`, `/subtitles/jobs/{id}` | durable jobs (add `?active=1` for open ones) |
| POST | `/subtitles/jobs/{id}/cancel` | cancel a queued or running job |
| GET | `/subtitles/provider-types` | registered provider types and their settings fields |
| GET | `/subtitles/providers`, POST `/subtitles/providers/test` | provider health; test one unsaved provider |
| GET/PUT | `/subtitle-config`, POST `/subtitle-config/test` | configuration; secrets are write-only |
| GET/PUT | `/subtitle-profiles`, DELETE `/subtitle-profiles/{id}` | language profiles |
| GET | `/subtitles/{kind}/{id}` | detail: sidecars, wanted, staged outputs, history, active jobs |
| POST | `/subtitles/{kind}/{id}/search` | provider search; optional `languages` override; `removed` lists blocklisted results apart from `results` |
| POST | `/subtitles/{kind}/{id}/try-another` | `{path}`: blocklist and recycle a provider download, then queue the next result meeting the cutoff; `{job?, message}` |
| DELETE | `/subtitles/{kind}/{id}/removed/{providerId}/{fileId}` | allow a removed provider result again |
| POST | `/subtitles/{kind}/{id}/download` | queue a provider result download; `score` and `matchedBy` from the result are stored with the sidecar; 409 for a removed result |
| POST | `/subtitles/{kind}/{id}/sync` | queue an offset, fps, audio, reference, or advanced sync |
| POST | `/subtitles/{kind}/{id}/translate` | queue an AI translation (staged for review) |
| POST | `/subtitles/{kind}/{id}/extract` | extract an embedded subtitle stream |
| GET | `/subtitles/{kind}/{id}/streams` | embedded tracks: the main video stream with its `fps`, then audio and subtitle tracks |
| GET | `/subtitles/{kind}/{id}/file?path=...` | download the original sidecar bytes, or add `&preview=1` for decoded UTF-8 text |
| DELETE | `/subtitles/{kind}/{id}/file?path=...` | recycle a sidecar of the video and forget it |
| POST | `/subtitles/{kind}/{id}/upload` | install a file: `fileName`, base64 `data`, `language`, `forced`, `hi` (201 with the sidecar) |
| POST | `/subtitles/search-missing` | `{movieId}` or `{seriesId, season?}`: search missing variants now; returns `{"queued": n}` (409 without a provider) |
| GET | `/subtitles/series/{id}` | per-episode `sidecars`, `embedded` tracks and `wanted` rows for every episode with a file |
| GET | `/subtitles/outputs/{id}`, POST `/subtitles/outputs/{id}/apply`, DELETE `/subtitles/outputs/{id}` | review staged subtitles |

`kind` is `movie` or `episode`. Library items and details report `profileId`, the profile in
effect or `none`, and episode videos carry `seriesId`.

## Persistence

`subtitle_config`, `subtitle_profiles`, `subtitle_sidecars`, `subtitle_blocklist`,
`subtitle_wanted`, `subtitle_history`, `subtitle_jobs`, `subtitle_outputs`,
`subtitle_failures`. A finished job carries a structured `result` (sync mode, `offsetSeconds`,
`scale`, `cues`, `track`, `outputId`, `syncSkipped`) for clients. Jobs and outputs are durable, so translation and download work survives
a restart; running jobs are requeued at startup. Configuration rows loaded from the database
are filled with the same defaults as a fresh seed, so a stored zero (for example
`sync.maxEmbeddedStreamIndex`, default 64) behaves like an unset value. Job and output state is
always available through `GET /api/v1/subtitles/jobs/{id}` and `GET /api/v1/subtitles/outputs/{id}`
even when a browser dialog was reloaded or closed.

Manual `POST /api/v1/subtitles/scan` runs under the service context and is tracked, so `Close`
cancels it and waits for it to finish; scans launched after shutdown are refused. A restore that
drains HTTP and then stops workers cannot leave a subtitle scan writing to the database.

## Permissions

The UI gates itself with the central permissions: inventory, detail, history, jobs, wanted,
streams, series state, and file reads need `subtitles.read`; search, search-missing, download,
try another, allow again, upload, file delete, sync, translate, extract, scan, job cancel, and output apply/discard need
`subtitles.write`; subtitle
configuration, language profiles, and provider settings need `settings.read` /
`settings.write`. Accounts without `settings.read` never request configuration,
provider, or profile endpoints. These permissions are enforced by
`internal/auth/permissions.go` before the subtitle handlers run.

## Verification

- `go test ./internal/subtitles/` runs provider `httptest` contracts, cue-integrity and
  adversarial-path tests, offset/fps rewrites, scripted helper runs, and (when `ffmpeg` is
  installed) real stream probing/extraction.
- `TEST_FFSUBSYNC_PATH=/path/to/ffsubsync TEST_LAPSE_PATH=/path/to/lapse go test ./internal/subtitles/ -run TestRealHelper`
  exercises real alignment across a simulated cut. Set `TEST_MEDIA_VIDEO` to also
  exercise stream extraction on a local video. Outputs go to temporary directories.
- `TestCatalogExtractionSatisfiesWanted` builds a real movie catalog entry and a small MKV with
  plain/eng-SDH/forced tracks, then verifies stream flags, extraction, apply, and the wanted
  count dropping to zero; `TestLegacyZeroStreamIndexConfigStillExtracts` and the tracked-scan
  shutdown tests cover the configuration and lifecycle regressions.
- `go test ./internal/subtitles/` runs SQLite integration
  tests for the scan/wanted/download/sync/translate/apply/cancel flows and the HTTP handlers.
  Each integration test creates a temporary database.
- Frontend: `npm --prefix frontend run lint && npm --prefix frontend run build`.

## Limitations

- Several screens edit parts of `/subtitle-config` (Connections and the Profiles tab); each applies its own fields to a freshly loaded copy, so a save made at
  the same moment elsewhere can still be overwritten.
- Legacy encodings are chosen by language, not detected; MicroDVD `.sub`, `.txt` and image-based
  subtitles are not supported, in archives or otherwise.
- Audio VAD sync requires the bundled `ffsubsync`; only offset/fps edits work without it.
- Translation depends on the shared AI provider from Connections.
- Language detection of existing sidecars is filename-based (canonicalized as above).
