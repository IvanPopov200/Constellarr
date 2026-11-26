import { useState } from 'react'
import { FileDownIcon, PauseIcon, PlayIcon, RotateCwIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { toast } from '@/components/ui/toast'
import { QueueSection, QueueSkeleton, ReleaseName, RowAction, StageMeta, TransferRow, type Tone } from '@/components/download-row'
import { formatETA, formatRate, sentence } from '@/components/torrents-shared'
import { isActiveJob, type Job, type JobStatus } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'
import { usePolicy, useRowAction } from '@/lib/use-downloads'

const stages: Record<JobStatus, { label: string; tone: Tone }> = {
  queued: { label: 'Queued', tone: 'muted' },
  downloading: { label: 'Downloading', tone: 'live' },
  verifying: { label: 'Verifying', tone: 'live' },
  repairing: { label: 'Repairing', tone: 'live' },
  extracting: { label: 'Extracting', tone: 'live' },
  paused: { label: 'Paused', tone: 'muted' },
  completed: { label: 'Finished', tone: 'muted' },
  failed: { label: 'Failed', tone: 'danger' },
  cancelled: { label: 'Cancelled', tone: 'quiet' },
}

const processing: JobStatus[] = ['verifying', 'repairing', 'extracting']
const historyPage = 10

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
  if (job.status === 'completed') return 100
  if (job.bytesTotal > 0) return Math.min(100, Math.floor((job.bytesDone / job.bytesTotal) * 100))
  if (job.segmentsTotal > 0) return Math.min(100, Math.floor((job.segmentsDone / job.segmentsTotal) * 100))
  return 0
}

function UsenetRow({ job, rate, held, canWrite, actions }: { job: Job; rate?: number; held: boolean; canWrite: boolean; actions: Pick<Props, 'onRetry' | 'onPause' | 'onResume' | 'onCancel'> }) {
  const [pending, run] = useRowAction()
  const active = isActiveJob(job)
  const working = processing.includes(job.status)
  const percent = jobPercent(job)
  const remaining = job.bytesTotal - job.bytesDone
  const waiting = held && (job.status === 'queued' || job.status === 'downloading')
  const stage = waiting ? { label: 'Held', tone: 'muted' as const } : stages[job.status]
  const size = job.bytesTotal > 0 ? formatBytes(job.bytesTotal) : null

  const parts =
    job.status === 'downloading' && !waiting
      ? [`${percent}%`, !!rate && formatRate(rate), !!rate && remaining > 0 && `${formatETA(remaining / rate)} left`, job.missingSegments > 0 && `${job.missingSegments.toLocaleString()} missing`]
      : working
        ? [job.missingSegments > 0 && `${job.missingSegments.toLocaleString()} missing segments`]
        : waiting
          ? ['downloads are paused']
          : job.status === 'paused'
            ? [`${percent}%`, job.pauseReason === 'manual' && 'by you']
            : active
              ? [`added ${formatAge(job.createdAt)}`]
              : [formatAge(job.updatedAt), job.files.length > 0 && `${job.files.length} ${job.files.length === 1 ? 'file' : 'files'}`]

  return (
    <TransferRow
      label={job.title}
      title={<ReleaseName text={job.title} />}
      meta={<StageMeta stage={stage.label} tone={stage.tone} parts={parts} />}
      figure={job.status === 'downloading' || job.status === 'paused' ? job.bytesTotal > 0 && `${formatBytes(job.bytesDone)} of ${size}` : size}
      progress={active && (working || job.status === 'downloading' || percent > 0) ? { value: working ? null : percent, tone: stage.tone === 'live' ? 'primary' : 'muted' } : undefined}
      notice={job.error && sentence(job.error)}
      actions={
        canWrite && (
          <>
            {job.status === 'paused' && actions.onResume && (
              <RowAction label="Resume" icon={PlayIcon} busy={pending === 'resume'} onClick={() => void run('resume', () => actions.onResume!(job))} />
            )}
            {active && job.status !== 'paused' && actions.onPause && (
              <RowAction label="Pause" icon={PauseIcon} busy={pending === 'pause'} onClick={() => void run('pause', () => actions.onPause!(job))} />
            )}
            {active && actions.onCancel && (
              <ConfirmDialog
                trigger={<RowAction label="Cancel download" icon={XIcon} tone="destructive" disabled={pending !== null} />}
                title="Cancel this download?"
                description="What has downloaded so far is kept, so a retry picks up where it stopped."
                confirmLabel="Cancel download"
                onConfirm={async () => {
                  await actions.onCancel!(job)
                  toast('Download cancelled')
                }}
              />
            )}
            {(job.status === 'failed' || job.status === 'cancelled') && (
              <RowAction label="Retry" icon={RotateCwIcon} busy={pending === 'retry'} onClick={() => void run('retry', () => actions.onRetry(job), 'Download queued again')} />
            )}
          </>
        )
      }
      details={
        <div className="space-y-2.5">
          <p className="figures">
            {[
              `${job.segmentsDone.toLocaleString()} of ${job.segmentsTotal.toLocaleString()} segments`,
              job.missingSegments > 0 && `${job.missingSegments.toLocaleString()} missing`,
              `added ${formatAge(job.createdAt)}`,
            ]
              .filter(Boolean)
              .join(' · ')}
          </p>
          {job.files.length > 0 && (
            <ul className="space-y-1">
              {job.files.map((file) => (
                <li key={`${file.url}-${file.name}`}>
                  <a
                    href={file.url}
                    download={file.name}
                    className="inline-flex max-w-full items-start gap-2 rounded-sm text-foreground/90 transition-colors outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <FileDownIcon aria-hidden="true" className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
                    <span className="min-w-0 break-all">{file.name}</span>
                    <span className="figures shrink-0 text-muted-foreground">{formatBytes(file.size)}</span>
                  </a>
                </li>
              ))}
            </ul>
          )}
        </div>
      }
    />
  )
}

