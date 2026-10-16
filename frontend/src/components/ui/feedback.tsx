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

// Composed empty view: what is missing, why, and the next step.
function EmptyState({
  icon: Icon,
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
    <div
      className={cn(
        "flex flex-col items-center justify-center rounded-xl border border-dashed border-white/10 bg-white/[0.015] text-center",
        compact ? "gap-2 px-4 py-6" : "gap-3 px-6 py-12",
        className,
      )}
    >
      {Icon && (
        <span className={cn("grid place-items-center rounded-xl bg-section/10 text-section ring-1 ring-section/20", compact ? "size-9" : "size-11")}>
          <Icon aria-hidden="true" className={compact ? "size-4" : "size-5"} />
        </span>
      )}
      {title && <p className={cn("font-heading font-semibold text-foreground", compact ? "text-sm" : "text-[15px]")}>{title}</p>}
      {(description || children) && (
        <div className="max-w-md text-[13px] leading-relaxed text-muted-foreground">{description ?? children}</div>
      )}
      {action && <div className="mt-1 flex flex-wrap items-center justify-center gap-2">{action}</div>}
    </div>
  )
}

const tones = {
  info: { icon: InfoIcon, className: "border-info/20 bg-info/[0.06] text-info" },
  success: { icon: CircleCheckIcon, className: "border-success/20 bg-success/[0.06] text-success" },
  warning: { icon: TriangleAlertIcon, className: "border-warning/22 bg-warning/[0.06] text-warning" },
  danger: { icon: CircleAlertIcon, className: "border-destructive/25 bg-destructive/[0.07] text-destructive" },
}

// Inline message banner. Danger callouts announce as alerts; the rest as status.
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
      className={cn("flex flex-wrap items-start gap-x-3 gap-y-2 rounded-xl border px-3.5 py-3 text-[13px] leading-relaxed", tones[tone].className, className)}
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
