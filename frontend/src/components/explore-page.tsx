import { useState } from 'react'
import { cardKey, useExploreCards } from '@/components/explore-card'
import { Rail, RailSkeleton } from '@/components/home-rails'
import { TMDBAttribution } from '@/components/tmdb-attribution'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, useLive } from '@/lib/discovery-api'

// Streaming availability differs by country, so rows follow the browser's region.
function browserRegion() {
  try {
    return new Intl.Locale(navigator.language).maximize().region ?? 'US'
  } catch {
    return 'US'
  }
}

export function ExplorePage() {
  const { can } = useAuth()
  const [region] = useState(browserRegion)
  const live = useLive(`explore-${region}`, (signal) => discoveryApi.explore(region, signal), 60_000)
  const permissions = live.data?.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false }
  const cards = useExploreCards(permissions, (updated) =>
    live.update((view) => ({ ...view, rows: view.rows.map((row) => ({ ...row, cards: row.cards.map((item) => (cardKey(item) === cardKey(updated) ? updated : item)) })) })),
  )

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
  } else if (live.data?.rows.length === 0) {
    content = <EmptyState compact title="Nothing to explore yet" description="TMDB returned no titles. Try again later." />
  } else {
    content = live.data?.rows.map((row) => (
      <Rail key={row.id} title={row.title} count={row.cards.length}>
        {row.cards.map(cards.tile)}
      </Rail>
    ))
  }

  return (
    <div className="flex flex-col gap-8">
      <PageHeader title="Explore" description="What’s trending, popular, and top on streaming services, plus upcoming releases. Add or request a title and Constellarr downloads it for you." />
      {live.error && live.data && <ErrorNote onRetry={live.reload}>{live.error}</ErrorNote>}
      {content}
      <TMDBAttribution className="border-t border-border pt-6" />
      {cards.preview}
    </div>
  )
}
