import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { ArrowRightIcon, ChevronLeftIcon, ChevronRightIcon, InfoIcon, PlayIcon } from 'lucide-react'
import { bestFile, movieStatus } from '@/components/movies-model'
import { OpenInJellyfin } from '@/components/open-in-jellyfin'
import { seriesStates, seriesStateKey } from '@/components/tv-shared'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { PosterCard } from '@/components/ui/media'
import { SectionHeader } from '@/components/ui/page'
import { thumbnailSrc } from '@/components/ui/poster'
import type { Status } from '@/components/ui/status'
import { discoveryApi, useLive, type CalendarEntry, type CalendarView } from '@/lib/discovery-api'
import type { JellyfinItem, JellyfinRows, Movie, Title } from '@/lib/movies-api'
import { itemLink } from '@/lib/navigation'
import type { Series } from '@/lib/tv-api'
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
          meta={
            <>
              <span className={cn('shrink-0', dayKey(entry.date) === 'Today' && 'text-signal')}>{dayKey(entry.date)}</span>
              <span aria-hidden="true">·</span>
              <span className="truncate">{upcomingDetail(entry)}</span>
            </>
          }
          onOpen={() => open(upcomingHref(entry))}
        />
      ))}
    </Rail>
  )
}

type Recent = { id: string; kind: 'movie' | 'tv'; title: string; meta: ReactNode; poster: string; addedAt: string; status: Status; owned: boolean }

export function RecentlyAdded({ movies, series, limit = 16 }: { movies: Live<Movie[]>; series: Live<Series[]>; limit?: number }) {
  const recent: Recent[] = [
    ...(movies.data ?? []).map((movie) => ({ id: movie.id, kind: 'movie' as const, title: movie.metadata.title, meta: movie.metadata.year > 0 && <span className="figures">{movie.metadata.year}</span>, poster: movie.metadata.poster, addedAt: movie.addedAt, status: movieStatus(movie), owned: bestFile(movie) !== null })),
    ...(series.data ?? []).map((show) => {
      const key = seriesStateKey(show)
      return { id: show.id, kind: 'tv' as const, title: show.metadata.title, meta: <span className="figures">{show.total ? `${show.downloaded} of ${show.total} episodes` : 'Series'}</span>, poster: show.metadata.poster, addedAt: show.addedAt, status: seriesStates[key], owned: key === 'current' && show.downloaded > 0 }
    }),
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
    <Rail title="Recently added" count={recent.length} action={<SeeAll href={recent.length > 0 && recent.every((item) => item.kind === 'tv') ? '#tv-shows' : '#movies'}>Library</SeeAll>}>
      {!loaded && <RailSkeleton className={libraryCard} />}
      {loaded && recent.map((item) => (
        <PosterCard
          key={`${item.kind}-${item.id}`}
          className={libraryCard}
          title={item.title}
          poster={item.poster}
          kind={item.kind}
          status={item.status}
          owned={item.owned}
          meta={item.meta}
          onOpen={() => open(itemLink(item.kind === 'movie' ? 'movies' : 'tv-shows', item.id))}
        />
      ))}
    </Rail>
  )
}

export type Feature = { kind: 'movie' | 'tv'; id: string; metadata: Title; owned: boolean }

