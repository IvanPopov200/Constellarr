import {
  ActivityIcon,
  CableIcon,
  CalendarDaysIcon,
  CompassIcon,
  DownloadIcon,
  FilmIcon,
  HardDriveIcon,
  HouseIcon,
  ImportIcon,
  InboxIcon,
  MagnetIcon,
  MusicIcon,
  SettingsIcon,
  ShieldCheckIcon,
  SmartphoneIcon,
  TvIcon,
  UsersIcon,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

export type Route =
  | 'overview'
  | 'setup'
  | 'movies'
  | 'tv-shows'
  | 'music'
  | 'calendar'
  | 'requests'
  | 'explore'
  | 'usenet'
  | 'torrents'
  | 'connections'
  | 'storage'
  | 'users'
  | 'companion'
  | 'system'
  | 'backups'
  | 'migration'

type RouteInfo = { label: string; icon: LucideIcon; permission?: string; keywords?: string }

// The single source for every page: the sidebar, tab bar, palette, frames, and document title derive from it.
export const routes: Record<Route, RouteInfo> = {
  setup: { label: 'Setup guide', icon: SettingsIcon, permission: 'migration.manage', keywords: 'onboarding start fresh import' },
  overview: { label: 'Home', icon: HouseIcon, keywords: 'dashboard start overview' },
  movies: { label: 'Movies', icon: FilmIcon, permission: 'library.read', keywords: 'films radarr add' },
  'tv-shows': { label: 'TV shows', icon: TvIcon, permission: 'library.read', keywords: 'series episodes sonarr' },
  music: { label: 'Music', icon: MusicIcon, permission: 'library.read', keywords: 'artists albums lidarr' },
  calendar: { label: 'Calendar', icon: CalendarDaysIcon, permission: 'library.read', keywords: 'schedule upcoming airing releases' },
  explore: { label: 'Explore', icon: CompassIcon, permission: 'library.read', keywords: 'browse trending popular streaming netflix upcoming tmdb watch' },
  requests: { label: 'Requests', icon: InboxIcon, permission: 'requests.approve', keywords: 'ask approve overseerr' },
  usenet: { label: 'Usenet', icon: DownloadIcon, permission: 'downloads.read', keywords: 'downloads queue nzb sabnzbd' },
  torrents: { label: 'Torrents', icon: MagnetIcon, permission: 'downloads.read', keywords: 'downloads queue magnet seeding qbittorrent' },
  connections: { label: 'Connections', icon: CableIcon, permission: 'settings.read', keywords: 'settings indexer nzbgeek usenet metadata omdb tmdb jellyfin musicbrainz ai provider cloud privacy reporting' },
  storage: { label: 'Storage & paths', icon: HardDriveIcon, permission: 'settings.read', keywords: 'settings folders root naming' },
  users: { label: 'Users & access', icon: UsersIcon, keywords: 'settings accounts roles tokens audit password' },
  companion: { label: 'Connect a phone', icon: SmartphoneIcon, keywords: 'settings iphone android phone app device pair qr token' },
  system: { label: 'System health', icon: ActivityIcon, permission: 'monitoring.read', keywords: 'settings alerts events metrics logs' },
  backups: { label: 'Backups & imports', icon: ShieldCheckIcon, permission: 'backups.manage', keywords: 'settings restore database export' },
  migration: { label: 'Migration', icon: ImportIcon, permission: 'migration.manage', keywords: 'settings import sonarr radarr lidarr bazarr' },
}

export const routeIcons = Object.fromEntries(Object.entries(routes).map(([route, info]) => [route, info.icon])) as Record<Route, LucideIcon>

export type NavItem = { id: string; label: string; icon: LucideIcon; routes: Route[] }

const page = (route: Route): NavItem => ({ id: route, label: routes[route].label, icon: routes[route].icon, routes: [route] })

export const libraryRoutes: Route[] = ['movies', 'tv-shows', 'music']
export const downloadRoutes: Route[] = ['usenet', 'torrents']
export const downloadsItem: NavItem = { id: 'downloads', label: 'Downloads', icon: DownloadIcon, routes: downloadRoutes }

export const settingsGroups: { label: string; routes: Route[] }[] = [
  { label: 'Server', routes: ['connections', 'storage'] },
  { label: 'Access', routes: ['users', 'companion'] },
  { label: 'Maintenance', routes: ['system', 'backups', 'migration'] },
]
export const settingsItem: NavItem = { id: 'settings', label: 'Settings', icon: SettingsIcon, routes: settingsGroups.flatMap((group) => group.routes) }

export const navGroups: { label: string; items: NavItem[] }[] = [
  { label: '', items: [page('overview')] },
  { label: 'Library', items: libraryRoutes.map(page) },
  { label: 'Discover', items: [page('explore'), page('calendar'), page('requests')] },
  { label: 'Activity', items: [downloadsItem] },
  { label: 'Settings', items: [settingsItem] },
]

// note marks something to look at, such as an available update, without a count.
export type NavBadge = { active: number; failed: number; note?: string }

export const badgeLabel = (badge: NavBadge) => [badge.active && `${badge.active} active`, badge.failed && `${badge.failed} failed`, badge.note].filter(Boolean).join(', ')

export function canAccess(route: Route, can: (permission: string) => boolean) {
  const permission = routes[route].permission
  return !permission || can(permission)
}

// Narrows an item to the routes this account may open; null when none remain.
export function allowedItem(item: NavItem, can: (permission: string) => boolean) {
  const allowed = item.routes.filter((route) => canAccess(route, can))
  return allowed.length ? { ...item, routes: allowed, href: `#${allowed[0]}` } : null
}

export function groupOf(route: Route) {
  return navGroups.find((group) => group.items.some((item) => item.routes.includes(route)))?.label || 'Pages'
}

// Deep link that asks a library page to open one item, e.g. #movies?open=<id>.
export function itemLink(route: 'movies' | 'tv-shows' | 'music', id: string) {
  return `#${route}?open=${encodeURIComponent(id)}`
}

// A title's subtitles: a movie opens with its subtitle dialog, an episode opens its series.
export function subtitlesHref(video: { kind: string; id: string; seriesId?: string }) {
  return video.kind === 'episode' ? itemLink('tv-shows', video.seriesId ?? '') : `${itemLink('movies', video.id)}&subtitles=1`
}

// Where a download's movie, series, or album lives, so its page can offer another release.
export function jobLinkHref(link: { mediaType: 'movie' | 'tv' | 'music'; libraryId: string }) {
  if (link.mediaType === 'music') return `#music?album=${encodeURIComponent(link.libraryId)}`
  return itemLink(link.mediaType === 'movie' ? 'movies' : 'tv-shows', link.libraryId)
}

// Opens the item's release picker directly when supported, narrowing TV to the linked season when unambiguous.
export function jobReleasesHref(link: { mediaType: 'movie' | 'tv' | 'music'; libraryId: string; episodes?: { season: number; episode: number }[] | null }) {
  const base = jobLinkHref(link)
  if (link.mediaType === 'music') return base
  const seasons = link.mediaType === 'tv' ? [...new Set((link.episodes ?? []).map((ep) => ep.season))] : []
  return `${base}&releases=1${seasons.length === 1 ? `&seasons=${seasons[0]}` : ''}`
}

// A title's page inside Explore by TMDB ID, such as #explore/movie/603, or by IMDb ID, such as #explore/movie/tt0133093.
export const exploreHref = (mediaType: 'movie' | 'tv', id: number | string) => `#explore/${mediaType}/${id}`

export function exploreTitleOf(hash: string) {
  const match = /^#\/?explore\/(movie|tv)\/(\d+|tt\d+)$/.exec(hash.split('?')[0])
  return match ? { kind: match[1] as 'movie' | 'tv', id: match[2].startsWith('tt') ? match[2] : Number(match[2]) } : null
}

export function readRouteQuery() {
  return new URLSearchParams(window.location.hash.split('?')[1] ?? '')
}

// Drops the query once a page has consumed it so closing the item does not reopen it.
export function clearRouteQuery() {
  const [path, query] = window.location.hash.split('?')
  if (query !== undefined) window.history.replaceState(null, '', path)
}

// The page a hash names; anything after a slash, such as an Explore title, belongs to that page.
export function routeOf(hash: string) {
  return hash.replace(/^#\/?/, '').split(/[?/]/)[0]
}
