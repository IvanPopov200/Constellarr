import { useState } from 'react'
import { PlusIcon, SearchIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { EmptyState, SkeletonPosters } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { PosterGrid } from '@/components/ui/media'
import { Toolbar } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import type { Album, Artist } from '@/lib/music-api'
import { artistCover, isActive, plural, readStored, store } from '@/components/music-shared'
import { AlbumTile, ArtistAvatar, StateLabel } from '@/components/music-ui'

const views = ['albums', 'artists'] as const
const sorts = {
  artist: { label: 'By artist', compare: (a: Album, b: Album) => a.artistName.localeCompare(b.artistName) || a.year - b.year },
  title: { label: 'By title', compare: (a: Album, b: Album) => a.title.localeCompare(b.title) },
  year: { label: 'Newest first', compare: (a: Album, b: Album) => b.year - a.year || a.title.localeCompare(b.title) },
  added: { label: 'Recently added', compare: (a: Album, b: Album) => b.addedAt.localeCompare(a.addedAt) },
}
type Sort = keyof typeof sorts

export function MusicLibrary({
  artists,
  albums,
  albumsByArtist,
  loaded,
  onAdd,
  onOpenArtist,
  onOpenAlbum,
}: {
  artists: Artist[]
  albums: Album[]
  albumsByArtist: Map<string, Album[]>
  loaded: boolean
  onAdd?: () => void
  onOpenArtist: (artist: Artist) => void
  onOpenAlbum: (album: Album) => void
}) {
  const [view, setView] = useState(() => readStored('music.view', views, 'albums'))
  const [sort, setSort] = useState<Sort>(() => readStored('music.sort', Object.keys(sorts) as Sort[], 'artist'))
  const [filter, setFilter] = useState('')
  const needle = filter.trim().toLocaleLowerCase()
  const matches = (text: string) => text.toLocaleLowerCase().includes(needle)
  const visibleAlbums = albums.filter((album) => !needle || matches(album.title) || matches(album.artistName)).sort(sorts[sort].compare)
  const visibleArtists = artists.filter((artist) => !needle || matches(artist.name)).sort((a, b) => (a.sortName || a.name).localeCompare(b.sortName || b.name))
  const count = view === 'albums' ? visibleAlbums.length : visibleArtists.length

  if (!loaded) return <SkeletonPosters square count={12} label="Loading music" />
  if (artists.length === 0) {
    return (
      <EmptyState
        title="No music yet"
        description="Add an artist or a single album from MusicBrainz."
        action={
          onAdd && (
            <Button onClick={onAdd}>
              <PlusIcon data-icon="inline-start" />
              Add music
            </Button>
          )
        }
      />
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <Toolbar className="gap-y-3">
        <div className="relative w-full sm:w-72">
          <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
          <Input
            type="search"
            className="pl-9 [&::-webkit-search-cancel-button]:hidden"
            value={filter}
            placeholder={view === 'albums' ? 'Search albums and artists' : 'Search artists'}
            aria-label="Search the music library"
            onChange={(event) => setFilter(event.target.value)}
          />
        </div>
        <div className="flex w-full items-center justify-between gap-2 sm:ml-auto sm:w-auto">
          <Segmented
            label="Show"
            value={view}
            onChange={(next) => {
              setView(next)
              store('music.view', next)
            }}
            options={[
              { value: 'albums', label: 'Albums' },
              { value: 'artists', label: 'Artists' },
            ]}
          />
          {view === 'albums' && (
            <Select
              aria-label="Sort albums"
              className="w-40"
              value={sort}
              onChange={(event) => {
                setSort(event.target.value as Sort)
                store('music.sort', event.target.value)
              }}
            >
              {(Object.keys(sorts) as Sort[]).map((key) => (
                <option key={key} value={key}>{sorts[key].label}</option>
              ))}
            </Select>
          )}
        </div>
      </Toolbar>

      {count === 0 ? (
        <EmptyState
          compact
          title={`Nothing matches “${filter.trim()}”`}
          action={
            <Button size="sm" variant="outline" onClick={() => setFilter('')}>
              Clear search
            </Button>
          }
        />
      ) : view === 'albums' ? (
        <PosterGrid>
          {visibleAlbums.map((album) => (
            <AlbumTile key={album.id} album={album} subtitle={album.artistName} onOpen={() => onOpenAlbum(album)} />
          ))}
        </PosterGrid>
      ) : (
        <ul className="grid grid-cols-[repeat(auto-fill,minmax(100px,1fr))] gap-x-4 gap-y-7 sm:grid-cols-[repeat(auto-fill,minmax(148px,1fr))] sm:gap-x-6">
          {visibleArtists.map((artist) => {
            const list = albumsByArtist.get(artist.id) ?? []
            const owned = list.filter((album) => album.size > 0).length
            const active = list.find(isActive)
            return (
              <li key={artist.id} className="min-w-0">
                <button
                  type="button"
                  onClick={() => onOpenArtist(artist)}
                  className="group/artist flex w-full flex-col items-center gap-3 rounded-xl text-center outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-4 focus-visible:ring-offset-background"
                >
                  <ArtistAvatar
                    name={artist.name}
                    src={artistCover(list)}
                    className="w-full transition-transform duration-200 ease-out group-hover/artist:scale-[1.03] group-active/artist:scale-[0.98] motion-reduce:transform-none"
                  />
                  <span className="w-full min-w-0">
                    <span className="block truncate text-[13.5px] leading-snug font-medium">{artist.name}</span>
                    <span className="mt-0.5 flex justify-center text-xs text-muted-foreground">
                      {active ? (
                        <StateLabel state={{ label: 'Downloading', tone: 'signal', live: true }} />
                      ) : list.length === 0 ? (
                        'No albums yet'
                      ) : (
                        <span className="truncate">{owned === list.length ? plural(list.length, 'album') : `${owned} of ${plural(list.length, 'album')}`}</span>
                      )}
                    </span>
                  </span>
                </button>
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
