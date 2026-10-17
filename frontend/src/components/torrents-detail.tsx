import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { RotateCwIcon, SquareIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, ErrorNote, LoadingState, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { torrentsApi, type TorrentDetail, type TorrentJob } from '@/lib/torrents-api'
import {
  displayStatus,
  formatETA,
  formatRate,
  formatRatio,
  formatSeedLimit,
  progressPercent,
  sourceLabels,
  stageStyles,
  statusLabels,
} from '@/components/torrents-shared'

type Props = { id: string; open: boolean; canWrite: boolean; onClose: () => void; onChanged: () => void }

function SeedLimits({ job, canWrite, onSaved }: { job: TorrentJob; canWrite: boolean; onSaved: () => void }) {
  const [ratio, setRatio] = useState(String(job.seedRatioLimit))
  const [minutes, setMinutes] = useState(String(job.seedTimeLimitMinutes))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    const parsedRatio = Number(ratio)
    const parsedMinutes = Number(minutes)
    if (!Number.isFinite(parsedRatio) || parsedRatio < 0 || !Number.isInteger(parsedMinutes) || parsedMinutes < 0) {
      setError('Enter a ratio of 0 or more and whole minutes.')
      return
    }
    setSaving(true)
    setError(null)
    try {
      await torrentsApi.setLimits(job.id, parsedRatio, parsedMinutes)
      onSaved()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="space-y-3">
      <SectionHeader
        as="h3"
        title="Seeding limits"
        description={`Seeding stops at the first limit reached. Current: ${formatSeedLimit(job.seedRatioLimit, job.seedTimeLimitMinutes)}.`}
      />
      {canWrite && (
        <form className="grid gap-4 sm:grid-cols-[1fr_1fr_auto] sm:items-end" onSubmit={submit}>
          <Field label="Seed ratio" hint="0 stops once the download completes.">
            <Input inputMode="decimal" value={ratio} aria-label={`${job.name} seed ratio limit`} onChange={(event) => setRatio(event.target.value)} />
          </Field>
          <Field label="Seed minutes" hint="0 means no time limit.">
            <Input inputMode="numeric" value={minutes} aria-label={`${job.name} seed time limit in minutes`} onChange={(event) => setMinutes(event.target.value)} />
          </Field>
          <Button type="submit" variant="outline" disabled={saving} className="sm:mb-6">
            {saving && <Spinner className="text-current" />}
            Save limits
          </Button>
        </form>
      )}
      {error && <ErrorNote>{error}</ErrorNote>}
    </section>
  )
}

export function TorrentDetailDialog({ id, open, canWrite, onClose, onChanged }: Props) {
  const [detail, setDetail] = useState<TorrentDetail | null>(null)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        setDetail(await torrentsApi.detail(id, signal))
        setError(null)
      } catch (cause) {
        if (signal?.aborted) return
        setError(errorMessage(cause))
      }
    },
    [id],
  )

  useEffect(() => {
    if (!open) return
    const controller = new AbortController()
    const tick = () => void load(controller.signal)
    const first = window.setTimeout(tick, 0)
    const timer = window.setInterval(tick, 1500)
    return () => {
      controller.abort()
      window.clearTimeout(first)
      window.clearInterval(timer)
    }
  }, [load, open])

  const job = detail?.job
  const status = job ? displayStatus(job) : null
  const stage = status ? stageStyles[status] : null
  const percent = job ? progressPercent(job) : 0

  const run = (action: Promise<unknown>) => {
    void action.then(onChanged).then(() => load()).catch((cause) => setError(errorMessage(cause)))
  }

  return (
    <DialogShell
      open={open}
      onClose={onClose}
      variant="sheet"
      size="md"
      title={job?.name || 'Torrent'}
      description={job ? <span className="font-mono text-xs break-all">{job.infoHash}</span> : 'Loading torrent details'}
      footer={
        canWrite && job ? (
          <>
            <Button type="button" variant="outline" onClick={() => run(torrentsApi.recheck(job.id))}>
              <RotateCwIcon data-icon="inline-start" aria-hidden="true" />
              Recheck
            </Button>
            <Button type="button" variant="outline" onClick={() => run(torrentsApi.setLimits(job.id, 0, 0))}>
              <SquareIcon data-icon="inline-start" aria-hidden="true" />
              Stop seeding
            </Button>
          </>
        ) : undefined
      }
    >
      <div className="space-y-6">
        {error && <ErrorNote onRetry={() => void load()}>{error}</ErrorNote>}
        {!job && !error && <LoadingState>Loading details…</LoadingState>}

        {job && status && stage && (
          <>
            <section className="space-y-3">
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant={stage.badge}>{statusLabels[status]}</Badge>
                <Badge variant="neutral">{sourceLabels[job.source]}</Badge>
                {job.private && <Badge variant="outline">Private</Badge>}
              </div>
              <div className="flex items-center gap-3">
                <ProgressBar value={job.status === 'metadata' ? null : percent} label={`${job.name} progress`} tone={stage.bar} className="flex-1" />
                <span className="w-9 text-right text-xs font-medium text-muted-foreground tabular-nums">{job.status === 'metadata' ? '' : `${percent}%`}</span>
              </div>
            </section>

            {job.error && <Callout tone="danger">{job.error}</Callout>}
            {job.processing?.state === 'failed' && <Callout tone="danger">{job.processing.error || 'The download could not be prepared for import.'}</Callout>}
            {(job.processing?.state === 'pending' || job.processing?.state === 'running') && (
              <Callout>Preparing the download for import; the original files keep seeding.</Callout>
            )}

            <dl className="divide-y divide-border tabular-nums">
              <MetaRow label="Size">{job.bytesTotal > 0 ? `${formatBytes(job.bytesDone)} of ${formatBytes(job.bytesTotal)}` : 'Unknown until metadata arrives'}</MetaRow>
              <MetaRow label="Speed">
                ↓ {formatRate(job.downloadRate)} · ↑ {formatRate(job.uploadRate)}
              </MetaRow>
              <MetaRow label="ETA">{job.status === 'downloading' ? formatETA(job.etaSeconds) : '—'}</MetaRow>
              <MetaRow label="Ratio">
                {formatRatio(job.ratio)} · {formatBytes(job.uploaded)} uploaded
              </MetaRow>
              <MetaRow label="Peers">
                {job.peers.toLocaleString()} connected · {job.seeds.toLocaleString()} seeds
              </MetaRow>
              <MetaRow label="Pieces">
                {job.piecesDone.toLocaleString()} of {job.piecesTotal.toLocaleString()}
              </MetaRow>
              <MetaRow label="Added">{formatAge(job.addedAt)}</MetaRow>
              {job.status === 'seeding' && <MetaRow label="Seeding for">{Math.round(job.seedingElapsedSeconds / 60)} min</MetaRow>}
            </dl>

            <section className="space-y-3">
              <SectionHeader as="h3" title="Files" />
              {job.files.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">No file list is available yet.</p>
              ) : (
                <ul className="well divide-y divide-border">
                  {job.files.map((file) => (
                    <li key={file.name} className="space-y-1.5 px-3.5 py-2.5">
                      <div className="flex items-start justify-between gap-3 text-[13px]">
                        {file.url ? (
                          <a href={file.url} download className="min-w-0 break-all text-primary underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none">
                            {file.name}
                          </a>
                        ) : (
                          <span className="min-w-0 break-all">{file.name}</span>
                        )}
                        <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                          {formatBytes(file.done)} / {formatBytes(file.size)}
                        </span>
                      </div>
                      <ProgressBar
                        size="sm"
                        value={file.size > 0 ? Math.round((file.done / file.size) * 100) : 0}
                        label={`${file.name} progress`}
                        tone={file.size > 0 && file.done >= file.size ? 'success' : 'primary'}
                      />
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <section className="space-y-3">
              <SectionHeader as="h3" title="Peers" />
              {detail && detail.peers.length > 0 ? (
                <div className="well overflow-x-auto">
                  <table className="w-full min-w-[28rem] text-left text-xs">
                    <thead className="text-muted-foreground">
                      <tr>
                        <th scope="col" className="px-3.5 py-2 font-medium">Address</th>
                        <th scope="col" className="py-2 font-medium">Client</th>
                        <th scope="col" className="py-2 font-medium">Direction</th>
                        <th scope="col" className="px-3.5 py-2 text-right font-medium">Progress</th>
                      </tr>
                    </thead>
                    <tbody>
                      {detail.peers.map((peer) => (
                        <tr key={`${peer.address}-${peer.direction}`} className="border-t border-border">
                          <td className="px-3.5 py-2 font-mono">{peer.address}</td>
                          <td className="py-2">{peer.client || '—'}</td>
                          <td className="py-2">{peer.direction}</td>
                          <td className="px-3.5 py-2 text-right tabular-nums">{Math.round(peer.progress * 100)}%</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : (
                <p className="text-[13px] text-muted-foreground">No peers are connected.</p>
              )}
            </section>

            <SeedLimits
              key={job.id}
              job={job}
              canWrite={canWrite}
              onSaved={() => {
                onChanged()
                void load()
              }}
            />
          </>
        )}
      </div>
    </DialogShell>
  )
}
