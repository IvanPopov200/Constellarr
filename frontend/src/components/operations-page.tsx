import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { LoaderCircleIcon, RefreshCwIcon } from 'lucide-react'
import { AboutPanel } from '@/components/operations-about-panel'
import { AlertsPanel } from '@/components/operations-alerts-panel'
import { JobsPanel } from '@/components/operations-jobs-panel'
import { LogsPanel } from '@/components/operations-logs-panel'
import { UpdatesPanel } from '@/components/operations-updates-panel'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { PageHeader, SectionHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Tabs, tabPanelProps } from '@/components/ui/tabs'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { cn } from 'cn'
import { operationsApi, ruleTitle, type AlertSeverity, type HealthState, type OperationEvent, type OperationsStatus } from '@/lib/operations-api'

const severityTones = { info: 'neutral', warning: 'primary', critical: 'destructive' } as const satisfies Record<AlertSeverity, string>

const eventKindLabels: Record<string, string> = {
  download_failed: 'Download failed',
  import_error: 'Import failed',
  provider_failure: 'Provider failed',
  backup: 'Backup',
  backup_failed: 'Backup failed',
  restore: 'Restore',
  notification_failed: 'Notification failed',
}

const time = (at: number) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })

// Backup ids start with their UTC creation time, such as 20261126T210031Z-86e5808c.
function backupDate(id: string) {
  const parts = id.match(/^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})Z/)
  if (!parts) return id
  const [, year, month, day, hour, minute] = parts.map(Number)
  return new Date(Date.UTC(year, month - 1, day, hour, minute)).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
}

// Messages come from the server: "Alert <rule> is firing.", "Backup <id> created (manual).", "Database restored from backup <id> …".
function describeEvent(event: OperationEvent) {
  const message = event.message ?? ''
  const alert = event.kind === 'alert' && message.match(/^Alert (\S+) (?:is )?(firing|resolved)[.:]?\s*(.*)$/)
  if (alert) return { label: `${ruleTitle(alert[1])} ${alert[2] === 'firing' ? 'started' : 'cleared'}`, detail: alert[3] }
  const backup = message.match(/^Backup (\S+) (created|deleted|imported)(?: \((\w+)\))?\.?$/)
  if (backup) return { label: `Backup ${backup[2]}`, detail: [backupDate(backup[1]), backup[3]].filter(Boolean).join(' · '), title: backup[1] }
  const restore = message.match(/^(?:Database restored from backup|Restore of backup) (\S+?)(?: failed: (.*)|\s.*)?$/)
  if (restore) return { label: restore[2] ? 'Restore failed' : 'Database restored', detail: restore[2] ?? `From the ${backupDate(restore[1])} backup`, title: restore[1] }
  return { label: eventKindLabels[event.kind] ?? (event.kind ? event.kind.replace(/_/g, ' ') : 'Event'), detail: message || event.source || '' }
}

const eventTone = (event: OperationEvent) => (/failed|error|failure/.test(event.kind) ? 'destructive' : severityTones[event.severity])

const healthTones = { healthy: 'success', degraded: 'primary', failing: 'destructive' } as const satisfies Record<HealthState, string>

const connectionKinds: Record<string, string> = {
  indexer: 'Indexer',
  usenet: 'Usenet server',
  torrent: 'Torrent source',
  metadata: 'Metadata provider',
  subtitles: 'Subtitle provider',
  jellyfin: 'Jellyfin',
}

type Snapshot = {
  status: OperationsStatus | null
  events: OperationEvent[] | null
  at: number
  errors: { status: string; events: string }
}

const failure = (result: PromiseSettledResult<unknown>) => (result.status === 'rejected' ? errorMessage(result.reason) : '')

