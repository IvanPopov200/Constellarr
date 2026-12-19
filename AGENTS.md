# Constellarr

## What we are building

Constellarr is a self-hosted media discovery, acquisition, and management platform
for home servers and NAS devices. The end goal is Constellarr plus Jellyfin:
movies, TV, music, and subtitles managed through one coherent experience.

Constellarr will own catalog management, monitoring, indexer search, release
selection, torrent and NZB/Usenet downloads, file imports, quality upgrades,
and subtitles.
Jellyfin remains responsible for streaming, transcoding, and playback state.
Downloads are built in: users manage one queue and configure their sources inside
Constellarr. Reusable protocol libraries or bundled internal workers are acceptable;
required separate download-client installations or configuration are not.
The long-term product must not require separate Sonarr, Radarr, Bazarr, Lidarr,
qBittorrent, SABnzbd, or NZBGet installations.

Provide a responsive web interface and an HTTP API usable by the native iOS app.
Automation must keep working without an open browser or phone app, recover after
restarts, and explain failures clearly. Preserve existing media during migration.

## Decisions

- Frontend: React and TypeScript with Vite, shadcn/ui, and Tailwind CSS.
- Backend: Go with the standard HTTP server and embedded SQLite.
- Database: use the same SQLite schema and migrations in development, tests,
  and deployed installations. Keep the database on a local filesystem.
- Distribution: Docker Compose ships one Constellarr service with persistent
  configuration and media directories.
- Downloads: built-in torrent and NZB/Usenet handling, including resumable transfers,
  torrent seeding controls, Usenet verification/repair, and archive extraction.
- Production embeds the built frontend in the Go binary. Local development uses
  Vite's API proxy and a local SQLite database.
- Usenet uses nntppool with its fast yEnc decoder; RAR extraction uses rardecode.
  PAR2 repair runs through the bundled par2cmdline helper. Keep external download
  clients out of the required stack.
- Treat stack recommendations and proposed milestones as proposals until agreed.

## Repository workflow

- Start each feature or fix on a plain, descriptive branch from the latest `main`.
- Make focused, meaningful commits as work progresses, with clear commit messages.
- Push the branch after each meaningful commit and before handing off work so all
  durable progress is available on the remote.
- When the work is complete and relevant checks pass, merge the branch into the
  latest `main` and push `main` to the remote.
- Issue tracking lives in Plane (workspace `constellarr`, project `Constellarr` / `CONST`),
  with this repository tagged `core`. When asked to work the backlog, take the oldest open
  `ready` issue labeled `core` unless one is named, and move it to `In Progress`. If a
  decision is needed that the issue and this file do not settle, comment the question on the
  Plane issue, swap `ready` for `needs-input`, move it back to `Backlog`, and take the next
  issue. Reference the issue ID (e.g. `CONST-12`) in commits or PRs when relevant, and after
  merging move the issue to `Done` with a comment linking the change.
- Keep temporary plans, checklists, scratch notes, and status logs untracked. Never
  merge `PLAN.md`, `CHECKLIST.md`, or similar throwaway files into `main`; keep only
  lasting project documentation in the repository.
- `frontend/` owns the web interface; `backend/` owns the API and embedded assets.
- Run `make setup`, then `make dev` for local development. Native builds require
  a C compiler for the yEnc decoder and `par2` on PATH for verification/repair.
- Run `make check` for lint, builds, and Go checks; `make test-integration` exercises SQLite.
- Run `make build` for the native binary or `make up` for the distributed Compose setup.
- Generated frontend assets, binaries, dependencies, and `.env` stay untracked.

## First milestone

Download a usable movie through NZBGeek and Frugal Usenet using Constellarr's
built-in Usenet pipeline. These are the initial reference integrations.

- Configure and test NZBGeek API access and Frugal Usenet access separately.
- Keep indexer URLs, NNTP hosts, TLS ports, and connection limits configurable.
- Search movie releases, select one manually, and retrieve its NZB.
- Download articles over authenticated NNTP with TLS, decode and assemble files,
  verify and repair where possible, and extract archives into a configured destination.
- Persist progress in SQLite and on disk so an interrupted download can resume.
- Show transfer and processing stages accurately; finish only when the usable movie
  file is ready. Explain failures and support retry without duplicate work.
- Keep credentials in runtime configuration and out of repository files and logs.
- Torrent support, TV, music, and broader automation remain in the product scope;
  they are not prerequisites for this milestone.

## Public repository rules

- No assistant, model, or tool attribution in repository content, commits, pull
  requests, release notes, or branch names.
- Never add co-authorship trailers or generated-by signatures. Use the configured
  Git identity and plain, descriptive branch names without tool prefixes.
- Keep credentials, personal server details, private repository content, and real
  user data out of committed files, fixtures, screenshots, and logs.

## Implementation

- Finish the requested functionality or visual result with the fewest clear lines
  of code possible. Prefer deletion, reuse, and direct solutions.
- Keep ordinary formatting and readable names; do not minify code to reduce line count.
- Code comments must be single-line and explain only non-obvious intent. No block
  comments, explanatory essays, section banners, or comments that repeat the code.
- Add abstractions, dependencies, services, and configuration only when a concrete
  requirement justifies them. Avoid speculative frameworks and duplicate models.
- Preserve correct behavior, useful errors, data integrity, and accessible UI while
  keeping the implementation concise.

## Verification

- Run `make test-e2e` for the two browser onboarding and download paths described below.
  Use `E2E_KEEP=1 make test-e2e` to inspect a failed installation.

- Prioritize integration tests for indexers, metadata providers, transfer engines,
  subtitle providers, Jellyfin, and the public API.
- Add focused regression tests for corner cases found during implementation or
  manual testing, especially interrupted transfers, damaged downloads, duplicate
  work, torrent seeding after import, and file imports.
- Do not test every helper, trivial component, or implementation detail. No coverage
  targets or redundant snapshots.
- Use small, sanitized fixtures for external contracts; real-service checks must
  be opt-in and use credentials supplied outside the repository.
- Run checks relevant to the change. Verify UI changes in the browser and report
  what was exercised and any remaining limitations.
- After every batch of changes, run both onboarding paths end to end in a real
  browser. Start each path with a newly created disposable SQLite database
  and empty application data. Create the administrator, complete the Setup guide
  on one installation and the *arr import wizard on the other, then select and
  download both a torrent and an NZB through the UI on each. Verify the queue
  outcome and imported files. Mock *arr responses and use controlled media.
