import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { FilmIcon, LoaderCircleIcon, SearchIcon, SparklesIcon, TvIcon, XIcon } from 'lucide-react'
import { cn } from 'cn'
import { cardKey, useExploreCards } from '@/components/explore-card'
import {
  CinemaFeatureBanner,
  DualFeatureBanners,
  ExploreHero,
  ExplorePosterCard,
  ExploreShelf,
  ExploreSkeleton,
  LandscapeCard,
  RankedCard,
  RecommendationsShowcase,
  StreamingHub,
} from '@/components/explore-showcase'
import { ExploreTitle } from '@/components/explore-title'
import { TMDBAttribution } from '@/components/tmdb-attribution'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { toast } from '@/components/ui/toast'
import { useLoad } from '@/components/users-data'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { cloudApi } from '@/lib/cloud-api'
import {
  discoveryApi,
  type Explore,
  type ExploreCard,
  type Recommendation,
  type RecommendationCandidate,
  type TailoredView,
} from '@/lib/discovery-api'
import { useEvents } from '@/lib/events'
import { exploreTitleOf } from '@/lib/navigation'
import { useRowAction } from '@/lib/use-downloads'

type MediaFilter = 'all' | 'movie' | 'tv'

const streamingRowIds = new Set(['netflix', 'prime-video', 'disney-plus', 'max', 'apple-tv', 'hulu', 'paramount-plus', 'peacock'])
const isStreamingRow = (id: string) => streamingRowIds.has(id)

// Streaming availability differs by country, so rows follow the browser's region.
function browserRegion() {
  try {
    return new Intl.Locale(navigator.language).maximize().region ?? 'US'
  } catch {
    return 'US'
  }
}

// Stale-while-revalidate caches keyed by authenticated user so switching accounts or signing out never leaks personalized data.
const memoryCache = new Map<string, Explore>()
const tailoredCache = new Map<string, TailoredView>()

const cacheKey = (userId: string, region: string) => `${userId}:${region}`
const storageKey = (userId: string, region: string) => `constellarr:explore:${userId}:${region}`

function clearExploreCaches() {
  memoryCache.clear()
  tailoredCache.clear()
}

if (typeof window !== 'undefined') {
  window.addEventListener('constellarr:signed-out', clearExploreCaches)
}

function readCache(userId: string, region: string): Explore | null {
  if (!userId) return null
  const key = cacheKey(userId, region)
  const inMem = memoryCache.get(key)
  if (inMem) return inMem
  try {
    const raw = window.sessionStorage.getItem(storageKey(userId, region))
    if (!raw) return null
    const parsed = JSON.parse(raw) as Explore
    if (parsed && Array.isArray(parsed.rows)) {
      memoryCache.set(key, parsed)
      return parsed
    }
  } catch {
    // Ignore unavailable or malformed session storage.
  }
  return null
}

function writeCache(userId: string, region: string, data: Explore) {
  if (!userId) return
  memoryCache.set(cacheKey(userId, region), data)
  try {
    window.sessionStorage.setItem(storageKey(userId, region), JSON.stringify(data))
  } catch {
    // Ignore storage quota errors.
  }
}

// Page and rail scroll positions by Explore history entry; Back from a title or library page returns here.
const positions = new Map<string, { y: number; rails: Record<string, number> }>()

function entryKey() {
  const state = window.history.state as { explore?: string } | null
  if (state?.explore) return state.explore
  const key = `${Date.now()}-${Math.random()}`
  window.history.replaceState({ ...state, explore: key }, '')
  return key
}

const subscribeHash = (onChange: () => void) => {
  window.addEventListener('hashchange', onChange)
  return () => window.removeEventListener('hashchange', onChange)
}

function uniqueCards(cards: ExploreCard[]) {
  const seen = new Set<string>()
  return cards.filter((card) => {
    const key = cardKey(card)
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })
}

function CloudRecommendations({ onChanged }: { onChanged: () => void }) {
  const { data, setData, error, retry } = useLoad(cloudApi.personalization)
  const [pending, run] = useRowAction()
  if (error) return <ErrorNote onRetry={retry}>Couldn’t load your Cloud preferences. {error}</ErrorNote>
  if (!data || (!data.available && !data.enabled)) return null
  return (
    <Switch
      className="items-center border-t border-border pt-3"
      label="Cloud recommendations"
      description={data.available
        ? 'Share your top genres with Cloud AI for movie and TV picks. Your server works them out locally from your library and Jellyfin activity.'
        : 'Cloud AI is paused. Turn this off to stop sharing your top genres when it becomes available again.'}
      checked={data.enabled}
      disabled={Boolean(pending)}
      onChange={enabled => void run('personalize', async () => {
        setData(await cloudApi.personalize({ enabled }))
        onChanged()
      }, enabled ? 'Cloud recommendations enabled' : 'Cloud recommendations turned off')}
    />
  )
}

