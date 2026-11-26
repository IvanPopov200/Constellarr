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

// Inline note set against a coloured rule, like a margin note. Danger callouts announce as alerts; the rest as status.
function Callout({
  tone = "info",
  title,
  action,
  icon,
  className,
  children,
}: {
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
      role={tone === "danger" ? "alert" : "status"}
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

export { EmptyState, Callout, ErrorNote, LoadingState, Spinner, Skeleton }
