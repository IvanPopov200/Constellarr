import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ChangeEvent, type ComponentProps, type ReactNode } from 'react'
import {
  BookmarkIcon,
  CheckIcon,
  ChevronRightIcon,
  DatabaseIcon,
  DownloadIcon,
  FileCogIcon,
  FolderIcon,
  FolderSearchIcon,
  HistoryIcon,
  LayoutGridIcon,
  ListIcon,
  MusicIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  TimerIcon,
  Trash2Icon,
} from 'lucide-react'
import { Badge, StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox, Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, LoadingState, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MediaHero, PosterGrid, PosterCard } from '@/components/ui/media'
import { PageHeader, SectionHeader, Toolbar } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { Segmented, Tabs, tabPanelProps } from '@/components/ui/tabs'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'
import {
  musicApi,
  type AddArtistInput,
  type Album,
  type AlbumResult,
  type Artist,
  type ArtistResult,
  type Candidate,
  type HistoryEntry,
  type MusicConfig,
  type MusicConnectionTests,
  type MusicRelease,
  type QualityProfile,
} from '@/lib/music-api'
import { clearRouteQuery, readRouteQuery, routeOf } from '@/lib/navigation'

type TabId = 'library' | 'wanted' | 'calendar' | 'history' | 'settings'
type CalendarEntry = Awaited<ReturnType<typeof musicApi.calendar>>[number]
type AlbumGroup = 'all' | 'album' | 'single' | 'other'

const statusLabels: Record<string, string> = {
  available: 'Available',
  downloading: 'Downloading',
  importing: 'Importing',
  paused: 'Paused',
  cancelled: 'Cancelled',
  wanted: 'Wanted',
  'cutoff-unmet': 'Below cutoff',
  'import-failed': 'Import failed',
  failed: 'Failed',
  unmonitored: 'Not monitored',
  imported: 'Imported',
  completed: 'Completed',
}

const statusVariants: Record<string, ComponentProps<typeof Badge>['variant']> = {
  available: 'success',
  completed: 'success',
  imported: 'success',
  downloading: 'info',
  importing: 'info',
  wanted: 'warning',
  paused: 'warning',
  'cutoff-unmet': 'warning',
  'import-failed': 'destructive',
  failed: 'destructive',
}

const monitorOptions = [
  { value: 'all', label: 'All releases' },
  { value: 'future', label: 'Future releases' },
  { value: 'missing', label: 'Missing releases' },
]

const importModes = ['copy', 'hardlink', 'move']
const knownFormats = ['flac', 'alac', 'wav', 'aiff', 'ape', 'dsd', 'wavpack', 'opus', 'vorbis', 'aac', 'mp3', 'wma']
const albumGroupLabels: Record<AlbumGroup, string> = { all: 'All', album: 'Albums', single: 'Singles & EPs', other: 'Live & other' }

const dotted = "[&>*+*]:before:mr-2 [&>*+*]:before:text-faint-foreground [&>*+*]:before:content-['·']"
const rowButton =
  'flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-white/[0.03] focus-visible:bg-white/[0.04] focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none focus-visible:ring-inset'