export function OperationsPage() {
  const { can } = useAuth()
  // A link such as #system?tab=updates opens one tab directly.
  const [requested, setTab] = useState(() => new URLSearchParams(window.location.hash.split('?')[1]).get('tab') ?? 'status')
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [refreshing, setRefreshing] = useState(false)

  // Each endpoint keeps its last good answer, so one failing store is not reported as a server outage.
  const load = useCallback(async (signal?: AbortSignal) => {
    const [status, events] = await Promise.allSettled([operationsApi.status(signal), operationsApi.events(signal)])
    if (signal?.aborted) return
    setSnapshot((current) => ({
      status: status.status === 'fulfilled' ? status.value : current?.status ?? null,
      events: events.status === 'fulfilled' ? events.value : current?.events ?? null,
      at: status.status === 'fulfilled' ? Date.now() : current?.at ?? 0,
      errors: { status: failure(status), events: failure(events) },
    }))
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetches settle
    void load(controller.signal)
    const timer = window.setInterval(() => void load(controller.signal), 15000)
    return () => {
      window.clearInterval(timer)
      controller.abort()
    }
  }, [load])

  async function refresh() {
    setRefreshing(true)
    await load()
    setRefreshing(false)
  }

  const tabs = [
    { id: 'status' as const, label: 'Status' },
    { id: 'jobs' as const, label: 'Jobs' },
    { id: 'logs' as const, label: 'Logs' },
    { id: 'updates' as const, label: 'Updates' },
    { id: 'about' as const, label: 'About' },
    ...(can('settings.read') ? [{ id: 'alerts' as const, label: 'Alert rules' }] : []),
  ]
  const tab = tabs.some((item) => item.id === requested) ? requested : 'status'
  const statusError = snapshot?.errors.status

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="System health"
        description={<Summary snapshot={snapshot} />}
        // The page polls every 15 seconds, so phones get the room instead of a Refresh button.
        className="max-sm:[&>:last-child]:hidden"
        actions={
          <Button size="sm" variant="outline" disabled={refreshing} onClick={() => void refresh()}>
            {refreshing ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <RefreshCwIcon data-icon="inline-start" />}
            Refresh
          </Button>
        }
      />
      <Tabs label="System health" items={tabs} value={tab} onChange={setTab} idBase="system" className="-mt-2" />

      <div {...tabPanelProps('system', 'status', tab === 'status')} className="flex flex-col gap-10">
        {statusError && (
          <ErrorNote onRetry={() => void refresh()}>
            {snapshot?.status ? `Can't reach the server. Showing what it reported at ${time(snapshot.at)}.` : statusError}
          </ErrorNote>
        )}
        {!snapshot ? (
          <StatusSkeleton />
        ) : (
          snapshot.status && (
            <div className={cn('flex flex-col gap-10 transition-opacity duration-200', statusError && 'opacity-60')}>
              <StatusPanel snapshot={snapshot} status={snapshot.status} onRetry={() => void refresh()} />
            </div>
          )
        )}
      </div>
      <div {...tabPanelProps('system', 'jobs', tab === 'jobs')}>{tab === 'jobs' && <JobsPanel />}</div>
      <div {...tabPanelProps('system', 'logs', tab === 'logs')}>{tab === 'logs' && <LogsPanel />}</div>
      <div {...tabPanelProps('system', 'updates', tab === 'updates')}>{tab === 'updates' && <UpdatesPanel />}</div>
      <div {...tabPanelProps('system', 'about', tab === 'about')}>{tab === 'about' && <AboutPanel />}</div>
      {can('settings.read') && (
        <div {...tabPanelProps('system', 'alerts', tab === 'alerts')}>
          <AlertsPanel />
        </div>
      )}
    </div>
  )
}

// Always occupies one line so the header never moves when data arrives.
function Summary({ snapshot }: { snapshot: Snapshot | null }) {
  if (!snapshot) return <span aria-hidden="true" className="skeleton inline-block h-3.5 w-64 max-w-full rounded-md align-middle" />
  const { status, errors, at } = snapshot
  const reasons = status?.health.reasons ?? []
  const tone = errors.status || !status ? 'destructive' : healthTones[status.health.state]
  const text = !status
    ? "Couldn't load server status"
    : errors.status
      ? 'Not responding'
      : reasons.length === 0
        ? 'Everything is running normally'
        : `${status.health.state === 'failing' ? 'Failing' : 'Degraded'}: ${reasons.length === 1 ? reasons[0] : `${reasons.length} issues need attention`}`
  return (
    <StatusDot tone={tone} className="text-[13.5px] font-normal text-muted-foreground">
      <span className={cn(tone !== 'success' && 'font-medium text-foreground')}>{text}</span>
      {status && <span className="figures text-faint-foreground">· updated {time(at)}</span>}
    </StatusDot>
  )
}

