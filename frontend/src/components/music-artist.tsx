import { useCallback, useLayoutEffect, useRef, useState, type Ref } from 'react'
import { ChevronLeftIcon, EllipsisIcon, XIcon } from 'lucide-react'
import { cn } from 'cn'
import { Avatar } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { DialogClose, DialogDescription, DialogShell, DialogTitle } from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/feedback'
import { PosterGrid } from '@/components/ui/media'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import { musicApi, type Album, type Artist, type HistoryEntry, type MusicConfig } from '@/lib/music-api'
import { AlbumView } from '@/components/music-album'
import { collapseEvents, eventLabel, isFailure, monitorOptions, plural, regionName, usePoll } from '@/components/music-shared'
import { AlbumTile, MusicConfirm } from '@/components/music-ui'
import { Menu, MenuItem } from '@/components/ui/menu'

const groups = [
  { title: 'Albums', match: (album: Album) => album.type === 'album' || !album.type },
  { title: 'Singles & EPs', match: (album: Album) => album.type === 'single' || album.type === 'ep' },
  { title: 'Live, compilations & more', match: (album: Album) => !['album', 'single', 'ep', ''].includes(album.type) },
]

// One sheet per artist; opening an album drills in, and Back returns to the same scroll position.
export function ArtistSheet({
  artist,
  albums,
  albumId,
  config,
  canWrite,
  onOpenAlbum,
  onClose,
  onChanged,
}: {
  artist: Artist
  albums: Album[]
  albumId: string
  config: MusicConfig | null
  canWrite: boolean
  onOpenAlbum: (id: string) => void
  onClose: () => void
  onChanged: () => void
}) {
  const rootRef = useRef<HTMLDivElement>(null)
  const headingRef = useRef<HTMLHeadingElement>(null)
  const artistScroll = useRef(0)
  const lastAlbum = useRef('')
  const album = albums.find((item) => item.id === albumId)
  const [scrolled, setScrolled] = useState(false)

  useLayoutEffect(() => {
    if (albumId) lastAlbum.current = albumId
    const scroller = rootRef.current?.parentElement
    if (!scroller) return
    // Focus moves a frame later, after the dialog's focus trap reacts to the swapped view.
    let frame = 0
    if (albumId) {
      scroller.scrollTop = 0
      frame = requestAnimationFrame(() => headingRef.current?.focus({ preventScroll: true }))
    } else if (lastAlbum.current) {
      scroller.scrollTop = artistScroll.current
      // Albums opened from elsewhere have no saved position, so focusing the tile scrolls it into view.
      const tile = rootRef.current?.querySelector<HTMLElement>(`[data-album="${lastAlbum.current}"] button`)
      frame = requestAnimationFrame(() => tile?.focus({ preventScroll: artistScroll.current > 0 }))
    }
    return () => cancelAnimationFrame(frame)
  }, [albumId])

  // The dialog body mounts after this component, so the scroll listener and first focus attach when it appears.
  const attach = useCallback((node: HTMLDivElement | null) => {
    rootRef.current = node
    const scroller = node?.parentElement
    if (!scroller) return
    headingRef.current?.focus({ preventScroll: true })
    const onScroll = () => setScrolled(scroller.scrollTop > 0)
    scroller.addEventListener('scroll', onScroll, { passive: true })
    return () => scroller.removeEventListener('scroll', onScroll)
  }, [])

  const open = (id: string) => {
    artistScroll.current = rootRef.current?.parentElement?.scrollTop ?? 0
    onOpenAlbum(id)
  }

  return (
    <DialogShell open onClose={onClose} variant="sheet" size="lg" title={artist.name} header={<></>} bodyClassName="p-0">
      <div ref={attach}>
        <div
          className={cn(
            'sticky top-0 z-10 flex h-14 items-center justify-between gap-2 px-3 transition-colors duration-200 sm:px-4',
            // The artist view floats its close button over the header; the album view keeps a bar for the way back.
            album ? cn('border-b bg-popover', scrolled ? 'border-border' : 'border-transparent') : 'pointer-events-none -mb-14',
          )}
        >
          {album ? (
            <Button variant="ghost" size="sm" className="-ml-1 max-w-[70%] text-foreground" onClick={() => onOpenAlbum('')}>
              <ChevronLeftIcon data-icon="inline-start" />
              <span className="truncate">{artist.name}</span>
            </Button>
          ) : (
            <span />
          )}
          <DialogClose asChild className="pointer-events-auto">
            <Button variant="ghost" size="icon-sm" aria-label="Close">
              <XIcon />
            </Button>
          </DialogClose>
        </div>
        <DialogTitle className="sr-only">{album ? `${album.title} by ${artist.name}` : artist.name}</DialogTitle>
        <DialogDescription className="sr-only">{album ? 'Album details and tracks' : 'Artist and discography'}</DialogDescription>
        <div className={cn('px-5 pb-10 sm:px-8', album ? 'pt-2' : 'pt-8 sm:pt-10')}>
          {album ? (
            <AlbumView
              key={album.id}
              initial={album}
              config={config}
              canWrite={canWrite}
              headingRef={headingRef}
              onArtist={() => onOpenAlbum('')}
              onChanged={onChanged}
              onRemoved={() => {
                lastAlbum.current = ''
                artistScroll.current = 0
                onOpenAlbum('')
                onChanged()
              }}
            />
          ) : (
            <ArtistView artist={artist} albums={albums} canWrite={canWrite} headingRef={headingRef} onOpen={open} onClose={onClose} onChanged={onChanged} />
          )}
        </div>
      </div>
    </DialogShell>
  )
}

