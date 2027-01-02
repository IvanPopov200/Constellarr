import { useCallback, useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { ArrowRightIcon, CircleAlertIcon, DownloadIcon, HardDriveIcon, InboxIcon, PlugIcon } from 'lucide-react'
import { ComingUp, libraryCard, Rail, RailSkeleton, SeeAll, type Live } from '@/components/home-rails'
import { RequestDetailDialog } from '@/components/requests-detail-dialog'
import { RequestSearchDialog } from '@/components/request-search-dialog'
import { Thumb } from '@/components/requests-shared'
import { languageName, videoTitle } from '@/components/subtitles-ui'
import { displayStatus, failureText, isExtracting, isMissingReleaseError, torrentError } from '@/components/torrents-shared'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, Skeleton, SkeletonRows } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { PosterCard } from '@/components/ui/media'
import { PageHeader, SectionHeader } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { ProgressBar } from '@/components/ui/progress'
import { toast } from '@/components/ui/toast'
import { api, errorMessage, isActiveJob, isImportingJob, needsAttention, stepLabels, type Job } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, isoDay, mediaTypeLabel, relativeAge, requestState, type MediaRequest, type RequestList } from '@/lib/discovery-api'
import { useEvents } from '@/lib/events'
import { formatAge, formatBytes } from '@/lib/format'
import { jellyfinRowCount, moviesApi, type Movie } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'
import { itemLink, jobLinkHref, jobReleasesHref, subtitlesHref } from '@/lib/navigation'
import { torrentsApi, type TorrentJob } from '@/lib/torrents-api'
import { tvApi, type Series } from '@/lib/tv-api'
import { subtitlesApi, type SubtitleVideo } from '@/lib/subtitles-api'
import { usePoll, usePolicy } from '@/lib/use-downloads'
import { cn } from 'cn'

// Home's library cards load beside its data instead of joining the first-paint bundle; null means the chunk failed to load.
const homeLibrary = import('@/components/home-library').catch(() => null)

function useHomeLibrary() {
  const [library, setLibrary] = useState<Awaited<typeof homeLibrary> | undefined>(undefined)
  useEffect(() => void homeLibrary.then(setLibrary), [])
  return library
}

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

type Transfer = { id: string; release: string; status: string; stepPercent?: number; done: number; total: number; rate?: number; fallback: string }

const stages: Record<string, string> = { ...stepLabels, queued: 'Queued', metadata: 'Finding peers', checking: 'Checking', preparing: 'Preparing' }

// Moving work leads the queue; a hold keeps queued and downloading work waiting, while processing continues.
const stepOf = (status: string) => (status === 'downloading' ? 0 : status === 'queued' ? 2 : status === 'paused' ? 3 : 1)
const stepWords = ['downloading', 'processing', 'queued', 'paused']
const transferHeld = (transfer: Transfer, held: string) => Boolean(held) && (transfer.status === 'queued' || transfer.status === 'downloading')
const transferStep = (transfer: Transfer, held: string) => (transferHeld(transfer, held) ? 3 : stepOf(transfer.status))

// A hold keeps queued and downloading work waiting, so the hold line speaks for them and they stop counting as downloading.
function queueSummary(transfers: Transfer[], held: string) {
  const waiting = transfers.filter((transfer) => transferHeld(transfer, held)).length
  const counts = stepWords.map((word, step) => ({ word, count: transfers.filter((transfer) => !transferHeld(transfer, held) && stepOf(transfer.status) === step).length }))
  const rate = transfers.reduce((total, transfer) => total + (transfer.status === 'downloading' && !held ? transfer.rate ?? 0 : 0), 0)
  return [held, waiting > 0 && `${waiting} waiting`, ...counts.filter((step) => step.count).map((step) => `${step.count} ${step.word}`), rate > 0 && `${formatBytes(rate)}/s`].filter(Boolean).join(' · ')
}

