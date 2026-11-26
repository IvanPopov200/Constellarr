import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { SearchIcon, XIcon } from 'lucide-react'
import { cn } from 'cn'
import { useAuth } from '@/lib/auth-context'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout, EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { List } from '@/components/ui/list'
import { PageHeader, SectionHeader, Toolbar } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { Segmented, Tabs, tabPanelProps } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { SubtitleDetailDialog } from '@/components/subtitles-detail'
import { SubtitleSettings } from '@/components/subtitles-settings'
import { BusyButton, HistoryRow, JobLine, Thumb, VideoRow, activeJob, jobKindLabel, languageList, plural, variantText, videoTitle } from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import {
  relativeTime,
  subtitlesApi,
  type SubtitleConfig,
  type SubtitleHistoryEntry,
  type SubtitleJob,
  type SubtitleLibraryItem,
  type SubtitleProfile,
  type SubtitleProviderStatus,
} from '@/lib/subtitles-api'

type Tab = 'library' | 'missing' | 'activity' | 'settings'
type Status = '' | 'missing' | 'review' | 'complete' | 'unmonitored'
type Target = { kind: string; id: string; mode: 'detail' | 'search' }

const libraryLimit = 1000
const historyPage = 50

const isMissing = (item: SubtitleLibraryItem) => item.monitored && item.missing > 0

const statusMatches: Record<Status, (item: SubtitleLibraryItem) => boolean> = {
  '': () => true,
  missing: isMissing,
  review: (item) => item.outputs.length > 0,
  complete: (item) => item.monitored && item.missing === 0 && item.sidecars.length > 0,
  unmonitored: (item) => !item.monitored,
}

// One status word per row: live work and results to review carry the signal; missing stays quiet because the Missing tab collects it.
function statusFor(items: SubtitleLibraryItem[], job?: SubtitleJob): ReactNode {
  const review = items.reduce((total, item) => total + item.outputs.length, 0)
  const missing = items.filter(isMissing).length
  if (job) return <StatusDot tone="primary" pulse className="justify-end text-[13px] font-normal">{jobKindLabel(job.kind)}</StatusDot>
  if (review > 0) return <span className="text-signal">{review} to review</span>
  if (missing > 0) return <span className="text-muted-foreground">{items.length > 1 ? `${missing} missing` : 'Missing'}</span>
  if (items.every((item) => !item.monitored)) return <span className="text-faint-foreground">Unmonitored</span>
  return null
}

function languagesFor(items: SubtitleLibraryItem[]) {
  return languageList(items.flatMap((item) => item.sidecars))
}

// Languages sit in their own column on wide screens and join the second line on phones.
function withLanguages(meta: ReactNode, items: SubtitleLibraryItem[]) {
  const languages = languagesFor(items)
  return (
    <>
      {meta}
      {languages && <span className="md:hidden">{meta ? ' · ' : ''}{languages}</span>}
    </>
  )
}

function episodeOrder(left: SubtitleLibraryItem, right: SubtitleLibraryItem) {
  return (left.video.season ?? 0) - (right.video.season ?? 0) || (left.video.episode ?? 0) - (right.video.episode ?? 0)
}

// Movies stand alone; episodes gather under their series, ordered by season and episode.
function groupBySeries(items: SubtitleLibraryItem[]) {
  const byKey = new Map<string, SubtitleLibraryItem[]>()
  for (const item of items) {
    const { video } = item
    const key = video.kind === 'episode' ? `series:${video.seriesImdbId || video.seriesTitle}` : `movie:${video.id}`
    byKey.set(key, [...(byKey.get(key) ?? []), item])
  }
  return [...byKey]
    .map(([key, group]) => ({ key, items: group.sort(episodeOrder), name: group[0].video.seriesTitle ?? group[0].video.title }))
    .sort((left, right) => left.name.localeCompare(right.name))
}

