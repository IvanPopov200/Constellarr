import { useState } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { discoveryApi, requestBadge, requestNoteLine, seasonsLabel, type ExploreCard, type TitleView } from '@/lib/discovery-api'

type RequestCard = Pick<ExploreCard, 'imdbId' | 'tmdbId' | 'requestId' | 'requestStatus' | 'requestNote' | 'requestSeasons'>

// A requester's hero actions: where their request stands, why it was declined or failed to add, and a Request button while there is nothing open to wait for.
// allowed is false when the title needs no request, such as a movie that already has its file. Without a TMDB ID it requests by IMDb ID.
// A series with listed seasons asks which seasons to request, and an open season request can ask for more.
export function RequestAction<Card extends RequestCard>({ kind, title, year, card, seasons: given, allowed = true, onUpdated }: {
  kind: 'movie' | 'tv'
  title: string
  year: number
  card: Card
  seasons?: TitleView['seasons']
  allowed?: boolean
  onUpdated: (card: Card) => void
}) {
  const [busy, setBusy] = useState(false)
  const [picking, setPicking] = useState(false)
  const badge = requestBadge(card)
  const note = requestNoteLine(card)
  const open = Boolean(badge) && card.requestStatus !== 'rejected'
  const seasons = given ?? []
  const listed = kind === 'tv' ? seasons.filter((season) => season.number > 0) : []
  const requested = open ? (card.requestSeasons ?? []) : []
  const send = async (chosen?: number[]) => {
    setBusy(true)
    try {
      if (card.tmdbId) {
        onUpdated({ ...card, ...(await discoveryApi.exploreAcquire({ mediaType: kind, tmdbId: card.tmdbId, action: 'request', seasons: chosen })) })
      } else {
        const created = await discoveryApi.createRequest({ mediaType: kind, providerId: card.imdbId ?? '', title, year, seasons: chosen })
        onUpdated({ ...card, requestId: created.id, requestStatus: created.status, requestNote: '', requestSeasons: created.seasons })
      }
      setPicking(false)
      toast(`Requested ${chosen ? `${seasonsLabel(chosen).toLowerCase()} of ` : ''}${title}.`, { tone: 'success' })
    } catch (cause) {
      toast(`${title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }
  // Every listed season is not the whole series, so a season request can always widen to it.
  const more = allowed && requested.length > 0 && listed.length > 0 && card.requestStatus !== 'approving'

  return (
    <>
      {badge && <Badge variant={badge.variant} className="h-9 px-3 text-[13px]">{badge.label}{kind === 'tv' && open && ` · ${seasonsLabel(card.requestSeasons)}`}</Badge>}
      {allowed && card.imdbId && !open && (
        <Button busy={busy && !picking} disabled={busy} onClick={() => (listed.length > 0 ? setPicking(true) : void send())}>
          {card.requestStatus === 'rejected' ? 'Request again' : 'Request'}
        </Button>
      )}
      {more && <Button variant="outline" disabled={busy} onClick={() => setPicking(true)}>Request more</Button>}
      {note && <p className="order-last basis-full text-[13px] text-foreground/75">{note}</p>}
      {picking && <SeasonPicker title={title} seasons={listed} requested={requested} busy={busy} onClose={() => setPicking(false)} onSend={(chosen) => void send(chosen)} />}
    </>
  )
}

// Whole series and every listed season are separate choices: only the whole series takes in seasons that air later.
function SeasonPicker({ title, seasons, requested, busy, onClose, onSend }: {
  title: string
  seasons: NonNullable<TitleView['seasons']>
  requested: number[]
  busy: boolean
  onClose: () => void
  onSend: (seasons?: number[]) => void
}) {
  const all = seasons.map((season) => season.number)
  const [scope, setScope] = useState<'whole' | 'seasons'>(requested.length > 0 && all.some((number) => !requested.includes(number)) ? 'seasons' : 'whole')
  const [chosen, setChosen] = useState<number[]>(requested)
  const allChosen = all.every((number) => chosen.includes(number))
  const adds = chosen.some((number) => !requested.includes(number))
  const toggle = (number: number, on: boolean) => setChosen(on ? [...chosen, number].sort((a, b) => a - b) : chosen.filter((item) => item !== number))

  return (
    <DialogShell
      open
      onClose={onClose}
      title={requested.length > 0 ? `Request more of ${title}` : `Request ${title}`}
      description="An administrator reviews the request before anything downloads."
      size="sm"
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>Cancel</Button>
          <Button busy={busy} disabled={busy || (scope === 'seasons' && !adds)} onClick={() => onSend(scope === 'whole' ? undefined : chosen)}>
            Send request
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-5">
        <Segmented label="What to request" value={scope} onChange={setScope} options={[{ value: 'whole', label: 'Whole series' }, { value: 'seasons', label: 'Choose seasons' }]} className="self-start" />
        {scope === 'whole' ? (
          <p className="text-[13px] text-muted-foreground">Every season, including seasons that air later.</p>
        ) : (
          <fieldset className="flex flex-col gap-3">
            <legend className="sr-only">Seasons</legend>
            <div className="flex items-center justify-between gap-3">
              <p className="text-[13px] text-muted-foreground">Only these seasons; later seasons need a new request.</p>
              <Button variant="link" size="xs" className="h-auto shrink-0 px-0 text-foreground" onClick={() => setChosen(allChosen ? requested : all)}>
                {allChosen ? 'Clear' : 'Select all listed'}
              </Button>
            </div>
            {seasons.map((season) => (
              <Checkbox
                key={season.number}
                label={`Season ${season.number}`}
                description={requested.includes(season.number) ? 'Already requested' : season.name !== `Season ${season.number}` ? season.name : undefined}
                checked={chosen.includes(season.number)}
                disabled={requested.includes(season.number)}
                onChange={(on) => toggle(season.number, on)}
              />
            ))}
          </fieldset>
        )}
      </div>
    </DialogShell>
  )
}
