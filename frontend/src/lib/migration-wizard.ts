import { useSyncExternalStore } from 'react'
import type { Status } from '@/components/ui/status'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { sharedAddress } from '@/lib/migration-address'
import {
  migrationApi,
  migrationAppCredentials,
  migrationApps,
  type FinishResult,
  type ActiveMigration,
  type MigrationApp,
  type MigrationApplyInput,
  type MigrationConnection,
  type MigrationPlan,
  type MigrationStatus,
  type PathCheck,
  type PlanItem,
} from '@/lib/migration-api'

// The wizard lives outside React so an import keeps running when the user leaves the page.
// This tab keeps its non-secret progress in sessionStorage; a started import also resumes from the server in any tab.

export type Draft = { enabled: boolean; url: string; customUrl: boolean; apiKey: string; username: string; password: string }
export type UsenetCredentialDraft = { username: string; password: string }
export type ProviderSecrets = {
  indexerKeys: Record<string, string>
  usenetCredentials: Record<string, UsenetCredentialDraft>
}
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
export type Step = 'connect' | 'preview' | 'mappings' | 'apply' | 'verify' | 'finish'
export const steps: [Step, string][] = [
  ['connect', 'Connect'],
  ['preview', 'Preview'],
  ['mappings', 'Mappings'],
  ['apply', 'Apply'],
  ['verify', 'Verify'],
  ['finish', 'Finish'],
]

type Wizard = {
  step: Step
  useSharedHost: boolean
  sharedHost: string
  drafts: Record<MigrationApp, Draft>
  tests: Partial<Record<MigrationApp, Test>>
  attempted: boolean
  previewing: boolean
  previewError: string
  plan: MigrationPlan | null
  mapping: Mapping
  // Kept in memory only so hidden indexer keys and news server passwords never touch sessionStorage.
  providerSecrets: ProviderSecrets
  options: Options
  running: boolean
  runError: string
  applied: PlanItem[]
  failures: PlanItem[]
  // Folder checks by local path; the server never writes while checking.
  checks: Record<string, PathCheck>
  // Holds outlive a plan: the count is cheap to read on every visit, the full status only on verify and finish.
  held: number
  importing: boolean
  status: MigrationStatus | null
  statusError: string
  finishing: boolean
  finished: FinishResult | null
}

const storageKey = 'constellarr.migration'
const emptyMapping: Mapping = { roots: {}, profiles: {}, musicProfiles: {}, indexer: '', usenet: '', fallbacks: [], torznab: [], redownload: [] }
const emptyProviderSecrets: ProviderSecrets = { indexerKeys: {}, usenetCredentials: {} }
const defaultOptions: Options = {
  movies: true, tv: true, music: true, files: true, naming: true, providers: true,
  subtitles: true, torrents: true, torrentJobs: true, createProfiles: true, retryFailed: false,
}

