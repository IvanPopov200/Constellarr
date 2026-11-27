import { useEffect, useMemo, useRef, useState } from 'react'
import { Dialog } from 'radix-ui'
import { CornerDownLeftIcon, LogOutIcon, PauseIcon, PlayIcon, PlugZapIcon, SearchIcon } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { cn } from 'cn'
import { Poster } from '@/components/ui/poster'
import { Spinner } from '@/components/ui/feedback'
import { toast } from '@/components/ui/toast'
import { api, errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { canAccess, groupOf, itemLink, navGroups, routes, type Route } from '@/lib/navigation'
import { moviesApi } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'
import { tvApi } from '@/lib/tv-api'

type Entry = {
  id: string
  label: string
  hint: string
  group: string
  href?: string
  run?: () => Promise<unknown>
  icon?: LucideIcon
  poster?: { src: string; kind: 'movie' | 'tv' | 'music' }
  keywords?: string
}

const mac = typeof navigator !== 'undefined' && /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent)

// Keyboard hint for the palette; hidden on touch screens where there is no keyboard to press.
export function ShortcutHint({ className }: { className?: string }) {
  return <kbd className={cn('font-sans text-[11px] text-muted-foreground pointer-coarse:hidden', className)}>{mac ? '⌘K' : 'Ctrl K'}</kbd>
}


// Last library index, reused for a minute (or until a library page reports a change) and shown at once on the next open.
const library = { items: [] as Entry[], loadedAt: 0 }
const invalidate = () => (library.loadedAt = 0)
window.addEventListener('movies-changed', invalidate)
window.addEventListener('tv-changed', invalidate)

// Titles match on their name or year only, so typing "movie" doesn't return the whole library.
function score(entry: Entry, query: string) {
  const label = entry.label.toLowerCase()
  if (label.startsWith(query)) return 3
  if (label.includes(query)) return 2
  if (entry.keywords?.toLowerCase().includes(query)) return 1
  return 0
}

function useLibraryIndex(enabled: boolean) {
  const [state, setState] = useState({ items: library.items, loading: enabled && library.items.length === 0 })
  useEffect(() => {
    if (!enabled || Date.now() - library.loadedAt < 60_000) return
    const controller = new AbortController()
    void Promise.allSettled([moviesApi.list(controller.signal), tvApi.list(controller.signal), musicApi.artists(controller.signal)]).then(([movies, series, artists]) => {
      if (controller.signal.aborted) return
      const year = (value: number) => (value ? ` · ${value}` : '')
      const items: Entry[] = [
        ...(movies.status === 'fulfilled' ? movies.value : []).map((movie) => ({ id: `movie-${movie.id}`, label: movie.metadata.title, hint: `Movie${year(movie.metadata.year)}`, keywords: String(movie.metadata.year || ''), href: itemLink('movies', movie.id), group: 'Titles', poster: { src: movie.metadata.poster, kind: 'movie' as const } })),
        ...(series.status === 'fulfilled' ? series.value : []).map((show) => ({ id: `tv-${show.id}`, label: show.metadata.title, hint: `Series${year(show.metadata.year)}`, keywords: String(show.metadata.year || ''), href: itemLink('tv-shows', show.id), group: 'Titles', poster: { src: show.metadata.poster, kind: 'tv' as const } })),
        ...(artists.status === 'fulfilled' ? artists.value : []).map((artist) => ({ id: `artist-${artist.id}`, label: artist.name, hint: 'Artist', href: itemLink('music', artist.id), group: 'Titles', poster: { src: '', kind: 'music' as const } })),
      ]
      Object.assign(library, { items, loadedAt: [movies, series, artists].every((result) => result.status === 'fulfilled') ? Date.now() : 0 })
      setState({ items, loading: false })
    })
    return () => controller.abort()
  }, [enabled])
  return state
}

