import type { Tone } from '@/components/download-row'
import { formatAge, formatBytes } from '../lib/format.ts'
import type { SeedLimitOrigin, TorrentJob, TorrentStatus } from '@/lib/torrents-api'

export type TorrentDisplayStatus = TorrentStatus | 'extracting'

export const statusLabels: Record<TorrentDisplayStatus, string> = {
  queued: 'Queued',
  metadata: 'Finding metadata',
  checking: 'Checking',
  downloading: 'Downloading',
  seeding: 'Seeding',
  paused: 'Paused',
  completed: 'Finished',
  failed: 'Failed',
  cancelled: 'Cancelled',
  extracting: 'Extracting',
}

// displayStatus reports archive extraction without changing the engine status.
export function displayStatus(job: TorrentJob): TorrentDisplayStatus {
  const state = job.processing?.state
  if (state === 'pending' || state === 'running') return 'extracting'
  return job.status
}

export function isExtracting(job: TorrentJob) {
  const state = job.processing?.state
  return state === 'pending' || state === 'running'
}

export const stageTones: Record<TorrentDisplayStatus, Tone> = {
  queued: 'muted',
  metadata: 'live',
  checking: 'live',
  downloading: 'live',
  seeding: 'muted',
  paused: 'muted',
  completed: 'muted',
  failed: 'danger',
  cancelled: 'quiet',
  extracting: 'live',
}

// Finished torrents leave the active list; seeding ones stay because they still use the connection.
export function isFinishedTorrent(job: TorrentJob) {
  return (job.status === 'completed' || job.status === 'failed' || job.status === 'cancelled') && !isExtracting(job)
}

export const sourceLabels: Record<TorrentJob['source'], string> = {
  magnet: 'Magnet link',
  file: 'Torrent file',
  torznab: 'Indexer',
}

export function progressPercent(job: TorrentJob) {
  if (job.status === 'completed' || job.status === 'seeding') return 100
  if (job.bytesTotal > 0) return Math.min(100, Math.floor((job.bytesDone / job.bytesTotal) * 100))
  if (job.piecesTotal <= 0) return 0
  return Math.min(100, Math.round((job.piecesDone / job.piecesTotal) * 100))
}

export function formatRate(bytesPerSecond: number) {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return '—'
  return `${formatBytes(bytesPerSecond)}/s`
}

const maxETASeconds = 30 * 86_400

