import { ApiError, request, type RequestOptions } from '@/lib/api'
import { unwrapList, type ListEnvelope } from '@/lib/operations-envelope'
import type * as Types from '@api/types'

export type AlertSeverity = Types.OperationsAlertRuleView['severity']
export type AlertThresholds = Types.OperationsThresholdView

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

export type AlertRule = Types.OperationsAlertStateView
// Rules arrive without live state from the configuration endpoint.
export type AlertRuleConfig = Types.OperationsAlertRuleView
export type WebhookSettings = Types.OperationsWebhookView
export type WebhookUpdate = Omit<WebhookSettings, 'secretConfigured'> & { secret?: string }
export type AlertsConfig = { rules: AlertRuleConfig[]; webhook: WebhookSettings }
export type OperationEvent = Types.OperationsEventRecord

// The server writes these values as literals rather than named constants, so they are listed here.
export type BackupOrigin = 'manual' | 'scheduled' | 'rollback' | 'imported'
export type HealthState = 'healthy' | 'degraded' | 'failing'
export type UpdateChannel = 'stable' | 'nightly'
// How this copy is updated: docker pulls published images, native uses release archives, source builds are updated by hand.
export type Install = 'docker' | 'native' | 'source'

export type Backup = Omit<Types.OperationsBackup, 'origin'> & { origin: BackupOrigin }
export type BackupConfig = Types.OperationsBackupConfig
export type RestorePlan = Omit<Types.OperationsRestorePlan, 'backup'> & { backup: Backup }
export type RestoreResult = Types.OperationsRestoreResult
export type OperationsStatus = Omit<Types.OperationsStatusView, 'health'> & { health: Omit<Types.OperationsHealthView, 'state'> & { state: HealthState } }
export type JobRun = Types.OperationsJobRun
// A background job with its newest runs first; intervalSeconds is 0 when it is not scheduled.
export type Job = Types.OperationsJobView
export type About = Types.OperationsAboutView
export type Release = Types.OperationsRelease
export type UpdateInstallStatus = Types.OperationsUpdateInstallView
export type UpdateInstallStage = UpdateInstallStatus['stage']
export type LogLevel = Types.OperationsLogConfig['level']
export type LogConfig = Types.OperationsLogConfig
export type LogEntry = Types.ApplogEntry
export type LogsView = Types.OperationsLogsView
// message explains a failed check; the last good answer stays in latest. manualSteps lists releases being skipped over whose notes need an operator step.
export type Updates = Omit<Types.OperationsUpdatesView, 'channel' | 'install'> & { channel: UpdateChannel; install: Install }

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
  logs: (params: { level?: string; component?: string; q?: string; limit?: number } = {}, signal?: AbortSignal) => {
    const query = new URLSearchParams()
    if (params.level) query.set('level', params.level)
    if (params.component) query.set('component', params.component)
    if (params.q) query.set('q', params.q)
    if (params.limit) query.set('limit', String(params.limit))
    const suffix = query.toString()
    return request<LogsView>(`/operations/logs${suffix ? `?${suffix}` : ''}`, { signal: withTimeout(signal, readTimeout) })
  },
  saveLogConfig: (config: LogConfig) =>
    request<LogConfig>('/operations/logs/config', { method: 'PUT', body: config, signal: withTimeout(undefined, readTimeout) }),
  logsDownloadUrl: '/api/v1/operations/logs/download',
  updates: (signal?: AbortSignal) => request<Updates>('/operations/updates', { signal: withTimeout(signal, readTimeout) }),
  checkUpdates: () => request<Updates>('/operations/updates/check', { method: 'POST', signal: withTimeout(undefined, readTimeout) }),
  saveUpdateChannel: (channel: UpdateChannel) =>
    request<Updates>('/operations/updates/config', { method: 'PUT', body: { channel }, signal: withTimeout(undefined, readTimeout) }),
  installUpdate: (version?: string) =>
    request<Updates>('/operations/updates/install', { method: 'POST', body: version ? { version } : {}, signal: withTimeout(undefined, readTimeout) }),
  alertsConfig: (signal?: AbortSignal) =>
    request<AlertsConfig>('/operations/alerts/config', { signal: withTimeout(signal, readTimeout) }),
  saveAlertsConfig: (body: Types.OperationsAlertsConfigInput) =>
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
