import * as React from "react"
import type { LucideIcon } from "lucide-react"
import { cn } from "cn"

// Top of every page: a large title with an optional count, a short line of context, and actions.
// eyebrow and icon are accepted for older callers but intentionally not drawn; the breadcrumb already names the area.
function PageHeader({
  title,
  count,
  description,
  actions,
  meta,
  className,
}: {
  eyebrow?: React.ReactNode
  icon?: LucideIcon
  title: React.ReactNode
  count?: React.ReactNode
  description?: React.ReactNode
  actions?: React.ReactNode
  meta?: React.ReactNode
  className?: string
}) {
  return (
    <header className={cn("flex flex-wrap items-end justify-between gap-x-6 gap-y-3", className)}>
      <div className="min-w-0">
        <h1 className="font-display text-[28px] leading-tight sm:text-[34px]">
          {title}
          {count !== undefined && count !== null && <span className="figures ml-2.5 text-[17px] font-medium tracking-normal text-faint-foreground sm:text-[20px]">{count}</span>}
        </h1>
        {description && <p className="mt-2 max-w-xl text-[13.5px] leading-relaxed text-muted-foreground">{description}</p>}
        {meta && <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-muted-foreground">{meta}</div>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </header>
  )
}

// Heading for a block within a page or card.
function SectionHeader({
  title,
  description,
  action,
  icon: Icon,
  as: Heading = "h2",
  className,
}: {
  title: React.ReactNode
  description?: React.ReactNode
  action?: React.ReactNode
  icon?: LucideIcon
  as?: "h2" | "h3"
  className?: string
}) {
  return (
    <div className={cn("flex flex-wrap items-end justify-between gap-x-4 gap-y-2", className)}>
      <div className="min-w-0">
        <Heading className="flex items-center gap-2 text-[14px] font-semibold">
          {Icon && <Icon aria-hidden="true" className="size-4 text-faint-foreground" />}
          {title}
        </Heading>
        {description && <p className="mt-0.5 text-[13px] leading-relaxed text-muted-foreground">{description}</p>}
      </div>
      {action && <div className="flex flex-wrap items-center gap-2">{action}</div>}
    </div>
  )
}

// A single headline number with context. Renders as a link when href is given.
function StatTile({
  label,
  value,
  detail,
  tone = "default",
  href,
  className,
}: {
  label: React.ReactNode
  value: React.ReactNode
  detail?: React.ReactNode
  icon?: LucideIcon
  tone?: "default" | "success" | "warning" | "destructive" | "section"
  href?: string
  className?: string
}) {
  const valueTone = {
    default: "text-foreground",
    success: "text-success",
    warning: "text-warning",
    destructive: "text-destructive",
    section: "text-signal",
  }[tone]
  const body = (
    <>
      <p className="eyebrow">{label}</p>
      <p className={cn("mt-1 font-display text-[28px] leading-tight tabular-nums", valueTone)}>{value}</p>
      {detail && <p className="mt-2 text-xs leading-relaxed text-muted-foreground">{detail}</p>}
    </>
  )
  const classes = cn("group/stat block border-t border-border-strong pt-3", className)
  return href ? (
    <a href={href} className={cn(classes, "transition-colors hover:border-foreground/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none")}>
      {body}
    </a>
  ) : (
    <div className={classes}>{body}</div>
  )
}

// Definition list row for details panels.
function MetaRow({ label, children, className }: { label: React.ReactNode; children: React.ReactNode; className?: string }) {
  return (
    <div className={cn("grid grid-cols-[7rem_minmax(0,1fr)] gap-3 py-2 text-[13px]", className)}>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words text-foreground/90">{children}</dd>
    </div>
  )
}

// Bar holding search, filters, and view switches above a list or grid.
function Toolbar({ className, children }: { className?: string; children: React.ReactNode }) {
  return <div className={cn("flex flex-wrap items-center gap-2", className)}>{children}</div>
}

export { PageHeader, SectionHeader, StatTile, MetaRow, Toolbar }
