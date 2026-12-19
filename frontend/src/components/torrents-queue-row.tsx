import { useState } from 'react'
import { PauseIcon, PlayIcon, RotateCwIcon, SearchIcon, Trash2Icon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { toast } from '@/components/ui/toast'
import { ReleaseName, RowAction, StageMeta, TransferRow, type Tick } from '@/components/download-row'
import { formatBytes } from '@/lib/format'
import { jobReleasesHref } from '@/lib/navigation'
import { torrentsApi, type TorrentJob } from '@/lib/torrents-api'
import { holdFocus, useRowAction } from '@/lib/use-downloads'
import { displayStatus, isFinishedTorrent, progressPercent, stageTones, statusLabels, torrentError, torrentName, torrentParts } from '@/components/torrents-shared'

type ActionsProps = { job: TorrentJob; labelled?: boolean; onChanged: (job: TorrentJob) => void; onRemoved: (id: string) => void }

// Pause, resume, retry, cancel and remove with their confirmations: icons in rows, labelled buttons in the detail sheet.
export function TorrentActions({ job, labelled, onChanged, onRemoved }: ActionsProps) {
  const [pending, run] = useRowAction(job.id)
  const [deleteFiles, setDeleteFiles] = useState(false)
  const [blocklist, setBlocklist] = useState(false)
  const name = torrentName(job)
  const finished = isFinishedTorrent(job)
  const stopped = job.status === 'failed' || job.status === 'cancelled'
  const act = (action: string, call: (id: string) => Promise<TorrentJob>, done?: string) => void run(action, async () => onChanged(await call(job.id)), done)
  const confirmed = async (call: () => Promise<unknown>, done: string) => {
    const restore = holdFocus(job.id)
    await call()
    toast(done)
    restore()
  }

  return (
    <>
      {job.processing?.state === 'failed' && (
        <RowAction label="Retry import" icon={RotateCwIcon} labelled={labelled} busy={pending === 'import'} onClick={() => act('import', torrentsApi.resume, 'Import queued again')} />
      )}
      {job.status === 'failed' && job.link && (
        <Button asChild size={labelled ? 'sm' : 'icon-sm'} variant={labelled ? 'outline' : 'ghost'} className={labelled ? 'pl-2.5' : 'pointer-coarse:size-11'}>
          <a href={jobReleasesHref(job.link)} aria-label={labelled ? undefined : `Choose another release for ${name}`} title={labelled ? undefined : 'Choose another release'}>
            <SearchIcon aria-hidden="true" />
            {labelled && 'Choose another release'}
          </a>
        </Button>
      )}
      {stopped && <RowAction label="Retry" icon={RotateCwIcon} labelled={labelled} busy={pending === 'retry'} onClick={() => act('retry', torrentsApi.resume, 'Download queued again')} />}
      {job.status === 'paused' && <RowAction label="Resume" icon={PlayIcon} labelled={labelled} busy={pending === 'resume'} onClick={() => act('resume', torrentsApi.resume)} />}
      {!finished && job.status !== 'paused' && <RowAction label="Pause" icon={PauseIcon} labelled={labelled} busy={pending === 'pause'} onClick={() => act('pause', torrentsApi.pause)} />}
      {!finished && job.status !== 'seeding' ? (
        <ConfirmDialog
          trigger={<RowAction label="Cancel download" icon={XIcon} tone="destructive" labelled={labelled} disabled={pending !== null} onClick={() => setBlocklist(false)} />}
          title="Cancel this download?"
          description={
            <>
              It stops and stays in the list. Downloaded pieces are kept, so Retry picks up where it stopped.
              {job.link && job.status !== 'completed' && (
                <label className="mt-4 flex cursor-pointer items-center gap-2.5 text-foreground">
                  <CheckboxInput checked={blocklist} onChange={(event) => setBlocklist(event.target.checked)} />
                  Blocklist this release (automatic downloads will try another)
                </label>
              )}
            </>
          }
          confirmLabel={blocklist && job.status !== 'completed' ? 'Cancel and blocklist' : 'Cancel download'}
          onConfirm={() =>
            confirmed(
              async () => onChanged(await (blocklist && job.status !== 'completed' ? torrentsApi.reject(job.id) : torrentsApi.cancel(job.id))),
              blocklist && job.status !== 'completed' ? 'Release rejected and blocklisted' : 'Download cancelled',
            )
          }
        />
      ) : (
        <ConfirmDialog
          trigger={<RowAction label="Remove" icon={Trash2Icon} tone="destructive" labelled={labelled} disabled={pending !== null} onClick={() => setDeleteFiles(false)} />}
          title="Remove this torrent?"
          description={
            <>
              {name} leaves the list{job.status === 'seeding' && ' and stops seeding'}.
              <label className="mt-4 flex cursor-pointer items-center gap-2.5 text-foreground">
                <CheckboxInput checked={deleteFiles} onChange={(event) => setDeleteFiles(event.target.checked)} />
                Also delete the downloaded files
              </label>
            </>
          }
          confirmLabel={deleteFiles ? 'Remove and delete' : 'Remove'}
          onConfirm={() =>
            confirmed(async () => {
              await torrentsApi.remove(job.id, deleteFiles)
              onRemoved(job.id)
            }, deleteFiles ? 'Torrent and files removed' : 'Torrent removed')
          }
        />
      )}
    </>
  )
}

export function TorrentQueueRow({ job, canWrite, inHistory, selection, onOpen, onChanged, onRemoved }: { job: TorrentJob; canWrite: boolean; inHistory?: boolean; selection?: Tick; onOpen: (id: string) => void; onChanged: (job: TorrentJob) => void; onRemoved: (id: string) => void }) {
  const name = torrentName(job)
  const status = displayStatus(job)
  const tone = stageTones[status]
  const running = !isFinishedTorrent(job) && status !== 'seeding'
  const size = job.bytesTotal > 0 ? formatBytes(job.bytesTotal) : null

  return (
    <TransferRow
      id={job.id}
      selection={selection}
      label={name}
      title={<ReleaseName text={name} />}
      meta={<StageMeta stage={inHistory && status === 'completed' ? undefined : statusLabels[status]} tone={tone} parts={[...torrentParts(job), job.private && 'private']} />}
      figure={
        (status === 'downloading' || status === 'paused') && size ? (
          <>
            <span className="max-sm:hidden">{formatBytes(job.bytesDone)} of </span>
            {size}
          </>
        ) : (
          size
        )
      }
      progress={running ? { value: status === 'metadata' || status === 'extracting' ? null : progressPercent(job), tone: tone === 'live' ? 'primary' : 'muted' } : undefined}
      notice={torrentError(job)}
      onOpen={() => onOpen(job.id)}
      actions={canWrite && <TorrentActions job={job} onChanged={onChanged} onRemoved={onRemoved} />}
    />
  )
}