// One library title in the title page's hero style; TMDB artwork replaces the blurred poster once it arrives.
export function HomeHero({ feature }: { feature: Feature }) {
  const { kind, id, metadata } = feature
  const title = metadata.title || 'Untitled'
  const extras = useLive(`title-${kind}-${metadata.imdbId}`, (signal) => discoveryApi.title(kind, metadata.imdbId, signal))
  const view = extras.stale ? null : extras.data
  const facts = [metadata.year > 0 && String(metadata.year), ...(metadata.genres ?? []).filter(Boolean).slice(0, 2)].filter(Boolean)
  return (
    <section aria-label={`Featured: ${title}`} className="relative isolate -mx-4 overflow-hidden bg-black max-sm:h-[min(56svh,440px)] sm:mx-0 sm:aspect-[2/1] sm:max-h-[60svh] sm:rounded-2xl lg:aspect-[3/1]">
      {view?.backdrop ? (
        <img src={view.backdrop} alt="" className="absolute inset-0 -z-10 size-full object-cover object-top" />
      ) : (
        metadata.poster && <img src={thumbnailSrc(metadata.poster, 48) ?? undefined} alt="" className="absolute inset-0 -z-10 size-full scale-110 object-cover opacity-50 blur-3xl" />
      )}
      <div aria-hidden="true" className="absolute inset-0 -z-10 bg-gradient-to-t from-black via-black/30 to-black/20 sm:bg-gradient-to-r sm:from-black/85 sm:via-black/35 sm:to-transparent" />
      <div aria-hidden="true" className="absolute inset-x-0 bottom-0 -z-10 h-1/3 bg-gradient-to-t from-black/80 to-transparent" />
      <div className="absolute inset-x-0 bottom-0 flex flex-col gap-3 p-4 sm:max-w-[min(40rem,70%)] sm:p-8">
        <p className="eyebrow text-foreground/70">{feature.owned ? 'New in your library' : 'Recently added'}</p>
        <h2 className="font-display text-[28px] leading-tight sm:text-[40px]">
          {view?.logo ? (
            <>
              <img src={view.logo} alt="" className="max-h-20 max-w-[min(22rem,80%)] object-contain object-left drop-shadow-[0_2px_12px_rgb(0_0_0/60%)] sm:max-h-28" />
              <span className="sr-only">{title}</span>
            </>
          ) : (
            title
          )}
        </h2>
        {facts.length > 0 && <p className="figures flex flex-wrap gap-x-3 text-[13.5px] text-foreground/75">{facts.map((fact) => <span key={fact as string}>{fact}</span>)}</p>}
        {metadata.plot && <p className="line-clamp-2 max-w-xl text-[14px] leading-relaxed text-foreground/85 max-sm:hidden">{metadata.plot}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Button asChild>
            <a href={itemLink(kind === 'movie' ? 'movies' : 'tv-shows', id)}>
              <InfoIcon data-icon="inline-start" />
              Details
            </a>
          </Button>
          <OpenInJellyfin kind={kind} id={id} />
        </div>
      </div>
    </section>
  )
}

const episodeCode = (item: JellyfinItem) => (item.season !== undefined && item.episode !== undefined ? `S${String(item.season).padStart(2, '0')}E${String(item.episode).padStart(2, '0')}` : '')

// Continue watching and Next up from the person's linked Jellyfin user; matched cards open the library title and show its state.
export function JellyfinHome({ live, movies, series }: { live: Live<JellyfinRows>; movies: Movie[]; series: Series[] }) {
  if (!live.data) return null
  const state = (item: JellyfinItem): { status?: Status; owned: boolean } => {
    const movie = item.mediaType === 'movie' ? movies.find((entry) => entry.id === item.libraryId) : undefined
    const show = item.mediaType === 'tv' ? series.find((entry) => entry.id === item.libraryId) : undefined
    if (movie) return { status: movieStatus(movie), owned: bestFile(movie) !== null }
    if (show) return { status: seriesStates[seriesStateKey(show)], owned: seriesStateKey(show) === 'current' && show.downloaded > 0 }
    return { owned: false }
  }
  const row = (title: string, items: JellyfinItem[], resume: boolean) =>
    items.length > 0 && (
      <Rail title={title} count={items.length}>
        {items.map((item) => {
          const left = item.minutesLeft ? `${item.minutesLeft} min left` : ''
          const meta = item.mediaType === 'tv' ? [episodeCode(item), resume ? left : item.episodeTitle].filter(Boolean).join(' · ') : left || (item.year ? String(item.year) : '')
          return (
            <PosterCard
              key={item.id}
              className={libraryCard}
              title={item.title}
              poster={item.image}
              kind={item.mediaType}
              {...state(item)}
              meta={<span className="figures truncate">{meta}</span>}
              progress={resume && item.progress ? { value: item.progress, label: `${item.title}: ${Math.round(item.progress)}% watched` } : undefined}
              footer={
                <Button asChild size="xs" variant="outline">
                  <a href={item.url} target="_blank" rel="noreferrer" aria-label={`Play ${[item.title, episodeCode(item)].filter(Boolean).join(' ')} in Jellyfin`}>
                    <PlayIcon data-icon="inline-start" />
                    Play in Jellyfin
                  </a>
                </Button>
              }
              onOpen={() => (item.libraryId ? open(itemLink(item.mediaType === 'movie' ? 'movies' : 'tv-shows', item.libraryId)) : window.open(item.url, '_blank', 'noopener'))}
            />
          )
        })}
      </Rail>
    )
  return (
    <>
      {live.data.error && <p className="text-[13px] text-muted-foreground">Jellyfin rows are unavailable: {live.data.error}</p>}
      {row('Continue watching', live.data.continueWatching ?? [], true)}
      {row('Next up', live.data.nextUp ?? [], false)}
    </>
  )
}
