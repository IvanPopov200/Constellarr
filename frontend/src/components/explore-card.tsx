import { useState } from 'react'
import { railCard } from '@/components/home-rails'
import { libraryHref } from '@/components/requests-media'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { PosterCard, Rating } from '@/components/ui/media'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { discoveryApi, mediaTypeLabel, type ExploreCard, type Permissions } from '@/lib/discovery-api'

type Variant = 'success' | 'info' | 'warning' | 'destructive' | 'neutral'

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
export function cardAction(card: ExploreCard, permissions: Permissions) {
  if (card.libraryId || card.requestId) return null
  if (permissions.libraryWrite) return 'add' as const
  return permissions.requestsWrite ? ('request' as const) : null
}

export const cardKey = (card: ExploreCard) => `${card.mediaType}-${card.tmdbId}`

// Posters for TMDB titles that add or request in place and preview anything not yet in the library.
export function useExploreCards(permissions: Permissions, onUpdated: (card: ExploreCard) => void) {
  const [busy, setBusy] = useState('')
  const [shown, setShown] = useState<ExploreCard | null>(null)

  async function acquire(card: ExploreCard, action: 'add' | 'request', quiet = false) {
    setBusy(cardKey(card))
    try {
      const updated = { ...card, ...(await discoveryApi.exploreAcquire({ mediaType: card.mediaType, tmdbId: card.tmdbId, action })) }
      onUpdated(updated)
      setShown((current) => (current && cardKey(current) === cardKey(card) ? updated : current))
      if (!quiet) toast(action === 'add' ? `Added ${card.title}; Constellarr is looking for a release.` : `Requested ${card.title}.`, { tone: 'success' })
      return true
    } catch (cause) {
      toast(`${card.title}: ${errorMessage(cause)}`, { tone: 'error' })
      return false
    } finally {
      setBusy('')
    }
  }

  const actionButton = (card: ExploreCard, size: 'xs' | 'default') => {
    const action = cardAction(card, permissions)
    if (!action) return null
    return (
      <Button size={size} variant={size === 'xs' ? 'outline' : 'default'} busy={busy === cardKey(card)} disabled={busy !== ''} onClick={() => void acquire(card, action)} aria-label={size === 'xs' ? `${action === 'add' ? 'Add' : 'Request'} ${card.title}` : undefined}>
        {action === 'add' ? 'Add' : 'Request'}
      </Button>
    )
  }

  const tile = (card: ExploreCard) => {
    const state = cardState(card)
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
        footer={actionButton(card, 'xs')}
        onOpen={() => (card.libraryId ? (window.location.hash = libraryHref(card.mediaType, card.libraryId)) : setShown(card))}
      />
    )
  }

  const shownState = shown && cardState(shown)
  const preview = (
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
  )

  return { acquire, busy, tile, preview }
}
