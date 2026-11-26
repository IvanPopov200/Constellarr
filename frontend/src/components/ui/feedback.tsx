import * as React from "react"
import {
  CircleAlertIcon,
  CircleCheckIcon,
  InfoIcon,
  LoaderCircleIcon,
  RefreshCwIcon,
  TriangleAlertIcon,
  type LucideIcon,
} from "lucide-react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"

// Empty view: one line saying what is missing, one sentence of context, and the next step. No boxes or icon tiles.
function EmptyState({
  title,
  description,
  action,
  compact = false,
  className,
  children,
}: {
  icon?: LucideIcon
  title?: React.ReactNode
  description?: React.ReactNode
  action?: React.ReactNode
  compact?: boolean
  className?: string
  children?: React.ReactNode
}) {
  return (
    <div className={cn("flex flex-col items-start", compact ? "gap-1.5 py-5" : "gap-2 py-14 sm:py-20", className)}>
      {title && <p className={cn(compact ? "text-sm font-medium text-foreground" : "text-[20px] leading-snug font-semibold tracking-[-0.015em] text-foreground")}>{title}</p>}
      {(description || children) && (
        <div className={cn("max-w-md leading-relaxed text-muted-foreground", compact ? "text-[13px]" : "text-[14px]")}>{description ?? children}</div>
      )}
      {action && <div className={cn("flex flex-wrap items-center gap-2", compact ? "mt-1" : "mt-3")}>{action}</div>}
    </div>
  )
}

const tones = {
  info: { icon: InfoIcon, className: "border-l-info/60 text-info" },
  success: { icon: CircleCheckIcon, className: "border-l-success/70 text-success" },
  warning: { icon: TriangleAlertIcon, className: "border-l-signal text-signal" },
  danger: { icon: CircleAlertIcon, className: "border-l-destructive text-destructive" },
}

// Inline note with a coloured rule. Danger callouts announce as alerts; pass live for other messages that appear in response to an action.
function Callout({
  tone = "info",
  title,
  action,
  icon,
  live = false,
  className,
  children,
}: {
  live?: boolean
  tone?: keyof typeof tones
  title?: React.ReactNode
  action?: React.ReactNode
  icon?: LucideIcon
  className?: string
  children?: React.ReactNode
}) {
  const Icon = icon ?? tones[tone].icon
  return (
    <div
      role={tone === "danger" ? "alert" : live ? "status" : undefined}
      className={cn("flex flex-wrap items-start gap-x-3 gap-y-2 rounded-lg border border-border border-l-2 bg-card py-2.5 pr-3 pl-3.5 text-[13px] leading-relaxed", tones[tone].className, className)}
    >
      <Icon aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      <div className="min-w-0 flex-1 basis-48 space-y-0.5">
        {title && <p className="font-semibold">{title}</p>}
        {children && <div className={cn(title ? "text-foreground/75" : "text-current")}>{children}</div>}
      </div>
      {action && <div className="flex shrink-0 items-center gap-2 self-center">{action}</div>}
    </div>
  )
}

function ErrorNote({ children, onRetry, className }: { children: React.ReactNode; onRetry?: () => void; className?: string }) {
  return (
    <Callout
      tone="danger"
      className={className}
      action={onRetry && (
        <Button size="sm" variant="outline" onClick={onRetry}>
          <RefreshCwIcon data-icon="inline-start" />
          Retry
        </Button>
      )}
    >
      {children}
    </Callout>
  )
}

function Spinner({ className }: { className?: string }) {
  return <LoaderCircleIcon aria-hidden="true" className={cn("size-4 animate-spin text-muted-foreground motion-reduce:animate-none", className)} />
}

function LoadingState({ children = "Loading…", className }: { children?: React.ReactNode; className?: string }) {
  return (
    <p role="status" className={cn("flex items-center gap-2 text-[13px] text-muted-foreground", className)}>
      <Spinner />
      {children}
    </p>
  )
}

function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden="true" className={cn("skeleton rounded-md", className)} />
}

// Placeholder rows shaped like List rows.
function SkeletonRows({ rows = 4, label = "Loading", className }: { rows?: number; label?: string; className?: string }) {
  return (
    <div role="status" aria-busy="true" className={cn("divide-y divide-border overflow-hidden rounded-xl border border-border bg-card", className)}>
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, index) => (
        <div key={index} className="flex min-h-14 items-center gap-3 px-4 py-2.5">
          <Skeleton className="size-9 rounded-lg" />
          <div className="flex-1 space-y-2">
            <Skeleton className="h-3 w-2/5" />
            <Skeleton className="h-2.5 w-3/5" />
          </div>
        </div>
      ))}
    </div>
  )
}

// Placeholder poster grid; square for album art.
function SkeletonPosters({ count = 12, square = false, label = "Loading", className }: { count?: number; square?: boolean; label?: string; className?: string }) {
  return (
    <div role="status" aria-busy="true" className={cn("grid grid-cols-[repeat(auto-fill,minmax(100px,1fr))] gap-x-3 gap-y-6 sm:grid-cols-[repeat(auto-fill,minmax(160px,1fr))] sm:gap-x-4 sm:gap-y-7", className)}>
      <span className="sr-only">{label}</span>
      {Array.from({ length: count }, (_, index) => (
        <div key={index}>
          <Skeleton className={cn("w-full rounded-lg", square ? "aspect-square" : "aspect-[2/3]")} />
          <Skeleton className="mt-2.5 h-3 w-3/4" />
          <Skeleton className="mt-1.5 h-2.5 w-1/3" />
        </div>
      ))}
    </div>
  )
}

export { EmptyState, Callout, ErrorNote, LoadingState, Spinner, Skeleton, SkeletonRows, SkeletonPosters }
