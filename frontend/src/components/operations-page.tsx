import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { RefreshCwIcon } from 'lucide-react'
import { AlertsPanel } from '@/components/operations-alerts-panel'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { PageHeader, SectionHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Tabs, tabPanelProps } from '@/components/ui/tabs'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { cn } from 'cn'
import { operationsApi, ruleTitle, type AlertRule, type AlertSeverity, type OperationEvent, type OperationsStatus } from '@/lib/operations-api'

const severityTones = { info: 'info', warning: 'primary', critical: 'destructive' } as const satisfies Record<AlertSeverity, string>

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

// Alert transitions are logged as "Alert <rule> is firing." or "Alert <rule> firing: <detail>".
function describeEvent(event: OperationEvent) {
  const alert = event.kind === 'alert' && event.message?.match(/^Alert (\S+) (?:is )?(firing|resolved)[.:]?\s*(.*)$/)
  if (alert) return { label: `${ruleTitle(alert[1])} ${alert[2] === 'firing' ? 'started' : 'cleared'}`, detail: alert[3] }
  return { label: eventKindLabels[event.kind] ?? (event.kind ? event.kind.replace(/_/g, ' ') : 'Event'), detail: event.message || event.source || '' }
}

type Snapshot = { status: OperationsStatus; events: OperationEvent[]; alerts: AlertRule[]; at: number }

export function OperationsPage() {
  const { can } = useAuth()
  const [tab, setTab] = useState<'overview' | 'alerts'>('overview')
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [error, setError] = useState('')
  const [refreshing, setRefreshing] = useState(false)

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const [status, events, live] = await Promise.all([operationsApi.status(signal), operationsApi.events(signal), operationsApi.alerts(signal)])
      setSnapshot({ status, events, alerts: live.alerts, at: Date.now() })
      setError('')
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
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
    { id: 'overview' as const, label: 'Overview' },
    ...(can('settings.read') ? [{ id: 'alerts' as const, label: 'Alert rules' }] : []),
  ]

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="System health"
        description={snapshot && <Summary snapshot={snapshot} stale={Boolean(error)} />}
        actions={
          <Button size="sm" variant="outline" disabled={refreshing} onClick={() => void refresh()}>
            {refreshing ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
            Refresh
          </Button>
        }
      />
      {tabs.length > 1 && <Tabs label="System health" items={tabs} value={tab} onChange={setTab} idBase="system" className="-mt-2" />}

      <div {...tabPanelProps('system', 'overview', tab === 'overview')} className="flex flex-col gap-10">
        {error && (
          <ErrorNote onRetry={() => void refresh()}>
            {snapshot ? `Can't reach the server. Showing what it reported at ${time(snapshot.at)}.` : error}
          </ErrorNote>
        )}
        {snapshot ? (
          <div className={cn('flex flex-col gap-10 transition-opacity duration-200', error && 'opacity-60')}>
            <Overview snapshot={snapshot} />
          </div>
        ) : (
          !error && <OverviewSkeleton />
        )}
      </div>
      {tabs.length > 1 && (
        <div {...tabPanelProps('system', 'alerts', tab === 'alerts')}>
          <AlertsPanel />
        </div>
      )}
    </div>
  )
}

function firingAlerts(alerts: AlertRule[]) {
  return alerts.filter((alert) => alert.firing && alert.enabled)
}

function Summary({ snapshot, stale }: { snapshot: Snapshot; stale: boolean }) {
  const firing = firingAlerts(snapshot.alerts).length
  const down = snapshot.status.database !== 'connected'
  const tone = stale || down ? 'destructive' : firing > 0 ? 'primary' : 'success'
  const text = stale ? 'Not responding' : down ? 'Database unavailable' : firing > 0 ? `${firing} ${firing === 1 ? 'alert needs' : 'alerts need'} attention` : 'Everything is running normally'
  return (
    <StatusDot tone={tone} className="text-[13.5px] font-normal text-muted-foreground">
      <span className={cn(tone !== 'success' && 'font-medium text-foreground')}>{text}</span>
      <span className="figures text-faint-foreground">· updated {time(snapshot.at)}</span>
    </StatusDot>
  )
}

function Fact({ label, value, detail, href, tone, children }: { label: string; value: ReactNode; detail?: ReactNode; href?: string; tone?: 'warning' | 'destructive'; children?: ReactNode }) {
  const body = (
    <>
      <dt className="eyebrow">{label}</dt>
      <dd className={cn('mt-1 text-[15px] font-semibold figures', tone === 'warning' && 'text-signal', tone === 'destructive' && 'text-destructive')}>{value}</dd>
      {children}
      {detail && <dd className="mt-1 text-[12.5px] leading-snug text-muted-foreground figures">{detail}</dd>}
    </>
  )
  const classes = 'block min-w-0 border-t border-border-strong pt-3'
  return href ? (
    <a href={href} className={cn(classes, 'rounded-sm transition-colors outline-none hover:border-foreground/40 focus-visible:ring-2 focus-visible:ring-ring')}>
      <dl>{body}</dl>
    </a>
  ) : (
    <dl className={classes}>{body}</dl>
  )
}

