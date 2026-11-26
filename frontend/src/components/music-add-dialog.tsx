import { useEffect, useState } from 'react'
import { SearchIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { errorMessage } from '@/lib/api'
import { musicApi, type AlbumResult, type Artist, type ArtistResult, type MusicConfig } from '@/lib/music-api'
import { monitorOptions } from '@/components/music-shared'
import { BusyButton, SourceError } from '@/components/music-ui'

// MusicBrainz search pages hold up to this many results per kind.
const pageSize = 20

type Results = { artists: ArtistResult[]; albums: AlbumResult[]; more: boolean }

function merge<T>(current: T[], next: T[] | null, key: (item: T) => string) {
  const seen = new Set(current.map(key))
  return [...current, ...(next ?? []).filter((item) => !seen.has(key(item)))]
}

export function AddMusicDialog({
  config,
  knownArtists,
  initialQuery = '',
  onClose,
  onChanged,
  onOpenArtist,
}: {
  config: MusicConfig | null
  knownArtists: Artist[]
  initialQuery?: string
  onClose: () => void
  onChanged: () => void
  onOpenArtist: (id: string) => void
}) {
  const [query, setQuery] = useState(initialQuery)
  const [searched, setSearched] = useState('')
  const [page, setPage] = useState(1)
  const [results, setResults] = useState<Results | null>(null)
  const [view, setView] = useState<'artists' | 'albums'>('artists')
  const [monitor, setMonitor] = useState('none')
  const [profileId, setProfileId] = useState(config?.defaultProfileId ?? '')
  const [rootId, setRootId] = useState(config?.rootFolders[0]?.id ?? '')
  const [searching, setSearching] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [rowError, setRowError] = useState({ id: '', message: '' })
  // Artists added during this dialog, so a quick album add reuses them before the library refresh lands.
  const [added, setAdded] = useState<Record<string, string>>({})
  const libraryArtist = (musicBrainzId: string) => added[musicBrainzId] ?? knownArtists.find((artist) => artist.musicBrainzId === musicBrainzId)?.id

  const search = async (text: string, nextPage = 1) => {
    if (!text.trim()) return
    setSearching(true)
    setError('')
    try {
      const found = await musicApi.discover(text.trim(), nextPage)
      const more = (found.artists?.length ?? 0) >= pageSize || (found.albums?.length ?? 0) >= pageSize
      setResults((current) =>
        nextPage === 1 || !current
          ? { artists: found.artists ?? [], albums: found.albums ?? [], more }
          : { artists: merge(current.artists, found.artists, (item) => item.musicBrainzId), albums: merge(current.albums, found.albums, (item) => item.musicBrainzId), more },
      )
      if (nextPage === 1 && !found.artists?.length && found.albums?.length) setView('albums')
      setSearched(text.trim())
      setPage(nextPage)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSearching(false)
    }
  }

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- a prefilled query from Import searches once on open
    if (initialQuery) void search(initialQuery)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const act = async (id: string, action: () => Promise<void>) => {
    setBusy(id)
    setRowError({ id: '', message: '' })
    try {
      await action()
      onChanged()
    } catch (cause) {
      setRowError({ id, message: errorMessage(cause) })
    } finally {
      setBusy('')
    }
  }

  const addArtist = (artist: ArtistResult) =>
    act(artist.musicBrainzId, async () => {
      const created = await musicApi.addArtist({ musicBrainzId: artist.musicBrainzId, name: artist.name, monitored: monitor !== 'none', monitorOption: monitor, profileId, rootId })
      setAdded((current) => ({ ...current, [artist.musicBrainzId]: created.id }))
      // Unmonitored artists are added without albums; load the discography so albums can be chosen by hand.
      if (monitor === 'none') await musicApi.refreshArtist(created.id).catch((cause) => setRowError({ id: artist.musicBrainzId, message: `Added, but the discography didn’t load: ${errorMessage(cause)}` }))
    })

  const addAlbum = (album: AlbumResult) =>
    act(album.musicBrainzId, async () => {
      let artistId = libraryArtist(album.artistId)
      if (!artistId) {
        const created = await musicApi.addArtist({ musicBrainzId: album.artistId, name: album.artistName, monitored: false, monitorOption: 'none', profileId, rootId })
        artistId = created.id
        setAdded((current) => ({ ...current, [album.artistId]: created.id }))
      }
      await musicApi.addAlbum({ artistId, musicBrainzId: album.musicBrainzId, title: album.title, year: album.year, monitored: monitor !== 'none', profileId, rootId })
      setResults((current) => current && { ...current, albums: current.albums.map((item) => (item.musicBrainzId === album.musicBrainzId ? { ...item, inLibrary: true } : item)) })
    })

  const row = (id: string, title: string, detail: string, inLibrary: boolean, artistMbid: string, onAdd: () => void) => {
    const libraryId = inLibrary || added[id] ? libraryArtist(artistMbid) : undefined
    return (
      <li key={id} className="flex min-h-14 items-center gap-3 py-2.5">
        <div className="min-w-0 flex-1">
          <p className="truncate text-[13.5px] font-medium">{title}</p>
          <p className="truncate text-xs text-muted-foreground">{detail}</p>
          {rowError.id === id && <p role="alert" className="mt-0.5 text-xs text-destructive">{rowError.message}</p>}
        </div>
        {inLibrary || added[id] ? (
          libraryId ? (
            <Button size="sm" variant="ghost" className="min-w-20 shrink-0" onClick={() => onOpenArtist(libraryId)} aria-label={`Open ${title}`}>
              Open
            </Button>
          ) : (
            <span className="min-w-20 shrink-0 text-center text-xs text-muted-foreground">In library</span>
          )
        ) : (
          <BusyButton size="sm" variant="outline" className="min-w-20 shrink-0" busy={busy === id} disabled={busy !== ''} onClick={onAdd} aria-label={`Add ${title}`}>
            Add
          </BusyButton>
        )}
      </li>
    )
  }

  const list = view === 'artists' ? results?.artists : results?.albums

  return (
    <DialogShell
      open
      onClose={onClose}
      size="md"
      title="Add music"
      footer={
        <div className="flex w-full flex-wrap items-center gap-x-5 gap-y-2 text-[13px] text-muted-foreground">
          <label className="flex items-center gap-2">
            Monitor
            <Select className="w-36 text-foreground" value={monitor} onChange={(event) => setMonitor(event.target.value)}>
              {monitorOptions.map((item) => (
                <option key={item.value} value={item.value}>{item.label}</option>
              ))}
            </Select>
          </label>
          {config && config.qualityProfiles.length > 1 && (
            <label className="flex items-center gap-2">
              Quality
              <Select className="w-36 text-foreground" value={profileId} onChange={(event) => setProfileId(event.target.value)}>
                {config.qualityProfiles.map((item) => (
                  <option key={item.id} value={item.id}>{item.name}</option>
                ))}
              </Select>
            </label>
          )}
          {config && config.rootFolders.length > 1 && (
            <label className="flex items-center gap-2">
              Folder
              <Select className="w-44 text-foreground" value={rootId} onChange={(event) => setRootId(event.target.value)}>
                {config.rootFolders.map((item) => (
                  <option key={item.id} value={item.id}>{item.path}</option>
                ))}
              </Select>
            </label>
          )}
        </div>
      }
    >
      <div className="flex flex-col gap-4">
        <form
          role="search"
          className="relative"
          onSubmit={(event) => {
            event.preventDefault()
            void search(query)
          }}
        >
          <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
          <Input
            autoFocus
            type="search"
            enterKeyHint="search"
            className="h-10 pr-10 pl-9 text-[15px] [&::-webkit-search-cancel-button]:hidden"
            value={query}
            placeholder="Artist or album"
            aria-label="Search MusicBrainz"
            onChange={(event) => setQuery(event.target.value)}
          />
          {searching && <Spinner className="absolute top-1/2 right-3 -translate-y-1/2" />}
        </form>

        {error && <SourceError service="MusicBrainz" message={error} onRetry={() => void search(query, page)} />}

        {!results ? (
          !error && <p className="text-[13px] text-muted-foreground">Search MusicBrainz, then add a whole artist or a single album.</p>
        ) : (
          <>
            <Segmented
              label="Result type"
              value={view}
              onChange={setView}
              className="self-start"
              options={[
                { value: 'artists', label: 'Artists', count: results.artists.length },
                { value: 'albums', label: 'Albums', count: results.albums.length },
              ]}
            />
            {list?.length === 0 ? (
              <p className="py-2 text-[13.5px] text-muted-foreground">No {view} match “{searched}”.</p>
            ) : (
              <ul aria-label={view === 'artists' ? 'Artists' : 'Albums'} className="-mt-1 divide-y divide-border">
                {view === 'artists'
                  ? results.artists.map((artist) =>
                      row(artist.musicBrainzId, artist.name, [artist.disambiguation, artist.type, artist.country].filter(Boolean).join(' · ') || 'Artist', Boolean(artist.inLibrary), artist.musicBrainzId, () => void addArtist(artist)),
                    )
                  : results.albums.map((album) =>
                      row(album.musicBrainzId, album.title, [album.artistName, album.year || '', album.type && album.type[0].toUpperCase() + album.type.slice(1)].filter(Boolean).join(' · '), Boolean(album.inLibrary), album.artistId, () => void addAlbum(album)),
                    )}
              </ul>
            )}
            {results.more && (
              <BusyButton variant="outline" size="sm" className="self-start" busy={searching} onClick={() => void search(searched, page + 1)}>
                Show more
              </BusyButton>
            )}
          </>
        )}
      </div>
    </DialogShell>
  )
}
