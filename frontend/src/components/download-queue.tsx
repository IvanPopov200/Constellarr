import { useState } from 'react'
import { FileDownIcon, PauseIcon, PlayIcon, RotateCwIcon, SearchIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { toast } from '@/components/ui/toast'
import { CopyButton, QueueSection, QueueSkeleton, QueueSkeletonRows, ReleaseName, RowAction, SelectionBar, StageMeta, TransferRow, type Tick, type Tone } from '@/components/download-row'
import { DownloadActions } from '@/components/download-controls'
import { pluralize } from '@/components/movies-model'
import { failureText, formatETA, formatRate } from '@/components/torrents-shared'
import { formatEpisodeCode } from '@/components/tv-shared'
import { Poster } from '@/components/ui/poster'
import { api, downloadPage, errorMessage, isActiveJob, isImportingJob, stepLabels, type Job, type JobLink, type JobStatus } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'
import { jobLinkHref, jobReleasesHref } from '@/lib/navigation'
import { moveInQueue } from '@/lib/queue-order'
import { forEachRow, holdFocus, usePolicy, useRowAction, useSelection } from '@/lib/use-downloads'

const stages: Record<JobStatus, { label: string; tone: Tone }> = {
  queued: { label: 'Queued', tone: 'muted' },
  downloading: { label: 'Downloading', tone: 'live' },
  verifying: { label: stepLabels.verifying, tone: 'live' },
  repairing: { label: stepLabels.repairing, tone: 'live' },
  extracting: { label: stepLabels.extracting, tone: 'live' },
  paused: { label: 'Paused', tone: 'muted' },
  completed: { label: 'Finished', tone: 'muted' },
  failed: { label: 'Failed', tone: 'danger' },
  cancelled: { label: 'Cancelled', tone: 'quiet' },
}

const processing: JobStatus[] = ['verifying', 'repairing', 'extracting']
const historyPage = 10

function jobPercent(job: Job) {
  if (job.status === 'completed') return 100
  if (job.bytesTotal > 0) return Math.min(100, Math.floor((job.bytesDone / job.bytesTotal) * 100))
  if (job.segmentsTotal > 0) return Math.min(100, Math.floor((job.segmentsDone / job.segmentsTotal) * 100))
  return 0
}

// The item a job is for: a title with its episode codes or artist, and where it lives in the library.
function linkLabel(link: JobLink) {
  if (link.mediaType === 'music') return link.artist ? `${link.artist} – ${link.title}` : link.title
  const episodes = link.episodes ?? []
  if (link.mediaType === 'movie' || episodes.length === 0) return link.title
  const [first, last] = [episodes[0], episodes[episodes.length - 1]]
  const code =
    episodes.length === 1
      ? formatEpisodeCode(first.season, first.episode)
      : first.season === last.season && last.episode - first.episode === episodes.length - 1
        ? `${formatEpisodeCode(first.season, first.episode)}–E${String(last.episode).padStart(2, '0')}`
        : `${episodes.length} episodes`
  return `${link.title} · ${code}`
}

function UsenetRow({ job, held, canWrite, inHistory, selection, actions }: { job: Job; held: string; canWrite: boolean; inHistory?: boolean; selection?: Tick; actions: Pick<Props, 'onRetry' | 'onPause' | 'onResume' | 'onCancel' | 'onReject'> }) {
  const [pending, run] = useRowAction(job.id)
  const [blocklist, setBlocklist] = useState(false)
  const active = isActiveJob(job)
  const importing = isImportingJob(job)
  // A step has its own bar: the transfer's percentage would sit still while it runs.
  const working = processing.includes(job.status) || importing || (job.status === 'downloading' && !!job.step)
  const stepPercent = job.stepPercent ?? null
  const percent = jobPercent(job)
  const remaining = job.bytesTotal - job.bytesDone
  const rate = job.bytesPerSecond > 0 ? job.bytesPerSecond : 0
  const eta = rate > 0 && remaining > 0 ? formatETA(remaining / rate) : '—'
  const waiting = held !== '' && (job.status === 'queued' || (job.status === 'downloading' && !working))
  // A queued job carries an error only while the news servers keep it from downloading.
  const stalled = job.status === 'queued' && !!job.error
  const stage = waiting
    ? { label: 'Held', tone: 'muted' as const }
    : stalled
      ? { label: 'Waiting', tone: 'muted' as const }
      : job.replaced
        ? { label: 'Failed', tone: 'quiet' as const }
        : working
          ? { label: stepLabels[importing ? 'importing' : job.step || job.status], tone: 'live' as const }
          : job.status === 'completed' && job.link?.import === 'failed'
            ? { label: 'Failed', tone: 'danger' as const }
            : stages[job.status]
  const size = job.bytesTotal > 0 ? formatBytes(job.bytesTotal) : null
  const notice = job.error ? failureText(job.error) : job.status === 'completed' && job.link?.import === 'failed' ? 'The library could not import this download.' : null
  const failed = job.status === 'failed' && !job.replaced

  const parts =
    job.status === 'downloading' && !waiting && !working
      ? [`${percent}%`, rate > 0 && formatRate(rate), eta !== '—' && `${eta} left`, job.missingSegments > 0 && `${job.missingSegments.toLocaleString()} missing`]
      : working
        ? [stepPercent !== null && `${stepPercent}%`, !importing && job.status !== 'extracting' && job.missingSegments > 0 && `${job.missingSegments.toLocaleString()} missing segments`]
        : waiting
          ? [held]
          : job.status === 'paused'
            ? [`${percent}%`, job.pauseReason === 'manual' && 'by you']
            : stalled
              ? ['retries by itself']
              : active
                ? [`added ${formatAge(job.createdAt)}`]
                : [formatAge(job.updatedAt), job.replaced && 'a newer download replaced it', !!job.files?.length && `${job.files.length} ${job.files.length === 1 ? 'file' : 'files'}`]

  const link = job.link
  return (
    <TransferRow
      id={job.id}
      selection={selection}
      label={link ? linkLabel(link) : job.title}
      title={link ? linkLabel(link) : <ReleaseName text={job.title} />}
      subtitle={link && job.title}
      poster={
        link && (
          <a href={jobLinkHref(link)} aria-label={`Open ${link.title}`} className="block rounded-[4px] outline-none focus-visible:ring-2 focus-visible:ring-ring">
            <Poster src={link.poster} title={link.title} kind={link.mediaType} width={32} className={`w-8 rounded-[4px] ring-1 ring-foreground/[0.06] ${link.mediaType === 'music' ? 'aspect-square' : 'aspect-[2/3]'}`} />
          </a>
        )
      }
      meta={<StageMeta stage={inHistory && job.status === 'completed' && !importing && job.link?.import !== 'failed' ? undefined : stage.label} tone={stage.tone} parts={parts} />}
      figure={
        ((job.status === 'downloading' && !working) || job.status === 'paused') && size ? (
          <>
            <span className="max-sm:hidden">{formatBytes(job.bytesDone)} of </span>
            {size}
          </>
        ) : (
          size
        )
      }
      progress={working || (active && (job.status === 'downloading' || percent > 0)) ? { value: working ? stepPercent : percent, tone: stage.tone === 'live' ? 'primary' : 'muted' } : undefined}
      notice={notice}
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
                trigger={<RowAction label="Cancel download" icon={XIcon} tone="destructive" disabled={pending !== null} onClick={() => setBlocklist(false)} />}
                title="Cancel this download?"
                description={
                  <>
                    What has downloaded so far is kept, so a retry picks up where it stopped.
                    {link && actions.onReject && (
                      <label className="mt-4 flex cursor-pointer items-center gap-2.5 text-foreground">
                        <CheckboxInput checked={blocklist} onChange={(event) => setBlocklist(event.target.checked)} />
                        Blocklist this release (automatic downloads will try another)
                      </label>
                    )}
                  </>
                }
                confirmLabel={blocklist ? 'Cancel and blocklist' : 'Cancel download'}
                onConfirm={async () => {
                  const restore = holdFocus(job.id)
                  if (blocklist && actions.onReject) {
                    await actions.onReject(job)
                    toast('Release rejected and blocklisted')
                  } else {
                    await actions.onCancel!(job)
                    toast('Download cancelled')
                  }
                  restore()
                }}
              />
            )}
            {failed && link && (
              <Button asChild size="icon-sm" variant="ghost" className="pointer-coarse:size-11">
                <a href={jobReleasesHref(link)} aria-label={`Choose another release for ${linkLabel(link)}`} title="Choose another release">
                  <SearchIcon aria-hidden="true" />
                </a>
              </Button>
            )}
            {(failed || job.status === 'cancelled') && (
              <RowAction label="Retry" icon={RotateCwIcon} busy={pending === 'retry'} onClick={() => void run('retry', () => actions.onRetry(job), 'Download queued again')} />
            )}
            {failed && actions.onCancel && (
              <RowAction label="Dismiss failure" icon={XIcon} busy={pending === 'dismiss'} onClick={() => void run('dismiss', () => actions.onCancel!(job), 'Failure dismissed')} />
            )}
          </>
        )
      }
      details={
        <div className="space-y-2.5">
          <div className="flex items-start justify-between gap-3">
            <p className="figures">
              {[
                `${job.segmentsDone.toLocaleString()} of ${job.segmentsTotal.toLocaleString()} segments`,
                job.missingSegments > 0 && `${job.missingSegments.toLocaleString()} missing`,
                `added ${formatAge(job.createdAt)}`,
              ]
                .filter(Boolean)
                .join(' · ')}
            </p>
            <CopyButton value={job.title} label="Copy name" showLabel />
          </div>
          {!!job.files?.length && (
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
  onReject?: (job: Job) => Promise<void>
  onReorder?: (ids: string[]) => Promise<void>
  onRefresh: () => void
  limit?: number
  emptyAction?: { label: string; href: string }
  // Accepted for the Home page's embed; the surrounding section already names the list.
  title?: string
  description?: string
}

export function DownloadQueue({ jobs, error, onRetry, onPause, onResume, onCancel, onReject, onReorder, onRefresh, limit, emptyAction }: Props) {
  const [historyShown, setHistoryShown] = useState(historyPage)
  // Finished jobs past the first page, fetched on request; null until a fetch says whether more exist.
  const [older, setOlder] = useState<Job[]>([])
  const [moreOlder, setMoreOlder] = useState<boolean | null>(null)
  const [loadingOlder, setLoadingOlder] = useState(false)
  const [previous, setPrevious] = useState(jobs)
  if (previous !== jobs) {
    setPrevious(jobs)
    // Once older pages are shown, finished jobs that slide off the first page join them so no gap opens between the two.
    const slid = (previous ?? []).filter((job) => !isActiveJob(job) && !jobs?.some((current) => current.id === job.id))
    if (older.length > 0 && slid.length > 0) setOlder([...slid, ...older])
  }
  const { can } = useAuth()
  const canWrite = can(accessPermissions.downloadsWrite)
  const effective = usePolicy().snapshot?.effective
  const held = !effective?.paused ? '' : effective.held ? 'waiting for disk space' : 'downloads are paused'
  const actions = { onRetry, onPause, onResume, onCancel, onReject }
  const usenet = jobs ?? []
  const active = [...usenet.filter(isImportingJob), ...usenet.filter(isActiveJob)]
  const recent = usenet.filter((job) => !isActiveJob(job))
  // A pinned older failure on the first page takes its date-order place once older pages load.
  const finished = [...recent, ...older.filter((job) => !usenet.some((current) => current.id === job.id))].filter((job) => !isImportingJob(job)).sort((a, b) => Date.parse(b.finishedAt ?? '') - Date.parse(a.finishedAt ?? '') || b.id.localeCompare(a.id))
  const shown = finished.slice(0, historyShown)
  const selection = useSelection([...active, ...shown])
  // The Home embed only lists downloads; ticking rows belongs to the full queue.
  const selectable = canWrite && limit === undefined
  const ticks = (rows: Job[]) => (selectable && rows.length > 0 ? { checked: rows.every(selection.has), onChange: (on: boolean) => selection.set(rows, on) } : undefined)
  const row = (job: Job, inHistory?: boolean) => <UsenetRow key={job.id} job={job} held={held} canWrite={canWrite} inHistory={inHistory} selection={ticks([job])} actions={actions} />

  const emptyLink = emptyAction && can(accessPermissions.libraryRead) && (
    <Button asChild size="sm" variant="outline">
      <a href={emptyAction.href}>{emptyAction.label}</a>
    </Button>
  )
  const refreshError = error && <ErrorNote onRetry={onRefresh}>Could not {jobs ? 'refresh' : 'load'} downloads. {error}</ErrorNote>

  if (limit !== undefined) {
    if (jobs === null) return refreshError || <QueueSkeleton rows={limit} />
    if (jobs.length === 0) return <EmptyState compact title="Nothing downloading" description="Releases you grab for a movie, series or album appear here with live progress." action={emptyLink} />
    return (
      <div className="space-y-3">
        {refreshError}
        <ul className="divide-y divide-border">{jobs.slice(0, limit).map((job) => row(job))}</ul>
      </div>
    )
  }

  const hasOlder = moreOlder ?? recent.length >= downloadPage
  const loadOlder = async () => {
    // The next page starts after the oldest job of the first page's finished history; older failures ride along on that page.
    const cursor = older.at(-1) ?? recent[Math.min(recent.length, downloadPage) - 1]
    setLoadingOlder(true)
    try {
      const page = await api.listDownloads(undefined, cursor.id)
      setOlder((current) => [...current, ...page])
      setMoreOlder(page.length >= downloadPage)
      setHistoryShown(finished.length + page.length)
    } catch (cause) {
      toast(`Could not load older downloads. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setLoadingOlder(false)
    }
  }
  const totalRate = usenet.reduce((sum, job) => sum + (job.bytesPerSecond > 0 ? job.bytesPerSecond : 0), 0)
  const picked = selection.selected
  const queued = picked.filter(isActiveJob)
  const pausable = queued.filter((job) => job.status !== 'paused')
  const paused = queued.filter((job) => job.status === 'paused')
  const stopped = picked.filter((job) => job.status === 'cancelled' || (job.status === 'failed' && !job.replaced))
  // Each bulk action runs on the ticked rows it applies to, then lets go of the selection.
  const bulk = (label: string, icon: typeof PauseIcon, rows: Job[], call: ((job: Job) => Promise<void>) | undefined, done: string) => ({
    label,
    icon,
    rows: call ? rows.length : 0,
    run: () => forEachRow(rows, call!, `${done} ${pluralize(rows.length, 'download')}`).then(selection.clear),
  })

  return (
    <div className="flex flex-col gap-8">
      {jobs && refreshError}
      <QueueSection
        title="Queue"
        count={jobs ? active.length : undefined}
        selection={ticks(active)}
        aside={
          <>
            {totalRate > 0 && <span className="figures font-medium text-foreground max-sm:hidden">{formatRate(totalRate)}</span>}
            <DownloadActions />
          </>
        }
      >
        {jobs === null ? (
          refreshError ? <li className="py-4">{refreshError}</li> : <QueueSkeletonRows rows={4} />
        ) : active.length > 0 ? (
          active.map((job) => row(job))
        ) : (
          <li className="flex min-h-14 flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3 text-[13.5px] text-muted-foreground">
            {usenet.length === 0 ? 'Nothing downloading. Releases you grab appear here with live progress.' : 'Nothing is downloading right now.'}
            {usenet.length === 0 && emptyLink}
          </li>
        )}
      </QueueSection>
      {finished.length > 0 && (
        <QueueSection title="Finished" count={hasOlder ? undefined : finished.length} selection={ticks(shown)}>
          {shown.map((job) => row(job, true))}
          {(finished.length > historyShown || hasOlder) && (
            <li className="pt-2">
              {finished.length > historyShown ? (
                <Button variant="ghost" size="sm" className="-ml-3" onClick={() => setHistoryShown(finished.length)}>
                  Show {finished.length - historyShown} more
                </Button>
              ) : (
                <Button variant="ghost" size="sm" className="-ml-3" busy={loadingOlder} onClick={() => void loadOlder()}>
                  Show older downloads
                </Button>
              )}
            </li>
          )}
        </QueueSection>
      )}
      {selectable && (
        <SelectionBar
          count={picked.length}
          onClear={selection.clear}
          onMove={onReorder && queued.length > 0 ? (to) => onReorder(moveInQueue(active.filter(isActiveJob).map((job) => job.id), new Set(queued.map((job) => job.id)), to)) : undefined}
          actions={[
            bulk('Resume', PlayIcon, paused, onResume, 'Resumed'),
            bulk('Pause', PauseIcon, pausable, onPause, 'Paused'),
            bulk('Retry', RotateCwIcon, stopped, onRetry, 'Retrying'),
            {
              ...bulk('Cancel downloads', XIcon, queued, onCancel, 'Cancelled'),
              confirm: { title: `Cancel ${pluralize(queued.length, 'download')}?`, description: 'What has downloaded so far is kept, so a retry picks up where it stopped.' },
            },
          ]}
        />
      )}
    </div>
  )
}
