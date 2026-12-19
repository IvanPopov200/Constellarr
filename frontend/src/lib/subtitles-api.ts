import { useEffect, useRef } from 'react'
import { useEvents } from '@/lib/events'
import { request, type Filled } from '@/lib/api'
import { useLive } from '@/lib/discovery-api'
import { formatAge } from '@/lib/format'
import type * as Types from '@api/types'

const basePath = '/api/v1'

export type SubtitleJob = Types.SubtitlesJob
export type SubtitleLanguagePreference = Types.SubtitlesLanguagePreference
export type SubtitleProfile = Filled<Types.SubtitlesProfile, 'languages'>
export type SubtitleProvider = Types.SubtitlesProvider
export type SubtitleSyncConfig = Types.SubtitlesSyncConfig
export type SubtitleAIConfig = Types.SubtitlesAIConfig
export type SubtitleConfig = Filled<Types.SubtitlesConfig, 'providers'>
export type SubtitleProviderStatus = Types.SubtitlesProviderStatus
export type SubtitleProviderTest = Types.SubtitlesProviderTest
export type SubtitleProviderType = Filled<Types.SubtitlesProviderType, 'fields'>
export type SubtitleVideo = Types.SubtitlesVideo
export type SubtitleSidecar = Types.SubtitlesSidecar
export type SubtitleWanted = Types.SubtitlesWanted
export type SubtitleOutput = Types.SubtitlesOutput
export type SubtitleLibraryItem = Filled<Types.SubtitlesLibraryItem, 'sidecars' | 'wanted' | 'outputs'>
export type SubtitleHistoryEntry = Types.SubtitlesHistoryEntry
export type SubtitleResult = Types.SubtitlesResult
export type SubtitleStream = Types.SubtitlesStream
export type SubtitleDetail = Filled<Types.SubtitlesVideoDetail, 'sidecars' | 'wanted' | 'outputs' | 'history' | 'jobs'>
export type SubtitleEpisodeState = Filled<Types.SubtitlesEpisodeSubtitles, 'sidecars' | 'embedded' | 'wanted'>
export type SubtitleUploadInput = Types.SubtitlesUploadRequest
export type SubtitleSearchMissingInput = Types.SubtitlesSearchMissingRequest
export type SubtitleDownloadInput = Types.SubtitlesDownloadRequest
// The server accepts these modes as literals rather than named constants.
export type SubtitleSyncInput = Types.SubtitlesSyncRequest & { mode: 'offset' | 'fps' | 'audio' | 'reference' | 'advanced' }
export type SubtitleTranslateInput = Types.SubtitlesTranslateRequest
export type SubtitleExtractInput = Types.SubtitlesExtractRequest

// Past times read "5m ago"; future ones "in 3h".
export function relativeTime(value: string | null | undefined) {
  const at = Date.parse(value ?? '')
  if (!Number.isFinite(at)) return ''
  if (at <= Date.now()) return formatAge(value as string)
  const minutes = Math.ceil((at - Date.now()) / 60_000)
  return minutes < 60 ? `in ${minutes}m` : minutes < 2880 ? `in ${Math.round(minutes / 60)}h` : `in ${Math.round(minutes / 1440)}d`
}

export function absoluteTime(value: string | null | undefined) {
  const at = Date.parse(value ?? '')
  return Number.isFinite(at) ? new Date(at).toLocaleString() : undefined
}

// Series artwork stands in for episodes; the poster endpoint falls back to a title card when nothing is found.
export function posterUrl(video: Pick<SubtitleVideo, 'imdbId' | 'seriesImdbId'>) {
  const id = video.seriesImdbId || video.imdbId
  return id ? `${basePath}/movie-poster?imdbId=${encodeURIComponent(id)}` : null
}

function videoPath(kind: string, id: string, suffix = '') {
  return `/subtitles/${encodeURIComponent(kind)}/${encodeURIComponent(id)}${suffix}`
}

function list<T>(value: T[] | null | undefined): T[] {
  return Array.isArray(value) ? value : []
}

function normalizeProfile(profile: Types.SubtitlesProfile): SubtitleProfile {
  return { ...profile, languages: list(profile.languages) }
}

