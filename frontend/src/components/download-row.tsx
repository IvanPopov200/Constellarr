import { Fragment, useId, useState } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Skeleton, Spinner } from '@/components/ui/feedback'
import { ProgressBar } from '@/components/ui/progress'

// A titled run of transfer rows separated by hairlines; no card, so the rows sit directly on the page.
export function QueueSection({ title, count, aside, children }: { title: string; count?: number; aside?: ReactNode; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id}>
      <div className="flex min-h-10 items-center justify-between gap-4 border-b border-border-strong">
        <h2 id={id} className="text-[13.5px] font-semibold">
          {title}
          {count !== undefined && <span className="figures ml-2 font-normal text-faint-foreground">{count.toLocaleString()}</span>}
        </h2>
        {aside && <div className="flex items-center gap-3 text-[12.5px] text-muted-foreground">{aside}</div>}
      </div>
      <ul className="divide-y divide-border">{children}</ul>
    </section>
  )
}

export function QueueSkeleton({ rows = 3 }: { rows?: number }) {
  return (
    <ul role="status" aria-busy="true" className="divide-y divide-border">
      <span className="sr-only">Loading downloads</span>
      {Array.from({ length: rows }, (_, index) => (
        <li key={index} className="space-y-2.5 py-3.5">
          <Skeleton className="h-3.5 w-1/2" />
          <Skeleton className="h-1 w-full rounded-full" />
          <Skeleton className="h-3 w-1/4" />
        </li>
      ))}
    </ul>
  )
}

// Release names rarely contain spaces, so offer line-break points after dots, dashes and underscores.
export function ReleaseName({ text }: { text: string }) {
  return text.split(/(?<=[._-])/).map((part, index) => (
    <Fragment key={index}>
      {index > 0 && <wbr />}
      {part}
    </Fragment>
  ))
}

// Icon action that keeps its size while busy; spreads extra props so it can be a dialog trigger.
export function RowAction({ label, icon: Icon, busy, tone, disabled, ...props }: ComponentProps<typeof Button> & { label: string; icon: LucideIcon; busy?: boolean; tone?: 'destructive' }) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-sm"
      aria-label={label}
      title={label}
      disabled={disabled || busy}
      className={cn(tone === 'destructive' && 'hover:bg-destructive/10 hover:text-destructive')}
      {...props}
    >
      {busy ? <Spinner className="text-current" /> : <Icon aria-hidden="true" />}
    </Button>
  )
}

export type Tone = 'live' | 'muted' | 'danger' | 'quiet'

const toneClass: Record<Tone, string> = {
  live: 'text-signal',
  muted: 'text-muted-foreground',
  danger: 'text-destructive',
  quiet: 'text-faint-foreground',
}

// The stage word leads the meta line in its tone; the rest stays secondary.
export function StageMeta({ stage, tone, parts }: { stage: string; tone: Tone; parts: unknown[] }) {
  return (
    <>
      <span className={cn('font-medium', toneClass[tone])}>{stage}</span>
      {parts.filter((part): part is string => typeof part === 'string' && part !== '').map((part) => (
        <Fragment key={part}>
          <span aria-hidden="true" className="text-faint-foreground"> · </span>
          {part}
        </Fragment>
      ))}
    </>
  )
}

// One transfer: name, a thin progress bar while it runs, a meta line with figures, and trailing actions.
// The whole row opens details (a sheet via onOpen, or an inline panel via details); actions stay independently clickable.
// The action column has a minimum width so figures line up between rows with different actions.
export function TransferRow({
  label,
  title,
  meta,
  figure,
  progress,
  actions,
  notice,
  details,
  onOpen,
}: {
  label: string
  title: ReactNode
  meta: ReactNode
  figure?: ReactNode
  progress?: { value: number | null; tone?: ComponentProps<typeof ProgressBar>['tone'] }
  actions?: ReactNode
  notice?: ReactNode
  details?: ReactNode
  onOpen?: () => void
}) {
  const [open, setOpen] = useState(false)
  const detailsId = useId()
  const interactive = Boolean(onOpen || details)
  return (
    <li className="relative py-3">
      {interactive && (
        <button
          type="button"
          aria-label={details ? `${open ? 'Hide' : 'Show'} details for ${label}` : `Open ${label}`}
          aria-expanded={details ? open : undefined}
          aria-controls={details ? detailsId : undefined}
          onClick={() => (onOpen ? onOpen() : setOpen((current) => !current))}
          className="absolute inset-y-px -inset-x-3 rounded-lg transition-colors duration-150 outline-none hover:bg-foreground/[0.035] focus-visible:ring-2 focus-visible:ring-ring active:bg-foreground/[0.06]"
        />
      )}
      <div className="pointer-events-none relative flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <p className="line-clamp-2 text-[14px] leading-snug font-medium [overflow-wrap:anywhere]">{title}</p>
          {progress && <ProgressBar value={progress.value} tone={progress.tone} label={`${label} progress`} className="mt-2" />}
          <p className="figures mt-1.5 flow-root text-[12.5px] text-muted-foreground">
            {figure && <span className="float-right ml-4">{figure}</span>}
            {meta}
          </p>
          {notice && <p className="mt-1.5 text-[12.5px] leading-snug text-destructive [overflow-wrap:anywhere]">{notice}</p>}
        </div>
        {actions !== undefined && <div className="pointer-events-auto relative -my-1 -mr-1.5 flex min-w-16 shrink-0 items-center justify-end pointer-coarse:min-w-22">{actions}</div>}
      </div>
      {details && open && (
        <div id={detailsId} className="relative mt-3 border-t border-border pt-3 text-[12.5px] text-muted-foreground">
          {details}
        </div>
      )}
    </li>
  )
}
