import { useCallback, useEffect, useState, useSyncExternalStore } from 'react'
import type { Status, Tone } from '@/components/ui/status'
import { errorMessage, stepLabels } from '@/lib/api'
import type { Movie, MovieFile, MovieProfile } from '@/lib/movies-api'
import { sentence } from '@/components/torrents-shared'
import { routeOf } from '@/lib/navigation'

export function strings(value: string[] | null | undefined) {
  return (value ?? []).filter((item) => item.trim().length > 0)
}

export function splitList(value: string) {
  return value
    .split(/[,\n]/)
    .map((item) => item.trim())
    .filter(Boolean)
}

export function pluralize(count: number, singular: string, plural = `${singular}s`) {
  return `${count.toLocaleString()} ${count === 1 ? singular : plural}`
}

// When every release is held back for one reason, such as a file that meets the cutoff, say that instead.
export function rejectedSummary(rejected: { decision: { reasons?: string[] | null } }[]) {
  const shared = strings(rejected[0]?.decision.reasons).find((reason) => rejected.every((release) => strings(release.decision.reasons).includes(reason)))
  const count = pluralize(rejected.length, 'release')
  return shared ? `${sentence(shared)}, so none of the ${count} is chosen automatically.` : `None of the ${count} meet the quality profile.`
}

// The server's IMDb ID rule: tt and 7 to 12 digits.
export const imdbPattern = /^tt\d{7,12}$/i

export function titleOf(movie: Movie) {
  return movie.metadata.title || 'Untitled'
}

export function availableFiles(movie: Movie): MovieFile[] {
  return (movie.files ?? []).filter((file) => !file.missing)
}

export const torrentCopyNote = 'A torrent that is still seeding keeps its own copy until you remove it from Torrents.'

export function bestFile(movie: Movie): MovieFile | null {
  return availableFiles(movie).reduce<MovieFile | null>((best, file) => (!best || file.score >= best.score ? file : best), null)
}

// Local midnight of the release date; date-only values are read as written, not as UTC.
export function releasedTimestamp(movie: Movie) {
  const value = (movie.metadata.released ?? '').trim()
  const match = value.match(/^(\d{4})-(\d{2})-(\d{2})/)
  const date = match ? new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3])) : new Date(value)
  if (!value || Number.isNaN(date.getTime())) return null
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
}

export function startOfToday() {
  const now = new Date()
  return new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
}

export function formatDate(value: string | number | null, options: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'short', day: 'numeric' }) {
  if (value === null || value === '') return 'Unknown'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? 'Unknown' : date.toLocaleDateString(undefined, options)
}

export function formatDateTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? 'Unknown time' : date.toLocaleString()
}

// Unknown stays unknown: only a real positive rating counts.
export function ratingValue(movie: Movie) {
  const rating = movie.metadata.rating
  return typeof rating === 'number' && rating > 0 ? rating : null
}

export function runtimeText(movie: Movie) {
  const runtime = movie.metadata.runtime
  if (!runtime || runtime <= 0) return null
  const hours = Math.floor(runtime / 60)
  if (hours === 0) return `${runtime}m`
  return runtime % 60 ? `${hours}h ${runtime % 60}m` : `${hours}h`
}

export function profileName(profiles: MovieProfile[], id: string) {
  return profiles.find((profile) => profile.id === id)?.name || id || 'Default'
}

export type MovieState = 'downloaded' | 'upgrade' | 'missing' | 'soon' | 'searching' | 'downloading' | 'importing' | 'paused' | 'failed' | 'unmonitored'

// One presentational state per movie, used for labels, filters, counts, and Wanted membership.
export function movieState(movie: Movie): MovieState {
  switch (movie.status) {
    // Like series, a title nobody monitors reads Unmonitored even with a file.
    case 'available':
    case 'downloaded':
      return movie.monitored ? 'downloaded' : 'unmonitored'
    case 'cutoff-unmet':
      return 'upgrade'
    case 'searching':
      return 'searching'
    case 'downloading':
    case 'upgrading':
      return 'downloading'
    case 'importing':
      return 'importing'
    case 'paused':
      return 'paused'
    case 'failed':
    case 'import-failed':
      return 'failed'
    case 'wanted':
      return 'missing'
    // The server reports monitored titles below the minimum availability as missing; they are not out yet.
    case 'missing':
      return 'soon'
  }
  if (!movie.monitored) return 'unmonitored'
  return availableFiles(movie).length > 0 ? 'downloaded' : 'missing'
}

