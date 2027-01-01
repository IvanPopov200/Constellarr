import { useCallback, useState, type Ref } from 'react'
import { EllipsisIcon, SearchIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ErrorNote } from '@/components/ui/feedback'
import { MetaRow } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'
import { musicApi, type Album, type HistoryEntry, type MusicConfig, type RenameResult } from '@/lib/music-api'
import { albumCover, albumState, collapseEvents, eventLabel, formatDay, formatDuration, isActive, isFailure, plural, typeLabel, usePoll } from '@/components/music-shared'
import { ReleaseDialog } from '@/components/music-releases'
import { MusicConfirm } from '@/components/music-ui'
import { Menu, MenuItem } from '@/components/ui/menu'
import { StatusLabel } from '@/components/ui/status'

type Row = { key: string; disc: number; number: number; title: string; artist: string; durationMs: number; missing: boolean }

function trackRows(album: Album): Row[] {
  if (album.tracks?.length) {
    return album.tracks.map((track) => ({ key: track.id, disc: track.disc, number: track.number, title: track.title, artist: track.artist, durationMs: track.durationMs, missing: Boolean(track.missing || !track.file) }))
  }
  return (album.files ?? []).map((file) => ({
    key: file.path,
    disc: file.disc,
    number: file.number,
    title: file.trackTitle || (file.path.split('/').pop() ?? file.path),
    artist: '',
    durationMs: 0,
    missing: Boolean(file.missing),
  }))
}

