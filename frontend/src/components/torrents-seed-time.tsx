import { useState } from 'react'
import type { ComponentProps } from 'react'
import { NumberInput } from '@/components/ui/number-input'

const units = [
  { scale: 1440, suffix: 'days', step: 0.5 },
  { scale: 60, suffix: 'h', step: 1 },
  { scale: 1, suffix: 'min', step: 1 },
]
const maxMinutes = 525_600

// The largest unit that shows the minutes exactly, so opening and saving never rounds a stored value.
function view(minutes: number | null, preferDays: boolean) {
  const unit = !minutes ? units[preferDays ? 0 : 2] : (units.find((candidate) => minutes % candidate.scale === 0) ?? units[2])
  return { minutes, unit, value: minutes === null ? null : minutes / unit.scale }
}

type Props = Omit<ComponentProps<typeof NumberInput>, 'value' | 'onChange' | 'min' | 'max' | 'step' | 'suffix'> & {
  minutes: number | null
  onChange: (minutes: number | null) => void
  preferDays?: boolean
}

// Seed time field that edits in days, hours or minutes and always reports whole minutes.
export function SeedTimeInput({ minutes, onChange, preferDays = false, ...props }: Props) {
  const [shown, setShown] = useState(() => view(minutes, preferDays))
  // Adopt outside changes such as a discard or a refresh.
  if (shown.minutes !== minutes) setShown(view(minutes, preferDays))
  const { unit } = shown
  return (
    <NumberInput
      {...props}
      value={shown.value}
      min={0}
      max={maxMinutes / unit.scale}
      step={unit.step}
      suffix={unit.suffix}
      onChange={(value) => {
        const next = value === null ? null : Math.round(value * unit.scale)
        setShown({ minutes: next, unit, value })
        onChange(next)
      }}
    />
  )
}
