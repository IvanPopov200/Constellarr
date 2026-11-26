# Interface design

Constellarr's interface is a projection room: the chrome recedes so posters,
titles, and progress carry the page. These rules keep new screens consistent.

## Principles

- Artwork supplies colour. Chrome stays monochrome: warm blacks, paper-white
  type, hairline rules.
- One signal colour, tungsten (`signal`), marks live work and things that need
  the user: active transfers, unsaved changes, warnings. Never decoration.
- Hierarchy comes from type and spacing, not boxes. Prefer hairline-separated
  rows and sections to nested cards. A card is for a self-contained object.
- Say it once. No paragraph under every heading; one line of context only when
  the title cannot stand alone. Help text belongs next to the control it explains.
- Every list has a populated state worth looking at, a one-line empty state with
  one action, and an error that says what to do next.

## Type

| Role | Style |
| --- | --- |
| Page title | `PageHeader` — Instrument Serif, 38–46px |
| Media title | `font-display`, 30–44px in heroes, 26–30px in empty states and dialogs |
| Section heading | `SectionHeader` — Instrument Sans 14px semibold |
| Body and controls | Instrument Sans 13.5–14px |
| Labels and metadata keys | `eyebrow` — 12px muted, sentence case |
| Figures | `figures` — IBM Plex Mono, tabular: sizes, speeds, durations, counts, dates in tables |

No uppercase tracking labels, no gradient text, no icon tiles beside headings.
Icons appear in navigation, buttons, and inline status only, at 16px, stroke 1.5.

## Colour tokens

`background` `#0f0e0c`, `card` `#151411`, `raised` `#1d1b18`, `foreground`
`#ede9e1`, `muted-foreground` `#a39d92`, `faint-foreground` `#6f6a62`,
`signal` `#f0a23b`, `destructive` `#ec6a55`, `success` `#8fbf8a`, `info` `#a7b8d2`.
Borders are `foreground` at 8% (`border`) or 14% (`border-strong`). The media
hues (`hue-movies`, `hue-tv`, `hue-music`, `hue-subtitles`) are reserved for
small kind markers such as calendar dots and fallback posters.

## Components

- Primary buttons are paper on black; secondary actions are `outline` or `ghost`.
  One primary action per view.
- Tabs are text with a 1px underline; counts are mono figures beside the label.
- Posters have a 3px radius and no hover lift. Missing artwork becomes a typeset
  title card.
- Progress bars are thin and tungsten while active.
- `Callout` is a margin note with a coloured rule, not a tinted box.
- `EmptyState` is left-aligned text: a serif line, one sentence, one action.
- The backend status appears in the header only when something is wrong.
- `Table` (`ui/table`) is the hairline index for queues, files, releases, and
  history. Figures columns use `figures` and align right.
- `SettingsSection` (`ui/settings-section`) lays settings out as a document:
  title and one-line note on the left, controls on the right, hairline between
  sections. One `SaveBar` per page or form, not per section.

## Information architecture

- Settings › Connections holds every external service: indexers, Usenet,
  metadata, MusicBrainz, Jellyfin, notifications, and the AI provider.
- Settings › Storage & paths holds library roots and naming for all media.
- Behaviour that belongs to one library (quality profiles, automation, subtitle
  languages) lives in that library's own Settings or Profiles tab.
