import { useSyncExternalStore } from 'react'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import {
  migrationApi,
  migrationAppCredentials,
  migrationAppLabels,
  migrationApps,
  type MigrationApp,
  type MigrationApplyInput,
  type MigrationConnection,
  type MigrationPlan,
  type PlanItem,
} from '@/lib/migration-api'

// The wizard lives outside React so an import keeps running when the user leaves the page.
// Only non-secret progress (plan id, step, mappings, options) is kept in sessionStorage.

export type Draft = { enabled: boolean; url: string; apiKey: string; username: string; password: string }
export type Test = { pending: true } | { pending: false; ok: boolean; version?: string; error?: string }
export type Mapping = {
  roots: Record<string, string>
  profiles: Record<string, string>
  musicProfiles: Record<string, string>
  indexer: string
  usenet: string
  fallbacks: string[]
  torznab: string[]
  redownload: string[]
}
export type Options = Pick<
  MigrationApplyInput,
  'movies' | 'tv' | 'music' | 'files' | 'naming' | 'providers' | 'subtitles' | 'torrents' | 'torrentJobs' | 'createProfiles' | 'retryFailed'
>
export type Step = 'connect' | 'review' | 'import'

type Wizard = {
  step: Step
  drafts: Record<MigrationApp, Draft>
  tests: Partial<Record<MigrationApp, Test>>
  attempted: boolean
  previewing: boolean
  previewError: string
  plan: MigrationPlan | null
  mapping: Mapping
  options: Options
  running: boolean
  runError: string
  applied: PlanItem[]
  failures: PlanItem[]
}

const storageKey = 'constellarr.migration'
const emptyMapping: Mapping = { roots: {}, profiles: {}, musicProfiles: {}, indexer: '', usenet: '', fallbacks: [], torznab: [], redownload: [] }
const defaultOptions: Options = {
  movies: true, tv: true, music: true, files: true, naming: true, providers: true,
  subtitles: true, torrents: true, torrentJobs: true, createProfiles: true, retryFailed: false,
}

let state: Wizard = {
  step: 'connect',
  drafts: Object.fromEntries(migrationApps.map((app) => [app, { enabled: false, url: '', apiKey: '', username: '', password: '' }])) as Wizard['drafts'],
  tests: {},
  attempted: false,
  previewing: false,
  previewError: '',
  plan: null,
  mapping: emptyMapping,
  options: defaultOptions,
  running: false,
  runError: '',
  applied: [],
  failures: [],
}
const listeners = new Set<() => void>()

function set(patch: Partial<Wizard> | ((current: Wizard) => Partial<Wizard>)) {
  state = { ...state, ...(typeof patch === 'function' ? patch(state) : patch) }
  try {
    if (state.plan) sessionStorage.setItem(storageKey, JSON.stringify({ planId: state.plan.id, step: state.step, mapping: state.mapping, options: state.options }))
    else sessionStorage.removeItem(storageKey)
  } catch {
    // Storage can be unavailable in private windows; the wizard still works for this visit.
  }
  for (const listener of listeners) listener()
}

export function useWizard() {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    () => state,
  )
}

const capitalize = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)

// Server errors arrive as "migration: invalid request: radarr requires an API key: migration: invalid request".
// message suits the app's own row; full names the app for messages shown elsewhere.
export function cleanError(raw: string) {
  const text = raw.replace(/:?\s*migration: invalid request:?\s*/gi, ' ').replace(/^\s*migration:\s*/i, '').trim()
  const match = text.match(new RegExp(`^(${migrationApps.join('|')})(:?)\\s*(.*)$`, 'i'))
  if (!match) return { app: undefined, message: capitalize(text), full: capitalize(text) }
  const app = match[1].toLowerCase() as MigrationApp
  const label = migrationAppLabels[app]
  return match[2]
    ? { app, message: capitalize(match[3]), full: `${label}: ${match[3]}` }
    : { app, message: `${label} ${match[3]}`, full: `${label} ${match[3]}` }
}

export function draftErrors(app: MigrationApp, draft: Draft) {
  const errors: { url?: string; apiKey?: string; login?: string } = {}
  let url: URL | null = null
  try {
    url = new URL(draft.url.trim())
  } catch {
    // Reported below.
  }
  if (!draft.url.trim()) errors.url = 'Enter the address'
  else if (!url || !/^https?:$/.test(url.protocol)) errors.url = 'Use a full http:// or https:// address'
  else if (url.username || url.password) errors.url = 'Put credentials in their own fields, not in the address'
  const { apiKey, login } = migrationAppCredentials[app]
  if (apiKey && !draft.apiKey.trim()) errors.apiKey = 'Required'
  if (login && app === 'nzbget' && (!draft.username || !draft.password)) errors.login = 'Enter the username and password'
  if (login && app === 'transmission' && !draft.username !== !draft.password) errors.login = 'Enter both a username and password, or neither'
  return errors
}