function useActions(): Entry[] {
  const { can, logout } = useAuth()
  const canPause = can('downloads.write')
  const [paused, setPaused] = useState<boolean | null>(null)
  useEffect(() => {
    if (!canPause) return
    const controller = new AbortController()
    api.getDownloadPolicy(controller.signal).then((snapshot) => setPaused(snapshot.config.paused), () => {})
    return () => controller.abort()
  }, [canPause])
  const entries: Entry[] = []
  const action = (id: string, label: string, icon: LucideIcon, run: () => Promise<unknown>, keywords = '') => entries.push({ id, label, hint: 'Action', group: 'Actions', icon, run, keywords })
  // The shared transfer policy holds Usenet and torrent downloads alike; seeding continues.
  if (canPause && paused !== true) action('pause-all', 'Pause all downloads', PauseIcon, () => api.pauseAllDownloads().then(() => toast('Downloads paused')), 'stop hold queue usenet torrents')
  if (canPause && paused !== false) action('resume-all', 'Resume all downloads', PlayIcon, () => api.resumeAllDownloads().then(() => toast('Downloads resumed')), 'start continue queue usenet torrents')
  if (can('settings.write')) {
    action('test-sources', 'Test indexer and Usenet', PlugZapIcon, async () => {
      const id = toast('Testing indexer and Usenet…', { tone: 'pending' })
      const result = await api.testSources().catch((cause) => void toast(errorMessage(cause), { tone: 'error', id }))
      if (!result) return
      const failures = [result.indexer.ok ? '' : `Indexer: ${result.indexer.error ?? 'failed'}`, result.usenet.ok ? '' : `Usenet: ${result.usenet.error ?? 'failed'}`].filter(Boolean)
      if (failures.length) toast(failures.join(' · '), { tone: 'error', id })
      else toast('Indexer and Usenet both answered', { tone: 'success', id })
    }, 'check connections sources nzbgeek')
  }
  action('sign-out', 'Sign out', LogOutIcon, () => logout(), 'log out logout account')
  return entries
}