export function ExplorePage() {
  const { can, user } = useAuth()
  const userId = user?.id ?? ''
  const title = exploreTitleOf(useSyncExternalStore(subscribeHash, () => window.location.hash))
  const showing = title !== null
  const [region] = useState(browserRegion)
  const [streaming, setStreaming] = useState(false)
  const [data, setData] = useState<Explore | null>(() => readCache(userId, region))
  const [error, setError] = useState('')
  const [tick, setTick] = useState(0)

  const [mediaFilter, setMediaFilter] = useState<MediaFilter>('all')
  const [genreFilter, setGenreFilter] = useState('')
  const [query, setQuery] = useState('')
  const [searchState, setSearchState] = useState<{ key: string; loading: boolean; error: string; cards: ExploreCard[] }>({
    key: '',
    loading: false,
    error: '',
    cards: [],
  })

  // Optional AI recommendations load independently so they never delay Explore.
  const [tailored, setTailored] = useState<TailoredView | null>(() => (userId ? tailoredCache.get(userId) ?? null : null))
  const [tailoredTick, setTailoredTick] = useState(0)
  const [refreshingTailored, setRefreshingTailored] = useState(false)
  const [acceptingKey, setAcceptingKey] = useState('')
  const [acceptedKeys, setAcceptedKeys] = useState<Record<string, boolean>>({})

  const [loadedUser, setLoadedUser] = useState(userId)
  if (loadedUser !== userId) {
    setLoadedUser(userId)
    setData(readCache(userId, region))
    setError('')
    setTailored(userId ? tailoredCache.get(userId) ?? null : null)
    setAcceptedKeys({})
    setSearchState({ key: '', loading: false, error: '', cards: [] })
  }

  const reload = useCallback(() => setTick((value) => value + 1), [])
  const reloadTailored = useCallback(() => setTailoredTick((value) => value + 1), [])

  useEffect(() => {
    const controller = new AbortController()
    discoveryApi.explore(region, controller.signal).then(
      (fresh) => {
        writeCache(userId, region, fresh)
        setData(fresh)
        setError('')
      },
      (cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      },
    )
    return () => controller.abort()
  }, [userId, region, tick])

  useEffect(() => {
    const pollMs = streaming ? 0 : 60_000
    if (!pollMs) return
    const refresh = () => {
      if (!document.hidden) reload()
    }
    const timer = window.setInterval(refresh, pollMs)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [streaming, reload])

  useEffect(() => {
    const controller = new AbortController()
    discoveryApi.exploreTailored(controller.signal).then(
      (view) => {
        if (userId) tailoredCache.set(userId, view)
        setTailored(view)
      },
      () => {
        // Recommendations are optional on Explore; ignore errors quietly.
      },
    )
    return () => controller.abort()
  }, [userId, tailoredTick])

  // Poll briefly while a background tailored refresh is running in case the event stream is closed.
  useEffect(() => {
    if (!tailored?.refreshing) return
    const timer = window.setInterval(reloadTailored, 4_000)
    return () => window.clearInterval(timer)
  }, [tailored?.refreshing, reloadTailored])

  // Debounced live search right inside Explore; refreshes silently on library/request events.
  const searchTick = useRef(tick)
  useEffect(() => {
    const isRefresh = searchTick.current !== tick
    searchTick.current = tick
    const trimmed = query.trim()
    if (!trimmed) return
    const key = `${mediaFilter}:${trimmed}`
    const controller = new AbortController()
    const run = () => {
      if (!isRefresh) setSearchState((current) => ({ ...current, key, loading: true, error: '' }))
      discoveryApi.exploreSearch(trimmed, mediaFilter === 'all' ? undefined : mediaFilter, controller.signal).then(
        (result) => setSearchState({ key, loading: false, error: '', cards: result.cards ?? [] }),
        (cause) => {
          if (controller.signal.aborted) return
          setSearchState((current) =>
            isRefresh && current.key === key && !current.loading ? current : { key, loading: false, error: errorMessage(cause), cards: [] },
          )
        },
      )
    }
    if (isRefresh) {
      run()
      return () => controller.abort()
    }
    const timer = window.setTimeout(run, 240)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [query, mediaFilter, tick])

  const connected = useEvents((topic) => {
    if (['requests', 'movies', 'tv', 'resync'].includes(topic)) reload()
    if (['recommendations', 'resync'].includes(topic)) reloadTailored()
  })
  if (connected !== streaming) setStreaming(connected)

  const ready = data !== null
  const list = useRef<HTMLDivElement>(null)

  useLayoutEffect(() => {
    const node = list.current
    if (showing || !ready || !node) return
    const key = entryKey()
    const saved = positions.get(key) ?? { y: window.scrollY, rails: {} }
    positions.set(key, saved)
    for (const section of node.querySelectorAll('section[aria-label]')) {
      const left = saved.rails[section.getAttribute('aria-label') ?? '']
      const rail = section.querySelector('.overflow-x-auto')
      if (rail && left !== undefined) rail.scrollLeft = left
    }
    window.scrollTo(0, saved.y)
    const remember = (event: Event) => {
      const label = event.target instanceof HTMLElement && node.contains(event.target) ? event.target.closest('section')?.getAttribute('aria-label') : null
      if (label) saved.rails[label] = (event.target as HTMLElement).scrollLeft
      else if (event.target === document) saved.y = window.scrollY
    }
    document.addEventListener('scroll', remember, { capture: true, passive: true })
    return () => document.removeEventListener('scroll', remember, { capture: true })
  }, [showing, ready])

  const permissions = data?.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false }

  const replaceCard = useCallback(
    (updated: ExploreCard) => {
      setData((view) => {
        if (!view) return view
        const next: Explore = {
          ...view,
          rows: (view.rows ?? []).map((row) => ({
            ...row,
            cards: (row.cards ?? []).map((item) => (cardKey(item) === cardKey(updated) ? updated : item)),
          })),
        }
        writeCache(userId, region, next)
        return next
      })
      setSearchState((current) => ({
        ...current,
        cards: current.cards.map((item) => (cardKey(item) === cardKey(updated) ? updated : item)),
      }))
    },
    [userId, region],
  )

  const cards = useExploreCards(permissions, replaceCard)

  const acceptCandidate = async (recommendation: Recommendation, candidate: RecommendationCandidate, index: number, action: 'add' | 'request') => {
    const key = `${recommendation.id}-${index}`
    setAcceptingKey(key)
    try {
      const result = await discoveryApi.accept(recommendation.id, { candidate: index, action, monitored: false })
      setAcceptedKeys((current) => ({ ...current, [key]: true }))
      setTailored((current) => {
        if (!current) return current
        const next = { ...current, recommendation: result.recommendation }
        if (userId) tailoredCache.set(userId, next)
        return next
      })
      toast(action === 'add' ? `Added ${candidate.title} to library.` : `Requested ${candidate.title}.`, { tone: 'success' })
    } catch (cause) {
      toast(`${candidate.title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setAcceptingKey('')
    }
  }

  const dismissCandidate = async (recommendation: Recommendation, index: number) => {
    try {
      const updated = await discoveryApi.dismiss(recommendation.id, index)
      setTailored((current) => {
        if (!current) return current
        const next = { ...current, recommendation: updated }
        if (userId) tailoredCache.set(userId, next)
        return next
      })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    }
  }

  const refreshTailored = async () => {
    setRefreshingTailored(true)
    try {
      const view = await discoveryApi.refreshExploreTailored()
      if (userId) tailoredCache.set(userId, view)
      setTailored(view)
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setRefreshingTailored(false)
    }
  }

  const rows = useMemo(() => data?.rows ?? [], [data])
  const allCards = useMemo(() => uniqueCards(rows.flatMap((row) => row.cards ?? [])), [rows])

  // Derive top genres from the loaded catalog so mood pills always match live content.
  const topGenres = useMemo(() => {
    const counts = new Map<string, number>()
    for (const card of allCards) {
      if (mediaFilter !== 'all' && card.mediaType !== mediaFilter) continue
      for (const genre of card.genres ?? []) {
        counts.set(genre, (counts.get(genre) ?? 0) + 1)
      }
    }
    return [...counts.entries()]
      .sort((a, b) => b[1] - a[1])
      .slice(0, 10)
      .map(([name]) => name)
  }, [allCards, mediaFilter])

  const activeGenre = topGenres.includes(genreFilter) ? genreFilter : ''

  // Curate editorial sections for the full discovery view without repeating the same lead titles everywhere.
  const curated = useMemo(() => {
    const byId = new Map(rows.map((row) => [row.id, row]))
    const trendingWeek = byId.get('trending-week')?.cards ?? []
    const trendingDay = byId.get('trending-day')?.cards ?? []
    const popularMovies = byId.get('popular-movies')?.cards ?? []
    const popularTV = byId.get('popular-tv')?.cards ?? []
    const upcoming = byId.get('upcoming')?.cards ?? []
    const streamingRows = rows.filter((row) => isStreamingRow(row.id) && (row.cards?.length ?? 0) > 0)
    const extraRows = rows.filter(
      (row) => !['trending-week', 'trending-day', 'popular-movies', 'popular-tv', 'upcoming'].includes(row.id) && !isStreamingRow(row.id),
    )

    const heroPool = trendingWeek.length > 0 ? trendingWeek : allCards
    const withBackdrop = heroPool.filter((card) => Boolean(card.backdrop))
    const heroSlides = (withBackdrop.length >= 3 ? withBackdrop : heroPool).slice(0, 6)
    const heroKeys = new Set(heroSlides.map(cardKey))

    const topTen = trendingWeek.slice(0, 10)

    const featuredMovie =
      popularMovies.find((card) => Boolean(card.backdrop) && !heroKeys.has(cardKey(card))) ??
      popularMovies.find((card) => Boolean(card.backdrop)) ??
      popularMovies[0]
    const featuredTV =
      popularTV.find((card) => Boolean(card.backdrop) && !heroKeys.has(cardKey(card))) ??
      popularTV.find((card) => Boolean(card.backdrop)) ??
      popularTV[0]

    const duo = [
      featuredMovie && { card: featuredMovie, tag: 'Movie of the Moment', accent: 'from-[#ffd60a]/25' },
      featuredTV && { card: featuredTV, tag: 'Series to Binge', accent: 'from-[#64d2ff]/25' },
    ].filter(Boolean) as { card: ExploreCard; tag: string; accent: string }[]

    const upcomingLead = upcoming.find((card) => Boolean(card.backdrop)) ?? upcoming[0]
    const upcomingRest = upcomingLead ? upcoming.filter((card) => cardKey(card) !== cardKey(upcomingLead)) : upcoming

    const gems = allCards
      .filter((card) => card.rating >= 7.5 && !card.libraryId && !heroKeys.has(cardKey(card)))
      .sort((a, b) => b.rating - a.rating)
      .slice(0, 16)

    return { heroSlides, topTen, trendingDay, popularMovies, popularTV, upcomingLead, upcomingRest, streamingRows, extraRows, duo, gems }
  }, [rows, allCards])

  const filteredCards = useMemo(() => {
    if (mediaFilter === 'all' && !activeGenre) return []
    return allCards.filter((card) => {
      if (mediaFilter !== 'all' && card.mediaType !== mediaFilter) return false
      if (activeGenre && !(card.genres ?? []).includes(activeGenre)) return false
      return true
    })
  }, [allCards, mediaFilter, activeGenre])

  const trimmedQuery = query.trim()
  const searchKey = `${mediaFilter}:${trimmedQuery}`
  const searching = trimmedQuery.length > 0
  const searchResults = searchState.key === searchKey ? searchState.cards : []
  const searchLoading = searching && (searchState.loading || searchState.key !== searchKey)
  const isFiltered = !searching && (mediaFilter !== 'all' || Boolean(activeGenre))

  let body
  if (error && !data) {
    body = (
      <EmptyState
        compact
        title="Explore is unavailable"
        description={error}
        action={
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="outline" onClick={reload}>Try again</Button>
            {can('settings.read') && <Button asChild variant="ghost"><a href="#connections">Open Connections</a></Button>}
          </div>
        }
      />
    )
  } else if (!data) {
    body = <ExploreSkeleton />
  } else if (rows.length === 0) {
    body = <EmptyState compact title="Nothing to explore yet" description="TMDB returned no titles. Try again later." />
  } else if (searching) {
    const topMatch = searchResults.find((card) => Boolean(card.backdrop)) ?? searchResults[0]
    const remaining = topMatch ? searchResults.filter((card) => cardKey(card) !== cardKey(topMatch)) : searchResults
    body = (
      <div className="flex flex-col gap-8 animate-reveal-up">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h2 className="font-display text-[22px] tracking-[-0.02em]">
            Results for “{trimmedQuery}”
            {!searchLoading && <span className="figures ml-2.5 text-[15px] font-medium text-muted-foreground">{searchResults.length}</span>}
          </h2>
          <Button size="xs" variant="ghost" onClick={() => setQuery('')} className="rounded-full">
            Back to showcase
          </Button>
        </div>

        {searchState.error && searchState.key === searchKey && <ErrorNote>{searchState.error}</ErrorNote>}

        {searchLoading ? (
          <div className="grid grid-cols-[repeat(auto-fill,minmax(138px,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(164px,1fr))]">
            {Array.from({ length: 10 }, (_, index) => (
              <div key={index} className="space-y-2">
                <div className="relative aspect-[2/3] overflow-hidden rounded-xl bg-muted">
                  <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.05] to-transparent animate-shimmer" />
                </div>
                <div className="h-3.5 w-3/4 rounded bg-muted" />
              </div>
            ))}
          </div>
        ) : searchResults.length === 0 ? (
          <EmptyState compact title="No matching titles" description="Try another title, or switch between Movies and TV." />
        ) : (
          <>
            {topMatch && (
              <CinemaFeatureBanner
                card={topMatch}
                eyebrow="Top Match"
                variant="match"
                permissions={permissions}
                busy={cards.busy}
                onAcquire={cards.acquire}
              />
            )}
            {remaining.length > 0 && (
              <div className="grid grid-cols-[repeat(auto-fill,minmax(138px,1fr))] gap-x-4 gap-y-6 sm:grid-cols-[repeat(auto-fill,minmax(164px,1fr))]">
                {remaining.map((card, index) => (
                  <ExplorePosterCard
                    key={cardKey(card)}
                    card={card}
                    permissions={permissions}
                    busy={cards.busy}
                    onAcquire={cards.acquire}
                    className="w-full"
                    delayMs={Math.min(index, 10) * 28}
                  />
                ))}
              </div>
            )}
          </>
        )}
      </div>
    )
  } else if (isFiltered) {
    const label = [activeGenre, mediaFilter === 'movie' ? 'Movies' : mediaFilter === 'tv' ? 'TV Series' : 'Titles'].filter(Boolean).join(' ')
    const filteredHero = filteredCards.filter((card) => Boolean(card.backdrop)).slice(0, 5)
    body = (
      <div key={`${mediaFilter}-${activeGenre}`} className="flex flex-col gap-9 animate-reveal-up">
        {filteredHero.length > 0 && (
          <ExploreHero
            slides={filteredHero}
            eyebrow={`Featured ${label}`}
            permissions={permissions}
            busy={cards.busy}
            onAcquire={cards.acquire}
          />
        )}
        <section aria-label={label} className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="font-display text-[22px] tracking-[-0.02em]">
                {label}
                <span className="figures ml-2.5 text-[15px] font-medium text-muted-foreground">{filteredCards.length}</span>
              </h2>
            </div>
            <Button
              size="xs"
              variant="outline"
              onClick={() => {
                setMediaFilter('all')
                setGenreFilter('')
              }}
              className="rounded-full"
            >
              Reset filters
            </Button>
          </div>

          {filteredCards.length === 0 ? (
            <EmptyState compact title={`No ${label.toLowerCase()} right now`} description="Try clearing the genre filter or search TMDB directly above." />
          ) : (
            <div className="grid grid-cols-[repeat(auto-fill,minmax(138px,1fr))] gap-x-4 gap-y-6 sm:grid-cols-[repeat(auto-fill,minmax(164px,1fr))]">
              {filteredCards.map((card, index) => (
                <ExplorePosterCard
                  key={cardKey(card)}
                  card={card}
                  permissions={permissions}
                  busy={cards.busy}
                  onAcquire={cards.acquire}
                  className="w-full"
                  delayMs={Math.min(index, 12) * 24}
                />
              ))}
            </div>
          )}
        </section>
      </div>
    )
  } else {
    body = (
      <div className="flex flex-col gap-11">
        {/* 1. Full-bleed rotating hero stage. */}
        <ExploreHero
          slides={curated.heroSlides}
          permissions={permissions}
          busy={cards.busy}
          onAcquire={cards.acquire}
        />

        {/* 2. Signature Top 10 ranked poster shelf. */}
        {curated.topTen.length > 0 && (
          <ExploreShelf
            title="Top 10 This Week"
            subtitle="What everyone is watching right now"
            count={curated.topTen.length}
          >
            {curated.topTen.map((card, index) => (
              <RankedCard
                key={cardKey(card)}
                card={card}
                rank={index + 1}
                permissions={permissions}
                busy={cards.busy}
                onAcquire={cards.acquire}
              />
            ))}
          </ExploreShelf>
        )}

        {/* 3. Recommendations & Critically Acclaimed showcase. */}
        <RecommendationsShowcase
          tailored={tailored}
          refreshing={refreshingTailored || Boolean(tailored?.refreshing)}
          onRefresh={() => void refreshTailored()}
          onDismissCandidate={(rec, index) => void dismissCandidate(rec, index)}
          gems={curated.gems}
          permissions={permissions}
          busy={cards.busy}
          onAcquire={cards.acquire}
          onAcceptCandidate={(rec, candidate, index, action) => void acceptCandidate(rec, candidate, index, action)}
          acceptingKey={acceptingKey}
          acceptedKeys={acceptedKeys}
        />

        {/* 4. Wide 16:9 scene showcase for Trending Today. */}
        {curated.trendingDay.length > 0 && (
          <ExploreShelf
            title="Trending Today"
            subtitle="Fresh buzz across cinema and television"
            count={curated.trendingDay.length}
            lazy
          >
            {curated.trendingDay.map((card) => (
              <LandscapeCard
                key={cardKey(card)}
                card={card}
                permissions={permissions}
                busy={cards.busy}
                onAcquire={cards.acquire}
              />
            ))}
          </ExploreShelf>
        )}

        {/* 5. Side-by-side Movie & Series editor spotlights. */}
        <DualFeatureBanners
          items={curated.duo}
          permissions={permissions}
          busy={cards.busy}
          onAcquire={cards.acquire}
        />

        {/* 6. Interactive Streaming Platforms Hub. */}
        <StreamingHub
          rows={curated.streamingRows}
          permissions={permissions}
          busy={cards.busy}
          onAcquire={cards.acquire}
        />

        {/* 7. Popular Movies shelf. */}
        {curated.popularMovies.length > 0 && (
          <ExploreShelf title="Popular Movies" subtitle="Crowd favorites ready to add" count={curated.popularMovies.length} lazy>
            {curated.popularMovies.map((card) => (
              <ExplorePosterCard key={cardKey(card)} card={card} permissions={permissions} busy={cards.busy} onAcquire={cards.acquire} />
            ))}
          </ExploreShelf>
        )}

        {/* 8. Asymmetric full-width Coming Soon cinema banner + Upcoming shelf. */}
        {curated.upcomingLead && (
          <CinemaFeatureBanner
            card={curated.upcomingLead}
            eyebrow="Coming Soon Spotlight"
            permissions={permissions}
            busy={cards.busy}
            onAcquire={cards.acquire}
          />
        )}
        {curated.upcomingRest.length > 0 && (
          <ExploreShelf title="Upcoming Releases" subtitle="Add early so Constellarr grabs them when they drop" count={curated.upcomingRest.length} lazy>
            {curated.upcomingRest.map((card) => (
              <ExplorePosterCard key={cardKey(card)} card={card} permissions={permissions} busy={cards.busy} onAcquire={cards.acquire} />
            ))}
          </ExploreShelf>
        )}

        {/* 9. Popular TV shelf. */}
        {curated.popularTV.length > 0 && (
          <ExploreShelf title="Popular Series" subtitle="Binge-worthy shows trending globally" count={curated.popularTV.length} lazy>
            {curated.popularTV.map((card) => (
              <ExplorePosterCard key={cardKey(card)} card={card} permissions={permissions} busy={cards.busy} onAcquire={cards.acquire} />
            ))}
          </ExploreShelf>
        )}

        {/* Any additional backend rows render gracefully without dropping data. */}
        {curated.extraRows.map((row) => (
          <ExploreShelf key={row.id} title={row.title} count={row.cards?.length ?? 0} lazy>
            {(row.cards ?? []).map((card) => (
              <ExplorePosterCard key={cardKey(card)} card={card} permissions={permissions} busy={cards.busy} onAcquire={cards.acquire} />
            ))}
          </ExploreShelf>
        ))}
      </div>
    )
  }

  return (
    <>
      {title && <ExploreTitle key={`${title.kind}-${title.id}`} kind={title.kind} id={title.id} onUpdated={replaceCard} />}
      <div ref={list} hidden={showing} className="flex flex-col gap-6">
        {/* Sleek glass discovery command bar: scope pills, live inline search, and dynamic genre/mood filters. */}
        <header className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-3">
              <h1 className="font-display text-[26px] leading-none tracking-[-0.03em] sm:text-[30px]">Explore</h1>
              <div role="group" aria-label="Filter media type" className="inline-flex items-center gap-0.5 rounded-full border border-white/10 bg-white/[0.04] p-0.5">
                {([
                  { id: 'all', label: 'All', icon: SparklesIcon },
                  { id: 'movie', label: 'Movies', icon: FilmIcon },
                  { id: 'tv', label: 'TV', icon: TvIcon },
                ] as const).map(({ id, label, icon: Icon }) => {
                  const active = mediaFilter === id
                  return (
                    <button
                      key={id}
                      type="button"
                      aria-pressed={active}
                      onClick={() => setMediaFilter(id)}
                      className={cn(
                        'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full px-3 text-[12.5px] font-medium transition-all duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring',
                        active ? 'bg-white text-black shadow-sm' : 'text-muted-foreground hover:text-foreground',
                      )}
                    >
                      <Icon aria-hidden="true" className="size-3.5" />
                      {label}
                    </button>
                  )
                })}
              </div>
            </div>

            <div className="relative w-full sm:w-72 lg:w-80">
              <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-muted-foreground" />
              <input
                type="search"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Escape' && query) setQuery('')
                }}
                placeholder="Search movies & series…"
                aria-label="Search Explore"
                className="h-9 w-full rounded-full border border-white/12 bg-white/[0.05] pr-9 pl-9 text-[13.5px] text-foreground backdrop-blur-md transition-[border-color,background-color,box-shadow] outline-none placeholder:text-muted-foreground hover:border-white/22 focus:border-white/40 focus:bg-white/[0.08] focus:ring-3 focus:ring-white/10 [&::-webkit-search-cancel-button]:hidden"
              />
              {searchLoading ? (
                <LoaderCircleIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 animate-spin text-muted-foreground" />
              ) : (
                query && (
                  <button
                    type="button"
                    aria-label="Clear search"
                    onClick={() => setQuery('')}
                    className="absolute top-1/2 right-2 grid size-6 -translate-y-1/2 cursor-pointer place-items-center rounded-full text-muted-foreground hover:bg-white/10 hover:text-foreground"
                  >
                    <XIcon className="size-3.5" />
                  </button>
                )
              )}
            </div>
          </div>

          {topGenres.length > 0 && !searching && (
            <div role="group" aria-label="Filter by genre" className="scrollbar-none -mx-1 flex items-center gap-1.5 overflow-x-auto px-1 pb-0.5">
              <button
                type="button"
                aria-pressed={activeGenre === ''}
                onClick={() => setGenreFilter('')}
                className={cn(
                  'h-7 shrink-0 cursor-pointer rounded-full border px-3 text-[12px] font-medium transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring',
                  activeGenre === ''
                    ? 'border-white/25 bg-white/14 text-white'
                    : 'border-white/[0.08] bg-transparent text-muted-foreground hover:border-white/18 hover:text-foreground',
                )}
              >
                All genres
              </button>
              {topGenres.map((genre) => {
                const selected = activeGenre === genre
                return (
                  <button
                    key={genre}
                    type="button"
                    aria-pressed={selected}
                    onClick={() => setGenreFilter(selected ? '' : genre)}
                    className={cn(
                      'h-7 shrink-0 cursor-pointer rounded-full border px-3 text-[12px] font-medium transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring',
                      selected
                        ? 'border-white/25 bg-white/14 text-white'
                        : 'border-white/[0.08] bg-transparent text-muted-foreground hover:border-white/18 hover:text-foreground',
                    )}
                  >
                    {genre}
                  </button>
                )
              })}
            </div>
          )}
          <CloudRecommendations key={userId} onChanged={reloadTailored} />
        </header>

        {error && data && <ErrorNote onRetry={reload}>{error}</ErrorNote>}
        {body}
        <TMDBAttribution className="border-t border-border pt-6" />
      </div>
    </>
  )
}
