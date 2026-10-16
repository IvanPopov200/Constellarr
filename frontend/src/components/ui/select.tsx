import * as React from "react"
import { ChevronDownIcon } from "lucide-react"
import { cn } from "cn"
import { fieldControl } from "@/components/ui/input"

// Native select for accessibility and mobile pickers, styled to match inputs. className sizes the wrapper.
function Select({ className, children, ...props }: React.ComponentProps<"select">) {
  return (
    <span data-slot="select" className={cn("relative inline-flex h-9 min-w-0 text-sm pointer-coarse:h-11", className)}>
      <select
        className={cn(fieldControl, "h-full w-full cursor-pointer appearance-none truncate pr-8 pl-3 text-[length:inherit] [&>option]:bg-popover")}
        {...props}
      >
        {children}
      </select>
      <ChevronDownIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
    </span>
  )
}

export { Select }
