import type * as Types from '@api/types'
import { request, type RequestOptions, type Job } from '@/lib/api'

const basePath = '/api/v1'

export type RootFolder = Types.MoviesRootFolder
export type MovieConfig = Types.MoviesConfig
export type Title = Types.MetadataTitle
export type MovieFile = Types.MoviesFile
export type Movie = Types.MoviesMovie
export type HistoryEntry = Types.MoviesHistory
export type QualityRule = Types.QualityRule
export type MovieProfile = Types.QualityProfile
export type ReleaseDetails = Types.QualityDetails
export type ReleaseDecision = Types.QualityDecision
export type MovieRelease = Types.MoviesRelease
export type Watchlist = Types.MoviesWatchlist
export type ScanCandidate = Types.MoviesCandidate
export type SyncResult = Types.MoviesSyncResult
export type ConfigTest = Types.MoviesConnectionTests
export type RenameResult = Types.MoviesRenameResult
export type AddMovieInput = Types.MoviesAddInput
export type BulkEditInput = Types.MoviesBulkInput

function moviePath(id: string, suffix = '') {
  return `/movies/${encodeURIComponent(id)}${suffix}`
}

// One card of the signed-in person's Jellyfin rows; libraryId is set when a library title shares its IMDb ID.
export type JellyfinItem = Types.MoviesJellyfinItem
// error is sent to administrators only, when Jellyfin could not be read.
export type JellyfinRows = Types.MoviesJellyfinRows & { error?: string }

// Without a public Jellyfin address an unmatched card has nowhere to open, so Home leaves it out.
export const jellyfinCardShown = (item: JellyfinItem) => Boolean(item.libraryId || item.url)

export const jellyfinRowCount = (rows: JellyfinRows) => [rows.continueWatching ?? [], rows.nextUp ?? []].filter((items) => items.some(jellyfinCardShown)).length

// Go nil slices serialize as null; treat them as empty lists.
async function requestArray<T>(path: string, options: RequestOptions = {}): Promise<T[]> {
  const result = await request<T[] | null>(path, options)
  return Array.isArray(result) ? result : []
}

export const moviesApi = {
  list: (signal?: AbortSignal) => requestArray<Movie>('/movies', { signal }),
  get: (id: string, signal?: AbortSignal) => request<Movie>(moviePath(id), { signal }),
  discover: (query: string, page = 1, signal?: AbortSignal) =>
    requestArray<Title>(`/movies/discover?q=${encodeURIComponent(query)}&page=${page}`, { signal }),
  add: (input: AddMovieInput) => request<Movie>('/movies', { method: 'POST', body: input }),
  update: (movie: Types.MoviesUpdateInput) => request<Movie>(moviePath(movie.id), { method: 'PUT', body: movie }),
  remove: (id: string, deleteFiles: boolean) => request<{ ok: boolean }>(`${moviePath(id)}?deleteFiles=${deleteFiles}`, { method: 'DELETE' }),
  deleteFile: (id: string, file: MovieFile) =>
    request<Movie>(`${moviePath(id, '/file')}?rootId=${encodeURIComponent(file.rootId)}&path=${encodeURIComponent(file.path)}`, { method: 'DELETE' }),
  bulkEdit: (input: BulkEditInput) => requestArray<Movie>('/movies/bulk', { method: 'POST', body: input }),
  searchReleases: (id: string, signal?: AbortSignal) =>
    requestArray<MovieRelease>(moviePath(id, '/search'), { method: 'POST', body: {}, signal }),
  grab: (id: string, releaseId: string, override = false) =>
    request<Job>(moviePath(id, '/grab'), { method: 'POST', body: { releaseId, override } }),
  refresh: (id: string) => request<Movie>(moviePath(id, '/refresh'), { method: 'POST', body: {} }),
  rename: (id: string, preview: boolean) =>
    request<RenameResult>(moviePath(id, '/rename'), { method: 'POST', body: { preview } }),
  history: (id: string, signal?: AbortSignal) =>
    requestArray<HistoryEntry>(moviePath(id, '/history'), { signal }),
  allHistory: (signal?: AbortSignal) => requestArray<HistoryEntry>('/movies/history', { signal }),
  jellyfinLink: (id: string, signal?: AbortSignal) => request<{ url: string }>(moviePath(id, '/jellyfin'), { signal }),
  jellyfinRows: (signal?: AbortSignal) => request<JellyfinRows>('/home/jellyfin', { signal }),
  fileUrl: (id: string, path: string) =>
    `${basePath}${moviePath(id, '/file')}?path=${encodeURIComponent(path)}`,
  calendar: (signal?: AbortSignal) => requestArray<Movie>('/movies/calendar', { signal }),
  calendarIcsUrl: () => `${basePath}/movies/calendar.ics`,
  scan: (rootId: string, signal?: AbortSignal) =>
    requestArray<ScanCandidate>('/movies/scan', { method: 'POST', body: { rootId }, signal }),
  importFile: (input: Types.MoviesImportInput) =>
    request<Movie>('/movies/import', { method: 'POST', body: input }),
  sync: () => request<SyncResult>('/movies/sync', { method: 'POST', body: {} }),
  profiles: (signal?: AbortSignal) => requestArray<MovieProfile>('/movie-profiles', { signal }),
  saveProfile: (profile: MovieProfile) =>
    request<MovieProfile>('/movie-profiles', { method: 'PUT', body: profile }),
  deleteProfile: (id: string) =>
    request<{ ok: boolean }>(`/movie-profiles/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  config: (signal?: AbortSignal) => request<MovieConfig>('/movie-config', { signal }),
  saveConfig: (config: MovieConfig) => request<MovieConfig>('/movie-config', { method: 'PUT', body: config }),
  testConfig: () => request<ConfigTest>('/movie-config/test', { method: 'POST', body: {} }),
  watchlists: (signal?: AbortSignal) => requestArray<Watchlist>('/movie-watchlists', { signal }),
  saveWatchlist: (watchlist: Types.MoviesWatchlistInput) =>
    request<Watchlist>('/movie-watchlists', { method: 'PUT', body: watchlist }),
  deleteWatchlist: (id: string) =>
    request<{ ok: boolean }>(`/movie-watchlists/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  syncWatchlist: (id: string) =>
    request<{ added: number }>(`/movie-watchlists/${encodeURIComponent(id)}/sync`, {
      method: 'POST',
      body: {},
    }),
}