const wantedOrder: MovieState[] = ['failed', 'missing', 'paused']

// Wanted means monitored, released, without a usable file and nothing running; failures come first.
export function wantedMovies(movies: Movie[]) {
  return movies
    .filter((movie) => movie.monitored && wantedOrder.includes(movieState(movie)))
    .sort((a, b) => wantedOrder.indexOf(movieState(a)) - wantedOrder.indexOf(movieState(b)) || (releasedTimestamp(b) ?? 0) - (releasedTimestamp(a) ?? 0))
}

export const activeStates = new Set<MovieState>(['downloading', 'importing'])
// Server work worth polling, including a search that shows no progress.
export const liveStates = new Set<MovieState>([...activeStates, 'searching'])

export const stateLabels: Record<MovieState, string> = {
  downloaded: 'Downloaded',
  upgrade: 'Upgrade wanted',
  missing: 'Missing',
  soon: 'Coming soon',
  searching: 'Searching',
  downloading: 'Downloading',
  importing: 'Importing',
  paused: 'Paused',
  failed: 'Failed',
  unmonitored: 'Unmonitored',
}

const stateTones: Record<MovieState, Tone> = {
  downloaded: 'neutral',
  upgrade: 'info',
  missing: 'signal',
  soon: 'neutral',
  searching: 'neutral',
  downloading: 'signal',
  importing: 'signal',
  paused: 'neutral',
  failed: 'destructive',
  unmonitored: 'faint',
}

export function stateLabel(movie: Movie, state = movieState(movie)) {
  const released = releasedTimestamp(movie)
  if (state === 'soon' && released !== null && released >= startOfToday()) return `Coming ${formatDate(released, { month: 'short', day: 'numeric' })}`
  if (movie.step && activeStates.has(state)) return [stepLabels[movie.step], movie.stepPercent !== undefined && `${movie.stepPercent}%`].filter(Boolean).join(' ')
  if (state === 'downloading' && movie.progress !== undefined) return `Downloading ${movie.progress}%`
  return stateLabels[state]
}

export function movieStatus(movie: Movie): Status {
  const state = movieState(movie)
  return { label: stateLabel(movie, state), tone: stateTones[state], live: activeStates.has(state) }
}

function moviesRouteActive() {
  const route = routeOf(window.location.hash)
  return !route || route === 'movies' || route === 'search'
}

function subscribeToRoute(onChange: () => void) {
  window.addEventListener('hashchange', onChange)
  return () => window.removeEventListener('hashchange', onChange)
}

export function useMoviesRouteActive() {
  return useSyncExternalStore(subscribeToRoute, moviesRouteActive, () => true)
}

// Fetches when the key changes; reload shows loading again, while key changes refresh quietly.
export function useLoad<T>(load: (signal: AbortSignal) => Promise<T>, key: unknown = null) {
  const [state, setState] = useState<{ data: T | null; error: string; loading: boolean }>({ data: null, error: '', loading: true })
  const [version, setVersion] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    load(controller.signal).then(
      (data) => !controller.signal.aborted && setState({ data, error: '', loading: false }),
      (cause) => !controller.signal.aborted && setState((previous) => ({ ...previous, error: errorMessage(cause), loading: false })),
    )
    return () => controller.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the loader is identified by key
  }, [key, version])
  const reload = useCallback(() => {
    setState((previous) => ({ ...previous, loading: true }))
    setVersion((value) => value + 1)
  }, [])
  return { ...state, reload }
}

// Per-viewer view preferences; storage can be unavailable, so it never blocks rendering.
export function readStored<T extends object>(key: string, fallback: T): T {
  try {
    return { ...fallback, ...JSON.parse(localStorage.getItem(key) ?? '{}') }
  } catch {
    return fallback
  }
}

export function writeStored(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // Private windows and blocked storage simply forget the preference.
  }
}
