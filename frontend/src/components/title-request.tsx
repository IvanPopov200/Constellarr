import { useState } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { discoveryApi, requestBadge, type ExploreCard } from '@/lib/discovery-api'

// A requester's hero actions: where their request stands, why it was declined, and a Request button while there is nothing open to wait for.
// allowed is false when the title needs no request, such as a movie that already has its file.
export function RequestAction({ kind, title, card, allowed = true, onUpdated }: {
  kind: 'movie' | 'tv'
  title: string
  card: ExploreCard
  allowed?: boolean
  onUpdated: (card: ExploreCard) => void
}) {
  const [busy, setBusy] = useState(false)
  const badge = requestBadge(card.requestStatus)
  const open = Boolean(badge) && card.requestStatus !== 'rejected'
  const send = async () => {
    setBusy(true)
    try {
      onUpdated({ ...card, ...(await discoveryApi.exploreAcquire({ mediaType: kind, tmdbId: card.tmdbId, action: 'request' })) })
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
      {card.requestStatus === 'rejected' && card.requestNote && <p className="order-last basis-full text-[13px] text-foreground/75">Declined: {card.requestNote}</p>}
    </>
  )
}