const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`

const albumGroup = (album: Album): AlbumGroup => (album.type === 'album' ? 'album' : album.type === 'ep' || album.type === 'single' ? 'single' : 'other')

const formatDuration = (ms: number) => (ms > 0 ? `${Math.floor(ms / 60_000)}:${String(Math.floor(ms / 1000) % 60).padStart(2, '0')}` : '–')

function queueTarget(protocol: string | undefined) {
  return protocol === 'torrent' ? { queue: 'Torrents', href: '#torrents' } : { queue: 'Usenet', href: '#usenet' }
}

function fileName(path: string) {
  return path.split('/').filter(Boolean).pop() ?? path
}

function useMusicPoll(load: (signal: AbortSignal) => Promise<unknown>, active = true) {
  useEffect(() => {
    if (!active) return
    const controller = new AbortController()
    let timer: number | undefined
    const tick = async () => {
      if (document.visibilityState === 'visible') await load(controller.signal)
      if (!controller.signal.aborted) timer = window.setTimeout(tick, 5000)
    }
    void tick()
    return () => {
      controller.abort()
      window.clearTimeout(timer)
    }
  }, [active, load])
}

function subscribeToHash(notify: () => void) {
  window.addEventListener('hashchange', notify)
  return () => window.removeEventListener('hashchange', notify)
}

function useMusicRoute() {
  return useSyncExternalStore(
    subscribeToHash,
    () => {
      const route = routeOf(window.location.hash)
      return !route || route === 'music'
    },
    () => true,
  )
}

function StatusBadge({ status }: { status: string }) {
  return <Badge variant={statusVariants[status] ?? 'neutral'}>{statusLabels[status] ?? status.replace(/[-_]/g, ' ')}</Badge>
}

// Automatic downloads are decided per album; the artist flag only adds new releases as they appear.
function describeMonitoring(artist: Artist, albums: Album[]) {
  const watching = artist.monitored && artist.monitorOption !== 'none'
  const monitored = albums.filter((album) => album.monitored).length
  const label = watching ? 'Watching for new releases' : monitored > 0 ? `${plural(monitored, 'album')} monitored` : 'Automatic downloads off'
  const albumsNote =
    albums.length === 0
      ? 'No albums have been loaded yet.'
      : monitored > 0
        ? `${monitored} of ${albums.length} albums are monitored${watching ? '.' : ' and still download automatically.'}`
        : 'No albums are monitored.'
  const summary = `${watching ? 'New releases are added and downloaded automatically.' : 'New releases are not added automatically.'} ${albumsNote}`
  return { watching, monitored, label, summary }
}

function ArtistBadge({ artist, albums }: { artist: Artist; albums: Album[] }) {
  if (artist.status !== 'unmonitored') return <StatusBadge status={artist.status} />
  return describeMonitoring(artist, albums).watching ? <Badge variant="info">Watching</Badge> : <Badge variant="neutral">Not monitored</Badge>
}

function coverUrl(albums: Album[]) {
  const withIds = albums.filter((album) => album.musicBrainzId)
  const studio = withIds.filter((album) => album.type === 'album')
  const best = (studio.length ? studio : withIds).reduce<Album | undefined>((top, album) => (!top || album.year > top.year ? album : top), undefined)
  return best ? musicApi.coverUrl(best.id) : null
}

function RowList({ children }: { children: ReactNode }) {
  return (
    <Card className="gap-0 py-0">
      <ul className="divide-y divide-border">{children}</ul>
    </Card>
  )
}

function RowsSkeleton() {
  return (
    <RowList>
      {[0, 1, 2, 3].map((row) => (
        <li key={row} className="flex items-center gap-3 px-4 py-3">
          <Skeleton className="h-9 flex-1" />
        </li>
      ))}
    </RowList>
  )
}

function SourceError({ title, message, hint, onRetry }: { title: string; message: string; hint?: string; onRetry?: () => void }) {
  const { can } = useAuth()
  const needsSetup = /not configured/i.test(message) && can(accessPermissions.settingsRead)
  return (
    <Callout
      tone="danger"
      title={title}
      action={
        <>
          {needsSetup && (
            <Button asChild size="sm" variant="outline">
              <a href="#connections">Open connections</a>
            </Button>
          )}
          {onRetry && (
            <Button size="sm" variant="outline" onClick={onRetry}>
              <RefreshCwIcon data-icon="inline-start" />
              Try again
            </Button>
          )}
        </>
      }
    >
      {message}
      {hint && <span className="mt-1 block text-muted-foreground">{hint}</span>}
    </Callout>
  )
}

function ReleaseRow({
  release,
  confirming,
  disabled,
  canWrite,
  downloading,
  onDownload,
  onConfirm,
  onCancel,
}: {
  release: MusicRelease
  confirming: boolean
  disabled: boolean
  canWrite: boolean
  downloading: boolean
  onDownload: () => void
  onConfirm: () => void
  onCancel: () => void
}) {
  const { decision } = release
  const quality = `${decision.format?.toUpperCase() || 'Unknown'}${decision.bitrateKbps ? ` · ${decision.bitrateKbps} kbps` : ''}`
  return (
    <li className="flex flex-col gap-3 px-4 py-3 sm:flex-row sm:items-start sm:justify-between">
      <div className="min-w-0 space-y-1.5">
        <p className="text-[13px] leading-snug font-medium break-words">{release.title}</p>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <Badge variant={decision.allowed ? 'success' : 'warning'}>{quality}</Badge>
          {release.size > 0 && <span className="font-mono tabular-nums">{formatBytes(release.size)}</span>}
          <span>{formatAge(release.published)}</span>
          <span>{release.protocol === 'torrent' ? `${release.source || 'Torrent'} · ${release.seeders ?? 0} seeders` : release.source || 'Usenet'}</span>
          <span className="tabular-nums">Score {decision.score}</span>
        </div>
        {decision.reasons?.length ? <p className="text-xs text-warning">{decision.reasons.join('; ')}</p> : null}
        {confirming && (
          <p className="flex flex-wrap items-center gap-2 text-xs text-warning">
            This release is below the profile requirements. Download it anyway?
            <Button size="xs" variant="outline" aria-label={`Confirm downloading ${release.title}`} disabled={disabled} onClick={onDownload}>
              Download anyway
            </Button>
            <Button size="xs" variant="ghost" onClick={onCancel}>
              Cancel
            </Button>
          </p>
        )}
      </div>
      <Button
        size="sm"
        variant={decision.allowed ? 'default' : 'outline'}
        className="shrink-0"
        disabled={disabled || !canWrite || downloading}
        title={!canWrite ? 'Downloading an album release requires the library.write permission' : downloading ? 'This album already has an active download.' : undefined}
        aria-label={decision.allowed ? `Download ${release.title}` : `Download rejected release ${release.title} anyway`}
        onClick={decision.allowed ? onDownload : onConfirm}
      >
        <DownloadIcon data-icon="inline-start" />
        {decision.allowed ? 'Download' : 'Download anyway'}
      </Button>
    </li>
  )
}

function ReleaseDialog({
  album,
  canWrite,
  downloading,
  onClose,
  onQueued,
}: {
  album: Album
  canWrite: boolean
  downloading: boolean
  onClose: () => void
  onQueued: (release: MusicRelease) => void
}) {
  const [releases, setReleases] = useState<MusicRelease[] | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, setConfirm] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    const search = canWrite ? musicApi.searchAlbum(album.id, controller.signal) : musicApi.releaseSearch('', album.id, controller.signal)
    search
      .then(setReleases)
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
    return () => controller.abort()
  }, [album.id, canWrite, attempt])

  const retry = () => {
    setReleases(null)
    setError('')
    setAttempt((current) => current + 1)
  }

  const download = async (release: MusicRelease) => {
    setBusy(true)
    setError('')
    try {
      await musicApi.grab(album.id, release.id, !release.decision.allowed)
      onQueued(release)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <DialogShell
      open
      onClose={onClose}
      size="lg"
      title="Choose a release"
      description={`${album.artistName || 'Unknown artist'} · ${album.title}${album.year ? ` (${album.year})` : ''}. Nothing downloads until you choose a release.`}
    >
      <div className="flex flex-col gap-4">
        {error && <SourceError title="Release search failed" message={error} onRetry={releases === null ? retry : undefined} />}
        {releases === null && !error && <LoadingState>Searching indexers…</LoadingState>}
        {releases?.length === 0 && (
          <EmptyState compact icon={SearchIcon} title="No releases found" description="No indexer returned a match for this album. Try again later or check your quality profile." />
        )}
        {releases && releases.length > 0 && (
          <RowList>
            {releases.map((release) => (
              <ReleaseRow
                key={release.id}
                release={release}
                confirming={confirm === release.id}
                disabled={busy}
                canWrite={canWrite}
                downloading={downloading}
                onDownload={() => void download(release)}
                onConfirm={() => setConfirm(release.id)}
                onCancel={() => setConfirm('')}
              />
            ))}
          </RowList>
        )}
      </div>
    </DialogShell>
  )
}

function AlbumPanel({
  albumId,
  config,
  canWrite,
  onChanged,
  onRemoved,
}: {
  albumId: string
  config: MusicConfig | null
  canWrite: boolean
  onChanged: () => void
  onRemoved: () => void
}) {
  const [album, setAlbum] = useState<Album | null>(null)
  const [history, setHistory] = useState<HistoryEntry[]>([])
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const [queued, setQueued] = useState<{ queue: string; href: string } | null>(null)
  const [busy, setBusy] = useState('')
  const [searching, setSearching] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [recycleFiles, setRecycleFiles] = useState(false)
  const { can } = useAuth()
  // The queue pages need downloads.read; without it the link would only redirect to the overview.
  const canReadQueue = can(accessPermissions.downloadsRead)

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const [detail, events] = await Promise.all([musicApi.album(albumId, signal), musicApi.albumHistory(albumId, signal)])
        if (signal?.aborted) return
        setAlbum(detail)
        setHistory(events)
      } catch (cause) {
        if (!signal?.aborted) setError(errorMessage(cause))
      }
    },
    [albumId],
  )

  useMusicPoll(load)

  const act = async (name: string, action: () => Promise<string | void>) => {
    setBusy(name)
    setError('')
    setSuccess('')
    setQueued(null)
    try {
      setSuccess((await action()) ?? '')
      await load()
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  const removeAlbum = async () => {
    setBusy('delete')
    setError('')
    try {
      await musicApi.removeAlbum(albumId, recycleFiles)
      onRemoved()
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy('')
    }
  }

  if (!album) return <div className="p-4">{error ? <ErrorNote>{error}</ErrorNote> : <Skeleton className="h-24 w-full" />}</div>

  const files = album.files ?? []
  const tracks = album.tracks ?? []
  const profile = config?.qualityProfiles.find((item) => item.id === album.profileId)
  const downloading = album.status === 'downloading' || album.status === 'importing'
  const rows =
    tracks.length > 0
      ? tracks.map((track) => ({
          key: track.id,
          number: `${track.disc > 1 ? `${track.disc}-` : ''}${String(track.number).padStart(2, '0')}`,
          title: track.title,
          duration: formatDuration(track.durationMs),
          detail: track.file ? `${track.file.format?.toUpperCase() || ''} ${track.file.bitrateKbps ? `${track.file.bitrateKbps} kbps` : ''}`.trim() : '',
          path: track.file?.path ?? '',
          missing: track.missing || !track.file,
        }))
      : files.map((file) => ({
          key: file.path,
          number: file.number ? String(file.number).padStart(2, '0') : '',
          title: file.trackTitle || fileName(file.path),
          duration: '–',
          detail: `${file.format?.toUpperCase() || ''} ${file.bitrateKbps ? `${file.bitrateKbps} kbps` : ''}`.trim(),
          path: file.path,
          missing: file.missing ?? false,
        }))
  const paths = rows.filter((row) => !row.missing && row.path)

  return (
    <div id={`album-${albumId}`} className="flex flex-col gap-4 bg-inset/50 px-4 py-4">
      {error && <ErrorNote>{error}</ErrorNote>}
      {success && (
        <Callout
          tone="success"
          action={
            canReadQueue && queued ? (
              <Button asChild size="sm" variant="outline">
                <a href={queued.href} aria-label={`View the queued download in ${queued.queue}`}>View download</a>
              </Button>
            ) : undefined
          }
        >
          {success}
        </Callout>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" disabled={busy !== ''} onClick={() => setSearching(true)}>
          <SearchIcon data-icon="inline-start" />
          Search releases
        </Button>
        <Button size="sm" variant="outline" disabled={busy !== '' || !canWrite} onClick={() => void act('refresh', async () => { await musicApi.refreshAlbum(album.id); return 'Metadata refreshed.' })}>
          {busy === 'refresh' ? <Spinner /> : <RefreshCwIcon data-icon="inline-start" />}
          Refresh metadata
        </Button>
        <Button
          size="sm"
          variant="outline"
          disabled={busy !== '' || !canWrite || files.length === 0}
          title={files.length === 0 ? 'No imported files to rename yet.' : undefined}
          aria-label={`Rename ${album.title} files on disk`}
          onClick={() =>
            void act('rename', async () => {
              const result = await musicApi.rename(album.id, false)
              if (result.files.length === 0) throw new Error('Nothing to rename with the current templates.')
              return `Renamed ${plural(result.files.length, 'file')}.`
            })
          }
        >
          {busy === 'rename' ? <Spinner /> : <PencilIcon data-icon="inline-start" />}
          Rename files
        </Button>
        <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive sm:ml-auto" disabled={busy !== '' || !canWrite} aria-expanded={confirmDelete} onClick={() => setConfirmDelete(true)}>
          <Trash2Icon data-icon="inline-start" />
          Remove from catalog
        </Button>
      </div>

      {confirmDelete && (
        <Callout
          tone="danger"
          title="Remove this album from the catalog?"
          action={
            <>
              <Button size="sm" variant="outline" onClick={() => setConfirmDelete(false)}>
                Cancel
              </Button>
              <Button size="sm" variant="destructive" disabled={busy !== '' || !canWrite} aria-label={`Remove ${album.title} from the catalog`} onClick={() => void removeAlbum()}>
                {busy === 'delete' ? <Spinner className="text-current" /> : <Trash2Icon data-icon="inline-start" />}
                Remove
              </Button>
            </>
          }
        >
          <p>Imported files stay on disk unless you recycle them.</p>
          <Checkbox className="mt-2" label="Move album files to .recycle" checked={recycleFiles} onChange={setRecycleFiles} />
        </Callout>
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        <Switch
          label="Download automatically"
          description={
            album.monitored
              ? 'Searches indexers and downloads releases for this album without asking again.'
              : 'Nothing is searched or downloaded automatically. Choose a release or turn this on.'
          }
          checked={album.monitored}
          disabled={busy !== '' || !canWrite}
          onChange={(next) =>
            void act('monitor', async () => {
              await musicApi.monitorAlbum(album.id, next, album.profileId)
              return next ? 'Automatic downloads turned on.' : 'Automatic downloads turned off.'
            })
          }
        />
        {config && config.qualityProfiles.length > 0 && (
          <Field label="Quality profile" hint={profile ? (profile.losslessOnly ? 'Lossless only' : profile.formats.join(' → ') || 'Any format') : undefined}>
            <Select
              value={album.profileId}
              disabled={!canWrite || busy !== ''}
              onChange={(event) =>
                void act('profile', async () => {
                  await musicApi.monitorAlbum(album.id, album.monitored, event.target.value)
                  return 'Quality profile updated.'
                })
              }
            >
              {config.qualityProfiles.map((item) => (
                <option key={item.id} value={item.id}>{item.name}</option>
              ))}
            </Select>
          </Field>
        )}
      </div>
      {album.error && <p role="alert" className="text-xs text-destructive">{album.error}</p>}

      <div>
        <p className="eyebrow mb-1">Tracks</p>
        {rows.length === 0 ? (
          <p className="py-2 text-[13px] text-muted-foreground">No tracklist yet. Refresh metadata or import a release.</p>
        ) : (
          <ul className="divide-y divide-border">
            {rows.map((row) => (
              <li key={row.key} className="grid grid-cols-[2.25rem_minmax(0,1fr)_auto] items-baseline gap-x-3 gap-y-0.5 py-2 text-[13px] sm:grid-cols-[2.25rem_minmax(0,1fr)_3.5rem_9rem]">
                <span className="font-mono text-xs text-faint-foreground tabular-nums">{row.number}</span>
                <span className="break-words" title={row.path || undefined}>{row.title}</span>
                <span className="text-xs text-muted-foreground tabular-nums">{row.duration}</span>
                <span className={`col-span-2 col-start-2 text-xs sm:col-span-1 sm:col-start-auto sm:text-right ${row.missing ? 'text-warning' : 'text-muted-foreground'}`}>
                  {row.missing ? 'No file yet' : row.detail || 'Downloaded'}
                </span>
              </li>
            ))}
          </ul>
        )}
      </div>

      {paths.length > 0 && (
        <Disclosure title="File paths">
          <ul className="flex flex-col gap-1 font-mono text-xs break-all text-muted-foreground">
            {paths.map((row) => (
              <li key={`path-${row.key}`}>{row.path}</li>
            ))}
          </ul>
        </Disclosure>
      )}
      {history.length > 0 && (
        <Disclosure title={`History (${history.length})`}>
          <ul className="flex flex-col gap-1.5 text-xs text-muted-foreground">
            {history.slice(0, 8).map((entry) => (
              <li key={entry.id}>
                <span className="tabular-nums">{new Date(entry.createdAt).toLocaleString()}</span> · {entry.type} · {entry.message}
              </li>
            ))}
          </ul>
        </Disclosure>
      )}

      {searching && (
        <ReleaseDialog
          album={album}
          canWrite={canWrite}
          downloading={downloading}
          onClose={() => setSearching(false)}
          onQueued={(release) => {
            setSearching(false)
            setSuccess(`Download queued: ${release.title}`)
            setQueued(queueTarget(release.protocol))
            void load()
            onChanged()
          }}
        />
      )}
    </div>
  )
}

const scrollIntoView = (node: HTMLElement | null) => node?.scrollIntoView({ block: 'center' })

function ArtistSheet({
  artist,
  albums,
  config,
  focusAlbum,
  canWrite,
  onClose,
  onChanged,
}: {
  artist: Artist
  albums: Album[]
  config: MusicConfig | null
  focusAlbum?: string
  canWrite: boolean
  onClose: () => void
  onChanged: () => void
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const [expanded, setExpanded] = useState<string | null>(focusAlbum ?? null)
  const focused = albums.find((album) => album.id === focusAlbum)
  const [group, setGroup] = useState<AlbumGroup>(() => (focused || albums.length <= 10 || !albums.some((album) => album.type === 'album') ? 'all' : 'album'))
  const { watching, label, summary } = describeMonitoring(artist, albums)
  const counts = { all: albums.length, album: 0, single: 0, other: 0 }
  for (const album of albums) counts[albumGroup(album)]++
  const visible = useMemo(
    () => albums.filter((album) => group === 'all' || albumGroup(album) === group).sort((a, b) => b.year - a.year || a.title.localeCompare(b.title)),
    [albums, group],
  )
  const inLibrary = albums.filter((album) => album.size > 0).length

  const run = async (action: () => Promise<unknown>, message: string) => {
    setBusy(true)
    setError('')
    setSuccess('')
    try {
      await action()
      setSuccess(message)
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  const setMonitoring = (on: boolean, option: string) =>
    run(() => musicApi.monitorArtist(artist.id, on, option), on ? `Watching ${artist.name} for new releases.` : `Stopped watching ${artist.name} for new releases.`)

  return (
    <DialogShell
      open
      onClose={onClose}
      variant="sheet"
      size="lg"
      title={artist.name}
      header={
        <MediaHero
          square
          kind="music"
          title={artist.name}
          poster={coverUrl(albums)}
          eyebrow={artist.type || 'Artist'}
          meta={
            <>
              <span>{plural(albums.length, 'album')}</span>
              {inLibrary > 0 && <span>{inLibrary} in library</span>}
              {artist.country && <span>{artist.country}</span>}
              {artist.disambiguation && <span>{artist.disambiguation}</span>}
            </>
          }
          badges={
            <>
              {artist.status !== 'unmonitored' && <StatusBadge status={artist.status} />}
              <Badge variant={watching ? 'success' : 'neutral'}>{label}</Badge>
            </>
          }
          actions={
            <>
              <Switch
                className="items-center gap-3"
                label="Watch for new releases"
                checked={watching}
                disabled={busy || !canWrite}
                onChange={(next) => void setMonitoring(next, artist.monitorOption === 'none' ? 'all' : artist.monitorOption)}
              />
              {watching && (
                <Select
                  className="w-44"
                  aria-label="Releases to download"
                  value={artist.monitorOption}
                  disabled={busy || !canWrite}
                  onChange={(event) => void run(() => musicApi.monitorArtist(artist.id, true, event.target.value), 'Releases to download updated.')}
                >
                  {monitorOptions.map((option) => (
                    <option key={option.value} value={option.value}>{option.label}</option>
                  ))}
                </Select>
              )}
              <Button size="sm" variant="outline" disabled={busy || !canWrite || !artist.musicBrainzId} onClick={() => void run(() => musicApi.refreshArtist(artist.id), `Metadata refreshed for ${artist.name}.`)}>
                {busy ? <Spinner /> : <RefreshCwIcon data-icon="inline-start" />}
                Refresh metadata
              </Button>
            </>
          }
        />
      }
    >
      <div className="flex flex-col gap-5">
        {error && <ErrorNote>{error}</ErrorNote>}
        {success && <Callout tone="success">{success}</Callout>}
        {!canWrite && <Callout tone="info">Your account can browse this library but not change it.</Callout>}
        <p className="text-[13px] leading-relaxed text-muted-foreground">{summary}</p>
        <SectionHeader
          title="Albums"
          description="Open an album to see tracks, search for releases, or change its settings."
          action={
            albums.length > 0 && (
              <Segmented
                label="Release type"
                size="sm"
                value={group}
                onChange={setGroup}
                options={(Object.keys(albumGroupLabels) as AlbumGroup[]).filter((key) => key === 'all' || counts[key] > 0).map((key) => ({ value: key, label: `${albumGroupLabels[key]} ${counts[key]}` }))}
              />
            )
          }
        />
        {albums.length === 0 ? (
          <EmptyState
            icon={MusicIcon}
            title="No albums yet"
            description="This artist was added without a discography. Refresh metadata to load its albums from MusicBrainz, then choose which ones to download."
            action={
              <Button size="sm" variant="outline" disabled={busy || !canWrite || !artist.musicBrainzId} onClick={() => void run(() => musicApi.refreshArtist(artist.id), `Metadata refreshed for ${artist.name}.`)}>
                <RefreshCwIcon data-icon="inline-start" />
                Refresh metadata
              </Button>
            }
          />
        ) : (
          <RowList>
            {visible.map((album) => {
              const open = expanded === album.id
              return (
                <li key={album.id} ref={album.id === focusAlbum ? scrollIntoView : undefined}>
                  <button type="button" className={`${rowButton} items-start`} aria-expanded={open} aria-controls={`album-${album.id}`} onClick={() => setExpanded(open ? null : album.id)}>
                    <ChevronRightIcon aria-hidden="true" className={`mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform duration-200 ${open ? 'rotate-90' : ''}`} />
                    <span className="min-w-0 flex-1">
                      <span className="block text-[13.5px] leading-snug font-medium break-words">{album.title}</span>
                      <span className={`mt-0.5 flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground capitalize ${dotted}`}>
                        {album.year > 0 && <span>{album.year}</span>}
                        <span>{album.type || 'album'}</span>
                        {album.size > 0 && <span className="normal-case tabular-nums">{formatBytes(album.size)}</span>}
                      </span>
                    </span>
                    <span className="flex shrink-0 flex-col items-end gap-1 sm:flex-row sm:items-center">
                      {album.monitored && (
                        <BookmarkIcon aria-label="Monitored" role="img" className="size-4 fill-section/30 text-section" />
                      )}
                      {album.format && <Badge variant="outline">{album.format.toUpperCase()}</Badge>}
                      <StatusBadge status={album.status} />
                    </span>
                  </button>
                  {open && <AlbumPanel albumId={album.id} config={config} canWrite={canWrite} onChanged={onChanged} onRemoved={() => { setExpanded(null); onChanged() }} />}
                </li>
              )
            })}
          </RowList>
        )}
      </div>
    </DialogShell>
  )
}

function DiscoverDialog({
  config,
  knownArtists,
  canWrite,
  onClose,
  onChanged,
}: {
  config: MusicConfig
  knownArtists: Artist[]
  canWrite: boolean
  onClose: () => void
  onChanged: () => void
}) {
  const [query, setQuery] = useState('')
  const [artists, setArtists] = useState<ArtistResult[] | null>(null)
  const [albums, setAlbums] = useState<AlbumResult[]>([])
  const [view, setView] = useState<'artists' | 'albums'>('artists')
  const [monitored, setMonitored] = useState(false)
  const [monitorOption, setMonitorOption] = useState('all')
  const [profileId, setProfileId] = useState(config.defaultProfileId)
  const [rootId, setRootId] = useState(config.rootFolders[0]?.id ?? '')
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const [busy, setBusy] = useState('')

  const markInLibrary = (artistId: string, albumId?: string) => {
    setArtists((current) => current?.map((entry) => (entry.musicBrainzId === artistId ? { ...entry, inLibrary: true } : entry)) ?? null)
    if (albumId) setAlbums((current) => current.map((entry) => (entry.musicBrainzId === albumId ? { ...entry, inLibrary: true } : entry)))
  }

  const search = async () => {
    if (!query.trim()) return
    setBusy('search')
    setError('')
    setSuccess('')
    try {
      const result = await musicApi.discover(query.trim())
      setArtists(result.artists ?? [])
      setAlbums(result.albums ?? [])
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  const addedNote = `Automatic downloads are ${monitored ? 'on' : 'off'}${monitored ? '' : ', so nothing downloads until you choose a release'}.`

  const addArtist = async (artist: ArtistResult) => {
    if (artist.inLibrary || busy !== '') return
    setBusy(`artist:${artist.musicBrainzId}`)
    setError('')
    setSuccess('')
    try {
      // With automatic downloads off the artist must not pick up monitored albums, so the release option is "none".
      const added = await musicApi.addArtist({ musicBrainzId: artist.musicBrainzId, name: artist.name, monitored, monitorOption: monitored ? monitorOption : 'none', profileId, rootId } satisfies AddArtistInput)
      // Unmonitored albums still need to be in the catalog so they can be chosen by hand.
      if (!monitored) await musicApi.refreshArtist(added.id).catch(() => undefined)
      markInLibrary(artist.musicBrainzId)
      setSuccess(`Added ${artist.name}. ${addedNote}`)
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  const addAlbum = async (result: AlbumResult) => {
    if (result.inLibrary || busy !== '') return
    setBusy(`album:${result.musicBrainzId}`)
    setError('')
    setSuccess('')
    try {
      // Album-only adds leave the rest of a new artist’s discography unselected.
      const existing = knownArtists.find((artist) => artist.musicBrainzId === result.artistId)
      const artist =
        existing ??
        (await musicApi.addArtist({ musicBrainzId: result.artistId, name: result.artistName, monitored, monitorOption: 'none', profileId, rootId }))
      await musicApi.addAlbum({ artistId: artist.id, musicBrainzId: result.musicBrainzId, title: result.title, year: result.year, monitored, profileId, rootId })
      markInLibrary(result.artistId, result.musicBrainzId)
      setSuccess(`Added ${result.title}. ${addedNote}`)
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  const profile = config.qualityProfiles.find((item) => item.id === profileId)
  const root = config.rootFolders.find((item) => item.id === rootId)
  const results = view === 'artists' ? artists : albums

  return (
    <DialogShell open onClose={onClose} size="lg" title="Add music" description="Search MusicBrainz for an artist or album to add to your library.">
      <div className="flex flex-col gap-4">
        <form
          className="flex gap-2"
          onSubmit={(event) => {
            event.preventDefault()
            void search()
          }}
        >
          <Input autoFocus value={query} placeholder="Artist or album" aria-label="Search MusicBrainz" onChange={(event) => setQuery(event.target.value)} />
          <Button type="submit" disabled={busy !== '' || !query.trim()}>
            {busy === 'search' ? <Spinner className="text-current" /> : <SearchIcon data-icon="inline-start" />}
            Search
          </Button>
        </form>

        <Disclosure
          title="Add options"
          description={`${monitored ? 'Automatic downloads on' : 'Automatic downloads off'} · ${profile?.name ?? 'No profile'} · ${root ? fileName(root.path) : 'No folder'}`}
        >
          <div className="grid gap-4 sm:grid-cols-2">
            <Switch
              className="sm:col-span-2"
              label="Download automatically"
              description={
                monitored
                  ? 'Added entries are searched and downloaded automatically when a release matches.'
                  : 'Added entries stay in the library with automatic downloads off until you choose a release.'
              }
              checked={monitored}
              onChange={setMonitored}
            />
            {monitored && (
              <Field label="Releases to download">
                <Select value={monitorOption} onChange={(event) => setMonitorOption(event.target.value)}>
                  {monitorOptions.map((option) => (
                    <option key={option.value} value={option.value}>{option.label}</option>
                  ))}
                </Select>
              </Field>
            )}
            <Field label="Quality profile">
              <Select value={profileId} onChange={(event) => setProfileId(event.target.value)}>
                {config.qualityProfiles.map((item) => (
                  <option key={item.id} value={item.id}>{item.name}</option>
                ))}
              </Select>
            </Field>
            <Field label="Root folder">
              <Select value={rootId} onChange={(event) => setRootId(event.target.value)}>
                {config.rootFolders.map((item) => (
                  <option key={item.id} value={item.id}>{item.path}</option>
                ))}
              </Select>
            </Field>
          </div>
        </Disclosure>

        {error && (
          <SourceError
            title="Couldn't reach MusicBrainz"
            message={error}
            hint="MusicBrainz is a free public service that limits requests and is sometimes unavailable. Try again in a moment."
            onRetry={() => void search()}
          />
        )}
        {success && <Callout tone="success">{success}</Callout>}

        {artists === null ? (
          !error && <EmptyState compact icon={SearchIcon} title="Search MusicBrainz" description="Results include artists and albums. Add a single album or an artist’s full catalog." />
        ) : (
          <>
            <Segmented
              label="Result type"
              value={view}
              onChange={setView}
              options={[
                { value: 'artists', label: `Artists ${artists.length}` },
                { value: 'albums', label: `Albums ${albums.length}` },
              ]}
            />
            {results?.length === 0 ? (
              <EmptyState compact icon={SearchIcon} title={`No ${view} found`} description={`Nothing matched “${query.trim()}”. Check the spelling or try fewer words.`} />
            ) : view === 'artists' ? (
              <RowList>
                {artists.map((artist) => (
                  <li key={artist.musicBrainzId} className="flex items-center gap-3 px-4 py-3">
                    <div className="min-w-0 flex-1">
                      <p className="text-[13.5px] leading-snug font-medium break-words">{artist.name}</p>
                      <p className="text-xs text-muted-foreground">{[artist.type, artist.country, artist.disambiguation].filter(Boolean).join(' · ') || 'Artist'}</p>
                    </div>
                    <AddButton name={artist.name} added={artist.inLibrary} busy={busy} loading={busy === `artist:${artist.musicBrainzId}`} disabled={!canWrite} onAdd={() => void addArtist(artist)} />
                  </li>
                ))}
              </RowList>
            ) : (
              <RowList>
                {albums.map((album) => (
                  <li key={album.musicBrainzId} className="flex items-center gap-3 px-4 py-3">
                    <div className="min-w-0 flex-1">
                      <p className="text-[13.5px] leading-snug font-medium break-words">{album.title}</p>
                      <p className="text-xs text-muted-foreground capitalize">{[album.artistName, album.year || '', album.type].filter(Boolean).join(' · ')}</p>
                    </div>
                    <AddButton name={album.title} added={album.inLibrary} busy={busy} loading={busy === `album:${album.musicBrainzId}`} disabled={!canWrite} onAdd={() => void addAlbum(album)} />
                  </li>
                ))}
              </RowList>
            )}
          </>
        )}
      </div>
    </DialogShell>
  )
}

function AddButton({ name, added, busy, loading, disabled, onAdd }: { name: string; added?: boolean; busy: string; loading: boolean; disabled: boolean; onAdd: () => void }) {
  return (
    <Button
      size="sm"
      variant={added ? 'ghost' : 'outline'}
      className="shrink-0"
      disabled={busy !== '' || disabled || added}
      aria-label={added ? `${name} is already in the library` : `Add ${name} to the library`}
      onClick={onAdd}
    >
      {loading ? <Spinner /> : added ? <CheckIcon data-icon="inline-start" /> : <PlusIcon data-icon="inline-start" />}
      {added ? 'Added' : 'Add'}
    </Button>
  )
}

function ScanDialog({
  config,
  canWrite,
  onClose,
  onChanged,
}: {
  config: MusicConfig
  canWrite: boolean
  onClose: () => void
  onChanged: () => void
}) {
  const [rootId, setRootId] = useState(config.rootFolders[0]?.id ?? '')
  const [candidates, setCandidates] = useState<Candidate[] | null>(null)
  const [imported, setImported] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const [busy, setBusy] = useState('')

  const scan = async () => {
    setBusy('scan')
    setError('')
    setSuccess('')
    try {
      setCandidates(await musicApi.scan(rootId))
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  const importCandidate = async (candidate: Candidate) => {
    setBusy(candidate.path)
    setError('')
    setSuccess('')
    try {
      const root = config.rootFolders.find((item) => item.id === rootId)
      const path = root ? `${root.path.replace(/\/+$/, '')}/${candidate.path}` : candidate.path
      const album = await musicApi.importPath({ path, albumId: candidate.matchedAlbumId })
      setImported((current) => ({ ...current, [candidate.path]: album.title || 'the matched album' }))
      setSuccess(`Imported ${candidate.album || candidate.path} into ${album.title || 'the matched album'}.`)
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  return (
    <DialogShell
      open
      onClose={onClose}
      size="lg"
      title="Scan library"
      description="Match folders in a music root against the catalog. Scanning is read-only and nothing imports until you press Import."
    >
      <div className="flex flex-col gap-4">
        {error && <ErrorNote>{error}</ErrorNote>}
        {success && <Callout tone="success">{success}</Callout>}
        <div className="flex flex-wrap items-end gap-2">
          <Field label="Music root folder" className="min-w-56 flex-1">
            <Select value={rootId} onChange={(event) => setRootId(event.target.value)}>
              {config.rootFolders.length === 0 && <option value="">No music root folders configured</option>}
              {config.rootFolders.map((root) => (
                <option key={root.id} value={root.id}>{root.path}</option>
              ))}
            </Select>
          </Field>
          <Button disabled={busy !== '' || !canWrite || !rootId} onClick={() => void scan()}>
            {busy === 'scan' ? <Spinner className="text-current" /> : <FolderSearchIcon data-icon="inline-start" />}
            {candidates === null ? 'Scan folder' : 'Scan again'}
          </Button>
        </div>
        {candidates === null ? (
          <EmptyState
            compact
            icon={FolderSearchIcon}
            title="Nothing scanned yet"
            description="Choose a root folder and scan to list album folders that are not in the library yet. Folders matched to a catalog album can be imported; unmatched folders need the album added first."
          />
        ) : candidates.length === 0 ? (
          <EmptyState compact icon={FolderSearchIcon} title="No album folders found" description="This root has no folders that are missing from the library." />
        ) : (
          <RowList>
            {candidates.map((candidate) => (
              <li key={candidate.path} className="flex flex-col gap-3 px-4 py-3 sm:flex-row sm:items-start sm:justify-between">
                <div className="min-w-0 space-y-1">
                  <p className="text-[13.5px] leading-snug font-medium break-words">{candidate.album || candidate.path}</p>
                  <p className="text-xs text-muted-foreground">
                    {[candidate.artist, candidate.year || '', plural(candidate.tracks, 'file'), plural(candidate.discs, 'disc'), candidate.format?.toUpperCase()].filter(Boolean).join(' · ')}
                    {candidate.size ? <span className="font-mono tabular-nums"> · {formatBytes(candidate.size)}</span> : null}
                  </p>
                  {candidate.error && <p className="text-xs text-warning">{candidate.error}</p>}
                  {imported[candidate.path] ? (
                    <p className="text-xs text-success">Imported into {imported[candidate.path]}</p>
                  ) : !candidate.matchedAlbumId ? (
                    <p className="text-xs text-warning">No catalog match. Add the album first, then scan again to import these files.</p>
                  ) : null}
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  className="shrink-0"
                  disabled={busy !== '' || !canWrite || !candidate.matchedAlbumId || Boolean(imported[candidate.path])}
                  aria-label={candidate.matchedAlbumId ? `Import ${candidate.album || candidate.path} into the matched album` : `${candidate.album || candidate.path} has no matched album to import into`}
                  onClick={() => void importCandidate(candidate)}
                >
                  {busy === candidate.path ? <Spinner /> : <DownloadIcon data-icon="inline-start" />}
                  {imported[candidate.path] ? 'Imported' : 'Import'}
                </Button>
              </li>
            ))}
          </RowList>
        )}
      </div>
    </DialogShell>
  )
}

function ProfileRow({
  profile,
  canWrite,
  onChange,
  onRemove,
}: {
  profile: QualityProfile
  canWrite: boolean
  onChange: (next: QualityProfile) => void
  onRemove: () => void
}) {
  return (
    <li className="flex flex-col gap-4 py-4 first:pt-0">
      <div className="grid gap-4 sm:grid-cols-[repeat(3,minmax(0,1fr))_auto] sm:items-end">
        <Field label="Name">
          <Input value={profile.name} disabled={!canWrite} onChange={(event) => onChange({ ...profile, name: event.target.value })} />
        </Field>
        <Field label="Cutoff format">
          <Input value={profile.cutoff} placeholder="flac" disabled={!canWrite} onChange={(event) => onChange({ ...profile, cutoff: event.target.value })} />
        </Field>
        <Field label="Minimum bitrate (kbps)">
          <Input type="number" min={0} value={profile.minBitrateKbps} disabled={!canWrite} onChange={(event) => onChange({ ...profile, minBitrateKbps: Number(event.target.value) })} />
        </Field>
        <Button type="button" size="icon" variant="ghost" className="justify-self-end" disabled={!canWrite} onClick={onRemove} aria-label={`Remove quality profile ${profile.name || 'without a name'}`}>
          <Trash2Icon />
        </Button>
      </div>
      <div className="flex flex-wrap gap-x-6 gap-y-3">
        <Checkbox label="Lossless only" checked={profile.losslessOnly} disabled={!canWrite} onChange={(checked) => onChange({ ...profile, losslessOnly: checked })} />
        <Checkbox label="Allow upgrades" description="Download a better release when one matches." checked={profile.upgrade} disabled={!canWrite} onChange={(checked) => onChange({ ...profile, upgrade: checked })} />
      </div>
      <div role="group" aria-label={`Accepted formats for ${profile.name || 'profile'}`} className="flex flex-wrap gap-1.5">
        {knownFormats.map((format) => {
          const active = profile.formats.includes(format)
          return (
            <button
              key={format}
              type="button"
              aria-pressed={active}
              disabled={!canWrite}
              className={`rounded-md border px-2 py-0.5 text-[11px] font-semibold transition-colors focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none disabled:opacity-50 ${active ? 'border-primary/40 bg-primary/14 text-primary' : 'border-border text-muted-foreground hover:text-foreground'}`}
              onClick={() => onChange({ ...profile, formats: active ? profile.formats.filter((item) => item !== format) : [...profile.formats, format] })}
            >
              {format.toUpperCase()}
            </button>
          )
        })}
      </div>
    </li>
  )
}

function TestResults({ tests }: { tests: MusicConnectionTests }) {
  const rows = [
    { name: 'MusicBrainz', result: tests.musicBrainz },
    { name: 'Release indexer', result: tests.indexer },
    { name: 'ffprobe', result: tests.ffprobe },
  ]
  return (
    <ul role="status" className="well flex flex-col gap-2 p-3 text-xs">
      {rows.map(({ name, result }) => (
        <li key={name}>
          <StatusDot tone={result.ok ? 'success' : 'destructive'}>
            <span className="text-foreground">{name}</span>
            <span className="text-muted-foreground">{result.ok ? 'working' : result.error || 'failed'}</span>
          </StatusDot>
        </li>
      ))}
    </ul>
  )
}

type Section = 'all' | 'connections' | 'storage'
type FieldKey = 'musicBrainzURL' | 'coverArtURL' | 'folderTemplate' | 'fileTemplate' | 'ffprobePath' | 'importMode'
type NumberKey = 'musicBrainzRateMs' | 'pollMinutes' | 'searchHours'

function SettingsPanel({ config, canWrite, section = 'all', onSaved }: { config: MusicConfig; canWrite: boolean; section?: Section; onSaved: () => void }) {
  const [draft, setDraft] = useState<MusicConfig>(config)
  const [tests, setTests] = useState<MusicConnectionTests | null>(null)
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const [busy, setBusy] = useState('')
  // Polling reloads the stored config; a draft with unsaved edits is never overwritten by a refresh.
  const baseline = useRef(config)

  useEffect(() => {
    const previous = baseline.current
    baseline.current = config
    setDraft((current) => (JSON.stringify(current) === JSON.stringify(previous) ? config : current))
  }, [config])

  const dirty = JSON.stringify(draft) !== JSON.stringify(config)
  const showConnections = section !== 'storage'
  const showStorage = section !== 'connections'
  const text = (key: FieldKey) => ({
    value: draft[key],
    disabled: !canWrite,
    onChange: (event: ChangeEvent<HTMLInputElement | HTMLSelectElement>) => setDraft({ ...draft, [key]: event.target.value }),
  })
  const number = (key: NumberKey) => ({
    type: 'number',
    min: 0,
    value: draft[key],
    disabled: !canWrite,
    onChange: (event: ChangeEvent<HTMLInputElement>) => setDraft({ ...draft, [key]: Number(event.target.value) }),
  })
  const setRoot = (index: number, patch: Partial<MusicConfig['rootFolders'][number]>) =>
    setDraft({ ...draft, rootFolders: draft.rootFolders.map((root, i) => (i === index ? { ...root, ...patch } : root)) })
  const setProfile = (index: number, next: QualityProfile) =>
    setDraft({ ...draft, qualityProfiles: draft.qualityProfiles.map((profile, i) => (i === index ? next : profile)) })

  const run = async (name: string, action: () => Promise<void>) => {
    setBusy(name)
    setError('')
    setSuccess('')
    try {
      await action()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  const save = () =>
    run('save', async () => {
      await musicApi.saveConfig(draft)
      setSuccess('Music settings saved. New imports and scheduled searches use this configuration.')
      onSaved()
    })

  const test = () => run('test', async () => setTests(await musicApi.testConfig()))

  const metadataBadge = tests ? (
    <Badge variant={tests.musicBrainz.ok ? 'success' : 'destructive'}>{tests.musicBrainz.ok ? 'Reachable' : 'Unreachable'}</Badge>
  ) : (
    <Badge variant={config.musicBrainzReady ? 'neutral' : 'warning'}>{config.musicBrainzReady ? 'Not tested' : 'Setup needed'}</Badge>
  )

  return (
    <form
      className="flex flex-col gap-5"
      onSubmit={(event) => {
        event.preventDefault()
        void save()
      }}
    >
      {error && <ErrorNote>{error}</ErrorNote>}
      {success && <Callout tone="success">{success}</Callout>}
      <div className="grid gap-5 lg:grid-cols-2">
        {showConnections && (
          <Card>
            <CardHeader>
              <CardTitle>
                <DatabaseIcon />
                Music metadata · MusicBrainz
              </CardTitle>
              <CardAction>{metadataBadge}</CardAction>
              <CardDescription>Artist, album, and cover art details for the music library.</CardDescription>
            </CardHeader>
            <CardContent className="gap-4">
              <Field label="MusicBrainz API URL">
                <Input {...text('musicBrainzURL')} />
              </Field>
              <Field label="Cover Art Archive URL" hint="Leave empty to turn cover art off.">
                <Input {...text('coverArtURL')} />
              </Field>
              <Disclosure title="Advanced: request pacing">
                <Field label="Delay between requests (ms)" hint="MusicBrainz asks clients to stay near one request per second.">
                  <Input {...number('musicBrainzRateMs')} />
                </Field>
              </Disclosure>
              {tests && <TestResults tests={tests} />}
            </CardContent>
          </Card>
        )}

        {showConnections && (
          <Card>
            <CardHeader>
              <CardTitle>
                <TimerIcon />
                Music automation
              </CardTitle>
              <CardAction>
                <Badge variant="neutral">Every {draft.pollMinutes} min</Badge>
              </CardAction>
              <CardDescription>How often indexers are checked for albums with automatic downloads on.</CardDescription>
            </CardHeader>
            <CardContent className="gap-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Check indexer feeds (minutes)">
                  <Input {...number('pollMinutes')} min={1} />
                </Field>
                <Field label="Search wanted albums (hours)">
                  <Input {...number('searchHours')} min={1} />
                </Field>
              </div>
              <Switch label="Retry failed releases" description="Try another candidate when a download fails." checked={draft.retryFailed} disabled={!canWrite} onChange={(checked) => setDraft({ ...draft, retryFailed: checked })} />
            </CardContent>
          </Card>
        )}

        {showStorage && (
          <Card>
            <CardHeader>
              <CardTitle>
                <FolderIcon />
                Music library folders
              </CardTitle>
              <CardAction>
                <Badge variant={draft.rootFolders.length ? 'neutral' : 'warning'}>{draft.rootFolders.length ? plural(draft.rootFolders.length, 'folder') : 'Setup needed'}</Badge>
              </CardAction>
              <CardDescription>Where imported music is organized on your server.</CardDescription>
            </CardHeader>
            <CardContent className="gap-4">
              {draft.rootFolders.length === 0 && <p className="text-[13px] text-muted-foreground">No music folders yet. Add the folder that holds your music.</p>}
              {draft.rootFolders.map((root, index) => (
                <div key={`${root.id || 'new'}-${index}`} className="flex items-center gap-2">
                  <Input className="font-mono" value={root.path} placeholder="/music" aria-label={`Music root folder ${index + 1} path`} disabled={!canWrite} onChange={(event) => setRoot(index, { path: event.target.value })} />
                  <Button
                    type="button"
                    size="icon"
                    variant="ghost"
                    aria-label={`Remove root folder ${root.path || index + 1}`}
                    disabled={!canWrite}
                    onClick={() => setDraft({ ...draft, rootFolders: draft.rootFolders.filter((_, i) => i !== index) })}
                  >
                    <Trash2Icon />
                  </Button>
                </div>
              ))}
              <div>
                <Button type="button" size="sm" variant="outline" disabled={!canWrite} onClick={() => setDraft({ ...draft, rootFolders: [...draft.rootFolders, { id: `music${draft.rootFolders.length + 1}`, path: '' }] })}>
                  <PlusIcon data-icon="inline-start" />
                  Add folder
                </Button>
              </div>
              {draft.rootFolders.length > 0 && (
                <Disclosure title="Advanced: folder IDs">
                  <div className="grid gap-4 sm:grid-cols-2">
                    {draft.rootFolders.map((root, index) => (
                      <Field key={`id-${index}`} label={`Folder ${index + 1} ID`}>
                        <Input value={root.id} disabled={!canWrite} onChange={(event) => setRoot(index, { id: event.target.value })} />
                      </Field>
                    ))}
                  </div>
                </Disclosure>
              )}
              <p className="text-xs text-muted-foreground">Removing a folder only unregisters it here. Saving settings never moves or deletes files on disk.</p>
            </CardContent>
          </Card>
        )}

        {showStorage && (
          <Card>
            <CardHeader>
              <CardTitle>
                <FileCogIcon />
                Music imports and naming
              </CardTitle>
              <CardAction>
                <Badge variant={config.ffprobeAvailable ? 'success' : 'warning'}>{config.ffprobeAvailable ? 'ffprobe ready' : 'ffprobe not found'}</Badge>
              </CardAction>
              <CardDescription>How files are placed in the library and named once imported.</CardDescription>
            </CardHeader>
            <CardContent className="gap-4">
              <Field label="Import mode" hint="Torrent imports always hardlink so the payload keeps seeding, even in move mode.">
                <Select {...text('importMode')}>
                  {importModes.map((mode) => (
                    <option key={mode} value={mode}>{mode}</option>
                  ))}
                </Select>
              </Field>
              <Disclosure title="Advanced: naming templates and ffprobe">
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="Folder template">
                    <Input className="font-mono" {...text('folderTemplate')} />
                  </Field>
                  <Field label="File template">
                    <Input className="font-mono" {...text('fileTemplate')} />
                  </Field>
                  <Field label="ffprobe path" hint="Reads tags and bitrate from imported files.">
                    <Input className="font-mono" {...text('ffprobePath')} />
                  </Field>
                </div>
              </Disclosure>
            </CardContent>
          </Card>
        )}

        {showConnections && (
          <Card className="lg:col-span-2">
            <CardHeader>
              <CardTitle>
                <SlidersHorizontalIcon />
                Music quality profiles
              </CardTitle>
              <CardAction>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={!canWrite}
                  onClick={() =>
                    setDraft({
                      ...draft,
                      qualityProfiles: [
                        ...draft.qualityProfiles,
                        { id: `profile${draft.qualityProfiles.length + 1}`, name: 'New profile', formats: ['flac', 'mp3'], losslessOnly: false, minBitrateKbps: 0, minMB: 0, maxMB: 0, cutoff: '', upgrade: false },
                      ],
                    })
                  }
                >
                  <PlusIcon data-icon="inline-start" />
                  Add profile
                </Button>
              </CardAction>
              <CardDescription>Format preference, lossless and bitrate floors, and the cutoff format where upgrades stop.</CardDescription>
            </CardHeader>
            <CardContent>
              <ul className="divide-y divide-border">
                {draft.qualityProfiles.map((profile, index) => (
                  <ProfileRow
                    key={profile.id}
                    profile={profile}
                    canWrite={canWrite}
                    onChange={(next) => setProfile(index, next)}
                    onRemove={() => setDraft({ ...draft, qualityProfiles: draft.qualityProfiles.filter((_, i) => i !== index) })}
                  />
                ))}
              </ul>
              <div className="max-w-sm border-t border-border pt-4">
                <Field label="Default profile" hint="Used for newly added artists and albums.">
                  <Select value={draft.defaultProfileId} disabled={!canWrite} onChange={(event) => setDraft({ ...draft, defaultProfileId: event.target.value })}>
                    {draft.qualityProfiles.map((profile) => (
                      <option key={profile.id} value={profile.id}>{profile.name}</option>
                    ))}
                  </Select>
                </Field>
              </div>
            </CardContent>
          </Card>
        )}
      </div>

      <SaveBar
        dirty={dirty}
        saving={busy === 'save'}
        disabled={!canWrite}
        status={!canWrite ? 'Read-only: saving music settings needs settings.write.' : undefined}
        saveLabel="Save music settings"
        onDiscard={() => {
          setDraft(config)
          setError('')
          setSuccess('')
        }}
        extra={
          showConnections && (
            <Button type="button" variant="outline" size="sm" disabled={busy !== '' || !canWrite} onClick={() => void test()}>
              {busy === 'test' ? <Spinner /> : <RefreshCwIcon data-icon="inline-start" />}
              Test music connections
            </Button>
          )
        }
      />
    </form>
  )
}

// MusicSettings is the drop-in music settings block for the Storage and Connections pages.
export function MusicSettings({ section = 'all' }: { section?: Section }) {
  const { can } = useAuth()
  const canRead = can(accessPermissions.settingsRead)
  const canWrite = can(accessPermissions.settingsWrite)
  const [config, setConfig] = useState<MusicConfig | null>(null)
  const [error, setError] = useState('')

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const cfg = await musicApi.config(signal)
      if (signal?.aborted) return
      setConfig(cfg)
      setError('')
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
  }, [])

  useEffect(() => {
    if (!canRead) return
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is applied only after the request settles
    void load(controller.signal)
    return () => controller.abort()
  }, [canRead, load])

  if (!canRead) return null
  return (
    <div className="space-y-5">
      {error && <ErrorNote onRetry={() => void load()}>{error}</ErrorNote>}
      {config ? (
        <SettingsPanel section={section} config={config} canWrite={canWrite} onSaved={() => void load()} />
      ) : (
        !error && <Skeleton className="h-64 rounded-xl" />
      )}
    </div>
  )
}

function ArtistList({ artists, albumsByArtist, onOpen }: { artists: Artist[]; albumsByArtist: Map<string, Album[]>; onOpen: (id: string) => void }) {
  return (
    <RowList>
      {artists.map((artist) => {
        const albums = albumsByArtist.get(artist.id) ?? []
        return (
          <li key={artist.id}>
            <button type="button" className={rowButton} aria-label={`Open ${artist.name}`} onClick={() => onOpen(artist.id)}>
              <Poster src={coverUrl(albums)} title="" kind="music" className="size-12 shrink-0 rounded-lg [&>div]:items-center [&>div]:justify-center [&>div]:p-0" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[13.5px] font-medium">{artist.name}</span>
                <span className="block text-xs text-muted-foreground">{artistMeta(albums)}</span>
              </span>
              <ArtistBadge artist={artist} albums={albums} />
              <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-faint-foreground" />
            </button>
          </li>
        )
      })}
    </RowList>
  )
}

function artistMeta(albums: Album[]) {
  if (albums.length === 0) return 'No albums yet'
  const inLibrary = albums.filter((album) => album.size > 0).length
  return `${plural(albums.length, 'album')}${inLibrary > 0 ? ` · ${inLibrary} in library` : ''}`
}

export function MusicPage({ active = true }: { active?: boolean }) {
  const routeActive = useMusicRoute()
  const { can } = useAuth()
  const canRead = can(accessPermissions.libraryRead)
  const canWrite = can(accessPermissions.libraryWrite)
  const canReadSettings = can(accessPermissions.settingsRead)
  const canWriteSettings = can(accessPermissions.settingsWrite)
  const [tab, setTab] = useState<TabId>('library')
  const [view, setView] = useState<'grid' | 'list'>('grid')
  const [filter, setFilter] = useState('')
  const [artists, setArtists] = useState<Artist[]>([])
  const [albums, setAlbums] = useState<Album[]>([])
  const [wanted, setWanted] = useState<Album[]>([])
  const [calendar, setCalendar] = useState<CalendarEntry[]>([])
  const [history, setHistory] = useState<HistoryEntry[]>([])
  const [config, setConfig] = useState<MusicConfig | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [loadedTabs, setLoadedTabs] = useState<Partial<Record<TabId, boolean>>>({})
  const [openArtist, setOpenArtist] = useState<{ id: string; albumId?: string } | null>(null)
  const [dialog, setDialog] = useState<'discover' | 'scan' | null>(null)
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        // Configuration is a settings.read resource; browsing only needs library.read.
        const [artistList, albumList, wantedList, cfg] = await Promise.all([
          musicApi.artists(signal),
          musicApi.albums(signal),
          musicApi.wanted(signal),
          canReadSettings ? musicApi.config(signal) : Promise.resolve(null),
        ])
        if (signal?.aborted) return
        setArtists(artistList)
        setAlbums(albumList)
        setWanted(wantedList)
        if (cfg) setConfig(cfg)
        setLoaded(true)
        setError('')
        // A deep link (#music?open=<artistId>) opens once the library is loaded, then is consumed.
        const target = readRouteQuery().get('open')
        if (target) {
          clearRouteQuery()
          if (artistList.some((artist) => artist.id === target)) setOpenArtist({ id: target })
        }
      } catch (cause) {
        if (!signal?.aborted) setError(errorMessage(cause))
      }
    },
    [canReadSettings],
  )

  const loadTab = useCallback(async (next: TabId, signal?: AbortSignal) => {
    try {
      if (next === 'calendar') setCalendar(await musicApi.calendar(signal))
      if (next === 'history') setHistory(await musicApi.history(signal))
      if (!signal?.aborted) setLoadedTabs((current) => ({ ...current, [next]: true }))
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
  }, [])

  const poll = useCallback((signal: AbortSignal) => Promise.all([load(signal), loadTab(tab, signal)]), [load, loadTab, tab])
  useMusicPoll(poll, active && routeActive && canRead)
  useEffect(() => subscribeToHash(() => void load()), [load])

  const refresh = useCallback(() => {
    void load()
    void loadTab(tab)
  }, [load, loadTab, tab])

  const sync = async () => {
    setBusy(true)
    setError('')
    setSuccess('')
    try {
      const result = await musicApi.sync(true)
      setSuccess(`Sync finished: ${result.searched} searched, ${result.queued} queued, ${result.imported} imported, ${result.refreshed} refreshed.`)
      refresh()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  const albumsByArtist = useMemo(() => {
    const groups = new Map<string, Album[]>()
    for (const album of albums) groups.set(album.artistId, [...(groups.get(album.artistId) ?? []), album])
    return groups
  }, [albums])

  const visibleArtists = useMemo(() => {
    const needle = filter.trim().toLowerCase()
    return needle ? artists.filter((artist) => artist.name.toLowerCase().includes(needle)) : artists
  }, [artists, filter])

  const sheetArtist = openArtist ? artists.find((artist) => artist.id === openArtist.id) : undefined
  const albumNames = useMemo(() => new Map(albums.map((album) => [album.id, `${album.artistName} · ${album.title}`])), [albums])
  const today = new Date().setHours(0, 0, 0, 0)

  if (!canRead) {
    return (
      <div className="flex flex-col gap-6">
        <PageHeader eyebrow="Library" icon={MusicIcon} title="Music" description="Artists, albums, and automatic downloads." />
        <EmptyState icon={MusicIcon} title="Music isn’t available to this account" description="Ask an administrator for library.read access to browse artists and albums." />
      </div>
    )
  }

  if (dialog === 'scan' && config) return <ScanDialog config={config} canWrite={canWrite} onClose={() => setDialog(null)} onChanged={refresh} />

  const openAlbum = (artistId: string, albumId: string) => setOpenArtist({ id: artistId, albumId })
  const calendarRows = calendar.map((entry) => ({ entry, date: new Date(`${entry.releaseDate}T00:00:00`) }))
  const upcoming = calendarRows.filter(({ date }) => date.getTime() >= today)
  const recent = calendarRows.filter(({ date }) => date.getTime() < today).reverse()
  const relativeDay = (date: Date) => {
    const days = Math.round((date.getTime() - today) / 86_400_000)
    return days === 0 ? 'Today' : days > 0 ? `In ${plural(days, 'day')}` : `${plural(-days, 'day')} ago`
  }
  const calendarRow = ({ entry, date }: (typeof calendarRows)[number]) => (
    <li key={entry.id}>
      <button type="button" className={rowButton} aria-label={`Open ${entry.artistName} ${entry.title}`} onClick={() => openAlbum(entry.artistId, entry.albumId)}>
        <span className="w-11 shrink-0 text-center">
          <span className="eyebrow block">{date.toLocaleString(undefined, { month: 'short' })}</span>
          <span className="block font-heading text-lg leading-tight font-semibold tabular-nums">{date.getDate()}</span>
        </span>
        <span className="min-w-0 flex-1">
          <span className="block text-[13.5px] leading-snug font-medium break-words">{entry.title}</span>
          <span className="block text-xs text-muted-foreground">{entry.artistName}</span>
        </span>
        <span className="flex shrink-0 flex-col items-end gap-1 sm:flex-row sm:items-center">
          {entry.type && <Badge variant="outline" className="capitalize">{entry.type}</Badge>}
          <span className="text-xs text-muted-foreground tabular-nums">{relativeDay(date)}</span>
        </span>
      </button>
    </li>
  )

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Library"
        icon={MusicIcon}
        title="Music"
        description="Artists, albums, and automatic downloads."
        actions={
          <>
            <Button size="sm" onClick={() => setDialog('discover')} disabled={!canWrite || !canReadSettings || !config}>
              <PlusIcon data-icon="inline-start" />
              Add music
            </Button>
            <Button size="sm" variant="outline" onClick={() => setDialog('scan')} disabled={!canWrite || !canReadSettings || !config}>
              <FolderSearchIcon data-icon="inline-start" />
              Scan library
            </Button>
            <Button size="sm" variant="ghost" onClick={() => void sync()} disabled={busy || !canWrite}>
              {busy ? <Spinner /> : <RefreshCwIcon data-icon="inline-start" />}
              Sync now
            </Button>
          </>
        }
      />

      <Tabs
        label="Music sections"
        idBase="music"
        value={tab}
        onChange={setTab}
        items={[
          { id: 'library', label: 'Library', count: artists.length },
          { id: 'wanted', label: 'Wanted', count: wanted.length, tone: 'warning' },
          { id: 'calendar', label: 'Calendar' },
          { id: 'history', label: 'History' },
          ...(canReadSettings ? [{ id: 'settings' as const, label: 'Settings' }] : []),
        ]}
      />

      {error && <ErrorNote onRetry={refresh}>{error}</ErrorNote>}
      {success && <Callout tone="success">{success}</Callout>}

      <div {...tabPanelProps('music', tab, true)} className="flex flex-col gap-6">
        {tab === 'library' && (
          <>
            {!loaded && !error && (
              <PosterGrid>
                {[0, 1, 2, 3, 4, 5].map((tile) => (
                  <Skeleton key={tile} className="aspect-square rounded-xl" />
                ))}
              </PosterGrid>
            )}
            {loaded && artists.length === 0 && (
              <EmptyState
                icon={MusicIcon}
                title="Your music library is empty"
                description="Search MusicBrainz to add an artist or an album. Nothing downloads automatically unless you turn it on."
                action={
                  <Button onClick={() => setDialog('discover')} disabled={!canWrite || !canReadSettings || !config}>
                    <PlusIcon data-icon="inline-start" />
                    Add music
                  </Button>
                }
              />
            )}
            {artists.length > 0 && (
              <>
                <Toolbar className="justify-between">
                  <div className="relative min-w-0 flex-1 sm:w-72 sm:flex-none">
                    <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
                    <Input className="pl-9" value={filter} placeholder="Filter artists" aria-label="Filter artists" onChange={(event) => setFilter(event.target.value)} />
                  </div>
                  <Segmented
                    label="Library view"
                    value={view}
                    onChange={setView}
                    options={[
                      { value: 'grid', label: 'Grid', icon: LayoutGridIcon, iconOnly: true },
                      { value: 'list', label: 'List', icon: ListIcon, iconOnly: true },
                    ]}
                  />
                </Toolbar>
                {visibleArtists.length === 0 ? (
                  <EmptyState compact icon={SearchIcon} title="No artists match" description={`Nothing in your library matches “${filter.trim()}”.`} />
                ) : view === 'grid' ? (
                  <PosterGrid>
                    {visibleArtists.map((artist) => {
                      const artistAlbums = albumsByArtist.get(artist.id) ?? []
                      return (
                        <PosterCard
                          key={artist.id}
                          square
                          kind="music"
                          title={artist.name}
                          poster={coverUrl(artistAlbums)}
                          meta={artistMeta(artistAlbums)}
                          badge={<ArtistBadge artist={artist} albums={artistAlbums} />}
                          onOpen={() => setOpenArtist({ id: artist.id })}
                        />
                      )
                    })}
                  </PosterGrid>
                ) : (
                  <ArtistList artists={visibleArtists} albumsByArtist={albumsByArtist} onOpen={(id) => setOpenArtist({ id })} />
                )}
              </>
            )}
          </>
        )}

        {tab === 'wanted' &&
          (!loaded ? (
            <RowsSkeleton />
          ) : wanted.length === 0 ? (
            <EmptyState
              icon={BookmarkIcon}
              title="Nothing is wanted"
              description="Albums you monitor that are missing files, below their cutoff, or failed will be listed here."
              action={
                <Button variant="outline" onClick={() => setTab('library')}>
                  Browse the library
                </Button>
              }
            />
          ) : (
            <RowList>
              {wanted.map((album) => (
                <li key={album.id}>
                  <button type="button" className={rowButton} aria-label={`Open ${album.artistName} ${album.title}`} onClick={() => openAlbum(album.artistId, album.id)}>
                    <span className="min-w-0 flex-1">
                      <span className="block text-[13.5px] leading-snug font-medium break-words">{album.title}{album.year ? ` (${album.year})` : ''}</span>
                      <span className="block text-xs text-muted-foreground">
                        {album.artistName} · {album.lastSearchAt ? `searched ${formatAge(album.lastSearchAt)}` : 'not searched yet'}
                      </span>
                    </span>
                    <StatusBadge status={album.status} />
                    <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-faint-foreground" />
                  </button>
                </li>
              ))}
            </RowList>
          ))}

        {tab === 'calendar' &&
          (!loadedTabs.calendar ? (
            <RowsSkeleton />
          ) : calendar.length === 0 ? (
            <EmptyState icon={HistoryIcon} title="No dated releases" description="Albums released in the last 30 days or due within a year appear here once they have a release date." />
          ) : (
            <>
              {upcoming.length > 0 && (
                <section className="flex flex-col gap-3">
                  <SectionHeader title="Upcoming" description="Releases due in the next year." />
                  <RowList>{upcoming.map(calendarRow)}</RowList>
                </section>
              )}
              {recent.length > 0 && (
                <section className="flex flex-col gap-3">
                  <SectionHeader title="Released recently" description="The last 30 days, newest first." />
                  <RowList>{recent.map(calendarRow)}</RowList>
                </section>
              )}
            </>
          ))}

        {tab === 'history' &&
          (!loadedTabs.history ? (
            <RowsSkeleton />
          ) : history.length === 0 ? (
            <EmptyState icon={HistoryIcon} title="No events yet" description="Downloads, imports, failures, and renames are recorded here as they happen." />
          ) : (
            <RowList>
              {history.map((entry) => (
                <li key={entry.id} className="flex flex-col gap-1 px-4 py-3 sm:flex-row sm:items-center sm:gap-4">
                  <Badge variant={/error|fail/.test(entry.type) ? 'destructive' : /import|download/.test(entry.type) ? 'success' : 'neutral'} className="w-fit capitalize sm:w-20">{entry.type}</Badge>
                  <div className="min-w-0 flex-1">
                    <p className="text-[13px] break-words">{entry.message}</p>
                    {albumNames.get(entry.albumId) && <p className="text-xs text-muted-foreground">{albumNames.get(entry.albumId)}</p>}
                  </div>
                  <time dateTime={entry.createdAt} title={new Date(entry.createdAt).toLocaleString()} className="shrink-0 text-xs text-muted-foreground tabular-nums">
                    {formatAge(entry.createdAt)}
                  </time>
                </li>
              ))}
            </RowList>
          ))}

        {tab === 'settings' &&
          canReadSettings &&
          (config ? <SettingsPanel config={config} canWrite={canWriteSettings} onSaved={refresh} /> : <LoadingState>Loading music settings…</LoadingState>)}
      </div>

      {dialog === 'discover' && config && <DiscoverDialog config={config} knownArtists={artists} canWrite={canWrite} onClose={() => setDialog(null)} onChanged={refresh} />}
      {sheetArtist && openArtist && (
        <ArtistSheet
          key={openArtist.id + (openArtist.albumId ?? '')}
          artist={sheetArtist}
          albums={albumsByArtist.get(sheetArtist.id) ?? []}
          config={config}
          focusAlbum={openArtist.albumId}
          canWrite={canWrite}
          onClose={() => setOpenArtist(null)}
          onChanged={refresh}
        />
      )}
    </div>
  )
}
