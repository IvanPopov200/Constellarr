import { useState } from 'react'
import { InfoIcon, PauseIcon, PlayIcon, RotateCwIcon, Trash2Icon, XIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { QueueRow, ReleaseName, RowButton, RowConfirm, RowError } from '@/components/download-row'
import { api } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { torrentsApi, type TorrentJob } from '@/lib/torrents-api'
import {
  displayStatus,
  formatETA,
  formatRate,
  formatRatio,
  isExtracting,
  progressPercent,
  stageStyles,
  statusLabels,
} from '@/components/torrents-shared'

type Props = {
  job: TorrentJob
  busy: boolean
  canWrite: boolean
  onAction: (action: (id: string) => Promise<unknown>) => void
  onOpen: (id: string) => void
}

type Confirmation = 'cancel' | 'remove'

const plural = (value: number, noun: string) => `${value.toLocaleString()} ${noun}${value === 1 ? '' : 's'}`

export function TorrentQueueRow({ job, busy, canWrite, onAction, onOpen }: Props) {
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)

  const name = job.name || job.title || job.infoHash
  const status = displayStatus(job)
  const stage = stageStyles[status]
  const extractionFailed = job.processing?.state === 'failed'
  const finished = job.status === 'completed' || job.status === 'failed' || job.status === 'cancelled'
  const paused = job.status === 'paused'
  const downloading = job.status === 'downloading'
  const rate = downloading && job.downloadRate > 0 ? `↓ ${formatRate(job.downloadRate)}` : job.uploadRate > 0 ? `↑ ${formatRate(job.uploadRate)}` : null
  const started = job.ratio > 0 || job.uploaded > 0 || job.status === 'seeding'
  const details = [
    started && `Ratio ${formatRatio(job.ratio)}`,
    job.uploaded > 0 && `${formatBytes(job.uploaded)} uploaded`,
    (job.peers > 0 || job.seeds > 0) && `${plural(job.peers, 'peer')}, ${plural(job.seeds, 'seed')}`,
    job.status === 'seeding' && `seeding ${Math.round(job.seedingElapsedSeconds / 60)}m`,
  ].filter(Boolean)

  const confirmAction = (files: boolean) => {
    const action = confirmation
    setConfirmation(null)
    if (action === 'cancel') onAction((id) => api.cancelDownload(id))
    else if (action === 'remove') onAction((id) => torrentsApi.remove(id, files))
  }

  return (
    <QueueRow
      title={
        <button
          type="button"
          onClick={() => onOpen(job.id)}
          className="rounded-sm text-left underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <ReleaseName text={name} />
        </button>
      }
      sub={
        <>
          {details.length > 0 && <span>{details.join(' · ')}</span>}
          {isExtracting(job) && <span className="text-info">Preparing for import; the originals keep seeding</span>}
          {job.private && <Badge variant="outline">Private</Badge>}
        </>
      }
      status={<Badge variant={stage.badge}>{statusLabels[status]}</Badge>}
      progress={{ value: job.status === 'metadata' ? null : progressPercent(job), label: `${name} progress`, tone: stage.bar }}
      speed={rate}
      eta={downloading && job.etaSeconds > 0 ? formatETA(job.etaSeconds) : null}
      size={
        job.bytesTotal > 0
          ? job.bytesDone <= 0 || job.bytesDone >= job.bytesTotal
            ? formatBytes(job.bytesTotal)
            : `${formatBytes(job.bytesDone)} of ${formatBytes(job.bytesTotal)}`
          : null
      }
      actions={
        <>
          {canWrite && extractionFailed && (
            <RowButton label="Retry import" icon={RotateCwIcon} disabled={busy} onClick={() => onAction((id) => torrentsApi.resume(id))} />
          )}
          {canWrite && paused && <RowButton label="Resume" icon={PlayIcon} disabled={busy} onClick={() => onAction((id) => torrentsApi.resume(id))} />}
          {canWrite && !paused && !finished && <RowButton label="Pause" icon={PauseIcon} disabled={busy} onClick={() => onAction((id) => torrentsApi.pause(id))} />}
          {canWrite && !finished && <RowButton label="Cancel download" icon={XIcon} disabled={busy} onClick={() => setConfirmation('cancel')} />}
          {canWrite && <RowButton label="Remove" icon={Trash2Icon} destructive disabled={busy} onClick={() => setConfirmation('remove')} />}
          <RowButton label="Torrent details" icon={InfoIcon} onClick={() => onOpen(job.id)} />
        </>
      }
      notices={
        <>
          {job.error && <RowError>{job.error}</RowError>}
          {extractionFailed && <RowError>{job.processing?.error || 'The download could not be prepared for import.'}</RowError>}
          {confirmation === 'cancel' && (
            <RowConfirm
              label="Confirm: cancel download"
              actions={
                <>
                  <Button size="sm" variant="destructive" disabled={busy} onClick={() => confirmAction(false)}>
                    Cancel download
                  </Button>
                  <Button size="sm" variant="ghost" autoFocus disabled={busy} onClick={() => setConfirmation(null)}>
                    Keep it
                  </Button>
                </>
              }
            >
              Cancel this download? The data downloaded so far stays in the cache; nothing is deleted.
            </RowConfirm>
          )}
          {confirmation === 'remove' && (
            <RowConfirm
              label="Confirm: remove torrent"
              actions={
                <>
                  <Button size="sm" variant="destructive" disabled={busy} onClick={() => confirmAction(false)}>
                    Remove from queue
                  </Button>
                  <Button size="sm" variant="destructive" disabled={busy} onClick={() => confirmAction(true)}>
                    Remove and delete files
                  </Button>
                  <Button size="sm" variant="ghost" autoFocus disabled={busy} onClick={() => setConfirmation(null)}>
                    Keep it
                  </Button>
                </>
              }
            >
              Remove “{name}” from the queue? You can keep the downloaded files on disk or delete them too, which cannot be undone.
            </RowConfirm>
          )}
        </>
      }
    />
  )
}