export function pathProblem(value: string | undefined) {
  if (!value?.trim()) return 'Not mapped, skipped'
  if (!/^(\/|[A-Za-z]:[\\/]|\\\\)/.test(value.trim())) return 'Use an absolute path on this server.'
  return ''
}

// Torrent data is optional; library folders are required for their items to import.
export const unmappedFolders = (mapping: Mapping) =>
  Object.entries(mapping.roots).filter(([key, value]) => !key.startsWith('torrent|') && pathProblem(value)).length

const enabledApps = () => migrationApps.filter((app) => state.drafts[app].enabled)
const valid = (app: MigrationApp) => Object.keys(draftErrors(app, state.drafts[app])).length === 0

function connection(app: MigrationApp): MigrationConnection {
  const draft = state.drafts[app]
  const { apiKey, login } = migrationAppCredentials[app]
  return {
    app,
    url: draft.url.trim().replace(/\/+$/, ''),
    ...(apiKey ? { apiKey: draft.apiKey.trim() } : {}),
    ...(login ? { username: draft.username, password: draft.password } : {}),
  }
}

export function changeDraft(app: MigrationApp, patch: Partial<Draft>) {
  set((current) => ({
    drafts: { ...current.drafts, [app]: { ...current.drafts[app], ...patch } },
    tests: { ...current.tests, [app]: undefined },
    previewError: '',
  }))
}

export async function testApp(app: MigrationApp) {
  if (!valid(app)) return set({ attempted: true })
  set((current) => ({ tests: { ...current.tests, [app]: { pending: true } } }))
  let result: Test
  try {
    const [entry] = (await migrationApi.testConnections([connection(app)])).results
    result = { pending: false, ok: entry.ok, version: entry.version, error: entry.error && cleanError(entry.error).message }
  } catch (cause) {
    result = { pending: false, ok: false, error: cleanError(errorMessage(cause)).message }
  }
  set((current) => ({ tests: { ...current.tests, [app]: result } }))
}

export function testAll() {
  set({ attempted: true })
  return Promise.all(enabledApps().filter(valid).map(testApp))
}

// 'invalid' means a source still needs input, so the caller can move focus to it.
export async function preview(): Promise<'invalid' | 'failed' | 'ready'> {
  const apps = enabledApps()
  if (apps.length === 0 || !apps.every(valid)) {
    set({ attempted: true })
    return 'invalid'
  }
  set({ previewing: true, previewError: '' })
  try {
    const plan = await migrationApi.preview(apps.map(connection))
    // A repeated preview keeps every choice the user already made for folders, profiles and servers that still exist.
    const previous = state.plan ? state.mapping : emptyMapping
    const keep = (choices: Record<string, string>, key: string, suggested = '') => choices[key] ?? suggested
    const roots: Record<string, string> = {}
    for (const root of [...(plan.roots ?? []), ...(plan.music?.roots ?? [])]) roots[`${root.media}|${root.path}`] = keep(previous.roots, `${root.media}|${root.path}`, root.suggestedLocalPath)
    if ((plan.torrents?.transfers ?? []).length > 0 && plan.torrents) roots[`torrent|${plan.torrents.downloadDir}`] = keep(previous.roots, `torrent|${plan.torrents.downloadDir}`)
    const indexers = (plan.indexers ?? []).map((candidate) => candidate.key)
    const servers = (plan.usenetSources ?? []).map((server) => server.key)
    const torznab = (plan.torznab ?? []).map((candidate) => candidate.key)
    const hashes = (plan.torrents?.transfers ?? []).map((transfer) => transfer.hash)
    const offered = (state.plan?.torznab ?? []).map((candidate) => candidate.key)
    // An empty choice means "keep the current one", which is also a deliberate pick once a plan exists.
    const choose = (keys: string[], chosen: string) => (state.plan && (chosen === '' || keys.includes(chosen)) ? chosen : keys.length === 1 ? keys[0] : '')
    set({
      plan,
      step: 'review',
      previewing: false,
      applied: [],
      failures: plan.failures ?? [],
      runError: '',
      options: { ...state.options, retryFailed: false },
      mapping: {
        roots,
        profiles: Object.fromEntries((plan.profiles ?? []).map((profile) => [profile.key, keep(previous.profiles, profile.key, profile.suggestedProfileId)])),
        musicProfiles: Object.fromEntries((plan.music?.profiles ?? []).map((profile) => [profile.key, keep(previous.musicProfiles, profile.key, profile.suggestedProfileId)])),
        indexer: choose(indexers, previous.indexer),
        usenet: choose(servers, previous.usenet),
        fallbacks: previous.fallbacks.filter((key) => servers.includes(key)),
        // New torrent indexers start selected; ones the user turned off stay off.
        torznab: torznab.filter((key) => previous.torznab.includes(key) || !offered.includes(key)),
        redownload: previous.redownload.filter((hash) => hashes.includes(hash)),
      },
    })
    window.scrollTo({ top: 0 })
    return 'ready'
  } catch (cause) {
    const { app, message, full } = cleanError(errorMessage(cause))
    set((current) => ({
      previewing: false,
      previewError: full,
      tests: app ? { ...current.tests, [app]: { pending: false, ok: false, error: message } } : current.tests,
    }))
    return 'failed'
  }
}