// held names a global pause or disk-space hold, which keeps queued and downloading work waiting.
function transferState(transfer: Transfer, held: string) {
  if (transferHeld(transfer, held)) return { text: held, progress: undefined }
  const percent = transfer.total > 0 ? Math.floor((transfer.done / transfer.total) * 100) : null
  if (transfer.status === 'paused') return { text: percent ? `Paused at ${percent}%` : 'Paused', progress: undefined }
  if (transfer.status !== 'downloading') return { text: [stages[transfer.status] ?? transfer.status, transfer.stepPercent !== undefined && `${transfer.stepPercent}%`].filter(Boolean).join(' · '), progress: transfer.status === 'queued' ? undefined : transfer.stepPercent ?? null }
  const size = transfer.rate ? `${formatBytes(transfer.rate)}/s` : transfer.total ? formatBytes(transfer.total) : ''
  return { text: [percent !== null && `${percent}%`, size].filter(Boolean).join(' · ') || 'Starting', progress: percent }
}

const queueRows = 4

// A compact list of the work in flight; the full queue lives on the downloads page.
function Downloading({ transfers, held, movies, series }: { transfers: Transfer[]; held: string; movies: Movie[]; series: Series[] }) {
  if (transfers.length === 0) return null
  const ordered = [...transfers].sort((left, right) => transferStep(left, held) - transferStep(right, held))
  // Past the limit, the last row counts what is left instead of showing one more transfer.
  const shown = ordered.length > queueRows ? queueRows - 1 : ordered.length
  return (
    <section aria-label="Queue" className="flex min-w-0 flex-col gap-3">
      <SectionHeader title="Queue" description={<span className="figures">{queueSummary(transfers, held)}</span>} className="items-center" action={<SeeAll href="#usenet">All downloads</SeeAll>} />
      <List>
        {ordered.slice(0, shown).map((transfer) => {
          const match = matchRelease(transfer.release, movies, series)
          const state = transferState(transfer, held)
          const title = [match.title, match.detail].filter(Boolean).join(' · ')
          return (
            <ListRow
              key={transfer.id}
              href={match.href ?? transfer.fallback}
              title={title}
              leading={thumb(match)}
              chevron
              subtitle={
                <>
                  <span className="figures">{state.text}</span>
                  {state.progress !== undefined && <ProgressBar value={state.progress} label={`${title}: ${state.text}`} size="sm" className="mt-1.5 max-w-60" />}
                </>
              }
            />
          )
        })}
        {shown < ordered.length && <ListRow href="#usenet" title={plural(ordered.length - shown, 'more download')} subtitle="Open the queue to see everything in flight." leading={mark(DownloadIcon, 'text-muted-foreground')} chevron />}
      </List>
    </section>
  )
}

type Finished = { release: string; at?: string; fallback: string; href?: string }

