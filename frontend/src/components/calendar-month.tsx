import { cn } from 'cn'
import { mediaStyles } from '@/components/requests-media'
import { mediaTypeLabel, type CalendarEntry } from '@/lib/discovery-api'

const weekdayLabels = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
const visiblePills = 3

// mondayOffset keeps the grid aligned to a Monday-first week.
function mondayOffset(date: Date) {
  return (date.getDay() + 6) % 7
}

function dayKey(year: number, month: number, day: number) {
  return `${year}-${String(month + 1).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}

export function CalendarMonth({ month, entries, selectedDay, onSelectDay, today }: {
  month: Date
  entries: CalendarEntry[]
  selectedDay: string
  onSelectDay: (day: string) => void
  today: string
}) {
  const year = month.getFullYear()
  const monthIndex = month.getMonth()
  const daysInMonth = new Date(year, monthIndex + 1, 0).getDate()
  const cells: (number | null)[] = Array.from({ length: mondayOffset(new Date(year, monthIndex, 1)) }, () => null)
  for (let day = 1; day <= daysInMonth; day++) cells.push(day)
  while (cells.length % 7 !== 0) cells.push(null)

  const byDay = new Map<string, CalendarEntry[]>()
  for (const entry of entries) {
    const key = entry.date.slice(0, 10)
    const list = byDay.get(key)
    if (list) list.push(entry)
    else byDay.set(key, [entry])
  }

  return (
    <div className="overflow-hidden rounded-xl border border-border bg-card shadow-raised">
      <div className="grid grid-cols-7 border-b border-border bg-white/[0.02]">
        {weekdayLabels.map((label) => (
          <div key={label} className="eyebrow py-2.5 text-center text-[10.5px]">
            {label}
          </div>
        ))}
      </div>
      <div className="grid grid-cols-7">
        {cells.map((day, index) => {
          const edges = 'border-r border-b border-border [&:nth-child(7n)]:border-r-0 [&:nth-last-child(-n+7)]:border-b-0'
          if (day === null) return <div key={`empty-${index}`} className={cn('min-h-28 bg-black/10', edges)} />
          const key = dayKey(year, monthIndex, day)
          const dayEntries = byDay.get(key) ?? []
          const selected = key === selectedDay
          const isToday = key === today
          return (
            <button
              key={key}
              type="button"
              onClick={() => onSelectDay(key)}
              aria-label={`${new Date(year, monthIndex, day).toLocaleDateString(undefined, { dateStyle: 'full' })}, ${dayEntries.length} ${dayEntries.length === 1 ? 'release' : 'releases'}`}
              aria-pressed={selected}
              className={cn(
                'flex min-h-28 min-w-0 flex-col items-stretch gap-1 p-1.5 text-left transition-colors outline-none hover:bg-white/[0.04] focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-inset',
                edges,
                selected && 'bg-section/10 ring-1 ring-section/50 ring-inset',
              )}
            >
              <span
                className={cn(
                  'mb-0.5 grid size-6 place-items-center rounded-full text-xs font-semibold tabular-nums',
                  isToday ? 'bg-section text-background' : 'text-muted-foreground',
                )}
              >
                {day}
              </span>
              {dayEntries.slice(0, visiblePills).map((entry) => (
                <span key={entry.id} className="flex min-w-0 items-center gap-1.5 rounded-md bg-white/[0.05] px-1.5 py-[3px] text-[11px] leading-tight">
                  <span className={cn('size-1.5 shrink-0 rounded-full', mediaStyles[entry.mediaType].dot)} aria-hidden="true" />
                  <span className="truncate">{entry.title}</span>
                  <span className="sr-only">{mediaTypeLabel(entry.mediaType)}</span>
                </span>
              ))}
              {dayEntries.length > visiblePills && (
                <span className="px-1.5 text-[11px] font-medium text-muted-foreground">+{dayEntries.length - visiblePills} more</span>
              )}
            </button>
          )
        })}
      </div>
    </div>
  )
}
