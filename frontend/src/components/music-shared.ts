import { useEffect } from 'react'
import { musicApi, type Album } from '@/lib/music-api'

export type Tone = 'signal' | 'info' | 'destructive' | 'faint' | 'neutral'
export type AlbumState = { label: string; tone: Tone; live?: boolean }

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
        : { label: 'Missing', tone: 'signal' }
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

// Artist artwork is the newest studio album's cover, falling back to any release with a MusicBrainz ID.
export function artistCover(albums: Album[]) {
  const withIds = albums.filter((album) => album.musicBrainzId)
  const studio = withIds.filter((album) => album.type === 'album')
  const best = (studio.length ? studio : withIds).reduce<Album | undefined>((top, album) => (!top || album.year > top.year ? album : top), undefined)
  return best ? musicApi.coverUrl(best.id) : null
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
