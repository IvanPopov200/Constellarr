import { useEffect, useState } from 'react'
import { CheckIcon, RefreshCwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { musicApi, type Album, type Candidate, type MusicConfig } from '@/lib/music-api'
import { plural } from '@/components/music-shared'
import { BusyButton } from '@/components/music-ui'

// Scanning is read-only, so it runs as soon as the dialog opens; nothing moves until Import.
export function ImportDialog({ config, albums, onClose, onChanged, onFind }: { config: MusicConfig; albums: Map<string, Album>; onClose: () => void; onChanged: () => void; onFind: (query: string) => void }) {
  const [rootId, setRootId] = useState(config.rootFolders[0]?.id ?? '')
  const [attempt, setAttempt] = useState(0)
  const [candidates, setCandidates] = useState<Candidate[] | null>(null)
  const [error, setError] = useState('')
  const [imported, setImported] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState('')
  const [rowError, setRowError] = useState({ path: '', message: '' })
  const root = config.rootFolders.find((item) => item.id === rootId)

  useEffect(() => {
    if (!rootId) return
    const controller = new AbortController()
    musicApi
      .scan(rootId, controller.signal)
      .then(setCandidates)
      .catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
    return () => controller.abort()
  }, [rootId, attempt])

  const rescan = () => {
    setCandidates(null)
    setError('')
    setAttempt((current) => current + 1)
  }

  const importCandidate = async (candidate: Candidate) => {
    setBusy(candidate.path)
    setRowError({ path: '', message: '' })
    try {
      const path = root ? `${root.path.replace(/\/+$/, '')}/${candidate.path}` : candidate.path
      const album = await musicApi.importPath({ path, albumId: candidate.matchedAlbumId })
      setImported((current) => ({ ...current, [candidate.path]: album.title }))
      toast(`Imported ${album.title || candidate.album}`, { tone: 'success' })
      onChanged()
    } catch (cause) {
      setRowError({ path: candidate.path, message: errorMessage(cause) })
    } finally {
      setBusy('')
    }
  }

  return (
    <DialogShell open onClose={onClose} size="lg" title="Import from folder" description="Album folders that match your library can be imported in place.">
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-2">
          {config.rootFolders.length > 1 ? (
            <Select aria-label="Music folder" className="min-w-0 flex-1 font-mono text-xs" value={rootId} onChange={(event) => { setCandidates(null); setError(''); setRootId(event.target.value) }}>
              {config.rootFolders.map((item) => (
                <option key={item.id} value={item.id}>{item.path}</option>
              ))}
            </Select>
          ) : (
            <p className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground" title={root?.path}>{root?.path ?? 'No music folder is set up yet.'}</p>
          )}
          <Button size="sm" variant="ghost" disabled={!rootId || (candidates === null && !error)} onClick={rescan}>
            <RefreshCwIcon data-icon="inline-start" />
            Scan again
          </Button>
        </div>

        {!rootId ? (
          <EmptyState compact title="No music folder" description="Add a music folder in Settings › Storage first." />
        ) : error ? (
          <ErrorNote onRetry={rescan}>{error}</ErrorNote>
        ) : candidates === null ? (
          <SkeletonRows rows={4} label="Scanning folder" />
        ) : candidates.length === 0 ? (
          <EmptyState compact title="Everything is imported" description="No album folders here are missing from your library." />
        ) : (
          <ul className="-my-1 divide-y divide-border">
            {candidates.map((candidate) => {
              // Scans list every album folder; matches that already have files are shown as in the library.
              const done = imported[candidate.path] !== undefined || (albums.get(candidate.matchedAlbumId ?? '')?.size ?? 0) > 0
              const name = candidate.album || candidate.path
              return (
                <li key={candidate.path} className="flex flex-col gap-3 py-3.5 sm:flex-row sm:items-center sm:gap-4">
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <p className="text-[13.5px] leading-snug font-medium break-words">{name}</p>
                    <p className="figures text-xs text-muted-foreground">
                      {[candidate.artist, candidate.year || '', plural(candidate.tracks, 'file'), candidate.discs > 1 ? plural(candidate.discs, 'disc') : '', candidate.format?.toUpperCase(), candidate.size ? formatBytes(candidate.size) : ''].filter(Boolean).join(' · ')}
                    </p>
                    {candidate.error && <p className="text-xs text-signal">{candidate.error}</p>}
                    {!candidate.matchedAlbumId && !done && <p className="text-xs text-faint-foreground">Not in your library yet</p>}
                    {rowError.path === candidate.path && <p role="alert" className="text-xs text-destructive">{rowError.message}</p>}
                  </div>
                  {done ? (
                    <span className="flex min-w-24 items-center gap-1.5 text-[13px] text-muted-foreground">
                      <CheckIcon aria-hidden="true" className="size-4 text-success" />
                      In library
                    </span>
                  ) : candidate.matchedAlbumId ? (
                    <BusyButton size="sm" variant="outline" className="min-w-24 self-start sm:self-auto" busy={busy === candidate.path} disabled={busy !== ''} aria-label={`Import ${name}`} onClick={() => void importCandidate(candidate)}>
                      Import
                    </BusyButton>
                  ) : (
                    <Button size="sm" variant="ghost" className="min-w-24 self-start sm:self-auto" aria-label={`Find ${name} on MusicBrainz`} onClick={() => onFind([candidate.artist, candidate.album].filter(Boolean).join(' '))}>
                      Find album
                    </Button>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </div>
    </DialogShell>
  )
}