function normalizeConfig(config: Types.SubtitlesConfig): SubtitleConfig {
  return { ...config, providers: list(config.providers) }
}

function normalizeDetail(detail: Types.SubtitlesVideoDetail): SubtitleDetail {
  return {
    ...detail,
    sidecars: list(detail.sidecars),
    wanted: list(detail.wanted),
    outputs: list(detail.outputs),
    history: list(detail.history),
    jobs: list(detail.jobs),
  }
}

export const subtitlesApi = {
  library: async (params: { q?: string; kind?: string; status?: string; limit?: number }, signal?: AbortSignal) => {
    const query = new URLSearchParams()
    if (params.q) query.set('q', params.q)
    if (params.kind) query.set('kind', params.kind)
    if (params.status) query.set('status', params.status)
    if (params.limit) query.set('limit', String(params.limit))
    const qs = query.toString()
    const items = await request<Types.SubtitlesLibraryItem[] | null>(`/subtitles${qs ? `?${qs}` : ''}`, { signal })
    return list(items).map((item) => ({
      ...item,
      sidecars: list(item.sidecars),
      wanted: list(item.wanted),
      outputs: list(item.outputs),
    }))
  },
  detail: async (kind: string, id: string, signal?: AbortSignal) =>
    normalizeDetail(await request<Types.SubtitlesVideoDetail>(videoPath(kind, id), { signal })),
  scan: () => request<{ started: boolean }>('/subtitles/scan', { method: 'POST', body: {} }),
  jobs: async (activeOnly: boolean, signal?: AbortSignal) =>
    list(await request<SubtitleJob[] | null>(`/subtitles/jobs${activeOnly ? '?active=1' : ''}`, { signal })),
  job: (id: string, signal?: AbortSignal) => request<SubtitleJob>(`/subtitles/jobs/${encodeURIComponent(id)}`, { signal }),
  cancelJob: (id: string) =>
    request<{ ok: boolean }>(`/subtitles/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: {} }),
  history: (params: { kind?: string; id?: string; limit?: number }, signal?: AbortSignal) => {
    const query = new URLSearchParams()
    if (params.kind) query.set('kind', params.kind)
    if (params.id) query.set('id', params.id)
    query.set('limit', String(params.limit ?? 100))
    return request<SubtitleHistoryEntry[] | null>(`/subtitles/history?${query}`, { signal }).then(list)
  },
  providers: async (signal?: AbortSignal) =>
    list(await request<SubtitleProviderStatus[] | null>('/subtitles/providers', { signal })),
  providerTypes: async (signal?: AbortSignal) =>
    list(await request<Types.SubtitlesProviderType[] | null>('/subtitles/provider-types', { signal })).map(type => ({ ...type, fields: list(type.fields) })),
  // Tests a draft using saved credentials only for the same connection.
  testProvider: (provider: SubtitleProvider) => request<SubtitleProviderTest>('/subtitles/providers/test', { method: 'POST', body: provider }),
  config: async (signal?: AbortSignal) => normalizeConfig(await request<Types.SubtitlesConfig>('/subtitle-config', { signal })),
  saveConfig: async (config: SubtitleConfig) =>
    normalizeConfig(await request<Types.SubtitlesConfig>('/subtitle-config', { method: 'PUT', body: config })),
  // Several screens edit parts of one config, so each applies its fields to a freshly loaded copy.
  updateConfig: async (change: (fresh: SubtitleConfig) => SubtitleConfig) => subtitlesApi.saveConfig(change(await subtitlesApi.config())),
  profiles: async (signal?: AbortSignal) =>
    list(await request<Types.SubtitlesProfile[] | null>('/subtitle-profiles', { signal })).map(normalizeProfile),
  saveProfile: async (profile: SubtitleProfile) =>
    normalizeProfile(await request<Types.SubtitlesProfile>('/subtitle-profiles', { method: 'PUT', body: profile })),
  deleteProfile: (id: string) =>
    request<{ ok: boolean }>(`/subtitle-profiles/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  search: async (kind: string, id: string, languages: SubtitleLanguagePreference[], signal?: AbortSignal) => {
    const outcome = await request<Types.SubtitlesSearchOutcome>(videoPath(kind, id, '/search'), {
      method: 'POST',
      body: { languages },
      signal,
    })
    return { results: list(outcome.results), warnings: list(outcome.warnings) }
  },
  download: (kind: string, id: string, input: SubtitleDownloadInput) =>
    request<SubtitleJob>(videoPath(kind, id, '/download'), { method: 'POST', body: input }),
  sync: (kind: string, id: string, input: SubtitleSyncInput) =>
    request<SubtitleJob>(videoPath(kind, id, '/sync'), { method: 'POST', body: input }),
  translate: (kind: string, id: string, input: SubtitleTranslateInput) =>
    request<SubtitleJob>(videoPath(kind, id, '/translate'), { method: 'POST', body: input }),
  extract: (kind: string, id: string, input: SubtitleExtractInput) =>
    request<SubtitleJob>(videoPath(kind, id, '/extract'), { method: 'POST', body: input }),
  streams: async (kind: string, id: string, signal?: AbortSignal) =>
    list(await request<SubtitleStream[] | null>(videoPath(kind, id, '/streams'), { signal })),
  output: (id: string, signal?: AbortSignal) => request<SubtitleOutput>(`/subtitles/outputs/${encodeURIComponent(id)}`, { signal }),
  applyOutput: (id: string) =>
    request<SubtitleSidecar>(`/subtitles/outputs/${encodeURIComponent(id)}/apply`, { method: 'POST', body: {} }),
  discardOutput: (id: string, keepalive?: boolean) =>
    request<{ ok: boolean }>(`/subtitles/outputs/${encodeURIComponent(id)}`, { method: 'DELETE', keepalive }),
  fileUrl: (kind: string, id: string, path: string) =>
    `${basePath}${videoPath(kind, id, '/file')}?path=${encodeURIComponent(path)}`,
  deleteFile: (kind: string, id: string, path: string) =>
    request<{ ok: boolean }>(`${videoPath(kind, id, '/file')}?path=${encodeURIComponent(path)}`, { method: 'DELETE' }),
  upload: (kind: string, id: string, input: SubtitleUploadInput) =>
    request<SubtitleSidecar>(videoPath(kind, id, '/upload'), { method: 'POST', body: input }),
  searchMissing: (input: SubtitleSearchMissingInput) =>
    request<{ queued: number }>('/subtitles/search-missing', { method: 'POST', body: input }),
  series: async (seriesId: string, signal?: AbortSignal): Promise<SubtitleEpisodeState[]> =>
    list(await request<Types.SubtitlesEpisodeSubtitles[] | null>(`/subtitles/series/${encodeURIComponent(seriesId)}`, { signal })).map((item) => ({
      ...item,
      sidecars: list(item.sidecars),
      embedded: list(item.embedded),
      wanted: list(item.wanted),
    })),
}

// The reserved title selection that turns subtitles off; an empty selection follows the default profile.
export const noSubtitles = 'none'

// A season search can publish many changes before the first refresh finishes.
export function useSubtitleUpdates(enabled: boolean, reload: () => void) {
  const pending = useRef<number | undefined>(undefined)
  const live = useEvents((topic) => {
    if ((topic !== 'subtitles' && topic !== 'resync') || pending.current !== undefined) return
    pending.current = window.setTimeout(() => {
      pending.current = undefined
      reload()
    }, 500)
  }, enabled)
  useEffect(() => {
    if (!enabled) return
    const poll = live ? undefined : window.setInterval(reload, 5000)
    return () => {
      window.clearInterval(poll)
      window.clearTimeout(pending.current)
      pending.current = undefined
    }
  }, [enabled, live, reload])
}

export function useSubtitleProfiles(enabled = true) {
  return useLive(`subtitle-profiles-${enabled}`, (signal) => (enabled ? subtitlesApi.profiles(signal) : Promise.resolve([]))).data ?? []
}

export function subtitleProfileName(value: string | null | undefined, profiles: Pick<SubtitleProfile, 'id' | 'name'>[]) {
  if (!value) return 'Default languages'
  if (value === noSubtitles) return 'No subtitles'
  return profiles.find((profile) => profile.id === value)?.name ?? 'Selected profile'
}
