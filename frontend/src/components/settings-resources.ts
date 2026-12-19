import { useState } from 'react'
import { toast } from '@/components/ui/toast'
import { useLoad } from '@/components/users-data'
import { api, errorMessage, type IndexerInput, type IndexerStatus, type ServerInput, type Settings } from '@/lib/api'
import { discoveryApi, type AISettingsView } from '@/lib/discovery-api'
import { moviesApi, type MovieConfig, type RootFolder } from '@/lib/movies-api'
import { musicApi, type MusicConfig } from '@/lib/music-api'
import { namedFolder } from '@/lib/paths'
import { subtitlesApi, type SubtitleConfig, type SubtitleProvider, type SubtitleProviderStatus, type SubtitleProviderType } from '@/lib/subtitles-api'
import { tvApi, type TvConfig } from '@/lib/tv-api'

export type ResourceSpec<S, D> = {
  load: (signal: AbortSignal) => Promise<S>
  toDraft: (saved: S) => D
  save: (draft: D) => Promise<S>
}

export type Resource<S, D> = {
  saved: S | null
  draft: D | null
  error: string
  dirty: boolean
  revision: number
  changed: (keys: (keyof D)[]) => boolean
  set: (patch: Partial<D>) => void
  discard: () => void
  commit: (keys?: (keyof D)[]) => Promise<void>
  reload: () => void
}

type Part = Pick<Resource<unknown, unknown>, 'dirty' | 'revision' | 'discard' | 'commit'>

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

// One server-side settings object edited as a draft. Specs must be module constants so loading runs once.
export function useResource<S, D>(spec: ResourceSpec<S, D>): Resource<S, D> {
  const { data: saved, setData: setSaved, error, retry } = useLoad(spec.load)
  const [edited, setEdited] = useState<D | null>(null)
  const [revision, setRevision] = useState(0)
  const base = saved && spec.toDraft(saved)
  const draft = edited ?? base
  const changed = (keys: (keyof D)[]) => Boolean(draft && base && keys.some(key => !same(draft[key], base[key])))

  return {
    saved,
    draft,
    error,
    dirty: Boolean(edited && !same(edited, base)),
    revision,
    changed,
    set: patch => {
      if (!base) return
      setEdited(current => ({ ...(current ?? base), ...patch }))
      setRevision(value => value + 1)
    },
    discard: () => {
      setEdited(null)
      setRevision(value => value + 1)
    },
    // Saves only the given fields (all by default); other edits stay in the draft.
    commit: async (keys = draft ? (Object.keys(draft) as (keyof D)[]) : []) => {
      if (!draft || !base || !changed(keys)) return
      const sent = { ...base }
      for (const key of keys) sent[key] = draft[key]
      // A refused save reloads the saved copy, so Discard then shows what changed elsewhere.
      const next = await spec.save(sent).catch(cause => {
        retry()
        throw cause
      })
      const fresh = spec.toDraft(next)
      setSaved(next)
      // A field typed again while the request was in flight keeps the newer value.
      setEdited(current => {
        if (!current) return null
        const merged: D = { ...current }
        for (const key of keys) if (same(current[key], draft[key])) merged[key] = fresh[key]
        return same(merged, fresh) ? null : merged
      })
    },
    reload: retry,
  }
}

export type ServiceResult = { ok: boolean; error?: string; models?: string[] }

// A validation failure that belongs to one field, named by the control's id.
export class FieldError extends Error {
  field: string
  constructor(message: string, field: string) {
    super(message)
    this.field = field
  }
}

// Number fields can be empty or out of range while typing; saving points at the field instead of sending them.
export function need(value: number | null, message: string, field: string, [min, max] = [-Infinity, Infinity]) {
  if (value === null || value < min || value > max) throw new FieldError(message, field)
  return value
}

// Root folder rows have ids "<list>-<index>"; an empty row, or one the server names in quotes, gets the error.
async function saveFolders<T>(folders: { path: string }[], library: string, list: string, save: () => Promise<T>) {
  const empty = folders.findIndex(folder => !folder.path.trim())
  if (empty >= 0) throw new FieldError(`Enter a path for each ${library} folder, or remove the empty row.`, `${list}-${empty}`)
  try {
    return await save()
  } catch (cause) {
    const named = namedFolder(folders.map(folder => folder.path), errorMessage(cause))
    throw named >= 0 ? new FieldError(errorMessage(cause), `${list}-${named}`) : cause
  }
}

function reveal(id: string) {
  const element = document.getElementById(id)
  element?.closest('details')?.setAttribute('open', '')
  element?.scrollIntoView({ block: 'center' })
  element?.focus({ preventScroll: true })
}

