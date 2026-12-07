import { ApiError, request, type RequestOptions } from '@/lib/api'
import { unwrapList, type ListEnvelope } from '@/lib/operations-envelope'

export type AlertSeverity = 'info' | 'warning' | 'critical'

export type AlertThresholds = {
  minimumFreeBytes: number
  minimumFreePercent: number
  windowMinutes: number
  threshold: number
  stuckMinutes: number
  failures: number
}

const gib = 1024 ** 3

type Threshold = { key: keyof AlertThresholds; label: string; suffix: string; min: number; max: number; scale?: number; step?: number }

// UI copy and editable thresholds for each built-in rule; GiB fields are stored as bytes.
export const ruleCopy: Record<string, { title: string; description: string; thresholds: Threshold[] }> = {
  filesystem_low_space: {
    title: 'Low disk space',
    description: 'The data volume is running out of room.',
    thresholds: [
      { key: 'minimumFreeBytes', label: 'Free space below', suffix: 'GiB', min: 0, max: 1024 ** 2, scale: gib, step: 0.5 },
      { key: 'minimumFreePercent', label: 'Or below', suffix: '%', min: 0, max: 100 },
    ],
  },
  provider_failures: {
    title: 'Provider failures',
    description: 'Indexers, metadata, subtitle or request providers keep failing.',
    thresholds: [
      { key: 'threshold', label: 'More than', suffix: 'failures', min: 0, max: 1000 },
      { key: 'windowMinutes', label: 'Within', suffix: 'min', min: 1, max: 1440 },
    ],
  },
  download_import_failures: {
    title: 'Download and import failures',
    description: 'Downloads fail or finished files cannot be imported.',
    thresholds: [
      { key: 'threshold', label: 'More than', suffix: 'failures', min: 0, max: 1000 },
      { key: 'windowMinutes', label: 'Within', suffix: 'min', min: 1, max: 1440 },
    ],
  },
  job_stuck: {
    title: 'Stuck downloads',
    description: 'An active download stops making progress.',
    thresholds: [{ key: 'stuckMinutes', label: 'No progress for', suffix: 'min', min: 1, max: 10080 }],
  },
  db_health: {
    title: 'Database unreachable',
    description: 'The SQLite database fails its health check.',
    thresholds: [{ key: 'failures', label: 'Failed checks in a row', suffix: 'checks', min: 1, max: 60 }],
  },
}

export function ruleTitle(name: string) {
  return ruleCopy[name]?.title ?? name.replace(/_/g, ' ')
}

export type AlertRule = {
  name: string
  enabled: boolean
  severity: AlertSeverity
  thresholds: AlertThresholds
  firing: boolean
  value: number
  message?: string
  since?: string
}

// Rules arrive without live state from the configuration endpoint.
export type AlertRuleConfig = Omit<AlertRule, 'firing' | 'value' | 'message' | 'since'>

export type WebhookSettings = {
  enabled: boolean
  url: string
  headerName: string
  secretConfigured: boolean
  timeoutSeconds: number
  minimumIntervalSeconds: number
  notifyRecovery: boolean
}

export type WebhookUpdate = Omit<WebhookSettings, 'secretConfigured'> & { secret?: string }

export type AlertsConfig = { rules: AlertRuleConfig[]; webhook: WebhookSettings }

export type OperationEvent = {
  id: number
  at: string
  kind: string
  severity: AlertSeverity
  source?: string
  message?: string
  ref?: string
}

export type BackupOrigin = 'manual' | 'scheduled' | 'rollback' | 'imported'

export type Backup = {
  id: string
  createdAt: string
  origin: BackupOrigin
  formatVersion: number
  schemaVersion: number
  bytes: number
  databaseBytes: number
  filesBytes: number
  verified: boolean
  serverVersion?: string
  included: string[]
  excluded: string[]
  rollbackFor?: string
  problem?: string
}

export type BackupConfig = { scheduleEnabled: boolean; intervalHours: number; retentionCount: number }

export type RestorePlan = {
  backup: Backup
  liveRestoreEnabled: boolean
  quiesceConfigured: boolean
  checksumVerified: boolean
  schemaCompatible: boolean
  currentSchemaVersion: number
  willCreateRollbackBackup: boolean
  requiresRestart: boolean
  autoRestart: boolean
  warnings?: string[]
}

