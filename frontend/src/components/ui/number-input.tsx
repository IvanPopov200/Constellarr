import * as React from "react"
import { cn } from "cn"
import { Input } from "@/components/ui/input"

function parseNumber(raw: string) {
  const trimmed = raw.trim()
  if (trimmed === "" || trimmed === "-" || trimmed.endsWith(".")) return null
  const number = Number(trimmed)
  return Number.isFinite(number) ? number : null
}

// Range hint for a value outside min and max, in the words the field shows under itself.
function rangeText(min = -Infinity, max = Infinity) {
  if (min > -Infinity && max < Infinity) return `Enter ${min} to ${max}.`
  return min > -Infinity ? `Enter at least ${min}.` : `Enter at most ${max}.`
}

// Numeric field that lets people clear it or type partial values ("", "-", "0.") without snapping.
// onChange receives null while the text is not a complete number; a value outside min and max is kept and explained, never silently replaced.
function NumberInput({
  value,
  onChange,
  min,
  max,
  step,
  suffix,
  className,
  ...props
}: Omit<React.ComponentProps<"input">, "value" | "onChange" | "type" | "min" | "max" | "step"> & {
  value: number | null
  onChange: (value: number | null) => void
  min?: number
  max?: number
  step?: number
  suffix?: React.ReactNode
}) {
  const [text, setText] = React.useState(value === null ? "" : String(value))
  const [synced, setSynced] = React.useState(value)
  const hintId = React.useId()
  // Adopt outside changes (reset, discard) unless the text already means that value.
  if (synced !== value) {
    setSynced(value)
    if (parseNumber(text) !== value) setText(value === null ? "" : String(value))
  }
  const parsed = parseNumber(text)
  const outOfRange = parsed !== null && (parsed < (min ?? -Infinity) || parsed > (max ?? Infinity))
  // A surrounding Field that already shows an error marks the input itself, so only one message is shown.
  const hint = outOfRange && !props["aria-invalid"]
  return (
    <span className={cn("block", className)}>
      <span className="relative block">
        <Input
          {...props}
          type="text"
          inputMode={step !== undefined && !Number.isInteger(step) ? "decimal" : "numeric"}
          value={text}
          aria-invalid={props["aria-invalid"] || outOfRange || undefined}
          aria-describedby={[hint && hintId, props["aria-describedby"]].filter(Boolean).join(" ") || undefined}
          onChange={(event) => {
            setText(event.target.value)
            const next = parseNumber(event.target.value)
            setSynced(next)
            onChange(next)
          }}
          className={cn("figures", suffix && "pr-12")}
        />
        {suffix && <span className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 text-[13px] text-faint-foreground">{suffix}</span>}
      </span>
      {hint && <span id={hintId} className="mt-1.5 block text-xs font-medium text-destructive">{rangeText(min, max)}</span>}
    </span>
  )
}

export { NumberInput }
