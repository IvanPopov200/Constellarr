import * as React from "react"
import { CheckIcon } from "lucide-react"
import { cn } from "cn"

// Pill for one option of a multi-select filter. A colour dot marks a kind; otherwise a check marks the pressed state.
function ToggleChip({
  pressed,
  onPressedChange,
  dot,
  children,
}: {
  pressed: boolean
  onPressedChange: (pressed: boolean) => void
  dot?: string
  children: React.ReactNode
}) {
  return (
    <button
      type="button"
      aria-pressed={pressed}
      onClick={() => onPressedChange(!pressed)}
      className={cn(
        "inline-flex h-8 items-center gap-1.5 rounded-full border px-3 text-[13px] font-medium transition-[background-color,border-color,color,transform] duration-150 ease-out outline-none select-none focus-visible:ring-2 focus-visible:ring-ring active:scale-[0.97] motion-reduce:active:scale-100 pointer-coarse:h-11",
        pressed ? "border-foreground/20 bg-foreground/[0.1] text-foreground" : "border-border-strong text-muted-foreground hover:border-foreground/30 hover:text-foreground",
        pressed && !dot && "pl-2.5",
      )}
    >
      {dot ? <span aria-hidden="true" className={cn("size-2 rounded-full transition-opacity", dot, !pressed && "opacity-30")} /> : pressed && <CheckIcon aria-hidden="true" className="size-3.5" />}
      {children}
    </button>
  )
}

export { ToggleChip }
