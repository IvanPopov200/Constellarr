import { useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { imdbPattern, pluralize } from '@/components/movies-model'
import { MovieDialog } from '@/components/movies-shared'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { moviesApi, type Movie, type RootFolder, type ScanCandidate } from '@/lib/movies-api'

const importNotes: Record<string, string> = {
  copy: 'Files are copied; originals stay in place.',
  hardlink: 'Files are hard-linked; originals stay in place.',
  move: 'Files are moved out of this folder.',
}

const label = (movie: Movie) => `${movie.metadata.title || 'Untitled'}${movie.metadata.year > 0 ? ` (${movie.metadata.year})` : ''}`

export function ScanDialog({
  movies,
  roots,
  importMode,
  onClose,
  onImported,
}: {
  movies: Movie[]
  roots: RootFolder[]
  importMode: string
  onClose: () => void
  onImported: (movie: Movie) => void
}) {
  const [rootId, setRootId] = useState(roots[0]?.id ?? '')
  // Candidates remember the root they were scanned from so imports never mix roots.
  const [scan, setScan] = useState<{ rootId: string; candidates: ScanCandidate[] } | null>(null)
  const [scanning, setScanning] = useState(false)
  const [scanError, setScanError] = useState('')
  const [matchText, setMatchText] = useState<Record<string, string>>({})
  const [imdbIds, setImdbIds] = useState<Record<string, string>>({})
  const [imported, setImported] = useState<Set<string>>(new Set())
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({})
  const [importing, setImporting] = useState<string[]>([])
  const controller = useRef<AbortController | null>(null)

  useEffect(() => () => controller.current?.abort(), [])

  const byLabel = useMemo(() => new Map(movies.map((movie) => [label(movie), movie])), [movies])
  const byId = useMemo(() => new Map(movies.map((movie) => [movie.id, movie])), [movies])

  const runScan = async () => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setScanning(true)
    setScanError('')
    try {
      const candidates = await moviesApi.scan(rootId, request.signal)
      if (request.signal.aborted) return
      setScan({ rootId, candidates })
      setMatchText({})
      setImdbIds({})
      setImported(new Set())
      setRowErrors({})
    } catch (cause) {
      if (!request.signal.aborted) setScanError(errorMessage(cause))
    } finally {
      if (!request.signal.aborted) setScanning(false)
    }
  }

  const target = (candidate: ScanCandidate) => {
    const text = matchText[candidate.path]
    return text === undefined ? byId.get(candidate.matchedMovieId ?? '') : byLabel.get(text)
  }
  const imdbText = (candidate: ScanCandidate) => (imdbIds[candidate.path] ?? candidate.imdbId ?? '').trim()
  // Only an ID the server accepts makes a file ready; other text is flagged on the field.
  const imdbOf = (candidate: ScanCandidate) => (imdbPattern.test(imdbText(candidate)) ? imdbText(candidate) : '')
  const isImported = (candidate: ScanCandidate) =>
    imported.has(candidate.path) || !!candidate.inLibrary
  // Files that were already in the catalog before this scan are summarised, not listed.
  const shown = (scan?.candidates ?? []).filter((candidate) => imported.has(candidate.path) || !isImported(candidate))
  const known = (scan?.candidates.length ?? 0) - shown.length
  const ready = shown.filter((candidate) => !isImported(candidate) && (target(candidate) || imdbOf(candidate)))

  const importOne = async (candidate: ScanCandidate) => {
    if (!scan) return false
    const movie = target(candidate)
    setRowErrors((previous) => ({ ...previous, [candidate.path]: '' }))
    try {
      const result = await moviesApi.importFile({ rootId: scan.rootId, path: candidate.path, movieId: movie?.id, imdbId: movie ? undefined : imdbOf(candidate) || undefined })
      onImported(result)
      setImported((previous) => new Set(previous).add(candidate.path))
      return true
    } catch (cause) {
      setRowErrors((previous) => ({ ...previous, [candidate.path]: errorMessage(cause) }))
      return false
    }
  }

  const importMany = async (list: ScanCandidate[]) => {
    setImporting(list.map((candidate) => candidate.path))
    let done = 0
    for (const candidate of list) if (await importOne(candidate)) done += 1
    setImporting([])
    if (done > 0) toast(`Imported ${pluralize(done, 'file')}`, { tone: 'success' })
  }

  return (
    <MovieDialog
      title="Scan a folder"
      description="Find movie files that are not in the catalog yet and import them."
      onClose={onClose}
      size="lg"
      footer={
        <>
          <p className={importMode === 'move' ? 'mr-auto text-[12.5px] text-signal' : 'mr-auto text-[12.5px] text-muted-foreground'}>{importNotes[importMode] ?? importNotes.copy}</p>
          <Button variant="ghost" onClick={onClose}>Done</Button>
        </>
      }
    >
      <div className="space-y-5">
        <form
          className="flex flex-wrap items-end gap-2"
          onSubmit={(event) => {
            event.preventDefault()
            void runScan()
          }}
        >
          <Field label="Root folder" htmlFor="scan-root" className="min-w-0 flex-1 basis-64">
            <Select
              id="scan-root"
              className="w-full"
              value={rootId}
              disabled={roots.length === 0}
              onChange={(event) => {
                setRootId(event.target.value)
                setScan(null)
              }}
            >
              {roots.length === 0 && <option value="">No root folders yet</option>}
              {roots.map((root) => <option key={root.id || root.path} value={root.id}>{root.path}</option>)}
            </Select>
          </Field>
          <Button type="submit" disabled={scanning || !rootId} className="w-[104px] max-sm:flex-1" busy={scanning}>
            {scan ? 'Rescan' : 'Scan'}
          </Button>
        </form>
        {roots.length === 0 && (
          <p className="text-[13px] text-muted-foreground">
            Add a root folder in <a href="#storage" className="text-foreground underline underline-offset-4">Storage & Paths</a> first.
          </p>
        )}

        {scanError && <ErrorNote onRetry={() => void runScan()}>{scanError}</ErrorNote>}

        {scanning && !scan ? (
          <div role="status" aria-label="Scanning" className="divide-y divide-border border-t border-border">
            {[0, 1, 2].map((item) => (
              <div key={item} className="space-y-2 py-3">
                <Skeleton className="h-3.5 w-1/3" />
                <Skeleton className="h-3 w-2/3" />
              </div>
            ))}
          </div>
        ) : scan && shown.length === 0 ? (
          <p className="text-[13px] text-muted-foreground">Every movie file in this folder is already in the catalog.</p>
        ) : scan ? (
          <div>
            <div className="flex min-h-9 items-center justify-between gap-3 pb-2">
              <p className="figures text-[13px] text-muted-foreground">
                {pluralize(shown.length, 'file')} to import{known > 0 && `, ${known} already in the catalog`}
              </p>
              {ready.length > 1 && (
                <Button size="sm" disabled={importing.length > 0} onClick={() => void importMany(ready)} busy={importing.length > 1}>
                  Import {ready.length} matched
                </Button>
              )}
            </div>
            <datalist id="scan-catalog">
              {movies.map((movie) => <option key={movie.id} value={label(movie)} />)}
            </datalist>
            <ul className="divide-y divide-border border-t border-border">
              {shown.map((candidate) => {
                const movie = target(candidate)
                const done = isImported(candidate)
                const busy = importing.includes(candidate.path)
                return (
                  <li key={candidate.path} className="space-y-2.5 py-3">
                    <div className="flex items-start justify-between gap-3">
                      <div className="min-w-0">
                        <p className="text-[13.5px] font-medium">
                          {candidate.title || 'Unknown title'}
                          {candidate.year > 0 && <span className="figures font-normal text-muted-foreground"> {candidate.year}</span>}
                        </p>
                        <p className="mt-0.5 text-[12.5px] text-muted-foreground">{[candidate.quality, formatBytes(candidate.size)].filter(Boolean).join(' · ')}</p>
                        <p className="mt-0.5 font-mono text-xs break-all text-faint-foreground">{candidate.path}</p>
                      </div>
                      <p className={done ? 'shrink-0 text-[13px] text-success' : movie || imdbOf(candidate) ? 'shrink-0 text-[13px] text-muted-foreground' : 'shrink-0 text-[13px] text-signal'}>
                        {done ? 'Imported' : movie || imdbOf(candidate) ? 'Ready' : 'Needs a match'}
                      </p>
                    </div>
                    {!done && (candidate.error || rowErrors[candidate.path]) && <p role="alert" className="text-[12.5px] text-destructive">{rowErrors[candidate.path] || candidate.error}</p>}
                    {!done && movie?.files?.some((file) => !file.missing) && <p className="text-[12.5px] text-signal">This movie already has a file. Importing permanently deletes the old one.</p>}
                    {!done && !movie && imdbText(candidate) !== '' && !imdbOf(candidate) && <p id={`scan-imdb-${candidate.path}`} className="text-[12.5px] text-destructive">IMDb ID must look like tt1234567.</p>}
                    {!done && (
                      <div className="flex flex-wrap items-center gap-2">
                        <Input
                          list="scan-catalog"
                          aria-label={`Catalog movie for ${candidate.path}`}
                          placeholder="Match to a catalog movie"
                          className="min-w-0 flex-1 basis-56"
                          value={matchText[candidate.path] ?? (movie ? label(movie) : '')}
                          onChange={(event) => setMatchText({ ...matchText, [candidate.path]: event.target.value })}
                        />
                        <Input
                          aria-label={`IMDb ID for ${candidate.path}`}
                          placeholder="or IMDb ID"
                          className="w-32 font-mono text-xs max-sm:flex-1"
                          disabled={Boolean(movie)}
                          aria-invalid={!movie && imdbText(candidate) !== '' && !imdbOf(candidate)}
                          aria-describedby={!movie && imdbText(candidate) !== '' && !imdbOf(candidate) ? `scan-imdb-${candidate.path}` : undefined}
                          value={movie ? '' : (imdbIds[candidate.path] ?? candidate.imdbId ?? '')}
                          onChange={(event) => setImdbIds({ ...imdbIds, [candidate.path]: event.target.value })}
                        />
                        <Button variant="outline" className="w-[92px]" disabled={importing.length > 0 || !(movie || imdbOf(candidate))} onClick={() => void importMany([candidate])} busy={busy}>
                          Import
                        </Button>
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
          </div>
        ) : null}
      </div>
    </MovieDialog>
  )
}