function Overview({ snapshot: { status, events, alerts } }: { snapshot: Snapshot }) {
  const [expanded, setExpanded] = useState(false)
  const firing = firingAlerts(alerts)
  const { storage, downloads, torrents, backups, library, failures } = status
  const transfersFailed = downloads.failed + torrents.failed
  const shown = expanded ? events : events.slice(0, 12)

  return (
    <>
      {firing.length > 0 && (
        <List aria-label="Firing alerts">
          {firing.map((alert) => (
            <ListRow
              key={alert.name}
              className="[&_.truncate]:whitespace-normal"
              title={<StatusDot tone={severityTones[alert.severity]} pulse={alert.severity === 'critical'} className="gap-2 text-[13.5px]">{ruleTitle(alert.name)}</StatusDot>}
              subtitle={alert.message}
              trailing={alert.since && <span className="figures text-xs">started {formatAge(alert.since)}</span>}
            />
          ))}
        </List>
      )}

      <div className="grid grid-cols-2 gap-x-6 gap-y-6 lg:grid-cols-4">
        <Fact
          label="Database"
          value={status.database === 'connected' ? 'Connected' : 'Unavailable'}
          tone={status.database === 'connected' ? undefined : 'destructive'}
          detail={`Server started ${formatAge(status.startedAt)}`}
        />
        <Fact
          label="Data volume"
          value={storage.known ? `${formatBytes(storage.freeBytes)} free` : 'Unknown'}
          tone={storage.known && storage.usedPercent > 90 ? 'warning' : undefined}
          detail={storage.known ? `${Math.round(storage.usedPercent)}% of ${formatBytes(storage.totalBytes)} used` : 'Could not be inspected'}
        >
          {storage.known && <ProgressBar value={storage.usedPercent} label="Data volume used" size="sm" tone={storage.usedPercent > 90 ? 'primary' : 'muted'} className="mt-2" />}
        </Fact>
        <Fact
          label="Transfers"
          href="#usenet"
          value={`${downloads.active + torrents.active} active`}
          detail={
            <>
              {[`${downloads.queued + torrents.queued} queued`, torrents.seeding > 0 && `${torrents.seeding} seeding`].filter(Boolean).join(' · ')}
              {transfersFailed > 0 && <span className="text-signal"> · {transfersFailed} failed</span>}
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

      <section aria-labelledby="system-activity" className="space-y-3">
        <SectionHeader title={<span id="system-activity">Activity</span>} />
        {events.length === 0 ? (
          <p className="border-t border-border py-4 text-[13px] text-muted-foreground">Failures, alerts and backups will be listed here as they happen.</p>
        ) : (
          <ol className="divide-y divide-border border-y border-border">
            {shown.map((event) => {
              const { label, detail } = describeEvent(event)
              return (
                <li key={event.id} className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-baseline gap-x-3 py-3">
                  <StatusDot tone={severityTones[event.severity]} className="translate-y-px">
                    <span className="sr-only">{event.severity}</span>
                  </StatusDot>
                  <div className="min-w-0">
                    <p className="text-[13.5px] font-medium">{label}</p>
                    {detail && <p className="mt-0.5 line-clamp-2 text-[13px] break-words text-muted-foreground" title={detail}>{detail}</p>}
                  </div>
                  <time dateTime={event.at} title={new Date(event.at).toLocaleString()} className="figures text-xs text-faint-foreground">{formatAge(event.at)}</time>
                </li>
              )
            })}
          </ol>
        )}
        {events.length > 12 && (
          <Button variant="ghost" size="sm" className="-ml-3" onClick={() => setExpanded(!expanded)}>
            {expanded ? 'Show fewer' : `Show all ${events.length}`}
          </Button>
        )}
      </section>

      <p className="text-xs leading-relaxed text-faint-foreground figures">
        Tracking {library.movies} movies, {library.series} series ({library.episodes} episodes) and {library.albums} albums by {library.artists} artists.
        {' '}Since setup: {failures.downloadFailures} download, {failures.importErrors} import and {failures.providerFailures} provider failures.
        {' '}Prometheus metrics at <code className="text-muted-foreground">{status.metricsPath}</code>.
      </p>
    </>
  )
}

function OverviewSkeleton() {
  return (
    <div role="status" aria-busy="true" className="flex flex-col gap-10">
      <span className="sr-only">Loading server status</span>
      <div className="grid grid-cols-2 gap-6 lg:grid-cols-4">
        {[0, 1, 2, 3].map((cell) => (
          <div key={cell} className="space-y-2 border-t border-border-strong pt-3">
            <Skeleton className="h-3 w-16" />
            <Skeleton className="h-4 w-24" />
            <Skeleton className="h-3 w-32" />
          </div>
        ))}
      </div>
      <div className="space-y-3">
        <Skeleton className="h-4 w-16" />
        {[0, 1, 2, 3, 4].map((row) => <Skeleton key={row} className="h-11 w-full" />)}
      </div>
    </div>
  )
}
