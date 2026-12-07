import { useState } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { discoveryApi, requestBadge, seasonsLabel, useLive, type ExploreCard, type TitleSeason } from '@/lib/discovery-api'

// Chooses which seasons of a series to request; taken names why a season cannot be chosen again.
// Choosing every regular season with none taken asks for the whole series, so seasons that air later are included.
export function SeasonRequestDialog({ title, tmdbId, seasons, taken = () => null, busy, onClose, onRequest }: {
  title: string
  tmdbId: number
  seasons?: TitleSeason[] | null
  taken?: (season: number) => string | null
  busy: boolean
  onClose: () => void
  onRequest: (seasons: number[]) => void
}) {
  const loaded = useLive(`request-seasons-${tmdbId}`, (signal) => (seasons ? Promise.resolve(seasons) : discoveryApi.exploreTitle('tv', tmdbId, signal).then((view) => view.seasons ?? [])))
  const list = seasons ?? loaded.data ?? []
  const open = list.filter((season) => !taken(season.number))
  const [chosen, setChosen] = useState<Set<number> | null>(null)
  // Regular seasons start ticked; specials are opt-in.
  const picked = chosen ?? new Set(open.filter((season) => season.number > 0).map((season) => season.number))
  const toggle = (number: number, on: boolean) => {
    const next = new Set(picked)
    if (on) next.add(number)
    else next.delete(number)
    setChosen(next)
  }
  const whole = !picked.has(0) && list.every((season) => season.number === 0 || (picked.has(season.number) && !taken(season.number)))

  return (
    <DialogShell
      open
      onClose={onClose}
      title={`Request ${title}`}
      description="Choose the seasons you want. An administrator reviews the request before anything downloads."
      size="sm"
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button busy={busy} disabled={picked.size === 0 || busy} onClick={() => onRequest(whole ? [] : [...picked].sort((a, b) => a - b))}>
            {picked.size === 0 ? 'Request' : `Request ${picked.size} ${picked.size === 1 ? 'season' : 'seasons'}`}
          </Button>
        </>
      }
    >
      {loaded.error && !seasons ? (
        <ErrorNote onRetry={loaded.reload}>{loaded.error}</ErrorNote>
      ) : !seasons && !loaded.data ? (
        <div role="status" aria-busy="true" className="flex flex-col gap-3">
          <span className="sr-only">Loading seasons</span>
          {[0, 1, 2].map((row) => <Skeleton key={row} className="h-5 w-40" />)}
        </div>
      ) : list.length === 0 ? (
        <p className="text-[13px] text-muted-foreground">TMDB lists no seasons for this series yet.</p>
      ) : (
        <fieldset className="flex flex-col gap-3">
          <legend className="sr-only">Seasons</legend>
          {open.length > 1 && (
            <div className="flex gap-3">
              <Button variant="link" size="xs" className="h-auto px-0" onClick={() => setChosen(new Set(open.map((season) => season.number)))}>Select all</Button>
              <Button variant="link" size="xs" className="h-auto px-0" onClick={() => setChosen(new Set())}>Clear</Button>
            </div>
          )}
          {list.map((season) => {
            const reason = taken(season.number)
            const label = season.number === 0 ? 'Specials' : `Season ${season.number}`
            // TMDB names some seasons after their story, which the number alone would hide.
            const details = [season.name !== label && season.name, season.episodes > 0 && `${season.episodes} ${season.episodes === 1 ? 'episode' : 'episodes'}`].filter(Boolean).join(' · ')
            return (
              <Checkbox
                key={season.number}
                id={`request-season-${season.number}`}
                label={label}
                description={reason ?? (details || undefined)}
                checked={Boolean(reason) || picked.has(season.number)}
                disabled={Boolean(reason)}
                onChange={(on) => toggle(season.number, on)}
              />
            )
          })}
        </fieldset>
      )}
    </DialogShell>
  )
}

// A requester's hero actions: where their request stands, why it was declined, and a Request button while anything is left to ask for.
// covered marks seasons the library already has or wants; allowed is false when the title itself needs no request.
export function RequestAction({ kind, title, card, seasons, covered, allowed = true, onUpdated }: {
  kind: 'movie' | 'tv'
  title: string
  card: ExploreCard
  seasons?: TitleSeason[] | null
  covered?: (season: number) => boolean
  allowed?: boolean
  onUpdated: (card: ExploreCard) => void
}) {
  const [busy, setBusy] = useState(false)
  const [picking, setPicking] = useState(false)
  const badge = requestBadge(card.requestStatus)
  const active = Boolean(badge) && card.requestStatus !== 'rejected'
  const asked = card.requestSeasons ?? []
  const taken = (season: number) => (covered?.(season) ? 'Already in the library' : active && (asked.length === 0 || asked.includes(season)) ? 'Already requested' : null)
  const more = kind === 'tv' && seasons ? seasons.some((season) => season.number > 0 && !taken(season.number)) : !active
  const send = async (list?: number[]) => {
    setBusy(true)
    try {
      onUpdated({ ...card, ...(await discoveryApi.exploreAcquire({ mediaType: kind, tmdbId: card.tmdbId, action: 'request', seasons: list })) })
      setPicking(false)
      toast(`Requested ${list?.length ? `${seasonsLabel(list).toLowerCase()} of ` : ''}${title}.`, { tone: 'success' })
    } catch (cause) {
      toast(`${title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      {badge && (
        <Badge variant={badge.variant} className="h-9 px-3 text-[13px]">
          {badge.label}
          {kind === 'tv' && ` · ${seasonsLabel(asked)}`}
        </Badge>
      )}
      {allowed && card.imdbId && more && (
        <Button busy={busy && !picking} disabled={busy} onClick={() => (kind === 'tv' ? setPicking(true) : void send())}>
          {active ? 'Request more seasons' : 'Request'}
        </Button>
      )}
      {card.requestStatus === 'rejected' && card.requestNote && <p className="order-last basis-full text-[13px] text-foreground/75">Declined: {card.requestNote}</p>}
      {picking && <SeasonRequestDialog title={title} tmdbId={card.tmdbId} seasons={seasons} taken={taken} busy={busy} onClose={() => setPicking(false)} onRequest={(list) => void send(list)} />}
    </>
  )
}
