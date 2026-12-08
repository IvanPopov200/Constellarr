import type { Status } from '@/components/ui/status'
import type { Episode, MovieFile, Series, TvHistoryEntry } from '@/lib/tv-api'

// Series detail fetches are capped so a large wanted list never floods the API.
export const detailFetchLimit = 40

export const monitorModes = [
  { value: 'all', label: 'All episodes' },
  { value: 'future', label: 'Future episodes' },
  { value: 'missing', label: 'Missing episodes' },
  { value: 'existing', label: 'Existing episodes' },
  { value: 'first', label: 'First season' },
  { value: 'latest', label: 'Latest season' },
  { value: 'none', label: 'No episodes' },
]

// One value for the series switch and its episode mode; "off" keeps the mode and its episode choices.
export function monitorValue(series: Pick<Series, 'monitored' | 'monitorMode'>) {
  return series.monitored ? series.monitorMode || 'all' : 'off'
}

export function monitorLabel(value: string) {
  return value === 'off' ? 'Unmonitored' : (monitorModes.find((mode) => mode.value === value)?.label ?? value)
}

export const activeStatuses = new Set(['searching', 'queued', 'downloading', 'importing', 'upgrading'])

const activeLabels: Record<string, string> = {
  searching: 'Searching',
  queued: 'Queued',
  downloading: 'Downloading',
  importing: 'Importing',
  upgrading: 'Upgrading',
}

export function normalizeStatus(status: string) {
  return status.trim().toLowerCase().replace(/_/g, '-')
}

export function strings(value: string[] | null | undefined) {
  return (value ?? []).filter((item) => typeof item === 'string' && item.trim().length > 0)
}

export function splitList(value: string) {
  return value
    .split(/[,\n]/)
    .map((item) => item.trim())
    .filter(Boolean)
}

export function tagsOf(series: Series) {
  return strings(series.tags)
}

export function availableFiles(episode: Episode): MovieFile[] {
  return (episode.files ?? []).filter((file) => !file.missing)
}

export function bestFile(episode: Episode): MovieFile | null {
  const files = availableFiles(episode)
  if (files.length === 0) return null
  return files.reduce((best, file) => (file.score >= best.score ? file : best))
}

// Date-only values keep their written day; they are never shifted by a timezone.
export function airDateValue(value: string | null | undefined) {
  const text = (value ?? '').trim()
  if (!text) return null
  const match = text.match(/^(\d{4})-(\d{2})-(\d{2})/)
  const date = match ? new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3])) : new Date(text)
  if (Number.isNaN(date.getTime())) return null
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
}

export function todayStart() {
  const now = new Date()
  return new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
}

// Like the server, an unknown air date is TBA unless the episode was added by hand.
export function isUpcoming(episode: Episode) {
  const at = airDateValue(episode.airDate)
  return at === null ? !episode.manual : at > todayStart()
}

export function formatDate(value: number | null, withYear = true) {
  if (value === null) return 'TBA'
  const sameYear = new Date(value).getFullYear() === new Date().getFullYear()
  return new Date(value).toLocaleDateString(undefined, { month: 'short', day: 'numeric', ...(withYear && !sameYear ? { year: 'numeric' } : {}) })
}

export function formatDateTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? 'Unknown time' : date.toLocaleString()
}

export function fileName(path: string) {
  return path.split(/[\\/]/).at(-1) || path
}

// Library roots are long absolute paths; the last two segments tell them apart.
export function folderLabel(path: string) {
  const parts = path.split('/').filter(Boolean)
  return parts.length > 3 ? `…/${parts.slice(-2).join('/')}` : path
}

// History messages lead with their event and may carry a library path; the row shows the event and the item it names.
export function historyEvent(entry: TvHistoryEntry) {
  const kind = (entry.type || 'event').replace(/-/g, ' ')
  const label = kind.charAt(0).toUpperCase() + kind.slice(1)
  const rest = entry.message.toLowerCase().startsWith(kind) ? entry.message.slice(kind.length).replace(/^:?\s*/, '') : entry.message
  // Imported file names repeat the series; they read from the episode code on, without the extension.
  const file = fileName(rest).replace(/^.*?(?=S\d{2,}E\d{2,})/i, '').replace(/\.\w{2,4}$/, '')
  const item = (entry.type === 'imported' ? file : rest) || label
  const tone = /fail|error/.test(entry.type) ? 'text-destructive' : entry.type === 'import-incomplete' ? 'text-signal' : ''
  return { label, item: item.charAt(0).toUpperCase() + item.slice(1), tone }
}

export function seasonLabel(season: number) {
  return season === 0 ? 'Specials' : `Season ${season}`
}

export function formatEpisodeCode(season: number, number: number) {
  return `S${String(season).padStart(2, '0')}E${String(number).padStart(2, '0')}`
}

export function episodeCode(episode: Episode) {
  return formatEpisodeCode(episode.season, episode.number)
}

// The app router resolves this hash; the subtitles page owns the query handling.
export function episodeSubtitleHref(episodeId: string) {
  return `#subtitles?kind=episode&id=${encodeURIComponent(episodeId)}`
}

