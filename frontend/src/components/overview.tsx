import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { CheckIcon, CircleAlertIcon, HardDriveIcon, InboxIcon, PlugIcon } from 'lucide-react'
import { ComingUp, Rail, railCard, RecentlyAdded, RailSkeleton, SeeAll, type Live } from '@/components/home-rails'
import { Button } from '@/components/ui/button'
import { EmptyState, Skeleton } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { PosterCard } from '@/components/ui/media'
import { PageHeader, SectionHeader } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { toast } from '@/components/ui/toast'
import { api, errorMessage, isActiveJob, needsAttention, type Job } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, isoDay, requestState } from '@/lib/discovery-api'
import { formatBytes } from '@/lib/format'
import { moviesApi, type Movie } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'
import { itemLink, jobLinkHref } from '@/lib/navigation'
import { downloadStarted, storageChosen } from '@/lib/setup'
import { torrentsApi, type TorrentJob } from '@/lib/torrents-api'
import { tvApi, type Series } from '@/lib/tv-api'
import { usePolicy } from '@/lib/use-downloads'
import { cn } from 'cn'

const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)
const plural = (count: number, word: string, many = `${word}s`) => `${count.toLocaleString()} ${count === 1 ? word : many}`

// Keeps the last good data on screen while it refreshes on an interval, and reloads when a library page reports a change.
function useLive<T>(load: (signal: AbortSignal) => Promise<T>, enabled: boolean, intervalMs = 30_000): Live<T> {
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
    const timer = window.setInterval(refresh, intervalMs)
    window.addEventListener('movies-changed', refresh)
    window.addEventListener('tv-changed', refresh)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      controller.abort()
      window.clearInterval(timer)
      window.removeEventListener('movies-changed', refresh)
      window.removeEventListener('tv-changed', refresh)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [load, enabled, intervalMs, attempt])

  return { ...state, loading: enabled && state.data === null && !state.error, retry: () => setAttempt((count) => count + 1) }
}

function loadUpcoming(signal: AbortSignal) {
  const to = new Date()
  to.setDate(to.getDate() + 14)
  return discoveryApi.calendar({ from: isoDay(new Date()), to: isoDay(to) }, signal)
}

type Match = { title: string; detail: string; poster?: string; kind: 'movie' | 'tv'; href?: string }

const words = (value: string) => value.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase().replace(/[^a-z0-9]+/g, ' ').trim()

// Downloads carry only a release name, so pair them with library titles by their leading words.
function matchRelease(release: string, movies: Movie[], series: Series[]): Match {
  const name = `${words(release)} `
  const episode = /\bs(\d{1,2})e(\d{1,3})\b/.exec(name)
  const code = episode ? `S${episode[1].padStart(2, '0')}E${episode[2].padStart(2, '0')}` : ''
  let best: (Match & { key: number }) | null = null
  for (const movie of movies) {
    const key = words(`${movie.metadata.title} ${movie.metadata.year}`)
    if (name.startsWith(`${key} `) && key.length > (best?.key ?? 0)) best = { key: key.length, title: movie.metadata.title, detail: '', poster: movie.metadata.poster, kind: 'movie', href: itemLink('movies', movie.id) }
  }
  for (const show of episode ? series : []) {
    const key = words(show.metadata.title)
    if (name.startsWith(`${key} `) && key.length > (best?.key ?? 0)) best = { key: key.length, title: show.metadata.title, detail: code, poster: show.metadata.poster, kind: 'tv', href: itemLink('tv-shows', show.id) }
  }
  if (best) return best
  const tokens = release.split(/[._\s]+/)
  const stop = tokens.findIndex((token, index) => index > 0 && /^((19|20)\d{2}|s\d+e\d+|s\d+|\d{3,4}p)$/i.test(token))
  return { title: tokens.slice(0, stop > 0 ? stop : 4).join(' '), detail: code, kind: episode ? 'tv' : 'movie' }
}

type Transfer = { id: string; release: string; status: string; done: number; total: number; rate?: number; fallback: string }

const stages: Record<string, string> = { queued: 'Queued', metadata: 'Finding peers', checking: 'Checking', verifying: 'Verifying', repairing: 'Repairing', extracting: 'Extracting' }

