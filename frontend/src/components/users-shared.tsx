import { type FormEvent, type ReactNode } from 'react'
import { FormError } from '@/components/auth-gate'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Skeleton, Spinner } from '@/components/ui/feedback'
import { cn } from 'cn'
import { expiryLabel } from '@/lib/companion'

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
