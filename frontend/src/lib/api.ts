import { dismiss, toast } from '@/components/ui/toast'
import { carryFailures, headerList, type IndexerFailure } from '@/lib/indexer-notice'
import type * as Types from '@api/types'

const basePath = '/api/v1'

export type Sources = { indexer: Types.ApiSource; usenet: Types.ApiSource }
export type SourceTestResult = Types.ApiTestResult
// Each result is present only for the sources that were tested.
export type SourceTest = { indexer?: SourceTestResult; usenet?: SourceTestResult }
export type IndexerStatus = Types.DownloadsIndexerStatus
export type IndexerSettings = Types.ApiIndexerView
export type ServerSettings = Types.ApiServerView
export type Settings = Types.ApiSettingsResponse
// Inputs use the stored shapes. List order is priority. Secrets are write-only: a blank one keeps the saved value of the same id.
export type IndexerInput = Types.DownloadsIndexer
export type ServerInput = Types.UsenetServer
// revision is the one loaded; a save from an older copy is refused instead of dropping entries saved elsewhere.
export type SettingsUpdate = { indexers: IndexerInput[]; servers: ServerInput[]; revision: string }
export type Release = Types.IndexerRelease
export type OutputFile = Types.DownloadsOutputFile
export type Job = Types.DownloadsJob
export type JobLink = Types.DownloadsLink
export type DownloadLimit = Types.TransferpolicyLimit
export type DownloadWindow = Types.TransferpolicyWindow
export type DownloadPolicyConfig = Types.TransferpolicyConfig
export type DownloadPolicySnapshot = Types.TransferpolicySnapshot
export type DownloadStorageSettings = Types.DownloadsStorageSettings
export type DownloadStorage = Types.DownloadsStorage

// Lists the contract types as nullable but that a caller fills in, so code past that point works with arrays.
export type Filled<T, K extends keyof T> = Omit<T, K> & { [P in K]-?: NonNullable<T[P]> }

export type JobStatus = Job['status']

// Every unfinished job comes back on each call; finished history arrives a page at a time, latest finished first, before the `before` job.
export const downloadPage = 50

export type DownloadLimitMode = DownloadLimit['mode']

export type DownloadWindowAction = DownloadWindow['action']

// Every 403 carries a code, such as session_required or permission_denied with the missing permission.
export type ErrorBody = { error?: unknown; code?: unknown; permission?: unknown }

export class ApiError extends Error {
  code: string
  permission: string
  constructor(message: string, body?: ErrorBody | null) {
    super(message)
    this.code = typeof body?.code === 'string' ? body.code : ''
    this.permission = typeof body?.permission === 'string' ? body.permission : ''
  }
}

export function errorMessage(cause: unknown) {
  if (!(cause instanceof Error) || !cause.message) return 'Something went wrong.'
  // Most server errors arrive as sentences; capitalise the rest.
  const message = cause.message.charAt(0).toUpperCase() + cause.message.slice(1)
  return cause instanceof ApiError && cause.permission && !message.includes(cause.permission) ? `${message}: this needs ${cause.permission}.` : message
}

export function isActiveJob(job: Job) {
  return job.status !== 'completed' && job.status !== 'failed' && job.status !== 'cancelled'
}

// What the app is doing with a download beyond fetching it, in the order it happens.
export const stepLabels: Record<string, string> = {
  checking: 'Checking parts',
  joining: 'Joining parts',
  verifying: 'Verifying',
  repairing: 'Repairing',
  extracting: 'Unpacking',
  importing: 'Importing',
}

// Its library still waits for the finished files, so it belongs with the work in progress.
export function isImportingJob(job: Job) {
  return job.status === 'completed' && job.link?.import === 'pending'
}

// A failure that still needs a retry, another release, or dismissal; badges and Home count only these.
export function needsAttention(job: { status: string; replaced?: boolean }) {
  return job.status === 'failed' && !job.replaced
}

// Work that is running now: what "active" means on badges and in System health; queued and paused jobs wait.
export function isRunningJob(job: Job) {
  return job.status === 'downloading' || job.status === 'verifying' || job.status === 'repairing' || job.status === 'extracting'
}

// Transfer limits travel as KiB/s; the interface shows MB/s (binary, like every size) and connection speeds in Mbps.
export function mibPerSecondToKib(mibPerSecond: number) {
  return Math.round(mibPerSecond * 1024)
}

export function kibPerSecondToMib(kibPerSecond: number) {
  return kibPerSecond / 1024
}

export function mbpsToKibPerSecond(mbps: number) {
  return Math.round((mbps * 1_000_000) / 8 / 1024)
}

export function likelyTimeZone(value: string) {
  return /^[A-Za-z][A-Za-z0-9_+-]*(?:\/[A-Za-z0-9_+-]+)*$/.test(value.trim())
}

export function formatSpeedLimit(kibPerSecond: number) {
  if (!Number.isFinite(kibPerSecond) || kibPerSecond <= 0) return 'Unlimited'
  const mib = kibPerSecondToMib(kibPerSecond)
  if (mib < 1) return `${Math.round(kibPerSecond)} KB/s`
  return `${mib >= 10 ? Math.round(mib) : Number(mib.toFixed(1))} MB/s`
}

export type RequestOptions = {
  method?: 'GET' | 'POST' | 'PUT' | 'DELETE'
  body?: unknown
  signal?: AbortSignal
  // keepalive lets the request finish after the page unloads.
  keepalive?: boolean
}

