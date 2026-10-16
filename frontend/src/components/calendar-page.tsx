import { useCallback, useEffect, useMemo, useState } from 'react'
import { CalendarDays, CalendarX2, ChevronLeft, ChevronRight, Download, ExternalLink, RefreshCw } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout, EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Card } from '@/components/ui/card'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader, SectionHeader, Toolbar } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { MediaBadge } from '@/components/requests-shared'
import { libraryHref, mediaStyles, posterAspect } from '@/components/requests-media'
import { CalendarMonth } from '@/components/calendar-month'
import { errorMessage } from '@/lib/api'
import {
  discoveryApi,
  formatDay,
  isoDay,
  mediaTypeLabel,
  type CalendarEntry,
  type CalendarView,
  type MediaType,
} from '@/lib/discovery-api'
import { cn } from 'cn'

type ViewMode = 'month' | 'list' | 'upcoming'

const viewOptions: { value: ViewMode; label: string }[] = [
  { value: 'month', label: 'Month' },
  { value: 'list', label: 'List' },
  { value: 'upcoming', label: 'Upcoming' },
]

const allTypes: MediaType[] = ['movie', 'tv', 'music']

const presets = [
  { value: '30', label: 'Next 30 days' },
  { value: '90', label: 'Next 90 days' },
  { value: '180', label: 'Next 180 days' },
  { value: '365', label: 'Next year' },
]

const entryStatuses: Record<string, { label: string; variant: 'success' | 'info' | 'warning' | 'destructive' | 'neutral' }> = {
  available: { label: 'In library', variant: 'success' },
  'cutoff-unmet': { label: 'In library', variant: 'success' },
  downloading: { label: 'Downloading', variant: 'info' },
  importing: { label: 'Importing', variant: 'info' },
  wanted: { label: 'Missing', variant: 'warning' },
  missing: { label: 'Missing', variant: 'warning' },
  failed: { label: 'Failed', variant: 'destructive' },
  'import-failed': { label: 'Import failed', variant: 'destructive' },
  unmonitored: { label: 'Not monitored', variant: 'neutral' },
}

function plural(count: number, one: string, many: string) {
  return `${count} ${count === 1 ? one : many}`
}

function daysFromNow(days: number) {
  const end = new Date()
  end.setDate(end.getDate() + days)
  return isoDay(end)
}

function groupByDay(entries: CalendarEntry[]) {
  const groups: { date: string; entries: CalendarEntry[] }[] = []
  for (const entry of entries) {
    const date = entry.date.slice(0, 10)
    const last = groups[groups.length - 1]
    if (last && last.date === date) last.entries.push(entry)
    else groups.push({ date, entries: [entry] })
  }
  return groups
}

