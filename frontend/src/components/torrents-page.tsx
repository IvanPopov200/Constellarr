import { useCallback, useState, useSyncExternalStore } from 'react'
import { PauseIcon, PlayIcon, PlusIcon, RotateCwIcon, Trash2Icon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Callout, EmptyState, ErrorNote } from '@/components/ui/feedback'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { isActiveTorrent, patchTorrent, torrentsApi, torrentTopics, type TorrentJob } from '@/lib/torrents-api'
import { moveInQueue, withPositions, type QueueMove } from '@/lib/queue-order'
import { forEachRow, holdFocus, queueOrder, usePoll, useProgress, useSelection } from '@/lib/use-downloads'
import { QueueSection, QueueSkeletonRows, SelectionBar } from '@/components/download-row'
import { DownloadActions } from '@/components/download-controls'
import { pluralize } from '@/components/movies-model'
import { formatRate, isFinishedTorrent } from '@/components/torrents-shared'
import { TorrentQueueRow } from '@/components/torrents-queue-row'
import { TorrentDetailDialog } from '@/components/torrents-detail'
import { AddTorrentDialog } from '@/components/torrents-add'
import { TorrentSearch } from '@/components/torrents-search'
import { TorrentSettingsCard } from '@/components/torrents-settings'

type View = 'transfers' | 'search' | 'settings'

// The section lives in the hash (#torrents?view=search) so reloads and links land on it.
function readView(): View {
  const view = new URLSearchParams(window.location.hash.split('?')[1]).get('view')
  return view === 'search' || view === 'settings' ? view : 'transfers'
}

function subscribeToHash(listener: () => void) {
  window.addEventListener('hashchange', listener)
  return () => window.removeEventListener('hashchange', listener)
}

const sortTorrents = (jobs: TorrentJob[]) =>
  jobs
    .map((job) => ({ job, createdAt: job.addedAt, updatedAt: job.completedAt ?? job.updatedAt, done: isFinishedTorrent(job), position: job.queuePosition }))
    .sort(queueOrder)
    .map((entry) => entry.job)