// The whole row opens Find; this label says so and lights up with the row.
const findLabel = (
  <span className="inline-flex h-7 items-center rounded-md px-2.5 text-muted-foreground transition-colors duration-150 group-hover:bg-foreground/[0.06] group-hover:text-foreground">Find</span>
)

export function SubtitlesPage({ target }: { target?: { kind: string; id: string; mode?: 'detail' | 'search' } } = {}) {
  const { can } = useAuth()
  const canRead = can('subtitles.read')
  const canWrite = can('subtitles.write')
  const canSettingsRead = can('settings.read')
  const [tab, setTab] = useState<Tab>('library')
  const [items, setItems] = useState<SubtitleLibraryItem[] | null>(null)
  const [jobs, setJobs] = useState<SubtitleJob[]>([])
  const [history, setHistory] = useState<SubtitleHistoryEntry[]>([])
  const [historyLimit, setHistoryLimit] = useState(historyPage)
  const [settings, setSettings] = useState<{ profiles: SubtitleProfile[]; providers: SubtitleProviderStatus[]; config: SubtitleConfig } | null>(null)
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState('')
  const [status, setStatus] = useState<Status>('')
  const [expanded, setExpanded] = useState<string[]>([])
  const [error, setError] = useState('')
  const [scanning, setScanning] = useState(false)
  const [selected, setSelected] = useState<Target | null>(null)
  const [dismissed, setDismissed] = useState('')
  const opener = useRef<HTMLElement | null>(null)
  const search = useRef<HTMLInputElement>(null)

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!canRead) return
      try {
        const [library, jobList, entries] = await Promise.all([
          subtitlesApi.library({ limit: libraryLimit }, signal),
          subtitlesApi.jobs(false, signal),
          subtitlesApi.history({ limit: historyLimit }, signal),
        ])
        setItems(library)
        setJobs(jobList)
        setHistory(entries)
        setError('')
      } catch (cause) {
        if (!signal?.aborted) setError(errorMessage(cause))
      }
      // Profiles, providers, and config are settings data; roles without settings access never request them.
      if (!canSettingsRead) return
      try {
        const [profiles, providers, config] = await Promise.all([subtitlesApi.profiles(signal), subtitlesApi.providers(signal), subtitlesApi.config(signal)])
        setSettings({ profiles, providers, config })
      } catch {
        // Setup guidance stays hidden when settings data is unavailable.
      }
    },
    [canRead, canSettingsRead, historyLimit],
  )

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const running = useMemo(() => jobs.filter(activeJob), [jobs])
  useEffect(() => {
    if (running.length === 0) return
    const timer = window.setInterval(() => void load(), 4000)
    return () => window.clearInterval(timer)
  }, [running.length, load])

  const library = useMemo(() => items ?? [], [items])
  const videos = useMemo(() => new Map(library.map((item) => [`${item.video.kind}:${item.video.id}`, item.video])), [library])
  const jobFor = useMemo(() => new Map(running.map((job) => [`${job.videoKind}:${job.videoId}`, job])), [running])
  const waitingJobs = useMemo(() => new Set(library.flatMap((item) => item.outputs.map((output) => output.jobId))), [library])
  const missing = useMemo(() => library.filter(isMissing), [library])
  const missingGroups = useMemo(() => groupBySeries(missing), [missing])
  const pendingReview = library.reduce((total, item) => total + item.outputs.length, 0)
  const filtersActive = Boolean(query.trim() || kind || status)

  const groups = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return groupBySeries(
      library.filter((item) => {
        const { video } = item
        if ((kind && video.kind !== kind) || !statusMatches[status](item)) return false
        return !needle || `${video.title} ${video.seriesTitle ?? ''}`.toLowerCase().includes(needle)
      }),
    )
  }, [library, query, kind, status])

  const providerReady = settings ? settings.providers.some((provider) => provider.configured && provider.enabled) : undefined
  const externalKey = target?.kind && target.id ? `${target.kind}:${target.id}` : ''
  const activeTarget = selected ?? (externalKey && externalKey !== dismissed && target ? { kind: target.kind, id: target.id, mode: target.mode ?? 'search' } : null)
  const open = (item: { kind: string; id: string }, mode: Target['mode'] = 'detail') => {
    opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    setSelected({ kind: item.kind, id: item.id, mode })
  }

  // The sheet has no trigger of its own, so focus goes back by hand to the row that opened it.
  const closeSheet = (restoreFocus = true) => {
    setSelected(null)
    const element = opener.current
    if (restoreFocus && element) window.setTimeout(() => element.focus({ preventScroll: true }), 0)
    if (!externalKey) return
    setDismissed(externalKey)
    // Drop the deep-link query so a reload does not reopen the sheet.
    window.history.replaceState(null, '', '#subtitles')
  }

  const scan = async () => {
    setScanning(true)
    try {
      await subtitlesApi.scan()
      toast('Scanning the library for videos and subtitle files.')
      // The scan has no progress endpoint, so the list refreshes a couple of times while it runs.
      for (const delay of [1500, 5000]) window.setTimeout(() => void load(), delay)
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setScanning(false)
    }
  }

  const cancelJob = async (job: SubtitleJob) => {
    setJobs((current) => current.map((item) => (item.id === job.id ? { ...item, status: 'cancelled' } : item)))
    try {
      await subtitlesApi.cancelJob(job.id)
      toast(`${jobKindLabel(job.kind)} cancelled.`)
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    }
    void load()
  }

  if (!canRead) {
    return (
      <div className="space-y-6">
        <PageHeader title="Subtitles" />
        <EmptyState title="Subtitles are restricted" description="Ask an administrator for the subtitles read permission." />
      </div>
    )
  }

  const setupNote =
    (tab === 'library' || tab === 'missing') && settings ? (
      settings.profiles.length === 0 ? 'Add a language profile so Constellarr knows which languages to look for.' : providerReady === false ? 'Connect a subtitle provider to search and download subtitles.' : ''
    ) : ''

  const titleButton = (job: SubtitleJob) => {
    const video = videos.get(`${job.videoKind}:${job.videoId}`)
    return (
      <button type="button" onClick={() => open({ kind: job.videoKind, id: job.videoId })} className="truncate text-left outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
        {video ? videoTitle(video) : 'Removed video'}
      </button>
    )
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Subtitles"
        actions={
          canWrite && (
            <BusyButton variant="outline" busy={scanning} onClick={scan}>
              Scan library
            </BusyButton>
          )
        }
      />

      <Tabs
        label="Subtitle sections"
        idBase="subtitles"
        value={tab}
        onChange={setTab}
        items={[
          { id: 'library' as const, label: 'Library', count: library.length },
          { id: 'missing' as const, label: 'Missing', count: missing.length },
          { id: 'activity' as const, label: 'Activity', count: running.length, tone: 'warning' as const },
          ...(canSettingsRead ? [{ id: 'settings' as const, label: 'Settings' }] : []),
        ]}
      />

      {error && <ErrorNote onRetry={() => void load()}>{error}</ErrorNote>}
      {setupNote && (
        <Callout
          tone="warning"
          action={
            <Button size="sm" variant="outline" onClick={() => setTab('settings')}>
              Open settings
            </Button>
          }
        >
          {setupNote}
        </Callout>
      )}

      <div {...tabPanelProps('subtitles', tab, true)} className="space-y-4">
        {tab === 'library' && (
          <>
            <Toolbar className="gap-y-3">
              <div className="relative w-full sm:w-64">
                <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
                <Input
                  ref={search}
                  type="search"
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder="Search titles"
                  aria-label="Search titles"
                  className="px-9 [&::-webkit-search-cancel-button]:appearance-none pointer-coarse:h-11"
                />
                {query && (
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Clear search"
                    className="absolute top-1/2 right-1.5 -translate-y-1/2 active:-translate-y-1/2 pointer-coarse:right-1 pointer-coarse:size-9"
                    onClick={() => {
                      setQuery('')
                      search.current?.focus()
                    }}
                  >
                    <XIcon />
                  </Button>
                )}
              </div>
              <Segmented
                label="Media kind"
                value={kind}
                onChange={setKind}
                options={[
                  { value: '', label: 'All' },
                  { value: 'movie', label: 'Movies' },
                  { value: 'episode', label: 'Episodes' },
                ]}
              />
              <Select value={status} onChange={(event) => setStatus(event.target.value as Status)} aria-label="Subtitle state" className="min-w-0 flex-1 sm:w-44 sm:flex-none">
                <option value="">Any state</option>
                <option value="missing">Missing</option>
                <option value="review">Waiting for review</option>
                <option value="complete">Has subtitles</option>
                <option value="unmonitored">Unmonitored</option>
              </Select>
              {pendingReview > 0 && status !== 'review' && (
                <Button variant="ghost" size="sm" className="ml-auto text-signal hover:text-signal pointer-coarse:h-11" onClick={() => setStatus('review')}>
                  <span aria-hidden="true" className="size-1.5 rounded-full bg-signal" />
                  {plural(pendingReview, 'subtitle')} to review
                </Button>
              )}
            </Toolbar>
            {items === null ? (
              error ? null : <SkeletonRows rows={8} label="Loading subtitles" />
            ) : groups.length === 0 ? (
              filtersActive ? (
                <EmptyState
                  compact
                  title="Nothing matches these filters."
                  action={
                    <Button size="sm" variant="outline" onClick={() => { setQuery(''); setKind(''); setStatus('') }}>
                      Clear filters
                    </Button>
                  }
                />
              ) : (
                <EmptyState
                  title="No videos yet"
                  description="Imported movies and episodes appear here."
                  action={canWrite && <BusyButton size="sm" variant="outline" busy={scanning} onClick={scan}>Scan library</BusyButton>}
                />
              )
            ) : (
              <List>
                {groups.map((group) => {
                  const first = group.items[0]
                  if (first.video.kind !== 'episode') {
                    return (
                      <VideoRow
                        key={group.key}
                        leading={<Thumb video={first.video} />}
                        title={first.video.title}
                        meta={withLanguages(first.video.year > 0 ? first.video.year : 'Movie', group.items)}
                        languages={languagesFor(group.items)}
                        status={statusFor(group.items, jobFor.get(`movie:${first.video.id}`))}
                        onClick={() => open(first.video)}
                      />
                    )
                  }
                  const isOpen = filtersActive || expanded.includes(group.key)
                  return [
                    <VideoRow
                      key={group.key}
                      leading={<Thumb video={first.video} />}
                      title={group.name}
                      meta={`${plural(group.items.length, 'episode')}${first.video.year > 0 ? ` · ${first.video.year}` : ''}`}
                      languages={languagesFor(group.items)}
                      status={statusFor(group.items, group.items.map((item) => jobFor.get(`episode:${item.video.id}`)).find(Boolean))}
                      expanded={isOpen}
                      onClick={() => setExpanded(isOpen ? expanded.filter((key) => key !== group.key) : [...expanded, group.key])}
                    />,
                    ...(isOpen
                      ? group.items.map((item) => (
                          <VideoRow
                            key={item.video.id}
                            className="min-h-12 bg-foreground/[0.015]"
                            leading={<span aria-hidden="true" className="w-8 shrink-0" />}
                            title={item.video.title}
                            meta={withLanguages(null, [item])}
                            languages={languagesFor([item])}
                            status={statusFor([item], jobFor.get(`episode:${item.video.id}`))}
                            onClick={() => open(item.video)}
                          />
                        ))
                      : []),
                  ]
                })}
              </List>
            )}
            {library.length >= libraryLimit && <p className="text-xs text-muted-foreground">Showing the first {libraryLimit.toLocaleString()} videos.</p>}
          </>
        )}

        {tab === 'missing' &&
          (items === null ? (
            <SkeletonRows rows={6} label="Loading missing subtitles" />
          ) : missing.length === 0 ? (
            <EmptyState compact title="Nothing is missing." description="Every monitored video has the languages its profile asks for." />
          ) : (
            <List>
              {missingGroups.map((group) => {
                const series = group.items[0].video.kind === 'episode'
                const rows = group.items.map((item) => {
                  const wanted = item.wanted.filter((row) => row.status === 'wanted')
                  const next = wanted.map((row) => row.nextAttemptAt).filter(Boolean).sort()[0]
                  const failure = wanted.find((row) => row.error)?.error
                  const job = jobFor.get(`${item.video.kind}:${item.video.id}`)
                  return (
                    <VideoRow
                      key={`${item.video.kind}:${item.video.id}`}
                      className={cn('group', series && 'min-h-12')}
                      leading={series ? <span aria-hidden="true" className="w-8 shrink-0" /> : <Thumb video={item.video} />}
                      title={item.video.title}
                      meta={
                        failure ? (
                          <span className="text-destructive">{failure}</span>
                        ) : (
                          [wanted.map(variantText).join(', '), next && `next try ${relativeTime(next)}`].filter(Boolean).join(' · ')
                        )
                      }
                      status={job ? statusFor([item], job) : canWrite && findLabel}
                      onClick={() => open(item.video, 'search')}
                    />
                  )
                })
                if (!series) return rows
                const first = group.items[0].video
                return [
                  <li key={group.key} className="flex min-h-14 items-center gap-3 px-4 pt-3 pb-1">
                    <Thumb video={first} />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[13.5px] font-medium">{group.name}</span>
                      <span className="figures mt-0.5 block text-[12.5px] text-muted-foreground">{plural(group.items.length, 'episode')}</span>
                    </span>
                  </li>,
                  ...rows,
                ]
              })}
            </List>
          ))}

        {tab === 'activity' && (
          <div className="space-y-8">
            <section className="space-y-3">
              <SectionHeader title="Tasks" />
              {jobs.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">No subtitle tasks yet.</p>
              ) : (
                <List>
                  {[...running, ...jobs.filter((job) => !activeJob(job))].map((job) => (
                    <li key={job.id} className="px-4 py-3">
                      <JobLine job={job} title={titleButton(job)} waiting={waitingJobs.has(job.id)} onCancel={canWrite ? () => void cancelJob(job) : undefined} />
                    </li>
                  ))}
                </List>
              )}
            </section>
            <section className="space-y-1">
              <SectionHeader title="History" />
              {history.length === 0 ? (
                <p className="pt-2 text-[13px] text-muted-foreground">No subtitles saved, downloaded or discarded yet.</p>
              ) : (
                <>
                  <ul className="divide-y divide-border">
                    {history.map((entry) => {
                      const video = videos.get(`${entry.kind}:${entry.videoId}`)
                      return <HistoryRow key={entry.id} entry={entry} title={video && videoTitle(video)} />
                    })}
                  </ul>
                  {history.length >= historyLimit && (
                    <Button variant="ghost" size="sm" onClick={() => setHistoryLimit(historyLimit + historyPage)}>
                      Show more
                    </Button>
                  )}
                </>
              )}
            </section>
          </div>
        )}

        {tab === 'settings' && canSettingsRead && <SubtitleSettings profiles={settings?.profiles ?? []} onChanged={() => void load()} />}
      </div>

      <SubtitleDetailDialog
        target={activeTarget}
        profiles={settings?.profiles ?? []}
        providerReady={providerReady}
        translationEnabled={settings?.config.ai.enabled}
        canWrite={canWrite}
        onClose={() => closeSheet()}
        onChanged={() => void load()}
        onOpenSettings={
          canSettingsRead
            ? () => {
                closeSheet(false)
                setTab('settings')
              }
            : undefined
        }
      />
    </div>
  )
}
