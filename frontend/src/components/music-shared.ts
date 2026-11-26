import { useEffect, useRef, useState } from 'react'
import { musicApi, type Album, type HistoryEntry } from '@/lib/music-api'

export type Tone = 'signal' | 'info' | 'destructive' | 'faint' | 'neutral'
export type AlbumState = { label: string; tone: Tone; live?: boolean; missing?: boolean }

export const toneText: Record<Tone, string> = {
  signal: 'text-signal',
  info: 'text-info',
  destructive: 'text-destructive',
  faint: 'text-faint-foreground',
  neutral: 'text-muted-foreground',
}

export const monitorOptions = [
  { value: 'all', label: 'All albums' },
  { value: 'future', label: 'New releases' },
  { value: 'missing', label: 'Missing albums' },
  { value: 'none', label: 'Nothing' },
]

export const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`

const typeLabels: Record<string, string> = { album: 'Album', ep: 'EP', single: 'Single', live: 'Live', compilation: 'Compilation', soundtrack: 'Soundtrack', broadcast: 'Broadcast', other: 'Other' }
export const typeLabel = (type: string) => typeLabels[type.toLowerCase()] ?? (type ? type[0].toUpperCase() + type.slice(1) : 'Album')

const regionNames = new Intl.DisplayNames(undefined, { type: 'region' })
export const regionName = (code: string) => {
  try {
    return regionNames.of(code) ?? code
  } catch {
    return code
  }
}

export const isFailure = (entry: HistoryEntry) => /fail|error/.test(entry.type)

// Turns backend event messages such as "Monitoring set to true" or "Imported 3 file(s)" into short labels.
export function eventLabel(entry: HistoryEntry) {
  if (entry.type === 'monitor') return entry.message.endsWith('true') ? 'Monitored' : 'Stopped monitoring'
  if (entry.type === 'grabbed') return 'Download started'
  if (entry.type === 'added') return entry.albumId ? 'Added to library' : 'Added artist'
  if (entry.type === 'refreshed' && !/Added [1-9]/.test(entry.message)) return 'Metadata refreshed'
  return entry.message.replace(/(\d+) (?:monitored )?(\w+)\(s\)/g, (_, count: string, word: string) => plural(Number(count), word))
}

// Repeated toggles and refreshes of the same item collapse to the newest one.
export const collapseEvents = (entries: HistoryEntry[]) =>
  entries.filter((entry, index) => {
    const newer = entries[index - 1]
    return !newer || !['monitor', 'refreshed'].includes(entry.type) || newer.type !== entry.type || newer.albumId !== entry.albumId || newer.artistId !== entry.artistId
  })

// DialogShell has no trigger to hand focus back to, so music dialogs return it to whatever opened them.
export function useReturnFocus() {
  // A menu item disappears with its menu, so the menu's button stands in for it.
  const [opener] = useState(() => (document.activeElement?.closest('[role="menu"]') ? document.querySelector('[aria-haspopup="menu"][aria-expanded="true"]') : document.activeElement))
  const pending = useRef(0)
  useEffect(() => {
    window.clearTimeout(pending.current)
    return () => {
      pending.current = window.setTimeout(() => {
        if (document.activeElement && document.activeElement !== document.body) return
        const fallback = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')].pop() ?? document.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')
        const target = opener instanceof HTMLElement && opener.isConnected && opener !== document.body ? opener : fallback
        target?.focus({ preventScroll: true })
      })
    }
  }, [opener])
}

export const isActive = (album: Album) => album.status === 'downloading' || album.status === 'importing'

export function formatDay(day: string, withYear = false) {
  const date = new Date(`${day.slice(0, 10)}T00:00:00`)
  return Number.isNaN(date.getTime()) ? day : date.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: withYear ? 'numeric' : undefined })
}

export function formatDuration(ms: number) {
  const seconds = Math.round(ms / 1000)
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}

// The shared status vocabulary: downloaded albums carry no label at all.
export function albumState(album: Album): AlbumState | null {
  switch (album.status) {
    case 'downloading':
      return { label: 'Downloading', tone: 'signal', live: true }
    case 'importing':
      return { label: 'Importing', tone: 'signal', live: true }
    case 'wanted':
      return album.releaseDate && Date.parse(album.releaseDate) > Date.now()
        ? { label: `Coming ${formatDay(album.releaseDate)}`, tone: 'neutral' }
        : { label: 'Missing', tone: 'signal', missing: true }
    case 'cutoff-unmet':
      return { label: 'Upgrade wanted', tone: 'info' }
    case 'failed':
    case 'import-failed':
      return { label: album.status === 'failed' ? 'Failed' : 'Import failed', tone: 'destructive' }
    case 'unmonitored':
      return album.size > 0 ? null : { label: 'Unmonitored', tone: 'faint' }
    case 'paused':
    case 'cancelled':
      return { label: album.status === 'paused' ? 'Paused' : 'Cancelled', tone: 'faint' }
    default:
      return null
  }
}

export const albumCover = (album: Album) => (album.musicBrainzId ? musicApi.coverUrl(album.id) : null)

// Polls while the tab is visible and catches up as soon as it becomes visible again.
export function usePoll(load: (signal: AbortSignal) => Promise<unknown>, delay: number, active = true) {
  useEffect(() => {
    if (!active) return
    const controller = new AbortController()
    let timer: number | undefined
    let running = false
    const tick = async () => {
      if (running) return
      running = true
      window.clearTimeout(timer)
      if (document.visibilityState === 'visible') await load(controller.signal)
      running = false
      if (!controller.signal.aborted) timer = window.setTimeout(tick, delay)
    }
    const onVisible = () => document.visibilityState === 'visible' && void tick()
    void tick()
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      controller.abort()
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [active, delay, load])
}

export function readStored<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try {
    const value = window.localStorage.getItem(key)
    return allowed.includes(value as T) ? (value as T) : fallback
  } catch {
    return fallback
  }
}

export function store(key: string, value: string) {
  try {
    window.localStorage.setItem(key, value)
  } catch {
    // Storage can be unavailable in private windows; the preference simply is not remembered.
  }
}
