import { useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Segmented } from '@/components/ui/tabs'
import { releaseProtocolOptions, releaseSourceFacts, useReleaseProtocol } from '@/lib/release-protocol'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, EmptyState, SkeletonRows } from '@/components/ui/feedback'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { musicApi, type Album, type MusicRelease } from '@/lib/music-api'
import { isActive } from '@/components/music-shared'
import { SourceError } from '@/components/music-ui'

function describe(release: MusicRelease) {
  const { decision } = release
  return [
    [decision.format?.toUpperCase() || 'Unknown format', decision.bitrateKbps ? `${decision.bitrateKbps} kbps` : ''].filter(Boolean).join(' '),
    release.size > 0 ? formatBytes(release.size) : '',
    formatAge(release.published),
    ...releaseSourceFacts(release),
  ].filter(Boolean)
}

// Backend results arrive best first; the first allowed release is the recommended pick.
export function ReleaseDialog({ album, canWrite, onClose, onQueued }: { album: Album; canWrite: boolean; onClose: () => void; onQueued: (release: MusicRelease) => void }) {
  const [releases, setReleases] = useState<MusicRelease[] | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [busy, setBusy] = useState('')
  const [confirming, setConfirming] = useState('')
  const [grabError, setGrabError] = useState({ id: '', message: '' })

  useEffect(() => {
    const controller = new AbortController()
    const search = canWrite ? musicApi.searchAlbum(album.id, controller.signal) : musicApi.releaseSearch('', album.id, controller.signal)
    search.then(setReleases).catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
    return () => controller.abort()
  }, [album.id, canWrite, attempt])

  const grab = async (release: MusicRelease) => {
    if (!release.decision.allowed && confirming !== release.id) return setConfirming(release.id)
    setBusy(release.id)
    setGrabError({ id: '', message: '' })
    try {
      await musicApi.grab(album.id, release.id, !release.decision.allowed)
      onQueued(release)
    } catch (cause) {
      setGrabError({ id: release.id, message: errorMessage(cause) })
      setBusy('')
    }
  }

  const retry = () => {
    setError('')
    setReleases(null)
    setAttempt((current) => current + 1)
  }

  const { filtered, mixed, protocol, setProtocol } = useReleaseProtocol(releases)
  const best = filtered.find((release) => release.decision.allowed)
  const downloading = isActive(album)

  return (
    <DialogShell open onClose={onClose} size="lg" title={`Releases for ${album.title}`} description={[album.artistName, album.year || ''].filter(Boolean).join(' · ')}>
      <div className="flex flex-col gap-4">
        {downloading && <Callout tone="warning">This album is already downloading. Cancel that download before choosing another release.</Callout>}
        {mixed && <Segmented size="sm" label="Release protocol" value={protocol} onChange={setProtocol} options={releaseProtocolOptions} className="self-start" />}
        {error ? (
          <SourceError service="your indexers" message={error} onRetry={retry} />
        ) : releases === null ? (
          <SkeletonRows rows={4} label="Searching indexers" />
        ) : releases.length === 0 ? (
          <EmptyState
            compact
            title="No releases found"
            description="No indexer has this album yet. Monitored albums are searched again automatically."
            action={
              <Button size="sm" variant="outline" onClick={retry}>
                Search again
              </Button>
            }
          />
        ) : (
          <ul className="-my-1 divide-y divide-border">
            {filtered.map((release) => {
              const reasons = release.decision.reasons ?? []
              const isBest = release === best
              const confirm = confirming === release.id
              const refused = !release.decision.allowed && !release.decision.overridable
              return (
                <li key={release.id} className="flex flex-col gap-3 py-3.5 sm:flex-row sm:items-start sm:gap-4">
                  <div className="min-w-0 flex-1 space-y-1">
                    <p className="text-[13.5px] leading-snug font-medium break-words">
                      {release.title}
                      {isBest && <span className="ml-2 text-xs font-medium text-muted-foreground">Best match</span>}
                    </p>
                    <p className="figures flex flex-wrap gap-x-2 text-xs text-muted-foreground [&>*+*]:before:mr-2 [&>*+*]:before:text-faint-foreground [&>*+*]:before:content-['·']">
                      {describe(release).map((part) => (
                        <span key={part}>{part}</span>
                      ))}
                    </p>
                    {reasons.length > 0 && <p className="text-xs text-signal first-letter:uppercase">{reasons.join(' · ')}</p>}
                    {confirm && <p className="text-xs text-foreground/80">Press Confirm to download it anyway.</p>}
                    {grabError.id === release.id && (
                      <p role="alert" className="text-xs text-destructive">
                        {grabError.message}
                      </p>
                    )}
                  </div>
                  {canWrite && (
                    <Button
                      size="sm"
                      variant={confirm ? 'destructive' : isBest ? 'default' : 'outline'}
                      className="min-w-24 shrink-0 self-start"
                      busy={busy === release.id}
                      disabled={busy !== '' || refused || downloading}
                      aria-label={`${confirm ? 'Confirm download of' : 'Download'} ${release.title}`}
                      onClick={() => void grab(release)}
                    >
                      {confirm ? 'Confirm' : 'Download'}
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
