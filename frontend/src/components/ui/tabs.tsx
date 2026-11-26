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
        "figures text-[11px] leading-none",
        tone === "warning" ? "text-signal" : tone === "destructive" ? "text-destructive" : active ? "text-muted-foreground" : "text-faint-foreground",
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
  const listRef = React.useRef<HTMLDivElement>(null)
  // Keep the active tab visible when the row scrolls horizontally on narrow screens.
  React.useEffect(() => {
    listRef.current?.querySelector<HTMLElement>('[aria-selected="true"]')?.scrollIntoView({ block: "nearest", inline: "nearest" })
  }, [value])
  return (
    <div
      ref={listRef}
      role="tablist"
      aria-label={label}
      onKeyDown={(event) => moveFocus(event, items.length, current, (index) => onChange(items[index].id))}
      className={cn("scrollbar-none flex items-center gap-6 overflow-x-auto border-b border-border", className)}
    >
      {items.map((item) => {
        const active = item.id === value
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
              "group relative -mb-px flex h-11 shrink-0 items-center gap-1.5 text-[13.5px] font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background",
              active ? "text-foreground" : "text-muted-foreground hover:text-foreground",
            )}
          >
            {item.label}
            {item.count !== undefined && item.count > 0 && <Count value={item.count} tone={item.tone} active={active} />}
            <span
              aria-hidden="true"
              className={cn("absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-foreground transition-opacity duration-200", active ? "opacity-100" : "opacity-0")}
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
    <nav aria-label={label} className={cn("scrollbar-none flex items-center gap-6 overflow-x-auto border-b border-border", className)}>
      {items.map((item) => {
        return (
          <a
            key={item.href}
            href={item.href}
            aria-current={item.active ? "page" : undefined}
            className={cn(
              "group relative -mb-px flex h-11 shrink-0 items-center gap-1.5 text-[13.5px] font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background",
              item.active ? "text-foreground" : "text-muted-foreground hover:text-foreground",
            )}
          >
            {item.label}
            {item.count !== undefined && item.count > 0 && <Count value={item.count} active={item.active} />}
            <span aria-hidden="true" className={cn("absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-foreground", item.active ? "opacity-100" : "opacity-0")} />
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
      className={cn("inline-flex shrink-0 items-center gap-0.5 rounded-lg bg-foreground/[0.06] p-0.5", className)}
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
              "inline-flex items-center justify-center gap-1.5 rounded-md font-medium whitespace-nowrap transition-[background-color,color] duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring",
              size === "sm" ? "h-6 px-2 text-xs pointer-coarse:h-9" : "h-7 px-2.5 text-[13px] pointer-coarse:h-10",
              option.iconOnly && (size === "sm" ? "w-6 px-0" : "w-7 px-0 pointer-coarse:size-10"),
              active ? "bg-foreground/[0.14] text-foreground shadow-[0_1px_2px_rgb(0_0_0/40%)]" : "text-muted-foreground hover:text-foreground",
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
