import * as React from "react"
import { AlertDialog } from "radix-ui"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/feedback"
import { errorMessage } from "@/lib/api"

// Confirmation for consequential actions. Stays open with the error if the action fails.
// Without a trigger, open and onOpenChange control it, for example from a menu item, and focus returns to returnFocus.
function ConfirmDialog({
  trigger,
  open: controlledOpen,
  onOpenChange,
  returnFocus,
  title,
  description,
  confirmLabel,
  tone = "destructive",
  onConfirm,
}: {
  trigger?: React.ReactNode
  open?: boolean
  onOpenChange?: (open: boolean) => void
  returnFocus?: React.RefObject<HTMLElement | null>
  title: string
  description: React.ReactNode
  confirmLabel: string
  tone?: "destructive" | "default"
  onConfirm: () => Promise<unknown> | unknown
}) {
  const [uncontrolledOpen, setUncontrolledOpen] = React.useState(false)
  const open = controlledOpen ?? uncontrolledOpen
  const setOpen = (next: boolean) => {
    setUncontrolledOpen(next)
    onOpenChange?.(next)
  }
  const [busy, setBusy] = React.useState(false)
  const [error, setError] = React.useState("")

  async function confirm(event: React.MouseEvent) {
    event.preventDefault()
    setBusy(true)
    setError("")
    try {
      await onConfirm()
      setOpen(false)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  return (
    <AlertDialog.Root
      open={open}
      onOpenChange={(next) => {
        if (busy) return
        setOpen(next)
        if (!next) setError("")
      }}
    >
      {trigger && <AlertDialog.Trigger asChild>{trigger}</AlertDialog.Trigger>}
      <AlertDialog.Portal>
        <AlertDialog.Overlay className="fixed inset-0 z-50 bg-black/70 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0 motion-reduce:animate-none" />
        <AlertDialog.Content
          onCloseAutoFocus={(event) => {
            if (trigger) return
            event.preventDefault()
            returnFocus?.current?.focus()
          }}
          className="fixed top-1/2 left-1/2 z-50 w-[calc(100vw-2rem)] max-h-[calc(100dvh-2rem)] max-w-sm -translate-x-1/2 -translate-y-1/2 overflow-y-auto rounded-2xl border border-border bg-popover p-5 text-popover-foreground shadow-overlay outline-none data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-[0.97] data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-[0.97] motion-reduce:animate-none">
          <AlertDialog.Title className="text-[17px] font-semibold tracking-[-0.015em]">{title}</AlertDialog.Title>
          <AlertDialog.Description className="mt-1.5 text-[13.5px] leading-relaxed text-muted-foreground">{description}</AlertDialog.Description>
          {error && <p role="alert" className="mt-3 text-[13px] text-destructive">{error}</p>}
          <div className="mt-5 grid grid-cols-2 gap-2">
            <AlertDialog.Cancel asChild>
              <Button variant="secondary" disabled={busy}>Cancel</Button>
            </AlertDialog.Cancel>
            <AlertDialog.Action asChild>
              {/* The closing animation keeps the button on screen after Cancel. */}
              <Button variant={tone === "destructive" ? "destructive" : "default"} disabled={busy || !open} onClick={confirm}>
                {busy && <Spinner className="text-current" />}
                {confirmLabel}
              </Button>
            </AlertDialog.Action>
          </div>
        </AlertDialog.Content>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  )
}

export { ConfirmDialog }
