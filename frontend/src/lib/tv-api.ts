import type * as Types from '@api/types'
import { request, type Job, type Release, type RequestOptions } from '@/lib/api'
import type {
  MovieFile,
  MovieProfile,
  ReleaseDecision,
  RenameResult,
  RootFolder,
  SyncResult,
  Title,
} from '@/lib/movies-api'

export type { Job, MovieFile, MovieProfile, ReleaseDecision, RenameResult, RootFolder, Release, SyncResult, Title }

const basePath = '/api/v1'

export type SeriesTitle = Types.MetadataTitle
export type Series = Types.TvSeries
export type Episode = Types.TvEpisode
export type Target = Types.TvTarget
export type AddSeriesInput = Types.TvAddInput
export type BulkSeriesInput = Types.TvBulkInput
export type MonitorInput = Types.TvMonitorInput
// The episode route takes an episode; a manual one needs only its numbers.
export type ManualEpisodeInput = Pick<Episode, 'season' | 'number'> & Partial<Pick<Episode, 'title' | 'airDate'>>
export type TvRelease = Types.TvRelease
export type TvHistoryEntry = Types.TvHistory
export type CalendarEntry = Types.TvCalendarEntry
export type ScanCandidate = Types.TvCandidate
export type ImportInput = Types.TvImportInput
export type TvConfig = Types.TvConfig

function seriesPath(id: string, suffix = '') {
  return `/tv/${encodeURIComponent(id)}${suffix}`
}

// Go nil slices serialize as null; treat them as empty lists.
async function requestArray<T>(path: string, options: RequestOptions = {}): Promise<T[]> {
  const result = await request<T[] | null>(path, options)
  return Array.isArray(result) ? result : []
}

export const tvApi = {
  list: (signal?: AbortSignal) => requestArray<Series>('/tv', { signal }),
  detail: (id: string, signal?: AbortSignal) => request<Series>(seriesPath(id), { signal }),
  add: (input: AddSeriesInput) => request<Series>('/tv', { method: 'POST', body: input }),
  update: (id: string, series: Series) =>
    request<Series>(seriesPath(id), { method: 'PUT', body: { ...series, episodes: undefined } }),
  remove: (id: string, deleteFiles: boolean) =>
    request<{ ok: boolean }>(`${seriesPath(id)}?deleteFiles=${deleteFiles ? 'true' : 'false'}`, {
      method: 'DELETE',
    }),
  deleteFile: (id: string, file: MovieFile) =>
    request<Series>(`${seriesPath(id, '/file')}?rootId=${encodeURIComponent(file.rootId)}&path=${encodeURIComponent(file.path)}`, { method: 'DELETE' }),
  bulk: (input: BulkSeriesInput) => requestArray<Series>('/tv/bulk', { method: 'POST', body: input }),
  discover: (query: string, page = 1, signal?: AbortSignal) =>
    requestArray<SeriesTitle>(`/tv/discover?q=${encodeURIComponent(query)}&page=${page}`, { signal }),
  refresh: (id: string) => request<Series>(seriesPath(id, '/refresh'), { method: 'POST', body: {} }),
  addEpisode: (id: string, input: ManualEpisodeInput) =>
    request<Episode>(seriesPath(id, '/episodes'), { method: 'POST', body: input }),
  removeEpisode: (id: string, episodeId: string) =>
    request<{ ok: boolean }>(seriesPath(id, `/episodes/${encodeURIComponent(episodeId)}`), { method: 'DELETE' }),
  monitor: (id: string, input: MonitorInput) =>
    request<Series>(seriesPath(id, '/monitor'), { method: 'POST', body: input }),
  search: (id: string, target: Target, signal?: AbortSignal) =>
    requestArray<TvRelease>(seriesPath(id, '/search'), { method: 'POST', body: target, signal }),
  grab: (id: string, input: Types.TvGrabInput) =>
    request<Job>(seriesPath(id, '/grab'), { method: 'POST', body: input }),
  rename: (id: string, preview: boolean) =>
    request<RenameResult>(seriesPath(id, '/rename'), { method: 'POST', body: { preview } }),
  history: (id: string, signal?: AbortSignal) =>
    requestArray<TvHistoryEntry>(seriesPath(id, '/history'), { signal }),
  allHistory: (signal?: AbortSignal) => requestArray<TvHistoryEntry>('/tv/history', { signal }),
  jellyfinLink: (id: string, signal?: AbortSignal) => request<{ url: string }>(seriesPath(id, '/jellyfin'), { signal }),
  calendar: (signal?: AbortSignal) => requestArray<CalendarEntry>('/tv/calendar', { signal }),
  calendarIcsUrl: () => `${basePath}/tv/calendar.ics`,
  fileUrl: (id: string, path: string) => `${basePath}${seriesPath(id, '/file')}?path=${encodeURIComponent(path)}`,
  scan: (rootId: string, signal?: AbortSignal) =>
    requestArray<ScanCandidate>('/tv/scan', { method: 'POST', body: { rootId }, signal }),
  importFiles: (input: ImportInput) => request<Series>('/tv/import', { method: 'POST', body: input }),
  sync: () => request<SyncResult>('/tv/sync', { method: 'POST', body: {} }),
  config: (signal?: AbortSignal) => request<TvConfig>('/tv-config', { signal }),
  saveConfig: (config: TvConfig) => request<TvConfig>('/tv-config', { method: 'PUT', body: config }),
}
