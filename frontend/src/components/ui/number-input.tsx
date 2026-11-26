import * as React from "react"
import { cn } from "cn"
import { Input } from "@/components/ui/input"

function parseNumber(raw: string) {
  const trimmed = raw.trim()
  if (trimmed === "" || trimmed === "-" || trimmed.endsWith(".")) return null
  const number = Number(trimmed)
  return Number.isFinite(number) ? number : null
}

// Numeric field that lets people clear it or type partial values ("", "-", "0.") without snapping.
// onChange receives null while the text is not a complete number; min and max clamp on blur.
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
  // Adopt outside changes (reset, discard) unless the text already means that value.
  if (synced !== value) {
    setSynced(value)
    if (parseNumber(text) !== value) setText(value === null ? "" : String(value))
  }
  const clamp = (number: number) => Math.min(max ?? Infinity, Math.max(min ?? -Infinity, number))
  const input = (
    <Input
      {...props}
      type="text"
      inputMode={step !== undefined && !Number.isInteger(step) ? "decimal" : "numeric"}
      value={text}
      onChange={(event) => {
        setText(event.target.value)
        const parsed = parseNumber(event.target.value)
        setSynced(parsed)
        onChange(parsed)
      }}
      onBlur={(event) => {
        const parsed = parseNumber(text)
        if (parsed !== null && clamp(parsed) !== parsed) {
          setText(String(clamp(parsed)))
          setSynced(clamp(parsed))
          onChange(clamp(parsed))
        }
        props.onBlur?.(event)
      }}
      className={cn("figures", suffix ? "pr-12" : undefined, !suffix && className)}
    />
  )
  if (!suffix) return input
  return (
    <span className={cn("relative block", className)}>
      {input}
      <span className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 text-[13px] text-faint-foreground">{suffix}</span>
    </span>
  )
}

export { NumberInput }
