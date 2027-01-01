import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { FolderSearchIcon, PlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote, Skeleton, SkeletonPosters } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { Tabs, tabPanelProps, type TabItem } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { AddMovieDialog } from '@/components/movies-add'
import { MovieDetail, type DetailTab } from '@/components/movies-detail'
import { LibraryView } from '@/components/movies-library'
import { liveStates, movieState, releasedTimestamp, startOfToday, wantedMovies } from '@/components/movies-model'
import { QualityProfilesTab } from '@/components/movies-profiles'
import { ScanDialog } from '@/components/movies-scan'
import { ActivityList, UpcomingList, WantedList } from '@/components/movies-wanted'
import { WatchlistsTab } from '@/components/movies-watchlists'
import { useWantedSubtitles } from '@/components/subtitles-wanted'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { moviesApi, type AddMovieInput, type BulkEditInput, type Movie, type MovieConfig, type MovieProfile } from '@/lib/movies-api'
import { useItemLink } from '@/lib/item-link'
import { readRouteQuery, routeOf } from '@/lib/navigation'

// TV reuses the profile editor from here.
export { QualityProfilesTab }

type Tab = 'library' | 'wanted' | 'upcoming' | 'activity' | 'profiles' | 'watchlists'

const pollMs = 5000
const refreshMs = 60_000
const watchMs = 5 * 60_000

const onMoviesRoute = () => ['', 'movies', 'search'].includes(routeOf(window.location.hash))

