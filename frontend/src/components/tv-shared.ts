import type { Episode, MovieFile, Series } from '@/lib/tv-api'

// Series detail fetches are capped so a large wanted list never floods the API.
export const detailFetchLimit = 40

export const monitorModes = [
  { value: 'all', label: 'All episodes', hint: 'Every episode and special, aired or not.' },
  { value: 'future', label: 'Future episodes', hint: 'Only episodes that have not aired yet.' },
  { value: 'missing', label: 'Missing episodes', hint: 'Episodes you do not have a file for yet.' },
  { value: 'existing', label: 'Existing episodes', hint: 'Only episodes you already have, so they can be upgraded.' },
  { value: 'first', label: 'First season', hint: 'Every episode of the first season.' },
  { value: 'latest', label: 'Latest season', hint: 'Every episode of the latest season.' },
  { value: 'none', label: 'None (unmonitored)', hint: 'No episodes. You pick every release yourself.' },
]

export function monitorModeLabel(value: string) {
  return monitorModes.find((mode) => mode.value === value)?.label ?? value
}

export function monitorModeHint(value: string) {
  return monitorModes.find((mode) => mode.value === value)?.hint
}

export const activeStatuses = new Set(['searching', 'downloading', 'importing', 'upgrading'])

const statusLabels: Record<string, string> = {
  empty: 'No episodes yet',
  idle: 'Nothing monitored',
  available: 'Downloaded',
  downloaded: 'Downloaded',
  importing: 'Importing',
  missing: 'Missing',
  wanted: 'Wanted',
  searching: 'Searching',
  queued: 'Queued',
  downloading: 'Downloading',
  paused: 'Paused',
  cancelled: 'Cancelled',
  upgrading: 'Upgrading',
  'cutoff-unmet': 'Cutoff unmet',
  'import-failed': 'Import failed',
  failed: 'Failed',
  unmonitored: 'Manual only',
}

export type StatusTone = 'success' | 'info' | 'warning' | 'destructive' | 'neutral'

const statusTones: Record<string, StatusTone> = {
  available: 'success',
  downloaded: 'success',
  importing: 'info',
  searching: 'info',
  downloading: 'info',
  upgrading: 'info',
  missing: 'warning',
  wanted: 'warning',
  'cutoff-unmet': 'warning',
  paused: 'warning',
  failed: 'destructive',
  'import-failed': 'destructive',
}

export function statusTone(status: string) {
  return statusTones[status] ?? 'neutral'
}

export function historyTone(type: string): StatusTone {
  if (/fail|error/.test(type)) return 'destructive'
  if (type === 'imported') return 'success'
  if (type === 'grabbed') return 'info'
  if (type === 'import-incomplete') return 'warning'
  return 'neutral'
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

export function availableFiles(episode: Episode): MovieFile[] {
  return (episode.files ?? []).filter((file) => !file.missing)
}

export function bestFile(episode: Episode): MovieFile | null {
  const files = availableFiles(episode)
  if (files.length === 0) return null
  return files.reduce((best, file) => (file.score >= best.score ? file : best))
}

// Unknown stays unknown: a series with no episodes yet reports no progress instead of a zero total.
export function seriesProgress(series: Series) {
  const total = Math.max(0, series.total || 0)
  const downloaded = Math.min(Math.max(0, series.downloaded || 0), total)
  const wanted = Math.max(0, series.wanted || 0)
  const percent = total > 0 ? Math.round((downloaded / total) * 100) : null
  return { downloaded, total, wanted, percent }
}

function seriesState(series: Series) {
  if (series.status) return series.status
  if (series.total > 0 && series.downloaded >= series.total) return 'downloaded'
  if (series.wanted > 0) return 'wanted'
  if (series.total > 0) return 'missing'
  return series.monitored ? 'wanted' : 'unmonitored'
}

// Monitored series that still need an episode file or a cutoff upgrade.
export function seriesNeedsAttention(series: Series) {
  return (
    series.monitored &&
    (series.wanted > 0 || (series.total > 0 && series.downloaded < series.total) || series.status === 'cutoff-unmet')
  )
}

// A series with no episodes has nothing to be missing yet, and one with automatic downloads on but no monitored episodes is idle.
export function stateKey(series: Series) {
  const key = normalizeStatus(seriesState(series))
  if (series.total === 0 && (key === 'missing' || key === 'wanted')) return 'empty'
  return key === 'unmonitored' && series.monitored ? 'idle' : key
}

export function statusLabel(status: string) {
  return statusLabels[status] ?? (status ? status.replace(/[-_]/g, ' ') : 'Unknown')
}

export function ratingText(rating: number | null | undefined) {
  return typeof rating === 'number' && rating > 0 ? rating.toFixed(1) : null
}

// Date-only values keep their written day; they are never shifted by a timezone.
export function airDateValue(value: string | null | undefined) {
  const text = (value ?? '').trim()
  if (!text) return null
  const match = text.match(/^(\d{4})-(\d{2})-(\d{2})/)
  const date = match
    ? new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
    : new Date(text)
  if (Number.isNaN(date.getTime())) return null
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
}

export function todayStart() {
  const now = new Date()
  return new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
}

export function formatDate(value: number | null) {
  if (value === null) return 'Unknown'
  return new Date(value).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })
}