export function queueHref(protocol: string | null | undefined) {
  return protocol === 'torrent' ? '#torrents' : '#usenet'
}

// The shared status vocabulary from docs/DESIGN.md, applied to one episode.
export function episodeState(episode: Episode): Status {
  const status = normalizeStatus(episode.status)
  if (activeStatuses.has(status)) return { label: activeLabels[status], tone: 'signal', live: true }
  if (status === 'failed' || status === 'import-failed') return { label: 'Failed', tone: 'destructive' }
  if (bestFile(episode)) return status === 'cutoff-unmet' ? { label: 'Upgrade wanted', tone: 'info' } : { label: 'Downloaded', tone: 'neutral' }
  // The server status also covers an unmonitored series, whatever the episode's own flag says.
  if (!episode.monitored || status === 'unmonitored') return { label: 'Unmonitored', tone: 'faint' }
  if (isUpcoming(episode)) return { label: 'Coming soon', tone: 'neutral' }
  return { label: 'Missing', tone: 'signal' }
}

// Not upcoming, monitored, and without a usable file or below the cutoff; the one definition of "wanted".
export function isWanted(episode: Episode) {
  const status = normalizeStatus(episode.status)
  if (isUpcoming(episode) || activeStatuses.has(status)) return false
  return status === 'cutoff-unmet' || availableFiles(episode).length === 0
}

export type SeriesStateKey = 'downloading' | 'failed' | 'unmonitored' | 'missing' | 'waiting' | 'upgrade' | 'empty' | 'current'

export const seriesStates: Record<SeriesStateKey, Status> = {
  downloading: { label: 'Downloading', tone: 'signal', live: true },
  failed: { label: 'Failed', tone: 'destructive' },
  missing: { label: 'Missing', tone: 'signal' },
  waiting: { label: 'Waiting for a release', tone: 'neutral', badge: true },
  upgrade: { label: 'Upgrade wanted', tone: 'info' },
  unmonitored: { label: 'Unmonitored', tone: 'faint' },
  empty: { label: 'No episodes', tone: 'faint' },
  current: { label: 'Up to date', tone: 'neutral' },
}

export function seriesStateKey(series: Series): SeriesStateKey {
  const status = normalizeStatus(series.status)
  if (activeStatuses.has(status)) return 'downloading'
  if (status === 'failed' || status === 'import-failed') return 'failed'
  if (!series.monitored) return 'unmonitored'
  // With automatic downloads off, wanted episodes wait for a release chosen or searched by hand.
  if (series.wanted > 0) return series.autoDownload === false ? 'waiting' : 'missing'
  if (status === 'cutoff-unmet') return 'upgrade'
  return series.total > 0 ? 'current' : 'empty'
}

// Monitored series that may contribute wanted episodes.
export function seriesNeedsAttention(series: Series) {
  return series.monitored && (series.wanted > 0 || normalizeStatus(series.status) === 'cutoff-unmet')
}

// Hero library label when a series has files on disk; empty when nothing is downloaded yet.
export function seriesLibraryLabel(series: Pick<Series, 'downloaded' | 'total' | 'missing' | 'wantedMissing'>) {
  if (series.downloaded <= 0) return ''
  if (series.downloaded < series.total && (series.missing > 0 || (series.wantedMissing ?? 0) > 0)) {
    return `${series.downloaded} of ${series.total} in library`
  }
  return 'In library'
}

export type WantedGroup = { series: Series; episodes: Episode[] }

// Wanted episodes grouped by series, newest air date first within a group and across groups.
// A cached detail load must not outvote a summary that now says nothing is wanted.
export function wantedGroups(series: Series[], details: Record<string, Series>, monitored: boolean): WantedGroup[] {
  const groups: WantedGroup[] = []
  for (const item of series) {
    if (item.monitored !== monitored || (monitored && !seriesNeedsAttention(item))) continue
    const episodes = (details[item.id]?.episodes ?? []).filter(
      (episode) => isWanted(episode) && (!monitored || episode.monitored),
    )
    if (episodes.length === 0) continue
    episodes.sort((a, b) => (airDateValue(b.airDate) ?? 0) - (airDateValue(a.airDate) ?? 0))
    groups.push({ series: item, episodes })
  }
  return groups.sort((a, b) => (airDateValue(b.episodes[0].airDate) ?? 0) - (airDateValue(a.episodes[0].airDate) ?? 0))
}

export const templateTokens = [
  { token: '{title}', label: 'Series title' },
  { token: '{year}', label: 'Series year' },
  { token: '{imdbId}', label: 'IMDb ID' },
  { token: '{quality}', label: 'Release quality' },
  { token: '{season}', label: 'Season number' },
  { token: '{episode}', label: 'Episode number' },
  { token: '{episodeCode}', label: 'S01E02 episode code' },
  { token: '{episodeTitle}', label: 'Episode title' },
  { token: '{original}', label: 'Original release name' },
  { token: '{part}', label: 'Part number for split files' },
]