// One indexer notice at a time: each search updates it instead of stacking notices.
let indexerNotice: number | undefined
let noticed: IndexerFailure[] = []

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method = 'GET', body, signal, keepalive } = options
  let response: Response

  try {
    response = await fetch(`${basePath}${path}`, {
      method,
      cache: 'no-store',
      signal,
      keepalive,
      headers: {
        Accept: 'application/json',
        ...(method !== 'GET' ? { 'Content-Type': 'application/json' } : {}),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === 'AbortError') throw cause
    throw new ApiError(
      'The backend could not be reached. Confirm the API server is running, then retry.',
    )
  }

  const failures = headerList<IndexerFailure>(response.headers.get('X-Indexer-Failures'))
  if (failures) noticed = carryFailures(noticed, failures, headerList<string>(response.headers.get('X-Indexers-Not-Asked')) ?? [])
  if (failures && noticed.length === 0 && indexerNotice) {
    dismiss(indexerNotice)
    indexerNotice = undefined
  }
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event('constellarr:unauthorized'))
    const detail = (await response.json().catch(() => null)) as ErrorBody | null
    const message = typeof detail?.error === 'string' ? detail.error : `The backend returned HTTP ${response.status}.`
    // The server's text lists one indexer per line; the header gives the same failures on one line with local retry times.
    throw new ApiError(failures?.length && /^no indexer answered/i.test(message) ? `No indexer answered. ${describeFailures(failures)}` : message, detail)
  }

  if (failures && noticed.length > 0) indexerNotice = toast(`Not searched. ${describeFailures(noticed)}`, { id: indexerNotice, tone: 'error', action: { label: 'Connections', run: () => (window.location.hash = 'connections') } })
  if (method !== 'GET') window.dispatchEvent(new Event(changedEvent))
  return (await response.json()) as T
}

// Fired after every successful change, so lists that other pages can affect, such as the download queue, refresh at once.
export const changedEvent = 'constellarr:changed'

// Release searches name the indexers that failed or were skipped; one readable line, with retry times in local time.
function describeFailures(failures: IndexerFailure[]) {
  return failures.map(({ indexer, error, until }) => `${indexer}: ${error}${until ? `, skipped until ${formatUntil(until)}` : ''}`).join('; ')
}

// Times today show only the clock; later ones, such as a 24-hour request limit, also show the date.
export function formatUntil(value: string) {
  const date = new Date(value)
  const today = date.toDateString() === new Date().toDateString()
  return date.toLocaleString([], today ? { hour: '2-digit', minute: '2-digit' } : { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

export const api = {
  getSettings: (signal?: AbortSignal) => request<Settings>('/settings', { signal }),
  saveSettings: (body: SettingsUpdate) => request<Settings>('/settings', { method: 'PUT', body }),
  getSources: (signal?: AbortSignal) => request<Sources>('/sources', { signal }),
  // Without a body every source is tested, so both results are present.
  testSources: () => request<Required<SourceTest>>('/sources/test', { method: 'POST' }),
  // Tests unsaved values; blank secrets fall back to the saved source with the same id.
  testIndexer: (indexer: IndexerInput) => request<SourceTest>('/sources/test', { method: 'POST', body: { indexer } }),
  testServer: (server: ServerInput) => request<SourceTest>('/sources/test', { method: 'POST', body: { server } }),
  searchReleases: (query: string, signal?: AbortSignal) =>
    request<Release[]>(`/releases?q=${encodeURIComponent(query)}`, { signal }),
  listDownloads: (signal?: AbortSignal, before?: string) =>
    request<Job[]>(`/downloads?limit=${downloadPage}${before ? `&before=${encodeURIComponent(before)}` : ''}`, { signal }),
  createDownload: (release: Release) =>
    request<Job>('/downloads', {
      method: 'POST',
      body: { releaseId: release.id, title: release.title },
    }),
  retryDownload: (id: string) =>
    request<Job>(`/downloads/${encodeURIComponent(id)}/retry`, { method: 'POST' }),
  pauseDownload: (id: string) =>
    request<Job>(`/downloads/${encodeURIComponent(id)}/pause`, { method: 'POST' }),
  resumeDownload: (id: string) =>
    request<Job>(`/downloads/${encodeURIComponent(id)}/resume`, { method: 'POST' }),
  cancelDownload: (id: string) =>
    request<Job>(`/downloads/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  rejectDownload: (id: string) =>
    request<Job>(`/downloads/${encodeURIComponent(id)}/reject`, { method: 'POST' }),
  reorderDownloads: (ids: string[]) => request<unknown>('/downloads/order', { method: 'PUT', body: { ids } }),
  getDownloadPolicy: (signal?: AbortSignal) =>
    request<DownloadPolicySnapshot>('/downloads/policy', { signal }),
  saveDownloadPolicy: (config: DownloadPolicyConfig) =>
    request<DownloadPolicySnapshot>('/downloads/policy', { method: 'PUT', body: config }),
  getDownloadStorage: (signal?: AbortSignal) => request<DownloadStorage>('/downloads/storage', { signal }),
  saveDownloadStorage: (settings: DownloadStorageSettings) =>
    request<DownloadStorage>('/downloads/storage', { method: 'PUT', body: settings }),
  pauseAllDownloads: () => request<DownloadPolicySnapshot>('/downloads/pause', { method: 'POST' }),
  resumeAllDownloads: () => request<DownloadPolicySnapshot>('/downloads/resume', { method: 'POST' }),
}
