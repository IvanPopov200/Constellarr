import { request, type Filled } from '@/lib/api'
import type { StreamData } from '@/lib/events'
import type * as Types from '@api/types'

export type TorrentStatus = TorrentJob['status']
export type TorrentProcessing = Types.TorrentsProcessing
export type TorrentProcessingState = TorrentProcessing['state']
export type TorrentFile = Types.TorrentsFile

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

// The server writes the seed limit origins and peer directions as literals rather than named constants.
export type SeedLimitOrigin = 'torrent' | 'source' | 'default'
// Effective seed limits: private torrents need both, public ones stop at either.
export type TorrentJob = Omit<Types.TorrentsJob, 'seedRatioFrom' | 'seedTimeFrom'> & { seedRatioFrom: SeedLimitOrigin; seedTimeFrom: SeedLimitOrigin }
export type TorrentPeer = Omit<Types.TorrentsPeer, 'direction'> & { direction: 'incoming' | 'outgoing' }
type Detail = Omit<Types.TorrentsDetail, 'job' | 'peers'> & { job: TorrentJob; peers: TorrentPeer[] | null }
export type TorrentDetail = Filled<Detail, 'peers'>
export type TorrentSearchResult = Types.TorrentsSearchResult
export type TorrentSearchResponse = Types.TorrentsSearchResponse
export type PublicIndexer = Types.TorrentsPublicCatalogEntry
export type PrivateIndexer = Types.TorrentsPrivateEntry
// Hand-written: the server's login field carries an untyped value that depends on its type.
export type TrackerOption = { value: string | number; name: string }
export type TrackerField = { name: string; label: string; helpText?: string } & (
  | { type: 'textbox' | 'password'; value?: string }
  | { type: 'checkbox'; value?: boolean }
  | { type: 'number'; value?: number }
  | { type: 'select'; options?: TrackerOption[]; value?: string | number }
)

export type TorrentSource = Types.TorrentsSource

// An omitted limit stays as it is; null follows the torrent's source and then the defaults.
export type TorrentLimits = { seedRatioLimit?: number | null; seedTimeLimitMinutes?: number | null }

export type TorrentSourceInput = Types.TorrentsSourceBody
export type TorrentSourceTest = Types.TorrentsSourceTest
export type TorrentSettings = Types.TorrentsSettings

export type TorrentSettingsUpdate = Types.TorrentsSettingsBody

export type TorrentHealth = Types.TorrentsHealth

type AddBody = Types.TorrentsAddBody
// One source per request: a magnet link, a base64 .torrent file, or a Torznab search result.
export type TorrentAddInput =
  | Required<Pick<AddBody, 'magnet'>>
  | (Required<Pick<AddBody, 'torrent'>> & Pick<AddBody, 'filename'>)
  | Required<Pick<AddBody, 'sourceId' | 'resultId'>>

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
    request<Detail>(`/torrents/${encodeURIComponent(id)}`, { signal }).then((detail): TorrentDetail => ({ ...detail, peers: detail.peers ?? [] })),
  add: (input: TorrentAddInput) => request<TorrentJob>('/torrents', { method: 'POST', body: input }),
  pause: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/pause`, { method: 'POST' }),
  resume: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/resume`, { method: 'POST' }),
  cancel: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  reject: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/reject`, { method: 'POST' }),
  recheck: (id: string) => request<TorrentJob>(`/torrents/${encodeURIComponent(id)}/recheck`, { method: 'POST' }),
  reorder: (ids: string[]) => request<unknown>('/torrents/order', { method: 'PUT', body: { ids } }),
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
    request<Types.TorrentsPublicCatalog>('/torrent-sources/catalog', { signal }),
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