type Props = {
  jobs: Job[] | null
  error: string | null
  onRetry: (job: Job) => Promise<void>
  onPause?: (job: Job) => Promise<void>
  onResume?: (job: Job) => Promise<void>
  onCancel?: (job: Job) => Promise<void>
  onRefresh: () => void
  limit?: number
  emptyAction?: { label: string; href: string }
  // Accepted for the Home page's embed; the surrounding section already names the list.
  title?: string
  description?: string
}

export function DownloadQueue({ jobs, error, onRetry, onPause, onResume, onCancel, onRefresh, limit, emptyAction }: Props) {
  const [historyShown, setHistoryShown] = useState(historyPage)
  const { can } = useAuth()
  const canWrite = can(accessPermissions.downloadsWrite)
  const rates = useTransferRates(jobs)
  const held = usePolicy().snapshot?.effective.paused ?? false
  const actions = { onRetry, onPause, onResume, onCancel }
  const row = (job: Job) => <UsenetRow key={job.id} job={job} rate={rates[job.id]} held={held} canWrite={canWrite} actions={actions} />

  if (error && jobs === null) return <ErrorNote onRetry={onRefresh}>Could not load downloads. {error}</ErrorNote>
  if (jobs === null) return <QueueSkeleton rows={limit ?? 4} />
  if (jobs.length === 0) {
    return (
      <EmptyState
        compact={limit !== undefined}
        title="Nothing downloading"
        description="Releases you grab for a movie, series or album appear here with live progress."
        action={
          emptyAction &&
          can(accessPermissions.libraryRead) && (
            <Button asChild size="sm" variant="outline">
              <a href={emptyAction.href}>{emptyAction.label}</a>
            </Button>
          )
        }
      />
    )
  }

  const refreshError = error && <ErrorNote onRetry={onRefresh}>Could not refresh downloads. {error}</ErrorNote>
  if (limit !== undefined) {
    return (
      <div className="space-y-3">
        {refreshError}
        <ul className="divide-y divide-border">{jobs.slice(0, limit).map(row)}</ul>
      </div>
    )
  }

  const active = jobs.filter(isActiveJob)
  const finished = jobs.filter((job) => !isActiveJob(job))
  const totalRate = Object.values(rates).reduce((sum, rate) => sum + rate, 0)

  return (
    <div className="flex flex-col gap-8">
      {refreshError}
      <QueueSection title="Active" count={active.length} aside={totalRate > 0 && <span className="figures font-medium text-foreground">{formatRate(totalRate)}</span>}>
        {active.length > 0 ? active.map(row) : <li className="py-4 text-[13px] text-muted-foreground">Nothing is downloading right now.</li>}
      </QueueSection>
      {finished.length > 0 && (
        // The server returns the 50 newest jobs, so a full page means older history is not shown.
        <QueueSection title="Finished" count={finished.length} aside={jobs.length >= 50 && 'Latest 50 downloads'}>
          {finished.slice(0, historyShown).map(row)}
          {finished.length > historyShown && (
            <li className="pt-2">
              <Button variant="ghost" size="sm" className="-ml-3" onClick={() => setHistoryShown(finished.length)}>
                Show {finished.length - historyShown} more
              </Button>
            </li>
          )}
        </QueueSection>
      )}
    </div>
  )
}
