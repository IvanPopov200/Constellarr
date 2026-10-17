import type { ComponentProps } from 'react'
import type { Badge } from '@/components/ui/badge'
import type { ProgressBar } from '@/components/ui/progress'
import { formatBytes } from '@/lib/format'
import type { TorrentJob, TorrentStatus } from '@/lib/torrents-api'

export type TorrentDisplayStatus = TorrentStatus | 'extracting'

export const statusLabels: Record<TorrentDisplayStatus, string> = {
  queued: 'Queued',
  metadata: 'Fetching metadata',
  checking: 'Checking',
  downloading: 'Downloading',
  seeding: 'Seeding',
  paused: 'Paused',
  completed: 'Completed',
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

type Stage = { badge: ComponentProps<typeof Badge>['variant']; bar: ComponentProps<typeof ProgressBar>['tone'] }

export const stageStyles: Record<TorrentDisplayStatus, Stage> = {
  queued: { badge: 'neutral', bar: 'muted' },
  metadata: { badge: 'info', bar: 'primary' },
  checking: { badge: 'info', bar: 'primary' },
  downloading: { badge: 'default', bar: 'primary' },
  seeding: { badge: 'success', bar: 'success' },
  paused: { badge: 'warning', bar: 'muted' },
  completed: { badge: 'success', bar: 'success' },
  failed: { badge: 'destructive', bar: 'destructive' },
  cancelled: { badge: 'neutral', bar: 'muted' },
  extracting: { badge: 'info', bar: 'primary' },
}

export const sourceLabels: Record<TorrentJob['source'], string> = {
  magnet: 'Magnet link',
  file: 'Torrent file',
  torznab: 'Indexer',
}

export function progressPercent(job: TorrentJob) {
  if (job.status === 'completed' || job.status === 'seeding') return 100
  if (job.piecesTotal <= 0) return 0
  return Math.min(100, Math.round((job.piecesDone / job.piecesTotal) * 100))
}

export function formatRate(bytesPerSecond: number) {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return '—'
  return `${formatBytes(bytesPerSecond)}/s`
}

export function formatETA(seconds: number) {
  if (!Number.isFinite(seconds) || seconds <= 0) return '—'
  if (seconds < 60) return `${Math.round(seconds)}s`
  const minutes = Math.round(seconds / 60)
  if (minutes < 60) return `${minutes}m`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h ${minutes % 60}m`
  return `${Math.floor(hours / 24)}d ${hours % 24}h`
}

export function formatRatio(ratio: number) {
  return Number.isFinite(ratio) && ratio > 0 ? ratio.toFixed(2) : '0.00'
}

export function formatSeedLimit(limit: number, minutes: number) {
  const ratio = limit > 0 ? `ratio ${limit}` : 'no ratio limit'
  const time = minutes > 0 ? `${minutes} min` : 'no time limit'
  return `${ratio} · ${time}`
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
