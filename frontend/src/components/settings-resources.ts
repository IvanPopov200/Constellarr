import { useEffect, useState } from 'react'
import { toast } from '@/components/ui/toast'
import { api, errorMessage, type Settings } from '@/lib/api'
import { discoveryApi, type AISettingsView } from '@/lib/discovery-api'
import { moviesApi, type MovieConfig } from '@/lib/movies-api'
import { musicApi, type MusicConfig } from '@/lib/music-api'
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
  set: (patch: Partial<D>) => void
  discard: () => void
  commit: () => Promise<void>
  reload: () => void
}

type Part = Pick<Resource<unknown, unknown>, 'dirty' | 'revision' | 'discard' | 'commit'>

// One server-side settings object edited as a draft. Specs must be module constants so loading runs once.
export function useResource<S, D>(spec: ResourceSpec<S, D>, enabled = true): Resource<S, D> {
  const [saved, setSaved] = useState<S | null>(null)
  const [draft, setDraft] = useState<D | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [revision, setRevision] = useState(0)

  useEffect(() => {
    if (!enabled) return
    const controller = new AbortController()
    spec.load(controller.signal)
      .then(value => {
        if (controller.signal.aborted) return
        setSaved(value)
        setDraft(spec.toDraft(value))
        setError('')
      })
      .catch(cause => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
    return () => controller.abort()
  }, [spec, enabled, attempt])

  const dirty = saved !== null && draft !== null && JSON.stringify(draft) !== JSON.stringify(spec.toDraft(saved))

  return {
    saved,
    draft,
    error,
    dirty,
    revision,
    set: patch => {
      setDraft(current => (current ? { ...current, ...patch } : current))
      setRevision(value => value + 1)
    },
    discard: () => {
      if (saved) setDraft(spec.toDraft(saved))
      setRevision(value => value + 1)
    },
    commit: async () => {
      if (!dirty || !draft) return
      const sent = draft
      const next = await spec.save(sent)
      setSaved(next)
      // Keep anything typed while the request was in flight.
      setDraft(current => (JSON.stringify(current) === JSON.stringify(sent) ? spec.toDraft(next) : current))
    },
    reload: () => {
      setError('')
      setAttempt(value => value + 1)
    },
  }
}

export type ServiceResult = { ok: boolean; error?: string; models?: string[] }

// Several resources saved by one save bar, plus connection tests.
export function useSettingsDocument(parts: Part[]) {
  const dirty = parts.some(part => part.dirty)
  const revision = parts.reduce((sum, part) => sum + part.revision, 0)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [testing, setTesting] = useState('')
  const [tests, setTests] = useState<{ revision: number; results: Record<string, ServiceResult> }>({ revision: -1, results: {} })

  async function save() {
    setSaving(true)
    setError('')
    const outcomes = await Promise.allSettled(parts.filter(part => part.dirty).map(part => part.commit()))
    setSaving(false)
    const failed = outcomes.find(outcome => outcome.status === 'rejected')
    if (failed) {
      setError(errorMessage(failed.reason))
      return false
    }
    toast('Settings saved', { tone: 'success' })
    return true
  }

  // Tests run against saved settings, so a service with pending edits is saved first.
  async function test(key: string, run: () => Promise<Record<string, ServiceResult>>, pending: boolean) {
    const record = (result: ServiceResult) => setTests(current => ({ revision, results: { ...(current.revision === revision ? current.results : {}), [key]: result } }))
    setTesting(key)
    try {
      if (pending && !(await save())) return
      record((await run())[key])
    } catch (cause) {
      record({ ok: false, error: errorMessage(cause) })
    } finally {
      setTesting('')
    }
  }

  return {
    dirty,
    saving,
    error,
    testing,
    // Results describe the configuration that was tested, so any later edit hides them.
    results: tests.revision === revision ? tests.results : {},
    save,
    test,
    discard: () => {
      parts.forEach(part => part.discard())
      setError('')
    },
  }
}

export type SettingsDocument = ReturnType<typeof useSettingsDocument>

type Nullable<T, K extends keyof T> = Omit<T, K> & { [P in K]: number | null }

// Number fields can be empty while typing; saving names the field instead of sending zero.
export function need(value: number | null, message: string) {
  if (value === null) throw new Error(message)
  return value
}

function needPaths(folders: { path: string }[], library: string) {
  if (folders.some(folder => !folder.path.trim())) throw new Error(`Enter a path for each ${library} folder, or remove the empty row.`)
}

export type SourcesDraft = {
  indexer: { url: string; apiKey: string }
  usenet: { host: string; port: number | null; username: string; password: string; connections: number | null }
  fallbacks: string
}

export const sourcesSpec: ResourceSpec<Settings, SourcesDraft> = {
  load: signal => api.getSettings(signal),
  toDraft: settings => ({
    indexer: { url: settings.indexer.url, apiKey: '' },
    usenet: { host: settings.usenet.host, port: settings.usenet.port, username: settings.usenet.username, password: '', connections: settings.usenet.connections },
    fallbacks: settings.usenet.fallbackHosts.join(', '),
  }),
  save: ({ indexer, usenet, fallbacks }) =>
    api.saveSettings({
      indexer,
      usenet: {
        ...usenet,
        port: need(usenet.port, 'Enter the Usenet server port.'),
        connections: need(usenet.connections, 'Enter how many Usenet connections to use.'),
        fallbackHosts: fallbacks.split(',').map(host => host.trim()).filter(Boolean),
      },
    }),
}

export type MovieDraft = Nullable<MovieConfig, 'pollMinutes' | 'searchHours'> & { metadataAPIKey: string; jellyfinAPIKey: string }

export const movieSpec: ResourceSpec<MovieConfig, MovieDraft> = {
  load: signal => moviesApi.config(signal),
  toDraft: config => ({ ...config, metadataAPIKey: '', jellyfinAPIKey: '' }),
  save: async draft => {
    needPaths(draft.rootFolders, 'movie')
    const config = await moviesApi.saveConfig({
      ...draft,
      pollMinutes: need(draft.pollMinutes, 'Enter how often to check feeds for movies.'),
      searchHours: need(draft.searchHours, 'Enter how often to search for missing movies.'),
      metadataAPIKey: draft.metadataAPIKey.trim() || undefined,
      jellyfinAPIKey: draft.jellyfinAPIKey.trim() || undefined,
    })
    window.dispatchEvent(new Event('movies-changed'))
    return config
  },
}

export type TvDraft = Nullable<TvConfig, 'pollMinutes' | 'searchHours'>

export const tvSpec: ResourceSpec<TvConfig, TvDraft> = {
  load: signal => tvApi.config(signal),
  toDraft: config => config,
  save: async draft => {
    needPaths(draft.rootFolders, 'TV')
    const config = await tvApi.saveConfig({
      ...draft,
      pollMinutes: need(draft.pollMinutes, 'Enter how often to check feeds for TV.'),
      searchHours: need(draft.searchHours, 'Enter how often to search for missing episodes.'),
    })
    window.dispatchEvent(new Event('tv-changed'))
    return config
  },
}

export type MusicDraft = Nullable<MusicConfig, 'musicBrainzRateMs'>

export const musicSpec: ResourceSpec<MusicConfig, MusicDraft> = {
  load: signal => musicApi.config(signal),
  toDraft: config => config,
  save: draft => {
    needPaths(draft.rootFolders, 'music')
    if (draft.rootFolders.length === 0) throw new Error('Add at least one music folder.')
    return musicApi.saveConfig({ ...draft, musicBrainzRateMs: need(draft.musicBrainzRateMs, 'Enter the delay between MusicBrainz requests.') })
  },
}

// Music folders need client IDs, and the server drops folders without one.
export function newMusicFolderId() {
  return `music-${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`
}

export type AIDraft = Omit<AISettingsView, 'maxTokens' | 'temperature'> & { apiKey: string; maxTokens: number | null; temperature: number | null }

export const aiSpec: ResourceSpec<AISettingsView, AIDraft> = {
  load: signal => discoveryApi.aiSettings(signal),
  toDraft: settings => ({ ...settings, apiKey: '' }),
  save: draft =>
    discoveryApi.saveAISettings({
      ...draft,
      maxTokens: need(draft.maxTokens, 'Enter the AI response token limit.'),
      temperature: need(draft.temperature, 'Enter the AI temperature.'),
    }),
}
