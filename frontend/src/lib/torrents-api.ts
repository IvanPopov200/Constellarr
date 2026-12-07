import { request, type JobLink } from '@/lib/api'
import type { StreamData } from '@/lib/events'

export type TorrentStatus =
  | 'queued'
  | 'metadata'
  | 'checking'
  | 'downloading'
  | 'seeding'
  | 'paused'
  | 'completed'
  | 'failed'
  | 'cancelled'

export type TorrentProcessingState = 'pending' | 'running' | 'completed' | 'failed' | 'skipped'

export type TorrentProcessing = { state: TorrentProcessingState; error?: string }

export type TorrentFile = { name: string; size: number; done: number; url?: string }

export const torrentTopics = ['torrents']

// A streamed progress event moves a row's figures without loading the list again.
export const patchTorrent = (job: TorrentJob, data: StreamData): TorrentJob | null =>
  job.bytesTotal > 0
    ? {
        ...job,
        bytesDone: Math.round((job.bytesTotal * (data.percent ?? 0)) / 100),
        downloadRate: data.bytesPerSecond ?? 0,
        etaSeconds: data.remainingSeconds ?? 0,
        uploadRate: data.uploadBytesPerSecond ?? job.uploadRate,
        uploaded: data.uploaded ?? job.uploaded,
        ratio: data.uploaded === undefined ? job.ratio : data.uploaded / job.bytesTotal,
        peers: data.peers ?? job.peers,
        seeds: data.seeds ?? job.seeds,
        seedingElapsedSeconds: data.seedingSeconds ?? job.seedingElapsedSeconds,
      }
    : null

export type TorrentJob = {
  id: string
  infoHash: string
  name: string
  title?: string
  releaseId?: string
  source: 'magnet' | 'file' | 'torznab'
  status: TorrentStatus
  private: boolean
  bytesDone: number
  bytesTotal: number
  uploaded: number
  downloadRate: number
  uploadRate: number
  ratio: number
  peers: number
  seeds: number
  piecesDone: number
  piecesTotal: number
  etaSeconds: number
  sourceId?: string
  // Effective seed limits: private torrents need both, public ones stop at either.
  seedRatioLimit: number
  seedTimeLimitMinutes: number
  seedRule: 'both' | 'either'
  seedRatioFrom: SeedLimitOrigin
  seedTimeFrom: SeedLimitOrigin
  seedingElapsedSeconds: number
  addedAt: string
  updatedAt: string
  completedAt?: string
  error?: string
  files: TorrentFile[]
  processing?: TorrentProcessing
  // The movie, episodes or album the torrent was grabbed for; absent for one added by hand.
  link?: JobLink
}

export type TorrentPeer = {
  address: string
  client?: string
  direction: 'incoming' | 'outgoing'
  progress: number
}

export type TorrentDetail = { job: TorrentJob; peers: TorrentPeer[]; extracted?: TorrentFile[] }

export type TorrentSearchResult = {
  id: string
  sourceId: string
  source: string
  title: string
  size: number
  seeders: number
  leechers: number
  published?: string
  category?: string
  magnet?: string
}

export type TorrentSearchResponse = {
  results: TorrentSearchResult[]
  errors?: { source: string; error: string }[]
}

export type PublicIndexer = {
  id: string
  name: string
  description: string
  language: string
  website: string
  categories: string[]
  direct: boolean
}

export type PrivateIndexer = Pick<PublicIndexer, 'id' | 'name' | 'description' | 'language'> & { privacy: string }
export type TrackerOption = { value: string | number; name: string }
export type TrackerField = { name: string; label: string; helpText?: string } & (
  | { type: 'textbox' | 'password'; value?: string }
  | { type: 'checkbox'; value?: boolean }
  | { type: 'number'; value?: number }
  | { type: 'select'; options?: TrackerOption[]; value?: string | number }
)

export type TorrentSource = {
  managed?: boolean
  id: string
  definitionId?: string
  name: string
  url: string
  categories: number[]
  enabled: boolean
  apiKeyConfigured: boolean
  caps?: string[]
  // Null follows the default seed limits.
  seedRatioLimit: number | null
  seedTimeLimitMinutes: number | null
  minSeeders: number
  rssCheckedAt?: string
  rssRetryAt?: string
  rssError?: string
}

export type SeedLimitOrigin = 'torrent' | 'source' | 'default'

// An omitted limit stays as it is; null follows the torrent's source and then the defaults.
export type TorrentLimits = { seedRatioLimit?: number | null; seedTimeLimitMinutes?: number | null }

export type TorrentSourceInput = {
  definitionId?: string
  name: string
  url: string
  apiKey?: string
  categories: number[]
  enabled: boolean
  seedRatioLimit: number | null
  seedTimeLimitMinutes: number | null
  minSeeders: number
}