// Several resources saved by one save bar, plus connection tests. An error stays until the next edit.
export function useSettingsDocument(parts: Part[]) {
  const dirty = parts.some(part => part.dirty)
  const revision = parts.reduce((sum, part) => sum + part.revision, 0)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState('')
  const [failure, setFailure] = useState<{ errors: { message: string; field?: string }[]; revision: number } | null>(null)
  const [tests, setTests] = useState<{ revision: number; results: Record<string, ServiceResult> }>({ revision: -1, results: {} })
  const current = failure?.revision === revision ? failure.errors : []
  const firstField = current.find(error => error.field)?.field

  // Field errors show beside a rendered field, each resource's at once; anything else belongs to the save bar.
  function fail(causes: unknown[]) {
    const errors = causes.map(cause => ({
      message: errorMessage(cause),
      field: cause instanceof FieldError && document.getElementById(cause.field) ? cause.field : undefined,
    }))
    setFailure({ errors, revision })
    const field = errors.find(error => error.field)?.field
    // A dialog would pull focus straight back; it reveals the field itself once closed.
    if (field && !document.querySelector('[role=dialog]')) reveal(field)
  }

  async function save() {
    setSaving(true)
    setFailure(null)
    const outcomes = await Promise.allSettled(parts.filter(part => part.dirty).map(part => part.commit()))
    setSaving(false)
    const failed = outcomes.flatMap(outcome => (outcome.status === 'rejected' ? [outcome.reason] : []))
    if (failed.length > 0) {
      fail(failed)
      return false
    }
    toast('Settings saved', { tone: 'success' })
    return true
  }

  // Tests run against saved settings, so a service's own pending edits are saved first.
  async function test(key: string, run: () => Promise<Record<string, ServiceResult>>, pending?: () => Promise<void>) {
    const record = (result: ServiceResult) => setTests(current => ({ revision, results: { ...(current.revision === revision ? current.results : {}), [key]: result } }))
    setTesting(key)
    setFailure(null)
    try {
      await pending?.()
      record((await run())[key])
    } catch (cause) {
      if (cause instanceof FieldError) fail([cause])
      else record({ ok: false, error: errorMessage(cause) })
    } finally {
      setTesting('')
    }
  }

  return {
    dirty,
    saving,
    testing,
    error: current.find(error => !error.field)?.message ?? '',
    // Matches a field id, or every id in a group such as "movie-folders".
    fieldError: (id: string) => current.find(error => error.field === id || error.field?.startsWith(`${id}-`))?.message,
    // Results describe the configuration that was tested, so any later edit hides them.
    results: tests.revision === revision ? tests.results : {},
    save,
    test,
    revealError: () => firstField && reveal(firstField),
    discard: () => {
      parts.forEach(part => part.discard())
      setFailure(null)
    },
  }
}

export type SettingsDocument = ReturnType<typeof useSettingsDocument>

type Nullable<T, K extends keyof T> = Omit<T, K> & { [P in K]: number | null }

// Drafts keep the saved-secret flags and a client key so rows added before saving stay distinct.
export type IndexerDraft = IndexerInput & { categories: number[]; key: string; apiKeyConfigured: boolean; status?: IndexerStatus }
export type ServerDraft = ServerInput & { key: string; passwordConfigured: boolean }

export const indexerInput = ({ id, name, url, apiKey, enabled, categories }: IndexerDraft): IndexerInput => ({ id, name, url, apiKey, enabled, categories })
export const serverInput = ({ id, name, host, port, tls, username, password, connections, backup, enabled }: ServerDraft): ServerInput => ({ id, name, host, port, tls, username, password, connections, backup, enabled })

export type SourcesDraft = { indexers: IndexerDraft[]; servers: ServerDraft[]; revision: string }

export const sourcesSpec: ResourceSpec<Settings, SourcesDraft> = {
  load: signal => api.getSettings(signal),
  toDraft: settings => ({
    indexers: (settings.indexers ?? []).map(indexer => ({ ...indexer, categories: indexer.categories ?? [], key: indexer.id, apiKey: '' })),
    servers: (settings.servers ?? []).map(server => ({ ...server, key: server.id, password: '' })),
    revision: settings.revision,
  }),
  save: ({ indexers, servers, revision }) => api.saveSettings({ indexers: indexers.map(indexerInput), servers: servers.map(serverInput), revision }),
}

export type MovieDraft = Nullable<MovieConfig, 'pollMinutes' | 'searchHours'> & { rootFolders: RootFolder[]; metadataAPIKey: string; tmdbAPIKey: string; jellyfinAPIKey: string }

export const movieSpec: ResourceSpec<MovieConfig, MovieDraft> = {
  load: signal => moviesApi.config(signal),
  toDraft: config => ({ ...config, rootFolders: config.rootFolders ?? [], releaseRegion: config.releaseRegion || 'US', metadataAPIKey: '', tmdbAPIKey: '', clearTMDBKey: false, jellyfinAPIKey: '' }),
  save: async draft => {
    const releaseRegion = draft.releaseRegion.trim().toUpperCase()
    if (releaseRegion && !/^[A-Z]{2}$/.test(releaseRegion)) {
      throw new FieldError('Enter a valid two-letter ISO country code such as US, GB, or DE.', 'movie-release-region')
    }
    const config = await saveFolders(draft.rootFolders, 'movie', 'movie-folders', async () => {
      try {
        return await moviesApi.saveConfig({
          ...draft,
          releaseRegion: releaseRegion || 'US',
          pollMinutes: need(draft.pollMinutes, 'Enter how often to check feeds for movies.', 'movie-poll'),
          searchHours: need(draft.searchHours, 'Enter how often to search for missing movies.', 'movie-search'),
          metadataAPIKey: draft.metadataAPIKey.trim() || undefined,
          tmdbAPIKey: draft.tmdbAPIKey.trim() || undefined,
          jellyfinAPIKey: draft.jellyfinAPIKey.trim() || undefined,
        })
      } catch (cause) {
        if (/release region/i.test(errorMessage(cause))) {
          throw new FieldError(errorMessage(cause), 'movie-release-region')
        }
        throw cause
      }
    })
    window.dispatchEvent(new Event('movies-changed'))
    return config
  },
}