function ArtistView({
  artist,
  albums,
  canWrite,
  headingRef,
  onOpen,
  onClose,
  onChanged,
}: {
  artist: Artist
  albums: Album[]
  canWrite: boolean
  headingRef: Ref<HTMLHeadingElement>
  onOpen: (id: string) => void
  onClose: () => void
  onChanged: () => void
}) {
  const saved = artist.monitored ? artist.monitorOption || 'all' : 'none'
  // The chosen option shows until the refreshed artist differs from the value it replaced.
  const [option, setOption] = useState<{ value: string; replaced: string } | null>(null)
  const [busy, setBusy] = useState('')
  const [removing, setRemoving] = useState(false)
  const [deleteFiles, setDeleteFiles] = useState(false)
  const [history, setHistory] = useState<HistoryEntry[]>([])

  const loadHistory = useCallback(
    (signal: AbortSignal) =>
      musicApi
        .artistHistory(artist.id, signal)
        .then(setHistory)
        .catch(() => undefined),
    [artist.id],
  )
  usePoll(loadHistory, 30000)

  const current = option && option.replaced === saved ? option.value : saved
  const monitoredAlbums = albums.filter((album) => album.monitored).length
  const owned = albums.filter((album) => album.size > 0).length
  const titles = new Map(albums.map((album) => [album.id, album.title]))
  const events = collapseEvents(history).slice(0, 6)

  const run = async (name: string, action: () => Promise<unknown>, done?: string) => {
    setBusy(name)
    try {
      await action()
      if (done) toast(done, { tone: 'success' })
      onChanged()
      return true
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
      return false
    } finally {
      setBusy('')
    }
  }

  const changeMonitoring = async (next: string) => {
    setOption({ value: next, replaced: saved })
    if (!(await run('monitor', () => musicApi.monitorArtist(artist.id, next !== 'none', next)))) setOption(null)
  }

  const refresh = () => run('refresh', () => musicApi.refreshArtist(artist.id), `Refreshed ${artist.name}`)

  return (
    <div className="flex flex-col gap-10">
      <header className="flex flex-col items-start gap-5 sm:flex-row sm:items-end sm:gap-7">
        <Avatar name={artist.name} className="w-28 sm:w-40" />
        <div className="min-w-0 flex-1">
          <h2 ref={headingRef} tabIndex={-1} className="font-display text-[30px] leading-tight break-words outline-none sm:text-[38px]">{artist.name}</h2>
          <p className="mt-1.5 flex flex-wrap gap-x-2 text-[13px] text-muted-foreground [&>*+*]:before:mr-2 [&>*+*]:before:text-faint-foreground [&>*+*]:before:content-['·']">
            {artist.type && artist.type !== 'Person' && <span>{artist.type}</span>}
            {artist.country && <span>{regionName(artist.country)}</span>}
            {artist.disambiguation && <span>{artist.disambiguation}</span>}
            <span className="figures">{albums.length === 0 ? 'No albums yet' : `${owned} of ${plural(albums.length, 'album')} downloaded`}</span>
          </p>
          {canWrite ? (
            <div className="mt-5 flex flex-wrap items-center gap-2">
              <label className="flex items-center gap-2.5 text-[13.5px] text-muted-foreground">
                Monitor
                <Select className="w-40 text-foreground" value={current} disabled={busy === 'monitor'} onChange={(event) => void changeMonitoring(event.target.value)}>
                  {monitorOptions.map((item) => (
                    <option key={item.value} value={item.value}>{item.label}</option>
                  ))}
                </Select>
              </label>
              <Menu
                trigger={
                  <Button variant="outline" size="icon" aria-label={`More actions for ${artist.name}`}>
                    <EllipsisIcon />
                  </Button>
                }
              >
                <MenuItem disabled={busy !== '' || !artist.musicBrainzId} onSelect={() => void refresh()}>Refresh metadata</MenuItem>
                <MenuItem destructive onSelect={() => setRemoving(true)}>Remove artist…</MenuItem>
              </Menu>
            </div>
          ) : (
            <p className="mt-3 text-[13px] text-muted-foreground">Monitoring {monitorOptions.find((item) => item.value === current)?.label.toLowerCase()}</p>
          )}
          {current === 'none' && monitoredAlbums > 0 && (
            <p className="mt-2 text-xs text-muted-foreground">New releases aren’t added. {plural(monitoredAlbums, 'album')} {monitoredAlbums === 1 ? 'is' : 'are'} still monitored on {monitoredAlbums === 1 ? 'its' : 'their'} own.</p>
          )}
        </div>
      </header>

      {albums.length === 0 ? (
        <EmptyState
          compact
          title="No albums yet"
          description={artist.musicBrainzId ? 'Refresh metadata to load the discography from MusicBrainz.' : 'Add albums for this artist from Add music.'}
          action={
            canWrite &&
            artist.musicBrainzId && (
              <Button size="sm" variant="outline" busy={busy === 'refresh'} onClick={() => void refresh()}>
                Refresh metadata
              </Button>
            )
          }
        />
      ) : (
        groups.map(({ title, match }) => {
          const list = albums.filter(match).sort((a, b) => b.year - a.year || a.title.localeCompare(b.title))
          return (
            list.length > 0 && (
              <section key={title} className="flex flex-col gap-4">
                <h3 className="text-[17px] font-semibold tracking-[-0.015em]">{title}</h3>
                <PosterGrid dense>
                  {list.map((album) => (
                    <div key={album.id} data-album={album.id}>
                      <AlbumTile album={album} subtitle={album.year || 'Undated'} onOpen={() => onOpen(album.id)} />
                    </div>
                  ))}
                </PosterGrid>
              </section>
            )
          )
        })
      )}

      {events.length > 0 && (
        <section>
          <h3 className="text-[14px] font-semibold">Activity</h3>
          <ul className="mt-1 divide-y divide-border">
            {events.map((entry) => (
              <li key={entry.id} className="flex items-baseline justify-between gap-4 py-2.5 text-[13px]" title={entry.message}>
                <span className="min-w-0">
                  {titles.get(entry.albumId) && <span>{titles.get(entry.albumId)} · </span>}
                  <span className={isFailure(entry) ? 'text-destructive' : 'text-muted-foreground'}>{eventLabel(entry)}</span>
                </span>
                <time dateTime={entry.createdAt} title={new Date(entry.createdAt).toLocaleString()} className="figures shrink-0 text-xs text-muted-foreground">
                  {formatAge(entry.createdAt)}
                </time>
              </li>
            ))}
          </ul>
        </section>
      )}

      {removing && (
        <MusicConfirm
          title={`Remove ${artist.name}?`}
          description={`The artist and ${plural(albums.length, 'album')} leave your library, are no longer searched, and their unfinished downloads are cancelled.`}
          confirmLabel="Remove artist"
          onClose={() => setRemoving(false)}
          onConfirm={async () => {
            await musicApi.removeArtist(artist.id, deleteFiles)
            toast(`Removed ${artist.name}`)
            onClose()
            onChanged()
          }}
        >
          {owned > 0 && <Switch label="Also delete downloaded files from disk" description="They are permanently deleted. This cannot be undone." checked={deleteFiles} onChange={setDeleteFiles} />}
        </MusicConfirm>
      )}
    </div>
  )
}
