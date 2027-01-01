# TV management

TV Shows manages series, seasons, specials, and episodes through Constellarr's
built-in Usenet queue. Jellyfin remains the player.

- Series discovery, IMDb metadata and posters, episode air dates, and metadata refresh.
- Series, season, and individual episode monitoring; all, future, missing, existing,
  first-season, latest-season, and unmonitored selection when adding a series.
- Poster library, metadata filters and sorting, bulk edits, wanted episodes,
  an air-date calendar for any date range with each episode's status, and acquisition history.
  A series reads unmonitored only when the series itself is; one whose mode covers no
  current episode is still monitored. On series responses, `wantedMissing` counts wanted
  episodes without a usable file (including monitored specials), so `wanted - wantedMissing`
  is the upgrade count, while `missing` keeps counting all aired regular-season episodes
  without a file. A failed download is recorded on
  its episode, or once on the series for a multi-episode release; a series detail always carries an `episodes` list.
- Shared quality profiles and scored release rules, interactive episode and season-pack
  searches, clear rejection reasons, and automatic RSS and scheduled acquisition.
- Automatic RSS grabs and scheduled searches also need the series' `autoDownload`
  ("Download automatically"). `POST /tv` without it downloads automatically, as series
  always did; edits without it keep the saved value. A monitored series with it off and
  wanted episodes reads **Waiting for a release** until one is searched or chosen by hand.
- `subtitleProfileId` picks the subtitle languages of every episode, including ones imported
  later: empty follows the default subtitle profile and `none` turns subtitles off. `POST /tv`
  and `PUT /tv/{id}` accept it, an edit without it keeps the saved value, and a change
  recomputes the wanted subtitle languages of every episode with a file at once.
- `POST /api/v1/tv/{id}/search/auto` (`library.write`) takes the interactive search's
  `{ "season": n, "episode": n }` target (season `-1` for the whole series, episode `0` for a
  season), searches once, and grabs the best allowed release for each monitored, aired episode
  in the target that is missing or below the cutoff, as scheduled searches would, without
  needing `autoDownload`. Answers match the movie route: `202` with the started `jobs`, `200`
  with a `reason` (without searching when nothing in the target is wanted), and `409` when every
  wanted episode already has a download in progress.
- Episode-aware imports, season folders, configurable naming, rename previews,
  existing-library scans (files already imported carry `inLibrary`, as do hard links of
  them; importing such a file again is refused), manual episode
  matching, and recoverable quality upgrades.
- Persistent download ownership and import journals that survive restarts and keep
  TV files out of movie adoption. Imports preserve unrelated episodes and source media.
- Episodes can be added by hand. Such an episode (`manual`, also set by explicit import
  numbering) stays monitored when TVmaze does not list it and, while it has no file or
  download, can be removed again (`DELETE /api/v1/tv/{id}/episodes/{episodeId}`). Once
  metadata lists the same number, it is an ordinary episode.
- `DELETE /api/v1/tv/{id}/file?rootId=…&path=…` (`library.write`) permanently deletes one file
  with its subtitles and episode NFO, stops monitoring every episode it held, and returns the
  series. `DELETE /api/v1/tv/{id}?deleteFiles=true` removes the series with its files. Imports
  permanently delete the files they replace.
- Jellyfin refresh and TV and episode NFO sidecars after successful imports.

TV reuses the movie workspace's metadata and Jellyfin connection settings and shared
quality profiles. TV storage roots and naming are configured separately.
Ambiguous files and unsupported absolute episode numbering require manual matching;
unknown air dates remain unknown. An episode with no air date is TBA: it reads Coming
soon and is not wanted or searched automatically, unless it was added by hand, which marks it as
already aired.
Automation runs on the server without an open browser.

## Metadata sources

- OMDb (the key under Connections) supplies the series identity, plot, IMDb rating,
  and poster. Adding a series looks it up once; scheduled refreshes repeat the lookup
  about weekly, and Refresh metadata always does.
- TVmaze supplies the episode list once OMDb is configured, looked up by the series'
  IMDb ID: every season, specials, and announced episodes with their air dates. It
  needs no key of its own, and requests leave at least 500 ms apart to stay under its
  limit of 20 calls per 10 seconds. Episode lists refresh daily, also while OMDb's
  daily limit is reached.
- TVmaze leaves specials unnumbered. Constellarr files each new special as the next
  free season 0 number, in air order with undated ones last, and remembers its TVmaze
  ID so a special keeps its number when TVmaze adds or reorders others. A special
  already filed under the same title, for example by an import, keeps its number.
  This numbering can differ from the S00 numbering indexers use, so new specials
  start unmonitored. Monitor them explicitly to search for them.
- Titles and air dates follow the latest source. Episode IMDb IDs and ratings come
  only from OMDb seasons, so a series loaded from TVmaze keeps those loaded earlier
  and otherwise shows none; TVmaze's community ratings are not used.
- After TVmaze returns a complete list, monitored episodes it no longer lists stop
  being monitored when they have no file, and the series history names them.
  Episodes with files are never changed.
- When TVmaze has no show for the IMDb ID, or numbers its seasons by year as some
  daily shows do, episodes come from OMDb seasons, loaded up to five per refresh and
  revisited daily. `TVMAZE_URL=off` uses OMDb seasons only; another URL points at a
  TVmaze-compatible server (default `https://api.tvmaze.com`).
- When TVmaze is unavailable or rate limited, the series keeps its episodes, shows
  "Episode metadata is still loading" with the reason, and retries on the next refresh.
- OMDb's free key allows 1,000 requests a day. When OMDb answers that the limit is
  reached, Constellarr stops calling it until 00:00 UTC, scheduled identity lookups
  stay due for then, and Connections shows when lookups resume. The pause is kept in
  memory, so after a restart the first lookup asks OMDb again.

Metadata contracts: [OMDb API](https://www.omdbapi.com/) and
[TVmaze API](https://www.tvmaze.com/api).