let state: Wizard = {
  step: 'connect',
  useSharedHost: false,
  sharedHost: '',
  drafts: Object.fromEntries(migrationApps.map((app) => [app, { enabled: false, url: '', customUrl: false, apiKey: '', username: '', password: '' }])) as Wizard['drafts'],
  tests: {},
  attempted: false,
  previewing: false,
  previewError: '',
  plan: null,
  mapping: emptyMapping,
  providerSecrets: emptyProviderSecrets,
  options: defaultOptions,
  running: false,
  runError: '',
  applied: [],
  failures: [],
  checks: {},
  held: 0,
  importing: false,
  status: null,
  statusError: '',
  finishing: false,
  finished: null,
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
  else if (url.username || url.password) errors.url = 'Enter credentials in their own fields'
  else if (/[?#\\]/.test(draft.url)) errors.url = 'Use the app address and optional base path only'
  const { apiKey, login } = migrationAppCredentials[app]
  if (apiKey && !draft.apiKey.trim()) errors.apiKey = 'Required'
  if (login && app === 'nzbget' && (!draft.username || !draft.password)) errors.login = 'Enter the username and password'
  if (login && app === 'transmission' && !draft.username !== !draft.password) errors.login = 'Enter both a username and password, or neither'
  return errors
}

// One line per folder: what Constellarr can do there before anything is applied.
export function pathStatus(check: PathCheck): Status {
  if (!check.visible || !check.readable) return { label: check.visible ? 'Not readable' : 'Not visible here', tone: 'destructive' }
  if (!check.writable) return { label: 'Read-only', tone: 'signal' }
  if (check.hardlinks === false) return { label: 'Readable and writable · no hardlinks', tone: 'signal' }
  return { label: check.hardlinks ? 'Readable and writable · hardlinks work' : 'Readable and writable', tone: 'success' }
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

export function setSharedHost(enabled: boolean, host = state.sharedHost) {
  const drafts = { ...state.drafts }
  const tests = { ...state.tests }
  if (enabled) {
    for (const app of migrationApps) {
      const url = sharedAddress(host, app)
      if (!drafts[app].customUrl && drafts[app].url !== url) {
        drafts[app] = { ...drafts[app], url }
        delete tests[app]
      }
    }
  }
  set({ useSharedHost: enabled, sharedHost: host, drafts, tests, previewError: '' })
}

export async function testApp(app: MigrationApp) {
  if (!valid(app)) return set({ attempted: true })
  const draft = state.drafts[app]
  set((current) => ({ tests: { ...current.tests, [app]: { pending: true } } }))
  let result: Test
  try {
    const [entry] = (await migrationApi.testConnections([connection(app)])).results
    result = { pending: false, ok: entry.ok, version: entry.version, error: entry.error }
  } catch (cause) {
    result = { pending: false, ok: false, error: errorMessage(cause) }
  }
  if (state.drafts[app] === draft) set((current) => ({ tests: { ...current.tests, [app]: result } }))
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
    // A source that could not be read is reported on its own row; the rest of the preview still works.
    const tests = { ...state.tests }
    for (const source of plan.sources ?? []) tests[source.app] = { pending: false, ok: !source.error, version: source.version, error: source.error }
    set({
      plan,
      tests,
      step: 'preview',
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
      providerSecrets: {
        indexerKeys: Object.fromEntries(Object.entries(state.providerSecrets.indexerKeys).filter(([key]) => indexers.includes(key))),
        usenetCredentials: Object.fromEntries(Object.entries(state.providerSecrets.usenetCredentials).filter(([key]) => servers.includes(key))),
      },
    })
    window.scrollTo({ top: 0 })
    return 'ready'
  } catch (cause) {
    set({ previewing: false, previewError: errorMessage(cause) })
    return 'failed'
  }
}

export function isMaskedPlaceholder(value: string) {
  const trimmed = value.trim()
  return trimmed.length > 0 && trimmed.replace(/\*/g, '') === ''
}

export function hasMaskedProviderSecrets(secrets: ProviderSecrets) {
  return (
    Object.values(secrets.indexerKeys).some(isMaskedPlaceholder) ||
    Object.values(secrets.usenetCredentials).some((cred) => isMaskedPlaceholder(cred.username) || isMaskedPlaceholder(cred.password))
  )
}

export function setIndexerKey(key: string, value: string) {
  set((current) => ({
    providerSecrets: {
      ...current.providerSecrets,
      indexerKeys: { ...current.providerSecrets.indexerKeys, [key]: value },
    },
  }))
}

export function setUsenetCredential(key: string, patch: Partial<UsenetCredentialDraft>) {
  set((current) => ({
    providerSecrets: {
      ...current.providerSecrets,
      usenetCredentials: {
        ...current.providerSecrets.usenetCredentials,
        [key]: { ...(current.providerSecrets.usenetCredentials[key] ?? { username: '', password: '' }), ...patch },
      },
    },
  }))
}

export function setStep(step: Step) {
  set({ step })
  window.scrollTo({ top: 0 })
}
export const setMapping = (patch: Partial<Mapping>) => set((current) => ({ mapping: { ...current.mapping, ...patch } }))
export const setOptions = (patch: Partial<Options>) => set((current) => ({ options: { ...current.options, ...patch } }))

export function startOver() {
  set({ plan: null, step: 'connect', tests: {}, attempted: false, applied: [], failures: [], runError: '', previewError: '', mapping: emptyMapping, providerSecrets: emptyProviderSecrets, options: defaultOptions, checks: {}, finished: null })
}

export async function checkPaths(paths: string[]) {
  const wanted = [...new Set(paths.map((path) => path.trim()).filter((path) => path && !pathProblem(path)))]
  if (wanted.length === 0) return
  try {
    const { results } = await migrationApi.checkPaths(wanted)
    set((current) => ({ checks: { ...current.checks, ...Object.fromEntries(results.map((check) => [check.path, check])) } }))
  } catch {
    // The checks are advisory; apply validates every folder again.
  }
}

export const checkMappedPaths = () => checkPaths(Object.values(state.mapping.roots))

export async function loadStatus() {
  try {
    const status = await migrationApi.status()
    set({ status, statusError: '', held: status.held, importing: status.importing })
  } catch (cause) {
    set({ statusError: errorMessage(cause) })
  }
}

async function loadActive(): Promise<ActiveMigration | null> {
  try {
    const active = await migrationApi.active()
    set({ held: active.held, importing: active.importing })
    return active
  } catch {
    // The banner is advisory; verify and finish read the full status themselves.
    return null
  }
}

export async function finishMigration() {
  set({ finishing: true })
  try {
    const finished = await migrationApi.finish()
    set({ finished })
    const unmonitored = finished.unmonitored.length
    toast(`${finished.released} ${finished.released === 1 ? 'item is' : 'items are'} back under automatic search${unmonitored > 0 ? `; ${unmonitored} without a registered file ${unmonitored === 1 ? 'is' : 'are'} unmonitored` : ''}.`)
    await loadStatus()
    return true
  } catch (cause) {
    toast(errorMessage(cause))
    await loadStatus()
    return false
  } finally {
    set({ finishing: false })
  }
}

// Closing the tab stops the import between batches; the plan resumes from the server when the page opens again.
const warnBeforeLeaving = (event: BeforeUnloadEvent) => event.preventDefault()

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
  const indexerKeys = Object.fromEntries(
    (plan.indexers ?? [])
      .map((item) => [item.key, (state.providerSecrets.indexerKeys[item.key] ?? '').trim()] as const)
      .filter(([, value]) => value !== ''),
  )
  const usenetCredentials = Object.fromEntries(
    (plan.usenetSources ?? [])
      .map((server) => {
        const cred = state.providerSecrets.usenetCredentials[server.key]
        const username = (cred?.username ?? '').trim()
        const password = cred?.password ?? ''
        return [server.key, { ...(username ? { username } : {}), ...(password ? { password } : {}) }] as const
      })
      .filter(([, cred]) => Boolean(cred.username || cred.password)),
  )
  let retryFailed = state.options.retryFailed
  set({ running: true, runError: '', applied: [] })
  window.addEventListener('beforeunload', warnBeforeLeaving)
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
        connections,
        ...(Object.keys(indexerKeys).length > 0 ? { indexerKeys } : {}),
        ...(Object.keys(usenetCredentials).length > 0 ? { usenetCredentials } : {}),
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
    set({ runError: /expired/i.test(message) ? 'This plan expired. Start a new preview to continue.' : message })
  } finally {
    window.removeEventListener('beforeunload', warnBeforeLeaving)
    set({ running: false })
    void loadActive()
  }
}

