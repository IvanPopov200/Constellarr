import * as React from "react"
import { SaveIcon } from "lucide-react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/feedback"

// Sticky footer for settings forms. It lifts and highlights when there are unsaved changes.
function SaveBar({
  dirty,
  saving = false,
  status,
  onDiscard,
  onSave,
  saveLabel = "Save changes",
  disabled = false,
  extra,
  className,
}: {
  dirty: boolean
  saving?: boolean
  status?: React.ReactNode
  onDiscard?: () => void
  onSave?: () => void
  saveLabel?: string
  disabled?: boolean
  extra?: React.ReactNode
  className?: string
}) {
  return (
    <div
      className={cn(
        "sticky bottom-[calc(96px+env(safe-area-inset-bottom))] z-20 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-2.5 transition-[background-color,border-color,box-shadow] duration-200 lg:bottom-4",
        dirty ? "border-primary/30 bg-popover/95 shadow-overlay backdrop-blur-md" : "border-transparent bg-transparent",
        className,
      )}
    >
      <p role="status" className="flex min-w-0 items-center gap-2 text-[13px] text-muted-foreground">
        {dirty && <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-primary" />}
        {status ?? (dirty ? "You have unsaved changes." : "All changes saved.")}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        {extra}
        {onDiscard && (
          <Button type="button" variant="ghost" size="sm" disabled={!dirty || saving} onClick={onDiscard}>
            Discard
          </Button>
        )}
        <Button type={onSave ? "button" : "submit"} size="sm" disabled={disabled || !dirty || saving} onClick={onSave}>
          {saving ? <Spinner className="text-current" /> : <SaveIcon data-icon="inline-start" />}
          {saveLabel}
        </Button>
      </div>
    </div>
  )
}

export { SaveBar }
