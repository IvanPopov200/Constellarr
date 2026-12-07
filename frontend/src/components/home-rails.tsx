import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { ArrowRightIcon, ChevronLeftIcon, ChevronRightIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { PosterCard } from '@/components/ui/media'
import { SectionHeader } from '@/components/ui/page'
import { calendarReleaseLabel, type CalendarEntry, type CalendarView } from '@/lib/discovery-api'
import { itemLink } from '@/lib/navigation'
import { cn } from 'cn'

export type Live<T> = { data: T | null; error: string; loading: boolean; retry: () => void }

export const railCard = 'w-[124px] shrink-0 snap-start sm:w-[148px]'
// Home rails use the library grid's card sizes.
export const libraryCard = 'w-[140px] shrink-0 snap-start sm:w-[180px]'

function open(href: string) {
  window.location.hash = href
}

export function SeeAll({ href, children }: { href: string; children: ReactNode }) {
  return (
    <Button asChild variant="ghost" size="sm" className="-mr-3">
      <a href={href}>
        {children}
        <ArrowRightIcon data-icon="inline-end" />
      </a>
    </Button>
  )
}

// Horizontally scrolling row of posters with snap points and paging arrows on wide screens.
export function Rail({ title, description, action, count, children }: { title: string; description?: ReactNode; action?: ReactNode; count: number; children: ReactNode }) {
  const scroller = useRef<HTMLDivElement>(null)
  const [edges, setEdges] = useState({ start: false, end: false })

  useEffect(() => {
    const node = scroller.current
    if (!node) return
    const measure = () => setEdges({ start: node.scrollLeft > 4, end: node.scrollLeft + node.clientWidth < node.scrollWidth - 4 })
    // The observer reports once on attach, which takes the first measurement.
    const observer = new ResizeObserver(measure)
    observer.observe(node)
    node.addEventListener('scroll', measure, { passive: true })
    return () => {
      observer.disconnect()
      node.removeEventListener('scroll', measure)
    }
  }, [count])

  const page = (direction: number) => {
    const node = scroller.current
    if (!node) return
    const smooth = !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    node.scrollBy({ left: direction * node.clientWidth * 0.8, behavior: smooth ? 'smooth' : 'auto' })
  }

  return (
    <section aria-label={title} className="flex flex-col gap-3">
      <SectionHeader
        title={title}
        description={description}
        className="items-center"
        action={
          <>
            {/* The arrows keep their space while hidden so the header height never shifts the page. */}
            <div className={cn('hidden items-center sm:flex', !edges.start && !edges.end && 'invisible')}>
              <Button variant="ghost" size="icon-sm" aria-label={`Scroll ${title} back`} disabled={!edges.start} onClick={() => page(-1)}>
                <ChevronLeftIcon />
              </Button>
              <Button variant="ghost" size="icon-sm" aria-label={`Scroll ${title} forward`} disabled={!edges.end} onClick={() => page(1)}>
                <ChevronRightIcon />
              </Button>
            </div>
            {action}
          </>
        }
      />
      {/* Padding inside the scroller leaves room for the poster hover lift and focus ring. */}
      <div ref={scroller} className="scrollbar-none -mx-4 -my-2 flex snap-x snap-mandatory scroll-px-4 gap-3 overflow-x-auto px-4 py-2 sm:-mx-2 sm:scroll-px-2 sm:gap-4 sm:px-2">
        {children}
      </div>
    </section>
  )
}

export function RailSkeleton({ count = 8, className = railCard }: { count?: number; className?: string }) {
  return Array.from({ length: count }, (_, index) => (
    <div key={index} className={className} aria-hidden="true">
      <Skeleton className="aspect-[2/3] w-full rounded-lg" />
      {/* Line boxes match a poster card's title and meta, so cards replace it without moving the page. */}
      <div className="mt-2 flex h-[1.375em] items-center text-[13.5px]"><Skeleton className="h-3 w-3/4" /></div>
      <div className="mt-0.5 flex h-4 items-center"><Skeleton className="h-2.5 w-1/2" /></div>
    </div>
  ))
}

function dayKey(date: string) {
  const day = new Date(`${date.slice(0, 10)}T00:00:00`)
  const today = new Date()
  today.setHours(0, 0, 0, 0)
  const offset = Math.round((day.getTime() - today.getTime()) / 86_400_000)
  if (offset === 0) return 'Today'
  if (offset === 1) return 'Tomorrow'
  return day.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'short' })
}

function upcomingHref(entry: CalendarEntry) {
  // Music entries carry an album id, which the artist-based library page cannot open.
  if (entry.mediaType === 'music' || !entry.libraryId) return '#calendar'
  return itemLink(entry.mediaType === 'movie' ? 'movies' : 'tv-shows', entry.libraryId)
}

function upcomingDetail(entry: CalendarEntry) {
  if (entry.mediaType === 'tv') {
    const code = entry.season !== undefined && entry.episode !== undefined ? `S${String(entry.season).padStart(2, '0')}E${String(entry.episode).padStart(2, '0')}` : ''
    return [code, entry.subtitle.replace(/^S\d+E\d+\s*/, '')].filter(Boolean).join(' · ') || 'Episode'
  }
  if (entry.mediaType === 'music') return entry.artist || entry.subtitle || 'Album'
  return calendarReleaseLabel(entry.release) || entry.subtitle || 'Movie'
}

// The next two weeks as posters, labelled with the day each one arrives.
export function ComingUp({ live, limit = 16 }: { live: Live<CalendarView>; limit?: number }) {
  const entries = (live.data?.entries ?? []).slice(0, limit)
  if (live.error && !live.data) {
    return (
      <section aria-label="Coming up" className="flex flex-col gap-3">
        <SectionHeader title="Coming up" />
        <ErrorNote onRetry={live.retry}>{live.error}</ErrorNote>
      </section>
    )
  }
  if (!live.loading && entries.length === 0) {
    return (
      <section aria-label="Coming up" className="flex flex-col gap-2">
        <SectionHeader title="Coming up" className="items-center" action={<SeeAll href="#calendar">Calendar</SeeAll>} />
        <p className="text-[13.5px] text-muted-foreground">Nothing scheduled in the next two weeks.</p>
      </section>
    )
  }
  return (
    <Rail title="Coming up" count={entries.length} action={<SeeAll href="#calendar">Calendar</SeeAll>}>
      {live.loading && <RailSkeleton className={libraryCard} />}
      {entries.map((entry) => (
        <PosterCard
          key={entry.id}
          className={libraryCard}
          title={entry.title}
          poster={entry.poster}
          kind={entry.mediaType}
          square={entry.mediaType === 'music'}
          meta={<span className={cn('truncate', dayKey(entry.date) === 'Today' && 'text-signal')}>{dayKey(entry.date)}</span>}
          footer={<p className="-mt-1 truncate text-xs text-muted-foreground">{upcomingDetail(entry)}</p>}
          onOpen={() => open(upcomingHref(entry))}
        />
      ))}
    </Rail>
  )
}