export function MoviesPage() {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.libraryWrite)
  const canReadSettings = can(accessPermissions.settingsRead)
  const [movies, setMovies] = useState<Movie[] | null>(null)
  const [profiles, setProfiles] = useState<MovieProfile[]>([])
  const [config, setConfig] = useState<MovieConfig | null>(null)
  const [loadError, setLoadError] = useState('')
  const [setupError, setSetupError] = useState('')
  const [tab, setTab] = useState<Tab>(() => (readRouteQuery().has('wanted') ? 'wanted' : 'library'))
  const [detail, setDetail] = useState<{ id: string; tab: DetailTab; open: boolean; at: number } | null>(null)
  const listScroll = useRef(0)
  const [dialog, setDialog] = useState<'add' | 'scan' | null>(null)
  const [watched, setWatched] = useState<string[]>([])
  const [catalogVersion, setCatalogVersion] = useState(0)
  const watchTimers = useRef<number[]>([])
  const rootRef = useRef<HTMLDivElement>(null)
  const canReadSubtitles = can('subtitles.read')
  const subtitles = useWantedSubtitles('movie', canReadSubtitles)

  // App keeps the movies route mounted but hidden; skip background work while it is off screen.
  const pageVisible = useCallback(() => {
    const root = rootRef.current
    return root !== null && document.visibilityState === 'visible' && !root.closest('[hidden],[inert]')
  }, [])

  const loadCatalog = useCallback(async (signal?: AbortSignal) => {
    try {
      const list = await moviesApi.list(signal)
      // Unchanged movies keep their identity so a refresh re-renders only what changed.
      setMovies((previous) => {
        const before = new Map((previous ?? []).map((movie) => [movie.id, movie]))
        const next = list.map((movie) => {
          const old = before.get(movie.id)
          return old && JSON.stringify(old) === JSON.stringify(movie) ? old : movie
        })
        return previous && next.length === previous.length && next.every((movie, index) => movie === previous[index]) ? previous : next
      })
      setCatalogVersion((version) => version + 1)
      setLoadError('')
    } catch (cause) {
      if (!signal?.aborted) setLoadError(errorMessage(cause))
    }
  }, [])

  // Profiles and configuration sit behind settings.read; the catalog still loads without them.
  const loadSettings = useCallback(
    async (signal?: AbortSignal) => {
      if (!canReadSettings) return
      const [profilesResult, configResult] = await Promise.allSettled([moviesApi.profiles(signal), moviesApi.config(signal)])
      if (signal?.aborted) return
      if (profilesResult.status === 'fulfilled') setProfiles(profilesResult.value)
      if (configResult.status === 'fulfilled') setConfig(configResult.value)
      const failed = [profilesResult, configResult].find((result) => result.status === 'rejected')
      setSetupError(failed ? errorMessage(failed.reason) : '')
    },
    [canReadSettings],
  )

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void loadCatalog(controller.signal)
    void loadSettings(controller.signal)
    // Settings saved elsewhere, a return to the page, or a slow timer catch up with server-side changes.
    const refreshAll = () => {
      void loadCatalog()
      void loadSettings()
    }
    const onReturn = () => pageVisible() && onMoviesRoute() && void loadCatalog()
    window.addEventListener('movies-changed', refreshAll)
    window.addEventListener('hashchange', onReturn)
    document.addEventListener('visibilitychange', onReturn)
    const timer = window.setInterval(onReturn, refreshMs)
    return () => {
      controller.abort()
      window.clearInterval(timer)
      window.removeEventListener('movies-changed', refreshAll)
      window.removeEventListener('hashchange', onReturn)
      document.removeEventListener('visibilitychange', onReturn)
    }
  }, [loadCatalog, loadSettings, pageVisible])

  useEffect(() => () => watchTimers.current.forEach((timer) => window.clearTimeout(timer)), [])

  // The library stays mounted under the title page, so going back returns to the same scroll position.
  const showMovie = (id: string, tab: DetailTab) => {
    setDetail((current) => {
      if (!current?.open) listScroll.current = window.scrollY
      return { id, tab, open: true, at: Date.now() }
    })
    window.scrollTo(0, 0)
  }
  const hideMovie = () => {
    setDetail(null)
    requestAnimationFrame(() => window.scrollTo(0, listScroll.current))
  }

  // A link such as #movies?open=<id> opens that movie once the catalog has loaded; &releases=1 opens its release picker and &subtitles=1 its subtitles.
  const { opened, close: closeLink } = useItemLink({
    route: 'movies',
    ids: useMemo(() => movies?.map((movie) => movie.id) ?? null, [movies]),
    fetch: (id) =>
      moviesApi.get(id).then(
        (movie) => (setMovies((list) => list && [movie, ...list.filter((item) => item.id !== movie.id)]), true),
        () => false,
      ),
    open: (id) => showMovie(id, readRouteQuery().has('releases') ? 'releases' : readRouteQuery().has('subtitles') ? 'subtitles' : 'overview'),
    close: () => hideMovie(),
    missing: () => toast('That movie is no longer in the library', { tone: 'error' }),
  })

  // Replaces changed movies in place; unchanged ones keep their identity so polling does not re-render the grid.
  const merge = useCallback((updates: Movie[]) => {
    const byId = new Map(updates.map((movie) => [movie.id, movie]))
    setMovies((list) => {
      if (!list) return list
      let changed = false
      const next = list.map((movie) => {
        const update = byId.get(movie.id)
        if (!update || JSON.stringify(update) === JSON.stringify(movie)) return movie
        changed = true
        return update
      })
      return changed ? next : list
    })
  }, [])

  // A grab changes the movie's state at once; watching keeps it fresh until the download shows up.
  const grabbed = useCallback(
    (id: string) => {
      setWatched((previous) => (previous.includes(id) ? previous : [...previous, id]))
      watchTimers.current.push(window.setTimeout(() => setWatched((previous) => previous.filter((item) => item !== id)), watchMs))
      void moviesApi.get(id).then((movie) => merge([movie]), () => undefined)
    },
    [merge],
  )

  // Poll only movies with live work or a fresh grab; the whole catalog refreshes on the slow timer.
  const pollKey = useMemo(
    () => [...new Set([...(movies ?? []).filter((movie) => liveStates.has(movieState(movie))).map((movie) => movie.id), ...watched])].sort().join(','),
    [movies, watched],
  )
  useEffect(() => {
    if (!pollKey) return
    const tick = async () => {
      if (!pageVisible()) return
      const results = await Promise.allSettled(pollKey.split(',').map((id) => moviesApi.get(id)))
      merge(results.flatMap((result) => (result.status === 'fulfilled' ? [result.value] : [])))
    }
    const timer = window.setInterval(() => void tick(), pollMs)
    return () => window.clearInterval(timer)
  }, [pollKey, pageVisible, merge])

  const saveMovie = useCallback(
    async (movie: Movie) => {
      const saved = await moviesApi.update(movie)
      merge([saved])
      return saved
    },
    [merge],
  )

  const removeMovie = useCallback(async (id: string, deleteFiles: boolean) => {
    await moviesApi.remove(id, deleteFiles)
    setMovies((list) => list?.filter((item) => item.id !== id) ?? list)
  }, [])

  const addMovie = useCallback(async (input: AddMovieInput) => {
    const movie = await moviesApi.add(input)
    setMovies((list) => [movie, ...(list ?? []).filter((item) => item.id !== movie.id)])
    return movie
  }, [])

  const bulkEdit = useCallback(async (input: BulkEditInput) => merge(await moviesApi.bulkEdit(input)), [merge])

  const imported = useCallback((movie: Movie) => setMovies((list) => [movie, ...(list ?? []).filter((item) => item.id !== movie.id)]), [])

  const openMovie = useCallback(
    (id: string, detailTab: DetailTab = 'overview') => {
      opened(id)
      showMovie(id, detailTab)
    },
    [opened],
  )

  const counts = useMemo(() => {
    const today = startOfToday()
    return {
      wanted: wantedMovies(movies ?? []).length,
      upcoming: (movies ?? []).filter((movie) => (releasedTimestamp(movie) ?? -1) >= today).length,
    }
  }, [movies])

  const roots = config?.rootFolders ?? []
  const detailMovie = detail && movies?.find((movie) => movie.id === detail.id)

  const tabs: TabItem<Tab>[] = [
    { id: 'library', label: 'Library' },
    { id: 'wanted', label: 'Wanted', count: counts.wanted + (canReadSubtitles ? subtitles.total : 0), tone: 'warning' },
    { id: 'upcoming', label: 'Upcoming', count: counts.upcoming },
    { id: 'activity', label: 'Activity' },
    ...(canReadSettings ? [{ id: 'profiles' as const, label: 'Profiles' }, { id: 'watchlists' as const, label: 'Watchlists' }] : []),
  ]
  // A tab can disappear when permissions change; fall back instead of rendering an empty panel.
  const activeTab = tabs.some((item) => item.id === tab) ? tab : 'library'
  const panel = (id: Tab, content: ReactNode) => activeTab === id && <div {...tabPanelProps('movies', id, true)}>{content}</div>
  const scanAvailable = canWrite && canReadSettings
  const addActions = canWrite && (
    <>
      {scanAvailable && (
        <Button variant="ghost" onClick={() => setDialog('scan')} aria-label="Scan folder" className="max-sm:px-2.5">
          <FolderSearchIcon data-icon="inline-start" className="sm:hidden" />
          <span className="max-sm:hidden">Scan folder</span>
        </Button>
      )}
      <Button onClick={() => setDialog('add')} aria-label="Add movie" className="max-sm:px-2.5">
        <PlusIcon data-icon="inline-start" />
        <span className="max-sm:hidden">Add</span>
      </Button>
    </>
  )

  return (
    <div ref={rootRef}>
      {detailMovie && detail && (
        <MovieDetail
          key={detail.at}
          movie={detailMovie}
          profiles={profiles}
          roots={roots}
          initialTab={detail.tab}
          onClose={() => {
            hideMovie()
            closeLink()
          }}
          onSave={saveMovie}
          onRemove={removeMovie}
          onMerge={(movie) => merge([movie])}
          onGrabbed={grabbed}
        />
      )}
      <div hidden={Boolean(detailMovie)} className="flex flex-col gap-5">
        <PageHeader
          title="Movies"
          count={movies && movies.length > 0 ? movies.length.toLocaleString() : undefined}
        />

        {loadError && <ErrorNote onRetry={() => void loadCatalog()}>{movies ? 'Could not refresh the catalog.' : 'Could not load the catalog.'} {loadError}</ErrorNote>}
        {setupError && <ErrorNote onRetry={() => void loadSettings()}>Some movie settings could not be loaded. {setupError}</ErrorNote>}

        {movies === null ? (
          !loadError && (
            <div className="space-y-5">
              <Skeleton className="h-4 w-72" />
              <Skeleton className="h-9 w-full max-w-xl" />
              <SkeletonPosters count={18} label="Loading movies" />
            </div>
          )
        ) : (
          <>
            <Tabs label="Movie sections" idBase="movies" items={tabs} value={activeTab} onChange={setTab} />
            <div className="min-h-[50vh]">
              <div {...tabPanelProps('movies', 'library', activeTab === 'library')}>
                {movies.length === 0 ? (
                  <EmptyState
                    title="No movies yet"
                    description={canWrite ? 'Add a title to start, or scan a folder of movies you already have.' : 'Movies appear here once someone with library access adds them.'}
                    action={
                      canWrite && (
                        <>
                          <Button onClick={() => setDialog('add')}>Add movie</Button>
                          {scanAvailable && <Button variant="outline" onClick={() => setDialog('scan')}>Scan folder</Button>}
                        </>
                      )
                    }
                  />
                ) : (
                  <LibraryView movies={movies} profiles={profiles} roots={roots} canWrite={canWrite} canReadSettings={canReadSettings} onOpenMovie={openMovie} onBulkEdit={bulkEdit} actions={addActions} />
                )}
              </div>
              {panel('wanted', <WantedList movies={movies} canWrite={canWrite} subtitles={canReadSubtitles ? subtitles : undefined} onOpenMovie={openMovie} onCatalogChanged={() => void loadCatalog()} />)}
              {panel('upcoming', <UpcomingList movies={movies} onOpenMovie={openMovie} />)}
              {panel('activity', <ActivityList movies={movies} refreshKey={catalogVersion} onOpenMovie={openMovie} />)}
              {/* Profiles stay mounted so an unsaved draft survives a tab switch. */}
              {canReadSettings && (
                <div {...tabPanelProps('movies', 'profiles', activeTab === 'profiles')}>
                  <QualityProfilesTab profiles={profiles} canWrite={can(accessPermissions.settingsWrite)} onChanged={() => void loadSettings()} />
                </div>
              )}
              {panel('watchlists', <WatchlistsTab profiles={profiles} roots={roots} canWrite={can(accessPermissions.settingsWrite)} onCatalogChanged={() => void loadCatalog()} />)}
            </div>
          </>
        )}

        {canWrite && dialog === 'add' && (
          <AddMovieDialog movies={movies ?? []} profiles={profiles} roots={roots} canReadSettings={canReadSettings} onClose={() => setDialog(null)} onAdded={addMovie} onOpenMovie={openMovie} />
        )}

        {scanAvailable && dialog === 'scan' && (
          <ScanDialog movies={movies ?? []} roots={roots} importMode={config?.importMode ?? ''} onClose={() => setDialog(null)} onImported={imported} />
        )}
      </div>
    </div>
  )
}
