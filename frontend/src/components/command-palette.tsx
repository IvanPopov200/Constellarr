import { useEffect, useMemo, useRef, useState } from 'react'
import { Dialog } from 'radix-ui'
import { CornerDownLeftIcon, SearchIcon } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { cn } from 'cn'
import { useAuth } from '@/lib/auth-context'
import { canAccess, itemLink, routeLabels, type Route } from '@/lib/navigation'
import { routeIcons } from '@/lib/route-icons'
import { moviesApi } from '@/lib/movies-api'
import { tvApi } from '@/lib/tv-api'
import { musicApi } from '@/lib/music-api'
import { Poster } from '@/components/ui/poster'

type Entry = {
  id: string
  label: string
  hint: string
  href: string
  group: 'Go to' | 'Library'
  icon?: LucideIcon
  poster?: { src: string; kind: 'movie' | 'tv' | 'music' }
  keywords?: string
}

const routeKeywords: Partial<Record<Route, string>> = {
  overview: 'dashboard start',
  usenet: 'downloads queue nzb sabnzbd',
  torrents: 'downloads queue magnet qbittorrent',
  connections: 'settings indexer nzbgeek omdb jellyfin ai provider',
  storage: 'settings paths folders naming root',
  users: 'accounts roles tokens audit password',
  companion: 'ios phone iphone app token',
  system: 'health alerts events metrics logs',
  backups: 'restore database export',
  migration: 'import sonarr radarr lidarr bazarr',
  discover: 'ai suggestions recommendations',
  subtitles: 'bazarr captions srt',
  movies: 'radarr films',
  'tv-shows': 'sonarr series episodes',
  music: 'lidarr artists albums',
}

function score(entry: Entry, query: string) {
  const label = entry.label.toLowerCase()
  if (label.startsWith(query)) return 3
  if (label.includes(query)) return 2
  if (`${entry.hint} ${entry.keywords ?? ''}`.toLowerCase().includes(query)) return 1
  return 0
}

function useLibraryIndex(enabled: boolean) {
  const [items, setItems] = useState<Entry[]>([])
  const loaded = useRef(false)
  useEffect(() => {
    if (!enabled || loaded.current) return
    loaded.current = true
    const controller = new AbortController()
    void Promise.allSettled([
      moviesApi.list(controller.signal),
      tvApi.list(controller.signal),
      musicApi.artists(controller.signal),
    ]).then(([movies, series, artists]) => {
      const next: Entry[] = []
      if (movies.status === 'fulfilled') {
        for (const movie of movies.value) {
          next.push({ id: `movie-${movie.id}`, label: movie.metadata.title, hint: `Movie${movie.metadata.year ? ` · ${movie.metadata.year}` : ''}`, href: itemLink('movies', movie.id), group: 'Library', poster: { src: movie.metadata.poster, kind: 'movie' } })
        }
      }
      if (series.status === 'fulfilled') {
        for (const show of series.value) {
          next.push({ id: `tv-${show.id}`, label: show.metadata.title, hint: `Series${show.metadata.year ? ` · ${show.metadata.year}` : ''}`, href: itemLink('tv-shows', show.id), group: 'Library', poster: { src: show.metadata.poster, kind: 'tv' } })
        }
      }
      if (artists.status === 'fulfilled') {
        for (const artist of artists.value) {
          next.push({ id: `artist-${artist.id}`, label: artist.name, hint: 'Artist', href: itemLink('music', artist.id), group: 'Library', poster: { src: '', kind: 'music' } })
        }
      }
      setItems(next)
    })
    return () => controller.abort()
  }, [enabled])
  return items
}

