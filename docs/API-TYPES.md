# API types

`api/types.ts` holds TypeScript types for the JSON bodies the server reads and writes.
`make types` generates it from the Go structs with [guts](https://github.com/coder/guts),
pinned in `backend/internal/apitypes/go.mod` and run through `go run`, so nothing needs
installing. `make check` regenerates the file and fails when the committed copy differs,
so a struct change and its types land together. Never edit the file by hand.

## What it covers

The bodies listed in `backend/internal/apitypes/main.go` and every type they reference:
`responses` for bodies the server writes, and `requests` for bodies it only reads.
Routes, methods, query parameters, and small envelopes a handler builds on the spot, such
as `{"jobs": [...]}`, are not part of it. Each client keeps those in its own request helpers.
On the event stream, only transfer progress is covered, as `EventsTransfer`.

## Reading the types

- Names join the Go package and type: `movies.Movie` is `MoviesMovie`, and
  `operations.statusView` is `OperationsStatusView`.
- Times are RFC 3339 strings. Raw JSON values are `unknown`.
- A list without `omitempty` can arrive as `null`, so it is typed `T[] | null`.
  Fields with `omitempty` are optional.
- A request field is required when the server rejects the body without it, or when the
  call overwrites it with an empty value if left out; `required` in the generator lists
  these. Every other request field is optional: the server applies its default or keeps
  the stored value. Where either of two fields will do, both are optional, and the server
  rejects a body that has neither:
  - `MoviesAddInput` and `TvAddInput` need `imdbId` or `metadata.imdbId`.
  - `MusicAddArtistInput` needs `name` or `musicBrainzId`.
  - `MigrationConnection` needs `apiKey` for most apps, and `username` and `password`
    for NZBGet. Transmission takes both or neither.
  - `TorrentsAddBody` takes one source: `magnet`, `torrent` (with an optional
    `filename`), or `sourceId` with `resultId`.
  - `TorrentsSourceBody` needs `url` unless `definitionId` names a built-in indexer.
- A struct that embeds another through a pointer may leave all of its fields out, so it
  becomes `Partial<Embedded>`. For example, Usenet transfers carry no torrent figures.
- Where Go declares constants for a string field, the field is a union of their values,
  such as `DownloadsJob["status"]`. Values the server writes as plain literals stay
  `string`, and clients may narrow them.
- A struct that embeds another and redeclares some of its fields becomes
  `Omit<Embedded, "field"> & { ... }`.

## Using it in the phone app

Copy the file from the release tag the app targets. Commit the copy, and note the tag next to it:

```sh
tag=vX.Y.Z  # the release the app targets
curl -fsSL -o src/api/types.ts \
  "https://raw.githubusercontent.com/IvanPopov200/Constellarr/$tag/api/types.ts"
```

`gh api "repos/IvanPopov200/Constellarr/contents/api/types.ts?ref=$tag" -H 'Accept: application/vnd.github.raw'`
fetches the same file. A server built from a tag serves the contract in that tag. When the
app moves to a newer release, fetch the file again: the type checker then points at every
place affected by the change. `git diff <old-tag>..<new-tag> -- api/types.ts` lists the API
changes between two releases. Tags created before this file existed do not have it.

## Changing the contract

Change the Go struct, run `make types`, and commit both. For a new endpoint, add its body type
to `responses` or `requests`. To narrow a string field to its Go constants, add it to `constants`.