// With nothing in the queue, one line still answers whether downloads are working by naming the last one that finished.
function QueueIdle({ last, movies, series }: { last: Finished; movies: Movie[]; series: Series[] }) {
  const match = matchRelease(last.release, movies, series)
  const title = [match.title, match.detail].filter(Boolean).join(' · ')
  const link = <a href={last.href ?? match.href ?? last.fallback} className="rounded-sm text-foreground outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{title}</a>
  return (
    <section aria-label="Queue" className="flex flex-col gap-2">
      <SectionHeader title="Queue" className="items-center" action={<SeeAll href={last.fallback}>All downloads</SeeAll>} />
      <p className="text-[13.5px] text-muted-foreground">
        {last.at ? (
          <>Nothing downloading. Last finished {link}<span className="figures"> · {formatAge(last.at)}</span></>
        ) : (
          <>Nothing downloading. Ready and seeding {link}.</>
        )}
      </p>
    </section>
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

type Attention = { id: string; title: string; detail: string; leading: ReactNode; href?: string; onClick?: () => void; trailing?: ReactNode }

const thumb = (match: Match) => <Poster src={match.poster} title={match.title} kind={match.kind} width={32} className="aspect-[2/3] w-8 rounded-[4px]" />
const mark = (Icon: typeof PlugIcon, tone: string) => <span className="grid w-8 place-items-center"><Icon aria-hidden="true" className={cn('size-4', tone)} /></span>

function NeedsAttention({ items }: { items: Attention[] }) {
  if (items.length === 0) return null
  return (
    <section aria-label="Needs attention" className="flex min-w-0 flex-col gap-3">
      <SectionHeader title="Needs attention" />
      <List>
        {items.map((item) => (
          <ListRow key={item.id} href={item.href} onClick={item.onClick} title={item.title} subtitle={<span className="line-clamp-2">{item.detail}</span>} wrap leading={item.leading} trailing={item.trailing} chevron={!item.trailing} />
        ))}
      </List>
    </section>
  )
}

const subtitleTopics = ['subtitles']
const subtitleJobs: Record<string, string> = { download: 'Subtitle download', sync: 'Timing adjustment', translate: 'Translation', extract: 'Extraction' }

// Missing-segment failures get a short form.
function failureReason(error: string) {
  const missing = /(\d+) missing segment/.exec(error)
  if (missing) return `Missing ${plural(Number(missing[1]), 'segment')} · ${error.includes('no PAR2') ? 'no repair data' : 'repair failed'}`
  return error ? failureText(error) : 'The download failed.'
}

// One neutral placeholder shaped like Home until every list it depends on has answered, so the layout swaps once.
function HomeSkeleton() {
  return (
    <div aria-busy="true" aria-label="Loading Home" className="flex flex-col gap-10">
      <div>
        <Skeleton className="h-9 w-36" />
        <Skeleton className="mt-3 h-3.5 w-52" />
      </div>
      <Skeleton className="-mx-4 h-[min(56svh,440px)] rounded-none sm:mx-0 sm:aspect-[2/1] sm:h-auto sm:max-h-[60svh] sm:rounded-2xl lg:aspect-[3/1]" />
      <RailPlaceholder />
    </div>
  )
}

// How many Jellyfin rows this account had last time, so the placeholder under the hero usually matches what arrives; one when unknown.
function useRememberedRows(key: string, count: number | undefined) {
  const [remembered] = useState(() => {
    try {
      const saved = localStorage.getItem(key)
      return saved === '0' || saved === '1' || saved === '2' ? Number(saved) : 1
    } catch {
      return 1
    }
  })
  useEffect(() => {
    if (count === undefined) return
    try {
      localStorage.setItem(key, String(count))
    } catch {
      // Without storage the next visit falls back to one row.
    }
  }, [key, count])
  return remembered
}

function RailPlaceholder() {
  return (
    <div aria-hidden="true" className="flex flex-col gap-3">
      {/* As tall as a rail header, which reserves its arrows from sm up. */}
      <div className="flex h-[21px] items-center sm:h-8">
        <Skeleton className="h-4 w-32" />
      </div>
      <div className="flex gap-3 overflow-hidden sm:gap-4">
        <RailSkeleton className={libraryCard} />
      </div>
    </div>
  )
}

const closedRequest = new Set(['available', 'rejected', 'cancelled'])

const requestPage = 200

// The full list behind the rail, since requesters have no Requests page.
function AllRequestsDialog({ onOpen, onClose }: { onOpen: (request: MediaRequest) => void; onClose: () => void }) {
  const [pages, setPages] = useState(1)
  // Every loaded page refreshes together, so a live change never leaves a gap or a repeat between pages.
  const load = useCallback(
    (signal: AbortSignal) =>
      Promise.all([
        discoveryApi.listRequests(signal, { status: [...closedRequest].join(','), sort: 'updated', limit: '30' }),
        ...Array.from({ length: pages }, (_, page) =>
          discoveryApi.listRequests(signal, { status: 'pending,approving,approved', limit: String(requestPage), offset: String(page * requestPage) }),
        ),
      ]),
    [pages],
  )
  const live = useLive(load, true)
  useEvents((topic) => {
    if (topic === 'requests' || topic === 'resync') live.retry()
  })
  const [closed, ...active] = live.data ?? []
  const activeRequests = active.flatMap((list) => list.requests ?? [])
  const more = active.length > 0 && activeRequests.length === active.length * requestPage
  // Load more may vanish once the last page arrives, so focus moves on to the first new row.
  const focusRow = useRef(-1)
  useEffect(() => {
    const next = activeRequests[focusRow.current]
    if (!next) return
    focusRow.current = -1
    document.getElementById(`request-row-${next.id}`)?.focus()
  })
  const groups = [
    { title: 'Active', requests: activeRequests, age: (request: MediaRequest) => request.createdAt },
    { title: 'Recently closed', requests: closed?.requests ?? [], age: (request: MediaRequest) => request.updatedAt },
  ].filter((group) => group.requests.length > 0)
  return (
    <DialogShell open onClose={onClose} title="Your requests">
      {live.error && <ErrorNote onRetry={live.retry} className="mb-4">{live.error}</ErrorNote>}
      {live.loading ? <SkeletonRows label="Loading requests" /> : (
        <div className="flex flex-col gap-6">
          {groups.map((group) => (
            <section key={group.title} aria-label={group.title} className="flex flex-col gap-2">
              <h3 className="text-[13px] font-medium text-muted-foreground">{group.title}</h3>
              <List>
                {group.requests.map((request) => (
                  <ListRow
                    key={request.id}
                    id={`request-row-${request.id}`}
                    leading={<Thumb src={request.poster} title={request.title} kind={request.mediaType} className="w-9 rounded-[5px]" />}
                    title={request.title}
                    subtitle={`${mediaTypeLabel(request.mediaType)} · ${requestState(request, false).label} · ${relativeAge(group.age(request))}`}
                    onClick={() => onOpen(request)}
                    chevron
                  />
                ))}
              </List>
              {group.title === 'Active' && more && (
                <Button
                  variant="outline"
                  size="sm"
                  className="self-center"
                  busy={active.length < pages}
                  onClick={() => {
                    focusRow.current = activeRequests.length
                    setPages(active.length + 1)
                  }}
                >
                  Load more
                </Button>
              )}
            </section>
          ))}
        </div>
      )}
    </DialogShell>
  )
}

// Open requests lead; finished and declined ones follow, each group keeping the server's order.
// A card opens the request, where its requester can follow it, comment, cancel it, or open the title.
function RequestsRail({ live }: { live: Live<RequestList> }) {
  const [open, setOpen] = useState<MediaRequest | null>(null)
  const [all, setAll] = useState(false)
  useEvents((topic) => {
    if (topic === 'requests' || topic === 'resync') live.retry()
  })
  const mine = [...(live.data?.requests ?? [])].sort((left, right) => Number(closedRequest.has(left.status)) - Number(closedRequest.has(right.status)))
  if (live.loading) return <Rail title="Your requests" count={0}><RailSkeleton count={6} className={libraryCard} /></Rail>
  if (mine.length === 0) return <EmptyState title="No requests yet" description="Ask for a movie, series, or album and follow it here until it is ready to watch." />
  return (
    <>
      <Rail title="Your requests" count={mine.length} action={<Button variant="ghost" size="sm" className="-mr-3" onClick={() => setAll(true)}>See all<ArrowRightIcon data-icon="inline-end" /></Button>}>
        {mine.slice(0, 16).map((request) => (
          <PosterCard key={request.id} className={libraryCard} title={request.title} poster={request.poster} kind={request.mediaType} square={request.mediaType === 'music'} meta={requestState(request, false).label} onOpen={() => setOpen(request)} />
        ))}
      </Rail>
      {all && <AllRequestsDialog onOpen={setOpen} onClose={() => setAll(false)} />}
      {open && (
        <RequestDetailDialog
          id={open.id}
          initial={open}
          canApprove={false}
          permissions={live.data?.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false }}
          onClose={() => setOpen(null)}
          onChanged={live.retry}
        />
      )}
    </>
  )
}

// Roles that can request but not open Explore search for titles from Home instead.
function RequestSearch({ live }: { live: Live<RequestList> }) {
  const { can } = useAuth()
  const [searching, setSearching] = useState(false)
  const types = live.data?.types ?? []
  if (!can('requests.write') || can('library.read') || types.length === 0) return null
  return (
    <>
      <Button size="sm" onClick={() => setSearching(true)}>Request something</Button>
      {searching && <RequestSearchDialog types={types} onClose={() => { setSearching(false); live.retry() }} />}
    </>
  )
}

function RequesterHome() {
  const requests = useLive(discoveryApi.listRequests, true)
  return (
    <div className="flex flex-col gap-8">
      <PageHeader title="Home" actions={<RequestSearch live={requests} />} />
      <RequestsRail live={requests} />
    </div>
  )
}

const settled = (live: Live<unknown>) => live.data !== null || Boolean(live.error)

// Seeding alone does not mean the file is usable: the extraction decision has to be recorded and settled.
const torrentProcessingSettled = (torrent: TorrentJob) => torrent.processing?.state === 'completed' || torrent.processing?.state === 'skipped'
const torrentReady = (torrent: TorrentJob) =>
  torrentProcessingSettled(torrent) && (torrent.status === 'seeding' || torrent.status === 'completed')

// Seeding or completed without a processing row yet; the backend is about to record its extraction decision.
const torrentPreparing = (torrent: TorrentJob) =>
  !torrent.processing && (torrent.status === 'seeding' || torrent.status === 'completed')

// Preparing and extraction in progress stay active even when the transfer itself has completed.
const torrentActive = (torrent: TorrentJob) =>
  !['cancelled', 'failed'].includes(torrent.status) &&
  torrent.processing?.state !== 'failed' &&
  (torrentPreparing(torrent) || isExtracting(torrent) || ['queued', 'metadata', 'checking', 'downloading', 'paused'].includes(torrent.status))

export function Overview({ jobs, torrents, error, onRetry }: { jobs: Job[] | null; torrents: TorrentJob[] | null; error: string | null; onRetry: (job: Job) => Promise<void> }) {
  const { can, user } = useAuth()
  const canLibrary = can('library.read')
  const canDownloads = can('downloads.read')
  const canSettings = can('settings.read')
  const canRequests = can('requests.read')

  const movies = useLive(moviesApi.list, canLibrary)
  const series = useLive(tvApi.list, canLibrary)
  const artists = useLive(musicApi.artists, canLibrary)
  const upcoming = useLive(loadUpcoming, canLibrary, 300_000)
  // Only accounts linked to Jellyfin have rows; Home never waits for them, and a placeholder holds their place under the hero.
  const jellyfinLinked = canLibrary && Boolean(user?.jellyfinId)
  const watching = useLive(moviesApi.jellyfinRows, jellyfinLinked, 60_000)
  const sources = useLive(api.getSources, canSettings)
  const torrentSources = useLive(torrentsApi.listSources, canSettings)
  const requests = useLive(discoveryApi.listRequests, canRequests)
  // Subtitle work links to title pages, so it needs library access as well.
  const canSubtitles = canLibrary && can('subtitles.read')
  const [showFailures, setShowFailures] = useState(false)
  const subtitleWork = usePoll(subtitlesApi.attention, () => 60_000, canSubtitles, subtitleTopics)
  const libraryKnown = !canLibrary || [movies, series, artists].every(settled)
  const effective = usePolicy(canDownloads).snapshot?.effective
  const library = useHomeLibrary()
  const expectedRows = useRememberedRows(`constellarr.home.jellyfinRows.${user?.id ?? ''}`, watching.data ? jellyfinRowCount(watching.data) : undefined)

  if (!canLibrary && !canDownloads && !canSettings) {
    return canRequests
      ? <RequesterHome />
      : <EmptyState title="Nothing to show yet" description="Your role doesn’t include library, download, or settings access. Ask an administrator to add one." />
  }

  const sourcesData = sources.data
  const hasTorrentIndexer = torrentSources.data?.some((source) => source.enabled)
  const ready = library !== undefined && libraryKnown && (!canSettings || (settled(sources) && settled(torrentSources))) && (!canRequests || settled(requests)) && (!canSubtitles || subtitleWork.data !== null || subtitleWork.error !== null) && (!canDownloads || ((jobs !== null || error !== null) && torrents !== null))
  if (!ready) return <HomeSkeleton />

  const movieList = canLibrary ? movies.data ?? [] : []
  const seriesList = canLibrary ? series.data ?? [] : []
  const transfers: Transfer[] = [
    ...(canDownloads ? (jobs ?? []).filter((job) => isActiveJob(job) || isImportingJob(job)) : []).map((job) => ({ id: `usenet-${job.id}`, release: job.title, status: isImportingJob(job) ? 'importing' : job.step || job.status, stepPercent: job.stepPercent, done: job.bytesDone, total: job.bytesTotal, rate: job.bytesPerSecond, fallback: '#usenet' })),
    ...(torrents ?? []).filter(torrentActive).map((torrent) => ({ id: `torrent-${torrent.id}`, release: torrent.title || torrent.name, status: torrentPreparing(torrent) ? 'preparing' : displayStatus(torrent), done: torrent.bytesDone, total: torrent.bytesTotal, rate: torrent.downloadRate, fallback: '#torrents' })),
  ]

  const attention: Attention[] = []
  if (canDownloads && effective?.held) attention.push({ id: 'disk', title: 'Downloads paused for disk space', detail: sentence(effective.reason), leading: mark(HardDriveIcon, 'text-signal'), href: '#usenet' })
  const stalled = canDownloads ? (jobs ?? []).find((job) => job.status === 'queued' && job.error) : undefined
  if (stalled) attention.push({ id: 'provider', title: 'Downloads are waiting for a news server', detail: failureText(stalled.error ?? ''), leading: mark(CircleAlertIcon, 'text-signal'), href: '#usenet' })
  const failed = canDownloads ? (jobs ?? []).filter(needsAttention) : []
  for (const job of failed.slice(0, 3)) {
    const match = matchRelease(job.title, movieList, seriesList)
    const title = [match.title, match.detail].filter(Boolean).join(' · ')
    // Missing articles without enough repair data fail the same way again, so the title's page offers another release.
    const another = canLibrary && job.link && isMissingReleaseError(job.error ?? '') ? jobReleasesHref(job.link) : ''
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
  const failedTorrents = (torrents ?? []).filter((torrent) => torrent.processing?.state === 'failed' || torrent.status === 'failed')
  for (const torrent of failedTorrents.slice(0, 3)) {
    const match = matchRelease(torrent.title || torrent.name, movieList, seriesList)
    const title = [match.title, match.detail].filter(Boolean).join(' · ')
    attention.push({ id: torrent.id, title, detail: sentence(torrentError(torrent) ?? 'The download failed.'), leading: thumb(match), href: '#torrents' })
  }
  if (failedTorrents.length > 3) attention.push({ id: 'torrents', title: plural(failedTorrents.length - 3, 'more failed torrent'), detail: 'Open the torrent queue for details.', leading: mark(CircleAlertIcon, 'text-destructive'), href: '#torrents' })
  for (const movie of movieList.filter((item) => item.status === 'import-failed').slice(0, 3)) {
    attention.push({ id: `import-${movie.id}`, title: `${movie.metadata.title} wasn’t imported`, detail: sentence(movie.error) || 'The download finished but the file could not be moved into the library.', leading: thumb({ title: movie.metadata.title, detail: '', poster: movie.metadata.poster, kind: 'movie' }), href: itemLink('movies', movie.id) })
  }
  const subtitleThumb = (video: SubtitleVideo) =>
    video.kind === 'episode'
      ? thumb({ title: video.seriesTitle ?? video.title, detail: '', poster: seriesList.find((show) => show.id === video.seriesId)?.metadata.poster, kind: 'tv' })
      : thumb({ title: video.title, detail: '', poster: movieList.find((movie) => movie.id === video.id)?.metadata.poster, kind: 'movie' })
  const work = canSubtitles ? subtitleWork.data : null
  if (work?.reviewVideo) attention.push({ id: 'subtitles-review', title: `${plural(work.review, 'subtitle')} to review`, detail: videoTitle(work.reviewVideo), leading: subtitleThumb(work.reviewVideo), href: subtitlesHref(work.reviewVideo) })
  for (const { job, video } of work?.failed.slice(0, showFailures ? undefined : 3) ?? []) {
    attention.push({ id: `subtitles-${job.id}`, title: [videoTitle(video), job.language && languageName(job.language)].filter(Boolean).join(' · '), detail: `${subtitleJobs[job.kind] ?? 'Subtitle task'} failed · ${sentence(job.error) || 'No reason was recorded.'}`, leading: subtitleThumb(video), href: subtitlesHref(video) })
  }
  if (!showFailures && work && work.failed.length > 3) attention.push({ id: 'subtitles-failed', title: plural(work.failed.length - 3, 'more failed subtitle task'), detail: 'Show remaining failures', leading: mark(CircleAlertIcon, 'text-destructive'), onClick: () => setShowFailures(true) })
  if (sourcesData && hasTorrentIndexer === false && !(sourcesData.indexer.configured && sourcesData.usenet.configured)) {
    attention.push({ id: 'sources', title: 'Connect download sources', detail: 'Set up a torrent indexer or connect both a Usenet indexer and a news server.', leading: mark(PlugIcon, 'text-signal'), href: '#connections' })
  }
  const pending = requests.data?.canApprove ? (requests.data.requests ?? []).filter((request) => request.status === 'pending').length : 0
  if (pending) attention.push({ id: 'requests', title: `${plural(pending, 'request')} waiting for review`, detail: (requests.data?.requests ?? []).filter((request) => request.status === 'pending').slice(0, 3).map((request) => request.title).join(', '), leading: mark(InboxIcon, 'text-signal'), href: '#requests' })
  // Approvers review requests above; everyone else follows their own from the rail the requester Home already uses.
  const myRequests = canRequests && !requests.data?.canApprove && (requests.data?.requests?.length ?? 0) > 0

  const finished: Finished[] = [
    ...(canDownloads ? jobs ?? [] : [])
      .filter((job) => job.status === 'completed' && job.finishedAt && !isImportingJob(job) && job.link?.import !== 'failed')
      // A library link opens a page the account may not have; keep the queue link otherwise.
      .map((job) => ({ release: job.title, at: job.finishedAt ?? '', fallback: '#usenet', href: canLibrary && job.link ? jobLinkHref(job.link) : undefined })),
    // completedAt is written when seeding stops; while seeding it is absent, so this fallback carries no invented time.
    ...(torrents ?? [])
      .filter(torrentReady)
      .map((torrent) => ({ release: torrent.title || torrent.name, at: torrent.completedAt, fallback: '#torrents' })),
  ]
  const dated = finished
    .filter((item) => item.at)
    .reduce<Finished | null>((latest, item) => (!latest || Date.parse(item.at ?? '') > Date.parse(latest.at ?? '') ? item : latest), null)
  // A ready torrent that is still seeding has no completion time; it names the idle queue only when nothing dated exists.
  const lastFinished = dated ?? finished.find((item) => !item.at)
  const emptyLibrary = canLibrary && transfers.length === 0 && !lastFinished && [movies, series, artists].every((live) => live.data?.length === 0)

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

  const operational = attention.length > 0 || transfers.length > 0

  return (
    <div className="flex flex-col gap-10">
      <PageHeader title="Home" meta={summary || undefined} actions={<>{can('migration.manage') && <Button asChild size="sm" variant="outline"><a href="#setup">Setup guide</a></Button>}{canRequests && <RequestSearch live={requests} />}</>} />
      {error && canDownloads && <p role="alert" className="-mt-6 text-[13px] text-destructive">Downloads could not be loaded: {error}</p>}
      {/* Work that needs a person stays above the hero, side by side on wide screens. */}
      {operational && (
        <div className={cn('grid items-start gap-10', attention.length > 0 && transfers.length > 0 && 'xl:grid-cols-2 xl:gap-12')}>
          <NeedsAttention items={attention} />
          <Downloading transfers={transfers} held={!effective?.paused ? '' : effective.held ? 'Waiting for disk space' : 'Downloads paused'} movies={movieList} series={seriesList} />
        </div>
      )}
      {library === null && canLibrary && <p role="alert" className="-mt-6 text-[13px] text-destructive">Part of Home could not load. Reload the page to try again.</p>}
      {library && !emptyLibrary && <library.HomeHero movies={movieList} series={seriesList} />}
      {library && jellyfinLinked && (settled(watching) ? <library.JellyfinHome live={watching} movies={movieList} series={seriesList} /> : Array.from({ length: expectedRows }, (_, index) => <RailPlaceholder key={index} />))}
      {library && canLibrary && !emptyLibrary && <library.WatchTonight movies={movieList} series={seriesList} jellyfinLinked={jellyfinLinked} />}
      {myRequests && <RequestsRail live={requests} />}
      {emptyLibrary ? (
        <EmptyState
          className="py-0 sm:py-0"
          title="Your library is empty"
          description="Add a movie or series and Constellarr searches your sources, downloads it, and keeps it here."
          action={can('library.write') && (
            <>
              <Button asChild><a href="#movies">Add a movie</a></Button>
              <Button asChild variant="ghost"><a href="#tv-shows">Add a series</a></Button>
            </>
          )}
        />
      ) : (
        library && canLibrary && <library.RecentlyAdded movies={movies} series={series} />
      )}
      {canLibrary && <ComingUp live={upcoming} />}
      {transfers.length === 0 && lastFinished && <QueueIdle last={lastFinished} movies={movieList} series={seriesList} />}
    </div>
  )
}
