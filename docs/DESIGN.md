# Interface design

Constellarr should feel like a well-made native app: clean, quiet, and fast.
The chrome recedes so posters, titles, and progress carry the page.

## Principles

- Artwork supplies colour. Chrome stays neutral: system darks, white type,
  hairline separators. No gradients, glows, or decorative backgrounds.
- One signal colour, orange (`signal`), marks live work and things that need the
  user: active transfers, unsaved changes, warnings. Never decoration.
- Hierarchy comes from type, spacing, and alignment, not boxes. Prefer grouped
  rows separated by hairlines to nested cards. A card is a self-contained object.
- Say it once. No paragraph under every heading; one line of context only when
  the title cannot stand alone. Help text sits beside the control it explains.
- Every list has a populated state worth looking at, a one-line empty state with
  one action, a skeleton while loading, and an error that says what to do next.
- Every interaction answers immediately: hover, pressed, focus-visible, disabled,
  and busy states; optimistic updates where safe; no layout jumps when data
  refreshes; keyboard and touch both work.

## Type

SF Pro through the system font stack on Apple devices; Inter (bundled) elsewhere.

| Role | Style |
| --- | --- |
| Page title | `PageHeader` — 28–34px bold (`font-display`) |
| Media title | `font-display` 26–34px in heroes |
| Section heading | `SectionHeader` — 14px semibold; 17px semibold for dialog titles |
| Body and controls | 13.5–14px |
| Labels and metadata keys | `eyebrow` — 12px secondary, sentence case |
| Figures | `figures` — tabular numerals for sizes, speeds, counts, dates |

No uppercase tracking labels, no gradient text, no icon tiles beside headings.
Icons appear in navigation, buttons, and inline status at 16px, stroke 1.5.

## Colour tokens

`background` `#0a0a0b`, `card` `#141416`, `raised`/`popover` `#1c1c1e`,
`foreground` `#f5f5f7`, `muted-foreground` `#a1a1a6`, `faint-foreground`
`#8e8e93` (at least 4.5:1 on background, card and popover, so it is safe for small
text), `signal` `#ff9f0a`, `destructive` `#ff453a`, `success` `#30d158`,
`info` `#64d2ff`. Borders are white at 8% (`border`) or 14% (`border-strong`).
The media hues (`hue-movies`, `hue-tv`, `hue-music`, `hue-subtitles`) are for
small kind markers such as calendar dots and fallback posters only.

## Components

- Primary buttons are white on black; secondary actions are `outline` or
  `ghost`. One primary action per view. Buttons scale slightly when pressed.
  `busy` hides the label under a spinner so the button keeps its width.
- Tabs are text with a 2px underline; counts are tabular figures beside the
  label. `Segmented` is a filled pill control for view modes and quick filters.
- Posters have an 8px radius and a subtle lift on hover. Missing artwork becomes
  a solid title card. Every `Poster` states its rendered width so local artwork
  arrives as a cached thumbnail, never the original.
- Progress bars are thin and orange while active.
- `Callout` is a small card with a coloured left rule.
- `EmptyState` is left-aligned: one line, one sentence, one action.
- `Table` (`ui/table`) is the hairline index for queues, files, releases, and
  history. Figure columns use `figures` and align right.
- `SettingsSection` (`ui/settings-section`) lays settings out as a document:
  title and one-line note on the left, controls on the right, hairline between
  sections. One `SaveBar` per page or form, not per section.
- The backend status appears in the header only when something is wrong.
- `List`/`ListRow` (`ui/list`) are grouped rows with hairlines; use them instead
  of a `Card` stripped of its padding. Rows truncate to one line; `wrap` lets
  alerts and failures be read in full.
- `SearchInput` (`ui/search-input`) is every search field: leading icon, clear
  button, Escape to clear, and a spinner while results load.
- `ToggleChip` (`ui/toggle-chip`) is a pill for one option of a multi-select
  filter, with a kind dot or a check when pressed.
- `Menu`/`MenuItem` (`ui/menu`) hold secondary actions behind a button on a
  popover surface; destructive items are red.
- `Avatar` (`ui/avatar`) is initials in a circle for people and artists.
- `StatusLabel` (`ui/status`) renders the status vocabulary below: text in its
  tone, with a pulsing dot for live work.
- `ConfirmDialog` (`ui/confirm`) guards consequential actions and keeps the error
  visible if the action fails. `toast()` (`ui/toast`) confirms that an action
  happened, or says why it did not; errors stay until dismissed, except the
  indexer notice, which also clears once a search reaches those indexers. A `pending`
  toast stays until its id is passed again with the result.
- `NumberInput` (`ui/number-input`) lets people clear or partially type a value;
  never coerce with `Number(value) || 0` on each keystroke. A value outside `min`
  and `max` is kept and explained under the field, never clamped; saves still
  check the range and point at the field.
- `SkeletonRows` and `SkeletonPosters` stand in for lists and grids while loading.
- Dialogs become bottom sheets on phones and anchor near the top on larger
  screens so they never jump as content loads. Closing one returns focus to
  whatever opened it.

## Status vocabulary

Movies, series, episodes, and albums use the same words and tones everywhere:

| State | Label | Tone |
| --- | --- | --- |
| File present | Downloaded (usually no badge) | neutral |
| Monitored, released, no file | Missing | `signal` |
| Monitored, not yet released | Coming soon | neutral, with the date |
| Transfer or import running | Downloading 42% / Importing | `signal`, live |
| Better release wanted | Upgrade wanted | `info` |
| Not monitored | Unmonitored | faint |
| Failed | Failed — with the reason | `destructive` |

## Information architecture

- Settings › Connections holds every external service: indexers, Usenet,
  metadata, MusicBrainz, Jellyfin, notifications, and the AI provider.
- Settings › Storage & paths holds library roots and naming for all media.
- Behaviour that belongs to one library (quality profiles, automation, subtitle
  languages) lives in that library's own Settings or Profiles tab.
