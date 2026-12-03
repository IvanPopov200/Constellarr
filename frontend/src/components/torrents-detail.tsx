import { useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { NumberInput } from '@/components/ui/number-input'
import { MetaRow } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Table, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { torrentsApi, type TorrentJob, type TorrentLimits } from '@/lib/torrents-api'
import { usePoll } from '@/lib/use-downloads'
import { CopyButton, ReleaseName, StageMeta } from '@/components/download-row'
import { TorrentActions } from '@/components/torrents-queue-row'
import {
  displayStatus,
  formatRate,
  formatRatio,
  formatSeedTime,
  isFinishedTorrent,
  progressPercent,
  seedOriginText,
  seedRuleText,
  sourceLabels,
  stageTones,
  statusLabels,
  torrentError,
  torrentName,
  torrentParts,
  zeroLimitHint,
} from '@/components/torrents-shared'
import { SeedTimeInput } from '@/components/torrents-seed-time'

type Props = { id: string; open: boolean; canWrite: boolean; onClose: () => void; onChanged: (job: TorrentJob) => void; onRemoved: (id: string) => void }

function SeedLimits({ job, canWrite, onSaved }: { job: TorrentJob; canWrite: boolean; onSaved: (job: TorrentJob) => void }) {
  const [ratio, setRatio] = useState<number | null>(job.seedRatioLimit)
  const [minutes, setMinutes] = useState<number | null>(job.seedTimeLimitMinutes)
  const [saving, setSaving] = useState<'save' | 'reset' | null>(null)
  const [error, setError] = useState<string | null>(null)
  const both = job.seedRule === 'both'
  // Only edited limits are sent, so the other one keeps following its source or the defaults.
  const changes: TorrentLimits = {
    ...(ratio !== job.seedRatioLimit && { seedRatioLimit: ratio }),
    ...(minutes !== job.seedTimeLimitMinutes && { seedTimeLimitMinutes: minutes }),
  }
  const dirty = Object.keys(changes).length > 0

  const save = async (limits: TorrentLimits, mode: 'save' | 'reset') => {
    setSaving(mode)
    setError(null)
    try {
      onSaved(await torrentsApi.setLimits(job.id, limits))
      toast(mode === 'reset' ? 'Seeding follows the defaults again' : 'Seeding limits saved', { tone: 'success' })
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(null)
    }
  }
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (ratio === null || minutes === null) return setError('Enter a ratio and a time, 0 or more.')
    void save(changes, 'save')
  }
  const seeded = job.seedingElapsedSeconds >= 60 && `seeded ${formatSeedTime(Math.floor(job.seedingElapsedSeconds / 60))} so far`

  return (
    <div className="space-y-4">
      <p className="text-[13px] text-muted-foreground">
        <span className="text-foreground">{seedRuleText(job)}</span>
        {both && ' — private torrents need both'}. {seedOriginText(job)}
        {seeded && ` Ratio ${formatRatio(job.ratio)}, ${seeded}.`}
      </p>
      <form className="grid grid-cols-2 items-start gap-4 sm:grid-cols-[1fr_1fr_auto]" onSubmit={submit}>
        <Field label={both ? 'Seed until ratio' : 'Stop at ratio'} hint={zeroLimitHint[job.seedRule]} error={error}>
          <NumberInput value={ratio} onChange={setRatio} min={0} step={0.1} disabled={!canWrite} />
        </Field>
        <Field label={both ? 'And at least' : 'Or after'} hint={zeroLimitHint[job.seedRule]}>
          <SeedTimeInput minutes={minutes} onChange={setMinutes} preferDays={both} disabled={!canWrite} />
        </Field>
        {canWrite && (
          <div className="col-span-2 flex gap-2 sm:col-span-1 sm:mt-[26px]">
            <Button type="submit" variant="outline" disabled={saving !== null || !dirty} busy={saving === 'save'}>
              Save
            </Button>
            {(job.seedRatioFrom === 'torrent' || job.seedTimeFrom === 'torrent') && (
              <Button type="button" variant="ghost" disabled={saving !== null} busy={saving === 'reset'} onClick={() => void save({ seedRatioLimit: null, seedTimeLimitMinutes: null }, 'reset')}>
                Use defaults
              </Button>
            )}
          </div>
        )}
      </form>
    </div>
  )
}

