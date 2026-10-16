import * as React from "react"
import { cn } from "cn"

const fieldControl =
  "w-full min-w-0 rounded-lg border border-input bg-inset text-sm text-foreground shadow-[inset_0_1px_2px_rgb(0_0_0/30%)] transition-[border-color,box-shadow,background-color] duration-150 outline-none placeholder:text-faint-foreground hover:border-white/16 focus-visible:border-primary/60 focus-visible:ring-3 focus-visible:ring-primary/15 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive/70 aria-invalid:ring-3 aria-invalid:ring-destructive/15"

function Input({ className, type, ...props }: React.ComponentProps<"input">) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        fieldControl,
        "h-9 px-3 py-1 selection:bg-primary selection:text-primary-foreground file:inline-flex file:h-7 file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground",
        className
      )}
      {...props}
    />
  )
}

function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(fieldControl, "min-h-24 px-3 py-2 leading-relaxed", className)}
      {...props}
    />
  )
}

export { Input, Textarea, fieldControl }