let hydrated = false

// Rebuilds the wizard choices from the last apply the server kept, so another tab or device continues the same import.
function resumed(input: MigrationApplyInput): Pick<Wizard, 'mapping' | 'options'> {
  const roots: Record<string, string> = {}
  for (const [kind, paths] of [['movies', input.moviesRoots], ['tv', input.tvRoots], ['music', input.musicRoots], ['torrent', input.torrentRoots]] as const) {
    for (const [source, local] of Object.entries(paths ?? {})) roots[`${kind}|${source}`] = local
  }
  const options = { ...defaultOptions }
  for (const key of Object.keys(defaultOptions) as (keyof Options)[]) options[key] = Boolean(input[key])
  return {
    mapping: {
      roots,
      profiles: input.profiles ?? {},
      musicProfiles: input.musicProfiles ?? {},
      indexer: input.indexer,
      usenet: input.usenet,
      fallbacks: input.usenetFallbacks ?? [],
      torznab: input.torznab ?? [],
      redownload: input.redownload ?? [],
    },
    options: { ...options, retryFailed: false },
  }
}

// Picks up this tab's unfinished plan after a reload, or else the import the server is keeping; credentials are never restored.
export async function hydrate() {
  if (hydrated || state.plan) return
  hydrated = true
  let saved: { planId: string; step: Step; mapping: Mapping; options: Options } | null = null
  try {
    saved = JSON.parse(sessionStorage.getItem(storageKey) ?? 'null')
  } catch {
    // Storage can be unavailable; the server copy below still resumes a started import.
  }
  const active = await loadActive()
  if (saved?.planId) {
    try {
      const plan = await migrationApi.getPlan(saved.planId)
      if (plan.status !== 'finished') {
        set({ plan, step: steps.some(([id]) => id === saved.step) ? saved.step : 'preview', mapping: { ...emptyMapping, ...saved.mapping }, options: { ...defaultOptions, ...saved.options }, failures: plan.failures ?? [] })
        return
      }
    } catch {
      set({ plan: null })
      if (!active?.plan) toast('That migration preview expired. Connect your apps again to continue.')
    }
  }
  if (active?.plan && active.input) set({ plan: active.plan, step: 'apply', failures: active.plan.failures ?? [], ...resumed(active.input) })
}
