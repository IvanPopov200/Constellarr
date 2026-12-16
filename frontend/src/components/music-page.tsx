import { useCallback, useEffect, useMemo, useState } from 'react'
import { PlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { Tabs, tabPanelProps } from '@/components/ui/tabs'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { musicApi, type Album, type Artist, type HistoryEntry, type MusicConfig } from '@/lib/music-api'
import { readRouteQuery, routeOf } from '@/lib/navigation'
import { CalendarList, HistoryList, WantedList, type CalendarEntry } from '@/components/music-activity'
import { AddMusicDialog } from '@/components/music-add-dialog'
import { ArtistSheet } from '@/components/music-artist'
import { MusicDiscover } from '@/components/music-discover'
import { ImportDialog } from '@/components/music-import-dialog'
import { MusicLibrary } from '@/components/music-library'
import { RequestSearchDialog } from '@/components/request-search-dialog'
import { MusicSettingsPanel } from '@/components/music-settings'
import { isActive, usePoll } from '@/components/music-shared'

export { MusicSettings } from '@/components/music-settings'

const tabIds = ['library', 'discover', 'wanted', 'calendar', 'history', 'settings'] as const
type TabId = (typeof tabIds)[number]
type Place = { tab: TabId; artist: string; album: string }

// The tab and the open artist or album live in the hash (#music?tab=wanted&artist=…&album=…) so they survive reloads and can be shared.
function readPlace(): Place {
  const query = readRouteQuery()
  const tab = query.get('tab') as TabId
  return { tab: tabIds.includes(tab) ? tab : 'library', artist: query.get('artist') ?? query.get('open') ?? '', album: query.get('album') ?? '' }
}

function placeUrl(place: Place) {
  const query = new URLSearchParams()
  if (place.tab !== 'library') query.set('tab', place.tab)
  if (place.artist) query.set('artist', place.artist)
  if (place.album) query.set('album', place.album)
  return `#music${query.size ? `?${query}` : ''}`
}

export function MusicPage() {
  const { can } = useAuth()
  const canRead = can(accessPermissions.libraryRead)
  const canWrite = can(accessPermissions.libraryWrite)
  const canRequest = !canWrite && can('requests.write')
  const canReadSettings = can(accessPermissions.settingsRead)
  const [place, setPlace] = useState(readPlace)
  const [artists, setArtists] = useState<Artist[]>([])
  const [albums, setAlbums] = useState<Album[]>([])
  const [wanted, setWanted] = useState<Album[]>([])
  const [calendar, setCalendar] = useState<CalendarEntry[] | null>(null)
  const [history, setHistory] = useState<HistoryEntry[] | null>(null)
  const [config, setConfig] = useState<MusicConfig | null>(null)
  const [configError, setConfigError] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const [tabError, setTabError] = useState('')
  const [dialog, setDialog] = useState<{ kind: 'add'; query?: string; fromImport?: boolean } | { kind: 'import' } | { kind: 'request' } | null>(null)

  // Opening an artist or album adds a history entry, so Back closes the album, then the sheet.
  const go = (next: Partial<Place>) => {
    const merged = { ...place, ...next }
    const url = placeUrl(merged)
    const state = window.history.state as { parent?: string; depth?: number } | null
    if (url === state?.parent) return window.history.back()
    if (!merged.artist && !merged.album && state?.depth) return window.history.go(-state.depth)
    if ((merged.artist && merged.artist !== place.artist) || (merged.album && merged.album !== place.album)) {
      window.history.pushState({ parent: placeUrl(place), depth: (state?.depth ?? 0) + 1 }, '', url)
    } else {
      window.history.replaceState(state, '', url)
    }
    setPlace(merged)
  }

  useEffect(() => {
    const sync = () => routeOf(window.location.hash) === 'music' && setPlace(readPlace())
    window.addEventListener('hashchange', sync)
    window.addEventListener('popstate', sync)
    return () => {
      window.removeEventListener('hashchange', sync)
      window.removeEventListener('popstate', sync)
    }
  }, [])

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const [artistList, albumList, wantedList] = await Promise.all([musicApi.artists(signal), musicApi.albums(signal), musicApi.wanted(signal)])
      if (signal?.aborted) return
      setArtists(artistList)
      setAlbums(albumList)
      setWanted(wantedList)
      setLoaded(true)
      setError('')
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
  }, [])
  usePoll(load, albums.some(isActive) ? 5000 : 20000, canRead)

  const loadConfig = useCallback(async (signal?: AbortSignal) => {
    try {
      const next = await musicApi.config(signal)
      if (!signal?.aborted) setConfig(next)
      setConfigError('')
    } catch (cause) {
      if (!signal?.aborted) setConfigError(errorMessage(cause))
    }
  }, [])
  useEffect(() => {
    if (!canReadSettings) return
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is applied only after the request settles
    void loadConfig(controller.signal)
    return () => controller.abort()
  }, [canReadSettings, loadConfig])

  const loadTab = useCallback(
    async (signal?: AbortSignal) => {
      try {
        if (place.tab === 'calendar') setCalendar(await musicApi.calendar(signal))
        if (place.tab === 'history') setHistory(await musicApi.history(signal))
        setTabError('')
      } catch (cause) {
        if (!signal?.aborted) setTabError(errorMessage(cause))
      }
    },
    [place.tab],
  )
  usePoll(loadTab, 30000, canRead && (place.tab === 'calendar' || place.tab === 'history'))

  const refresh = useCallback(() => void load(), [load])
  const albumsByArtist = useMemo(() => {
    const groups = new Map<string, Album[]>()
    for (const album of albums) groups.set(album.artistId, [...(groups.get(album.artistId) ?? []), album])
    return groups
  }, [albums])
  const albumsById = useMemo(() => new Map(albums.map((album) => [album.id, album])), [albums])
  const artistNames = useMemo(() => new Map(artists.map((artist) => [artist.id, artist.name])), [artists])

  if (!canRead) {
    return (
      <div className="flex flex-col gap-6">
        <PageHeader title="Music" />
        <EmptyState title="Music isn’t available to this account" description="Ask an administrator for library access." />
      </div>
    )
  }

  const sheetArtist = artists.find((artist) => artist.id === (place.artist || albumsById.get(place.album)?.artistId))
  const openAlbum = (album: { artistId: string; albumId?: string; id?: string }) => go({ artist: album.artistId, album: album.albumId ?? album.id ?? '' })

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="Music"
        actions={
          canWrite ? (
            <>
              {config && (
                <Button variant="outline" onClick={() => setDialog({ kind: 'import' })}>
                  Import folder
                </Button>
              )}
              <Button onClick={() => setDialog({ kind: 'add' })}>
                <PlusIcon data-icon="inline-start" />
                Add music
              </Button>
            </>
          ) : (
            canRequest && (
              <Button onClick={() => setDialog({ kind: 'request' })}>
                <PlusIcon data-icon="inline-start" />
                Request an album
              </Button>
            )
          )
        }
      />

      <Tabs
        label="Music sections"
        idBase="music"
        value={place.tab}
        onChange={(tab) => go({ tab })}
        items={[
          { id: 'library', label: 'Library' },
          { id: 'discover', label: 'Discover' },
          { id: 'wanted', label: 'Wanted', count: wanted.length, tone: 'warning' },
          { id: 'calendar', label: 'Calendar' },
          { id: 'history', label: 'History' },
          ...(canReadSettings ? [{ id: 'settings' as const, label: 'Settings' }] : []),
        ]}
      />

      {error && <ErrorNote onRetry={refresh}>{error}</ErrorNote>}

      <div {...tabPanelProps('music', place.tab, true)}>
        {place.tab === 'library' && (
          <MusicLibrary
            artists={artists}
            albums={albums}
            albumsByArtist={albumsByArtist}
            loaded={loaded}
            onAdd={canWrite ? () => setDialog({ kind: 'add' }) : undefined}
            onOpenArtist={(artist) => go({ artist: artist.id, album: '' })}
            onOpenAlbum={openAlbum}
          />
        )}
        {place.tab === 'discover' && (
          <MusicDiscover
            albums={albums}
            canWrite={canWrite}
            canRequest={canRequest}
            canReadSettings={canReadSettings}
            onOpenAlbum={openAlbum}
            onChanged={refresh}
          />
        )}
        {place.tab === 'wanted' && <WantedList wanted={wanted} loaded={loaded} canWrite={canWrite} searchHours={config?.searchHours} onOpen={openAlbum} onChanged={refresh} />}
        {(place.tab === 'calendar' || place.tab === 'history') && tabError && (place.tab === 'calendar' ? !calendar : !history) ? (
          <ErrorNote onRetry={() => void loadTab()}>{tabError}</ErrorNote>
        ) : place.tab === 'calendar' ? (
          <CalendarList entries={calendar} onOpen={openAlbum} />
        ) : (
          place.tab === 'history' && (
            <HistoryList
              entries={history}
              albums={albumsById}
              artistNames={artistNames}
              onOpen={(entry) => {
                const album = albumsById.get(entry.albumId)
                go({ artist: album?.artistId ?? entry.artistId, album: album?.id ?? '' })
              }}
            />
          )
        )}
        {place.tab === 'settings' &&
          canReadSettings &&
          (config ? (
            <MusicSettingsPanel config={config} albums={albums} artists={artists} canWrite={can(accessPermissions.settingsWrite)} onSaved={setConfig} />
          ) : configError ? (
            <ErrorNote onRetry={() => void loadConfig()}>{configError}</ErrorNote>
          ) : (
            <SkeletonRows rows={3} label="Loading music settings" />
          ))}
      </div>

      {sheetArtist && (
        <ArtistSheet
          artist={sheetArtist}
          albums={albumsByArtist.get(sheetArtist.id) ?? []}
          albumId={place.album}
          config={config}
          canWrite={canWrite}
          onOpenAlbum={(album) => go({ artist: sheetArtist.id, album })}
          onClose={() => go({ artist: '', album: '' })}
          onChanged={refresh}
        />
      )}
      {dialog?.kind === 'add' && (
        <AddMusicDialog
          config={config}
          knownArtists={artists}
          knownAlbums={albums}
          initialQuery={dialog.query}
          onClose={() => setDialog(dialog.fromImport ? { kind: 'import' } : null)}
          onChanged={refresh}
          onOpen={(artist, album = '') => {
            setDialog(null)
            go({ artist, album })
          }}
        />
      )}
      {dialog?.kind === 'request' && <RequestSearchDialog types={['music']} onClose={() => setDialog(null)} />}
      {dialog?.kind === 'import' && config && <ImportDialog config={config} onClose={() => setDialog(null)} onChanged={refresh} onFind={(query) => setDialog({ kind: 'add', query, fromImport: true })} />}
    </div>
  )
}
