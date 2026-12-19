import { lazy, Suspense, useEffect, useMemo, useState, useSyncExternalStore } from 'react'
import type { MouseEvent } from 'react'
import { AppShell, DownloadsFrame, SettingsFrame } from '@/components/app-shell'
import { canAccess, routeOf, routes, settingsItem, subtitlesHref, type NavBadge, type Route } from '@/lib/navigation'
import { useAuth } from '@/lib/auth-context'
import { Overview } from '@/components/overview'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { EmptyState, Skeleton, SkeletonRows } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { isRunningJob, needsAttention, request } from '@/lib/api'
import { operationsApi, updatesChanged } from '@/lib/operations-api'
import { patchTorrent, torrentsApi, torrentTopics } from '@/lib/torrents-api'
import { useDownloads, usePoll, useProgress } from '@/lib/use-downloads'

// Pages other than Home load on first visit so the first paint does not wait for every area.
const UsersPage = lazy(() => import('@/components/users-page').then((module) => ({ default: module.UsersPage })))
const CompanionPage = lazy(() => import('@/components/companion-page').then((module) => ({ default: module.CompanionPage })))
const ExplorePage = lazy(() => import('@/components/explore-page').then((module) => ({ default: module.ExplorePage })))
const RequestsPage = lazy(() => import('@/components/requests-page').then((module) => ({ default: module.RequestsPage })))
const CalendarPage = lazy(() => import('@/components/calendar-page').then((module) => ({ default: module.CalendarPage })))
const MigrationPage = lazy(() => import('@/components/migration-page').then((module) => ({ default: module.MigrationPage })))
const DownloadQueue = lazy(() => import('@/components/download-queue').then((module) => ({ default: module.DownloadQueue })))
const DownloadControls = lazy(() => import('@/components/download-controls').then((module) => ({ default: module.DownloadControls })))
const ReleaseSearch = lazy(() => import('@/components/release-search').then((module) => ({ default: module.ReleaseSearch })))
const MoviesPage = lazy(() => import('@/components/movies-page').then((module) => ({ default: module.MoviesPage })))
const TVPage = lazy(() => import('@/components/tv-page').then((module) => ({ default: module.TVPage })))
const MusicPage = lazy(() => import('@/components/music-page').then((module) => ({ default: module.MusicPage })))
const TorrentsPage = lazy(() => import('@/components/torrents-page').then((module) => ({ default: module.TorrentsPage })))
const OperationsPage = lazy(() => import('@/components/operations-page').then((module) => ({ default: module.OperationsPage })))
const BackupPanel = lazy(() => import('@/components/operations-backup-panel').then((module) => ({ default: module.BackupPanel })))
const SetupRoute = lazy(() => import('@/components/setup-guide').then((module) => ({ default: module.SetupRoute })))
const SettingsPage = lazy(() => import('@/components/settings-page').then((module) => ({ default: module.SettingsPage })))

// Stands in for a page while its code loads: a title and rows where the page will draw them.
function PageSkeleton() {
  return (
    <div role="status" aria-label="Loading" className="flex flex-col gap-6">
      <Skeleton className="h-8 w-48" />
      <SkeletonRows rows={6} />
    </div>
  )
}

// Dark is the only theme; mark the document so dark: utilities apply before first paint.
document.documentElement.classList.add('dark')

const routeAliases: Record<string, Route> = { '': 'overview', search: 'movies', downloads: 'usenet', settings: 'connections', discover: 'explore', recommendations: 'explore' }

// Links to the retired Subtitles page open its Wanted list, or the title it named with that title's subtitles.
async function subtitlesRedirect(hash: string) {
  const params = new URLSearchParams(hash.split('?')[1])
  const [kind, id] = [params.get('kind'), params.get('id')]
  if (!id || (kind !== 'movie' && kind !== 'episode')) return '#movies?wanted=subtitles'
  if (kind === 'movie') return subtitlesHref({ kind, id })
  const detail = await request<{ video: { seriesId?: string } }>(`/subtitles/episode/${encodeURIComponent(id)}`).catch(() => null)
  return detail?.video.seriesId ? subtitlesHref({ kind, id, seriesId: detail.video.seriesId }) : '#tv-shows'
}

function readHash() {
  return window.location.hash
}

function subscribeToHash(onStoreChange: () => void) {
  window.addEventListener('hashchange', onStoreChange)
  return () => window.removeEventListener('hashchange', onStoreChange)
}

function skipToContent(event: MouseEvent<HTMLAnchorElement>) {
  event.preventDefault()
  document.getElementById('main-content')?.focus()
}

function Unavailable({ title, description }: { title: string; description: string }) {
  return (
    <div className="flex flex-col gap-2">
      <PageHeader title={title} />
      <EmptyState compact description={description} action={<Button asChild variant="outline"><a href="#overview">Go to Home</a></Button>} />
    </div>
  )
}

// Torrents feed the Downloads badge everywhere and Home's live rail, which polls faster when the stream is closed.
function useTorrents(enabled: boolean, fast: boolean) {
  const { data, setData, error, refresh } = usePoll(torrentsApi.list, () => (fast ? 3_000 : 10_000), enabled, torrentTopics)
  useProgress('torrents', data, patchTorrent, setData, refresh, enabled)
  return data ?? (error ? [] : null)
}

