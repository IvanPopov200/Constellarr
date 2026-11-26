import { useEffect, useRef, useState, type ReactNode } from 'react'
import { CheckIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { splitList } from '@/components/tv-shared'
import { tvApi, type RootFolder, type ScanCandidate, type Series } from '@/lib/tv-api'

type Draft = { seriesId: string; season: string; episodes: string }

// A parsed season 0 with episode numbers is a special; season 0 without them means the parser found no season.
function draftFor(candidate: ScanCandidate): Draft {
  const episodes = candidate.episodes ?? []
  return {
    seriesId: candidate.matchedSeriesId ?? '',
    season: candidate.season > 0 || episodes.length > 0 ? String(candidate.season) : '',
    episodes: episodes.join(', '),
  }
}

function parseDraft(draft: Draft) {
  const season = draft.season.trim() === '' ? NaN : Number(draft.season)
  const episodes = splitList(draft.episodes).map(Number).filter((value) => Number.isInteger(value) && value > 0)
  if (!draft.seriesId) return 'Choose the series.'
  if (!Number.isInteger(season) || season < 0) return 'Enter a season (0 for specials).'
  if (episodes.length === 0) return 'Enter the episode numbers.'
  return { seriesId: draft.seriesId, season, episodes }
}

// Season and episode fields keep a visible S / E marker once they hold a value.
function Prefixed({ prefix, children }: { prefix: string; children: ReactNode }) {
  return (
    <span className="relative block">
      <span aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-[13px] text-faint-foreground">
        {prefix}
      </span>
      {children}
    </span>
  )
}

function fileName(path: string) {
  return path.split(/[\\/]/).at(-1) || path
}

export function ScanDialog({
  active,
  series,
  roots,
  onClose,
  onImported,
}: {
  active: boolean
  series: Series[]
  roots: RootFolder[]
  onClose: () => void
  onImported: (series: Series) => void
}) {
  const [rootId, setRootId] = useState(roots[0]?.id ?? '')
  const [candidates, setCandidates] = useState<ScanCandidate[] | null>(null)
  const [drafts, setDrafts] = useState<Record<string, Draft>>({})
  const [imported, setImported] = useState<Record<string, string>>({})
  const [importing, setImporting] = useState<Set<string>>(new Set())
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({})
  const [scanning, setScanning] = useState(false)
  const [error, setError] = useState('')
  const controller = useRef<AbortController | null>(null)

  useEffect(() => () => controller.current?.abort(), [])

  const scan = async () => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setScanning(true)
    setError('')
    try {
      const found = await tvApi.scan(rootId, request.signal)
      if (request.signal.aborted) return
      setCandidates(found)
      setDrafts(Object.fromEntries(found.map((candidate) => [candidate.path, draftFor(candidate)])))
      setImported({})
      setRowErrors({})
    } catch (cause) {
      if (!request.signal.aborted) setError(errorMessage(cause))
    } finally {
      if (!request.signal.aborted) setScanning(false)
    }
  }

  const importOne = async (candidate: ScanCandidate) => {
    const parsed = parseDraft(drafts[candidate.path])
    if (typeof parsed === 'string') {
      setRowErrors((previous) => ({ ...previous, [candidate.path]: parsed }))
      return false
    }
    setImporting((previous) => new Set(previous).add(candidate.path))
    setRowErrors((previous) => ({ ...previous, [candidate.path]: '' }))
    try {
      const target = await tvApi.importFiles({ rootId, path: candidate.path, ...parsed })
      setImported((previous) => ({ ...previous, [candidate.path]: target.metadata.title || 'the series' }))
      onImported(target)
      return true
    } catch (cause) {
      setRowErrors((previous) => ({ ...previous, [candidate.path]: errorMessage(cause) }))
      return false
    } finally {
      setImporting((previous) => {
        const next = new Set(previous)
        next.delete(candidate.path)
        return next
      })
    }
  }

  const pending = (candidates ?? []).filter((candidate) => !imported[candidate.path] && !importing.has(candidate.path))
  const ready = pending.filter((candidate) => !candidate.error && typeof parseDraft(drafts[candidate.path]) !== 'string')

  const importReady = async () => {
    let count = 0
    for (const candidate of ready) if (await importOne(candidate)) count += 1
    toast(`Imported ${count} of ${ready.length} files`, { tone: count === ready.length ? 'success' : 'error' })
  }

  return (
    <DialogShell
      open={active}
      size="lg"
      title="Scan TV folder"
      description="Match video files on disk to episodes. Nothing is moved until you import."
      onClose={onClose}
      footer={
        <>
          {ready.length > 0 && (
            <Button variant="outline" className="mr-auto" disabled={importing.size > 0} onClick={() => void importReady()}>
              Import {ready.length} matched
            </Button>
          )}
          <Select aria-label="Root folder" className="min-w-0 basis-full sm:max-w-64 sm:flex-1 sm:basis-auto" value={rootId} onChange={(event) => setRootId(event.target.value)}>
            {roots.length === 0 && <option value="">No TV root folders</option>}
            {roots.map((root) => (
              <option key={root.id || root.path} value={root.id}>
                {root.path}
              </option>
            ))}
          </Select>
          <Button disabled={scanning || !rootId} onClick={() => void scan()} className="min-w-32">
            {scanning && <Spinner className="text-current" />}
            {candidates === null ? 'Scan' : 'Scan again'}
          </Button>
        </>
      }
    >
      {error && <ErrorNote onRetry={() => void scan()}>{error}</ErrorNote>}
      {roots.length === 0 && (
        <EmptyState compact title="No TV root folders" description="Add one in Storage & paths first." action={<Button asChild size="sm" variant="outline"><a href="#storage">Open Storage & paths</a></Button>} />
      )}
      {scanning && candidates === null ? (
        <div role="status" aria-busy="true" className="divide-y divide-border">
          <span className="sr-only">Scanning</span>
          {Array.from({ length: 3 }, (_, index) => (
            <div key={index} className="space-y-3 py-4">
              <Skeleton className="h-3.5 w-3/5" />
              <Skeleton className="h-9 w-full rounded-lg" />
            </div>
          ))}
        </div>
      ) : candidates === null ? (
        roots.length > 0 && !error && <p className="text-[13px] text-muted-foreground">Choose a root folder and scan it for unmatched video files.</p>
      ) : candidates.length === 0 ? (
        <EmptyState compact title="Nothing to import" description="Every video file in this folder is already matched." />
      ) : (
        <ul className="divide-y divide-border">
          {candidates.map((candidate) => {
            const draft = drafts[candidate.path]
            const done = imported[candidate.path]
            const busy = importing.has(candidate.path)
            const change = (next: Partial<Draft>) => setDrafts((previous) => ({ ...previous, [candidate.path]: { ...draft, ...next } }))
            return (
              <li key={candidate.path} className="py-3.5 first:pt-0">
                <p className="truncate text-[13.5px] font-medium" title={candidate.path}>
                  {fileName(candidate.path)}
                </p>
                <p className="figures mt-0.5 text-xs text-muted-foreground">
                  {formatBytes(candidate.size)}
                  {candidate.quality && ` · ${candidate.quality}`}
                  {candidate.airDate && ` · aired ${candidate.airDate}`}
                  {!candidate.matchedSeriesId && !done && <span className="text-signal"> · No match</span>}
                </p>
                {candidate.error && <p className="mt-1 text-xs text-destructive first-letter:uppercase">{candidate.error}</p>}
                {done ? (
                  <p className="mt-2 flex items-center gap-1.5 text-[13px] text-success">
                    <CheckIcon aria-hidden="true" className="size-4" />
                    Imported into {done}
                  </p>
                ) : (
                  <div className="mt-2.5 grid grid-cols-[minmax(0,1fr)_4.5rem_6rem] gap-2 sm:grid-cols-[minmax(0,1fr)_5rem_7rem_auto]">
                    <Select aria-label="Series" className="w-full" value={draft.seriesId} onChange={(event) => change({ seriesId: event.target.value })}>
                      <option value="">Choose series…</option>
                      {series.map((item) => (
                        <option key={item.id} value={item.id}>
                          {item.metadata.title}
                          {item.metadata.year > 0 ? ` (${item.metadata.year})` : ''}
                        </option>
                      ))}
                    </Select>
                    <Prefixed prefix="S">
                      <Input aria-label="Season" inputMode="numeric" className="pl-7" value={draft.season} onChange={(event) => change({ season: event.target.value })} />
                    </Prefixed>
                    <Prefixed prefix="E">
                      <Input aria-label="Episodes" placeholder="1, 2" className="pl-7" value={draft.episodes} onChange={(event) => change({ episodes: event.target.value })} />
                    </Prefixed>
                    <Button variant="outline" className="col-span-full min-w-24 sm:col-span-1" disabled={busy} onClick={() => void importOne(candidate)}>
                      {busy && <Spinner className="text-current" />}
                      Import
                    </Button>
                  </div>
                )}
                {rowErrors[candidate.path] && (
                  <p role="alert" className="mt-1.5 text-xs text-destructive">
                    {rowErrors[candidate.path]}
                  </p>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </DialogShell>
  )
}
