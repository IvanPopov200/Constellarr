import * as React from "react"
import { ChevronRightIcon } from "lucide-react"
import { cn } from "cn"

// Grouped rows in one rounded container, separated by hairlines, like an inset grouped list.
function List({ className, ...props }: React.ComponentProps<"ul">) {
  return <ul className={cn("divide-y divide-border overflow-hidden rounded-xl border border-border bg-card", className)} {...props} />
}

// One row: optional leading media, a title with a secondary line, and trailing detail or actions.
// Pass onClick or href to make the whole row interactive; trailing actions stay independently clickable.
// Title and subtitle truncate to one line unless wrap is set, for messages that must be read in full.
function ListRow({
  id,
  leading,
  title,
  subtitle,
  trailing,
  onClick,
  href,
  chevron,
  wrap = false,
  className,
}: {
  id?: string
  leading?: React.ReactNode
  title: React.ReactNode
  subtitle?: React.ReactNode
  trailing?: React.ReactNode
  onClick?: () => void
  href?: string
  chevron?: boolean
  wrap?: boolean
  className?: string
}) {
  const interactive = Boolean(onClick || href)
  const body = (
    <>
      {leading && <div className="shrink-0">{leading}</div>}
      <div className="min-w-0 flex-1">
        <div className={cn("text-[13.5px] font-medium", wrap ? "break-words" : "truncate")}>{title}</div>
        {subtitle && <div className={cn("mt-0.5 text-[12.5px] text-muted-foreground", wrap ? "break-words" : "truncate")}>{subtitle}</div>}
      </div>
    </>
  )
  const targetClass = "absolute inset-0 z-0 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
  return (
    <li className={cn("relative flex min-h-14 items-center gap-3 px-4 py-2.5 transition-colors", interactive && "hover:bg-foreground/[0.035] active:bg-foreground/[0.06]", className)}>
      {href ? <a id={id} href={href} className={targetClass} aria-label={typeof title === "string" ? title : undefined} /> : onClick ? <button id={id} type="button" onClick={onClick} className={targetClass} aria-label={typeof title === "string" ? title : undefined} /> : null}
      <div className="pointer-events-none relative flex min-w-0 flex-1 items-center gap-3">{body}</div>
      {trailing && <div className="relative z-10 flex shrink-0 items-center gap-2 text-[13px] text-muted-foreground">{trailing}</div>}
      {chevron && <ChevronRightIcon aria-hidden="true" className="relative size-4 shrink-0 text-faint-foreground" />}
    </li>
  )
}

export { List, ListRow }
