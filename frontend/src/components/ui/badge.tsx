import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"
import { Slot } from "radix-ui"

const badgeVariants = cva(
  "group/badge inline-flex h-5 w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-md border border-transparent px-1.5 text-[11px] leading-none font-semibold tracking-[0.01em] whitespace-nowrap transition-colors focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none has-data-[icon=inline-end]:pr-1 has-data-[icon=inline-start]:pl-1 [&>svg]:pointer-events-none [&>svg]:size-3!",
  {
    variants: {
      variant: {
        default: "bg-primary/14 text-primary [a]:hover:bg-primary/22",
        secondary: "bg-white/[0.07] text-secondary-foreground [a]:hover:bg-white/[0.1]",
        neutral: "bg-white/[0.06] text-muted-foreground",
        success: "bg-success/12 text-success",
        warning: "bg-warning/12 text-warning",
        info: "bg-info/12 text-info",
        destructive: "bg-destructive/12 text-destructive [a]:hover:bg-destructive/20",
        outline: "border-border-strong text-muted-foreground [a]:hover:bg-white/[0.05] [a]:hover:text-foreground",
        solid: "bg-primary text-primary-foreground",
        ghost: "text-muted-foreground hover:bg-white/[0.05]",
        link: "text-primary underline-offset-4 hover:underline",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function Badge({
  className,
  variant = "default",
  asChild = false,
  ...props
}: React.ComponentProps<"span"> &
  VariantProps<typeof badgeVariants> & { asChild?: boolean }) {
  const Comp = asChild ? Slot.Root : "span"

  return (
    <Comp
      data-slot="badge"
      data-variant={variant}
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    />
  )
}

// A small coloured dot with a label, for live states such as "Downloading" or "Connected".
function StatusDot({
  tone = "neutral",
  pulse = false,
  className,
  children,
}: {
  tone?: "neutral" | "success" | "warning" | "info" | "destructive" | "primary"
  pulse?: boolean
  className?: string
  children?: React.ReactNode
}) {
  const color = {
    neutral: "bg-faint-foreground",
    success: "bg-success",
    warning: "bg-warning",
    info: "bg-info",
    destructive: "bg-destructive",
    primary: "bg-primary",
  }[tone]
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-xs font-medium", className)}>
      <span aria-hidden="true" className="relative flex size-2 shrink-0">
        {pulse && <span className={cn("absolute inset-0 animate-ping rounded-full opacity-60 motion-reduce:hidden", color)} />}
        <span className={cn("relative size-2 rounded-full", color)} />
      </span>
      {children}
    </span>
  )
}

export { Badge, StatusDot, badgeVariants }
