import type * as React from 'react'
import { cn } from 'cn'
import { mediaStyles } from '@/components/requests-media'
import { calendarReleaseLabel, isoDay, mediaTypeLabel, type CalendarEntry } from '@/lib/discovery-api'

const weekdays = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
const visible = 3
const arrows: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 }

// month is YYYY-MM; weeks start on Monday.
export function CalendarMonth({ month, entries, selectedDay, onSelectDay, today, busy }: {
  month: string
  entries: CalendarEntry[]
  selectedDay: string
  onSelectDay: (day: string) => void
  today: string
  busy: boolean
}) {
  const [year, monthNumber] = month.split('-').map(Number)
  const first = new Date(year, monthNumber - 1, 1)
  const length = new Date(year, monthNumber, 0).getDate()
  const cells: (string | null)[] = Array.from({ length: (first.getDay() + 6) % 7 }, () => null)
  for (let day = 1; day <= length; day++) cells.push(`${month}-${String(day).padStart(2, '0')}`)
  while (cells.length % 7 !== 0) cells.push(null)
  const focusable = selectedDay.startsWith(month) ? selectedDay : `${month}-01`

  const byDay = new Map<string, CalendarEntry[]>()
  for (const entry of entries) {
    const key = entry.date.slice(0, 10)
    byDay.set(key, [...(byDay.get(key) ?? []), entry])
  }

  // Arrow keys move the selection by a day or a week within the month, like a native date grid.
  function onKeyDown(event: React.KeyboardEvent<HTMLDivElement>) {
    const step = arrows[event.key]
    if (!step) return
    const date = new Date(`${focusable}T00:00:00`)
    date.setDate(date.getDate() + step)
    const next = isoDay(date)
    if (!next.startsWith(month)) return
    event.preventDefault()
    onSelectDay(next)
    event.currentTarget.querySelector<HTMLElement>(`[data-day="${next}"]`)?.focus()
  }

  return (
    <div aria-busy={busy} className={cn('overflow-hidden rounded-xl border border-border transition-opacity duration-200', busy && 'opacity-60')}>
      <div aria-hidden="true" className="grid grid-cols-7 border-b border-border">
        {weekdays.map((label) => (
          <div key={label} className="py-2 text-center text-[12px] text-muted-foreground sm:px-2.5 sm:text-left">
            {label}
          </div>
        ))}
      </div>
      <div role="group" aria-label={first.toLocaleDateString(undefined, { month: 'long', year: 'numeric' })} onKeyDown={onKeyDown} className="grid grid-cols-7">
        {cells.map((day, index) => {
          const edges = 'border-r border-b border-border [&:nth-child(7n)]:border-r-0 [&:nth-last-child(-n+7)]:border-b-0'
          if (!day) return <div key={`blank-${index}`} className={cn('h-14 sm:h-auto sm:min-h-28', edges)} />
          const dayEntries = byDay.get(day) ?? []
          const selected = day === selectedDay
          return (
            <button
              key={day}
              type="button"
              data-day={day}
              tabIndex={day === focusable ? 0 : -1}
              onClick={() => onSelectDay(day)}
              aria-pressed={selected}
              aria-label={`${new Date(`${day}T00:00:00`).toLocaleDateString(undefined, { dateStyle: 'full' })}, ${dayEntries.length === 0 ? 'nothing scheduled' : dayEntries.map((entry) => `${entry.title} (${[mediaTypeLabel(entry.mediaType), calendarReleaseLabel(entry.release)].filter(Boolean).join(' · ')})`).join(', ')}`}
              className={cn(
                'flex h-14 min-w-0 flex-col items-center gap-1 p-1.5 text-left transition-colors duration-150 outline-none hover:bg-foreground/[0.04] focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset active:bg-foreground/[0.07] sm:h-auto sm:min-h-28 sm:items-stretch',
                edges,
                selected && 'bg-foreground/[0.07] hover:bg-foreground/[0.09]',
              )}
            >
              <span
                className={cn(
                  'figures grid size-7 shrink-0 place-items-center rounded-full text-[13px] sm:size-6 sm:text-[12.5px]',
                  day === today ? 'bg-foreground font-semibold text-background' : selected ? 'font-semibold text-foreground' : 'text-muted-foreground',
                )}
              >
                {Number(day.slice(8))}
              </span>
              <span aria-hidden="true" className="flex gap-1 sm:hidden">
                {dayEntries.slice(0, visible).map((entry) => (
                  <span key={entry.id} className={cn('size-1.5 rounded-full', mediaStyles[entry.mediaType].dot)} />
                ))}
              </span>
              <span aria-hidden="true" className="hidden min-w-0 flex-col gap-1 sm:flex">
                {dayEntries.slice(0, visible).map((entry) => {
                  const release = calendarReleaseLabel(entry.release)
                  return (
                    <span
                      key={entry.id}
                      title={release ? `${entry.title} · ${release}` : entry.title}
                      className="flex min-w-0 items-center gap-1.5 px-1 text-[12px] leading-tight text-foreground/85"
                    >
                      <span className={cn('size-1.5 shrink-0 rounded-full', mediaStyles[entry.mediaType].dot)} />
                      <span className="truncate">{entry.title}</span>
                    </span>
                  )
                })}
                {dayEntries.length > visible && <span className="px-1 text-[12px] text-faint-foreground">{dayEntries.length - visible} more</span>}
              </span>
            </button>
          )
        })}
      </div>
    </div>
  )
}
