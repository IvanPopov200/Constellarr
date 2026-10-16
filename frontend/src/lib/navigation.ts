export const routeLabels = {
  overview: 'Home',
  requests: 'Requests',
  movies: 'Movies',
  'tv-shows': 'TV Shows',
  music: 'Music',
  subtitles: 'Subtitles',
  calendar: 'Calendar',
  discover: 'Recommendations',
  usenet: 'Usenet',
  torrents: 'Torrents',
  connections: 'Connections',
  storage: 'Storage & Paths',
  users: 'Users & Access',
  companion: 'Connect iOS',
  migration: 'Migration',
  backups: 'Backups & Imports',
  system: 'System Health',
} as const

export type Route = keyof typeof routeLabels

export const routePermissions: Partial<Record<Route, string>> = {
  requests: 'requests.read',
  movies: 'library.read',
  'tv-shows': 'library.read',
  music: 'library.read',
  subtitles: 'subtitles.read',
  calendar: 'library.read',
  discover: 'library.read',
  usenet: 'downloads.read',
  torrents: 'downloads.read',
  connections: 'settings.read',
  storage: 'settings.read',
  migration: 'migration.manage',
  backups: 'backups.manage',
  system: 'monitoring.read',
}

// Each area of the app has its own accent hue, applied through data-section on the shell.
export type Section = 'home' | 'movies' | 'tv' | 'music' | 'subtitles' | 'discover' | 'downloads' | 'system'

export const routeSection: Record<Route, Section> = {
  overview: 'home',
  requests: 'discover',
  movies: 'movies',
  'tv-shows': 'tv',
  music: 'music',
  subtitles: 'subtitles',
  calendar: 'discover',
  discover: 'discover',
  usenet: 'downloads',
  torrents: 'downloads',
  connections: 'system',
  storage: 'system',
  users: 'system',
  companion: 'system',
  migration: 'system',
  backups: 'system',
  system: 'system',
}

export const settingsGroups: { label: string; routes: Route[] }[] = [
  { label: 'Server', routes: ['connections', 'storage'] },
  { label: 'Access', routes: ['users', 'companion'] },
  { label: 'Maintenance', routes: ['system', 'backups', 'migration'] },
]

export const downloadRoutes: Route[] = ['usenet', 'torrents']

export function canAccess(route: Route, can: (permission: string) => boolean) {
  const permission = routePermissions[route]
  return !permission || can(permission)
}

// Deep link that asks a library page to open one item, e.g. #movies?open=<id>.
export function itemLink(route: 'movies' | 'tv-shows' | 'music', id: string) {
  return `#${route}?open=${encodeURIComponent(id)}`
}

export function readRouteQuery() {
  return new URLSearchParams(window.location.hash.split('?')[1] ?? '')
}

// Drops the query once a page has consumed it so closing the item does not reopen it.
export function clearRouteQuery() {
  const [path, query] = window.location.hash.split('?')
  if (query !== undefined) window.history.replaceState(null, '', path)
}

export function routeOf(hash: string) {
  return hash.replace(/^#\/?/, '').split('?')[0]
}
