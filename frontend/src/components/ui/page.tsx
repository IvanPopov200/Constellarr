import * as React from "react"
import type { LucideIcon } from "lucide-react"
import { cn } from "cn"

// Top of every page: optional eyebrow and icon in the section hue, title, one-line purpose, and actions.
function PageHeader({
  eyebrow,
  icon: Icon,
  title,
  description,
  actions,
  meta,
  className,
}: {
  eyebrow?: React.ReactNode
  icon?: LucideIcon
  title: React.ReactNode
  description?: React.ReactNode
  actions?: React.ReactNode
  meta?: React.ReactNode
  className?: string
}) {
  return (
    <header className={cn("flex flex-wrap items-end justify-between gap-x-6 gap-y-4", className)}>
      <div className="flex min-w-0 items-start gap-3.5">
        {Icon && (
          <span className="mt-0.5 hidden size-11 shrink-0 place-items-center rounded-xl bg-section/10 text-section ring-1 ring-section/25 ring-inset sm:grid">
            <Icon aria-hidden="true" className="size-5" />
          </span>
        )}
        <div className="min-w-0">
          {eyebrow && <p className="eyebrow mb-1 text-section/90!">{eyebrow}</p>}
          <h1 className="font-heading text-[26px] leading-[1.15] font-extrabold tracking-[-0.03em] sm:text-[30px]">{title}</h1>
          {description && <p className="mt-1.5 max-w-2xl text-[13.5px] leading-relaxed text-muted-foreground">{description}</p>}
          {meta && <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-muted-foreground">{meta}</div>}
        </div>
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
        <Heading className="flex items-center gap-2 font-heading text-[15px] font-semibold tracking-[-0.01em]">
          {Icon && <Icon aria-hidden="true" className="size-4 text-muted-foreground" />}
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
  icon: Icon,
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
    section: "text-section",
  }[tone]
  const body = (
    <>
      <div className="flex items-center justify-between gap-2">
        <p className="eyebrow">{label}</p>
        {Icon && <Icon aria-hidden="true" className="size-4 text-faint-foreground transition-colors group-hover/stat:text-muted-foreground" />}
      </div>
      <p className={cn("mt-2 font-heading text-[26px] leading-none font-bold tracking-[-0.03em] tabular-nums", valueTone)}>{value}</p>
      {detail && <p className="mt-2 text-xs leading-relaxed text-muted-foreground">{detail}</p>}
    </>
  )
  const classes = cn("group/stat block rounded-xl border border-border bg-card p-4 shadow-raised", className)
  return href ? (
    <a href={href} className={cn(classes, "transition-colors hover:border-border-strong hover:bg-raised focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none")}>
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
