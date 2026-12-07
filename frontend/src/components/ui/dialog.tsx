import * as React from "react"
import { Dialog } from "radix-ui"
import { XIcon } from "lucide-react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"

const sizes = {
  sm: "max-w-md",
  md: "max-w-2xl",
  lg: "max-w-4xl",
  xl: "max-w-6xl",
}

// The control that opened a dialog; a menu item stands in for its menu's button, which outlives it.
function currentOpener() {
  const active = document.activeElement
  const menu = active?.closest('[role="menu"]')
  return menu ? document.querySelector(`[aria-controls="${menu.id}"]`) : active
}

// A re-rendered opener is found again by its id; without one, focus stays in a dialog still open beneath.
function returnTarget(opener: Element | null) {
  if (opener instanceof HTMLElement && opener.isConnected) return opener
  const below = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')].at(-1)
  return (opener?.id && document.getElementById(opener.id)) || below?.querySelector<HTMLElement>('[aria-label="Close"]') || below || document.getElementById("main-content")
}

// Modal for focused tasks (center) or a slide-over panel for inspecting an item (sheet).
// Dialogs open from state rather than a Radix trigger, so closing returns focus to whatever opened them, or to the page.
function DialogShell({
  open,
  onClose,
  title,
  description,
  size = "md",
  variant = "center",
  header,
  footer,
  className,
  bodyClassName,
  children,
}: {
  open: boolean
  onClose: () => void
  title: React.ReactNode
  description?: React.ReactNode
  size?: keyof typeof sizes
  variant?: "center" | "sheet"
  header?: React.ReactNode
  footer?: React.ReactNode
  className?: string
  bodyClassName?: string
  children: React.ReactNode
}) {
  const sheet = variant === "sheet"
  const [opener, setOpener] = React.useState<{ open: boolean; element: Element | null }>({ open: false, element: null })
  if (opener.open !== open) setOpener({ open, element: open ? currentOpener() : opener.element })
  return (
    <Dialog.Root open={open} onOpenChange={(next) => !next && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/70 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0 motion-reduce:animate-none" />
        <Dialog.Content
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            const target = returnTarget(opener.element)
            target?.focus({ preventScroll: true })
            // A replacement for a remounted opener can sit far from where the list was scrolled.
            if (target !== opener.element) target?.scrollIntoView({ block: "nearest" })
          }}
          className={cn(
            "fixed z-50 flex flex-col overflow-hidden border border-border bg-popover text-popover-foreground shadow-overlay outline-none motion-reduce:animate-none",
            sheet
              ? "inset-y-0 right-0 w-full rounded-l-xl duration-300 data-[state=closed]:animate-out data-[state=closed]:slide-out-to-right data-[state=open]:animate-in data-[state=open]:slide-in-from-right max-sm:rounded-none sm:inset-y-2 sm:right-2 sm:w-[calc(100vw-1rem)] sm:rounded-xl"
              // Phones get a bottom sheet; larger screens anchor near the top so content changes never make the dialog jump.
              : "inset-x-0 bottom-0 max-h-[92dvh] w-full rounded-t-2xl pb-[env(safe-area-inset-bottom)] duration-300 data-[state=closed]:animate-out data-[state=closed]:slide-out-to-bottom data-[state=open]:animate-in data-[state=open]:slide-in-from-bottom sm:inset-x-auto sm:bottom-auto sm:top-[max(1.5rem,8dvh)] sm:left-1/2 sm:max-h-[min(84dvh,960px)] sm:w-[calc(100vw-3rem)] sm:-translate-x-1/2 sm:rounded-2xl sm:pb-0 sm:duration-200 sm:data-[state=closed]:slide-out-to-bottom-0 sm:data-[state=closed]:fade-out-0 sm:data-[state=closed]:zoom-out-[0.98] sm:data-[state=open]:slide-in-from-bottom-2 sm:data-[state=open]:fade-in-0 sm:data-[state=open]:zoom-in-[0.98]",
            sizes[size],
            className,
          )}
        >
          {header ?? (
            <header className="flex items-start justify-between gap-4 border-b border-border px-5 py-4">
              <div className="min-w-0 space-y-0.5">
                <Dialog.Title className="text-[17px] leading-snug font-semibold tracking-[-0.015em] break-words">{title}</Dialog.Title>
                {description ? (
                  <Dialog.Description className="text-[13px] leading-relaxed text-muted-foreground">{description}</Dialog.Description>
                ) : (
                  <Dialog.Description className="sr-only">{typeof title === "string" ? title : "Dialog"}</Dialog.Description>
                )}
              </div>
              <Dialog.Close asChild>
                <Button variant="ghost" size="icon-sm" aria-label="Close" className="-mt-1 -mr-2">
                  <XIcon />
                </Button>
              </Dialog.Close>
            </header>
          )}
          <div className={cn("min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-5", bodyClassName)}>{children}</div>
          {footer && (
            <footer className="flex flex-wrap items-center justify-end gap-2 border-t border-border px-5 py-3">{footer}</footer>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

const DialogTitle = Dialog.Title
const DialogDescription = Dialog.Description
const DialogClose = Dialog.Close

export { DialogShell, DialogTitle, DialogDescription, DialogClose }
