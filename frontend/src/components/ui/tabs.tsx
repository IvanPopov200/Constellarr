import * as React from "react"
import type { LucideIcon } from "lucide-react"
import { cn } from "cn"

export type TabItem<T extends string = string> = {
  id: T
  label: string
  count?: number
  icon?: LucideIcon
  tone?: "default" | "warning" | "destructive"
}

function moveFocus(event: React.KeyboardEvent<HTMLElement>, count: number, current: number, select: (index: number) => void) {
  let next: number
  if (event.key === "ArrowRight") next = (current + 1) % count
  else if (event.key === "ArrowLeft") next = (current - 1 + count) % count
  else if (event.key === "Home") next = 0
  else if (event.key === "End") next = count - 1
  else return
  event.preventDefault()
  select(next)
  event.currentTarget.querySelectorAll<HTMLElement>('[role="tab"],[role="radio"]')[next]?.focus()
}

function Count({ value, tone = "default", active }: { value: number; tone?: TabItem["tone"]; active: boolean }) {
  return (
    <span
      className={cn(
        "min-w-5 rounded-full px-1.5 text-center text-[11px] leading-[18px] font-semibold tabular-nums",
        tone === "warning" ? "bg-warning/14 text-warning" : tone === "destructive" ? "bg-destructive/14 text-destructive" : active ? "bg-section/16 text-section" : "bg-white/[0.07] text-muted-foreground",
      )}
    >
      {value > 999 ? "999+" : value}
    </span>
  )
}

// Page-level section tabs. Pass idBase to link tabs to panels rendered with tabPanelProps.
function Tabs<T extends string>({
  label,
  items,
  value,
  onChange,
  idBase,
  className,
}: {
  label: string
  items: TabItem<T>[]
  value: T
  onChange: (id: T) => void
  idBase?: string
  className?: string
}) {
  const current = Math.max(0, items.findIndex((item) => item.id === value))
  return (
    <div
      role="tablist"
      aria-label={label}
      onKeyDown={(event) => moveFocus(event, items.length, current, (index) => onChange(items[index].id))}
      className={cn("scrollbar-none -mx-1 flex items-center gap-0.5 overflow-x-auto border-b border-border px-1", className)}
    >
      {items.map((item) => {
        const active = item.id === value
        const Icon = item.icon
        return (
          <button
            key={item.id}
            type="button"
            role="tab"
            id={idBase ? `${idBase}-tab-${item.id}` : undefined}
            aria-controls={idBase ? `${idBase}-panel-${item.id}` : undefined}
            aria-selected={active}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(item.id)}
            className={cn(
              "group relative -mb-px flex h-10 shrink-0 items-center gap-2 rounded-t-md px-3 text-[13px] font-semibold whitespace-nowrap transition-colors outline-none focus-visible:bg-white/[0.05] focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-inset",
              active ? "text-foreground" : "text-muted-foreground hover:text-foreground",
            )}
          >
            {Icon && <Icon aria-hidden="true" className={cn("size-4", active ? "text-section" : "text-faint-foreground group-hover:text-muted-foreground")} />}
            {item.label}
            {item.count !== undefined && item.count > 0 && <Count value={item.count} tone={item.tone} active={active} />}
            <span
              aria-hidden="true"
              className={cn(
                "absolute inset-x-2 bottom-0 h-0.5 rounded-full bg-section transition-opacity duration-200",
                active ? "opacity-100" : "opacity-0",
              )}
            />
          </button>
        )
      })}
    </div>
  )
}

function tabPanelProps(idBase: string, id: string, active: boolean) {
  return {
    role: "tabpanel" as const,
    id: `${idBase}-panel-${id}`,
    "aria-labelledby": `${idBase}-tab-${id}`,
    hidden: !active,
  }
}

// Hash-route tabs for sibling pages, such as Usenet and Torrents.
function TabLinks({
  label,
  items,
  className,
}: {
  label: string
  items: { href: string; label: string; active: boolean; count?: number; icon?: LucideIcon }[]
  className?: string
}) {
  return (
    <nav aria-label={label} className={cn("scrollbar-none -mx-1 flex items-center gap-0.5 overflow-x-auto border-b border-border px-1", className)}>
      {items.map((item) => {
        const Icon = item.icon
        return (
          <a
            key={item.href}
            href={item.href}
            aria-current={item.active ? "page" : undefined}
            className={cn(
              "group relative -mb-px flex h-10 shrink-0 items-center gap-2 rounded-t-md px-3 text-[13px] font-semibold whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-inset",
              item.active ? "text-foreground" : "text-muted-foreground hover:text-foreground",
            )}
          >
            {Icon && <Icon aria-hidden="true" className={cn("size-4", item.active ? "text-section" : "text-faint-foreground")} />}
            {item.label}
            {item.count !== undefined && item.count > 0 && <Count value={item.count} active={item.active} />}
            <span aria-hidden="true" className={cn("absolute inset-x-2 bottom-0 h-0.5 rounded-full bg-section", item.active ? "opacity-100" : "opacity-0")} />
          </a>
        )
      })}
    </nav>
  )
}

// Compact single-choice control for view modes and quick filters.
function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
  size = "default",
  className,
}: {
  label: string
  options: { value: T; label: string; icon?: LucideIcon; iconOnly?: boolean; count?: number }[]
  value: T
  onChange: (value: T) => void
  size?: "default" | "sm"
  className?: string
}) {
  const current = Math.max(0, options.findIndex((option) => option.value === value))
  return (
    <div
      role="radiogroup"
      aria-label={label}
      onKeyDown={(event) => moveFocus(event, options.length, current, (index) => onChange(options[index].value))}
      className={cn("inline-flex shrink-0 items-center gap-0.5 rounded-lg border border-border bg-inset p-0.5", className)}
    >
      {options.map((option) => {
        const active = option.value === value
        const Icon = option.icon
        return (
          <button
            key={option.value}
            type="button"
            role="radio"
            aria-checked={active}
            aria-label={option.iconOnly ? option.label : undefined}
            title={option.iconOnly ? option.label : undefined}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(option.value)}
            className={cn(
              "inline-flex items-center justify-center gap-1.5 rounded-md font-semibold whitespace-nowrap transition-[background-color,color,box-shadow] duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
              size === "sm" ? "h-6 px-2 text-xs" : "h-7 px-2.5 text-[13px]",
              option.iconOnly && (size === "sm" ? "w-6 px-0" : "w-7 px-0 pointer-coarse:size-10"),
              active ? "bg-raised text-foreground shadow-[inset_0_1px_0_rgb(255_255_255/7%),0_1px_2px_rgb(0_0_0/40%)]" : "text-muted-foreground hover:text-foreground",
            )}
          >
            {Icon && <Icon aria-hidden="true" className="size-3.5" />}
            {!option.iconOnly && option.label}
            {option.count !== undefined && option.count > 0 && <Count value={option.count} active={active} />}
          </button>
        )
      })}
    </div>
  )
}

export { Tabs, TabLinks, Segmented, tabPanelProps }
