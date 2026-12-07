import { useState } from 'react'
import { railCard } from '@/components/home-rails'
import { libraryHref } from '@/components/requests-media'
import { SeasonRequestDialog } from '@/components/title-request'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { PosterCard } from '@/components/ui/media'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { exploreHref } from '@/lib/navigation'
import { discoveryApi, mediaTypeLabel, requestBadge, type ExploreCard, type Permissions } from '@/lib/discovery-api'

type Variant = 'success' | 'info' | 'warning' | 'destructive' | 'neutral'

// Library progress leads; otherwise the caller's own request, then whether the library wants the title.
export function cardState(card: ExploreCard): { label: string; variant: Variant } | null {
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
  }
  const request = requestBadge(card.requestStatus)
  if (request) return request
  if (!card.libraryStatus) return null
  return { label: card.libraryStatus === 'unmonitored' ? 'Not monitored' : 'Wanted', variant: 'neutral' }
}

// Library writers add titles not in the library; requesters ask for titles they have no open request for.
export function cardAction(card: ExploreCard, permissions: Permissions) {
  if (card.libraryId) return null
  if (permissions.libraryWrite) return 'add' as const
  return permissions.requestsWrite && (!card.requestId || card.requestStatus === 'rejected') ? ('request' as const) : null
}

export const cardKey = (card: ExploreCard) => `${card.mediaType}-${card.tmdbId}`

// Posters for TMDB titles that add or request in place and open their library or Explore title page.
// Requesting a series first asks for its seasons in dialog, which the caller renders once.
export function useExploreCards(permissions: Permissions, onUpdated: (card: ExploreCard) => void) {
  const [busy, setBusy] = useState('')
  const [picking, setPicking] = useState<ExploreCard | null>(null)

  async function acquire(card: ExploreCard, action: 'add' | 'request', quiet = false, seasons?: number[]) {
    setBusy(cardKey(card))
    try {
      onUpdated({ ...card, ...(await discoveryApi.exploreAcquire({ mediaType: card.mediaType, tmdbId: card.tmdbId, action, seasons })) })
      setPicking(null)
      if (!quiet) toast(action === 'add' ? `Added ${card.title}; Constellarr is looking for a release.` : `Requested ${card.title}.`, { tone: 'success' })
      return true
    } catch (cause) {
      toast(`${card.title}: ${errorMessage(cause)}`, { tone: 'error' })
      return false
    } finally {
      setBusy('')
    }
  }

  const tile = (card: ExploreCard) => {
    const state = cardState(card)
    const action = cardAction(card, permissions)
    return (
      <PosterCard
        key={cardKey(card)}
        className={railCard}
        title={card.title}
        poster={card.poster}
        kind={card.mediaType}
        badge={state && <Badge variant={state.variant}>{state.label}</Badge>}
        progress={card.libraryStatus === 'downloading' ? { value: card.progress ?? null, label: `Downloading ${card.title}` } : undefined}
        meta={[card.year, mediaTypeLabel(card.mediaType)].filter(Boolean).join(' · ')}
        footer={
          action && (
            <Button size="xs" variant="outline" busy={busy === cardKey(card)} disabled={busy !== ''} onClick={() => (action === 'request' && card.mediaType === 'tv' ? setPicking(card) : void acquire(card, action))} aria-label={`${action === 'add' ? 'Add' : 'Request'} ${card.title}`}>
              {action === 'add' ? 'Add' : 'Request'}
            </Button>
          )
        }
        onOpen={() => (window.location.hash = card.libraryId ? libraryHref(card.mediaType, card.libraryId) : exploreHref(card.mediaType, card.tmdbId))}
      />
    )
  }

  const dialog = picking && (
    <SeasonRequestDialog
      key={cardKey(picking)}
      title={picking.title}
      tmdbId={picking.tmdbId}
      busy={busy === cardKey(picking)}
      onClose={() => setPicking(null)}
      onRequest={(seasons) => void acquire(picking, 'request', false, seasons)}
    />
  )

  return { acquire, busy, dialog, tile }
}
