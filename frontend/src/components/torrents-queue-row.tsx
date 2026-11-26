import { useState } from 'react'
import { PauseIcon, PlayIcon, RotateCwIcon, Trash2Icon, XIcon } from 'lucide-react'
import { CheckboxInput } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { toast } from '@/components/ui/toast'
import { ReleaseName, RowAction, StageMeta, TransferRow } from '@/components/download-row'
import { formatBytes } from '@/lib/format'
import { torrentsApi, type TorrentJob } from '@/lib/torrents-api'
import { useRowAction } from '@/lib/use-downloads'
import { displayStatus, isFinishedTorrent, progressPercent, stageTones, statusLabels, torrentError, torrentName, torrentParts } from '@/components/torrents-shared'

// Pause, resume, retry import, cancel and remove, with their confirmations; the detail sheet reuses the same set.
export function TorrentActions({ job, onChanged, onRemoved }: { job: TorrentJob; onChanged: (job: TorrentJob) => void; onRemoved: (id: string) => void }) {
  const [pending, run] = useRowAction()
  const [deleteFiles, setDeleteFiles] = useState(false)
  const name = torrentName(job)
  const finished = isFinishedTorrent(job)
  const downloadingPhase = !finished && job.status !== 'seeding'
  const act = (action: string, call: (id: string) => Promise<TorrentJob>, done?: string) => void run(action, async () => onChanged(await call(job.id)), done)

  return (
    <>
      {job.processing?.state === 'failed' && (
        <RowAction label="Retry import" icon={RotateCwIcon} busy={pending === 'import'} onClick={() => act('import', torrentsApi.resume, 'Import queued again')} />
      )}
      {job.status === 'paused' && <RowAction label="Resume" icon={PlayIcon} busy={pending === 'resume'} onClick={() => act('resume', torrentsApi.resume)} />}
      {!finished && job.status !== 'paused' && <RowAction label="Pause" icon={PauseIcon} busy={pending === 'pause'} onClick={() => act('pause', torrentsApi.pause)} />}
      {downloadingPhase ? (
        <ConfirmDialog
          trigger={<RowAction label="Cancel download" icon={XIcon} tone="destructive" disabled={pending !== null} />}
          title="Cancel this download?"
          description="It stops and stays in the list. Downloaded pieces are kept on disk."
          confirmLabel="Cancel download"
          onConfirm={async () => {
            onChanged(await torrentsApi.cancel(job.id))
            toast('Download cancelled')
          }}
        />
      ) : (
        <ConfirmDialog
          trigger={<RowAction label="Remove" icon={Trash2Icon} tone="destructive" disabled={pending !== null} onClick={() => setDeleteFiles(false)} />}
          title="Remove this torrent?"
          description={
            <>
              {name} leaves the list and stops seeding.
              <label className="mt-4 flex cursor-pointer items-center gap-2.5 text-foreground">
                <CheckboxInput checked={deleteFiles} onChange={(event) => setDeleteFiles(event.target.checked)} />
                Also delete the downloaded files
              </label>
            </>
          }
          confirmLabel={deleteFiles ? 'Remove and delete' : 'Remove'}
          onConfirm={async () => {
            await torrentsApi.remove(job.id, deleteFiles)
            onRemoved(job.id)
            toast(deleteFiles ? 'Torrent and files removed' : 'Torrent removed')
          }}
        />
      )}
    </>
  )
}

export function TorrentQueueRow({ job, canWrite, onOpen, onChanged, onRemoved }: { job: TorrentJob; canWrite: boolean; onOpen: (id: string) => void; onChanged: (job: TorrentJob) => void; onRemoved: (id: string) => void }) {
  const name = torrentName(job)
  const status = displayStatus(job)
  const tone = stageTones[status]
  const running = !isFinishedTorrent(job) && status !== 'seeding'
  const size = job.bytesTotal > 0 ? formatBytes(job.bytesTotal) : null

  return (
    <TransferRow
      label={name}
      title={<ReleaseName text={name} />}
      meta={<StageMeta stage={status === 'extracting' ? 'Preparing for import' : statusLabels[status]} tone={tone} parts={[...torrentParts(job), job.private && 'private']} />}
      figure={status === 'downloading' || status === 'paused' ? size && `${formatBytes(job.bytesDone)} of ${size}` : size}
      progress={running ? { value: status === 'metadata' || status === 'extracting' ? null : progressPercent(job), tone: tone === 'live' ? 'primary' : 'muted' } : undefined}
      notice={torrentError(job)}
      onOpen={() => onOpen(job.id)}
      actions={canWrite && <TorrentActions job={job} onChanged={onChanged} onRemoved={onRemoved} />}
    />
  )
}
