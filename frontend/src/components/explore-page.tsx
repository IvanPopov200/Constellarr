import { useState } from 'react'
import { Rail, RailSkeleton, railCard } from '@/components/home-rails'
import { libraryHref } from '@/components/requests-media'
import { TMDBAttribution } from '@/components/tmdb-attribution'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { PosterCard, Rating } from '@/components/ui/media'
import { PageHeader } from '@/components/ui/page'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, mediaTypeLabel, useLive, type ExploreCard, type Permissions } from '@/lib/discovery-api'

type Variant = 'success' | 'info' | 'warning' | 'destructive' | 'neutral'

// Streaming availability differs by country, so rows follow the browser's region.
function browserRegion() {
  try {
    return new Intl.Locale(navigator.language).maximize().region ?? 'US'
  } catch {
    return 'US'
  }
}

function cardState(card: ExploreCard): { label: string; variant: Variant } | null {
  switch (card.libraryStatus) {
    case 'available':
    case 'cutoff-unmet':
      return { label: 'In library', variant: 'success' }
    case 'downloading':
      return { label: 'Downloading', variant: 'info' }
    case 'importing':
      return { label: 'Importing', variant: 'info' }
    case 'failed':
    case 'import-failed':
      return { label: 'Failed', variant: 'destructive' }
    case undefined:
    case '':
      break
    default:
      return { label: card.libraryStatus === 'unmonitored' ? 'Not monitored' : 'Wanted', variant: 'neutral' }
  }
  if (card.requestStatus === 'approved' || card.requestStatus === 'approving') return { label: 'Approved', variant: 'info' }
  return card.requestStatus ? { label: 'Requested', variant: 'warning' } : null
}

// Library writers add directly; requesters ask; titles already tracked offer nothing.
function cardAction(card: ExploreCard, permissions: Permissions) {
  if (card.libraryId || card.requestId) return null
  if (permissions.libraryWrite) return 'add' as const
  return permissions.requestsWrite ? ('request' as const) : null
}

const key = (card: ExploreCard) => `${card.mediaType}-${card.tmdbId}`

export function ExplorePage() {
  const { can } = useAuth()
  const [region] = useState(browserRegion)
  const live = useLive(`explore-${region}`, (signal) => discoveryApi.explore(region, signal), 60_000)
  const [busy, setBusy] = useState('')
  const [shown, setShown] = useState<ExploreCard | null>(null)
  const permissions = live.data?.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false }

  async function acquire(card: ExploreCard, action: 'add' | 'request') {
    setBusy(key(card))
    try {
      const updated = await discoveryApi.exploreAcquire({ mediaType: card.mediaType, tmdbId: card.tmdbId, action })
      live.update((view) => ({ ...view, rows: view.rows.map((row) => ({ ...row, cards: row.cards.map((item) => (key(item) === key(card) ? { ...item, ...updated } : item)) })) }))
      setShown((current) => (current && key(current) === key(card) ? { ...current, ...updated } : current))
      toast(action === 'add' ? `Added ${card.title}; Constellarr is looking for a release.` : `Requested ${card.title}.`, { tone: 'success' })
    } catch (cause) {
      toast(`${card.title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy('')
    }
  }

  const actionButton = (card: ExploreCard, size: 'xs' | 'default') => {
    const action = cardAction(card, permissions)
    if (!action) return null
    return (
      <Button size={size} variant={size === 'xs' ? 'outline' : 'default'} busy={busy === key(card)} disabled={busy !== ''} onClick={() => void acquire(card, action)} aria-label={size === 'xs' ? `${action === 'add' ? 'Add' : 'Request'} ${card.title}` : undefined}>
        {action === 'add' ? 'Add' : 'Request'}
      </Button>
    )
  }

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
        {row.cards.map((card) => {
          const state = cardState(card)
          return (
            <PosterCard
              key={key(card)}
              className={railCard}
              title={card.title}
              poster={card.poster}
              kind={card.mediaType}
              badge={state && <Badge variant={state.variant}>{state.label}</Badge>}
              progress={card.libraryStatus === 'downloading' ? { value: card.progress ?? null, label: `Downloading ${card.title}` } : undefined}
              meta={[card.year, mediaTypeLabel(card.mediaType)].filter(Boolean).join(' · ')}
              footer={actionButton(card, 'xs')}
              onOpen={() => setShown(card)}
            />
          )
        })}
      </Rail>
    ))
  }

  const shownState = shown && cardState(shown)
  return (
    <div className="flex flex-col gap-8">
      <PageHeader title="Explore" description="What’s trending, popular, and top on streaming services, plus upcoming releases. Add or request a title and Constellarr downloads it for you." />
      {live.error && live.data && <ErrorNote onRetry={live.reload}>{live.error}</ErrorNote>}
      {content}
      <TMDBAttribution className="border-t border-border pt-6" />
      <DialogShell
        open={shown !== null}
        onClose={() => setShown(null)}
        title={shown?.title ?? ''}
        description={shown && [shown.year, mediaTypeLabel(shown.mediaType)].filter(Boolean).join(' · ')}
        footer={
          shown && (
            <>
              {shown.libraryId && <Button asChild variant="outline"><a href={libraryHref(shown.mediaType, shown.libraryId)}>Open in library</a></Button>}
              {shown.requestId && !shown.libraryId && <Button asChild variant="outline"><a href="#requests">View request</a></Button>}
              {actionButton(shown, 'default')}
            </>
          )
        }
      >
        {shown && (
          <div className="flex flex-col gap-4">
            {shown.backdrop && <img src={shown.backdrop} alt="" className="aspect-video w-full rounded-lg bg-muted object-cover" />}
            <div className="flex flex-wrap items-center gap-2 text-[13px] text-muted-foreground">
              {shownState && <Badge variant={shownState.variant}>{shownState.label}</Badge>}
              <Rating value={shown.rating} />
              <a href={`https://www.themoviedb.org/${shown.mediaType}/${shown.tmdbId}`} target="_blank" rel="noreferrer" className="underline decoration-foreground/30 underline-offset-4 hover:text-foreground">TMDB</a>
            </div>
            <p className="text-[14px] leading-relaxed">{shown.overview || 'No overview yet.'}</p>
          </div>
        )}
      </DialogShell>
    </div>
  )
}