export type RestoreResult = {
  backupId: string
  rollbackBackupId?: string
  restartRequired: boolean
  autoRestart: boolean
  durationSeconds: number
  notes?: string[]
}

export type HealthState = 'healthy' | 'degraded' | 'failing'

export type Connection = { kind: string; name: string; ok: boolean; message?: string; checkedAt: string; since: string }

export type PathStorage = { label: string; path: string; freeBytes: number; totalBytes: number; usedPercent: number; known: boolean; low: boolean }

export type OperationsStatus = {
  health: { state: HealthState; reasons: string[] }
  database: string
  startedAt: string
  storage: { freeBytes: number; totalBytes: number; usedPercent: number; known: boolean; downloadBytes: number; downloadHold?: string; paths: PathStorage[] | null }
  downloads: { queued: number; active: number; paused: number; failed: number; bytesDone: number; bytesTotal: number }
  torrents: { queued: number; active: number; seeding: number; paused: number; failed: number; bytesDone: number; bytesTotal: number }
  library: { movies: number; series: number; episodes: number; artists: number; albums: number; tracks: number }
  failures: { downloadFailures: number; importErrors: number; providerFailures: number }
  // Every connection called since the server started, with its last result.
  connections: Connection[] | null
  alerts: { firing: number; total: number }
  backups: { scheduleEnabled: boolean; intervalHours: number; retentionCount: number; count: number; lastCreatedAt?: string }
  metricsPath: string
}

export type JobRun = { trigger: 'scheduled' | 'manual'; startedAt: string; durationMs: number; error?: string }

// A background job with its newest runs first; intervalSeconds is 0 when it is not scheduled.
export type Job = { name: string; title: string; detail: string; intervalSeconds: number; running: boolean; nextRunAt?: string; runs: JobRun[] }

export type About = {
  version: string
  commit?: string
  buildDate?: string
  goVersion: string
  os: string
  arch: string
  docker: boolean
  startedAt: string
  uptimeSeconds: number
  databasePath: string
  databaseBytes: number
  sqliteVersion: string
  schemaVersion: number
  lastBackupAt?: string
  dataDir: string
  configDir: string
}

export type UpdateChannel = 'stable' | 'nightly'

export type Release = { version: string; name: string; publishedAt: string; notes: string; url: string; prerelease: boolean; manualStep: boolean }

// How this copy is updated: docker pulls published images, native uses release archives, source builds are updated by hand.
export type Install = 'docker' | 'native' | 'source'

// message explains a failed check; the last good answer stays in latest. manualSteps lists releases being skipped over whose notes need an operator step.
export type Updates = {
  channel: UpdateChannel
  currentVersion: string
  install: Install
  latest?: Release
  updateAvailable: boolean
  manualSteps?: Release[]
  checkedAt?: string
  message?: string
}

// Fired with the new updateAvailable value whenever the Updates tab learns of a change.
export const updatesChanged = 'constellarr:updates'

export const repositoryUrl = 'https://github.com/IvanPopov200/Constellarr'

// Uploads stay inside the bound the API accepts for base64 JSON; larger archives belong on the server.
const maxUploadBytes = 64 * 1024 * 1024

// Backups, restores, and imports outlive the default request window the rest of the interface uses.
const operationTimeout = 30 * 60 * 1000
const readTimeout = 15 * 1000

function withTimeout(signal: AbortSignal | undefined, timeoutMs: number) {
  if (typeof AbortSignal.any !== 'function') return signal
  const timeout = AbortSignal.timeout(timeoutMs)
  return signal ? AbortSignal.any([signal, timeout]) : timeout
}

function backupPath(id: string) {
  return `/operations/backups/${encodeURIComponent(id)}`
}