export function CalendarPage() {
  const today = useMemo(() => isoDay(new Date()), [])
  const [view, setView] = useState<ViewMode>('upcoming')
  const [types, setTypes] = useState<MediaType[]>(['movie', 'tv'])
  const [from, setFrom] = useState(today)
  const [to, setTo] = useState(() => daysFromNow(90))
  const [preset, setPreset] = useState('90')
  const [month, setMonth] = useState(() => {
    const now = new Date()
    return new Date(now.getFullYear(), now.getMonth(), 1)
  })
  const [data, setData] = useState<CalendarView | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState('')
  const [selectedDay, setSelectedDay] = useState(today)

  const monthRange = useMemo(() => {
    const start = new Date(month.getFullYear(), month.getMonth(), 1)
    const end = new Date(month.getFullYear(), month.getMonth() + 1, 0)
    return { from: isoDay(start), to: isoDay(end) }
  }, [month])

  const query = useMemo(() => {
    const range = view === 'month' ? monthRange : { from, to }
    return { ...range, types }
  }, [view, monthRange, from, to, types])

  const reload = useCallback(async () => {
    setRefreshing(true)
    try {
      const loaded = await discoveryApi.calendar(query)
      setData(loaded)
      setError('')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setLoading(false)
      setRefreshing(false)
    }
  }, [query])

  useEffect(() => {
    const controller = new AbortController()
    discoveryApi
      .calendar(query, controller.signal)
      .then((loaded) => {
        setData(loaded)
        setError('')
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [query])

  const sources = useMemo(() => data?.sources ?? [], [data])
  const entries = useMemo(() => data?.entries ?? [], [data])
  const selectedEntries = entries.filter((entry) => entry.date.slice(0, 10) === selectedDay)
  const unavailable = sources.filter((source) => !source.available)

  const days = useMemo(() => groupByDay(entries), [entries])
  const grouped = view === 'upcoming' ? days.slice(0, 20) : days

  function toggleType(type: MediaType) {
    setTypes((current) => (current.includes(type) ? current.filter((value) => value !== type) : [...current, type]))
  }

  function selectMonth(value: Date) {
    setMonth(value)
    setSelectedDay(isoDay(value))
  }

  function applyPreset(value: string) {
    setPreset(value)
    setFrom(today)
    setTo(daysFromNow(Number(value)))
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Discover"
        icon={CalendarDays}
        title="Calendar"
        description="Release dates for your whole catalog: movies, TV, and music from every configured source."
        actions={
          <>
            <Button variant="ghost" size="sm" onClick={() => void reload()} disabled={refreshing}>
              {refreshing ? <Spinner className="text-current" /> : <RefreshCw data-icon="inline-start" />}
              Refresh
            </Button>
            <Button asChild size="sm" variant="outline">
              <a href={discoveryApi.calendarIcsUrl(query)}>
                <Download data-icon="inline-start" />
                Subscribe (.ics)
              </a>
            </Button>
          </>
        }
      />

      <div className="space-y-3">
        <Toolbar className="justify-between gap-x-4 gap-y-3">
          <Segmented label="Calendar view" options={viewOptions} value={view} onChange={setView} />
          <div role="group" aria-label="Media types" className="flex flex-wrap items-center gap-2">
            {allTypes.map((type) => {
              const source = sources.find((item) => item.mediaType === type)
              const available = source ? source.available : type !== 'music'
              const active = types.includes(type)
              const { icon: Icon, chip } = mediaStyles[type]
              return (
                <button
                  key={type}
                  type="button"
                  aria-pressed={active}
                  disabled={!available}
                  title={available ? undefined : `${mediaTypeLabel(type)} is not configured on this server.`}
                  onClick={() => toggleType(type)}
                  className={cn(
                    'inline-flex h-8 items-center gap-1.5 rounded-full border px-3 text-[13px] font-semibold transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:cursor-not-allowed disabled:border-dashed disabled:opacity-45',
                    active ? chip : 'border-border text-muted-foreground hover:bg-white/[0.04] hover:text-foreground',
                  )}
                >
                  <Icon aria-hidden="true" className="size-3.5" />
                  {mediaTypeLabel(type)}
                  {!available && <span className="sr-only"> (not configured)</span>}
                </button>
              )
            })}
          </div>
        </Toolbar>

        <Toolbar className="items-end gap-x-3 gap-y-2.5">
          {view === 'month' ? (
            <div className="flex items-center gap-1.5">
              <Button variant="outline" size="icon-sm" aria-label="Previous month" onClick={() => selectMonth(new Date(month.getFullYear(), month.getMonth() - 1, 1))}>
                <ChevronLeft />
              </Button>
              <h2 aria-live="polite" className="min-w-36 text-center font-heading text-[15px] font-semibold">
                {month.toLocaleDateString(undefined, { month: 'long', year: 'numeric' })}
              </h2>
              <Button variant="outline" size="icon-sm" aria-label="Next month" onClick={() => selectMonth(new Date(month.getFullYear(), month.getMonth() + 1, 1))}>
                <ChevronRight />
              </Button>
              <Button variant="ghost" size="sm" onClick={() => selectMonth(new Date())}>
                Today
              </Button>
            </div>
          ) : (
            <div className="grid w-full grid-cols-2 items-end gap-2 sm:flex sm:w-auto">
              <Field label="From" className="sm:w-40">
                <Input type="date" value={from} max={to} onChange={(event) => { setFrom(event.target.value); setPreset('custom') }} />
              </Field>
              <Field label="To" className="sm:w-40">
                <Input type="date" value={to} min={from} onChange={(event) => { setTo(event.target.value); setPreset('custom') }} />
              </Field>
              <Select aria-label="Range preset" value={preset} onChange={(event) => applyPreset(event.target.value)} className="pointer-coarse:h-11 col-span-2 sm:w-44">
                {preset === 'custom' && <option value="custom" disabled>Custom range</option>}
                {presets.map((option) => (
                  <option key={option.value} value={option.value}>
                    {option.label}
                  </option>
                ))}
              </Select>
            </div>
          )}
          {data && (
            <p className="pb-2 text-xs text-muted-foreground tabular-nums sm:ml-auto">
              {plural(entries.length, 'release', 'releases')} · {formatDay(data.from)} → {formatDay(data.to)}
            </p>
          )}
        </Toolbar>
      </div>

      {error && <ErrorNote onRetry={() => void reload()}>{error}</ErrorNote>}
      {unavailable.length > 0 && (
        <Callout tone="info">
          {unavailable.map((source) => `${mediaTypeLabel(source.mediaType)} is not configured on this server, so its calendar is empty.`).join(' ')}
        </Callout>
      )}

      {loading && entries.length === 0 && <AgendaSkeleton />}

      {!loading && entries.length === 0 && view !== 'month' && (
        <EmptyState
          icon={CalendarX2}
          title="No releases in this range"
          description="Widen the dates or turn on another media type."
        />
      )}

      {view === 'month' && !loading && (
        <>
          <div className="hidden space-y-5 sm:block">
            <CalendarMonth month={month} entries={entries} selectedDay={selectedDay} onSelectDay={setSelectedDay} today={today} />
            <section className="space-y-3">
              <SectionHeader
                title={formatDay(selectedDay)}
                description={selectedEntries.length > 0 ? plural(selectedEntries.length, 'release', 'releases') : undefined}
              />
              {selectedEntries.length === 0 ? (
                <EmptyState compact icon={CalendarX2} title="Nothing scheduled for this day" />
              ) : (
                <Card className="gap-0 py-0">
                  <ul className="divide-y divide-border">
                    {selectedEntries.map((entry) => (
                      <EntryRow key={entry.id} entry={entry} />
                    ))}
                  </ul>
                </Card>
              )}
            </section>
          </div>
          <div className="sm:hidden">
            {entries.length === 0 ? (
              <EmptyState compact icon={CalendarX2} title="Nothing scheduled this month" description="Try another month or turn on another media type." />
            ) : (
              <Agenda groups={days} today={today} />
            )}
          </div>
        </>
      )}

      {view !== 'month' && grouped.length > 0 && (
        <>
          <Agenda groups={grouped} today={today} />
          {view === 'upcoming' && grouped.length < days.length && (
            <p className="text-xs text-muted-foreground">Showing the next 20 release days. Use List or a date range for more.</p>
          )}
        </>
      )}
    </div>
  )
}

function Agenda({ groups, today }: { groups: { date: string; entries: CalendarEntry[] }[]; today: string }) {
  const tomorrow = daysFromNow(1)
  return (
    <div className="space-y-2">
      {groups.map((group) => (
        <section key={group.date} aria-label={formatDay(group.date)}>
          <h2 className="sticky top-14 z-10 -mx-1 flex items-center gap-2.5 bg-background/85 px-1 py-2 text-[13px] font-semibold backdrop-blur-md">
            {formatDay(group.date)}
            {(group.date === today || group.date === tomorrow) && (
              <Badge variant={group.date === today ? 'default' : 'neutral'}>{group.date === today ? 'Today' : 'Tomorrow'}</Badge>
            )}
            <span className="text-xs font-normal text-muted-foreground tabular-nums">{plural(group.entries.length, 'release', 'releases')}</span>
          </h2>
          <Card className="gap-0 py-0">
            <ul className="divide-y divide-border">
              {group.entries.map((entry) => (
                <EntryRow key={entry.id} entry={entry} />
              ))}
            </ul>
          </Card>
        </section>
      ))}
    </div>
  )
}

function EntryRow({ entry }: { entry: CalendarEntry }) {
  const href = libraryHref(entry.mediaType, entry.libraryId)
  const code = entry.mediaType === 'tv' && entry.episode ? `S${String(entry.season ?? 0).padStart(2, '0')}E${String(entry.episode).padStart(2, '0')}` : ''
  // Movie subtitles repeat the status badge, and episode subtitles lead with the code shown separately.
  const detail =
    entry.mediaType === 'tv'
      ? entry.subtitle.replace(/^S\d+E\d+\s*/, '')
      : entry.mediaType === 'music'
        ? [entry.artist, entry.subtitle].filter(Boolean).join(' · ')
        : ''
  const status = entryStatuses[entry.status]
  return (
    <li className="flex items-center gap-3.5 px-4 py-3">
      <Poster
        src={entry.poster}
        title={entry.title}
        kind={entry.mediaType}
        className={cn('w-10 shrink-0 rounded-md ring-1 ring-white/[0.08]', posterAspect(entry.mediaType))}
      />
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="truncate text-sm font-semibold">
          {entry.title}
          {entry.year > 0 && <span className="ml-2 font-normal text-muted-foreground tabular-nums">{entry.year}</span>}
        </p>
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
          <MediaBadge type={entry.mediaType} />
          {code && <span className="font-mono text-foreground/80">{code}</span>}
          {detail && <span className="min-w-0 truncate">{detail}</span>}
          {status && <Badge variant={status.variant}>{status.label}</Badge>}
        </p>
      </div>
      {href && (
        <Button asChild size="sm" variant="ghost" className="shrink-0 max-sm:size-8 max-sm:px-0">
          <a href={href} aria-label={`Open ${entry.title} in the library`}>
            <ExternalLink data-icon="inline-start" />
            <span className="max-sm:sr-only">Library</span>
          </a>
        </Button>
      )}
    </li>
  )
}

function AgendaSkeleton() {
  return (
    <div className="space-y-2" aria-busy="true">
      <p role="status" className="sr-only">Loading the calendar…</p>
      <Skeleton className="h-4 w-40" />
      <Card className="gap-0 py-0">
        <ul className="divide-y divide-border">
          {[0, 1, 2].map((row) => (
            <li key={row} className="flex items-center gap-3.5 px-4 py-3">
              <Skeleton className="aspect-[2/3] w-10 shrink-0 rounded-md" />
              <div className="flex-1 space-y-2">
                <Skeleton className="h-4 w-56 max-w-full" />
                <Skeleton className="h-3 w-36 max-w-full" />
              </div>
            </li>
          ))}
        </ul>
      </Card>
    </div>
  )
}
