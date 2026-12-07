import { dismiss, toast } from '@/components/ui/toast'
import { carryFailures, headerList, type IndexerFailure } from '@/lib/indexer-notice'

const basePath = '/api/v1'

export type IndexerSource = { name: string; configured: boolean }

export type UsenetSource = {
  name: string
  configured: boolean
  host: string
  port: number
  connections: number
}

export type Sources = { indexer: IndexerSource; usenet: UsenetSource }

export type SourceTestResult = { ok: boolean; error?: string }

export type SourceTest = { indexer: SourceTestResult; usenet: SourceTestResult }

export type IndexerStatus = { state: 'healthy' | 'rate-limited' | 'failing'; until?: string; error?: string }

// List order is priority. Secrets are write-only: a blank one keeps the saved value of the same id.
export type IndexerSettings = {
  id: string
  name: string
  url: string
  apiKeyConfigured: boolean
  enabled: boolean
  categories: number[]
  status: IndexerStatus
}

export type ServerSettings = {
  id: string
  name: string
  host: string
  port: number
  tls: boolean
  username: string
  passwordConfigured: boolean
  connections: number
  backup: boolean
  enabled: boolean
}

export type Settings = { indexers: IndexerSettings[]; servers: ServerSettings[]; storage: { directory: string }; revision: string }

export type IndexerInput = Omit<IndexerSettings, 'apiKeyConfigured' | 'status'> & { apiKey: string }

export type ServerInput = Omit<ServerSettings, 'passwordConfigured'> & { password: string }

// revision is the one loaded; a save from an older copy is refused instead of dropping entries saved elsewhere.
export type SettingsUpdate = { indexers: IndexerInput[]; servers: ServerInput[]; revision: string }

export type Release = {
  id: string; title: string; size: number; published: string
  protocol?: 'usenet' | 'torrent'
  source?: string
  seeders?: number
}

export type JobStatus =
  | 'queued'
  | 'downloading'
  | 'verifying'
  | 'repairing'
  | 'extracting'
  | 'paused'
  | 'completed'
  | 'failed'
  | 'cancelled'

export type OutputFile = { name: string; size: number; url: string }

export type Job = {
  id: string
  protocol: 'usenet' | 'torrent'
  releaseId: string
  title: string
  status: JobStatus
  pauseReason?: 'manual' | null
  bytesDone: number
  bytesTotal: number
  segmentsDone: number
  segmentsTotal: number
  missingSegments: number
  // Recent network speed while downloading, measured where the speed cap applies; zero otherwise.
  bytesPerSecond: number
  createdAt: string
  updatedAt: string
  finishedAt?: string
  error?: string
  files: OutputFile[]
  // The movie, episodes or album the job was grabbed for; absent for a release added by hand.
  link?: JobLink
  // A failure whose title was grabbed again later; the newer download speaks for it.
  replaced?: boolean
}

export type JobLink = {
  mediaType: 'movie' | 'tv' | 'music'
  libraryId: string
  title: string
  artist?: string
  year?: number
  poster?: string
  episodes?: { season: number; episode: number }[]
  // Pending until the library has taken the finished files; failed once it cannot, including a failed or cancelled grab.
  import: 'pending' | 'imported' | 'failed'
}

// Every unfinished job comes back on each call; finished history arrives a page at a time, latest finished first, before the `before` job.
export const downloadPage = 50

export type DownloadLimitMode = 'unlimited' | 'kbps' | 'percent'

export type DownloadLimit = { mode: DownloadLimitMode; value: number }

export type DownloadWindowAction = 'full' | 'limited' | 'paused'

export type DownloadWindow = {
  id: string
  name: string
  days: number[]
  start: string
  end: string
  action: DownloadWindowAction
  limit: DownloadLimit
}

export type DownloadPolicyConfig = {
  paused: boolean
  timezone: string
  connectionMbps: number
  limit: DownloadLimit
  scheduleEnabled: boolean
  outsideSchedule: 'normal' | 'paused'
  windows: DownloadWindow[]
}

export type DownloadPolicyEffective = {
  paused: boolean
  reason: string
  limitBytesPerSecond: number
  nextChange?: string
  // Set while downloads wait for disk space; reason then reads like "3.1 GB free, needs 8.4 GB".
  held?: boolean
}

export type DownloadPolicySnapshot = {
  config: DownloadPolicyConfig
  effective: DownloadPolicyEffective
}

export type DownloadStorageSettings = { retentionHours: number; reserveBytes: number }

export type DownloadStorage = DownloadStorageSettings & {
  directory: string
  freeBytes: number
  totalBytes: number
  usedBytes: number
  hold?: string
}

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
  testSources: () => request<SourceTest>('/sources/test', { method: 'POST' }),
  // Tests unsaved values; blank secrets fall back to the saved source with the same id.
  testIndexer: (indexer: IndexerInput) => request<Partial<SourceTest>>('/sources/test', { method: 'POST', body: { indexer } }),
  testServer: (server: ServerInput) => request<Partial<SourceTest>>('/sources/test', { method: 'POST', body: { server } }),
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