export function formatDateTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? 'Unknown time' : date.toLocaleString()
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

export function queueLabel(protocol: string | null | undefined) {
  return protocol === 'torrent' ? 'Torrents' : 'Usenet'
}

// A monitored episode that needs a file, or a file that still sits below the profile cutoff.
export function episodeWanted(episode: Episode) {
  if (!episode.monitored) return false
  if (episode.status === 'cutoff-unmet') return true
  return availableFiles(episode).length === 0
}

export function isAired(episode: Episode) {
  const at = airDateValue(episode.airDate)
  return at !== null && at <= todayStart()
}

export type WantedRow = { series: Series; episode: Episode }

// Most recently aired first; episodes that still wait for a date come last.
function byAirDateDesc(a: WantedRow, b: WantedRow) {
  const left = airDateValue(a.episode.airDate)
  const right = airDateValue(b.episode.airDate)
  if (left === null && right === null) {
    if (a.episode.season !== b.episode.season) return a.episode.season - b.episode.season
    return a.episode.number - b.episode.number
  }
  if (left === null) return 1
  if (right === null) return -1
  return right - left
}

// Missing files and below-cutoff upgrades, minus future episodes, active downloads, and unmonitored series.
export function wantedRows(series: Series[], details: Record<string, Series>): WantedRow[] {
  const today = todayStart()
  const output: WantedRow[] = []
  for (const item of series) {
    if (!item.monitored) continue
    const detail = details[item.id]
    if (!detail) continue
    for (const episode of detail.episodes ?? []) {
      if (!episodeWanted(episode) || activeStatuses.has(episode.status)) continue
      const at = airDateValue(episode.airDate)
      if (at !== null && at > today) continue
      output.push({ series: item, episode })
    }
  }
  return output.sort(byAirDateDesc)
}

// Manual picks: series with automatic downloads off, listed only when the user asks for them.
export function manualWantedRows(series: Series[], details: Record<string, Series>): WantedRow[] {
  const today = todayStart()
  const output: WantedRow[] = []
  for (const item of series) {
    if (item.monitored) continue
    const detail = details[item.id]
    if (!detail) continue
    for (const episode of detail.episodes ?? []) {
      if (activeStatuses.has(episode.status)) continue
      if (episode.status !== 'cutoff-unmet' && availableFiles(episode).length > 0) continue
      const at = airDateValue(episode.airDate)
      if (at !== null && at > today) continue
      output.push({ series: item, episode })
    }
  }
  return output.sort(byAirDateDesc)
}

export function tagsOf(series: Series) {
  return strings(series.tags)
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
