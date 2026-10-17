import { useCallback, useEffect, useState } from 'react'
import { ActivityIcon, AlertTriangleIcon, BellRingIcon, DatabaseIcon, GaugeIcon, HardDriveIcon, RefreshCwIcon } from 'lucide-react'
import { AlertsPanel } from '@/components/operations-alerts-panel'
import { CardHeading } from '@/components/settings-shared'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { PageHeader, StatTile } from '@/components/ui/page'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { cn } from 'cn'
import { operationsApi, type AlertSeverity, type OperationEvent, type OperationsStatus } from '@/lib/operations-api'
import { routeIcons } from '@/lib/route-icons'

const severityDots: Record<AlertSeverity, string> = {
  info: 'bg-info',
  warning: 'bg-warning',
  critical: 'bg-destructive',
}

const severityBadges = { info: 'info', warning: 'warning', critical: 'destructive' } as const

const eventKindLabels: Record<string, string> = {
  download_failed: 'Download failed',
  import_error: 'Import failed',
  provider_failure: 'Provider failed',
  backup: 'Backup',
  backup_failed: 'Backup failed',
  restore: 'Restore',
  alert: 'Alert',
  notification_failed: 'Notification failed',
}

function eventKindLabel(kind: string) {
  return eventKindLabels[kind] ?? (kind ? kind.replace(/_/g, ' ') : 'Event')
}

function Figures({ items }: { items: { label: string; value: number; warn?: boolean }[] }) {
  return (
    <dl className="grid grid-cols-3 gap-4">
      {items.map(({ label, value, warn }) => (
        <div key={label}>
          <dd className={cn('font-heading text-xl font-bold tabular-nums', warn && value > 0 && 'text-warning')}>{value}</dd>
          <dt className="text-xs text-muted-foreground">{label}</dt>
        </div>
      ))}
    </dl>
  )
}

