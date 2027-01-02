# Movie management

The Movies workspace owns the complete path from discovery to an organized library.
The implementation scope is:

- Poster and table libraries showing downloaded, missing, wanted, and upgrading movies.
- Metadata search, IMDb identity and ratings, cast, directors, dates, genres,
  runtime, languages, certification, posters, and refresh.
- Sorting and filters over metadata, monitoring, tags, quality, and availability.
- Individual and bulk monitoring, release availability, scheduled searches,
  RSS discovery, and a release calendar for any date range.
- Monitoring lists a released movie without a file in Wanted. Automatic searches and
  grabs also need `autoDownload` ("Download automatically"), which is off for new
  movies in the app. `POST /movies` without it follows `monitored`; `PUT /movies/{id}`
  without it keeps the saved value, and bulk edits change it only when sent. Wanted's
  **Search now** searches the movies with automatic downloads; the rest wait for a
  release choice.
  Upgrades below the cutoff are wanted only for monitored movies.
- `subtitleProfileId` picks the movie's subtitle languages: empty follows the default
  subtitle profile and `none` turns subtitles off. Add, `PUT /movies/{id}` and bulk edits
  accept it; an omitted value keeps the saved one, and an unknown profile is refused.
  A change recomputes the movie's wanted subtitle languages at once (see [Subtitles](SUBTITLES.md)).
- Ordered quality profiles, upgrade cutoffs, size and language limits, and scored
  release rules for codecs, audio, HDR, editions, and preferred or rejected terms.
  A name with a resolution but no source, such as `1080p.x264`, counts as HDTV at
  that resolution, as in Radarr; a name with neither stays unknown and is never chosen.
- Interactive search with rejection explanations and automatic release selection.
  A rejected release is `overridable` unless it does not match the movie, has an ID,
  title, or protocol the download manager refuses, is already downloading or imported, or another
  release for the movie is in progress; grab refuses those even with `override`, and
  the web list offers "Download anyway" only for overridable releases.
- `POST /api/v1/movies/{id}/search/auto` (`library.write`, empty body) searches the indexers
  once and grabs the release the scheduled search would pick, also for unmonitored movies or
  with automatic downloads off. It answers `202` with `{ "grabbed": 1, "jobs": [Job], "considered": n }`,
  `200` with `{ "grabbed": 0, "jobs": [], "considered": n, "reason": "…" }` when no release
  qualifies or the file already meets the profile (then without searching), and `409` while a
  download for the movie is in progress. Indexer failures arrive in `X-Indexer-Failures`.
- Automatic imports, root folders, configurable folder/file naming, rename previews,
  cross-filesystem handling, and recoverable quality replacement.
- `DELETE /api/v1/movies/{id}/file?rootId=…&path=…` (`library.write`) permanently deletes one
  file and its subtitles, stops monitoring the movie, and returns it. The release can then be
  downloaded again. `DELETE /api/v1/movies/{id}?deleteFiles=true` removes the movie with its
  files; without the parameter they stay on disk. An import permanently deletes the files it
  replaces once the new ones are in place; a failed or interrupted import puts them back.
- Existing-library scans, manual matching, missing-file detection, and duplicate prevention.
- Download/import history, failed-release blocking, and alternate-release recovery.
- Bulk editing, tags, collections, and watchlist imports with scheduled synchronization.
  A watchlist's `monitor` lists the movies it adds in Wanted; its `autoDownload` sets
  their "Download automatically". Watchlists saved before the split keep downloading, and
  a client that omits `autoDownload` gets the old meaning, where `monitor` also downloads.
- Jellyfin library refresh, NFO sidecars, and webhook notifications after imports.
- An Open in Jellyfin link on movie and series details, matched to Jellyfin items by
  provider ID. Links into Jellyfin need its public URL in Settings › Connections, the
  address browsers reach; without it the link is hidden. Matches come from an
  in-memory index of Jellyfin movies, series, episodes, and music albums that is rebuilt every 15
  minutes (the Jellyfin item index job), while Jellyfin may still be scanning
  after an import, and when the Jellyfin connection changes. When Jellyfin holds the
  same series twice, each copy is checked for the episode. The phone app's playback
  item routes in [ACCESS.md](ACCESS.md#phone-playback) use the same index.

Metadata and quality parsing are shared backend packages so TV, music, and subtitles
can reuse their contracts. Importing and safe path handling belong to the shared
library package. Movie scheduling stays server-side and survives restarts.

Metadata uses configurable OMDb access over HTTPS. Posters are cached by the server and
served from `/api/v1/movie-poster`; they come from OMDb's poster API when the key allows
it and otherwise from the public poster URL in the title lookup, so free keys show artwork.
`?w=` returns a thumbnail 96, 192, 384, 576, or 960 pixels wide (the next size up from the
request; JPEG, or PNG when the artwork has transparency) from JPEG, PNG, WebP, or GIF
artwork, cached next to the poster and rebuilt when the original changes, replacing the earlier entry for that width. When re-encoding
would not shrink a narrower original, an empty cache file records that the original is served. Wider or malformed widths, and originals above 25
megapixels, get the original; at most two thumbnails are built at once.
Library scans flag files the library already owns with `inLibrary` instead of an error,
including hard links of catalog files under another path; a manual import of a file the
catalog already holds, linked or byte-identical, is refused. Scans, RSS, and release
searches compare titles without accents, so `Amelie.2001` matches Amélie (2001). A finished download is
imported as soon as the download manager reports it, and a movie's `jobId` names the
download behind a running, paused, or failed state; `progress` is a running transfer's
percentage, shown as "Downloading 42%", and is absent while the job is queued or a later step
runs. `step` and `stepPercent` name that step, such as `joining` or `importing`. Provider credentials stay on the
server. An IMDb rating remains distinct from other rating sources; unavailable
values stay unknown. Saved metadata supports browsing while the provider is offline.

To stay within a free key's 1,000 daily requests, adding a movie counts as its first
refresh. Scheduled refreshes then look up movies released in the last 90 days, upcoming,
or undated once a day and the rest about once a week, with a fixed per-movie offset
so a library imported at once does not fall due at once. Searches and title lookups
are cached for an hour, so adding a title just found costs no request; scheduled
refreshes and Refresh metadata always ask OMDb. When OMDb reports its daily
limit, lookups pause until 00:00 UTC and Connections shows when they resume.
When TMDB is configured, adding or refreshing a movie with an IMDb ID also reads its
theatrical, digital, and physical release dates for the server-wide `releaseRegion`
(ISO 3166-1 alpha-2 country code, default `US`, falling back to the earliest worldwide
date per type), even when OMDb is unconfigured. If TMDB is unconfigured or fails during
refresh, previously stored release dates stay untouched; changing `releaseRegion` applies
to existing movies on their next metadata refresh.

Reference behavior: [Radarr settings](https://wiki.servarr.com/radarr/settings)
and [OMDb API](https://www.omdbapi.com/).
