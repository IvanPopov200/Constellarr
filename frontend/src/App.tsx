import { useEffect, useMemo, useSyncExternalStore } from 'react'
import type { MouseEvent } from 'react'
import { SparklesIcon } from 'lucide-react'
import { AppShell, DownloadsFrame, SettingsFrame } from '@/components/app-shell'
import { routeLabels, routePermissions, routeOf, settingsGroups, type Route } from '@/lib/navigation'
import { useAuth } from '@/lib/auth-context'
import { routeIcons } from '@/lib/route-icons'
import { UsersPage } from '@/components/users-page'
import { CompanionPage } from '@/components/companion-page'
import { RequestsPage } from '@/components/requests-page'
import { CalendarPage } from '@/components/calendar-page'
import { RecommendationsPanel } from '@/components/recommendations-panel'
import { AISettings } from '@/components/recommendations-ai-settings'
import { MigrationPage } from '@/components/migration-page'
import { DownloadQueue } from '@/components/download-queue'
import { DownloadControls } from '@/components/download-controls'
import { Overview } from '@/components/overview'
import { ReleaseSearch } from '@/components/release-search'
import { MoviesPage } from '@/components/movies-page'
import { TVPage } from '@/components/tv-page'
import { MusicPage, MusicSettings } from '@/components/music-page'
import { SubtitlesPage } from '@/components/subtitles-page'
import { TorrentsPage } from '@/components/torrents-page'
import { OperationsPage } from '@/components/operations-page'
import { BackupPanel } from '@/components/operations-backup-panel'
import { SettingsPage } from '@/components/settings-page'
import { Disclosure } from '@/components/ui/disclosure'
import { PageHeader } from '@/components/ui/page'
import { isActiveJob } from '@/lib/api'
import { useDownloads } from '@/lib/use-downloads'

// Dark is the only theme; mark the document so dark: utilities apply before first paint.
document.documentElement.classList.add('dark')

const routeIds = Object.keys(routeLabels) as Route[]
const routeAliases: Record<string, Route> = { search: 'movies', downloads: 'usenet', settings: 'connections', recommendations: 'discover' }
const settingsRoutes = new Set<Route>(settingsGroups.flatMap((group) => group.routes))

function readHash() {
  return window.location.hash
}

function readRoute(hash: string): Route {
  const path = routeOf(hash)
  const value = routeAliases[path] ?? path
  return routeIds.includes(value as Route) ? (value as Route) : 'overview'
}

function subscribeToHash(onStoreChange: () => void) {
  window.addEventListener('hashchange', onStoreChange)
  return () => window.removeEventListener('hashchange', onStoreChange)
}

function skipToContent(event: MouseEvent<HTMLAnchorElement>) {
  event.preventDefault()
  document.getElementById('main-content')?.focus()
}

function App() {
  const { can } = useAuth()
  const { jobs, error, refresh, download, retry, pause, resume, cancel } = useDownloads(can('downloads.read'))
  const hash = useSyncExternalStore(subscribeToHash, readHash, () => '#overview')
  const requestedRoute = readRoute(hash)
  const permission = routePermissions[requestedRoute]
  const route = permission && !can(permission) ? 'overview' : requestedRoute

  useEffect(() => {
    if (routeOf(hash) !== route) {
      window.history.replaceState(null, '', `#${route}`)
    }
  }, [hash, route])

  const activeDownloads = jobs?.filter(isActiveJob).length ?? 0
  const settingsSection = route === 'connections' || route === 'storage' ? route : null
  const subtitleTarget = useMemo(() => {
    const params = new URLSearchParams(hash.split('?')[1])
    const kind = params.get('kind')
    const id = params.get('id')
    return (kind === 'movie' || kind === 'episode') && id
      ? { kind, id, mode: 'search' as const }
      : undefined
  }, [hash])

  const settingsContent = (
    <>
      {route === 'users' && <UsersPage />}
      {route === 'companion' && <CompanionPage />}
      {route === 'migration' && <MigrationPage />}
      {route === 'system' && <OperationsPage />}
      {route === 'backups' && <div className="space-y-6">
        <PageHeader eyebrow="Maintenance" icon={routeIcons.backups} title="Backups & imports" description="Back up, import, and restore your server configuration and library database." />
        <BackupPanel />
      </div>}
      {settingsSection && can('settings.read') && <div className="space-y-8">
        <SettingsPage section={settingsSection} />
        <MusicSettings section={settingsSection} />
        {settingsSection === 'connections' && <AISettings />}
      </div>}
    </>
  )

  return (
    <>
      <a
        href="#main-content"
        onClick={skipToContent}
        className="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:left-4 focus:z-[60] focus:rounded-md focus:bg-primary focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-primary-foreground"
      >
        Skip to content
      </a>
      <AppShell route={route} activeDownloads={activeDownloads}>
        {route === 'overview' && (
          <Overview jobs={jobs} error={error} onRetry={retry} onPause={pause} onResume={resume} onCancel={cancel} onRefresh={refresh} />
        )}

        {can('library.read') && <div hidden={route !== 'movies'} inert={route !== 'movies'}>
          <div className="flex flex-col gap-8">
            <MoviesPage />
            {can('downloads.write') && <Disclosure title="Search an NZB release directly" description="Find a release by name without adding a movie to the library.">
              <ReleaseSearch jobs={jobs ?? []} onDownload={download} />
            </Disclosure>}
          </div>
        </div>}

        {can('library.read') && <div hidden={route !== 'tv-shows'} inert={route !== 'tv-shows'}>
          <TVPage active={route === 'tv-shows'} />
        </div>}

        {route === 'requests' && <RequestsPage />}
        {route === 'calendar' && <CalendarPage />}
        {route === 'discover' && <div className="flex flex-col gap-6">
          <PageHeader
            eyebrow="Discover"
            icon={SparklesIcon}
            title="Recommendations"
            description="Suggestions from your AI provider, checked against the metadata catalog before you add them."
          />
          <RecommendationsPanel />
        </div>}
        {route === 'music' && <MusicPage />}
        {route === 'subtitles' && <SubtitlesPage key={hash} target={subtitleTarget} />}

        {(route === 'usenet' || route === 'torrents') && <DownloadsFrame route={route}>
          <DownloadControls />
          {route === 'torrents' && <TorrentsPage />}
          {route === 'usenet' && <DownloadQueue
            jobs={jobs}
            error={error}
            onRetry={retry}
            onPause={pause}
            onResume={resume}
            onCancel={cancel}
            onRefresh={refresh}
            emptyAction={can('library.read') ? { label: 'Search releases', href: '#movies' } : undefined}
          />}
        </DownloadsFrame>}

        {settingsRoutes.has(route) && <SettingsFrame route={route}>{settingsContent}</SettingsFrame>}
      </AppShell>
    </>
  )
}

export default App
