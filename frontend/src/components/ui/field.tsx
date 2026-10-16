import * as React from "react"
import { cn } from "cn"

// Label, control, and hint stacked. Pass htmlFor when the control has its own id; otherwise the label wraps it.
function Field({
  label,
  hint,
  error,
  htmlFor,
  aside,
  className,
  children,
}: {
  label: React.ReactNode
  hint?: React.ReactNode
  error?: React.ReactNode
  htmlFor?: string
  aside?: React.ReactNode
  className?: string
  children: React.ReactNode
}) {
  const heading = (
    <span className="flex items-center justify-between gap-2">
      <span className="text-[13px] font-semibold text-foreground/90">{label}</span>
      {aside}
    </span>
  )
  const notes = (
    <>
      {error && <span role="alert" className="text-xs font-medium text-destructive">{error}</span>}
      {hint && <span className="text-xs leading-relaxed text-muted-foreground">{hint}</span>}
    </>
  )
  if (htmlFor) {
    return (
      <div className={cn("flex min-w-0 flex-col gap-1.5", className)}>
        <label htmlFor={htmlFor}>{heading}</label>
        {children}
        {notes}
      </div>
    )
  }
  return (
    <label className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      {heading}
      {children}
      {notes}
    </label>
  )
}

// A titled group of related fields, separated from the next group by a hairline.
function FieldGroup({
  title,
  description,
  className,
  children,
}: {
  title?: React.ReactNode
  description?: React.ReactNode
  className?: string
  children: React.ReactNode
}) {
  return (
    <fieldset className={cn("grid gap-4 border-t border-border pt-5 first:border-t-0 first:pt-0", className)}>
      {(title || description) && (
        <div className="space-y-0.5">
          {title && <legend className="text-sm font-semibold">{title}</legend>}
          {description && <p className="text-xs leading-relaxed text-muted-foreground">{description}</p>}
        </div>
      )}
      {children}
    </fieldset>
  )
}

export { Field, FieldGroup }
