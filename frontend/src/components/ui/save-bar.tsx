import * as React from "react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/feedback"

// Footer for settings forms. It sticks to the viewport and highlights only while there are unsaved changes.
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
        "z-20 flex flex-wrap items-center justify-between gap-3 rounded-lg border px-4 py-2.5 max-sm:gap-2 max-sm:px-3 transition-[background-color,border-color,box-shadow] duration-200",
        dirty ? "sticky bottom-[calc(76px+env(safe-area-inset-bottom))] border-signal/40 bg-popover shadow-overlay lg:bottom-4" : "border-transparent bg-transparent",
        className,
      )}
    >
      <p role="status" className="flex min-w-0 items-center gap-2 text-[13px] text-muted-foreground">
        {dirty && <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-signal" />}
        {status ?? (dirty ? "You have unsaved changes." : "All changes saved.")}
      </p>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        {extra}
        {onDiscard && (
          // Keeping focus in the edited field stops its blur from moving this button between press and release.
          <Button type="button" variant="ghost" size="sm" className="max-sm:px-2" disabled={!dirty || saving} onMouseDown={(event) => event.preventDefault()} onClick={onDiscard}>
            Discard
          </Button>
        )}
        <Button type={onSave ? "button" : "submit"} size="sm" disabled={disabled || !dirty || saving} onClick={onSave}>
          {saving && <Spinner className="text-current" />}
          {saveLabel}
        </Button>
      </div>
    </div>
  )
}

export { SaveBar }
