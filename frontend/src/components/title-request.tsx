import { useState } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { discoveryApi, requestBadge, requestNoteLine, type ExploreCard } from '@/lib/discovery-api'

type RequestCard = Pick<ExploreCard, 'imdbId' | 'tmdbId' | 'requestId' | 'requestStatus' | 'requestNote'>

// A requester's hero actions: where their request stands, why it was declined or failed to add, and a Request button while there is nothing open to wait for.
// allowed is false when the title needs no request, such as a movie that already has its file. Without a TMDB ID it requests by IMDb ID.
export function RequestAction<Card extends RequestCard>({ kind, title, year, card, allowed = true, onUpdated }: {
  kind: 'movie' | 'tv'
  title: string
  year: number
  card: Card
  allowed?: boolean
  onUpdated: (card: Card) => void
}) {
  const [busy, setBusy] = useState(false)
  const badge = requestBadge(card)
  const note = requestNoteLine(card)
  const open = Boolean(badge) && card.requestStatus !== 'rejected'
  const send = async () => {
    setBusy(true)
    try {
      if (card.tmdbId) {
        onUpdated({ ...card, ...(await discoveryApi.exploreAcquire({ mediaType: kind, tmdbId: card.tmdbId, action: 'request' })) })
      } else {
        const created = await discoveryApi.createRequest({ mediaType: kind, providerId: card.imdbId ?? '', title, year })
        onUpdated({ ...card, requestId: created.id, requestStatus: created.status, requestNote: '' })
      }
      toast(`Requested ${title}.`, { tone: 'success' })
    } catch (cause) {
      toast(`${title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      {badge && <Badge variant={badge.variant} className="h-9 px-3 text-[13px]">{badge.label}</Badge>}
      {allowed && card.imdbId && !open && (
        <Button busy={busy} disabled={busy} onClick={() => void send()}>
          {card.requestStatus === 'rejected' ? 'Request again' : 'Request'}
        </Button>
      )}
      {note && <p className="order-last basis-full text-[13px] text-foreground/75">{note}</p>}
    </>
  )
}
