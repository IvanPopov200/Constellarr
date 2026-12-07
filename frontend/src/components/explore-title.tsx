import { useEffect, useState } from 'react'
import { addButtons, addOutcome, useAddChoices, type AddKind, type AddMode } from '@/components/add-controls'
import { libraryHref } from '@/components/requests-media'
import { TitlePage } from '@/components/title-page'
import { RequestAction } from '@/components/title-request'
import { Button } from '@/components/ui/button'
import { EmptyState, Skeleton } from '@/components/ui/feedback'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { discoveryApi, useLive, type ExploreCard, type Permissions, type TitleView } from '@/lib/discovery-api'
import { useEvents } from '@/lib/events'
import { exploreTitleOf } from '@/lib/navigation'

// Hero actions for a title outside the library: adders add, requesters request, and requested titles show where their request stands.
function Acquire({ kind, title, card, seasons, permissions, onUpdated }: { kind: AddKind; title: string; card: ExploreCard; seasons: TitleView['seasons']; permissions: Permissions; onUpdated: (card: ExploreCard) => void }) {
  if (!permissions.libraryWrite) return <RequestAction kind={kind} title={title} year={card.year ?? 0} card={card} seasons={seasons} allowed={permissions.requestsWrite} onUpdated={onUpdated} />
  if (!card.imdbId) return <p className="text-[13px] text-foreground/75">TMDB does not list an IMDb ID for this title yet, so it cannot be added.</p>
  return <AddActions kind={kind} title={title} card={card} onUpdated={onUpdated} />
}

function AddActions({ kind, title, card, onUpdated }: { kind: AddKind; title: string; card: ExploreCard; onUpdated: (card: ExploreCard) => void }) {
  const add = useAddChoices(kind)
  const [busy, setBusy] = useState('')

  const run = async (mode: AddMode) => {
    setBusy(mode)
    try {
      const added = await discoveryApi.exploreAcquire({ mediaType: kind, tmdbId: card.tmdbId, action: 'add', search: mode === 'search' ? 'auto' : 'manual', ...add.options })
      const outcome = addOutcome(kind, added.libraryId ?? '', mode, add.choice, title)
      const here = exploreTitleOf(window.location.hash)
      // Someone who moved on while the add ran stays where they are and can open the title from the toast.
      if (here?.kind !== kind || (here.id !== card.tmdbId && here.id !== card.imdbId)) {
        onUpdated({ ...card, ...added })
        toast(outcome.message, { tone: 'success', action: { label: 'Open', run: () => (window.location.hash = outcome.href) } })
        return
      }
      toast(outcome.message, { tone: 'success' })
      // The library page takes over this history entry, so Back still returns to Explore.
      window.location.replace(outcome.href)
    } catch (cause) {
      toast(`${title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy('')
    }
  }

  return (
    <>
      {addButtons(busy, add.monitored, (mode) => void run(mode))}
      <p className="flex basis-full flex-wrap items-center gap-x-2 text-[13px] text-foreground/75">{add.summary}</p>
      {add.editor}
    </>
  )
}

// A TMDB title's page in Explore; one already in the library opens its library page instead.
// onUpdated passes changes to the card on to the Explore rows behind the page.
// id is a TMDB ID, or an IMDb ID for titles known only by it, such as a request.
export function ExploreTitle({ kind, id, onUpdated }: { kind: AddKind; id: number | string; onUpdated: (card: ExploreCard) => void }) {
  const live = useLive(`explore-title-${kind}-${id}`, (signal) => (typeof id === 'number' ? discoveryApi.exploreTitle(kind, id, signal) : discoveryApi.title(kind, id, signal)))
  const view = live.data
  const libraryId = view?.card.libraryId
  // A decision on the caller's request, or an adder taking the title, changes what the page offers.
  useEvents((topic) => {
    if (topic === 'requests' || topic === 'resync') live.reload()
  }, Boolean(view?.card.requestId))

  useEffect(() => {
    window.scrollTo(0, 0)
  }, [])
  useEffect(() => {
    if (libraryId) window.location.replace(libraryHref(kind, libraryId))
  }, [kind, libraryId])

  if (live.error) {
    return (
      <EmptyState
        compact
        title="This title could not be loaded"
        description={live.error}
        action={
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="outline" onClick={live.reload}>Try again</Button>
            <Button asChild variant="ghost"><a href="#explore">Back to Explore</a></Button>
          </div>
        }
      />
    )
  }
  if (!view || libraryId) {
    return (
      <div role="status" aria-busy="true">
        <span className="sr-only">Loading title</span>
        <Skeleton className="-mx-4 h-[min(78svh,560px)] sm:mx-0 sm:aspect-[16/8] sm:h-auto sm:max-h-[75svh] sm:rounded-2xl lg:aspect-[21/9]" />
      </div>
    )
  }

  return (
    <TitlePage
      kind={kind}
      metadata={view.metadata}
      loaded={view}
      section="Explore"
      onBack={() => (window.location.hash = '#explore')}
      primary={
        <Acquire
          kind={kind}
          title={view.metadata.title || view.card.title}
          card={view.card}
          seasons={view.seasons}
          permissions={view.permissions}
          onUpdated={(card) => {
            live.update((current) => ({ ...current, card }))
            onUpdated(card)
          }}
        />
      }
    />
  )
}
