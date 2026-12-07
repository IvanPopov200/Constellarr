import type * as Types from '@api/types'
import { request, type Job, type RequestOptions } from '@/lib/api'

const basePath = '/api/v1'

export type RootFolder = Types.MusicRootFolder
export type QualityProfile = Omit<Types.MusicQualityProfile, 'formats'> & { formats: string[] }
// The client fills in the lists the server may send as null.
export type MusicConfig = Omit<Types.MusicConfig, 'rootFolders' | 'qualityProfiles'> & { rootFolders: RootFolder[]; qualityProfiles: QualityProfile[] }
export type TrackFile = Types.MusicTrackFile
export type Track = Types.MusicTrack
export type AlbumFile = Types.MusicFile
export type Album = Types.MusicAlbum
export type Artist = Types.MusicArtist
export type ReleaseDecision = Types.MusicDecision
export type MusicRelease = Types.MusicRelease
export type HistoryEntry = Types.MusicHistory
export type Candidate = Types.MusicCandidate
export type ArtistResult = Types.MusicArtistResult
export type AlbumResult = Types.MusicAlbumResult
export type DiscoverResult = Types.MusicDiscoverResult
export type MusicSyncResult = Types.MusicSyncResult
export type RenameResult = Omit<Types.MusicRenameResult, 'files'> & { files: Types.MusicRenameFile[] }
export type MusicConnectionTests = Types.MusicConnectionTests
export type AddArtistInput = Types.MusicAddArtistInput
export type AddAlbumInput = Types.MusicAddAlbumInput

// Go nil slices serialize as null; treat them as empty lists.
async function requestArray<T>(path: string, options: RequestOptions = {}): Promise<T[]> {
  const result = await request<T[] | null>(path, options)
  return Array.isArray(result) ? result : []
}

const normalizeConfig = (config: Types.MusicConfig): MusicConfig => ({
  ...config,
  rootFolders: config.rootFolders ?? [],
  qualityProfiles: (config.qualityProfiles ?? []).map((profile) => ({ ...profile, formats: profile.formats ?? [] })),
})

function albumPath(id: string, suffix = '') {
  return `/music/albums/${encodeURIComponent(id)}${suffix}`
}

export const musicApi = {
  config: (signal?: AbortSignal) => request<Types.MusicConfig>('/music/config', { signal }).then(normalizeConfig),
  saveConfig: (config: MusicConfig) => request<Types.MusicConfig>('/music/config', { method: 'PUT', body: config }).then(normalizeConfig),
  // Applies a partial change on top of the stored configuration so edits made on other settings pages survive.
  updateConfig: async (change: (current: MusicConfig) => Partial<MusicConfig>) => {
    const current = normalizeConfig(await request<Types.MusicConfig>('/music/config'))
    return request<Types.MusicConfig>('/music/config', { method: 'PUT', body: { ...current, ...change(current) } }).then(normalizeConfig)
  },
  testConfig: () => request<MusicConnectionTests>('/music/config/test', { method: 'POST', body: {} }),

  artists: (signal?: AbortSignal) => requestArray<Artist>('/music/artists', { signal }),
  artist: (id: string, signal?: AbortSignal) => request<Artist>(`/music/artists/${encodeURIComponent(id)}`, { signal }),
  addArtist: (input: AddArtistInput) => request<Artist>('/music/artists', { method: 'POST', body: input }),
  updateArtist: (artist: Artist) =>
    request<Artist>(`/music/artists/${encodeURIComponent(artist.id)}`, { method: 'PUT', body: artist }),
  removeArtist: (id: string, deleteFiles = false) =>
    request<{ ok: boolean }>(`/music/artists/${encodeURIComponent(id)}?deleteFiles=${deleteFiles}`, { method: 'DELETE' }),
  monitorArtist: (id: string, monitored: boolean, monitorOption: string) =>
    request<Artist>(`/music/artists/${encodeURIComponent(id)}/monitor`, { method: 'POST', body: { monitored, monitorOption } }),
  refreshArtist: (id: string) => request<Artist>(`/music/artists/${encodeURIComponent(id)}/refresh`, { method: 'POST', body: {} }),
  artistHistory: (id: string, signal?: AbortSignal) =>
    requestArray<HistoryEntry>(`/music/artists/${encodeURIComponent(id)}/history`, { signal }),

  albums: (signal?: AbortSignal) => requestArray<Album>('/music/albums', { signal }),
  album: (id: string, signal?: AbortSignal) => request<Album>(albumPath(id), { signal }),
  addAlbum: (input: AddAlbumInput) => request<Album>('/music/albums', { method: 'POST', body: input }),
  updateAlbum: (album: Album) => request<Album>(albumPath(album.id), { method: 'PUT', body: album }),
  removeAlbum: (id: string, deleteFiles = false) =>
    request<{ ok: boolean }>(`${albumPath(id)}?deleteFiles=${deleteFiles}`, { method: 'DELETE' }),
  monitorAlbum: (id: string, monitored: boolean, profileId: string) =>
    request<Album>(albumPath(id, '/monitor'), { method: 'POST', body: { monitored, profileId } }),
  searchAlbum: (id: string, signal?: AbortSignal) => requestArray<MusicRelease>(albumPath(id, '/search'), { method: 'POST', body: {}, signal }),
  grab: (id: string, releaseId: string, override = false) =>
    request<Job>(albumPath(id, '/grab'), { method: 'POST', body: { releaseId, override } }),
  refreshAlbum: (id: string) => request<Album>(albumPath(id, '/refresh'), { method: 'POST', body: {} }),
  rename: (id: string, preview: boolean) =>
    request<Types.MusicRenameResult>(albumPath(id, '/rename'), { method: 'POST', body: { preview } }).then((result): RenameResult => ({ ...result, files: result.files ?? [] })),
  albumHistory: (id: string, signal?: AbortSignal) => requestArray<HistoryEntry>(albumPath(id, '/history'), { signal }),
  coverUrl: (id: string) => `${basePath}${albumPath(id, '/cover')}`,

  releaseSearch: (query: string, albumId = '', signal?: AbortSignal) =>
    requestArray<MusicRelease>(`/music/search?q=${encodeURIComponent(query)}&albumId=${encodeURIComponent(albumId)}`, { signal }),
  discover: (query: string, page = 1, signal?: AbortSignal) =>
    request<DiscoverResult>(`/music/discover?q=${encodeURIComponent(query)}&page=${page}`, { signal }),
  wanted: (signal?: AbortSignal) => requestArray<Album>('/music/wanted', { signal }),
  calendar: (signal?: AbortSignal) => requestArray<Types.MusicCalendarEntry>('/music/calendar', { signal }),
  history: (signal?: AbortSignal) => requestArray<HistoryEntry>('/music/history', { signal }),
  scan: (rootId: string, signal?: AbortSignal) =>
    requestArray<Candidate>('/music/scan', { method: 'POST', body: { rootId }, signal }),
  importPath: (input: Types.MusicImportInput) =>
    request<Album>('/music/import', { method: 'POST', body: input }),
  sync: (force = false) => request<MusicSyncResult>('/music/sync', { method: 'POST', body: { force } }),
}
