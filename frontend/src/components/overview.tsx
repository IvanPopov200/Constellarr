import { useEffect, useState } from 'react'
import {
  ArrowRightIcon,
  CircleAlertIcon,
  CircleCheckIcon,
  InboxIcon,
  MoonIcon,
  PlugZapIcon,
  SearchIcon,
  ShieldAlertIcon,
  SunIcon,
  SunriseIcon,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { DownloadQueue } from '@/components/download-queue'
import { ComingUp, LibraryTiles, RecentlyAdded, type Live } from '@/components/home-rails'
import { SourcesCard } from '@/components/sources-card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { EmptyState, Skeleton } from '@/components/ui/feedback'
import { PageHeader, SectionHeader } from '@/components/ui/page'
import { api, errorMessage, isActiveJob, type Job } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, isoDay } from '@/lib/discovery-api'
import { moviesApi } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'
import { tvApi } from '@/lib/tv-api'
import { cn } from 'cn'

const refreshMs = 20_000
const upcomingDays = 14

const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`

// Loads once, then again on a slow interval while the tab is visible and when a library page reports changes.
function useLive<T>(load: (signal: AbortSignal) => Promise<T>, enabled: boolean): Live<T> {
  const [state, setState] = useState<{ data: T | null; error: string }>({ data: null, error: '' })
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    if (!enabled) return
    const controller = new AbortController()
    const refresh = async () => {
      if (document.visibilityState !== 'visible') return
      try {
        setState({ data: await load(controller.signal), error: '' })
      } catch (cause) {
        if (!controller.signal.aborted) setState((current) => ({ ...current, error: errorMessage(cause) }))
      }
    }
    void refresh()
    const timer = window.setInterval(refresh, refreshMs)
    window.addEventListener('movies-changed', refresh)
    return () => {
      controller.abort()
      window.clearInterval(timer)
      window.removeEventListener('movies-changed', refresh)
    }
  }, [load, enabled, attempt])

  return { ...state, loading: state.data === null && !state.error, retry: () => setAttempt((count) => count + 1) }
}

function loadUpcoming(signal: AbortSignal) {
  const from = new Date()
  const to = new Date()
  to.setDate(to.getDate() + upcomingDays)
  return discoveryApi.calendar({ from: isoDay(from), to: isoDay(to) }, signal)
}

function greeting(now: Date) {
  const hour = now.getHours()
  if (hour >= 5 && hour < 12) return { text: 'Good morning', icon: SunriseIcon }
  if (hour >= 12 && hour < 18) return { text: 'Good afternoon', icon: SunIcon }
  return { text: 'Good evening', icon: MoonIcon }
}

type Attention = {
  id: string
  tone: 'destructive' | 'warning' | 'info'
  icon: LucideIcon
  title: string
  detail: string
  href?: string
  action?: string
  job?: Job
}

const toneClasses = {
  destructive: 'bg-destructive/12 text-destructive',
  warning: 'bg-warning/12 text-warning',
  info: 'bg-info/12 text-info',
}

function AttentionRow({ item, retrying, onRetry }: { item: Attention; retrying: boolean; onRetry?: (job: Job) => void }) {
  const Icon = item.icon
  const { job } = item
  return (
    <li className="flex items-start gap-3 py-3 first:pt-0 last:pb-0">
      <span className={cn('mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg', toneClasses[item.tone])}>
        <Icon aria-hidden="true" className="size-4" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="text-[13.5px] leading-snug font-medium break-words">{item.title}</p>
        <p className="mt-0.5 line-clamp-2 text-xs leading-relaxed text-muted-foreground">{item.detail}</p>
      </div>
      {job && onRetry && (
        <Button size="xs" variant="outline" disabled={retrying} onClick={() => onRetry(job)}>
          {retrying ? 'Retrying…' : 'Retry'}
        </Button>
      )}
      {item.href && (
        <Button asChild size="xs" variant="outline">
          <a href={item.href}>{item.action}</a>
        </Button>
      )}
    </li>
  )
}

function NeedsAttention({ items, total, loading, onRetry }: {
  items: Attention[]
  total: number
  loading: boolean
  onRetry: (job: Job) => Promise<void>
}) {
  const { can } = useAuth()
  const canRetry = can(accessPermissions.downloadsWrite)
  const [retrying, setRetrying] = useState<string | null>(null)
  const [failure, setFailure] = useState('')

  const retry = async (job: Job) => {
    setRetrying(job.id)
    setFailure('')
    try {
      await onRetry(job)
    } catch (cause) {
      setFailure(errorMessage(cause))
    } finally {
      setRetrying(null)
    }
  }

  return (
    <section id="needs-attention" aria-label="Needs attention" className="flex scroll-mt-20 flex-col gap-3">
      <SectionHeader title="Needs attention" action={total > 0 && <Badge variant="warning">{total}</Badge>} />
      <Card size="sm">
        <CardContent>
          {loading ? (
            <div aria-busy="true" className="flex flex-col gap-3">
              <Skeleton className="h-9 w-full" />
              <Skeleton className="h-9 w-3/4" />
            </div>
          ) : items.length === 0 ? (
            <div className="flex items-center gap-3">
              <span className="grid size-9 shrink-0 place-items-center rounded-xl bg-success/12 text-success">
                <CircleCheckIcon aria-hidden="true" className="size-[18px]" />
              </span>
              <div>
                <p className="text-sm font-medium">Everything is running smoothly</p>
                <p className="text-xs text-muted-foreground">No failed downloads, waiting requests, or sources to set up.</p>
              </div>
            </div>
          ) : (
            <ul className="flex flex-col divide-y divide-border">
              {items.map((item) => (
                <AttentionRow key={item.id} item={item} retrying={retrying === item.id} onRetry={canRetry ? retry : undefined} />
              ))}
            </ul>
          )}
          {failure && <p role="alert" className="text-[13px] text-destructive">{failure}</p>}
        </CardContent>
      </Card>
    </section>
  )
}

export function Overview({
  jobs,
  error,
  onRetry,
  onPause,
  onResume,
  onCancel,
  onRefresh,
}: {
  jobs: Job[] | null
  error: string | null
  onRetry: (job: Job) => Promise<void>
  onPause: (job: Job) => Promise<void>
  onResume: (job: Job) => Promise<void>
  onCancel: (job: Job) => Promise<void>
  onRefresh: () => void
}) {
  const { can, user } = useAuth()
  const canLibrary = can(accessPermissions.libraryRead)
  const canDownloads = can(accessPermissions.downloadsRead)
  const canSettings = can(accessPermissions.settingsRead)
  const canRequests = can('requests.read')

  const movies = useLive(moviesApi.list, canLibrary)
  const series = useLive(tvApi.list, canLibrary)
  const artists = useLive(musicApi.artists, canLibrary)
  const upcoming = useLive(loadUpcoming, canLibrary)
  const sources = useLive(api.getSources, canSettings)
  const requests = useLive(discoveryApi.listRequests, canRequests)

  const now = new Date()
  const { text, icon } = greeting(now)
  const title = user?.name ? `${text}, ${user.name}` : text
  const date = now.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' })

  // Nothing on this page is readable for a role without library, downloads, or settings grants.
  if (!canLibrary && !canDownloads && !canSettings) {
    return (
      <div className="flex flex-col gap-8">
        <PageHeader eyebrow={date} icon={icon} title={title} description="Your account is signed in, but it cannot see anything yet." />
        <EmptyState
          icon={ShieldAlertIcon}
          title="Welcome to Constellarr"
          description="Your account does not include library, download, or server settings access yet. Ask an administrator to assign a role with the permissions you need."
          className="max-w-2xl"
        />
      </div>
    )
  }

  const failed = canDownloads ? (jobs ?? []).filter((job) => job.status === 'failed') : []
  const items: Attention[] = failed.slice(0, 3).map((job) => ({ id: job.id, tone: 'destructive', icon: CircleAlertIcon, title: job.title, detail: job.error || 'The download failed.', job }))
  if (failed.length > 3) {
    items.push({ id: 'failed-more', tone: 'destructive', icon: CircleAlertIcon, title: `${failed.length - 3} more failed downloads`, detail: 'Open the downloads queue to retry them.', href: '#usenet', action: 'Open' })
  }
  const failedRows = items.length
  const configured = canSettings ? sources.data : null
  if (configured && !configured.indexer.configured) {
    items.push({ id: 'indexer', tone: 'warning', icon: PlugZapIcon, title: `${configured.indexer.name} is not configured`, detail: 'Release searches need an indexer.', href: '#connections', action: 'Set up' })
  }
  if (configured && !configured.usenet.configured) {
    items.push({ id: 'usenet', tone: 'warning', icon: PlugZapIcon, title: `${configured.usenet.name} is not configured`, detail: 'Downloads need a Usenet provider.', href: '#connections', action: 'Set up' })
  }
  const pending = canRequests && requests.data?.canApprove ? (requests.data.requests ?? []).filter((request) => request.status === 'pending').length : 0
  if (pending > 0) {
    items.push({ id: 'requests', tone: 'info', icon: InboxIcon, title: `${plural(pending, 'request')} waiting for review`, detail: 'Approve or reject them to keep requests moving.', href: '#requests', action: 'Review' })
  }
  const attentionTotal = failed.length + items.length - failedRows
  const attentionLoading = (canDownloads && jobs === null && !error) || (canSettings && sources.loading) || (canRequests && requests.loading)

  const parts: string[] = []
  if (canDownloads && jobs) {
    const active = jobs.filter(isActiveJob).length
    parts.push(active ? `${plural(active, 'download')} running` : 'nothing downloading')
  }
  if (canLibrary && upcoming.data) {
    const weekEnd = new Date()
    weekEnd.setDate(weekEnd.getDate() + 6)
    const thisWeek = (upcoming.data.entries ?? []).filter((entry) => entry.date.slice(0, 10) <= isoDay(weekEnd))
    const episodes = thisWeek.filter((entry) => entry.mediaType === 'tv').length
    if (episodes) parts.push(`${plural(episodes, 'episode')} airing this week`)
    if (thisWeek.length > episodes) parts.push(`${plural(thisWeek.length - episodes, 'new release')} this week`)
    if (thisWeek.length === 0) parts.push('nothing scheduled this week')
  }
  if (configured?.indexer.configured && configured.usenet.configured) parts.push('all sources configured')

  const jumpToAttention = () =>
    document.getElementById('needs-attention')?.scrollIntoView({ block: 'start', behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })
  const summary =
    parts.length > 0 || attentionTotal > 0 ? (
      <span className="block first-letter:uppercase">
        {parts.join(' · ')}
        {attentionTotal > 0 && (
          <>
            {parts.length > 0 && ' · '}
            <button type="button" onClick={jumpToAttention} className="rounded-sm font-medium text-warning underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none">
              {attentionTotal === 1 ? '1 item needs' : `${attentionTotal} items need`} attention
            </button>
          </>
        )}
      </span>
    ) : (
      'Here is what is happening on your server.'
    )

  // Active downloads first so the compact queue always shows what is running.
  const queue = jobs && [...jobs.filter(isActiveJob), ...jobs.filter((job) => !isActiveJob(job))]

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-6">
        <PageHeader
          eyebrow={date}
          icon={icon}
          title={title}
          description={summary}
          actions={
            canLibrary ? (
              <Button onClick={() => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true }))}>
                <SearchIcon data-icon="inline-start" />
                Search library
                <kbd className="ml-1 rounded bg-primary-foreground/15 px-1.5 py-0.5 font-sans text-[11px] font-semibold max-sm:hidden">⌘K</kbd>
              </Button>
            ) : undefined
          }
        />
        {canLibrary && <LibraryTiles movies={movies} series={series} artists={artists} />}
      </div>

      {canLibrary && (
        <>
          <ComingUp live={upcoming} />
          <RecentlyAdded movies={movies} series={series} />
        </>
      )}

      <div className="grid grid-cols-1 items-start gap-8 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        {canDownloads && (
          <section aria-label="Activity" className="flex flex-col gap-3">
            <SectionHeader
              title="Activity"
              action={
                <Button asChild variant="ghost" size="sm">
                  <a href="#usenet">
                    Open downloads
                    <ArrowRightIcon data-icon="inline-end" />
                  </a>
                </Button>
              }
            />
            <DownloadQueue
              jobs={queue}
              error={error}
              onRetry={onRetry}
              onPause={onPause}
              onResume={onResume}
              onCancel={onCancel}
              onRefresh={onRefresh}
              title="Recent downloads"
              description="Active downloads first. Pause, resume, or cancel from here."
              limit={4}
              emptyAction={{ label: 'Search the library', href: '#movies' }}
            />
          </section>
        )}
        <div className={cn('flex flex-col gap-8', !canDownloads && 'xl:max-w-2xl')}>
          <NeedsAttention items={items} total={attentionTotal} loading={attentionLoading} onRetry={onRetry} />
          {canSettings && <SourcesCard live={sources} />}
        </div>
      </div>
    </div>
  )
}