// Whether the server has found a newer release, so navigation can point to System health.
function useUpdateAvailable(enabled: boolean) {
  const [available, setAvailable] = useState(false)
  useEffect(() => {
    if (!enabled) return
    const controller = new AbortController()
    const load = () => void operationsApi.updates(controller.signal).then((updates) => setAvailable(updates.updateAvailable), () => {})
    const changed = (event: Event) => setAvailable((event as CustomEvent<boolean>).detail)
    load()
    const timer = window.setInterval(load, 30 * 60_000)
    window.addEventListener(updatesChanged, changed)
    return () => {
      controller.abort()
      window.clearInterval(timer)
      window.removeEventListener(updatesChanged, changed)
    }
  }, [enabled])
  return enabled && available
}

function App() {
  const { can } = useAuth()
  const { jobs, error, refresh, download, retry, pause, resume, cancel, reject, reorder } = useDownloads(can('downloads.read'))
  const hash = useSyncExternalStore(subscribeToHash, readHash, () => '#overview')
  const path = routeOf(hash)
  const alias = routeAliases[path]
  const known = alias !== undefined || Object.hasOwn(routes, path)
  const route = (alias ?? (known ? path : 'overview')) as Route
  const allowed = canAccess(route, can)
  const torrents = useTorrents(can('downloads.read'), route === 'overview')
  const updateAvailable = useUpdateAvailable(can('monitoring.read'))

  useEffect(() => {
    if (alias && alias !== 'overview') window.history.replaceState(null, '', `#${alias}`)
  }, [alias])

  const badges = useMemo<Record<string, NavBadge>>(() => {
    const all = [...(jobs ?? []), ...(torrents ?? [])]
    // Counts running work the way System health does, so the badge and that page agree.
    const active = (jobs ?? []).filter(isRunningJob).length + (torrents ?? []).filter((torrent) => torrent.status === 'checking' || torrent.status === 'downloading').length
    return { downloads: { active, failed: all.filter(needsAttention).length }, ...(updateAvailable && { settings: { active: 0, failed: 0, note: 'Update available' } }) }
  }, [jobs, torrents, updateAvailable])

  const legacySubtitles = path === 'subtitles'
  useEffect(() => {
    if (!legacySubtitles) return
    let current = true
    void subtitlesRedirect(hash).then((href) => current && window.location.replace(href))
    return () => {
      current = false
    }
  }, [legacySubtitles, hash])

  let page
  if (legacySubtitles) page = <PageSkeleton />
  else if (!known) page = <Unavailable title="Page not found" description="This link does not match any page in Constellarr." />
  else if (!allowed) page = <Unavailable title={`You don’t have access to ${routes[route].label}`} description="Ask an administrator to add the permission to your role." />
  else if (route === 'overview') page = <Overview jobs={jobs} torrents={torrents} error={error} onRetry={retry} />
  else if (route === 'movies') {
    page = (
      <div className="flex flex-col gap-8">
        <MoviesPage />
        {can('downloads.write') && !new URLSearchParams(hash.split('?')[1]).has('open') && (
          <Disclosure title="Search releases directly" description="Find torrents and NZBs by name without adding a movie to the library.">
            <ReleaseSearch jobs={jobs ?? []} torrents={torrents ?? []} onDownload={download} />
          </Disclosure>
        )}
      </div>
    )
  } else if (route === 'tv-shows') page = <TVPage active />
  else if (route === 'music') page = <MusicPage />
  else if (route === 'explore') page = <ExplorePage />
  else if (route === 'requests') page = <RequestsPage />
  else if (route === 'calendar') page = <CalendarPage />
  else if (route === 'usenet' || route === 'torrents') {
    page = (
      <DownloadsFrame route={route}>
        <DownloadControls />
        {route === 'torrents' ? (
          <TorrentsPage />
        ) : (
          <DownloadQueue jobs={jobs} error={error} onRetry={retry} onPause={pause} onResume={resume} onCancel={cancel} onReject={reject} onReorder={reorder} onRefresh={refresh} emptyAction={can('library.read') ? { label: 'Search releases', href: '#movies' } : undefined} />
        )}
      </DownloadsFrame>
    )
  } else if (settingsItem.routes.includes(route)) {
    page = (
      <SettingsFrame route={route} notes={updateAvailable ? { system: 'Update available' } : undefined}>
        {route === 'users' && <UsersPage />}
        {route === 'companion' && <CompanionPage />}
        {route === 'migration' && <MigrationPage />}
        {route === 'system' && <OperationsPage />}
        {route === 'backups' && (
          <div className="flex flex-col gap-6">
            <PageHeader title="Backups & imports" />
            <BackupPanel />
          </div>
        )}
        {(route === 'connections' || route === 'storage') && <SettingsPage section={route} />}
      </SettingsFrame>
    )
  }

  const shell = (
    <>
      <a
        href="#main-content"
        onClick={skipToContent}
        className="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:left-4 focus:z-[60] focus:rounded-md focus:bg-primary focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-primary-foreground"
      >
        Skip to content
      </a>
      <AppShell route={known ? route : null} badges={badges}>
        <Suspense fallback={<PageSkeleton />}>{page}</Suspense>
      </AppShell>
    </>
  )
  if (allowed && known && can('migration.manage') && (route === 'overview' || route === 'setup' || route === 'migration')) {
    return <Suspense fallback={<PageSkeleton />}><SetupRoute key={route} route={route}>{shell}</SetupRoute></Suspense>
  }
  return shell
}

export default App
