import * as React from "react"
import { CircleAlertIcon, CircleCheckIcon, XIcon } from "lucide-react"
import { cn } from "cn"
import { Spinner } from "@/components/ui/feedback"

type Toast = { id: number; message: string; tone: "default" | "success" | "error" | "pending"; action?: { label: string; run: () => void } }

let nextId = 1
let toasts: Toast[] = []
const listeners = new Set<() => void>()
const timers = new Map<number, number>()

function emit() {
  for (const listener of listeners) listener()
}

function dismiss(id: number) {
  window.clearTimeout(timers.get(id))
  timers.delete(id)
  toasts = toasts.filter((item) => item.id !== id)
  emit()
}

// Brief confirmation that an action happened, or why it did not. Errors and pending work stay until dismissed.
// Passing the id of an earlier toast replaces it in place, so "Testing…" can turn into its result.
function toast(message: string, options: { tone?: Toast["tone"]; action?: Toast["action"]; id?: number } = {}) {
  const item: Toast = { id: options.id ?? nextId++, message, tone: options.tone ?? "default", action: options.action }
  window.clearTimeout(timers.get(item.id))
  toasts = toasts.some((current) => current.id === item.id) ? toasts.map((current) => (current.id === item.id ? item : current)) : [...toasts.slice(-2), item]
  emit()
  if (item.tone !== "error" && item.tone !== "pending") timers.set(item.id, window.setTimeout(() => dismiss(item.id), item.action ? 6000 : 3500))
  return item.id
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

function Toaster() {
  const items = React.useSyncExternalStore(subscribe, () => toasts, () => toasts)
  return (
    <div aria-live="polite" className="pointer-events-none fixed inset-x-0 bottom-[calc(64px+env(safe-area-inset-bottom))] z-[70] flex flex-col items-center gap-2 px-4 lg:bottom-6">
      {items.map((item) => (
        <div
          key={item.id}
          role={item.tone === "error" ? "alert" : "status"}
          className="pointer-events-auto flex max-w-md min-w-0 items-center gap-3 rounded-xl border border-border bg-popover py-2.5 pr-2 pl-3.5 text-[13.5px] shadow-overlay animate-in fade-in-0 slide-in-from-bottom-2 motion-reduce:animate-none"
        >
          {item.tone === "success" && <CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />}
          {item.tone === "error" && <CircleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-destructive" />}
          {item.tone === "pending" && <Spinner className="shrink-0" />}
          <span className="min-w-0 flex-1">{item.message}</span>
          {item.action && (
            <button
              type="button"
              onClick={() => {
                item.action?.run()
                dismiss(item.id)
              }}
              className="shrink-0 rounded-md px-2 py-1 font-semibold text-foreground outline-none hover:bg-foreground/[0.08] focus-visible:ring-2 focus-visible:ring-ring"
            >
              {item.action.label}
            </button>
          )}
          <button
            type="button"
            aria-label="Dismiss"
            onClick={() => dismiss(item.id)}
            className={cn("grid size-7 shrink-0 place-items-center rounded-md text-faint-foreground outline-none hover:bg-foreground/[0.08] hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring")}
          >
            <XIcon aria-hidden="true" className="size-3.5" />
          </button>
        </div>
      ))}
    </div>
  )
}

export { dismiss, toast, Toaster }
