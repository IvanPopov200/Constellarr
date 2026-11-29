import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { EmptyState, SkeletonRows } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { SectionHeader } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import { musicApi, type Album, type HistoryEntry } from '@/lib/music-api'
import { albumCover, albumState, collapseEvents, eventLabel, formatDay, isFailure, plural, typeLabel } from '@/components/music-shared'
import { Avatar } from '@/components/ui/avatar'
import { StatusLabel } from '@/components/ui/status'

export type CalendarEntry = Awaited<ReturnType<typeof musicApi.calendar>>[number]

function Thumb({ id, title, cover }: { id?: string; title: string; cover?: string | null }) {
  return <Poster src={cover ?? (id ? musicApi.coverUrl(id) : null)} title={title} kind="music" width={40} className="size-10 rounded-md ring-1 ring-foreground/[0.06]" />
}

export function WantedList({
  wanted,
  loaded,
  canWrite,
  searchHours,
  onOpen,
  onChanged,
}: {
  wanted: Album[]
  loaded: boolean
  canWrite: boolean
  searchHours?: number
  onOpen: (album: Album) => void
  onChanged: () => void
}) {
  const [busy, setBusy] = useState(false)
  const searchAll = async () => {
    setBusy(true)
    try {
      const result = await musicApi.sync(true)
      toast(result.queued > 0 ? `Searched ${plural(result.searched, 'album')} and started ${plural(result.queued, 'download')}` : `Searched ${plural(result.searched, 'album')}; no new releases yet`, { tone: 'success' })
      onChanged()
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }

  if (!loaded) return <SkeletonRows rows={5} label="Loading wanted albums" />
  if (wanted.length === 0) return <EmptyState title="Nothing missing" description="Monitored albums without files, or below their quality cutoff, appear here." />
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-[13px] text-muted-foreground">{searchHours ? `Searched automatically every ${plural(searchHours, 'hour')}.` : 'Searched automatically on a schedule.'}</p>
        {canWrite && (
          <Button size="sm" variant="outline" busy={busy} onClick={() => void searchAll()}>
            Search all now
          </Button>
        )}
      </div>
      <List>
        {wanted.map((album) => {
          // Missing is what this tab lists, so only other states earn a label.
          const state = albumState(album)
          const label = state && !state.missing && <StatusLabel state={state} />
          const searched = album.lastSearchAt ? `Searched ${formatAge(album.lastSearchAt)}` : 'Not searched yet'
          return (
            <ListRow
              key={album.id}
              leading={<Thumb title={album.title} cover={albumCover(album)} />}
              title={album.title}
              subtitle={
                <>
                  {[album.artistName, album.year || ''].filter(Boolean).join(' · ')}
                  <span className="sm:hidden"> · {label || searched}</span>
                </>
              }
              trailing={
                <span className="hidden flex-col items-end gap-0.5 text-xs sm:flex">
                  {label}
                  <span className="text-faint-foreground">{searched}</span>
                </span>
              }
              onClick={() => onOpen(album)}
              chevron
            />
          )
        })}
      </List>
    </div>
  )
}

export function CalendarList({ entries, onOpen }: { entries: CalendarEntry[] | null; onOpen: (entry: CalendarEntry) => void }) {
  if (!entries) return <SkeletonRows rows={4} label="Loading release dates" />
  if (entries.length === 0) return <EmptyState title="No release dates" description="Albums from your artists released in the last month or due this year appear here." />
  const today = new Date().toLocaleDateString('en-CA')
  const sections = [
    { title: 'Upcoming', rows: entries.filter((entry) => entry.releaseDate >= today) },
    { title: 'Released recently', rows: entries.filter((entry) => entry.releaseDate < today).reverse() },
  ]
  return (
    <div className="flex flex-col gap-8">
      {sections.map(
        ({ title, rows }) =>
          rows.length > 0 && (
            <section key={title} className="flex flex-col gap-3">
              <SectionHeader title={title} />
              <List>
                {rows.map((entry) => (
                  <ListRow
                    key={entry.id}
                    leading={<Thumb id={entry.albumId} title={entry.title} />}
                    title={entry.title}
                    subtitle={`${entry.artistName} · ${typeLabel(entry.type)}`}
                    trailing={<span className="figures">{entry.releaseDate === today ? 'Today' : formatDay(entry.releaseDate, entry.releaseDate.slice(0, 4) !== today.slice(0, 4))}</span>}
                    onClick={() => onOpen(entry)}
                    chevron
                  />
                ))}
              </List>
            </section>
          ),
      )}
    </div>
  )
}

function dayHeading(iso: string) {
  const day = new Date(iso)
  const today = new Date()
  const yesterday = new Date(today.getTime() - 86_400_000)
  if (day.toDateString() === today.toDateString()) return 'Today'
  if (day.toDateString() === yesterday.toDateString()) return 'Yesterday'
  return day.toLocaleDateString(undefined, { weekday: 'long', month: 'long', day: 'numeric', year: day.getFullYear() === today.getFullYear() ? undefined : 'numeric' })
}

export function HistoryList({
  entries,
  albums,
  artistNames,
  onOpen,
}: {
  entries: HistoryEntry[] | null
  albums: Map<string, Album>
  artistNames: Map<string, string>
  onOpen: (entry: HistoryEntry) => void
}) {
  const [limit, setLimit] = useState(50)
  if (!entries) return <SkeletonRows rows={6} label="Loading activity" />
  if (entries.length === 0) return <EmptyState title="No activity yet" description="Downloads, imports, renames, and failures are recorded here." />
  const visible = collapseEvents(entries)
  const days = new Map<string, HistoryEntry[]>()
  for (const entry of visible.slice(0, limit)) {
    const heading = dayHeading(entry.createdAt)
    days.set(heading, [...(days.get(heading) ?? []), entry])
  }
  return (
    <div className="flex flex-col gap-8">
      {[...days].map(([heading, rows]) => (
        <section key={heading} className="flex flex-col gap-3">
          <SectionHeader title={heading} />
          <List>
            {rows.map((entry) => {
              const album = albums.get(entry.albumId)
              const current = album?.artistName ?? artistNames.get(entry.artistId)
              const artistName = current || entry.artistName
              const albumTitle = album?.title || entry.albumTitle
              return (
                <ListRow
                  key={entry.id}
                  leading={album ? <Thumb title={album.title} cover={albumCover(album)} /> : <Avatar name={artistName} className="w-10" />}
                  title={albumTitle || artistName || 'Removed from library'}
                  subtitle={
                    <span title={entry.message}>
                      <span className={isFailure(entry) ? 'text-destructive' : undefined}>{eventLabel(entry)}</span>
                      {albumTitle && artistName && ` · ${artistName}`}
                    </span>
                  }
                  trailing={
                    <time dateTime={entry.createdAt} className="figures text-xs">
                      {new Date(entry.createdAt).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}
                    </time>
                  }
                  onClick={current ? () => onOpen(entry) : undefined}
                />
              )
            })}
          </List>
        </section>
      ))}
      {visible.length > limit && (
        <Button variant="outline" className="self-start" onClick={() => setLimit((current) => current + 50)}>
          Show earlier activity
        </Button>
      )}
    </div>
  )
}
