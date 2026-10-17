import type { ComponentProps, ReactNode } from 'react'
import { Badge } from '@/components/ui/badge'
import { Card } from '@/components/ui/card'
import { DialogShell as SharedDialogShell } from '@/components/ui/dialog'
import { Callout } from '@/components/ui/feedback'
import { ProgressBar } from '@/components/ui/progress'
import type { Series } from '@/lib/tv-api'
import { historyTone, normalizeStatus, seriesProgress, stateKey, statusLabel, statusTone } from '@/components/tv-shared'
import { cn } from 'cn'

// Settings and operations screens still import these shared primitives from here.
export { Select } from '@/components/ui/select'
export { Checkbox } from '@/components/ui/checkbox'
export { EmptyState, ErrorNote, LoadingState as LoadingNote } from '@/components/ui/feedback'

export function Notice({ children }: { children: ReactNode }) {
  return <Callout tone="success">{children}</Callout>
}

export function DialogShell({ active, ...props }: Omit<ComponentProps<typeof SharedDialogShell>, 'open'> & { active: boolean }) {
  return <SharedDialogShell open={active} {...props} />
}

export function StatusBadge({ status, label, className }: { status: string; label?: string; className?: string }) {
  const key = normalizeStatus(status)
  return (
    <Badge variant={statusTone(key)} className={className}>
      {label ?? statusLabel(key)}
    </Badge>
  )
}

export function HistoryBadge({ type }: { type: string }) {
  const label = (type || 'event').replace(/-/g, ' ')
  return <Badge variant={historyTone(type)}>{label.charAt(0).toUpperCase() + label.slice(1)}</Badge>
}

// The overlay variant sits on poster art, so it gets a dark backing to stay readable.
export function SeriesStatusBadge({ series, overlay = false }: { series: Series; overlay?: boolean }) {
  return <StatusBadge status={stateKey(series)} className={overlay ? 'bg-black/70' : undefined} />
}

// Episode count with a thin bar; a series without episodes says so instead of showing 0 / 0.
export function EpisodeProgress({ series, className }: { series: Series; className?: string }) {
  const { downloaded, total, wanted, percent } = seriesProgress(series)
  if (percent === null) return <p className={cn('text-xs text-muted-foreground', className)}>No episodes listed yet</p>
  return (
    <div className={cn('space-y-1.5', className)}>
      <p className="flex items-baseline justify-between gap-2 text-xs text-muted-foreground tabular-nums">
        <span>
          {downloaded} / {total} episodes
        </span>
        {wanted > 0 && <span className="text-warning">{wanted} wanted</span>}
      </p>
      <ProgressBar
        value={percent}
        tone="section"
        size="sm"
        label={`${downloaded} of ${total} episodes downloaded`}
      />
    </div>
  )
}

// One card holding rows separated by hairlines.
export function ListCard({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <Card className={cn('gap-0 py-0', className)}>
      <ul className="divide-y divide-border">{children}</ul>
    </Card>
  )
}