export function TorrentsPage() {
  const { can } = useAuth()
  const canReadQueue = can(accessPermissions.downloadsRead)
  const canWriteQueue = can(accessPermissions.downloadsWrite)
  const canReadSettings = can(accessPermissions.settingsRead)
  const canWriteSettings = can(accessPermissions.settingsWrite)

  const requested = useSyncExternalStore(subscribeToHash, readView)
  const [adding, setAdding] = useState(false)
  const [detailId, setDetailId] = useState<string | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)

  const queue = usePoll(async (signal) => sortTorrents(await torrentsApi.list(signal)), (jobs) => (jobs.some(isActiveTorrent) ? 1500 : 5000), canReadQueue, torrentTopics)
  const health = usePoll(torrentsApi.health, () => 30_000, canReadQueue)
  const sources = usePoll(torrentsApi.listSources, () => 60_000, canReadSettings)
  const { setData: setJobs, refresh } = queue
  useProgress('torrents', queue.data, patchTorrent, setJobs, refresh, canReadQueue)
  const selection = useSelection(queue.data ?? [])

  const replace = useCallback(
    (job: TorrentJob) => {
      setJobs((current) => sortTorrents([...(current ?? []).filter((item) => item.id !== job.id), job]))
      refresh()
    },
    [refresh, setJobs],
  )
  const removeJob = useCallback(
    (id: string) => {
      setJobs((current) => current && current.filter((item) => item.id !== id))
      refresh()
    },
    [refresh, setJobs],
  )

  const views = [
    ...(canReadQueue ? [{ value: 'transfers' as const, label: 'Transfers' }, { value: 'search' as const, label: 'Search' }] : []),
    ...(canReadSettings ? [{ value: 'settings' as const, label: 'Settings' }] : []),
  ]
  if (views.length === 0) {
    return <EmptyState title="No torrent access" description="Ask an administrator for the download or settings permission." />
  }
  const view = views.some((item) => item.value === requested) ? requested : views[0].value
  const setView = (next: View) => {
    window.location.hash = next === 'transfers' ? 'torrents' : `torrents?view=${next}`
  }

  const jobs = queue.data
  const active = jobs?.filter((job) => !isFinishedTorrent(job)) ?? []
  const finished = jobs?.filter(isFinishedTorrent) ?? []
  const clearable = finished.filter((job) => job.status === 'completed')
  const down = active.reduce((sum, job) => sum + job.downloadRate, 0)
  const up = active.reduce((sum, job) => sum + job.uploadRate, 0)
  const openDetail = (id: string) => {
    setDetailId(id)
    setDetailOpen(true)
  }
  const closeDetail = () => {
    setDetailOpen(false)
    if (detailId) holdFocus(detailId, 'button')()
  }
  const ticks = (rows: TorrentJob[]) => (canWriteQueue && rows.length > 0 ? { checked: rows.every(selection.has), onChange: (on: boolean) => selection.set(rows, on) } : undefined)
  const row = (job: TorrentJob, inHistory?: boolean) => <TorrentQueueRow key={job.id} job={job} canWrite={canWriteQueue} inHistory={inHistory} selection={ticks([job])} onOpen={openDetail} onChanged={replace} onRemoved={removeJob} />
  const picked = selection.selected
  const running = picked.filter((job) => !isFinishedTorrent(job))
  const move = async (to: QueueMove) => {
    const ids = moveInQueue(active.map((job) => job.id), new Set(running.map((job) => job.id)), to)
    await torrentsApi.reorder(ids)
    setJobs((current) => current && sortTorrents(withPositions(current, ids)))
    refresh()
  }
  // Each bulk action runs on the ticked rows it applies to, as the row buttons would, then lets go of the selection.
  const bulk = (label: string, icon: typeof PauseIcon, rows: TorrentJob[], call: (id: string) => Promise<unknown>, done: string) => ({
    label,
    icon,
    rows: rows.length,
    run: () => forEachRow(rows, (job) => call(job.id), `${done} ${pluralize(rows.length, 'torrent')}`).then(selection.clear).finally(refresh),
  })
  const cancellable = running.filter((job) => job.status !== 'seeding')
  const removable = picked.filter((job) => isFinishedTorrent(job) || job.status === 'seeding')

  return (
    <div className="flex flex-col gap-6">
      <div className="flex min-h-9 flex-wrap items-center justify-between gap-3">
        {views.length > 1 ? <Segmented label="Torrent sections" options={views} value={view} onChange={setView} /> : <span />}
        {view === 'transfers' && canWriteQueue && (
          <Button
            size="sm"
            onClick={() => setAdding(true)}
          >
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            Add torrent
          </Button>
        )}
      </div>

      {health.data && !health.data.ok && (
        <Callout tone="danger" title="The torrent engine has a problem">
          {health.data.error || 'Transfers may not start until it recovers.'}
        </Callout>
      )}

      {view === 'transfers' && (
        <div className="flex flex-col gap-8">
          {jobs && queue.error && <ErrorNote onRetry={refresh}>Could not refresh torrents. {queue.error}</ErrorNote>}
          <QueueSection
            title="Active"
            count={jobs ? active.length : undefined}
            selection={ticks(active)}
            aside={
              <>
                {(down > 0 || up > 0) && <span className="figures font-medium text-foreground max-sm:hidden">{[down > 0 && `↓ ${formatRate(down)}`, up > 0 && `↑ ${formatRate(up)}`].filter(Boolean).join('  ')}</span>}
                <DownloadActions />
              </>
            }
          >
            {!jobs ? (
              queue.error ? (
                <li className="py-4">
                  <ErrorNote onRetry={refresh}>Could not load torrents. {queue.error}</ErrorNote>
                </li>
              ) : (
                <QueueSkeletonRows />
              )
            ) : active.length > 0 ? (
              active.map((job) => row(job))
            ) : (
              <li className="flex min-h-14 flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3 text-[13.5px] text-muted-foreground">
                {jobs.length === 0 ? 'No torrents yet. Add a magnet link or .torrent file, or find a release on your indexers.' : 'Nothing is downloading or seeding.'}
                {jobs.length === 0 && (
                  <Button size="sm" variant="outline" onClick={() => setView('search')}>
                    Search indexers
                  </Button>
                )}
              </li>
            )}
          </QueueSection>
          {finished.length > 0 && (
            <QueueSection
              title="Finished"
              count={finished.length}
              selection={ticks(finished)}
              aside={
                canWriteQueue &&
                clearable.length > 0 && (
                  <ConfirmDialog
                    trigger={
                      <Button variant="ghost" size="sm" className="-mr-3">
                        Clear finished
                      </Button>
                    }
                    title={`Clear ${clearable.length} finished ${clearable.length === 1 ? 'torrent' : 'torrents'}?`}
                    description="They leave this list. Downloaded files stay on disk, and failed or cancelled torrents stay so you can retry them."
                    confirmLabel="Clear"
                    tone="default"
                    onConfirm={async () => {
                      const results = await Promise.allSettled(clearable.map((job) => torrentsApi.remove(job.id, false)))
                      refresh()
                      const failed = results.filter((result) => result.status === 'rejected').length
                      if (failed > 0) throw new Error(`${failed} of ${clearable.length} could not be cleared. Try again.`)
                      toast('Finished torrents cleared')
                    }}
                  />
                )
              }
            >
              {finished.map((job) => row(job, true))}
            </QueueSection>
          )}
          {canWriteQueue && (
            <SelectionBar
              count={picked.length}
              onClear={selection.clear}
              onMove={running.length > 0 ? move : undefined}
              actions={[
                bulk('Resume', PlayIcon, picked.filter((job) => job.status === 'paused'), torrentsApi.resume, 'Resumed'),
                bulk('Pause', PauseIcon, running.filter((job) => job.status !== 'paused'), torrentsApi.pause, 'Paused'),
                bulk('Retry', RotateCwIcon, picked.filter((job) => job.status === 'failed' || job.status === 'cancelled'), torrentsApi.resume, 'Retrying'),
                {
                  ...bulk('Cancel downloads', XIcon, cancellable, torrentsApi.cancel, 'Cancelled'),
                  confirm: { title: `Cancel ${pluralize(cancellable.length, 'torrent')}?`, description: 'They stop and stay in the list. Downloaded pieces are kept, so Retry picks up where they stopped.' },
                },
                {
                  ...bulk('Remove', Trash2Icon, removable, (id) => torrentsApi.remove(id, false), 'Removed'),
                  confirm: { title: `Remove ${pluralize(removable.length, 'torrent')}?`, description: 'They leave the list and stop seeding. Downloaded files stay on disk.' },
                },
              ]}
            />
          )}
        </div>
      )}

      {canReadQueue && (
        // Stays mounted so the query and results survive a trip to Transfers and back.
        <div hidden={view !== 'search'}>
          <TorrentSearch sources={sources.data} canAdd={canWriteQueue} canReadSources={canReadSettings} onAdded={replace} onView={id => { setView('transfers'); openDetail(id) }} onConfigure={canReadSettings ? () => setView('settings') : undefined} />
        </div>
      )}

      {view === 'settings' && <TorrentSettingsCard sources={sources.data} sourcesError={sources.error} canWrite={canWriteSettings} onSourcesChanged={sources.refresh} />}

      <AddTorrentDialog
        open={adding}
        onClose={() => setAdding(false)}
        onAdded={replace}
      />
      {detailId && (
        <TorrentDetailDialog key={detailId} id={detailId} open={detailOpen} canWrite={canWriteQueue} onClose={closeDetail} onChanged={replace} onRemoved={removeJob} />
      )}
    </div>
  )
}
