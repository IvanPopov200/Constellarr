import { Fragment, useId, useState } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { ChevronDownIcon, TriangleAlertIcon } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Skeleton, Spinner } from '@/components/ui/feedback'
import { ProgressBar } from '@/components/ui/progress'

// Wide containers lay each row out as table columns; narrow ones stack the same cells.
const columns = '@5xl:grid-cols-[minmax(0,1fr)_8.5rem_5rem_3.75rem_8.25rem_6.5rem_8.5rem]'

// In a compact context the page already names the section, so the title stays for screen readers only.
export function QueueHeader({
  title,
  description,
  summary,
  actions,
  compact = false,
}: {
  title: ReactNode
  description?: ReactNode
  summary?: ReactNode
  actions?: ReactNode
  compact?: boolean
}) {
  const Heading = compact ? 'h3' : 'h2'
  return (
    <div className={cn('flex flex-wrap justify-between gap-x-6 gap-y-2 border-b border-border px-5', compact ? 'items-center py-3' : 'items-start py-4')}>
      <div className="min-w-0 space-y-0.5">
        <Heading className={compact ? 'sr-only' : 'font-heading text-[15px] font-semibold tracking-[-0.01em]'}>{title}</Heading>
        {description && <p className="max-w-prose text-[13px] leading-relaxed text-muted-foreground">{description}</p>}
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {summary && <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground tabular-nums">{summary}</div>}
        {actions}
      </div>
    </div>
  )
}

export function QueueList({ children }: { children: ReactNode }) {
  return (
    <div className="@container">
      <div aria-hidden="true" className={cn('eyebrow hidden gap-x-4 border-b border-border px-5 py-2 @5xl:grid', columns)}>
        <span>Name</span>
        <span>Progress</span>
        <span className="text-right">Speed</span>
        <span className="text-right">ETA</span>
        <span className="text-right">Size</span>
        <span>Status</span>
        <span />
      </div>
      <ul className="divide-y divide-border">{children}</ul>
    </div>
  )
}

export function QueueSkeleton() {
  return (
    <ul aria-hidden="true" className="divide-y divide-border">
      {[0, 1, 2].map((index) => (
        <li key={index} className="space-y-3 px-5 py-4">
          <Skeleton className="h-4 w-2/3" />
          <Skeleton className="h-1.5 w-full" />
          <Skeleton className="h-3 w-1/3" />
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

function Stat({ label, children }: { label?: string; children: ReactNode }) {
  const empty = children === null || children === undefined
  return (
    <span className={cn('@5xl:text-right @5xl:text-[13px] @5xl:text-foreground/85', empty && 'hidden @5xl:block @5xl:text-faint-foreground')}>
      {label && <span className="@5xl:hidden">{label} </span>}
      {empty ? '—' : children}
    </span>
  )
}

export function RowButton({
  label,
  icon: Icon,
  onClick,
  disabled,
  busy,
  destructive,
}: {
  label: string
  icon: LucideIcon
  onClick: () => void
  disabled?: boolean
  busy?: boolean
  destructive?: boolean
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-sm"
      aria-label={label}
      title={label}
      disabled={disabled || busy}
      onClick={onClick}
      className={cn(destructive && 'hover:bg-destructive/12 hover:text-destructive')}
    >
      {busy ? <Spinner className="text-current" /> : <Icon aria-hidden="true" />}
    </Button>
  )
}

export function RowError({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="flex items-start gap-1.5 text-[13px] leading-snug text-destructive">
      <TriangleAlertIcon aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  )
}

export function RowConfirm({ label, actions, children }: { label: string; actions: ReactNode; children: ReactNode }) {
  return (
    <div
      role="group"
      aria-label={label}
      className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 rounded-lg bg-destructive/[0.07] px-3 py-2.5 text-[13px] ring-1 ring-destructive/20 ring-inset"
    >
      <p className="min-w-0 flex-1 basis-64 leading-relaxed text-foreground/85">{children}</p>
      <div className="flex flex-wrap gap-2">{actions}</div>
    </div>
  )
}

type RowProgress = {
  value: number | null
  label: string
  tone?: ComponentProps<typeof ProgressBar>['tone']
}

export function QueueRow({
  title,
  sub,
  status,
  progress,
  speed,
  eta,
  size,
  actions,
  notices,
  details,
}: {
  title: ReactNode
  sub?: ReactNode
  status: ReactNode
  progress: RowProgress
  speed?: ReactNode
  eta?: ReactNode
  size?: ReactNode
  actions?: ReactNode
  notices?: ReactNode
  details?: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const detailsId = useId()

  return (
    <li className="px-5 py-3.5">
      <div className={cn('grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-2.5 @lg:grid-cols-[minmax(0,1fr)_auto_auto] @5xl:items-center @5xl:gap-x-4', columns)}>
        <div className="min-w-0">
          <div className="text-sm leading-snug font-medium [overflow-wrap:anywhere]">{title}</div>
          {sub && <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">{sub}</div>}
        </div>

        <div className="flex flex-wrap justify-end gap-1 @5xl:order-1 @5xl:justify-start">{status}</div>

        <div className="col-span-2 flex items-center gap-3 @lg:col-span-3 @5xl:col-span-1">
          <ProgressBar value={progress.value} label={progress.label} tone={progress.tone} className="min-w-0 flex-1" />
          <span className="w-9 shrink-0 text-right text-xs font-medium text-muted-foreground tabular-nums">
            {progress.value === null ? '' : `${progress.value}%`}
          </span>
        </div>

        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground tabular-nums @lg:col-span-3 @5xl:contents">
          <Stat>{speed}</Stat>
          <Stat label="ETA">{eta}</Stat>
          <Stat>{size}</Stat>
        </div>

        <div className="flex items-center justify-end gap-0.5 @lg:col-start-3 @lg:row-start-1 @5xl:order-2 @5xl:col-auto @5xl:row-auto">
          {actions}
          {details && (
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label={open ? 'Hide details' : 'Show details'}
              title={open ? 'Hide details' : 'Show details'}
              aria-expanded={open}
              aria-controls={detailsId}
              onClick={() => setOpen((current) => !current)}
            >
              <ChevronDownIcon aria-hidden="true" className={cn('transition-transform duration-200', open && 'rotate-180')} />
            </Button>
          )}
        </div>
      </div>

      {notices && <div className="mt-2.5 space-y-2">{notices}</div>}
      {details && open && (
        <div id={detailsId} className="well mt-3 space-y-2 px-3.5 py-3 text-xs text-muted-foreground">
          {details}
        </div>
      )}
    </li>
  )
}