async function importBackup(file: File) {
  if (file.size > maxUploadBytes) {
    throw new ApiError('Backup archives up to 64 MB can be uploaded here. Copy larger archives to the server instead.')
  }
  const bytes = new Uint8Array(await file.arrayBuffer())
  let binary = ''
  for (let index = 0; index < bytes.length; index += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(index, index + 0x8000))
  }
  return request<Backup>('/operations/backups/import', {
    method: 'POST',
    body: { data: btoa(binary) },
    signal: withTimeout(undefined, operationTimeout),
  })
}

// The list routes answer with a named envelope; unwrapping by name fails loudly instead of showing empty lists.
async function requestList<T>(path: string, key: ListEnvelope, options: RequestOptions = {}): Promise<T[]> {
  return unwrapList<T>(await request<unknown>(path, options), key)
}

export const operationsApi = {
  status: (signal?: AbortSignal) => request<OperationsStatus>('/operations/status', { signal: withTimeout(signal, readTimeout) }),
  events: (signal?: AbortSignal, kind?: string) =>
    requestList<OperationEvent>(`/operations/events${kind ? `?kind=${encodeURIComponent(kind)}` : ''}`, 'events', {
      signal: withTimeout(signal, readTimeout),
    }),
  alerts: (signal?: AbortSignal) =>
    request<{ alerts: AlertRule[]; generatedAt: string }>('/operations/alerts', { signal: withTimeout(signal, readTimeout) }),
  jobs: (signal?: AbortSignal) => requestList<Job>('/operations/jobs', 'jobs', { signal: withTimeout(signal, readTimeout) }),
  runJob: (name: string) =>
    request<{ ok: boolean }>(`/operations/jobs/${encodeURIComponent(name)}/run`, { method: 'POST', signal: withTimeout(undefined, readTimeout) }),
  about: (signal?: AbortSignal) => request<About>('/operations/about', { signal: withTimeout(signal, readTimeout) }),
  updates: (signal?: AbortSignal) => request<Updates>('/operations/updates', { signal: withTimeout(signal, readTimeout) }),
  checkUpdates: () => request<Updates>('/operations/updates/check', { method: 'POST', signal: withTimeout(undefined, readTimeout) }),
  saveUpdateChannel: (channel: UpdateChannel) =>
    request<Updates>('/operations/updates/config', { method: 'PUT', body: { channel }, signal: withTimeout(undefined, readTimeout) }),
  alertsConfig: (signal?: AbortSignal) =>
    request<AlertsConfig>('/operations/alerts/config', { signal: withTimeout(signal, readTimeout) }),
  saveAlertsConfig: (body: { rules: AlertRuleConfig[]; webhook: WebhookUpdate }) =>
    request<AlertsConfig>('/operations/alerts/config', { method: 'PUT', body, signal: withTimeout(undefined, readTimeout) }),
  backups: (signal?: AbortSignal) =>
    requestList<Backup>('/operations/backups', 'backups', { signal: withTimeout(signal, readTimeout) }),
  backup: (id: string, signal?: AbortSignal) => request<Backup>(backupPath(id), { signal: withTimeout(signal, readTimeout) }),
  createBackup: () =>
    request<Backup>('/operations/backups', { method: 'POST', body: {}, signal: withTimeout(undefined, operationTimeout) }),
  deleteBackup: (id: string) =>
    request<{ ok: boolean }>(backupPath(id), { method: 'DELETE', signal: withTimeout(undefined, readTimeout) }),
  downloadUrl: (id: string) => `/api/v1${backupPath(id)}/download`,
  importBackup,
  backupConfig: (signal?: AbortSignal) =>
    request<BackupConfig>('/operations/backups/config', { signal: withTimeout(signal, readTimeout) }),
  saveBackupConfig: (config: BackupConfig) =>
    request<BackupConfig>('/operations/backups/config', { method: 'PUT', body: config, signal: withTimeout(undefined, readTimeout) }),
  previewRestore: (id: string) =>
    request<RestorePlan>(`${backupPath(id)}/restore`, {
      method: 'POST',
      body: { preview: true, confirm: '' },
      signal: withTimeout(undefined, operationTimeout),
    }),
  restore: (id: string) =>
    request<RestoreResult>(`${backupPath(id)}/restore`, {
      method: 'POST',
      body: { preview: false, confirm: id },
      signal: withTimeout(undefined, operationTimeout),
    }),
}
