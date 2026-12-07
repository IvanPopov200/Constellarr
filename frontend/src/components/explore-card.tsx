import { useState } from 'react'
import { railCard } from '@/components/home-rails'
import { libraryHref } from '@/components/requests-media'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { PosterCard } from '@/components/ui/media'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { exploreHref } from '@/lib/navigation'
import { discoveryApi, mediaTypeLabel, requestBadge, requestNoteLine, type ExploreCard, type Permissions } from '@/lib/discovery-api'

type Variant = 'success' | 'info' | 'warning' | 'destructive' | 'neutral'

// A request awaiting review or being added leads; once approved, library progress shows, and an approved title the
// library has only in part, such as a series missing episodes, stays Approved until the request is available.
export function cardState(card: ExploreCard): { label: string; variant: Variant } | null {
  const request = requestBadge(card)
  if (request && (card.requestStatus === 'pending' || card.requestStatus === 'approving')) return request
  switch (card.libraryStatus) {
    case 'available':
    case 'cutoff-unmet':
      return card.requestStatus === 'approved' && request ? request : { label: 'In library', variant: 'success' }
    case 'downloading':
      return { label: 'Downloading', variant: 'info' }
    case 'importing':
      return { label: 'Importing', variant: 'info' }
    case 'failed':
    case 'import-failed':
      return { label: 'Failed', variant: 'destructive' }
  }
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
export function useExploreCards(permissions: Permissions, onUpdated: (card: ExploreCard) => void) {
  const [busy, setBusy] = useState('')

  async function acquire(card: ExploreCard, action: 'add' | 'request', quiet = false) {
    setBusy(cardKey(card))
    try {
      onUpdated({ ...card, ...(await discoveryApi.exploreAcquire({ mediaType: card.mediaType, tmdbId: card.tmdbId, action })) })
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
    const note = requestNoteLine(card)
    return (
      <PosterCard
        key={cardKey(card)}
        className={railCard}
        title={card.title}
        poster={card.poster}
        kind={card.mediaType}
        badge={state && <Badge variant={state.variant}>{state.label}</Badge>}
        progress={card.libraryStatus === 'downloading' ? { value: card.progress ?? null, label: `Downloading ${card.title}` } : undefined}
        meta={note ? <span className="truncate" title={note}>{note}</span> : [card.year, mediaTypeLabel(card.mediaType)].filter(Boolean).join(' · ')}
        footer={
          action && (
            <Button size="xs" variant="outline" busy={busy === cardKey(card)} disabled={busy !== ''} onClick={() => void acquire(card, action)} aria-label={`${action === 'add' ? 'Add' : 'Request'} ${card.title}`}>
              {action === 'add' ? 'Add' : 'Request'}
            </Button>
          )
        }
        onOpen={() => (window.location.hash = card.libraryId ? libraryHref(card.mediaType, card.libraryId) : exploreHref(card.mediaType, card.tmdbId))}
      />
    )
  }

  return { acquire, busy, tile }
}