function Heading({ children }: { children: string }) {
  return <h3 className="mb-2 text-[13.5px] font-semibold">{children}</h3>
}

export function TorrentDetailDialog({ id, open, canWrite, onClose, onChanged, onRemoved }: Props) {
  const { data: detail, setData, error, refresh } = usePoll(
    (signal) => torrentsApi.detail(id, signal),
    (detail) => (isFinishedTorrent(detail.job) ? 10_000 : 1500),
    open,
  )
  const job = detail?.job
  const status = job ? displayStatus(job) : null
  const files = detail?.extracted?.length ? detail.extracted : job?.files ?? []
  const live = status === 'downloading' || status === 'seeding'

  const changed = (next: TorrentJob) => {
    setData((current) => current && { ...current, job: next })
    onChanged(next)
    refresh()
  }
  const action = (call: (id: string) => Promise<TorrentJob>, done: string) => async () => {
    changed(await call(id))
    toast(done)
  }

  return (
    <DialogShell
      open={open}
      onClose={onClose}
      variant="sheet"
      size="md"
      title={job ? <ReleaseName text={torrentName(job)} /> : 'Torrent'}
      description={job && status ? <StageMeta stage={statusLabels[status]} tone={stageTones[status]} parts={torrentParts(job)} /> : 'Loading'}
      footer={
        canWrite && job ? (
          <div className="flex w-full flex-wrap items-center gap-2">
            <TorrentActions
              job={job}
              labelled
              onChanged={changed}
              onRemoved={(removed) => {
                onRemoved(removed)
                onClose()
              }}
            />
            {job.status === 'seeding' && (
              <ConfirmDialog
                trigger={<Button variant="outline" size="sm">Stop seeding</Button>}
                title="Stop seeding now?"
                description={
                  job.private
                    ? 'This is a private torrent. Stopping before the tracker’s ratio and seed time can count as a hit-and-run.'
                    : 'The seed limits drop to zero, so this torrent finishes and frees its upload.'
                }
                confirmLabel="Stop seeding"
                tone="default"
                onConfirm={action((torrent) => torrentsApi.setLimits(torrent, { seedRatioLimit: 0, seedTimeLimitMinutes: 0 }), 'Seeding stopped')}
              />
            )}
            {job.status !== 'cancelled' && job.status !== 'metadata' && (
              <ConfirmDialog
                trigger={
                  <Button variant="ghost" size="sm" className="ml-auto">
                    Recheck
                  </Button>
                }
                title="Recheck the downloaded data?"
                description="Every piece is verified again from disk. The torrent is queued and picks up any missing pieces."
                confirmLabel="Recheck"
                tone="default"
                onConfirm={action(torrentsApi.recheck, 'Recheck started')}
              />
            )}
          </div>
        ) : undefined
      }
    >
      <div className="space-y-7">
        {error && <ErrorNote onRetry={refresh}>{error}</ErrorNote>}
        {!job && !error && (
          <div role="status" aria-busy="true" className="space-y-3">
            <span className="sr-only">Loading torrent</span>
            <Skeleton className="h-1 w-full rounded-full" />
            {[0, 1, 2, 3, 4].map((index) => (
              <Skeleton key={index} className="h-4 w-3/4" />
            ))}
          </div>
        )}

        {job && status && (
          <>
            {!isFinishedTorrent(job) && status !== 'seeding' && (
              <ProgressBar value={status === 'metadata' || status === 'extracting' ? null : progressPercent(job)} label={`${torrentName(job)} progress`} />
            )}
            {torrentError(job) && <ErrorNote>{torrentError(job)}</ErrorNote>}

            <dl className="figures divide-y divide-border">
              <MetaRow label="Size">{job.bytesTotal > 0 ? `${formatBytes(job.bytesDone)} of ${formatBytes(job.bytesTotal)}` : 'Known once metadata arrives'}</MetaRow>
              {live && (
                <MetaRow label="Speed">
                  ↓ {formatRate(job.downloadRate)} · ↑ {formatRate(job.uploadRate)}
                </MetaRow>
              )}
              {job.uploaded > 0 && (
                <MetaRow label="Ratio">
                  {formatRatio(job.ratio)} · {formatBytes(job.uploaded)} uploaded
                </MetaRow>
              )}
              {live && (
                <MetaRow label="Peers">
                  {job.peers.toLocaleString()} connected · {job.seeds.toLocaleString()} seeds
                </MetaRow>
              )}
              <MetaRow label="Pieces">
                {job.piecesDone.toLocaleString()} of {job.piecesTotal.toLocaleString()}
              </MetaRow>
              <MetaRow label="Added">
                {formatAge(job.addedAt)} · {sourceLabels[job.source]}
                {job.private && ' · private'}
              </MetaRow>
              <MetaRow label="Info hash">
                <span className="flex items-start gap-2">
                  <span className="min-w-0 font-mono text-xs break-all">{job.infoHash}</span>
                  <CopyButton value={job.infoHash} label="Copy info hash" />
                </span>
              </MetaRow>
            </dl>

            <section>
              <Heading>Seeding limits</Heading>
              <SeedLimits key={`${job.seedRule}-${job.seedRatioLimit}-${job.seedTimeLimitMinutes}`} job={job} canWrite={canWrite} onSaved={changed} />
            </section>

            <section>
              <Heading>{detail.extracted?.length ? 'Extracted files' : 'Files'}</Heading>
              {files.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">The file list arrives with the metadata.</p>
              ) : (
                <ul className="divide-y divide-border border-y border-border">
                  {files.map((file) => (
                    <li key={file.name} className="space-y-1.5 py-2.5">
                      <div className="flex items-start justify-between gap-3 text-[13px]">
                        {file.url ? (
                          <a href={file.url} download className="min-w-0 rounded-sm break-all underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
                            {file.name}
                          </a>
                        ) : (
                          <span className="min-w-0 break-all">{file.name}</span>
                        )}
                        <span className="figures shrink-0 text-xs text-muted-foreground">
                          {file.done < file.size ? `${formatBytes(file.done)} of ${formatBytes(file.size)}` : formatBytes(file.size)}
                        </span>
                      </div>
                      {file.done < file.size && <ProgressBar size="sm" value={file.size > 0 ? Math.floor((file.done / file.size) * 100) : 0} label={`${file.name} progress`} />}
                    </li>
                  ))}
                </ul>
              )}
            </section>

            {(live || detail.peers.length > 0) && (
              <section>
                <Heading>Peers</Heading>
                {detail.peers.length > 0 ? (
                  <Table className="text-[13px]">
                    <TableHead>
                      <tr>
                        <TableHeader scope="col">Address</TableHeader>
                        <TableHeader scope="col">Client</TableHeader>
                        <TableHeader scope="col" className="text-right">
                          Has
                        </TableHeader>
                      </tr>
                    </TableHead>
                    <tbody>
                      {detail.peers.map((peer) => (
                        <TableRow key={`${peer.address}-${peer.direction}`}>
                          <TableCell className="font-mono text-xs">
                            {peer.address}
                            <span className="ml-2 font-sans text-faint-foreground">{peer.direction === 'incoming' ? 'in' : 'out'}</span>
                          </TableCell>
                          <TableCell className="text-muted-foreground">{peer.client || '—'}</TableCell>
                          <TableCell className="figures text-right">{Math.round(peer.progress * 100)}%</TableCell>
                        </TableRow>
                      ))}
                    </tbody>
                  </Table>
                ) : (
                  <p className="text-[13px] text-muted-foreground">No peers connected.</p>
                )}
              </section>
            )}
          </>
        )}
      </div>
    </DialogShell>
  )
}
