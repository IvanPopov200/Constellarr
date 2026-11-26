import { useMemo, useState } from 'react'
import { ChevronLeft, ChevronRight, Download } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { MediaKind, Thumb } from '@/components/requests-shared'
import { StatusLabel } from '@/components/ui/status'
import { libraryHref, mediaStyles } from '@/components/requests-media'
import { CalendarMonth } from '@/components/calendar-month'
import { calendarState, discoveryApi, isoDay, useLive, type CalendarEntry, type MediaType } from '@/lib/discovery-api'

type View = 'agenda' | 'month'

const allTypes: MediaType[] = ['movie', 'tv', 'music']

const kindLabels: Record<MediaType, string> = { movie: 'Movies', tv: 'TV', music: 'Music' }

const ranges = [
  { value: '30', label: 'Next 30 days' },
  { value: '90', label: 'Next 90 days' },
  { value: '180', label: 'Next 6 months' },
  { value: '365', label: 'Next year' },
]

function addDays(days: number) {
  const date = new Date()
  date.setDate(date.getDate() + days)
  return isoDay(date)
}

function parseDay(day: string) {
  return new Date(`${day}T00:00:00`)
}

function groupByDay(entries: CalendarEntry[]) {
  const groups: { date: string; entries: CalendarEntry[] }[] = []
  for (const entry of entries) {
    const date = entry.date.slice(0, 10)
    const last = groups[groups.length - 1]
    if (last?.date === date) last.entries.push(entry)
    else groups.push({ date, entries: [entry] })
  }
  return groups
}