export function formatETA(seconds: number) {
  if (!Number.isFinite(seconds) || seconds <= 0 || seconds > maxETASeconds) return '—'
  if (seconds < 60) return `${Math.round(seconds)} s`
  const minutes = Math.round(seconds / 60)
  if (minutes < 60) return `${minutes} min`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours} h ${minutes % 60} min`
  return `${Math.floor(hours / 24)} d ${hours % 24} h`
}

// Server errors are wrapped Go errors in lower case.
export function sentence(text: string) {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function isMissingReleaseError(error: string) {
  return /missing segment|missing articles|damaged blocks exceed|release is unavailable|release rejected/i.test(error)
}

// The par2 stage's errors end in "retry the download", which only fits next to a Retry button; say what went wrong instead.
export function failureText(error: string) {
  if (/missing segment\(s\) and no PAR2/i.test(error)) return 'Some articles are missing and the release has no repair data.'
  if (/missing segment\(s\) and PAR2 recovery could not repair/i.test(error)) return 'Some articles are missing and repair could not rebuild them.'
  if (/damaged blocks exceed/i.test(error)) return 'Too many articles are missing for PAR2 repair to rebuild this release.'
  if (/too many missing articles|release is unavailable/i.test(error)) return 'This release is missing or incomplete on the configured Usenet servers.'
  if (/release rejected by user/i.test(error)) return 'Release rejected and blocklisted.'
  return sentence(error.replace(/; retry the download$/i, ''))
}

export function formatRatio(ratio: number) {
  return Number.isFinite(ratio) && ratio > 0 ? ratio.toFixed(2) : '0.00'
}

const minutesPerDay = 1440

export function formatSeedTime(minutes: number) {
  if (minutes >= minutesPerDay) {
    const days = Math.round((minutes / minutesPerDay) * 10) / 10
    return `${days} ${days === 1 ? 'day' : 'days'}`
  }
  return minutes >= 60 ? `${Math.round((minutes / 60) * 10) / 10} h` : `${minutes} min`
}

// A job's seed rule as a sentence: private torrents need both limits, public ones stop at the first.
export function seedRuleText(job: TorrentJob) {
  const parts = [job.seedRatioLimit > 0 && `ratio ${formatRatio(job.seedRatioLimit)}`, job.seedTimeLimitMinutes > 0 && formatSeedTime(job.seedTimeLimitMinutes)].filter(Boolean)
  if (parts.length === 0) return 'Stops seeding when the download finishes'
  return `Seeds until ${parts.join(job.seedRule === 'both' ? ' and ' : ' or ')}`
}

// What 0 means for a limit under each rule, worded the same in settings and on the torrent sheet.
export const zeroLimitHint = { both: '0 counts as already met.', either: '0 turns this limit off.' } as const

const limitOrigins: Record<SeedLimitOrigin, string> = { default: 'from the defaults', source: 'from its Torznab source', torrent: 'set for this torrent' }

export function seedOriginText(job: TorrentJob) {
  if (job.seedRatioFrom === job.seedTimeFrom) return `${sentence(limitOrigins[job.seedRatioFrom])}.`
  return `Ratio ${limitOrigins[job.seedRatioFrom]}, time ${limitOrigins[job.seedTimeFrom]}.`
}

export function magnetIsValid(value: string) {
  return /^magnet:\?[^]*xt=urn:btih:[a-z0-9]+/i.test(value.trim())
}

export function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onerror = () => reject(new Error('The torrent file could not be read.'))
    reader.onload = () => {
      const result = typeof reader.result === 'string' ? reader.result : ''
      const separator = result.indexOf(',')
      resolve(separator >= 0 ? result.slice(separator + 1) : result)
    }
    reader.readAsDataURL(file)
  })
}

export function parseCategories(value: string): number[] | null {
  const trimmed = value.trim()
  if (!trimmed) return []
  const parts = trimmed.split(',').map((part) => part.trim())
  const categories: number[] = []
  for (const part of parts) {
    const category = Number(part)
    if (!Number.isInteger(category) || category < 1 || category > 1_000_000) return null
    categories.push(category)
  }
  return categories
}

export const torrentName = (job: TorrentJob) => job.name || job.title || job.infoHash

// Meta line parts for each torrent stage, shared by the queue row and the detail sheet.
export function torrentParts(job: TorrentJob) {
  const status = displayStatus(job)
  const peers = job.peers > 0 && `${job.peers.toLocaleString()} ${job.peers === 1 ? 'peer' : 'peers'}`
  if (status === 'downloading') {
    const eta = formatETA(job.etaSeconds)
    return [`${progressPercent(job)}%`, job.downloadRate > 0 && `↓ ${formatRate(job.downloadRate)}`, eta !== '—' && `${eta} left`, peers || 'waiting for peers']
  }
  if (status === 'seeding') return [job.uploadRate > 0 && `↑ ${formatRate(job.uploadRate)}`, `ratio ${formatRatio(job.ratio)}`, peers]
  if (status === 'metadata') return [peers || 'waiting for peers']
  if (status === 'checking' || status === 'paused') return [`${progressPercent(job)}%`]
  if (status === 'extracting') return [job.status === 'seeding' && 'originals seeding']
  return [isFinishedTorrent(job) && formatAge(job.completedAt ?? job.updatedAt), job.ratio > 0 && `ratio ${formatRatio(job.ratio)}`]
}

export function torrentError(job: TorrentJob) {
  if (job.processing?.state === 'failed') return sentence(job.processing.error || 'The download could not be prepared for import.')
  return job.error ? sentence(job.error) : null
}