function Fact({ label, value, detail, href, tone, children }: { label: string; value: ReactNode; detail?: ReactNode; href?: string; tone?: 'warning' | 'destructive'; children?: ReactNode }) {
  const body = (
    <>
      <dt className="eyebrow">{label}</dt>
      <dd className={cn('mt-1 text-[15px] font-semibold figures', tone === 'warning' && 'text-signal', tone === 'destructive' && 'text-destructive')}>{value}</dd>
      {children && <dd>{children}</dd>}
      {detail && <dd className="mt-1 text-[12.5px] leading-snug text-muted-foreground figures">{detail}</dd>}
    </>
  )
  const classes = 'block min-w-0 border-t border-border-strong pt-3'
  return href ? (
    <a href={href} className={cn(classes, 'transition-colors outline-none hover:border-foreground/40 focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring')}>
      <dl>{body}</dl>
    </a>
  ) : (
    <dl className={classes}>{body}</dl>
  )
}

function StatusPanel({ snapshot: { events, errors }, status, onRetry }: { snapshot: Snapshot; status: OperationsStatus; onRetry: () => void }) {
  const [expanded, setExpanded] = useState(false)
  const { health, storage, downloads, torrents, backups, library, failures } = status
  const connections = status.connections ?? []
  const reasons = health.reasons ?? []
  const transfersFailed = downloads.failed + torrents.failed
  const transfersPaused = downloads.paused + torrents.paused
  const recentErrors = (events ?? []).filter((event) => event.severity !== 'info')
  const shown = expanded ? recentErrors : recentErrors.slice(0, 8)

  return (
    <>
      {reasons.length > 0 && (
        <List aria-label="Health issues">
          {reasons.map((reason) => (
            <ListRow key={reason} wrap title={<StatusDot tone={healthTones[health.state]} className="gap-2 text-[13.5px]">{reason}</StatusDot>} />
          ))}
        </List>
      )}

      <div className="grid grid-cols-2 gap-x-6 gap-y-6 sm:grid-cols-3">
        <Fact
          label="Database"
          value={status.database === 'connected' ? 'Connected' : 'Unavailable'}
          tone={status.database === 'connected' ? undefined : 'destructive'}
          detail={`Server started ${formatAge(status.startedAt)}`}
        />
        <Fact
          label="Transfers"
          href="#usenet"
          value={`${downloads.active + torrents.active} active`}
          detail={
            <>
              {[`${downloads.queued + torrents.queued} queued`, transfersPaused > 0 && `${transfersPaused} paused`, torrents.seeding > 0 && `${torrents.seeding} seeding`].filter(Boolean).join(' · ')}
              {transfersFailed > 0 && <span className="text-destructive"> · {transfersFailed} failed</span>}
            </>
          }
        />
        <Fact
          label="Last backup"
          href="#backups"
          value={backups.lastCreatedAt ? formatAge(backups.lastCreatedAt) : 'Never'}
          tone={backups.lastCreatedAt ? undefined : 'warning'}
          detail={backups.scheduleEnabled ? `Every ${backups.intervalHours}h · keeps ${backups.retentionCount}` : 'Automatic backups are off'}
        />
      </div>

      <section aria-labelledby="system-connections" className="space-y-3">
        <SectionHeader title={<span id="system-connections">Connections</span>} description="The last result of each service Constellarr has called since it started." />
        {connections.length === 0 ? (
          <p className="border-t border-border py-4 text-[13px] text-muted-foreground">Indexers, Usenet servers, torrent sources, metadata providers and Jellyfin appear here after their first use.</p>
        ) : (
          <List aria-label="Connections">
            {connections.map((connection) => (
              <ListRow
                key={`${connection.kind}:${connection.name}`}
                wrap
                leading={<StatusDot tone={connection.ok ? 'success' : 'destructive'}><span className="sr-only">{connection.ok ? 'Working' : 'Failing'}</span></StatusDot>}
                title={connection.name}
                subtitle={[connectionKinds[connection.kind] ?? connection.kind, connection.ok ? 'Working' : connection.message].join(' · ')}
                trailing={<time dateTime={connection.checkedAt} title={new Date(connection.checkedAt).toLocaleString()} className="figures text-xs">checked {formatAge(connection.checkedAt)}</time>}
              />
            ))}
          </List>
        )}
      </section>

      <section aria-labelledby="system-storage" className="space-y-3">
        <SectionHeader title={<span id="system-storage">Storage</span>} description={`Download workspaces use ${formatBytes(storage.downloadBytes)}.`} />
        {storage.downloadHold && <p className="text-[13px] font-medium text-signal">Downloads are paused: {storage.downloadHold}</p>}
        <ul className="divide-y divide-border border-y border-border">
          {(storage.paths ?? []).map((path) => (
            <li key={`${path.label}:${path.path}`} className="py-3">
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
                <p className="min-w-0 text-[13.5px] font-medium">
                  {path.label} <span className="font-normal break-all text-muted-foreground">{path.path}</span>
                </p>
                <span className={cn('figures text-xs', path.low ? 'font-medium text-signal' : 'text-muted-foreground')}>
                  {path.known ? `${formatBytes(path.freeBytes)} free of ${formatBytes(path.totalBytes)}${path.low ? ' · low' : ''}` : "Can't be inspected"}
                </span>
              </div>
              {path.known && <ProgressBar value={path.usedPercent} label={`${path.label} space used`} size="sm" tone={path.low ? 'primary' : 'muted'} className="mt-2" />}
            </li>
          ))}
        </ul>
      </section>

      <section aria-labelledby="system-errors" className="space-y-3">
        <SectionHeader title={<span id="system-errors">Recent errors</span>} />
        {errors.events && !errors.status && (
          <ErrorNote onRetry={onRetry}>{events ? `Couldn't refresh errors. ${errors.events}` : `Couldn't load errors. ${errors.events}`}</ErrorNote>
        )}
        {events && recentErrors.length === 0 ? (
          <p className="border-t border-border py-4 text-[13px] text-muted-foreground">Failed downloads, imports, providers and alerts will be listed here.</p>
        ) : (
          events && (
            <ol className="divide-y divide-border border-y border-border">
              {shown.map((event) => {
                const { label, detail, title } = describeEvent(event)
                return (
                  <li key={event.id} className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-baseline gap-x-3 py-3">
                    <StatusDot tone={eventTone(event)} className="translate-y-px">
                      <span className="sr-only">{event.severity}</span>
                    </StatusDot>
                    <div className="min-w-0">
                      <p className="text-[13.5px] font-medium">
                        {label}
                        {event.source && <span className="font-normal text-faint-foreground"> · {event.source}</span>}
                      </p>
                      {detail && <p className="figures mt-0.5 line-clamp-2 text-[13px] break-words text-muted-foreground" title={title ?? detail}>{detail}</p>}
                    </div>
                    <time dateTime={event.at} title={new Date(event.at).toLocaleString()} className="figures text-xs text-faint-foreground">{formatAge(event.at)}</time>
                  </li>
                )
              })}
            </ol>
          )
        )}
        {recentErrors.length > 8 && (
          <Button variant="ghost" size="sm" className="-ml-3" onClick={() => setExpanded(!expanded)}>
            {expanded ? 'Show fewer' : `Show all ${recentErrors.length}`}
          </Button>
        )}
      </section>

      <p className="text-xs leading-relaxed text-faint-foreground figures">
        Tracking {library.movies} movies, {library.series} series ({library.episodes} episodes) and {library.albums} albums by {library.artists} artists.
        {' '}Failures since setup: {failures.downloadFailures} downloads · {failures.importErrors} imports · {failures.providerFailures} providers.
        {' '}Prometheus metrics at <code className="text-muted-foreground">{status.metricsPath}</code>.
      </p>
    </>
  )
}

function StatusSkeleton() {
  return (
    <div role="status" aria-busy="true" className="flex flex-col gap-10">
      <span className="sr-only">Loading server status</span>
      <div className="grid grid-cols-2 gap-6 sm:grid-cols-3">
        {[0, 1, 2].map((cell) => (
          <div key={cell} className="space-y-2 border-t border-border-strong pt-3">
            <Skeleton className="h-3 w-16" />
            <Skeleton className="h-4 w-24" />
            <Skeleton className="h-3 w-32" />
          </div>
        ))}
      </div>
      <div className="space-y-3">
        <Skeleton className="h-4 w-16" />
        <div className="divide-y divide-border border-y border-border">
          {[0, 1, 2, 3, 4].map((row) => (
            <div key={row} className="flex items-start gap-3 py-3.5">
              <Skeleton className="mt-1 size-2 rounded-full" />
              <div className="flex-1 space-y-2">
                <Skeleton className="h-3.5 w-36" />
                <Skeleton className="h-3 w-56 max-w-full" />
              </div>
              <Skeleton className="h-3 w-12" />
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
