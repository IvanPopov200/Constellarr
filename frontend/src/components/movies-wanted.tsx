import { useMemo, useState } from 'react'
import { CalendarPlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import type { DetailTab } from '@/components/movies-detail'
import { formatDate, formatDateTime, movieState, pluralize, releasedTimestamp, startOfToday, titleOf, useLoad, wantedMovies } from '@/components/movies-model'
import { MovieStatus, Thumb } from '@/components/movies-shared'
import { formatAge } from '@/lib/format'
import { moviesApi, type Movie } from '@/lib/movies-api'

type Open = (id: string, tab?: DetailTab) => void

export function WantedList({ movies, canWrite, onOpenMovie }: { movies: Movie[]; canWrite: boolean; onOpenMovie: Open }) {
  const wanted = useMemo(() => wantedMovies(movies), [movies])
  const monitored = wanted.filter((movie) => movie.monitored).length

  return (
    <div className="space-y-4">
      <div className="flex min-h-9 flex-wrap items-center justify-between gap-3">
        <p className="figures text-[13px] text-muted-foreground">
          {wanted.length === 0 ? 'Nothing is waiting for a file.' : `${pluralize(wanted.length, 'movie')} without a file`}
        </p>
        {canWrite && monitored > 0 && (
          <ConfirmDialog
            tone="default"
            title={`Search for ${pluralize(monitored, 'monitored movie')}?`}
            description="Constellarr searches every indexer and queues the best allowed release for each. Watchlists sync at the same time."
            confirmLabel="Search now"
            onConfirm={async () => {
              const result = await moviesApi.sync()
              toast(`Searched ${pluralize(result.searched, 'movie')}, queued ${result.queued}`, { tone: 'success' })
            }}
            trigger={<Button variant="outline" size="sm">Search all monitored</Button>}
          />
        )}
      </div>
      {wanted.length > 0 && (
        <List>
          {wanted.map((movie) => (
            <ListRow
              key={movie.id}
              leading={<Thumb movie={movie} />}
              title={titleOf(movie)}
              subtitle={
                <span className="flex min-w-0 items-center gap-1.5">
                  <MovieStatus movie={movie} className="shrink-0" />
                  <span aria-hidden="true" className="text-faint-foreground">·</span>
                  <span className="truncate">{movie.error || [movie.metadata.year > 0 ? movie.metadata.year : null, movie.lastSearchAt ? `searched ${formatAge(movie.lastSearchAt)}` : 'never searched'].filter(Boolean).join(' · ')}</span>
                </span>
              }
              onClick={() => onOpenMovie(movie.id)}
              trailing={canWrite && <Button variant="ghost" size="sm" onClick={() => onOpenMovie(movie.id, 'releases')}>Choose release</Button>}
            />
          ))}
        </List>
      )}
    </div>
  )
}

export function UpcomingList({ movies, onOpenMovie }: { movies: Movie[]; onOpenMovie: Open }) {
  const groups = useMemo(() => {
    const today = startOfToday()
    const map = new Map<string, Movie[]>()
    for (const movie of movies
      .filter((movie) => (releasedTimestamp(movie) ?? -1) >= today)
      .sort((a, b) => (releasedTimestamp(a) ?? 0) - (releasedTimestamp(b) ?? 0))) {
      const key = formatDate(releasedTimestamp(movie), { month: 'long', year: 'numeric' })
      map.set(key, [...(map.get(key) ?? []), movie])
    }
    return [...map]
  }, [movies])

  return (
    <div className="space-y-6">
      <div className="flex min-h-9 flex-wrap items-center justify-between gap-3">
        <p className="figures text-[13px] text-muted-foreground">{groups.length === 0 ? 'No upcoming releases in your library.' : `${pluralize(groups.reduce((total, [, list]) => total + list.length, 0), 'release')} ahead`}</p>
        <Button asChild variant="ghost" size="sm">
          <a href={moviesApi.calendarIcsUrl()} download="constellarr-movies.ics">
            <CalendarPlusIcon data-icon="inline-start" />
            Add to calendar
          </a>
        </Button>
      </div>
      {groups.map(([month, list]) => (
        <section key={month} className="space-y-2">
          <h3 className="text-[14px] font-semibold">{month}</h3>
          <List>
            {list.map((movie) => (
              <ListRow
                key={movie.id}
                leading={<Thumb movie={movie} />}
                title={titleOf(movie)}
                subtitle={movieState(movie) === 'soon' ? (movie.monitored ? 'Monitored' : 'Unmonitored') : <MovieStatus movie={movie} />}
                trailing={<span className="figures text-right whitespace-nowrap">{formatDate(releasedTimestamp(movie), { weekday: 'short', month: 'short', day: 'numeric' })}</span>}
                onClick={() => onOpenMovie(movie.id)}
              />
            ))}
          </List>
        </section>
      ))}
    </div>
  )
}

const eventLabel = (type: string) => {
  const label = (type || 'event').replace(/[-_]/g, ' ')
  return label.charAt(0).toUpperCase() + label.slice(1)
}

export function ActivityList({ movies, onOpenMovie }: { movies: Movie[]; onOpenMovie: Open }) {
  const { data: entries, error, reload } = useLoad((signal) => moviesApi.allHistory(signal))
  const [type, setType] = useState('all')
  const [limit, setLimit] = useState(50)
  const byId = useMemo(() => new Map(movies.map((movie) => [movie.id, movie])), [movies])
  const types = useMemo(() => [...new Set((entries ?? []).map((entry) => entry.type).filter(Boolean))].sort(), [entries])
  const visible = (entries ?? []).filter((entry) => type === 'all' || entry.type === type)

  if (error && !entries) return <ErrorNote onRetry={reload}>Could not load activity. {error}</ErrorNote>
  if (!entries) return <SkeletonRows rows={6} label="Loading activity" />
  if (entries.length === 0) return <EmptyState compact title="No activity yet" description="Grabs, imports, and refreshes show up here as they happen." />

  return (
    <div className="space-y-4">
      <div className="flex min-h-9 flex-wrap items-center justify-between gap-3">
        <p role="status" className="figures text-[13px] text-muted-foreground">{type === 'all' ? pluralize(entries.length, 'event') : `${visible.length} of ${pluralize(entries.length, 'event')}`}</p>
        <Select aria-label="Event type" className="w-44" value={type} onChange={(event) => (setType(event.target.value), setLimit(50))}>
          <option value="all">All events</option>
          {types.map((value) => <option key={value} value={value}>{eventLabel(value)}</option>)}
        </Select>
      </div>
      <List>
        {visible.slice(0, limit).map((entry) => {
          const movie = byId.get(entry.movieId)
          return (
            <ListRow
              key={entry.id}
              leading={movie ? <Thumb movie={movie} /> : undefined}
              title={movie ? titleOf(movie) : 'Removed movie'}
              subtitle={
                <span title={entry.message}>
                  <span className={entry.type.endsWith('failed') ? 'text-destructive' : undefined}>{eventLabel(entry.type)}</span>
                  {' · '}
                  {entry.message}
                </span>
              }
              trailing={<time className="figures whitespace-nowrap" dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)}>{formatAge(entry.createdAt)}</time>}
              onClick={movie ? () => onOpenMovie(movie.id, 'history') : undefined}
            />
          )
        })}
      </List>
      {visible.length > limit && (
        <Button variant="ghost" size="sm" className="w-full" onClick={() => setLimit(limit + 50)}>
          Show {Math.min(50, visible.length - limit)} more
        </Button>
      )}
    </div>
  )
}