export function CommandPalette({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { can } = useAuth()
  const [query, setQuery] = useState('')
  const [cursor, setCursor] = useState(0)
  const listRef = useRef<HTMLUListElement>(null)
  const library = useLibraryIndex(open && can('library.read'))

  const pages = useMemo<Entry[]>(
    () =>
      (Object.keys(routeLabels) as Route[])
        .filter((route) => canAccess(route, can))
        .map((route) => ({ id: route, label: routeLabels[route], hint: `#${route}`, href: `#${route}`, group: 'Go to', icon: routeIcons[route], keywords: routeKeywords[route] })),
    [can],
  )

  const results = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!needle) return pages
    return [...pages, ...library]
      .map((entry) => ({ entry, rank: score(entry, needle) }))
      .filter((item) => item.rank > 0)
      .sort((left, right) => right.rank - left.rank || (left.entry.group === 'Go to' ? -1 : 1))
      .slice(0, 40)
      .map((item) => item.entry)
  }, [library, pages, query])

  const active = Math.min(cursor, Math.max(0, results.length - 1))

  useEffect(() => {
    listRef.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [active])

  const choose = (entry: Entry | undefined) => {
    if (!entry) return
    onOpenChange(false)
    window.location.hash = entry.href.slice(1)
  }

  const groups = results.reduce<{ name: Entry['group']; items: { entry: Entry; index: number }[] }[]>((all, entry, index) => {
    const group = all.find((item) => item.name === entry.group)
    if (group) group.items.push({ entry, index })
    else all.push({ name: entry.group, items: [{ entry, index }] })
    return all
  }, [])

  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        onOpenChange(next)
        if (!next) {
          setQuery('')
          setCursor(0)
        }
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-[#030407]/70 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=open]:fade-in-0 motion-reduce:animate-none" />
        <Dialog.Content className="fixed top-[12vh] left-1/2 z-50 flex max-h-[70vh] w-[calc(100vw-1.5rem)] max-w-xl -translate-x-1/2 flex-col overflow-hidden rounded-2xl border border-border-strong bg-popover shadow-overlay outline-none data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-[0.98] motion-reduce:animate-none">
          <Dialog.Title className="sr-only">Search Constellarr</Dialog.Title>
          <Dialog.Description className="sr-only">Jump to a page or open a title from your library.</Dialog.Description>
          <div className="flex items-center gap-3 border-b border-border px-4">
            <SearchIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
            <input
              autoFocus
              value={query}
              onChange={(event) => {
                setQuery(event.target.value)
                setCursor(0)
              }}
              onKeyDown={(event) => {
                if (event.key === 'ArrowDown') {
                  event.preventDefault()
                  setCursor((active + 1) % Math.max(1, results.length))
                } else if (event.key === 'ArrowUp') {
                  event.preventDefault()
                  setCursor((active - 1 + results.length) % Math.max(1, results.length))
                } else if (event.key === 'Enter') {
                  event.preventDefault()
                  choose(results[active])
                }
              }}
              role="combobox"
              aria-expanded="true"
              aria-controls="command-results"
              aria-activedescendant={results[active] ? `command-${results[active].id}` : undefined}
              aria-label="Search pages and titles"
              placeholder="Search pages, movies, series, artists…"
              className="h-14 min-w-0 flex-1 bg-transparent text-[15px] outline-none placeholder:text-faint-foreground"
            />
            <kbd className="hidden rounded-md border border-border px-1.5 py-0.5 text-[11px] text-muted-foreground sm:block">Esc</kbd>
          </div>
          <ul ref={listRef} id="command-results" role="listbox" aria-label="Results" className="min-h-0 flex-1 overflow-y-auto p-2">
            {results.length === 0 && <li className="px-3 py-10 text-center text-sm text-muted-foreground">No pages or titles match “{query}”.</li>}
            {groups.map((group) => (
              <li key={group.name} role="presentation">
                <p className="eyebrow px-3 pt-2 pb-1.5">{group.name}</p>
                <ul role="presentation">
                  {group.items.map(({ entry, index }) => {
                    const Icon = entry.icon
                    return (
                      <li
                        key={entry.id}
                        id={`command-${entry.id}`}
                        role="option"
                        aria-selected={index === active}
                        data-index={index}
                        onMouseMove={() => setCursor(index)}
                        onClick={() => choose(entry)}
                        className={cn('flex cursor-pointer items-center gap-3 rounded-lg px-3 py-2 text-sm', index === active ? 'bg-white/[0.07] text-foreground' : 'text-foreground/85')}
                      >
                        {entry.poster ? (
                          <Poster src={entry.poster.src} title={entry.label} kind={entry.poster.kind} className="h-9 w-6 shrink-0 rounded-[4px] [&_svg]:size-3 [&_span]:hidden" />
                        ) : (
                          Icon && <Icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                        )}
                        <span className="min-w-0 flex-1 truncate font-medium">{entry.label}</span>
                        <span className="shrink-0 text-xs text-faint-foreground">{entry.hint}</span>
                        {index === active && <CornerDownLeftIcon aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />}
                      </li>
                    )
                  })}
                </ul>
              </li>
            ))}
          </ul>
          <div className="flex items-center gap-4 border-t border-border px-4 py-2 text-[11px] text-faint-foreground">
            <span><kbd className="font-mono">↑↓</kbd> navigate</span>
            <span><kbd className="font-mono">↵</kbd> open</span>
            <span className="ml-auto">Constellarr</span>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
