import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import {
  ArrowRightIcon,
  ArrowUpRightIcon,
  CalendarDaysIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  FilmIcon,
  MusicIcon,
  TvIcon,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { PosterCard } from '@/components/ui/media'
import { SectionHeader } from '@/components/ui/page'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import type { CalendarEntry, CalendarView, MediaType } from '@/lib/discovery-api'
import type { Movie } from '@/lib/movies-api'
import type { Artist } from '@/lib/music-api'
import { itemLink } from '@/lib/navigation'
import type { Series } from '@/lib/tv-api'
import { cn } from 'cn'

export type Live<T> = { data: T | null; error: string; loading: boolean; retry: () => void }

const kinds = {
  movie: { label: 'Movies', icon: FilmIcon, href: '#movies', text: 'text-hue-movies', chip: 'bg-hue-movies/10 ring-hue-movies/25', fill: 'bg-hue-movies', glow: 'from-hue-movies/12' },
  tv: { label: 'TV shows', icon: TvIcon, href: '#tv-shows', text: 'text-hue-tv', chip: 'bg-hue-tv/10 ring-hue-tv/25', fill: 'bg-hue-tv', glow: 'from-hue-tv/12' },
  music: { label: 'Music', icon: MusicIcon, href: '#music', text: 'text-hue-music', chip: 'bg-hue-music/10 ring-hue-music/25', fill: 'bg-hue-music', glow: 'from-hue-music/12' },
} satisfies Record<MediaType, object>

const cardSize = 'w-[140px] shrink-0 snap-start sm:w-[156px]'
const onArt = 'bg-black/65'

const hasFile = (files?: { missing?: boolean }[] | null) => Boolean(files?.some((file) => !file.missing))

type Summary = { count: number; unit: string; detail: string; ratio: number }

function movieSummary(movies: Movie[]): Summary {
  const have = movies.filter((movie) => hasFile(movie.files)).length
  const wanted = movies.filter((movie) => movie.monitored && !hasFile(movie.files)).length
  return { count: movies.length, unit: movies.length === 1 ? 'movie' : 'movies', detail: `${have} available · ${wanted} wanted`, ratio: movies.length ? have / movies.length : 0 }
}

function seriesSummary(series: Series[]): Summary {
  const have = series.reduce((sum, show) => sum + show.downloaded, 0)
  const total = series.reduce((sum, show) => sum + show.total, 0)
  return { count: series.length, unit: 'series', detail: total ? `${have} of ${total} episodes downloaded` : 'No episodes yet', ratio: total ? have / total : 0 }
}

function musicSummary(artists: Artist[]): Summary {
  const albums = artists.flatMap((artist) => artist.albums ?? [])
  const have = albums.filter((album) => hasFile(album.files)).length
  return {
    count: artists.length,
    unit: artists.length === 1 ? 'artist' : 'artists',
    detail: albums.length ? `${albums.length} ${albums.length === 1 ? 'album' : 'albums'} · ${have} downloaded` : 'No albums yet',
    ratio: albums.length ? have / albums.length : 0,
  }
}

function LibraryTile<T>({ kind, live, summarize }: { kind: MediaType; live: Live<T>; summarize: (data: T) => Summary }) {
  const { label, icon: Icon, href, text, chip, fill, glow } = kinds[kind]
  const summary = live.data && summarize(live.data)
  const head = (
    <div className="flex items-center justify-between gap-3">
      <span className="flex items-center gap-2.5">
        <span className={cn('grid size-9 place-items-center rounded-lg ring-1 ring-inset', chip, text)}>
          <Icon aria-hidden="true" className="size-[18px]" />
        </span>
        <span className="font-heading text-[15px] font-semibold">{label}</span>
      </span>
      {summary && <ArrowUpRightIcon aria-hidden="true" className="size-4 text-faint-foreground transition-[color,transform] duration-200 group-hover/tile:translate-x-0.5 group-hover/tile:-translate-y-0.5 group-hover/tile:text-foreground" />}
    </div>
  )
  const classes = cn('group/tile relative flex min-w-0 flex-col gap-4 overflow-hidden rounded-xl border border-border bg-card bg-gradient-to-br to-transparent to-55% p-4 shadow-raised', glow)

  if (!summary) {
    return (
      <div className={classes} aria-busy={live.loading}>
        {head}
        {live.error ? (
          <div className="flex flex-col items-start gap-2">
            <p role="alert" className="text-[13px] text-destructive">{live.error}</p>
            <Button size="xs" variant="outline" onClick={live.retry}>Retry</Button>
          </div>
        ) : (
          <>
            <Skeleton className="h-10 w-24" />
            <Skeleton className="h-1 w-full" />
            <Skeleton className="h-3.5 w-40" />
          </>
        )}
      </div>
    )
  }

  return (
    <a href={href} className={cn(classes, 'transition-[border-color,background-color] duration-200 hover:border-border-strong hover:bg-raised focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none')}>
      {head}
      <p className="flex items-baseline gap-2">
        <span className="font-heading text-[40px] leading-none font-extrabold tracking-[-0.04em] tabular-nums">{summary.count.toLocaleString()}</span>
        <span className="text-[13px] text-muted-foreground">{summary.unit}</span>
      </p>
      <div aria-hidden="true" className="h-1 overflow-hidden rounded-full bg-white/[0.07]">
        <div className={cn('h-full rounded-full transition-[width] duration-500', fill)} style={{ width: `${summary.ratio * 100}%` }} />
      </div>
      <p className="text-xs text-muted-foreground">{summary.count === 0 ? 'Nothing added yet' : summary.detail}</p>
    </a>
  )
}

export function LibraryTiles({ movies, series, artists }: { movies: Live<Movie[]>; series: Live<Series[]>; artists: Live<Artist[]> }) {
  return (
    <section
      aria-label="Library at a glance"
      className="-mx-4 flex snap-x snap-mandatory scroll-px-4 gap-3 overflow-x-auto px-4 pb-1 scrollbar-none sm:mx-0 sm:grid sm:grid-cols-3 sm:gap-4 sm:overflow-visible sm:px-0 sm:pb-0 [&>*]:w-[260px] [&>*]:shrink-0 [&>*]:snap-start sm:[&>*]:w-auto"
    >
      <LibraryTile kind="movie" live={movies} summarize={movieSummary} />
      <LibraryTile kind="tv" live={series} summarize={seriesSummary} />
      <LibraryTile kind="music" live={artists} summarize={musicSummary} />
    </section>
  )
}

// Horizontally scrolling row of cards with snap points, edge fades, and arrow buttons on wide screens.
function Rail({ title, description, action, count, fallback, children }: {
  title: string
  description?: string
  action?: ReactNode
  count: number
  fallback?: ReactNode
  children: ReactNode
}) {
  const scroller = useRef<HTMLDivElement>(null)
  const [start, setStart] = useState(false)
  const [end, setEnd] = useState(false)
  const showFallback = fallback !== undefined

  useEffect(() => {
    const node = scroller.current
    if (!node) return
    const measure = () => {
      setStart(node.scrollLeft > 4)
      setEnd(node.scrollLeft + node.clientWidth < node.scrollWidth - 4)
    }
    // The observer reports once on attach, which takes the first measurement.
    const observer = new ResizeObserver(measure)
    observer.observe(node)
    node.addEventListener('scroll', measure, { passive: true })
    return () => {
      observer.disconnect()
      node.removeEventListener('scroll', measure)
    }
  }, [count, showFallback])

  const page = (direction: number) => scroller.current?.scrollBy({ left: direction * scroller.current.clientWidth * 0.8 })

  return (
    <section aria-label={title} className="flex flex-col gap-4">
      <SectionHeader
        title={title}
        description={description}
        action={
          <>
            {!showFallback && (start || end) && (
              <div className="hidden items-center gap-1 sm:flex">
                <Button variant="ghost" size="icon-sm" aria-label={`Scroll ${title} back`} disabled={!start} onClick={() => page(-1)}>
                  <ChevronLeftIcon />
                </Button>
                <Button variant="ghost" size="icon-sm" aria-label={`Scroll ${title} forward`} disabled={!end} onClick={() => page(1)}>
                  <ChevronRightIcon />
                </Button>
              </div>
            )}
            {action}
          </>
        }
      />
      {fallback ?? (
        <div
          ref={scroller}
          className={cn(
            '-mx-4 -mt-2 -mb-3 flex snap-x snap-mandatory scroll-smooth gap-4 overflow-x-auto scroll-px-4 px-4 pt-2 pb-5 scrollbar-none sm:-mx-2 sm:scroll-px-2 sm:px-2',
            end && !start && '[mask-image:linear-gradient(to_right,#000_calc(100%_-_40px),transparent)]',
            start && end && '[mask-image:linear-gradient(to_right,transparent,#000_40px,#000_calc(100%_-_40px),transparent)]',
            start && !end && '[mask-image:linear-gradient(to_right,transparent,#000_40px)]',
          )}
        >
          {children}
        </div>
      )}
    </section>
  )
}

function RailSkeleton() {
  return Array.from({ length: 8 }, (_, index) => (
    <div key={index} className={cardSize} aria-hidden="true">
      <Skeleton className="aspect-[2/3] w-full rounded-xl" />
      <Skeleton className="mt-2.5 h-3.5 w-3/4" />
      <Skeleton className="mt-1.5 h-3 w-1/2" />
    </div>
  ))
}

function KindMeta({ kind, children }: { kind: MediaType; children: ReactNode }) {
  const { icon: Icon, text } = kinds[kind]
  return (
    <>
      <Icon aria-hidden="true" className={cn('size-3 shrink-0', text)} />
      <span className="truncate">{children}</span>
    </>
  )
}

function dayLabel(date: string) {
  const day = new Date(`${date.slice(0, 10)}T00:00:00`)
  const today = new Date()
  today.setHours(0, 0, 0, 0)
  const offset = Math.round((day.getTime() - today.getTime()) / 86_400_000)
  if (offset === 0) return 'Today'
  if (offset === 1) return 'Tomorrow'
  return `${day.toLocaleDateString(undefined, { weekday: 'short' })} ${day.getDate()}`
}

function open(href: string) {
  window.location.hash = href
}

function upcomingHref(entry: CalendarEntry) {
  // Music entries carry an album id, which the artist-based library page cannot open.
  if (entry.mediaType === 'music') return '#music'
  if (!entry.libraryId) return '#calendar'
  return itemLink(entry.mediaType === 'movie' ? 'movies' : 'tv-shows', entry.libraryId)
}

function upcomingMeta(entry: CalendarEntry) {
  if (entry.mediaType === 'tv') {
    const code = entry.season !== undefined && entry.episode !== undefined ? `S${String(entry.season).padStart(2, '0')}E${String(entry.episode).padStart(2, '0')}` : ''
    const episode = entry.subtitle.replace(/^S\d+E\d+\s*/, '')
    return [code, episode].filter(Boolean).join(' · ') || 'Episode'
  }
  if (entry.mediaType === 'music') return entry.artist || entry.subtitle || 'Album'
  return entry.subtitle || 'Movie'
}

export function ComingUp({ live }: { live: Live<CalendarView> }) {
  const entries = live.data?.entries ?? []
  const calendarLink = (
    <Button asChild variant="ghost" size="sm" className="max-sm:-ml-3">
      <a href="#calendar">
        Open calendar
        <ArrowRightIcon data-icon="inline-end" />
      </a>
    </Button>
  )
  let fallback: ReactNode
  if (live.error && !live.data) fallback = <ErrorNote onRetry={live.retry}>{live.error}</ErrorNote>
  else if (live.data && entries.length === 0) {
    fallback = (
      <EmptyState
        compact
        icon={CalendarDaysIcon}
        title="Nothing scheduled for the next two weeks"
        description="Episodes and releases for your monitored titles appear here as their dates get closer."
        action={<Button asChild size="sm" variant="outline"><a href="#calendar">Browse the calendar</a></Button>}
      />
    )
  }

  return (
    <Rail title="Coming up" description="Episodes and releases in the next two weeks." action={calendarLink} count={entries.length} fallback={fallback}>
      {live.loading && <RailSkeleton />}
      {entries.map((entry) => {
        const soon = ['Today', 'Tomorrow'].includes(dayLabel(entry.date))
        return (
          <PosterCard
            key={entry.id}
            className={cardSize}
            title={entry.title}
            poster={entry.poster}
            kind={entry.mediaType}
            square={entry.mediaType === 'music'}
            badge={<Badge variant={soon ? 'solid' : 'neutral'} className={soon ? undefined : cn(onArt, 'text-foreground')}>{dayLabel(entry.date)}</Badge>}
            meta={<KindMeta kind={entry.mediaType}>{upcomingMeta(entry)}</KindMeta>}
            onOpen={() => open(upcomingHref(entry))}
          />
        )
      })}
      {entries.length > 0 && (
        <a
          href="#calendar"
          className="flex h-[210px] max-w-xs min-w-[140px] flex-1 flex-col items-center justify-center gap-1.5 rounded-xl border border-dashed border-border-strong px-4 text-center transition-colors hover:border-white/25 hover:bg-white/[0.02] focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none sm:h-[234px] sm:min-w-[156px]"
        >
          <CalendarDaysIcon aria-hidden="true" className="mb-1 size-5 text-muted-foreground" />
          <span className="text-[13px] font-medium">Full calendar</span>
          <span className="text-xs text-muted-foreground">Month, list, and upcoming views</span>
        </a>
      )}
    </Rail>
  )
}

type Recent = { id: string; kind: 'movie' | 'tv'; title: string; year: number; poster: string; addedAt: string; badge: ReactNode }

function movieBadge(movie: Movie) {
  if (hasFile(movie.files)) return <Badge variant="success" className={onArt}>Available</Badge>
  if (movie.status === 'downloading' || movie.status === 'importing') return <Badge variant="info" className={cn(onArt, 'capitalize')}>{movie.status}</Badge>
  return <Badge variant="neutral" className={cn(onArt, 'text-foreground')}>{movie.monitored ? 'Wanted' : 'Unmonitored'}</Badge>
}

function seriesBadge(show: Series) {
  if (show.total > 0 && show.downloaded >= show.total) return <Badge variant="success" className={onArt}>Complete</Badge>
  if (show.downloaded > 0) return <Badge variant="info" className={onArt}>{show.downloaded}/{show.total}</Badge>
  return <Badge variant="neutral" className={cn(onArt, 'text-foreground')}>{show.monitored ? 'Wanted' : 'Unmonitored'}</Badge>
}

export function RecentlyAdded({ movies, series }: { movies: Live<Movie[]>; series: Live<Series[]> }) {
  const { can } = useAuth()
  const recent = useMemo<Recent[]>(
    () =>
      [
        ...(movies.data ?? []).map((movie) => ({ id: movie.id, kind: 'movie' as const, title: movie.metadata.title, year: movie.metadata.year, poster: movie.metadata.poster, addedAt: movie.addedAt, badge: movieBadge(movie) })),
        ...(series.data ?? []).map((show) => ({ id: show.id, kind: 'tv' as const, title: show.metadata.title, year: show.metadata.year, poster: show.metadata.poster, addedAt: show.addedAt, badge: seriesBadge(show) })),
      ]
        .sort((left, right) => Date.parse(right.addedAt) - Date.parse(left.addedAt))
        .slice(0, 14),
    [movies.data, series.data],
  )
  const loaded = movies.data !== null || series.data !== null
  const failed = !loaded && (movies.error || series.error)
  let fallback: ReactNode
  if (failed) fallback = <ErrorNote onRetry={() => [movies, series].forEach((live) => live.error && live.retry())}>{failed}</ErrorNote>
  else if (loaded && recent.length === 0) {
    fallback = (
      <EmptyState
        compact
        icon={FilmIcon}
        title="Your library is empty"
        description="Movies and series you add show up here, newest first."
        action={can(accessPermissions.libraryWrite) ? <Button asChild size="sm" variant="outline"><a href="#movies">Add a movie</a></Button> : undefined}
      />
    )
  }

  return (
    <Rail title="Recently added" description="The newest movies and series in your library." count={recent.length} fallback={fallback}>
      {!loaded && <RailSkeleton />}
      {recent.map((item) => (
        <PosterCard
          key={`${item.kind}-${item.id}`}
          className={cardSize}
          title={item.title}
          poster={item.poster}
          kind={item.kind}
          badge={item.badge}
          meta={<KindMeta kind={item.kind}>{item.kind === 'movie' ? 'Movie' : 'Series'}{item.year ? ` · ${item.year}` : ''}</KindMeta>}
          onOpen={() => open(itemLink(item.kind === 'movie' ? 'movies' : 'tv-shows', item.id))}
        />
      ))}
    </Rail>
  )
}