// held names a global pause or disk-space hold, which keeps queued and downloading work waiting.
function transferState(transfer: Transfer, held: string) {
  if (held && (transfer.status === 'queued' || transfer.status === 'downloading')) return { text: held, progress: undefined }
  const percent = transfer.total > 0 ? Math.floor((transfer.done / transfer.total) * 100) : null
  if (transfer.status === 'paused') return { text: percent ? `Paused at ${percent}%` : 'Paused', progress: undefined }
  if (transfer.status !== 'downloading') return { text: stages[transfer.status] ?? transfer.status, progress: transfer.status === 'queued' ? undefined : null }
  const size = transfer.rate ? `${formatBytes(transfer.rate)}/s` : transfer.total ? formatBytes(transfer.total) : ''
  return { text: [percent !== null && `${percent}%`, size].filter(Boolean).join(' · ') || 'Starting', progress: percent }
}

function Downloading({ transfers, held, movies, series }: { transfers: Transfer[]; held: string; movies: Movie[]; series: Series[] }) {
  if (transfers.length === 0) return null
  return (
    <Rail title="Queue" count={transfers.length} action={<SeeAll href="#usenet">All downloads</SeeAll>}>
      {transfers.map((transfer) => {
        const match = matchRelease(transfer.release, movies, series)
        const state = transferState(transfer, held)
        const meta = [match.detail, state.text].filter(Boolean).join(' · ')
        return (
          <PosterCard
            key={transfer.id}
            className={railCard}
            title={match.title}
            poster={match.poster}
            kind={match.kind}
            meta={<span className="figures truncate">{meta}</span>}
            progress={state.progress === undefined ? undefined : { value: state.progress, label: `${match.title}: ${meta}` }}
            onOpen={() => (window.location.hash = match.href ?? transfer.fallback)}
          />
        )
      })}
    </Rail>
  )
}

