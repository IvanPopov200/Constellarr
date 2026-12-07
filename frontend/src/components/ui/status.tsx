import { cn } from "cn"

export type Tone = "neutral" | "faint" | "signal" | "info" | "success" | "destructive"

// One state from the shared status vocabulary in docs/DESIGN.md.
// badge shows a neutral state on posters, which otherwise badge only states that need attention.
export type Status = { label: string; tone: Tone; live?: boolean; badge?: boolean }

const toneText: Record<Tone, string> = {
  neutral: "text-muted-foreground",
  faint: "text-faint-foreground",
  signal: "text-signal",
  info: "text-info",
  success: "text-success",
  destructive: "text-destructive",
}

// Status as text in its tone; live work gets a pulsing dot.
function StatusLabel({ state, className }: { state: Status; className?: string }) {
  return (
    <span className={cn("figures inline-flex min-w-0 items-center gap-1.5", toneText[state.tone], className)}>
      {state.live && <span aria-hidden="true" className="size-1.5 shrink-0 animate-pulse rounded-full bg-current motion-reduce:animate-none" />}
      <span className="truncate">{state.label}</span>
    </span>
  )
}

export { StatusLabel }
