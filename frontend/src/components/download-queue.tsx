import { useState } from 'react'
import type { ComponentProps } from 'react'
import { ArrowRightIcon, DownloadIcon, FileDownIcon, PauseIcon, PlayIcon, RotateCwIcon, XIcon } from 'lucide-react'
import { Badge, StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import type { ProgressBar } from '@/components/ui/progress'
import { QueueHeader, QueueList, QueueRow, QueueSkeleton, ReleaseName, RowButton, RowConfirm, RowError } from '@/components/download-row'
import { formatETA, formatRate } from '@/components/torrents-shared'
import { errorMessage, type Job, type JobStatus, type OutputFile } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'

type Stage = {
  label: string
  badge: ComponentProps<typeof Badge>['variant']
  bar: ComponentProps<typeof ProgressBar>['tone']
}

const stages: Record<JobStatus, Stage> = {
  queued: { label: 'Queued', badge: 'neutral', bar: 'muted' },
  downloading: { label: 'Downloading', badge: 'default', bar: 'primary' },
  verifying: { label: 'Verifying', badge: 'info', bar: 'primary' },
  repairing: { label: 'Repairing', badge: 'warning', bar: 'warning' },
  extracting: { label: 'Extracting', badge: 'info', bar: 'primary' },
  paused: { label: 'Paused', badge: 'warning', bar: 'muted' },
  completed: { label: 'Completed', badge: 'success', bar: 'success' },
  failed: { label: 'Failed', badge: 'destructive', bar: 'destructive' },
  cancelled: { label: 'Cancelled', badge: 'neutral', bar: 'muted' },
}

const processingStages: JobStatus[] = ['verifying', 'repairing', 'extracting']

type RowAction = 'pause' | 'resume' | 'cancel' | 'retry'

type RateTracker = {
  jobs: Job[] | null
  seen: Record<string, { bytes: number; at: number; idle: number }>
  rates: Record<string, number>
}

// The API reports no speed, so derive it from how far bytes moved between server updates.
function trackRates(previous: RateTracker, jobs: Job[] | null): RateTracker {
  const seen: RateTracker['seen'] = {}
  const rates: RateTracker['rates'] = {}
  for (const job of jobs ?? []) {
    const at = Date.parse(job.updatedAt)
    const before = previous.seen[job.id]
    const known = previous.rates[job.id]
    const unchanged = before !== undefined && at === before.at
    const advanced = before !== undefined && at > before.at && job.bytesDone >= before.bytes
    const idle = unchanged ? before.idle + 1 : 0
    seen[job.id] = unchanged ? { ...before, idle } : { bytes: job.bytesDone, at, idle: 0 }
    if (job.status !== 'downloading') continue
    if (advanced) {
      const instant = (job.bytesDone - before.bytes) / ((at - before.at) / 1000)
      rates[job.id] = known === undefined ? instant : known * 0.6 + instant * 0.4
    } else if (known !== undefined && idle < 3) {
      rates[job.id] = known
    }
  }
  return { jobs, seen, rates }
}

function useTransferRates(jobs: Job[] | null) {
  const [tracker, setTracker] = useState<RateTracker>({ jobs: null, seen: {}, rates: {} })
  if (tracker.jobs !== jobs) setTracker(trackRates(tracker, jobs))
  return tracker.rates
}

function jobPercent(job: Job) {
  if (processingStages.includes(job.status)) return null
  if (job.status === 'completed') return 100
  if (job.bytesTotal > 0) return Math.min(100, Math.round((job.bytesDone / job.bytesTotal) * 100))
  if (job.segmentsTotal > 0) return Math.min(100, Math.round((job.segmentsDone / job.segmentsTotal) * 100))
  return 0
}

function jobSize(job: Job) {
  if (job.bytesTotal > 0) {
    return job.bytesDone <= 0 || job.bytesDone >= job.bytesTotal || job.status === 'completed'
      ? formatBytes(job.bytesTotal)
      : `${formatBytes(job.bytesDone)} of ${formatBytes(job.bytesTotal)}`
  }
  return job.bytesDone > 0 ? `${formatBytes(job.bytesDone)} so far` : null
}

function jobNote(job: Job) {
  if (job.status === 'downloading' && job.segmentsTotal > 0) {
    return `${job.segmentsDone.toLocaleString()} of ${job.segmentsTotal.toLocaleString()} segments`
  }
  if (job.status === 'completed') return `Finished ${formatAge(job.updatedAt)}`
  return `Added ${formatAge(job.createdAt)}`
}

function OutputFiles({ files }: { files: OutputFile[] }) {
  return (
    <ul className="flex flex-col gap-1.5">
      {files.map((file) => (
        <li key={`${file.url}-${file.name}`}>
          <a
            href={file.url}
            download={file.name}
            className="inline-flex items-start gap-1.5 rounded-sm text-[13px] text-primary underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none"
          >
            <FileDownIcon aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
            <span className="break-all">{file.name}</span>
            <span className="shrink-0 text-muted-foreground tabular-nums">({formatBytes(file.size)})</span>
          </a>
        </li>
      ))}
    </ul>
  )
}

function count(value: number, noun: string) {
  return `${value.toLocaleString()} ${noun}`
}

export function DownloadQueue({
  jobs,
  error,
  onRetry,
  onPause,
  onResume,
  onCancel,
  onRefresh,
  title = 'Usenet queue',
  description = 'Transfers and processing stages update automatically while downloads are active.',
  limit,
  emptyAction,
}: {
  jobs: Job[] | null
  error: string | null
  onRetry: (job: Job) => Promise<void>
  onPause?: (job: Job) => Promise<void>
  onResume?: (job: Job) => Promise<void>
  onCancel?: (job: Job) => Promise<void>
  onRefresh: () => void
  title?: string
  description?: string
  limit?: number
  emptyAction?: { label: string; href: string }
}) {
  const [pending, setPending] = useState<{ id: string; action: RowAction } | null>(null)
  const [rowError, setRowError] = useState<{ id: string; message: string } | null>(null)
  const [confirmCancelId, setConfirmCancelId] = useState<string | null>(null)
  const { can } = useAuth()
  const canWrite = can(accessPermissions.downloadsWrite)
  const canLibrary = can(accessPermissions.libraryRead)
  const rates = useTransferRates(jobs)

  const run = async (job: Job, action: RowAction, handler: (job: Job) => Promise<void>) => {
    setPending({ id: job.id, action })
    setRowError(null)
    try {
      await handler(job)
      if (action === 'cancel') setConfirmCancelId(null)
    } catch (cause) {
      setRowError({ id: job.id, message: errorMessage(cause) })
    } finally {
      setPending(null)
    }
  }

  const visibleJobs = jobs && limit !== undefined ? jobs.slice(0, limit) : jobs
  const showViewAll = limit !== undefined && jobs !== null && jobs.length > limit
  const compact = limit !== undefined

  const downloading = jobs?.filter((job) => job.status === 'downloading').length ?? 0
  const processing = jobs?.filter((job) => processingStages.includes(job.status)).length ?? 0
  const queued = jobs?.filter((job) => job.status === 'queued').length ?? 0
  const failed = jobs?.filter((job) => job.status === 'failed').length ?? 0
  const totalRate = Object.values(rates).reduce((sum, rate) => sum + rate, 0)
  const busyNow = downloading + processing > 0

  const summary = jobs && jobs.length > 0 && (
    <>
      <StatusDot tone={busyNow ? 'primary' : 'neutral'} pulse={busyNow}>
        {busyNow ? [downloading > 0 && `${downloading} downloading`, processing > 0 && `${processing} processing`].filter(Boolean).join(', ') : 'Idle'}
      </StatusDot>
      {totalRate > 0 && <span className="text-[13px] font-semibold text-foreground">{formatRate(totalRate)}</span>}
      {queued > 0 && <span>{count(queued, 'queued')}</span>}
      {failed > 0 && <StatusDot tone="destructive">{count(failed, 'failed')}</StatusDot>}
    </>
  )

  return (
    <Card className="gap-0 py-0" aria-busy={jobs === null}>
      <QueueHeader
        title={title}
        description={description}
        compact={compact}
        summary={summary}
        actions={
          showViewAll && (
            <Button asChild variant="ghost" size="sm">
              <a href="#usenet" aria-label="View all Usenet downloads">
                View all
                <ArrowRightIcon data-icon="inline-end" />
              </a>
            </Button>
          )
        }
      />

      {error && (
        <div className="px-5 pt-4">
          <ErrorNote onRetry={onRefresh}>
            {jobs === null ? 'Could not load the download queue.' : 'Could not refresh the download queue.'} {error}
          </ErrorNote>
        </div>
      )}

      {jobs === null && !error && (
        <>
          <p role="status" className="sr-only">
            Loading queue…
          </p>
          <QueueSkeleton />
        </>
      )}

      {jobs?.length === 0 && (
        <div className="p-4">
          <EmptyState
            compact={compact}
            icon={DownloadIcon}
            title="Nothing downloading"
            description="Releases you download from a movie, series or album show up here with live progress, then move into your library."
            action={
              emptyAction &&
              canLibrary && (
                <Button asChild size="sm" variant="outline">
                  <a href={emptyAction.href}>{emptyAction.label}</a>
                </Button>
              )
            }
          />
        </div>
      )}

      {visibleJobs && visibleJobs.length > 0 && (
        <QueueList>
          {visibleJobs.map((job) => {
            const stage = stages[job.status]
            const pendingAction = pending?.id === job.id ? pending.action : undefined
            const busy = pendingAction !== undefined
            const active = job.status !== 'completed' && job.status !== 'failed' && job.status !== 'cancelled'
            const canPause = canWrite && onPause !== undefined && active && job.status !== 'paused'
            const canResume = canWrite && onResume !== undefined && job.status === 'paused'
            const canCancel = canWrite && onCancel !== undefined && active
            const canRetry = canWrite && (job.status === 'failed' || job.status === 'cancelled')
            const confirmingCancel = confirmCancelId === job.id
            const rate = rates[job.id]
            const remaining = job.bytesTotal - job.bytesDone

            return (
              <QueueRow
                key={job.id}
                title={<ReleaseName text={job.title} />}
                sub={
                  <>
                    <span>{jobNote(job)}</span>
                    {job.missingSegments > 0 && <span className="text-warning">{count(job.missingSegments, 'missing')}</span>}
                  </>
                }
                status={<Badge variant={stage.badge}>{stage.label}</Badge>}
                progress={{ value: jobPercent(job), label: `${job.title} progress`, tone: stage.bar }}
                speed={rate > 0 ? formatRate(rate) : null}
                eta={rate > 0 && remaining > 0 ? formatETA(remaining / rate) : null}
                size={jobSize(job)}
                actions={
                  <>
                    {canResume && onResume && (
                      <RowButton label="Resume" icon={PlayIcon} busy={pendingAction === 'resume'} disabled={busy} onClick={() => void run(job, 'resume', onResume)} />
                    )}
                    {canPause && onPause && (
                      <RowButton label="Pause" icon={PauseIcon} busy={pendingAction === 'pause'} disabled={busy} onClick={() => void run(job, 'pause', onPause)} />
                    )}
                    {canRetry && (
                      <RowButton label="Retry" icon={RotateCwIcon} busy={pendingAction === 'retry'} disabled={busy} onClick={() => void run(job, 'retry', onRetry)} />
                    )}
                    {canCancel && !confirmingCancel && (
                      <RowButton label="Cancel download" icon={XIcon} destructive busy={pendingAction === 'cancel'} disabled={busy} onClick={() => setConfirmCancelId(job.id)} />
                    )}
                  </>
                }
                notices={
                  <>
                    {job.error && <RowError>{job.error}</RowError>}
                    {rowError?.id === job.id && <RowError>{rowError.message}</RowError>}
                    {confirmingCancel && (
                      <RowConfirm
                        label={`Confirm cancelling ${job.title}`}
                        actions={
                          <>
                            <Button size="sm" variant="destructive" disabled={busy} onClick={() => onCancel && void run(job, 'cancel', onCancel)}>
                              Cancel download
                            </Button>
                            <Button size="sm" variant="ghost" autoFocus disabled={busy} onClick={() => setConfirmCancelId(null)}>
                              Keep downloading
                            </Button>
                          </>
                        }
                      >
                        Cancel this download? The data already downloaded stays in the cache, so a retry can still resume from it.
                      </RowConfirm>
                    )}
                  </>
                }
                details={
                  <>
                    <p className="tabular-nums">
                      {[
                        `${job.segmentsDone.toLocaleString()}/${job.segmentsTotal.toLocaleString()} segments`,
                        job.missingSegments > 0 && `${job.missingSegments.toLocaleString()} missing`,
                        `started ${formatAge(job.createdAt)}`,
                        `updated ${formatAge(job.updatedAt)}`,
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </p>
                    {job.files.length > 0 ? <OutputFiles files={job.files} /> : <p>No files have been written yet.</p>}
                  </>
                }
              />
            )
          })}
        </QueueList>
      )}
    </Card>
  )
}
