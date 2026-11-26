import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { ArrowRightIcon, ChevronLeftIcon, ChevronRightIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { PosterCard } from '@/components/ui/media'
import { SectionHeader } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { isoDay, type CalendarEntry, type CalendarView } from '@/lib/discovery-api'
import type { Movie } from '@/lib/movies-api'
import { itemLink } from '@/lib/navigation'
import type { Series } from '@/lib/tv-api'
import { cn } from 'cn'

export type Live<T> = { data: T | null; error: string; loading: boolean; retry: () => void }

export const railCard = 'w-[124px] shrink-0 snap-start sm:w-[148px]'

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
export function Rail({ title, action, count, children }: { title: string; action?: ReactNode; count: number; children: ReactNode }) {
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
        className="items-center"
        action={
          <>
            {(edges.start || edges.end) && (
              <div className="hidden items-center sm:flex">
                <Button variant="ghost" size="icon-sm" aria-label={`Scroll ${title} back`} disabled={!edges.start} onClick={() => page(-1)}>
                  <ChevronLeftIcon />
                </Button>
                <Button variant="ghost" size="icon-sm" aria-label={`Scroll ${title} forward`} disabled={!edges.end} onClick={() => page(1)}>
                  <ChevronRightIcon />
                </Button>
              </div>
            )}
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

export function RailSkeleton({ count = 8 }: { count?: number }) {
  return Array.from({ length: count }, (_, index) => (
    <div key={index} className={railCard} aria-hidden="true">
      <Skeleton className="aspect-[2/3] w-full rounded-lg" />
      <Skeleton className="mt-2.5 h-3 w-3/4" />
      <Skeleton className="mt-1.5 h-2.5 w-1/2" />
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
  return entry.subtitle || 'Movie'
}

// Compact agenda of the next two weeks, grouped by day.
export function ComingUp({ live, limit = 8 }: { live: Live<CalendarView>; limit?: number }) {
  const entries = (live.data?.entries ?? []).slice(0, limit)
  const days = entries.reduce<{ day: string; items: CalendarEntry[] }[]>((all, entry) => {
    const day = dayKey(entry.date)
    const last = all.at(-1)
    if (last?.day === day) last.items.push(entry)
    else all.push({ day, items: [entry] })
    return all
  }, [])

  return (
    <section aria-label="Coming up" className="flex flex-col gap-3">
      <SectionHeader title="Coming up" className="items-center" action={<SeeAll href="#calendar">Calendar</SeeAll>} />
      {live.error && !live.data ? (
        <ErrorNote onRetry={live.retry}>{live.error}</ErrorNote>
      ) : live.loading ? (
        <div aria-busy="true" className="flex flex-col gap-1">
          {Array.from({ length: 4 }, (_, index) => (
            <div key={index} className="flex items-center gap-3 py-1.5">
              <Skeleton className="h-12 w-8 rounded-[4px]" />
              <div className="flex-1 space-y-2">
                <Skeleton className="h-3 w-2/3" />
                <Skeleton className="h-2.5 w-1/2" />
              </div>
            </div>
          ))}
        </div>
      ) : entries.length === 0 ? (
        <p className="text-[13.5px] text-muted-foreground">Nothing scheduled in the next two weeks.</p>
      ) : (
        <div className="flex flex-col gap-4">
          {days.map(({ day, items }) => (
            <div key={day}>
              <h3 className={cn('pb-1 text-xs font-medium', day === 'Today' ? 'text-signal' : 'text-muted-foreground')}>{day}</h3>
              <ul className="-mx-2">
                {items.map((entry) => (
                  <li key={entry.id}>
                    <a href={upcomingHref(entry)} className="flex items-center gap-3 rounded-lg px-2 py-1.5 outline-none transition-colors duration-150 hover:bg-foreground/[0.04] focus-visible:ring-2 focus-visible:ring-ring active:bg-foreground/[0.07]">
                      <Poster src={entry.poster} title={entry.title} kind={entry.mediaType} className={cn('w-8 shrink-0 rounded-[4px]', entry.mediaType === 'music' ? 'aspect-square' : 'aspect-[2/3]')} />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-[13.5px] font-medium">{entry.title}</span>
                        <span className="block truncate text-[12.5px] text-muted-foreground">{upcomingDetail(entry)}</span>
                      </span>
                    </a>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}

const today = () => isoDay(new Date())

// Status words from docs/DESIGN.md; downloaded and unmonitored titles carry no badge.
function movieBadge(movie: Movie) {
  if (movie.status === 'downloading') return <Badge variant="warning">Downloading</Badge>
  if (movie.status === 'importing') return <Badge variant="warning">Importing</Badge>
  if (movie.status === 'failed' || movie.status === 'import-failed') return <Badge variant="destructive">Failed</Badge>
  if (movie.status === 'wanted') return <Badge variant="warning">Missing</Badge>
  if (movie.status === 'missing' && movie.metadata.released > today()) return <Badge variant="neutral" className="text-foreground">Coming soon</Badge>
  return undefined
}

type Recent = { id: string; kind: 'movie' | 'tv'; title: string; meta: string; poster: string; addedAt: string; badge?: ReactNode }

export function RecentlyAdded({ movies, series, limit = 16 }: { movies: Live<Movie[]>; series: Live<Series[]>; limit?: number }) {
  const recent: Recent[] = [
    ...(movies.data ?? []).map((movie) => ({ id: movie.id, kind: 'movie' as const, title: movie.metadata.title, meta: `Movie${movie.metadata.year ? ` · ${movie.metadata.year}` : ''}`, poster: movie.metadata.poster, addedAt: movie.addedAt, badge: movieBadge(movie) })),
    ...(series.data ?? []).map((show) => ({ id: show.id, kind: 'tv' as const, title: show.metadata.title, meta: show.total ? `${show.downloaded} of ${show.total} episodes` : 'Series', poster: show.metadata.poster, addedAt: show.addedAt })),
  ]
    .sort((left, right) => Date.parse(right.addedAt) - Date.parse(left.addedAt))
    .slice(0, limit)
  const loaded = movies.data !== null && series.data !== null
  const failed = !loaded && (movies.error || series.error)

  if (failed) {
    return (
      <section aria-label="Recently added" className="flex flex-col gap-3">
        <SectionHeader title="Recently added" />
        <ErrorNote onRetry={() => [movies, series].forEach((live) => live.error && live.retry())}>{failed}</ErrorNote>
      </section>
    )
  }
  if (loaded && recent.length === 0) return null
  return (
    <Rail title="Recently added" count={recent.length} action={<SeeAll href="#movies">Library</SeeAll>}>
      {!loaded && <RailSkeleton />}
      {loaded && recent.map((item) => (
        <PosterCard
          key={`${item.kind}-${item.id}`}
          className={railCard}
          title={item.title}
          poster={item.poster}
          kind={item.kind}
          badge={item.badge}
          meta={item.meta}
          onOpen={() => open(itemLink(item.kind === 'movie' ? 'movies' : 'tv-shows', item.id))}
        />
      ))}
    </Rail>
  )
}