export function setStep(step: Step) {
  set({ step })
  window.scrollTo({ top: 0 })
}
export const setMapping = (patch: Partial<Mapping>) => set((current) => ({ mapping: { ...current.mapping, ...patch } }))
export const setOptions = (patch: Partial<Options>) => set((current) => ({ options: { ...current.options, ...patch } }))

export function startOver() {
  set({ plan: null, step: 'connect', tests: {}, attempted: false, applied: [], failures: [], runError: '', previewError: '', mapping: emptyMapping, options: defaultOptions })
}

const handled = (plan: MigrationPlan) => plan.totals.done + plan.totals.skipped + plan.totals.failed

export async function runImport() {
  const plan = state.plan
  if (!plan || state.running) return
  const pathMapping = (kind: string) =>
    Object.fromEntries(
      Object.entries(state.mapping.roots)
        .filter(([key]) => key.startsWith(`${kind}|`))
        .map(([key, value]) => [key.slice(kind.length + 1), pathProblem(value) ? '' : value.trim()]),
    )
  const connections = enabledApps().filter(valid).map(connection)
  let retryFailed = state.options.retryFailed
  set({ running: true, runError: '', applied: [] })
  try {
    for (;;) {
      const current = state.plan ?? plan
      const result = await migrationApi.apply(plan.id, {
        ...state.options,
        retryFailed,
        moviesRoots: pathMapping('movies'),
        tvRoots: pathMapping('tv'),
        musicRoots: pathMapping('music'),
        torrentRoots: pathMapping('torrent'),
        profiles: state.mapping.profiles,
        musicProfiles: state.mapping.musicProfiles,
        indexer: state.mapping.indexer,
        usenet: state.mapping.usenet,
        usenetFallbacks: state.mapping.fallbacks,
        torznab: state.mapping.torznab,
        redownload: state.mapping.redownload,
        ...(connections.length > 0 ? { connections } : {}),
      })
      const next = { ...current, status: result.status, totals: result.totals }
      set((wizard) => ({
        plan: next,
        applied: [...wizard.applied, ...(result.applied ?? [])],
        failures: retryFailed ? result.failures ?? [] : [...wizard.failures, ...(result.failures ?? [])],
      }))
      retryFailed = false
      if (result.remaining === 0) break
      if (handled(next) === handled(current)) throw new Error('The import stopped making progress. Check the server log, then continue.')
    }
    const refreshed = await migrationApi.getPlan(plan.id)
    set({ plan: refreshed, failures: refreshed.failures ?? state.failures, options: { ...state.options, retryFailed: false } })
  } catch (cause) {
    const message = errorMessage(cause)
    set({ runError: /expired/i.test(message) ? 'This plan expired. Start a new preview to continue.' : cleanError(message).message })
  } finally {
    set({ running: false })
  }
}

let hydrated = false

// Picks up a plan from this browser session after a reload; credentials are not stored, so they are not restored.
export async function hydrate() {
  if (hydrated || state.plan) return
  hydrated = true
  let saved: { planId: string; step: Step; mapping: Mapping; options: Options } | null
  try {
    saved = JSON.parse(sessionStorage.getItem(storageKey) ?? 'null')
  } catch {
    return
  }
  if (!saved?.planId) return
  try {
    const plan = await migrationApi.getPlan(saved.planId)
    set({ plan, step: saved.step, mapping: { ...emptyMapping, ...saved.mapping }, options: { ...defaultOptions, ...saved.options }, failures: plan.failures ?? [] })
  } catch {
    set({ plan: null })
    toast('That migration preview expired. Connect your apps again to continue.')
  }
}
