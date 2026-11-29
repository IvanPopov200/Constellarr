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
  const generated = React.useId()
  const hintId = hint ? `${htmlFor ?? generated}-hint` : undefined
  const errorId = error ? `${htmlFor ?? generated}-error` : undefined
  const describedBy = [errorId, hintId].filter(Boolean).join(" ") || undefined
  // Link hint and error text to a single control child so screen readers announce them with it.
  const control = React.isValidElement<{ "aria-describedby"?: string; "aria-invalid"?: boolean }>(children)
    ? React.cloneElement(children, { "aria-describedby": describedBy, "aria-invalid": error ? true : undefined })
    : children
  const heading = (
    <span className="flex items-center justify-between gap-2">
      <span className="text-[13px] font-medium text-foreground/90">{label}</span>
      {aside}
    </span>
  )
  const notes = (
    <>
      {error && <span id={errorId} role="alert" className="text-xs font-medium text-destructive">{error}</span>}
      {hint && <span id={hintId} className="text-xs leading-relaxed text-muted-foreground">{hint}</span>}
    </>
  )
  if (htmlFor) {
    return (
      <div className={cn("flex min-w-0 flex-col gap-1.5", className)}>
        <label htmlFor={htmlFor}>{heading}</label>
        {control}
        {notes}
      </div>
    )
  }
  return (
    <label className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      {heading}
      {control}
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