function RetryButton({ job, title, onRetry }: { job: Job; title: string; onRetry: (job: Job) => Promise<void> }) {
  const [busy, setBusy] = useState(false)
  const retry = async () => {
    setBusy(true)
    try {
      await onRetry(job)
      toast(`Retrying ${title}`)
    } catch (cause) {
      toast(`${title} could not be retried: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }
  return (
    <Button size="sm" variant="outline" onClick={() => void retry()} aria-label={`Retry ${title}`} busy={busy}>
      Retry
    </Button>
  )
}

type Attention = { id: string; title: string; detail: string; leading: ReactNode; href: string; trailing?: ReactNode }

const thumb = (match: Match) => <Poster src={match.poster} title={match.title} kind={match.kind} width={32} className="aspect-[2/3] w-8 rounded-[4px]" />
const mark = (Icon: typeof PlugIcon, tone: string) => <span className="grid w-8 place-items-center"><Icon aria-hidden="true" className={cn('size-4', tone)} /></span>

function NeedsAttention({ items }: { items: Attention[] }) {
  if (items.length === 0) return null
  return (
    <section aria-label="Needs attention" className="flex flex-col gap-3">
      <SectionHeader title="Needs attention" />
      <List>
        {items.map((item) => (
          <ListRow key={item.id} href={item.href} title={item.title} subtitle={<span className="line-clamp-2">{item.detail}</span>} wrap leading={item.leading} trailing={item.trailing} chevron={!item.trailing} />
        ))}
      </List>
    </section>
  )
}

// Missing-segment failures get a short form.
function failureReason(error: string) {
  const missing = /(\d+) missing segment/.exec(error)
  if (missing) return `Missing ${plural(Number(missing[1]), 'segment')} · ${error.includes('no PAR2') ? 'no repair data' : 'repair failed'}`
  return sentence(error) || 'The download failed.'
}

type Step = { id: string; title: string; detail: string; href: string; action: string; done: boolean }

// A fresh install gets an ordered checklist instead of empty widgets; the next step's button is the only emphasis and its detail is never cut off.
function SetupChecklist({ steps, canMigrate }: { steps: Step[]; canMigrate: boolean }) {
  const next = steps.find((step) => !step.done)
  const done = steps.filter((step) => step.done).length
  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <PageHeader title="Set up Constellarr" count={`${done} of ${steps.length}`} actions={canMigrate && <Button asChild size="sm" variant="outline"><a href="#migration">Import from existing apps</a></Button>} />
      <List>
        {steps.map((step, index) => (
          <ListRow
            key={step.id}
            href={step === next ? undefined : step.href}
            title={step.title}
            subtitle={step.done ? 'Done' : <span className={cn(step !== next && 'line-clamp-2')}>{step.detail}</span>}
            wrap
            className={cn(step.done && 'text-muted-foreground')}
            leading={
              <span aria-hidden="true" className={cn('figures grid size-6 place-items-center rounded-full text-xs font-medium', !step.done && 'border border-border-strong', step === next ? 'text-foreground' : 'text-muted-foreground')}>
                {step.done ? <CheckIcon className="size-4" /> : index + 1}
              </span>
            }
            trailing={step === next ? <Button asChild size="sm"><a href={step.href}>{step.action}</a></Button> : undefined}
            chevron={step !== next}
          />
        ))}
      </List>
    </div>
  )
}

// One neutral placeholder shaped like Home until every list it depends on has answered, so the layout swaps once.
function HomeSkeleton() {
  return (
    <div aria-busy="true" aria-label="Loading Home" className="flex flex-col gap-10">
      <div>
        <Skeleton className="h-9 w-36" />
        <Skeleton className="mt-3 h-3.5 w-52" />
      </div>
      <div className="flex flex-col gap-3">
        <Skeleton className="h-4 w-32" />
        <div className="flex gap-3 overflow-hidden sm:gap-4">
          <RailSkeleton />
        </div>
      </div>
    </div>
  )
}

function RequesterHome() {
  const requests = useLive(discoveryApi.listRequests, true)
  const mine = requests.data?.requests ?? []
  return (
    <div className="flex flex-col gap-8">
      <PageHeader title="Home" actions={<Button asChild><a href="#requests">Request something</a></Button>} />
      {requests.loading ? (
        <Rail title="Your requests" count={0}><RailSkeleton count={6} /></Rail>
      ) : mine.length === 0 ? (
        <EmptyState title="No requests yet" description="Ask for a movie, series, or album and follow it here until it is ready to watch." />
      ) : (
        <Rail title="Your requests" count={mine.length} action={<SeeAll href="#requests">All requests</SeeAll>}>
          {mine.slice(0, 16).map((request) => (
            <PosterCard key={request.id} className={railCard} title={request.title} poster={request.poster} kind={request.mediaType} square={request.mediaType === 'music'} meta={requestState(request, false).label} onOpen={() => (window.location.hash = 'requests')} />
          ))}
        </Rail>
      )}
    </div>
  )
}

const activeTorrent = new Set(['queued', 'metadata', 'checking', 'downloading', 'paused'])
const settled = (live: Live<unknown>) => live.data !== null || Boolean(live.error)

export function Overview({ jobs, torrents, error, onRetry }: { jobs: Job[] | null; torrents: TorrentJob[] | null; error: string | null; onRetry: (job: Job) => Promise<void> }) {
  const { can } = useAuth()
  const canLibrary = can('library.read')
  const canDownloads = can('downloads.read')
  const canSettings = can('settings.read')
  const canRequests = can('requests.read')

  const movies = useLive(moviesApi.list, canLibrary)
  const series = useLive(tvApi.list, canLibrary)
  const artists = useLive(musicApi.artists, canLibrary)
  const upcoming = useLive(loadUpcoming, canLibrary, 300_000)
  const sources = useLive(api.getSources, canSettings)
  const torrentSources = useLive(torrentsApi.listSources, canSettings)
  const requests = useLive(discoveryApi.listRequests, canRequests)
  const libraries = [movies, series, artists]
  // A list that failed to load is unknown, not empty or full. The install is fresh while every list that loaded is empty,
  // or, for someone who can download, until the first download starts.
  const loaded = libraries.filter((live) => live.data !== null)
  const libraryKnown = !canLibrary || libraries.every(settled)
  const empty = loaded.every((live) => live.data?.length === 0)
  const library = { movies: movies.data ?? [], series: series.data ?? [], artists: artists.data ?? [] }
  const waiting = canDownloads && jobs !== null && torrents !== null && !downloadStarted(library, [...jobs, ...torrents])
  const fresh = canLibrary && libraryKnown && loaded.length > 0 && (empty || waiting)
  const movieConfig = useLive(moviesApi.config, canSettings && canLibrary && (!libraryKnown || fresh), 15_000)
  const storage = useLive(api.getDownloadStorage, canSettings && canLibrary && (!libraryKnown || fresh), 15_000)
  const effective = usePolicy(canDownloads).snapshot?.effective

  if (!canLibrary && !canDownloads && !canSettings) {
    if (canRequests) return <RequesterHome />
    return <EmptyState title="Nothing to show yet" description="Your role doesn’t include library, download, or settings access. Ask an administrator to add one." />
  }

  const sourcesData = sources.data
  const hasTorrentIndexer = torrentSources.data?.some((source) => source.enabled)
  const config = movieConfig.data
  const ready = libraryKnown && (!canSettings || (settled(sources) && settled(torrentSources))) && (!canRequests || settled(requests)) && (!canDownloads || ((jobs !== null || error !== null) && torrents !== null))
  if (!ready || (fresh && canSettings && (!settled(movieConfig) || !settled(storage)))) return <HomeSkeleton />
  if (fresh) {
    const steps: Step[] = [
      ...(canSettings
        ? [{
            id: 'sources',
            title: 'Connect download sources',
            detail: 'Add a torrent indexer, a Usenet indexer and news server, or both.',
            href: '#connections',
            action: 'Connect sources',
            done: Boolean(hasTorrentIndexer || (sourcesData?.indexer.configured && sourcesData.usenet.configured)),
          }]
        : []),
      ...(config
        ? [
            { id: 'metadata', title: 'Connect movie and TV metadata', detail: 'Titles, posters, and release dates for your library.', href: '#connections', action: 'Configure', done: config.metadataConfigured },
            {
              id: 'storage',
              title: 'Choose where media is stored',
              detail: config.rootFolders.length ? `Media goes to ${config.rootFolders[0].path}, inside Constellarr’s data folder. Choose your library folders.` : 'Library folders for movies, series, and music.',
              href: '#storage',
              action: 'Choose folders',
              done: storageChosen(config.rootFolders.map((root) => root.path), storage.data?.directory),
            },
          ]
        : []),
      { id: 'title', title: 'Add your first title', detail: 'Search for a movie and add it to your library.', href: '#movies', action: 'Add a movie', done: !empty },
      { id: 'download', title: 'Download your first title', detail: 'Monitored titles wait in Wanted until you choose a release or turn on automatic downloads.', href: '#movies', action: 'Open Movies', done: false },
    ]
    return <SetupChecklist steps={steps} canMigrate={can('migration.manage')} />
  }

  const movieList = movies.data ?? []
  const seriesList = series.data ?? []
  const transfers: Transfer[] = [
    ...(canDownloads ? (jobs ?? []).filter(isActiveJob) : []).map((job) => ({ id: `usenet-${job.id}`, release: job.title, status: job.status, done: job.bytesDone, total: job.bytesTotal, rate: job.bytesPerSecond, fallback: '#usenet' })),
    ...(torrents ?? []).filter((torrent) => activeTorrent.has(torrent.status)).map((torrent) => ({ id: `torrent-${torrent.id}`, release: torrent.title || torrent.name, status: torrent.status, done: torrent.bytesDone, total: torrent.bytesTotal, rate: torrent.downloadRate, fallback: '#torrents' })),
  ]

  const attention: Attention[] = []
  if (canDownloads && effective?.held) attention.push({ id: 'disk', title: 'Downloads paused for disk space', detail: sentence(effective.reason), leading: mark(HardDriveIcon, 'text-signal'), href: '#usenet' })
  const failed = canDownloads ? (jobs ?? []).filter(needsAttention) : []
  for (const job of failed.slice(0, 3)) {
    const match = matchRelease(job.title, movieList, seriesList)
    const title = [match.title, match.detail].filter(Boolean).join(' · ')
    // Missing articles without enough repair data fail the same way again, so the title's page offers another release.
    const another = job.link && /missing segment/.test(job.error ?? '') ? jobLinkHref(job.link) : ''
    const trailing = !can('downloads.write') ? undefined : another ? (
      <Button asChild size="sm" variant="outline">
        <a href={another} aria-label={`Choose release for ${title}`}>Choose release</a>
      </Button>
    ) : (
      <RetryButton job={job} title={title} onRetry={onRetry} />
    )
    attention.push({ id: job.id, title, detail: failureReason(job.error ?? ''), leading: thumb(match), href: another || '#usenet', trailing })
  }
  if (failed.length > 3) attention.push({ id: 'failed-more', title: `${plural(failed.length - 3, 'more failed download')}`, detail: 'Open the download queue to retry them or choose another release.', leading: mark(CircleAlertIcon, 'text-destructive'), href: '#usenet' })
  const failedTorrents = (torrents ?? []).filter((torrent) => torrent.status === 'failed').length
  if (failedTorrents) attention.push({ id: 'torrents', title: plural(failedTorrents, 'torrent failed', 'torrents failed'), detail: 'Open the torrent queue for details.', leading: mark(CircleAlertIcon, 'text-destructive'), href: '#torrents' })
  for (const movie of movieList.filter((item) => item.status === 'import-failed').slice(0, 3)) {
    attention.push({ id: `import-${movie.id}`, title: `${movie.metadata.title} wasn’t imported`, detail: sentence(movie.error) || 'The download finished but the file could not be moved into the library.', leading: thumb({ title: movie.metadata.title, detail: '', poster: movie.metadata.poster, kind: 'movie' }), href: itemLink('movies', movie.id) })
  }
  if (sourcesData && hasTorrentIndexer === false && !(sourcesData.indexer.configured && sourcesData.usenet.configured)) {
    attention.push({ id: 'sources', title: 'Connect download sources', detail: 'Set up a torrent indexer or connect both a Usenet indexer and a news server.', leading: mark(PlugIcon, 'text-signal'), href: '#connections' })
  }
  const pending = requests.data?.canApprove ? (requests.data.requests ?? []).filter((request) => request.status === 'pending').length : 0
  if (pending) attention.push({ id: 'requests', title: `${plural(pending, 'request')} waiting for review`, detail: (requests.data?.requests ?? []).filter((request) => request.status === 'pending').slice(0, 3).map((request) => request.title).join(', '), leading: mark(InboxIcon, 'text-signal'), href: '#requests' })

  const counts = [
    { href: '#movies', count: movies.data?.length, word: 'movie', many: 'movies' },
    { href: '#tv-shows', count: series.data?.length, word: 'series', many: 'series' },
    { href: '#music', count: artists.data?.length, word: 'artist', many: 'artists' },
  ].filter((link) => link.count !== undefined)
  const summary = canLibrary && counts.length > 0 && (
    <span className="figures flex flex-wrap gap-x-3 gap-y-1 text-[13.5px]">
      {counts.map((link) => (
        <a key={link.href} href={link.href} className="rounded-sm text-muted-foreground outline-none transition-colors duration-150 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
          {plural(link.count ?? 0, link.word, link.many)}
        </a>
      ))}
    </span>
  )

  return (
    <div className="flex flex-col gap-10">
      <PageHeader title="Home" meta={summary || undefined} />
      {error && canDownloads && <p role="alert" className="-mt-6 text-[13px] text-destructive">Downloads could not be loaded: {error}</p>}
      <NeedsAttention items={attention} />
      <div className="grid grid-cols-1 gap-10 xl:grid-cols-[minmax(0,1fr)_300px] xl:gap-12">
        <div className="flex min-w-0 flex-col gap-10">
          <Downloading transfers={transfers} held={!effective?.paused ? '' : effective.held ? 'Waiting for disk space' : 'Downloads paused'} movies={movieList} series={seriesList} />
          {canLibrary && <RecentlyAdded movies={movies} series={series} />}
        </div>
        {canLibrary && <ComingUp live={upcoming} />}
      </div>
    </div>
  )
}