export type TorrentSourceTest = { ok: boolean; caps: string[]; error?: string }

export type TorrentSettings = {
  directory: string
  listenPort: number
  dhtEnabled: boolean
  pexEnabled: boolean
  maxActiveJobs: number
  downloadLimitKBps: number
  uploadLimitKBps: number
  seedRatioLimit: number
  seedTimeLimitMinutes: number
  privateSeedRatioLimit: number
  privateSeedTimeLimitMinutes: number
  restartRequired?: boolean
}

export type TorrentSettingsUpdate = {
  listenPort: number
  dhtEnabled: boolean
  pexEnabled: boolean
  maxActiveJobs: number
  downloadLimitKBps: number
  uploadLimitKBps: number
  seedRatioLimit: number
  seedTimeLimitMinutes: number
  privateSeedRatioLimit: number
  privateSeedTimeLimitMinutes: number
}

export type TorrentHealth = {
  ok: boolean
  started: boolean
  listenPort: number
  dhtEnabled: boolean
  pexEnabled: boolean
  activeJobs: number
  queuedJobs: number
  failedJobs: number
  processingJobs: number
  error?: string
}

export type TorrentAddInput =
  | { magnet: string }
  | { torrent: string; filename?: string }
  | { sourceId: string; resultId: string }

export function isActiveTorrent(job: TorrentJob) {
  return (
    job.status !== 'completed' &&
    job.status !== 'failed' &&
    job.status !== 'paused' &&
    job.status !== 'cancelled'
  )
}

export const torrentsApi = {
  list: (signal?: AbortSignal) => request<{ jobs: TorrentJob[] }>('/torrents?limit=100', { signal }).then((data) => data.jobs),
  detail: (id: string, signal?: AbortSignal) =>
    request<TorrentDetail>(`/torrents/${encodeURIComponent(id)}`, { signal }),
  add: (input: TorrentAddInput) => request<TorrentJob>('/torrents', { method: 'POST', body: input }),
  pause: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/pause`, { method: 'POST' }),
  resume: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/resume`, { method: 'POST' }),
  cancel: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  recheck: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/recheck`, { method: 'POST' }),
  setLimits: (id: string, limits: TorrentLimits) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/limits`, { method: 'PUT', body: limits }),
  remove: (id: string, files: boolean) =>
    request<{ id: string; filesRemoved: boolean }>(
      `/torrents/${encodeURIComponent(id)}?files=${files ? 'true' : 'false'}`,
      { method: 'DELETE' },
    ),
  search: (query: string, sourceId: string, signal?: AbortSignal) => {
    const params = new URLSearchParams({ q: query })
    if (sourceId) params.set('source', sourceId)
    return request<TorrentSearchResponse>(`/torrents/search?${params.toString()}`, { signal })
  },
  publicIndexers: (signal?: AbortSignal) =>
    request<{ entries: PublicIndexer[]; stale: boolean }>('/torrent-sources/catalog', { signal }),
  privateIndexers: (signal?: AbortSignal) =>
    request<{ entries: PrivateIndexer[] }>('/torrent-sources/private-catalog', { signal }),
  privateIndexer: (id: string, signal?: AbortSignal) =>
    request<{ fields: TrackerField[] }>(`/torrent-sources/private-catalog/${encodeURIComponent(id)}`, { signal }),
  connectPrivateIndexer: (id: string, fields: Record<string, string | boolean | number>) =>
    request<TorrentSource>(`/torrent-sources/private-catalog/${encodeURIComponent(id)}/connect`, { method: 'POST', body: { fields } }),
  listSources: (signal?: AbortSignal) =>
    request<{ sources: TorrentSource[] }>('/torrent-sources', { signal }).then((data) => data.sources),
  createSource: (input: TorrentSourceInput) => request<TorrentSource>('/torrent-sources', { method: 'POST', body: input }),
  updateSource: (id: string, input: TorrentSourceInput) =>
    request<TorrentSource>(`/torrent-sources/${encodeURIComponent(id)}`, { method: 'PUT', body: input }),
  deleteSource: (id: string) =>
    request<{ id: string }>(`/torrent-sources/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  testSource: (id: string) =>
    request<TorrentSourceTest>(`/torrent-sources/${encodeURIComponent(id)}/test`, { method: 'POST' }),
  settings: (signal?: AbortSignal) => request<TorrentSettings>('/torrents/settings', { signal }),
  saveSettings: (input: TorrentSettingsUpdate) =>
    request<TorrentSettings>('/torrents/settings', { method: 'PUT', body: input }),
  health: (signal?: AbortSignal) => request<TorrentHealth>('/torrents/health', { signal }),
}
