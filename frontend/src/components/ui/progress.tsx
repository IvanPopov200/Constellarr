import { cn } from "cn"

const fills = {
  primary: "bg-primary",
  section: "bg-section",
  success: "bg-success",
  warning: "bg-warning",
  destructive: "bg-destructive",
  muted: "bg-faint-foreground",
}

// Determinate bar; pass value null for an indeterminate sweep.
function ProgressBar({
  value,
  label,
  tone = "primary",
  size = "default",
  className,
}: {
  value: number | null
  label: string
  tone?: keyof typeof fills
  size?: "sm" | "default"
  className?: string
}) {
  const percent = value === null ? null : Math.max(0, Math.min(100, value))
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={percent ?? undefined}
      className={cn("relative overflow-hidden rounded-full bg-white/[0.07]", size === "sm" ? "h-1" : "h-1.5", className)}
    >
      {percent === null ? (
        <div className={cn("absolute inset-y-0 left-0 w-1/3 animate-indeterminate rounded-full opacity-70 motion-reduce:animate-none", fills[tone])} />
      ) : (
        <div
          className={cn("h-full rounded-full transition-[width] duration-500 ease-out", fills[tone], tone === "primary" && "shadow-[0_0_12px_color-mix(in_oklab,var(--primary)_60%,transparent)]")}
          style={{ width: `${percent}%` }}
        />
      )}
    </div>
  )
}

export { ProgressBar }