export function CalendarPage() {
  // Recomputed every render, and the minute poll re-renders, so Today stays right past midnight.
  const today = isoDay(new Date())
  const [view, setView] = useState<View>('agenda')
  const [types, setTypes] = useState<MediaType[]>(allTypes)
  const [span, setSpan] = useState('90')
  const [month, setMonth] = useState(() => today.slice(0, 7))
  const [selectedDay, setSelectedDay] = useState(today)

  const [year, monthNumber] = month.split('-').map(Number)
  const query =
    view === 'month'
      ? { from: `${month}-01`, to: isoDay(new Date(year, monthNumber, 0)), types }
      : { from: today, to: addDays(Number(span)), types }
  const { data, error, loading, stale, reload } = useLive(JSON.stringify(query), (signal) => discoveryApi.calendar(query, signal), 60_000)

  // Filtered here too: chips respond before the refetch lands, and the API reads no types as every type.
  const entries = useMemo(() => (data?.entries ?? []).filter((entry) => types.includes(entry.mediaType)), [data, types])
  const groups = useMemo(() => groupByDay(entries), [entries])
  const unavailable = new Set((data?.sources ?? []).filter((source) => !source.available).map((source) => source.mediaType))
  const shownTypes = allTypes.filter((type) => !unavailable.has(type))
  const selectedEntries = entries.filter((entry) => entry.date.slice(0, 10) === selectedDay)

  function goToMonth(offset: number) {
    const next = new Date(year, monthNumber - 1 + offset, 1)
    setMonth(isoDay(next).slice(0, 7))
    setSelectedDay(offset === 0 ? today : isoDay(next))
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="Calendar"
        actions={
          <Button asChild variant="ghost" size="sm" className="pointer-coarse:h-11">
            <a href={discoveryApi.calendarIcsUrl(query)} download>
              <Download data-icon="inline-start" />
              Export .ics
            </a>
          </Button>
        }
      />

      <div className="flex flex-wrap items-center gap-3">
        <div className="flex w-full items-center justify-between gap-3 sm:w-auto sm:justify-start">
          <Segmented
            label="Calendar view"
            value={view}
            onChange={setView}
            options={[
              { value: 'agenda', label: 'Agenda' },
              { value: 'month', label: 'Month' },
            ]}
          />
          {view === 'agenda' ? (
            <Select aria-label="Range" value={span} onChange={(event) => setSpan(event.target.value)} className="w-40">
              {ranges.map((range) => (
                <option key={range.value} value={range.value}>
                  {range.label}
                </option>
              ))}
            </Select>
          ) : (
            <div className="flex items-center gap-1">
              <Button variant="outline" size="sm" disabled={month === today.slice(0, 7)} onClick={() => goToMonth(0)} className="mr-1 pointer-coarse:h-11">
                Today
              </Button>
              <Button variant="ghost" size="icon-sm" aria-label="Previous month" onClick={() => goToMonth(-1)} className="pointer-coarse:size-11">
                <ChevronLeft />
              </Button>
              <Button variant="ghost" size="icon-sm" aria-label="Next month" onClick={() => goToMonth(1)} className="pointer-coarse:size-11">
                <ChevronRight />
              </Button>
            </div>
          )}
        </div>
        {shownTypes.length > 1 && (
          <div role="group" aria-label="Media types" className="flex items-center gap-1 sm:ml-auto">
            {shownTypes.map((type) => {
              const active = types.includes(type)
              return (
                <button
                  key={type}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setTypes((current) => (active ? current.filter((value) => value !== type) : [...current, type]))}
                  className={cn(
                    'inline-flex h-8 items-center gap-2 rounded-full px-3 text-[13px] font-medium transition-colors duration-150 outline-none select-none focus-visible:ring-2 focus-visible:ring-ring active:scale-[0.97] motion-reduce:active:scale-100 pointer-coarse:h-11',
                    active ? 'bg-foreground/[0.09] text-foreground hover:bg-foreground/[0.12]' : 'text-faint-foreground hover:text-muted-foreground',
                  )}
                >
                  <span aria-hidden="true" className={cn('size-2 rounded-full transition-opacity', mediaStyles[type].dot, !active && 'opacity-30')} />
                  {kindLabels[type]}
                </button>
              )
            })}
          </div>
        )}
      </div>

      {error && <ErrorNote onRetry={reload}>{error}</ErrorNote>}

      {view === 'month' ? (
        <div className="grid gap-x-8 gap-y-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
          <div className="min-w-0 space-y-3">
            <h2 aria-live="polite" className="text-[20px] font-semibold tracking-[-0.015em]">
              {parseDay(`${month}-01`).toLocaleDateString(undefined, { month: 'long', ...(month.slice(0, 4) !== today.slice(0, 4) && { year: 'numeric' }) })}
            </h2>
            <CalendarMonth month={month} entries={entries} selectedDay={selectedDay} onSelectDay={setSelectedDay} today={today} busy={loading || stale} />
          </div>
          <section aria-live="polite" className="lg:sticky lg:top-20 lg:self-start lg:pt-10">
            <h2 className="text-[14px] font-semibold">
              {parseDay(selectedDay).toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' })}
              {selectedDay === today && <span className="ml-2 font-medium text-muted-foreground">Today</span>}
            </h2>
            {selectedEntries.length > 0 ? (
              <ul className="mt-2 -mx-2">
                {selectedEntries.map((entry) => (
                  <EntryRow key={entry.id} entry={entry} today={today} />
                ))}
              </ul>
            ) : (
              <p className="mt-1 text-[13px] text-muted-foreground">{loading || stale ? 'Loading…' : 'Nothing scheduled.'}</p>
            )}
          </section>
        </div>
      ) : loading ? (
        <AgendaSkeleton />
      ) : groups.length === 0 ? (
        !error && (
          <EmptyState
            title={types.length === 0 ? 'No media types selected' : `Nothing in the ${ranges.find((range) => range.value === span)?.label.toLowerCase()}`}
            description={types.length === 0 ? 'Turn on movies, TV, or music above.' : 'Release dates for monitored movies, episodes, and albums show up here.'}
            action={types.length > 0 && span !== '365' && (
              <Button variant="outline" onClick={() => setSpan('365')}>
                Look a year ahead
              </Button>
            )}
          />
        )
      ) : (
        <Agenda groups={groups} today={today} dimmed={stale} />
      )}
    </div>
  )
}