function PaletteBody({ onClose }: { onClose: () => void }) {
  const { can } = useAuth()
  const [query, setQuery] = useState('')
  const [cursor, setCursor] = useState(0)
  const listRef = useRef<HTMLUListElement>(null)
  const index = useLibraryIndex(can('library.read'))
  const actions = useActions()

  const pages = useMemo<Entry[]>(
    () =>
      navGroups.flatMap((group) =>
        group.items.flatMap((item) =>
          item.routes.filter((route) => canAccess(route, can)).map((route: Route) => ({
            id: route,
            label: routes[route].label,
            hint: groupOf(route),
            href: `#${route}`,
            group: group.label || 'Go to',
            icon: routes[route].icon,
            keywords: routes[route].keywords,
          })),
        ),
      ),
    [can],
  )

  const needle = query.trim().toLowerCase()
  // Searching flattens pages into one group listed first, then actions, then titles; each ranked by how well it matches.
  const results = useMemo(() => {
    if (!needle) return [...pages, ...actions]
    const ranked = (entries: Entry[], group?: string) =>
      entries
        .map((entry) => ({ entry: group ? { ...entry, group } : entry, rank: score(entry, needle) }))
        .filter((item) => item.rank > 0)
        .sort((left, right) => right.rank - left.rank)
        .map((item) => item.entry)
    return [...ranked(pages, 'Pages'), ...ranked(actions), ...ranked(index.items).slice(0, 30)]
  }, [actions, index.items, needle, pages])

  const active = Math.min(cursor, Math.max(0, results.length - 1))

  useEffect(() => {
    listRef.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [active])

  const choose = (entry: Entry | undefined) => {
    if (!entry) return
    onClose()
    if (entry.href) window.location.hash = entry.href.slice(1)
    else void entry.run?.().catch((cause) => toast(errorMessage(cause), { tone: 'error' }))
  }

  const groups = results.reduce<{ name: string; items: { entry: Entry; index: number }[] }[]>((all, entry, index) => {
    const group = all.find((item) => item.name === entry.group)
    if (group) group.items.push({ entry, index })
    else all.push({ name: entry.group, items: [{ entry, index }] })
    return all
  }, [])

  return (
    <>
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
            const count = Math.max(1, results.length)
            if (event.key === 'ArrowDown') setCursor((active + 1) % count)
            else if (event.key === 'ArrowUp') setCursor((active - 1 + count) % count)
            else if (event.key === 'Enter') choose(results[active])
            else return
            event.preventDefault()
          }}
          role="combobox"
          aria-expanded="true"
          aria-controls="command-results"
          aria-activedescendant={results[active] ? `command-${results[active].id}` : undefined}
          aria-label="Search pages, titles, and actions"
          placeholder="Search pages, titles, and actions"
          className="h-13 min-w-0 flex-1 bg-transparent text-[15px] outline-none placeholder:text-faint-foreground"
        />
        {index.loading && needle && <Spinner />}
      </div>
      <ul ref={listRef} id="command-results" role="listbox" aria-label="Results" className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
        {results.length === 0 && (
          <li role="presentation" className="px-3 py-6 text-[13.5px] text-muted-foreground">
            {index.loading ? 'Searching your library…' : `Nothing matches “${query.trim()}”.`}
          </li>
        )}
        {groups.map((group) => (
          <li key={group.name} role="presentation" className="not-first:mt-2">
            <p aria-hidden="true" className="eyebrow px-3 pt-1.5 pb-1">{group.name}</p>
            <ul role="group" aria-label={group.name}>
              {group.items.map(({ entry, index }) => {
                const Icon = entry.icon
                const selected = index === active
                return (
                  <li
                    key={entry.id}
                    id={`command-${entry.id}`}
                    role="option"
                    aria-selected={selected}
                    data-index={index}
                    onMouseMove={() => setCursor(index)}
                    onClick={() => choose(entry)}
                    className={cn('flex min-h-10 cursor-pointer items-center gap-3 rounded-lg px-3 py-1.5 text-[13.5px] pointer-coarse:min-h-11', selected ? 'bg-foreground/[0.07] text-foreground' : 'text-foreground/85')}
                  >
                    {entry.poster ? (
                      <Poster src={entry.poster.src} title={entry.label} kind={entry.poster.kind} width={24} className="h-9 w-6 shrink-0 rounded-[4px]" />
                    ) : (
                      Icon && <Icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                    )}
                    <span className="min-w-0 flex-1 truncate font-medium">{entry.label}</span>
                    {needle && <span className="shrink-0 text-xs text-muted-foreground">{entry.hint}</span>}
                    <CornerDownLeftIcon aria-hidden="true" className={cn('size-3.5 shrink-0 text-muted-foreground pointer-coarse:hidden', !selected && 'invisible')} />
                  </li>
                )
              })}
            </ul>
          </li>
        ))}
      </ul>
      <div className="flex items-center gap-4 border-t border-border px-4 py-2 text-[11.5px] text-muted-foreground pointer-coarse:hidden">
        <span><kbd className="font-sans">↑↓</kbd> to move</span>
        <span><kbd className="font-sans">↵</kbd> to open</span>
        <span><kbd className="font-sans">esc</kbd> to close</span>
      </div>
    </>
  )
}

export function CommandPalette({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  // The input's autoFocus runs before Radix records what had focus, so remember the opener here, as DialogShell does.
  const [opener, setOpener] = useState<{ open: boolean; element: Element | null }>({ open: false, element: null })
  if (opener.open !== open) setOpener({ open, element: open ? document.activeElement : opener.element })
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/70 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0 motion-reduce:animate-none" />
        <Dialog.Content
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            const current = document.activeElement
            // Choosing a page has already moved focus to that page's main region.
            if (current && current !== document.body && !current.closest('[role="dialog"]')) return
            const target = opener.element instanceof HTMLElement && opener.element.isConnected ? opener.element : document.getElementById('main-content')
            target?.focus({ preventScroll: true })
          }}
          className="fixed top-[max(0.75rem,12vh)] left-1/2 z-50 flex max-h-[min(70dvh,560px)] w-[calc(100vw-1.5rem)] max-w-xl -translate-x-1/2 flex-col overflow-hidden rounded-2xl border border-border bg-popover shadow-overlay outline-none duration-150 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-[0.98] data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-[0.98] motion-reduce:animate-none">
          <Dialog.Title className="sr-only">Search</Dialog.Title>
          <Dialog.Description className="sr-only">Jump to a page, open a title from your library, or run an action.</Dialog.Description>
          <PaletteBody onClose={() => onOpenChange(false)} />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
