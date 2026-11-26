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
import { albumCover, albumState, formatDay, plural } from '@/components/music-shared'
import { BusyButton, StateLabel } from '@/components/music-ui'

export type CalendarEntry = Awaited<ReturnType<typeof musicApi.calendar>>[number]

function Thumb({ id, title, cover }: { id?: string; title: string; cover?: string | null }) {
  return <Poster src={cover ?? (id ? musicApi.coverUrl(id) : null)} title={title} kind="music" className="size-10 rounded-md ring-1 ring-foreground/[0.06]" />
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
          <BusyButton size="sm" variant="outline" busy={busy} onClick={() => void searchAll()}>
            Search all now
          </BusyButton>
        )}
      </div>
      <List>
        {wanted.map((album) => {
          const state = albumState(album)
          return (
            <ListRow
              key={album.id}
              leading={<Thumb title={album.title} cover={albumCover(album)} />}
              title={album.title}
              subtitle={[album.artistName, album.year || ''].filter(Boolean).join(' · ')}
              trailing={
                <span className="flex flex-col items-end gap-0.5 text-xs">
                  {state && <StateLabel state={state} />}
                  <span className="text-faint-foreground">{album.lastSearchAt ? `Searched ${formatAge(album.lastSearchAt)}` : 'Not searched yet'}</span>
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

export function CalendarList({ entries, loaded, onOpen }: { entries: CalendarEntry[] | null; loaded: boolean; onOpen: (entry: CalendarEntry) => void }) {
  if (!loaded || !entries) return <SkeletonRows rows={4} label="Loading release dates" />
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
                    subtitle={[entry.artistName, entry.type].filter(Boolean).join(' · ')}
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
  loaded,
  albums,
  artistNames,
  onOpen,
}: {
  entries: HistoryEntry[] | null
  loaded: boolean
  albums: Map<string, Album>
  artistNames: Map<string, string>
  onOpen: (entry: HistoryEntry) => void
}) {
  const [limit, setLimit] = useState(50)
  if (!loaded || !entries) return <SkeletonRows rows={6} label="Loading activity" />
  if (entries.length === 0) return <EmptyState title="No activity yet" description="Downloads, imports, renames, and failures are recorded here." />
  const days = new Map<string, HistoryEntry[]>()
  for (const entry of entries.slice(0, limit)) {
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
              const failed = /fail|error/.test(entry.type)
              return (
                <ListRow
                  key={entry.id}
                  title={entry.message}
                  subtitle={album ? `${album.artistName} · ${album.title}` : artistNames.get(entry.artistId)}
                  trailing={
                    <>
                      {failed && <span className="text-xs text-destructive">Failed</span>}
                      <time dateTime={entry.createdAt} className="figures text-xs">
                        {new Date(entry.createdAt).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}
                      </time>
                    </>
                  }
                  onClick={artistNames.has(entry.artistId) ? () => onOpen(entry) : undefined}
                />
              )
            })}
          </List>
        </section>
      ))}
      {entries.length > limit && (
        <Button variant="outline" className="self-start" onClick={() => setLimit((current) => current + 50)}>
          Show earlier activity
        </Button>
      )}
    </div>
  )
}