function Agenda({ groups, today, dimmed }: { groups: { date: string; entries: CalendarEntry[] }[]; today: string; dimmed: boolean }) {
  const tomorrow = addDays(1)
  return (
    <div aria-busy={dimmed} className={cn('transition-opacity duration-200', dimmed && 'opacity-60')}>
      {groups.map((group, index) => {
        const date = parseDay(group.date)
        const newMonth = index === 0 || group.date.slice(0, 7) !== groups[index - 1].date.slice(0, 7)
        const relative = group.date === today ? 'Today' : group.date === tomorrow ? 'Tomorrow' : ''
        return (
          <section key={group.date} aria-label={date.toLocaleDateString(undefined, { dateStyle: 'full' })}>
            {newMonth && (
              <h2 className={cn('pb-2 text-[20px] font-semibold tracking-[-0.015em]', index > 0 && 'pt-8')}>
                {date.toLocaleDateString(undefined, { month: 'long', ...(group.date.slice(0, 4) !== today.slice(0, 4) && { year: 'numeric' }) })}
              </h2>
            )}
            <div className="grid border-t border-border py-2 sm:grid-cols-[5rem_minmax(0,1fr)] sm:py-3">
              <h3 className="sticky top-14 z-10 flex items-baseline gap-2 bg-background py-2 sm:static sm:flex-col sm:gap-0 sm:bg-transparent sm:py-1.5">
                <span className="figures text-[15px] font-semibold sm:text-[22px] sm:leading-none sm:tracking-[-0.02em]">{date.getDate()}</span>
                <span className="text-[13px] text-muted-foreground sm:mt-1 sm:text-[12px]">{date.toLocaleDateString(undefined, { weekday: 'short' })}</span>
                {relative && <span className="text-[12px] font-medium text-foreground">{relative}</span>}
              </h3>
              <ul className="-mx-2">
                {group.entries.map((entry) => (
                  <EntryRow key={entry.id} entry={entry} today={today} />
                ))}
              </ul>
            </div>
          </section>
        )
      })}
    </div>
  )
}

function EntryRow({ entry, today }: { entry: CalendarEntry; today: string }) {
  const href = libraryHref(entry.mediaType, entry.libraryId)
  const code = entry.mediaType === 'tv' && entry.episode ? `S${String(entry.season ?? 0).padStart(2, '0')}E${String(entry.episode).padStart(2, '0')}` : ''
  const detail =
    entry.mediaType === 'tv'
      ? [code, entry.subtitle.replace(/^S\d+E\d+\s*/, '')].filter(Boolean).join(' · ')
      : entry.mediaType === 'music'
        ? [entry.artist, entry.subtitle].filter(Boolean).join(' · ')
        : 'Movie'
  const state = calendarState(entry, today)
  const body = (
    <>
      <Thumb src={entry.poster} title={entry.title} kind={entry.mediaType} className="w-8 rounded-[4px]" />
      <div className="min-w-0 flex-1">
        <p className="truncate text-[14px] font-medium">{entry.title}</p>
        <MediaKind type={entry.mediaType} label={detail} className="figures max-w-full text-[12.5px] text-muted-foreground" />
      </div>
      {state && <StatusLabel state={state} className="shrink-0 text-[12.5px] font-medium" />}
    </>
  )
  const row = 'flex min-h-14 items-center gap-3 rounded-lg px-2 py-1.5'
  return (
    <li>
      {href ? (
        <a
          href={href}
          className={cn(row, 'transition-colors duration-150 outline-none hover:bg-foreground/[0.04] focus-visible:ring-2 focus-visible:ring-ring active:bg-foreground/[0.07]')}
        >
          {body}
        </a>
      ) : (
        <div className={row}>{body}</div>
      )}
    </li>
  )
}

function AgendaSkeleton() {
  return (
    <div role="status" aria-busy="true">
      <span className="sr-only">Loading the calendar</span>
      <Skeleton className="mb-3 h-5 w-28" />
      {[2, 1, 2].map((rows, group) => (
        <div key={group} className="grid border-t border-border py-3 sm:grid-cols-[5rem_minmax(0,1fr)]">
          <Skeleton className="mb-2 h-5 w-8" />
          <div className="space-y-2">
            {Array.from({ length: rows }, (_, row) => (
              <div key={row} className="flex min-h-14 items-center gap-3">
                <Skeleton className="aspect-[2/3] w-8 rounded-[4px]" />
                <div className="flex-1 space-y-1.5">
                  <Skeleton className="h-3.5 w-48 max-w-full" />
                  <Skeleton className="h-3 w-32 max-w-full" />
                </div>
              </div>
            ))}
          </div>
        </div>
      ))}
    </div>
  )
}
