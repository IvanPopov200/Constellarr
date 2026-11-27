# TV management

TV Shows manages series, seasons, specials, and episodes through Constellarr's
built-in Usenet queue. Jellyfin remains the player.

- Series discovery, IMDb metadata and posters, episode air dates, and metadata refresh.
- Series, season, and individual episode monitoring; all, future, missing, existing,
  first-season, latest-season, and unmonitored selection when adding a series.
- Poster library, metadata filters and sorting, bulk edits, wanted episodes,
  an air-date calendar, and acquisition history.
- Shared quality profiles and scored release rules, interactive episode and season-pack
  searches, clear rejection reasons, and automatic RSS and scheduled acquisition.
- Episode-aware imports, season folders, configurable naming, rename previews,
  existing-library scans, manual episode matching, and recoverable quality upgrades.
- Persistent download ownership and import journals that survive restarts and keep
  TV files out of movie adoption. Imports preserve unrelated episodes and source media.
- Jellyfin refresh and TV and episode NFO sidecars after successful imports.

TV reuses the movie workspace's metadata and Jellyfin connection settings and shared
quality profiles. TV storage roots and naming are configured separately.
Ambiguous files and unsupported absolute episode numbering require manual matching;
unknown air dates remain unknown. Automation runs on the server without an open browser.

## Metadata sources

- OMDb (the key under Connections) supplies the series identity, plot, IMDb rating,
  and poster. Adding a series looks it up once; scheduled refreshes repeat the lookup
  about weekly, and Refresh metadata always does.
- TVmaze supplies the episode list, looked up by the series' IMDb ID: every season,
  specials, and announced episodes with their air dates. It needs no key, and
  requests are paced to stay under its limit of 20 calls per 10 seconds. Episode
  lists refresh daily, also while OMDb's daily limit is reached.
- TVmaze leaves specials unnumbered; Constellarr files them as season 0 in air order.
  That order can differ from the S00 numbering indexers use, so new specials start
  unmonitored. Monitor them explicitly to search for them.
- Titles and air dates follow the latest source. An episode IMDb ID or rating that
  TVmaze does not provide is kept from earlier OMDb data.
- When TVmaze has no show for the IMDb ID, episodes come from OMDb seasons, loaded up
  to five per refresh and revisited daily. `TVMAZE_URL=off` uses OMDb seasons only;
  another URL points at a TVmaze-compatible server (default `https://api.tvmaze.com`).
- OMDb's free key allows 1,000 requests a day. When OMDb answers that the limit is
  reached, Constellarr stops calling it until 00:00 UTC, scheduled identity lookups
  stay due for then, and Connections shows when lookups resume. The pause is kept in
  memory, so after a restart the first lookup asks OMDb again.

Metadata contracts: [OMDb API](https://www.omdbapi.com/) and
[TVmaze API](https://www.tvmaze.com/api).
