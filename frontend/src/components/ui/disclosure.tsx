import * as React from "react"
import { ChevronRightIcon, type LucideIcon } from "lucide-react"
import { cn } from "cn"

// Progressive disclosure for advanced options. Built on <details> so invalid fields inside can force it open.
function Disclosure({
  title,
  description,
  icon: Icon,
  defaultOpen,
  className,
  children,
}: {
  title: React.ReactNode
  description?: React.ReactNode
  icon?: LucideIcon
  defaultOpen?: boolean
  className?: string
  children: React.ReactNode
}) {
  return (
    <details open={defaultOpen} className={cn("group/disclosure rounded-xl border border-border bg-white/[0.015] open:bg-transparent", className)}>
      <summary className="flex list-none items-center gap-3 rounded-xl px-4 py-3 transition-colors outline-none select-none hover:bg-white/[0.03] focus-visible:ring-2 focus-visible:ring-ring/60">
        <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground transition-transform duration-200 group-open/disclosure:rotate-90" />
        {Icon && <Icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />}
        <span className="min-w-0">
          <span className="block text-[13px] font-semibold">{title}</span>
          {description && <span className="block text-xs text-muted-foreground">{description}</span>}
        </span>
      </summary>
      <div className="border-t border-border px-4 py-4">{children}</div>
    </details>
  )
}

export { Disclosure }
