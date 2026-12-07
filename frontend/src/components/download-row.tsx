import { Fragment, useId, useState } from 'react'
import { CheckIcon, CopyIcon } from 'lucide-react'
import type { ComponentProps, ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Skeleton, Spinner } from '@/components/ui/feedback'
import { ProgressBar } from '@/components/ui/progress'
import { toast } from '@/components/ui/toast'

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

export function QueueSkeletonRows({ rows = 3 }: { rows?: number }) {
  return Array.from({ length: rows }, (_, index) => (
    <li key={index} aria-hidden="true" className="space-y-2.5 py-3.5">
      <Skeleton className="h-3.5 w-1/2" />
      <Skeleton className="h-1 w-full rounded-full" />
      <Skeleton className="h-3 w-1/4" />
    </li>
  ))
}

export function QueueSkeleton({ rows = 3 }: { rows?: number }) {
  return (
    <ul role="status" aria-busy="true" aria-label="Loading" className="divide-y divide-border">
      <QueueSkeletonRows rows={rows} />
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

// Row action that keeps its size while busy: an icon in rows, a labelled button in the detail sheet. Spreads extra props so it can be a dialog trigger.
export function RowAction({ label, icon: Icon, busy, tone, labelled, disabled, className, ...props }: ComponentProps<typeof Button> & { label: string; icon: LucideIcon; busy?: boolean; tone?: 'destructive'; labelled?: boolean }) {
  return (
    <Button
      type="button"
      variant={labelled ? 'outline' : 'ghost'}
      size={labelled ? 'sm' : 'icon-sm'}
      aria-label={labelled ? undefined : label}
      title={labelled ? undefined : label}
      disabled={disabled || busy}
      className={cn(labelled ? 'pl-2.5' : 'pointer-coarse:size-11', tone === 'destructive' && 'hover:bg-destructive/10 hover:text-destructive', labelled && tone === 'destructive' && 'text-destructive', className)}
      {...props}
    >
      {busy ? <Spinner className="size-[15px] text-current" /> : <Icon aria-hidden="true" />}
      {labelled && label}
    </Button>
  )
}

// Copies a release name or hash; the icon turns into a check for a moment.
export function CopyButton({ value, label, showLabel }: { value: string; label: string; showLabel?: boolean }) {
  const [copied, setCopied] = useState(false)
  // navigator.clipboard is missing outside HTTPS and localhost, so the call itself can throw.
  const copy = () =>
    void Promise.resolve()
      .then(() => navigator.clipboard.writeText(value))
      .then(
        () => {
          setCopied(true)
          window.setTimeout(() => setCopied(false), 1500)
        },
        () => toast('This browser only allows copying over HTTPS or on localhost. Select the text and copy it instead.', { tone: 'error' }),
      )
  const Icon = copied ? CheckIcon : CopyIcon
  return (
    <Button type="button" variant="ghost" size={showLabel ? 'xs' : 'icon-xs'} aria-label={showLabel ? undefined : copied ? 'Copied' : label} className="-my-0.5 shrink-0 pointer-coarse:h-9" onClick={copy}>
      <Icon aria-hidden="true" data-icon={showLabel ? 'inline-start' : undefined} />
      {showLabel && (copied ? 'Copied' : label)}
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

// The stage word leads the meta line in its tone; the rest stays secondary and wraps between parts, not inside them.
export function StageMeta({ stage, tone, parts }: { stage?: string; tone: Tone; parts: unknown[] }) {
  const shown = parts.filter((part): part is string => typeof part === 'string' && part !== '')
  return (
    <>
      {stage && <span className={cn('font-medium whitespace-nowrap', toneClass[tone])}>{stage}</span>}
      {shown.map((part, index) => (
        <Fragment key={part}>
          {(stage || index > 0) && <span aria-hidden="true" className="text-faint-foreground"> · </span>}
          <span className="whitespace-nowrap">{part}</span>
        </Fragment>
      ))}
    </>
  )
}

// One transfer: optional artwork, name and secondary line, a thin progress bar while it runs, a meta line with figures, and trailing actions.
// The whole row opens details (a sheet via onOpen, or an inline panel via details); actions stay independently clickable.
// The action column has a minimum width so figures line up between rows with different actions; phones drop it when empty.
export function TransferRow({
  id,
  label,
  title,
  subtitle,
  poster,
  meta,
  figure,
  progress,
  actions,
  notice,
  details,
  onOpen,
}: {
  id: string
  label: string
  title: ReactNode
  subtitle?: ReactNode
  // Stays clickable above the row's open button, so it can link elsewhere.
  poster?: ReactNode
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
    <li data-row={id} className="relative py-3">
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
        {poster && <div className="pointer-events-auto shrink-0">{poster}</div>}
        <div className="min-w-0 flex-1">
          <p className="line-clamp-2 text-[14px] leading-snug font-medium [overflow-wrap:anywhere]">{title}</p>
          {subtitle && <p className="mt-0.5 truncate text-[12.5px] text-muted-foreground">{subtitle}</p>}
          {progress && <ProgressBar value={progress.value} tone={progress.tone} label={`${label} progress`} className="mt-2" />}
          <p className="figures mt-1.5 flow-root text-[12.5px] text-muted-foreground">
            {figure && <span className="float-right ml-4 whitespace-nowrap">{figure}</span>}
            {meta}
          </p>
          {notice && <p className="mt-1.5 text-[12.5px] leading-snug text-destructive [overflow-wrap:anywhere]">{notice}</p>}
        </div>
        {actions !== undefined && <div data-actions className="pointer-events-auto relative -my-1 -mr-1.5 flex min-w-16 shrink-0 items-center justify-end pointer-coarse:min-w-22 max-sm:empty:hidden">{actions}</div>}
      </div>
      {details && open && (
        <div id={detailsId} className="relative mt-3 border-t border-border pt-3 text-[12.5px] text-muted-foreground">
          {details}
        </div>
      )}
    </li>
  )
}