export function OperationsPage() {
  const [status, setStatus] = useState<OperationsStatus | null>(null)
  const [events, setEvents] = useState<OperationEvent[]>([])
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)

  const load = useCallback(async (signal?: AbortSignal) => {
    const [current, recent] = await Promise.all([operationsApi.status(signal), operationsApi.events(signal)])
    if (signal?.aborted) return
    setStatus(current)
    setEvents(recent)
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([operationsApi.status(controller.signal), operationsApi.events(controller.signal)])
      .then(([current, recent]) => {
        if (controller.signal.aborted) return
        setStatus(current)
        setEvents(recent)
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    const timer = window.setInterval(() => {
      load()
        .then(() => setError(''))
        .catch(() => undefined)
    }, 15000)
    return () => {
      window.clearInterval(timer)
      controller.abort()
    }
  }, [load])

  async function refresh() {
    setRefreshing(true)
    setError('')
    try {
      await load()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setRefreshing(false)
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Maintenance"
        icon={routeIcons.system}
        title="System health"
        description="Check server health, recent activity, and anything that needs attention."
        actions={
          <Button size="sm" variant="outline" disabled={refreshing} onClick={() => void refresh()}>
            {refreshing ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
            Refresh
          </Button>
        }
      />

      {error && <ErrorNote onRetry={() => void refresh()}>{error}</ErrorNote>}
      {loading && !status && (
        <div aria-busy="true" role="status" className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
          <span className="sr-only">Loading server status…</span>
          {[0, 1, 2, 3].map((tile) => <Skeleton key={tile} className="h-28 rounded-xl" />)}
        </div>
      )}

      {status && (
        <>
          <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
            <StatTile
              label="Database"
              icon={DatabaseIcon}
              value={status.database === 'connected' ? 'Connected' : 'Unavailable'}
              tone={status.database === 'connected' ? 'success' : 'destructive'}
              detail="Pool health checked every 15 seconds"
            />
            <StatTile
              label="Data volume"
              icon={HardDriveIcon}
              value={status.storage.known ? `${formatBytes(status.storage.freeBytes)} free` : 'Unknown'}
              tone={!status.storage.known ? 'default' : status.storage.usedPercent > 90 ? 'warning' : 'success'}
              detail={
                status.storage.known
                  ? `${status.storage.usedPercent}% of ${formatBytes(status.storage.totalBytes)} used`
                  : 'Storage could not be inspected'
              }
            />
            <StatTile
              label="Queues"
              icon={ActivityIcon}
              value={`${status.downloads.active + status.torrents.active} active`}
              tone={status.downloads.failed + status.torrents.failed > 0 ? 'warning' : 'default'}
              detail={`Usenet ${status.downloads.queued} queued · torrents ${status.torrents.queued} queued · ${status.torrents.seeding} seeding`}
            />
            <StatTile
              label="Alerts"
              icon={BellRingIcon}
              value={status.alerts.firing > 0 ? `${status.alerts.firing} firing` : 'All clear'}
              tone={status.alerts.firing > 0 ? 'destructive' : 'success'}
              detail={`${status.alerts.total} rules configured`}
            />
          </div>

          <div className="grid gap-4 md:grid-cols-2">
            <Card>
              <CardHeading icon={GaugeIcon} title="Library" description="What Constellarr is currently tracking." />
              <CardContent className="gap-5">
                <Figures
                  items={[
                    { label: 'Movies', value: status.library.movies },
                    { label: 'Series', value: status.library.series },
                    { label: 'Episodes', value: status.library.episodes },
                    { label: 'Artists', value: status.library.artists },
                    { label: 'Albums', value: status.library.albums },
                    { label: 'Tracks', value: status.library.tracks },
                  ]}
                />
                <p className="text-xs leading-relaxed text-muted-foreground">
                  Prometheus metrics: <code>{status.metricsPath}</code>. Labels exclude titles, paths, and user names.
                </p>
              </CardContent>
            </Card>
            <Card>
              <CardHeading icon={AlertTriangleIcon} title="Recorded failures" description="Since this database was created." />
              <CardContent className="gap-5">
                <Figures
                  items={[
                    { label: 'Downloads', value: status.failures.downloadFailures, warn: true },
                    { label: 'Imports', value: status.failures.importErrors, warn: true },
                    { label: 'Providers', value: status.failures.providerFailures, warn: true },
                  ]}
                />
                <p className="text-xs leading-relaxed text-muted-foreground">Identical failures are stored once, so a repeating problem counts as one.</p>
              </CardContent>
            </Card>
          </div>
        </>
      )}

      <Card>
        <CardHeading icon={ActivityIcon} title="Recent events" description="Download, import, provider, alert, and backup activity recorded by the server." />
        <CardContent>
          {events.length === 0 && (
            <EmptyState compact icon={ActivityIcon} title="No events yet" description="Downloads, imports, provider errors, alerts, and backups will appear here." />
          )}
          {events.length > 0 && (
            <ol className="ml-[5px] border-l border-border-strong">
              {events.slice(0, 20).map((event) => (
                <li key={event.id} className="relative pb-4 pl-6 last:pb-0">
                  <span aria-hidden="true" className={cn('absolute top-1 -left-[5.5px] size-2.5 rounded-full ring-4 ring-card', severityDots[event.severity])} />
                  <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                    <Badge variant={severityBadges[event.severity]}>{eventKindLabel(event.kind)}</Badge>
                    <time dateTime={event.at} title={event.at} className="text-xs text-muted-foreground">{formatAge(event.at)}</time>
                  </div>
                  <p className="mt-1 text-[13px] leading-relaxed break-words text-foreground/85">
                    {event.message || event.source || 'No details recorded'}
                  </p>
                </li>
              ))}
            </ol>
          )}
          {events.length > 20 && <p className="text-xs text-muted-foreground">Showing the latest 20 events.</p>}
        </CardContent>
      </Card>

      <AlertsPanel />
    </div>
  )
}