export type TvDraft = Nullable<TvConfig, 'pollMinutes' | 'searchHours'> & { rootFolders: RootFolder[] }

export const tvSpec: ResourceSpec<TvConfig, TvDraft> = {
  load: signal => tvApi.config(signal),
  toDraft: config => ({ ...config, rootFolders: config.rootFolders ?? [] }),
  save: async draft => {
    const config = await saveFolders(draft.rootFolders, 'TV', 'tv-folders', () => tvApi.saveConfig({
      ...draft,
      pollMinutes: need(draft.pollMinutes, 'Enter how often to check feeds for TV.', 'tv-poll'),
      searchHours: need(draft.searchHours, 'Enter how often to search for missing episodes.', 'tv-search'),
    }))
    window.dispatchEvent(new Event('tv-changed'))
    return config
  },
}

export type MusicDraft = Nullable<MusicConfig, 'musicBrainzRateMs'>

export const musicSpec: ResourceSpec<MusicConfig, MusicDraft> = {
  load: signal => musicApi.config(signal),
  toDraft: config => config,
  save: draft => {
    if (draft.rootFolders.length === 0) throw new FieldError('Add at least one music folder.', 'music-folders-add')
    return saveFolders(draft.rootFolders, 'music', 'music-folders', () =>
      musicApi.saveConfig({ ...draft, musicBrainzRateMs: need(draft.musicBrainzRateMs, 'Enter the delay between MusicBrainz requests.', 'musicbrainz-rate') }))
  },
}

export type AIDraft = Omit<AISettingsView, 'maxTokens' | 'temperature'> & { apiKey: string; maxTokens: number | null; temperature: number | null }

export const aiSpec: ResourceSpec<AISettingsView, AIDraft> = {
  load: signal => discoveryApi.aiSettings(signal),
  toDraft: settings => ({ ...settings, apiKey: '' }),
  save: draft =>
    discoveryApi.saveAISettings({
      ...draft,
      maxTokens: need(draft.maxTokens, 'Enter the AI response token limit.', 'ai-max-tokens'),
      temperature: need(draft.temperature, 'Enter the AI temperature.', 'ai-temperature'),
    }),
}

export type SubtitleProviderDraft = SubtitleProvider & { key: string; settings: Record<string, string>; status?: SubtitleProviderStatus }
export type SubtitleConnections = { config: SubtitleConfig; statuses: SubtitleProviderStatus[]; types: SubtitleProviderType[] }
export type SubtitleDraft = { providers: SubtitleProviderDraft[]; translation: boolean; autoTranslate: boolean; autoDailyLimit: number | null }

export const subtitleProviderInput = ({ id, name, type, enabled, settings }: SubtitleProviderDraft): SubtitleProvider => ({ id, name, type, enabled, settings })

const loadSubtitles = async (config: SubtitleConfig, signal?: AbortSignal): Promise<SubtitleConnections> => {
  const [statuses, types] = await Promise.all([subtitlesApi.providers(signal), subtitlesApi.providerTypes(signal)])
  return { config, statuses, types }
}

// Keep the other subtitle settings intact when saving Connections.
export const subtitleSpec: ResourceSpec<SubtitleConnections, SubtitleDraft> = {
  load: async signal => loadSubtitles(await subtitlesApi.config(signal), signal),
  toDraft: ({ config, statuses }) => ({
    providers: config.providers.map(provider => ({ ...provider, settings: provider.settings ?? {}, key: provider.id, status: statuses.find(status => status.providerId === provider.id) })),
    translation: config.ai.enabled,
    autoTranslate: config.ai.autoTranslate,
    autoDailyLimit: config.ai.autoDailyLimit,
  }),
  save: async ({ providers, translation, autoTranslate, autoDailyLimit }) => {
    if (autoTranslate && (!Number.isInteger(autoDailyLimit) || !autoDailyLimit || autoDailyLimit < 1 || autoDailyLimit > 1000)) {
      throw new FieldError('Enter a whole number from 1 to 1000.', 'subtitle-auto-daily')
    }
    return loadSubtitles(
      await subtitlesApi.updateConfig(fresh => ({
        ...fresh,
        providers: providers.map(subtitleProviderInput),
        ai: { ...fresh.ai, enabled: translation, autoTranslate, autoDailyLimit: autoTranslate && autoDailyLimit ? autoDailyLimit : fresh.ai.autoDailyLimit },
      })),
    )
  },
}
