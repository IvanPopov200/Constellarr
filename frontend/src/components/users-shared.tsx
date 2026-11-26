import { useId, type FormEvent, type ReactNode } from 'react'
import { CheckIcon } from 'lucide-react'
import { FormError } from '@/components/auth-gate'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/feedback'
import { useReturnFocus } from '@/components/users-data'
import { cn } from 'cn'
import { expiryLabel, expiryTone } from '@/lib/companion'

// Round initials for people.
export function Avatar({ name, className }: { name: string; className?: string }) {
  const words = name.trim().split(/\s+/)
  const initials = (words.length > 1 ? words[0][0] + words[1][0] : name.trim().slice(0, 2)).toUpperCase()
  return (
    <span aria-hidden="true" className={cn('grid size-9 shrink-0 place-items-center rounded-full bg-foreground/[0.08] text-[12.5px] font-semibold text-muted-foreground', className)}>
      {initials || '?'}
    </span>
  )
}

// Labelled checkbox with a drawn check; browsers do not paint the primitive's ::after mark on a checkbox.
export function Check({ label, description, checked, onChange, className }: {
  label: ReactNode
  description?: ReactNode
  checked: boolean
  onChange: (checked: boolean) => void
  className?: string
}) {
  const id = useId()
  return (
    <div className={cn('flex items-start gap-2.5', className)}>
      <span className="relative mt-[3px] grid size-4 shrink-0">
        <CheckboxInput id={id} checked={checked} className="after:hidden" aria-describedby={description ? `${id}-hint` : undefined} onChange={event => onChange(event.target.checked)} />
        <CheckIcon aria-hidden="true" strokeWidth={3} className="pointer-events-none absolute inset-0 m-auto size-3 text-primary-foreground opacity-0 transition-opacity duration-150 peer-checked:opacity-100" />
      </span>
      <div className="min-w-0 space-y-0.5">
        <label htmlFor={id} className="block cursor-pointer text-sm leading-snug font-medium">{label}</label>
        {description && <p id={`${id}-hint`} className="text-xs leading-relaxed text-muted-foreground">{description}</p>}
      </div>
    </div>
  )
}

// A form in a dialog (a bottom sheet on phones); the submit button lives in the footer and targets the form by id.
export function FormDialog({ id, title, description, size = 'sm', busy, error, submitLabel, destructive, readOnly, canSubmit = true, footerStart, onSubmit, onClose, children }: {
  id: string
  title: string
  description?: string
  size?: 'sm' | 'md'
  busy: boolean
  error: string
  submitLabel: string
  destructive?: boolean
  readOnly?: boolean
  canSubmit?: boolean
  footerStart?: ReactNode
  onSubmit: (event: FormEvent) => void
  onClose: () => void
  children: ReactNode
}) {
  useReturnFocus()
  return (
    <DialogShell
      open
      onClose={() => !busy && onClose()}
      title={title}
      description={description}
      size={size}
      footer={
        <>
          {footerStart && <div className="mr-auto">{footerStart}</div>}
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            {readOnly ? 'Close' : 'Cancel'}
          </Button>
          {!readOnly && (
            <Button type="submit" form={id} variant={destructive ? 'destructive' : 'default'} disabled={busy || !canSubmit} className="relative">
              <span className={busy ? 'invisible' : undefined}>{submitLabel}</span>
              {busy && <Spinner className="absolute text-current" />}
            </Button>
          )}
        </>
      }
    >
      <form id={id} onSubmit={onSubmit} className="space-y-5">
        {children}
        <FormError message={error} />
      </form>
    </DialogShell>
  )
}

// Expiry as quiet text: orange within two weeks, red once expired.
export function Expiry({ expiresAt }: { expiresAt: string | null }) {
  return <span className={expiryTone(expiresAt)}>{expiryLabel(expiresAt)}</span>
}
