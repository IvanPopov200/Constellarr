import * as React from "react"
import { useId } from "react"
import { cn } from "cn"

const box =
  "peer relative size-4 shrink-0 cursor-pointer appearance-none rounded-[3px] border border-foreground/30 bg-inset transition-[background-color,border-color,box-shadow] duration-150 outline-none checked:border-primary checked:bg-primary indeterminate:border-primary indeterminate:bg-primary focus-visible:ring-3 focus-visible:ring-foreground/25 disabled:cursor-not-allowed disabled:opacity-45 disabled:checked:opacity-80 after:absolute after:inset-0 after:bg-no-repeat after:bg-center after:opacity-0 checked:after:opacity-100 after:bg-[url(\"data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16' fill='none' stroke='%2312110f' stroke-width='2.4' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='m4 8.5 2.5 2.5L12 5.5'/%3E%3C/svg%3E\")]"

// Bare styled checkbox for tables and poster selection; pair it with an aria-label.
function CheckboxInput({ className, ...props }: Omit<React.ComponentProps<"input">, "type">) {
  return <input type="checkbox" data-slot="checkbox" className={cn(box, className)} {...props} />
}

function Checkbox({
  id,
  label,
  description,
  checked,
  disabled,
  onChange,
  className,
}: {
  id?: string
  label: React.ReactNode
  description?: React.ReactNode
  checked: boolean
  disabled?: boolean
  onChange: (checked: boolean) => void
  className?: string
}) {
  const fallback = useId()
  const inputId = id ?? fallback
  return (
    <div className={cn("flex items-start gap-2.5", className)}>
      <CheckboxInput
        id={inputId}
        checked={checked}
        disabled={disabled}
        onChange={(event) => onChange(event.target.checked)}
        aria-describedby={description ? `${inputId}-hint` : undefined}
        className="mt-[3px]"
      />
      <div className="min-w-0 space-y-0.5">
        <label htmlFor={inputId} className="block cursor-pointer text-sm leading-snug font-medium peer-disabled:cursor-not-allowed">
          {label}
        </label>
        {description && <p id={`${inputId}-hint`} className="text-xs leading-relaxed text-muted-foreground">{description}</p>}
      </div>
    </div>
  )
}

// On/off setting with an immediate meaning, such as "Download automatically".
function Switch({
  id,
  label,
  description,
  checked,
  disabled,
  onChange,
  className,
}: {
  id?: string
  label: React.ReactNode
  description?: React.ReactNode
  checked: boolean
  disabled?: boolean
  onChange: (checked: boolean) => void
  className?: string
}) {
  const fallback = useId()
  const inputId = id ?? fallback
  return (
    <div className={cn("flex items-start justify-between gap-4", className)}>
      <div className="min-w-0 space-y-0.5">
        <label htmlFor={inputId} className="block cursor-pointer text-sm leading-snug font-medium">
          {label}
        </label>
        {description && <p id={`${inputId}-hint`} className="text-xs leading-relaxed text-muted-foreground">{description}</p>}
      </div>
      <button
        id={inputId}
        type="button"
        role="switch"
        aria-checked={checked}
        aria-describedby={description ? `${inputId}-hint` : undefined}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cn(
          "relative mt-0.5 inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border transition-colors duration-200 outline-none focus-visible:ring-3 focus-visible:ring-foreground/25 disabled:cursor-not-allowed disabled:opacity-50",
          checked ? "border-primary bg-primary" : "border-white/14 bg-white/[0.08]",
        )}
      >
        <span
          aria-hidden="true"
          className={cn(
            "block size-3.5 rounded-full shadow-sm transition-transform duration-200 ease-[var(--ease-out-quint)]",
            checked ? "translate-x-[18px] bg-primary-foreground" : "translate-x-[2px] bg-foreground/80",
          )}
        />
      </button>
    </div>
  )
}

export { Checkbox, CheckboxInput, Switch }
