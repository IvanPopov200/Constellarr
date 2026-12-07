import { useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { cardKey, useExploreCards } from '@/components/explore-card'
import { ExploreTitle } from '@/components/explore-title'
import { Rail, RailSkeleton } from '@/components/home-rails'
import { TMDBAttribution } from '@/components/tmdb-attribution'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, useLive, type ExploreCard } from '@/lib/discovery-api'
import { useEvents } from '@/lib/events'
import { exploreTitleOf } from '@/lib/navigation'

// Streaming availability differs by country, so rows follow the browser's region.
function browserRegion() {
  try {
    return new Intl.Locale(navigator.language).maximize().region ?? 'US'
  } catch {
    return 'US'
  }
}

// Page and rail scroll positions by Explore history entry; they outlive the page, so Back from a library page returns to the same place.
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

export function ExplorePage() {
  const { can } = useAuth()
  const title = exploreTitleOf(useSyncExternalStore(subscribeHash, () => window.location.hash))
  const showing = title !== null
  const [region] = useState(browserRegion)
  const [streaming, setStreaming] = useState(false)
  // Request decisions and library changes reload the cards; polling covers only a closed event stream.
  const live = useLive(`explore-${region}`, (signal) => discoveryApi.explore(region, signal), streaming ? 0 : 60_000)
  const connected = useEvents((topic) => {
    if (['requests', 'movies', 'tv', 'resync'].includes(topic)) live.reload()
  })
  if (connected !== streaming) setStreaming(connected)
  const ready = live.data !== null
  const list = useRef<HTMLDivElement>(null)
  // The list's positions are restored once its rows have rendered, and only recorded from then on.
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
    // Rail scrolls do not bubble, so they are caught on the way down; the page's own scroll targets the document.
    const remember = (event: Event) => {
      const label = event.target instanceof HTMLElement && node.contains(event.target) ? event.target.closest('section')?.getAttribute('aria-label') : null
      if (label) saved.rails[label] = (event.target as HTMLElement).scrollLeft
      else if (event.target === document) saved.y = window.scrollY
    }
    document.addEventListener('scroll', remember, { capture: true, passive: true })
    return () => document.removeEventListener('scroll', remember, { capture: true })
  }, [showing, ready])
  const permissions = live.data?.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false }
  const replaceCard = (updated: ExploreCard) =>
    live.update((view) => ({ ...view, rows: (view.rows ?? []).map((row) => ({ ...row, cards: (row.cards ?? []).map((item) => (cardKey(item) === cardKey(updated) ? updated : item)) })) }))
  const cards = useExploreCards(permissions, replaceCard)

  let content
  if (live.error && !live.data) {
    content = (
      <EmptyState
        compact
        title="Explore is unavailable"
        description={live.error}
        action={
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="outline" onClick={live.reload}>Try again</Button>
            {can('settings.read') && <Button asChild variant="ghost"><a href="#connections">Open Connections</a></Button>}
          </div>
        }
      />
    )
  } else if (live.loading) {
    content = ['Trending this week', 'Popular movies', 'Popular TV'].map((title) => (
      <Rail key={title} title={title} count={0}>
        <RailSkeleton />
      </Rail>
    ))
  } else if (live.data && !live.data.rows?.length) {
    content = <EmptyState compact title="Nothing to explore yet" description="TMDB returned no titles. Try again later." />
  } else {
    content = live.data?.rows?.map((row) => (
      <Rail key={row.id} title={row.title} count={row.cards?.length ?? 0}>
        {row.cards?.map(cards.tile)}
      </Rail>
    ))
  }

  return (
    <>
      {title && <ExploreTitle key={`${title.kind}-${title.id}`} kind={title.kind} id={title.id} onUpdated={replaceCard} />}
      <div ref={list} hidden={showing} className="flex flex-col gap-8">
        <PageHeader title="Explore" description="What’s trending, popular, and top on streaming services, plus upcoming releases. Add or request a title and Constellarr downloads it for you." />
        {live.error && live.data && <ErrorNote onRetry={live.reload}>{live.error}</ErrorNote>}
        {content}
        <TMDBAttribution className="border-t border-border pt-6" />
      </div>
    </>
  )
}
