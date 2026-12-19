import { Fragment, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { CalendarPlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { StatusLabel } from '@/components/ui/status'
import { toast } from '@/components/ui/toast'
import type { DetailTab } from '@/components/movies-detail'
import { formatDate, formatDateTime, movieState, movieStatus, pluralize, releasedTimestamp, startOfToday, titleOf, useLoad, wantedMovies } from '@/components/movies-model'
import { Thumb } from '@/components/movies-shared'
import { WantedSubtitlesList, type WantedSubtitles } from '@/components/subtitles-wanted'
import { failureText } from '@/components/torrents-shared'
import { formatAge } from '@/lib/format'
import { clearRouteQuery, readRouteQuery } from '@/lib/navigation'
import { moviesApi, type Movie } from '@/lib/movies-api'

type Open = (id: string, tab?: DetailTab) => void

function Summary({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex min-h-9 flex-wrap items-center justify-between gap-3">
      <p role="status" className="figures text-[13px] text-muted-foreground">{children}</p>
      {action}
    </div>
  )
}

// A month or day label inside one grouped list.
function GroupHeader({ children }: { children: ReactNode }) {
  return <li className="bg-foreground/[0.025] px-4 py-1.5 text-[12.5px] font-medium text-muted-foreground">{children}</li>
}

export function WantedList({ movies, canWrite, subtitles, onOpenMovie, onCatalogChanged }: { movies: Movie[]; canWrite: boolean; subtitles?: WantedSubtitles; onOpenMovie: Open; onCatalogChanged: () => void }) {
  const wanted = useMemo(() => wantedMovies(movies), [movies])
  const [view, setView] = useState<'releases' | 'subtitles'>(() => readRouteQuery().get('wanted') === 'subtitles' ? 'subtitles' : 'releases')
  useEffect(() => {
    const query = readRouteQuery()
    if (query.has('wanted') && !query.has('open')) clearRouteQuery()
  }, [])

  // The switch stays the first child in both views so it keeps focus when it changes.
  const viewSwitch = subtitles && (
    <Segmented
      label="Wanted"
      value={view}
      onChange={setView}
      options={[
        { value: 'releases', label: 'Releases', count: wanted.length },
        { value: 'subtitles', label: 'Subtitles', count: subtitles.total },
      ]}
    />
  )
  if (subtitles && view === 'subtitles') {
    return (
      <div className="space-y-4">
        {viewSwitch}
        <WantedSubtitlesList wanted={subtitles} />
      </div>
    )
  }

  return (
    <div className="space-y-4">
      {viewSwitch}
      <Summary
        action={
          canWrite &&
          wanted.some((movie) => movie.autoDownload) && (
            <ConfirmDialog
              tone="default"
              title="Search for automatic downloads?"
              description="Constellarr searches your indexers for every monitored movie set to download automatically and queues the best allowed release. Other movies wait here until you choose a release. Watchlists sync at the same time."
              confirmLabel="Search"
              onConfirm={async () => {
                const result = await moviesApi.sync()
                onCatalogChanged()
                toast(`Searched ${pluralize(result.searched, 'movie')}, queued ${result.queued}`, { tone: 'success' })
              }}
              trigger={<Button variant="outline" size="sm">Search now</Button>}
            />
          )
        }
      >
        {wanted.length === 0 ? 'Every released monitored movie has a file.' : `${pluralize(wanted.length, 'monitored movie')} without a file`}
      </Summary>
      {wanted.length > 0 && (
        <List>
          {wanted.map((movie) => (
            <ListRow
              key={movie.id}
              className="group"
              wrap
              leading={<Thumb movie={movie} />}
              title={titleOf(movie)}
              subtitle={
                // Failure reasons may wrap to a second line so they can be read on phones.
                <span className="line-clamp-2">
                  <StatusLabel state={movieStatus(movie)} />
                  <span aria-hidden="true" className="text-faint-foreground"> · </span>
                  {(movie.error && failureText(movie.error)) || [movie.metadata.year > 0 ? movie.metadata.year : null, movie.lastSearchAt ? `searched ${formatAge(movie.lastSearchAt)}` : 'never searched'].filter(Boolean).join(' · ')}
                </span>
              }
              onClick={() => onOpenMovie(movie.id)}
              trailing={
                canWrite && (
                  <Button variant="ghost" size="sm" className="transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100 max-sm:hidden [@media(hover:hover)]:opacity-0" onClick={() => onOpenMovie(movie.id, 'releases')}>
                    Choose release
                  </Button>
                )
              }
            />
          ))}
        </List>
      )}
    </div>
  )
}

function DateMark({ value }: { value: number | null }) {
  return (
    <div className="figures w-9 text-center leading-none">
      <div className="text-[11px] text-muted-foreground">{formatDate(value, { weekday: 'short' })}</div>
      <div className="mt-1 text-[17px] font-semibold">{formatDate(value, { day: 'numeric' })}</div>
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
  const total = groups.reduce((sum, [, list]) => sum + list.length, 0)

  return (
    <div className="space-y-4">
      <Summary
        action={
          <Button asChild variant="ghost" size="sm" className="-mr-3">
            <a href={moviesApi.calendarIcsUrl()} download="constellarr-movies.ics">
              <CalendarPlusIcon data-icon="inline-start" />
              Add to calendar
            </a>
          </Button>
        }
      >
        {total === 0 ? 'No upcoming releases in your library.' : `${pluralize(total, 'release')} ahead`}
      </Summary>
      {total > 0 && (
        <List>
          {groups.map(([month, list]) => (
            <Fragment key={month}>
              <GroupHeader>{month}</GroupHeader>
              {list.map((movie) => (
                <ListRow
                  key={movie.id}
                  leading={
                    <div className="flex items-center gap-3">
                      <DateMark value={releasedTimestamp(movie)} />
                      <Thumb movie={movie} />
                    </div>
                  }
                  title={titleOf(movie)}
                  subtitle={movieState(movie) !== 'soon' ? <StatusLabel state={movieStatus(movie)} /> : !movie.monitored ? 'Unmonitored' : undefined}
                  onClick={() => onOpenMovie(movie.id)}
                />
              ))}
            </Fragment>
          ))}
        </List>
      )}
    </div>
  )
}

const eventLabel = (type: string) => {
  const label = (type || 'event').replace(/[-_]/g, ' ')
  return label.charAt(0).toUpperCase() + label.slice(1)
}

function dayLabel(value: string) {
  const date = new Date(value)
  const day = new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
  const today = startOfToday()
  if (day === today) return 'Today'
  if (today - day <= 86_400_000 * 1.5 && day < today) return 'Yesterday'
  return formatDate(day, { weekday: 'long', month: 'long', day: 'numeric', ...(date.getFullYear() !== new Date().getFullYear() && { year: 'numeric' }) })
}

// Metadata refreshes outnumber everything else, so they stay out of the default view.
const quiet = new Set(['refreshed'])

export function ActivityList({ movies, refreshKey, onOpenMovie }: { movies: Movie[]; refreshKey: number; onOpenMovie: Open }) {
  const { data: entries, error, reload } = useLoad((signal) => moviesApi.allHistory(signal), refreshKey)
  const [type, setType] = useState('changes')
  const [limit, setLimit] = useState(50)
  const byId = useMemo(() => new Map(movies.map((movie) => [movie.id, movie])), [movies])
  const types = useMemo(() => [...new Set((entries ?? []).map((entry) => entry.type).filter(Boolean))].sort(), [entries])
  const visible = (entries ?? []).filter((entry) => (type === 'all' ? true : type === 'changes' ? !quiet.has(entry.type) : entry.type === type))
  const days = new Map<string, typeof visible>()
  for (const entry of visible.slice(0, limit)) days.set(dayLabel(entry.createdAt), [...(days.get(dayLabel(entry.createdAt)) ?? []), entry])

  if (error && !entries) return <ErrorNote onRetry={reload}>Could not load activity. {error}</ErrorNote>
  if (!entries) return <SkeletonRows rows={6} label="Loading activity" />
  if (entries.length === 0) return <EmptyState compact title="No activity yet" description="Grabs, imports, and failures show up here as they happen." />

  return (
    <div className="space-y-4">
      <Summary
        action={
          <Select aria-label="Event type" className="w-48" value={type} onChange={(event) => (setType(event.target.value), setLimit(50))}>
            <option value="changes">All but refreshes</option>
            <option value="all">All events</option>
            {types.map((value) => <option key={value} value={value}>{eventLabel(value)}</option>)}
          </Select>
        }
      >
        {pluralize(visible.length, 'event')}
      </Summary>
      {visible.length === 0 ? (
        <p className="text-[13px] text-muted-foreground">No events of this kind yet.</p>
      ) : (
        <List>
          {[...days].map(([day, list]) => (
            <Fragment key={day}>
              <GroupHeader>{day}</GroupHeader>
              {list.map((entry) => {
                const movie = byId.get(entry.movieId)
                return (
                  <ListRow
                    key={entry.id}
                    leading={movie ? <Thumb movie={movie} /> : undefined}
                    title={movie ? titleOf(movie) : 'Removed movie'}
                    subtitle={<span title={entry.message} className={entry.type.endsWith('failed') ? 'text-destructive' : undefined}>{entry.message}</span>}
                    trailing={
                      <time className="figures whitespace-nowrap" dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)}>
                        {new Date(entry.createdAt).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}
                      </time>
                    }
                    onClick={movie ? () => onOpenMovie(movie.id, 'library') : undefined}
                  />
                )
              })}
            </Fragment>
          ))}
        </List>
      )}
      {visible.length > limit && (
        <Button variant="ghost" size="sm" className="w-full" onClick={() => setLimit(limit + 50)}>
          Show {Math.min(50, visible.length - limit)} more
        </Button>
      )}
    </div>
  )
}
