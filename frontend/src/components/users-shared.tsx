import { useState, type FormEvent, type MouseEvent, type ReactNode } from 'react'
import { AlertDialog } from 'radix-ui'
import { TriangleAlertIcon } from 'lucide-react'
import { FormError } from '@/components/auth-gate'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Skeleton, Spinner } from '@/components/ui/feedback'
import { cn } from 'cn'
import { errorMessage } from '@/lib/api'
import { expiryLabel } from '@/lib/companion'

export function Confirm({ trigger, title, description, confirmLabel, onConfirm }: {
  trigger: ReactNode
  title: string
  description: string
  confirmLabel: string
  onConfirm: () => Promise<unknown>
}) {
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function confirm(event: MouseEvent) {
    event.preventDefault()
    setBusy(true)
    setError('')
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
      onOpenChange={next => {
        if (busy) return
        setOpen(next)
        if (!next) setError('')
      }}
    >
      <AlertDialog.Trigger asChild>{trigger}</AlertDialog.Trigger>
      <AlertDialog.Portal>
        <AlertDialog.Overlay className="fixed inset-0 z-50 bg-[#030407]/70 backdrop-blur-[2px] data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0 motion-reduce:animate-none" />
        <AlertDialog.Content className="fixed top-1/2 left-1/2 z-50 w-[calc(100vw-1.5rem)] max-w-md -translate-x-1/2 -translate-y-1/2 rounded-2xl border border-border-strong bg-popover p-6 text-popover-foreground shadow-overlay outline-none data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-[0.97] data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-[0.97] motion-reduce:animate-none">
          <div className="flex items-start gap-4">
            <span className="grid size-10 shrink-0 place-items-center rounded-xl bg-destructive/12 text-destructive ring-1 ring-destructive/25 ring-inset">
              <TriangleAlertIcon aria-hidden="true" className="size-5" />
            </span>
            <div className="min-w-0 space-y-1.5">
              <AlertDialog.Title className="font-heading text-base font-semibold tracking-[-0.01em]">{title}</AlertDialog.Title>
              <AlertDialog.Description className="text-[13px] leading-relaxed text-muted-foreground">{description}</AlertDialog.Description>
            </div>
          </div>
          <FormError message={error} className="mt-4" />
          <div className="mt-6 flex flex-wrap justify-end gap-2">
            <AlertDialog.Cancel asChild>
              <Button variant="outline" disabled={busy}>
                Cancel
              </Button>
            </AlertDialog.Cancel>
            <AlertDialog.Action asChild>
              <Button variant="destructive" disabled={busy} onClick={confirm}>
                {busy && <Spinner className="text-current" />}
                {busy ? 'Working…' : confirmLabel}
              </Button>
            </AlertDialog.Action>
          </div>
        </AlertDialog.Content>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  )
}

// Skeleton rows shaped like the list rows they stand in for.
export function LoadingRows({ label, rows = 3 }: { label: string; rows?: number }) {
  return (
    <div role="status" aria-busy="true" className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, index) => (
        <div key={index} className="flex items-center gap-4 px-5 py-4">
          <Skeleton className="size-10 rounded-xl" />
          <div className="flex-1 space-y-2">
            <Skeleton className="h-3.5 w-40" />
            <Skeleton className="h-3 w-64 max-w-full" />
          </div>
        </div>
      ))}
    </div>
  )
}

// Rounded-square initials tile used for people and tokens.
export function Avatar({ name, className }: { name: string; className?: string }) {
  const words = name.trim().split(/\s+/)
  const initials = (words.length > 1 ? words[0][0] + words[1][0] : name.trim().slice(0, 2)).toUpperCase()
  return (
    <span
      aria-hidden="true"
      className={cn('grid size-10 shrink-0 place-items-center rounded-xl bg-section/10 text-[13px] font-bold text-section ring-1 ring-section/25 ring-inset', className)}
    >
      {initials || '?'}
    </span>
  )
}

// A form inside a centered dialog; the submit button lives in the footer and targets the form by id.
export function FormDialog({ id, title, description, size = 'sm', busy, error, submitLabel, busyLabel, destructive, readOnly, onSubmit, onClose, children }: {
  id: string
  title: string
  description: string
  size?: 'sm' | 'md'
  busy: boolean
  error: string
  submitLabel: string
  busyLabel: string
  destructive?: boolean
  readOnly?: boolean
  onSubmit: (event: FormEvent) => void
  onClose: () => void
  children: ReactNode
}) {
  return (
    <DialogShell
      open
      onClose={() => !busy && onClose()}
      title={title}
      description={description}
      size={size}
      footer={
        <>
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            {readOnly ? 'Close' : 'Cancel'}
          </Button>
          {!readOnly && (
            <Button type="submit" form={id} variant={destructive ? 'destructive' : 'default'} disabled={busy}>
              {busy && <Spinner className="text-current" />}
              {busy ? busyLabel : submitLabel}
            </Button>
          )}
        </>
      }
    >
      <form id={id} onSubmit={onSubmit} className="space-y-4">
        <FormError message={error} />
        {children}
      </form>
    </DialogShell>
  )
}

// Tokens that expire within two weeks read as a warning; expired ones as an error.
function expiryVariant(expiresAt: string | null) {
  if (!expiresAt) return 'neutral' as const
  const days = (Date.parse(expiresAt) - Date.now()) / 86_400_000
  return days <= 0 ? ('destructive' as const) : days <= 14 ? ('warning' as const) : ('neutral' as const)
}

export function ExpiryBadge({ expiresAt }: { expiresAt: string | null }) {
  return <Badge variant={expiryVariant(expiresAt)}>{expiryLabel(expiresAt)}</Badge>
}