export function AlbumView({
  initial,
  config,
  canWrite,
  headingRef,
  onArtist,
  onChanged,
  onRemoved,
}: {
  initial: Album
  config: MusicConfig | null
  canWrite: boolean
  headingRef: Ref<HTMLHeadingElement>
  onArtist: () => void
  onChanged: () => void
  onRemoved: () => void
}) {
  const { can } = useAuth()
  const [album, setAlbum] = useState(initial)
  const [history, setHistory] = useState<HistoryEntry[]>([])
  const [error, setError] = useState('')
  const [monitored, setMonitored] = useState<boolean | null>(null)
  const [busy, setBusy] = useState('')
  const [dialog, setDialog] = useState<'releases' | 'remove' | null>(null)
  const [rename, setRename] = useState<RenameResult | null>(null)
  const [deleteFiles, setDeleteFiles] = useState(false)

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const [detail, events] = await Promise.all([musicApi.album(initial.id, signal), musicApi.albumHistory(initial.id, signal)])
        if (signal?.aborted) return
        setAlbum(detail)
        setHistory(events)
        setError('')
      } catch (cause) {
        if (!signal?.aborted) setError(errorMessage(cause))
      }
    },
    [initial.id],
  )
  usePoll(load, isActive(album) ? 4000 : 20000)

  const run = async (name: string, action: () => Promise<unknown>, done?: string) => {
    setBusy(name)
    try {
      await action()
      if (done) toast(done, { tone: 'success' })
      await load()
      onChanged()
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setBusy('')
    }
  }

  const toggleMonitored = async (next: boolean) => {
    setMonitored(next)
    await run('monitor', () => musicApi.monitorAlbum(album.id, next, album.profileId))
    setMonitored(null)
  }

  const changeProfile = (profileId: string) => {
    const previous = album.profileId
    setAlbum({ ...album, profileId })
    void run('profile', () => musicApi.monitorAlbum(album.id, album.monitored, profileId).catch((cause) => {
      setAlbum((current) => ({ ...current, profileId: previous }))
      throw cause
    }))
  }

  const previewRename = () =>
    run('rename', async () => {
      const result = await musicApi.rename(album.id, true)
      if (result.files.length === 0) toast('Files already match your naming template.')
      else setRename(result)
    })

  const rows = trackRows(album)
  const partial = rows.some((row) => row.missing) && rows.some((row) => !row.missing)
  const discs = new Set(rows.map((row) => row.disc || 1)).size > 1
  const duration = rows.reduce((total, row) => total + row.durationMs, 0)
  const state = albumState(album)
  const files = album.files ?? []
  const root = config?.rootFolders.find((item) => item.id === album.rootId)
  const folder = files[0]?.path.split('/').slice(0, -1).join('/')
  const profile = config?.qualityProfiles.find((item) => item.id === album.profileId)
  const queueHref = can(accessPermissions.downloadsRead) ? '#usenet' : ''

  return (
    <div className="flex flex-col gap-9">
      <header className="flex flex-col items-start gap-5 sm:flex-row sm:items-end sm:gap-7">
        <Poster src={albumCover(album)} title={album.title} kind="music" eager width={208} className="aspect-square w-40 shrink-0 rounded-lg ring-1 ring-foreground/10 sm:w-52" />
        <div className="min-w-0 flex-1">
          <p className="eyebrow">{[typeLabel(album.type), album.year || ''].filter(Boolean).join(' · ')}</p>
          <h2 ref={headingRef} tabIndex={-1} className="mt-1 font-display text-[26px] leading-tight break-words outline-none sm:text-[32px]">
            {album.title}
          </h2>
          <button type="button" onClick={onArtist} className="mt-1 rounded-sm text-[15px] text-muted-foreground transition-colors outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
            {album.artistName}
          </button>
          <p className="figures mt-2.5 flex flex-wrap gap-x-2 text-[13px] text-muted-foreground [&>*+*]:before:mr-2 [&>*+*]:before:text-faint-foreground [&>*+*]:before:content-['·']">
            {rows.length > 0 && <span>{plural(rows.length, 'song')}{duration > 0 && `, ${Math.round(duration / 60_000)} min`}</span>}
            {album.format && <span>{album.format.toUpperCase()}</span>}
            {album.size > 0 && <span>{formatBytes(album.size)}</span>}
            {state && <StatusLabel state={state} />}
            {!canWrite && <span>{album.monitored ? 'Monitored' : 'Not monitored'}</span>}
          </p>
          {album.error && <p className="mt-1.5 text-[13px] text-destructive">{album.error}</p>}
          <div className="mt-5 flex w-full flex-wrap items-center gap-x-2 gap-y-3">
            <Button variant={album.size > 0 ? 'outline' : 'default'} onClick={() => setDialog('releases')}>
              <SearchIcon data-icon="inline-start" />
              Search releases
            </Button>
            {canWrite && (
              <>
                <Menu
                  trigger={
                    <Button variant="outline" size="icon" aria-label="More album actions">
                      <EllipsisIcon />
                    </Button>
                  }
                >
                  <MenuItem disabled={busy !== '' || !album.musicBrainzId} onSelect={() => void run('refresh', () => musicApi.refreshAlbum(album.id), 'Metadata refreshed')}>Refresh metadata</MenuItem>
                  <MenuItem disabled={busy !== '' || files.length === 0} onSelect={() => void previewRename()}>Rename files…</MenuItem>
                  <MenuItem destructive onSelect={() => setDialog('remove')}>Remove from library…</MenuItem>
                </Menu>
                <Switch label="Monitor" className="ml-auto items-center gap-2.5 sm:ml-3" checked={monitored ?? album.monitored} disabled={busy === 'monitor'} onChange={(next) => void toggleMonitored(next)} />
              </>
            )}
          </div>
        </div>
      </header>

      {error && <ErrorNote onRetry={() => void load()}>{error}</ErrorNote>}

      <section aria-label="Tracks">
        {rows.length === 0 ? (
          <p className="border-y border-border py-4 text-[13.5px] text-muted-foreground">
            No tracklist yet.{' '}
            {canWrite && album.musicBrainzId && (
              <button type="button" className="text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground" onClick={() => void run('refresh', () => musicApi.refreshAlbum(album.id), 'Metadata refreshed')}>
                Refresh metadata
              </button>
            )}
          </p>
        ) : (
          <ol className="border-t border-border">
            {rows.map((row, index) => (
              <li key={row.key}>
                {discs && row.disc !== rows[index - 1]?.disc && <p className="border-b border-border pt-5 pb-2 text-xs font-medium text-muted-foreground">Disc {row.disc}</p>}
                <div className="grid min-h-11 grid-cols-[1.75rem_minmax(0,1fr)_auto] items-center gap-x-3 border-b border-border py-2 text-[13.5px]">
                  <span className="figures text-right text-[13px] text-faint-foreground">{row.number || '–'}</span>
                  <span className={cn('min-w-0', partial && row.missing && 'text-muted-foreground')}>
                    <span className="block truncate">{row.title}</span>
                    {row.artist && row.artist !== album.artistName && <span className="block truncate text-xs text-muted-foreground">{row.artist}</span>}
                  </span>
                  <span className="figures flex items-center gap-3 text-[13px] text-muted-foreground">
                    {partial && row.missing && <span className="text-xs text-faint-foreground">Missing</span>}
                    {row.durationMs > 0 && formatDuration(row.durationMs)}
                  </span>
                </div>
              </li>
            ))}
          </ol>
        )}
      </section>

      <section>
        <h3 className="text-[14px] font-semibold">Details</h3>
        <dl className="mt-1 divide-y divide-border">
          <MetaRow label="Quality profile" className="items-center">
            {canWrite && config ? (
              <Select aria-label="Quality profile" className="w-full max-w-56" value={album.profileId} disabled={busy === 'profile'} onChange={(event) => changeProfile(event.target.value)}>
                {!profile && <option value={album.profileId}>Missing profile</option>}
                {config.qualityProfiles.map((item) => (
                  <option key={item.id} value={item.id}>{item.name}</option>
                ))}
              </Select>
            ) : (
              profile?.name ?? (album.profileId || 'Default')
            )}
          </MetaRow>
          {folder !== undefined && <MetaRow label="Location"><span className="font-mono text-xs break-all text-muted-foreground">{[root?.path.replace(/\/+$/, ''), folder].filter(Boolean).join('/')}</span></MetaRow>}
          <MetaRow label="Added">{formatDay(album.addedAt, true)}</MetaRow>
          <MetaRow label="Last searched">{album.lastSearchAt ? formatAge(album.lastSearchAt) : 'Never'}</MetaRow>
        </dl>
      </section>

      {history.length > 0 && (
        <section>
          <h3 className="text-[14px] font-semibold">Activity</h3>
          <ul className="mt-1 divide-y divide-border">
            {collapseEvents(history).slice(0, 8).map((entry) => (
              <li key={entry.id} className="flex items-baseline justify-between gap-4 py-2.5 text-[13px]" title={entry.message}>
                <span className={cn('min-w-0 break-words', isFailure(entry) && 'text-destructive')}>{eventLabel(entry)}</span>
                <time dateTime={entry.createdAt} title={new Date(entry.createdAt).toLocaleString()} className="figures shrink-0 text-xs text-muted-foreground">
                  {formatAge(entry.createdAt)}
                </time>
              </li>
            ))}
          </ul>
        </section>
      )}

      {dialog === 'releases' && (
        <ReleaseDialog
          album={album}
          canWrite={canWrite}
          onClose={() => setDialog(null)}
          onQueued={(release) => {
            setDialog(null)
            const href = release.protocol === 'torrent' ? '#torrents' : queueHref
            toast(`Downloading ${album.title}`, { tone: 'success', action: queueHref ? { label: 'View', run: () => (window.location.hash = href) } : undefined })
            void load()
            onChanged()
          }}
        />
      )}
      {dialog === 'remove' && (
        <MusicConfirm
          title={`Remove ${album.title}?`}
          description="The album leaves your library, is no longer searched, and its unfinished downloads are cancelled."
          confirmLabel="Remove"
          onClose={() => setDialog(null)}
          onConfirm={async () => {
            await musicApi.removeAlbum(album.id, deleteFiles)
            toast(`Removed ${album.title}`)
            onRemoved()
          }}
        >
          {files.length > 0 && <Switch label="Also delete its files from disk" description="They are permanently deleted. This cannot be undone." checked={deleteFiles} onChange={setDeleteFiles} />}
        </MusicConfirm>
      )}
      {rename && (
        <MusicConfirm
          destructive={false}
          title={`Rename ${plural(rename.files.length, 'file')}?`}
          description="Files are renamed on disk to match your naming template."
          confirmLabel="Rename"
          onClose={() => setRename(null)}
          onConfirm={async () => {
            const result = await musicApi.rename(album.id, false)
            toast(`Renamed ${plural(result.files.length, 'file')}`, { tone: 'success' })
            await load()
          }}
        >
          <ul className="max-h-72 divide-y divide-border overflow-y-auto font-mono text-xs">
            {rename.files.map((file) => (
              <li key={file.from} className="space-y-0.5 py-2 break-all">
                <p className="text-faint-foreground">{file.from}</p>
                <p>{file.to}</p>
              </li>
            ))}
          </ul>
        </MusicConfirm>
      )}
    </div>
  )
}
