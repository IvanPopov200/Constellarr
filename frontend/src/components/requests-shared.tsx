import { cn } from 'cn'
import { Badge } from '@/components/ui/badge'
import { ProgressBar } from '@/components/ui/progress'
import { mediaStyles } from '@/components/requests-media'
import { deliveryPhaseLabel, mediaTypeLabel, requestStatusLabel, type Delivery, type MediaType } from '@/lib/discovery-api'

const statusVariants = {
  pending: 'warning',
  approving: 'info',
  approved: 'info',
  available: 'success',
  rejected: 'destructive',
  cancelled: 'neutral',
} as const

export function RequestStatusBadge({ status }: { status: string }) {
  return <Badge variant={statusVariants[status as keyof typeof statusVariants] ?? 'neutral'}>{requestStatusLabel(status)}</Badge>
}

// The media kind in its own hue, so mixed lists stay scannable.
export function MediaBadge({ type, className }: { type: MediaType; className?: string }) {
  const { icon: Icon, text } = mediaStyles[type]
  return (
    <span className={cn('inline-flex items-center gap-1 text-xs font-semibold', text, className)}>
      <Icon aria-hidden="true" className="size-3.5" />
      {mediaTypeLabel(type)}
    </span>
  )
}

export function DeliveryProgress({ delivery, className }: { delivery: Delivery; className?: string }) {
  const label = deliveryPhaseLabel(delivery.phase)
  const percent = typeof delivery.progress === 'number' ? Math.round(Math.min(1, Math.max(0, delivery.progress)) * 100) : null
  if (!label && percent === null) return null
  const phaseTone = delivery.available ? 'text-success' : delivery.phase === 'failed' ? 'text-destructive' : 'text-foreground/80'
  return (
    <div className={cn('space-y-1.5', className)}>
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-xs text-muted-foreground">
        <span className={cn('font-semibold', phaseTone)}>{label || 'Tracking the library'}</span>
        {percent !== null && <span className="tabular-nums">{percent}%</span>}
        {delivery.total ? (
          <span className="tabular-nums">
            {delivery.done ?? 0}/{delivery.total} episodes
          </span>
        ) : null}
      </div>
      {percent !== null && (
        <ProgressBar value={percent} label={`${label || 'Progress'}: ${percent}%`} tone={delivery.available ? 'success' : 'primary'} size="sm" />
      )}
      {delivery.message && !delivery.available && <p className="text-xs text-muted-foreground">{delivery.message}</p>}
    </div>
  )
}
