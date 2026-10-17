import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  ActivityIcon,
  CaptionsIcon,
  CheckIcon,
  CircleAlertIcon,
  FilmIcon,
  LibraryIcon,
  LockIcon,
  RefreshCwIcon,
  ScanSearchIcon,
  SearchIcon,
  SettingsIcon,
  TvIcon,
  Wand2Icon,
  type LucideIcon,
} from 'lucide-react'
import { useAuth } from '@/lib/auth-context'
import { Badge, StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardHeader, CardTitle } from '@/components/ui/card'
import { Callout, EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { PageHeader, Toolbar } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Select } from '@/components/ui/select'
import { Segmented, Tabs, tabPanelProps } from '@/components/ui/tabs'
import { SubtitleDetailDialog } from '@/components/subtitles-detail'
import { SubtitleSettings } from '@/components/subtitles-settings'
import {
  ActionNote,
  KindIcon,
  VariantBadges,
  historyActionLabel,
  jobKindLabel,
  languageName,
  statusTone,
  videoMeta,
  videoTitle,
} from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import {
  subtitlesApi,
  timeLabel,
  type SubtitleHistoryEntry,
  type SubtitleJob,
  type SubtitleLibraryItem,
  type SubtitleProfile,
  type SubtitleProviderStatus,
  type SubtitleWantedItem,
} from '@/lib/subtitles-api'

type Tab = 'library' | 'missing' | 'activity' | 'settings'

type Target = { kind: string; id: string; mode: 'detail' | 'search' }

const tabs: { id: Tab; label: string; icon: LucideIcon }[] = [
  { id: 'library', label: 'Library', icon: LibraryIcon },
  { id: 'missing', label: 'Missing', icon: CircleAlertIcon },
  { id: 'activity', label: 'Activity', icon: ActivityIcon },
  { id: 'settings', label: 'Settings', icon: SettingsIcon },
]

const activeJobStatuses = new Set(['queued', 'running'])

function isActive(job: SubtitleJob) {
  return activeJobStatuses.has(job.status)
}

function plural(count: number, one: string, many: string) {
  return `${count} ${count === 1 ? one : many}`
}

function LibraryRow({
  item,
  canWrite,
  profileName,
  activeJob,
  writeReasonId,
  onOpen,
}: {
  item: SubtitleLibraryItem
  canWrite: boolean
  profileName: string
  activeJob?: SubtitleJob
  writeReasonId: string
  onOpen: (mode: 'detail' | 'search') => void
}) {
  const video = item.video
  const missing = item.wanted.filter((row) => row.status === 'wanted')
  return (
    <li className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:gap-5">
      <div className="flex min-w-0 flex-1 gap-3.5">
        <KindIcon kind={video.kind} />
        <div className="min-w-0 flex-1 space-y-1.5">
          <div className="flex items-center gap-2">
            <p className="min-w-0 truncate" title={video.path}>
              <span className="font-semibold">{videoTitle(video)}</span>
              <span className="ml-2 text-xs text-muted-foreground">{videoMeta(video)}</span>
            </p>
            <Badge variant={item.missing > 0 ? 'warning' : 'success'} className="ml-auto">
              {item.missing > 0 ? `${item.missing} missing` : 'Complete'}
            </Badge>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {item.sidecars.map((sidecar) => (
              <VariantBadges key={sidecar.path} item={sidecar} tone="success" />
            ))}
            {missing.map((row) => (
              <VariantBadges key={`${row.language}-${row.forced}-${row.hi}`} item={row} tone="warning" />
            ))}
            {item.sidecars.length === 0 && missing.length === 0 && (
              <span className="text-xs text-muted-foreground">No subtitle files yet</span>
            )}
            {item.outputs.length > 0 && (
              <Badge variant="neutral" className="bg-section/14 text-section">
                {`${item.outputs.length} waiting for review`}
              </Badge>
            )}
            {activeJob && (
              <StatusDot tone="info" pulse>
                {jobKindLabel(activeJob.kind)}
              </StatusDot>
            )}
          </div>
          {item.monitored ? (
            profileName && <p className="text-xs text-muted-foreground">Language profile: {profileName}</p>
          ) : (
            <p className="text-xs text-warning">Not monitored, so subtitles are not searched automatically.</p>
          )}
        </div>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Button
          size="sm"
          variant="outline"
          onClick={() => onOpen('search')}
          disabled={!canWrite}
          aria-describedby={canWrite ? undefined : writeReasonId}
          title={canWrite ? undefined : 'Requires the subtitles write permission'}
        >
          <ScanSearchIcon data-icon="inline-start" />
          Find subtitles
        </Button>
        <Button size="sm" variant="ghost" onClick={() => onOpen('detail')}>
          <Wand2Icon data-icon="inline-start" />
          {canWrite ? 'Manage subtitles' : 'View subtitles'}
        </Button>
      </div>
    </li>
  )
}

function ListSkeleton() {
  return (
    <Card className="gap-0 py-0">
      <div role="status" aria-label="Loading subtitles" className="divide-y divide-border">
        {[0, 1, 2, 3].map((row) => (
          <div key={row} className="flex items-center gap-3.5 p-4">
            <Skeleton className="size-10 rounded-lg" />
            <div className="flex-1 space-y-2">
              <Skeleton className="h-4 w-48 max-w-full" />
              <Skeleton className="h-5 w-64 max-w-full" />
            </div>
          </div>
        ))}
      </div>
    </Card>
  )
}

export function SubtitlesPage({ target }: { target?: { kind: string; id: string; mode?: 'detail' | 'search' } } = {}) {
  const { can } = useAuth()
  const canRead = can('subtitles.read')
  const canWrite = can('subtitles.write')
  const canSettingsRead = can('settings.read')
  const [tab, setTab] = useState<Tab>('library')
  const [items, setItems] = useState<SubtitleLibraryItem[]>([])
  const [wanted, setWanted] = useState<SubtitleWantedItem[]>([])
  const [jobs, setJobs] = useState<SubtitleJob[]>([])
  const [history, setHistory] = useState<SubtitleHistoryEntry[]>([])
  const [profiles, setProfiles] = useState<SubtitleProfile[]>([])
  const [providers, setProviders] = useState<SubtitleProviderStatus[]>([])
  const [settingsLoaded, setSettingsLoaded] = useState(false)
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState('')
  const [status, setStatus] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [feedback, setFeedback] = useState<{ tone: 'success' | 'error'; message: string; scope?: string } | null>(null)
  const [selected, setSelected] = useState<Target | null>(null)
  const [dismissed, setDismissed] = useState('')

  const writeReasonId = 'subtitles-write-reason'

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!canRead) {
        setLoading(false)
        return
      }
      try {
        setLoading(true)
        const [library, wantedItems, jobList, entries] = await Promise.all([
          subtitlesApi.library({ q: query.trim(), kind, status }, signal),
          subtitlesApi.wanted(signal),
          subtitlesApi.jobs(false, signal),
          subtitlesApi.history({ limit: 60 }, signal),
        ])
        if (signal?.aborted) return
        setItems(library)
        setWanted(wantedItems)
        setJobs(jobList)
        setHistory(entries)
        setError('')
      } catch (cause) {
        if (!signal?.aborted) setError(errorMessage(cause))
      } finally {
        if (!signal?.aborted) setLoading(false)
      }
      // Profiles and providers are settings data; read-only subtitle roles must not request them.
      if (!canSettingsRead) return
      try {
        const [profileList, providerStatuses] = await Promise.all([subtitlesApi.profiles(signal), subtitlesApi.providers(signal)])
        if (signal?.aborted) return
        setProfiles(profileList)
        setProviders(providerStatuses)
        setSettingsLoaded(true)
      } catch {
        // Setup guidance stays hidden when settings data is unavailable.
        if (!signal?.aborted) setSettingsLoaded(false)
      }
    },
    [query, kind, status, canRead, canSettingsRead],
  )

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const hasActiveJobs = useMemo(() => jobs.some(isActive), [jobs])
  useEffect(() => {
    if (!hasActiveJobs) return
    const timer = window.setInterval(() => {
      load().catch(() => undefined)
    }, 5000)
    return () => window.clearInterval(timer)
  }, [hasActiveJobs, load])

  const profileNames = useMemo(() => new Map(profiles.map((profile) => [profile.id, profile.name])), [profiles])
  const pendingReview = useMemo(() => items.reduce((total, item) => total + item.outputs.length, 0), [items])
  const activeJobs = useMemo(() => new Map(jobs.filter(isActive).map((job) => [`${job.videoKind}:${job.videoId}`, job])), [jobs])

  const setupGaps = useMemo(() => {
    if (!canSettingsRead || !settingsLoaded) return []
    const gaps: string[] = []
    if (profiles.length === 0) gaps.push('No language profile yet, so Constellarr does not know which subtitle languages to look for.')
    if (!providers.some((provider) => provider.configured && provider.enabled)) {
      gaps.push('No subtitle provider is connected, so no results can be found or downloaded.')
    }
    return gaps
  }, [canSettingsRead, settingsLoaded, profiles.length, providers])

  const targetKind = target?.kind ?? ''
  const targetId = target?.id ?? ''
  const targetMode = target?.mode ?? 'detail'
  // Memoize on primitive fields so an inline target prop keeps the same identity for the dialog.
  const externalTarget = useMemo<Target | null>(
    () => (targetKind && targetId ? { kind: targetKind, id: targetId, mode: targetMode } : null),
    [targetKind, targetId, targetMode],
  )
  const activeTarget = selected ?? (externalTarget && `${externalTarget.kind}:${externalTarget.id}` !== dismissed ? externalTarget : null)

  const closeDialog = () => {
    setSelected(null)
    if (externalTarget) setDismissed(`${externalTarget.kind}:${externalTarget.id}`)
  }

  const runScan = async () => {
    setError('')
    setFeedback(null)
    try {
      await subtitlesApi.scan()
      setFeedback({ tone: 'success', message: 'Looking for videos and subtitle files. Results appear here in a moment.' })
      window.setTimeout(() => load().catch(() => undefined), 1500)
    } catch (cause) {
      setFeedback({ tone: 'error', message: errorMessage(cause) })
    }
  }

  const cancelJob = async (id: string) => {
    setFeedback(null)
    try {
      await subtitlesApi.cancelJob(id)
      setFeedback({ tone: 'success', message: 'Job cancelled.', scope: id })
      await load()
    } catch (cause) {
      setFeedback({ tone: 'error', message: errorMessage(cause), scope: id })
    }
  }

  const clearFilters = () => {
    setQuery('')
    setKind('')
    setStatus('')
  }

  if (!canRead) {
    return (
      <div className="space-y-6">
        <PageHeader eyebrow="Library" icon={CaptionsIcon} title="Subtitles" description="Subtitle files, languages, and reviewing." />
        <EmptyState
          icon={LockIcon}
          title="Subtitles are restricted"
          description="Subtitle state requires the subtitles read permission. Ask an administrator for access."
        />
      </div>
    )
  }

  const filtersActive = Boolean(query.trim() || kind || status)
  const counts: Record<Tab, number | undefined> = {
    library: filtersActive ? undefined : items.length,
    missing: wanted.length,
    activity: jobs.filter(isActive).length,
    settings: undefined,
  }
  const refresh = () => load().catch((cause) => setError(errorMessage(cause)))

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow="Library"
        icon={CaptionsIcon}
        title="Subtitles"
        description="Find and manage subtitles for your movies and episodes, then review changes before they are saved."
        actions={
          <>
            <Button variant="outline" onClick={refresh}>
              <RefreshCwIcon data-icon="inline-start" className={loading ? 'animate-spin motion-reduce:animate-none' : undefined} />
              Refresh
            </Button>
            <Button
              onClick={runScan}
              disabled={!canWrite}
              aria-describedby={canWrite ? undefined : writeReasonId}
              title={canWrite ? undefined : 'Requires the subtitles write permission'}
            >
              <ScanSearchIcon data-icon="inline-start" />
              Scan library
            </Button>
          </>
        }
      />

      {feedback && !feedback.scope && <Callout tone={feedback.tone === 'error' ? 'danger' : 'success'}>{feedback.message}</Callout>}

      <Tabs
        label="Subtitle sections"
        idBase="subtitles"
        value={tab}
        onChange={setTab}
        items={tabs
          .filter((item) => item.id !== 'settings' || canSettingsRead)
          .map((item) => ({ ...item, count: counts[item.id], tone: item.id === 'missing' ? 'warning' : undefined }))}
      />

      {error && <ErrorNote onRetry={refresh}>{error}</ErrorNote>}
      {!canWrite && (
        <div id={writeReasonId}>
          <Callout>
            You can review subtitles, but searching, downloading, adjusting timing, translating, and extracting need the subtitles
            write permission.
          </Callout>
        </div>
      )}
      {tab !== 'settings' && setupGaps.length > 0 && (
        <Callout
          tone="warning"
          title="Finish subtitle setup"
          action={
            <Button size="sm" variant="outline" onClick={() => setTab('settings')}>
              <SettingsIcon data-icon="inline-start" />
              Open subtitle settings
            </Button>
          }
        >
          <ul className="list-disc space-y-1 pl-4">
            {setupGaps.map((gap) => (
              <li key={gap}>{gap}</li>
            ))}
          </ul>
        </Callout>
      )}

      <div {...tabPanelProps('subtitles', tab, true)} className="space-y-4">
        {tab === 'library' && (
          <>
            <Toolbar>
              <div className="relative min-w-48 flex-1 sm:max-w-xs">
                <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
                <Input
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder="Search titles"
                  aria-label="Filter subtitles by title"
                  className="pl-9"
                />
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
              <Select value={status} onChange={(event) => setStatus(event.target.value)} aria-label="Filter by subtitle state" className="w-full sm:w-52">
                <option value="">Any subtitle state</option>
                <option value="missing">Missing subtitles</option>
                <option value="satisfied">Complete</option>
                <option value="unmonitored">Not monitored</option>
              </Select>
              {items.length > 0 && <p className="text-xs text-muted-foreground tabular-nums sm:ml-auto">{plural(items.length, 'video', 'videos')}</p>}
            </Toolbar>
            {pendingReview > 0 && (
              <Callout tone="info" title={`${plural(pendingReview, 'subtitle is', 'subtitles are')} waiting for review`}>
                Open the video to preview the staged result, then save or discard it. Nothing changes on disk until you save.
              </Callout>
            )}
            {loading && items.length === 0 ? (
              <ListSkeleton />
            ) : items.length === 0 && filtersActive ? (
              <EmptyState
                icon={SearchIcon}
                title="No videos match this filter"
                description="Try another title or clear the filters to see the whole library."
                action={
                  <Button size="sm" variant="outline" onClick={clearFilters}>
                    Clear filters
                  </Button>
                }
              />
            ) : items.length === 0 ? (
              <EmptyState
                icon={CaptionsIcon}
                title="Subtitles start once a video is imported"
                description={
                  <>
                    <p>
                      Downloads that are still running or waiting to be imported do not appear here yet. Once a movie or episode
                      finishes downloading and is imported, Constellarr can find subtitles for it, adjust their timing, and
                      translate them.
                    </p>
                    <p className="mt-2">
                      {canWrite
                        ? 'Already imported something? Use Scan library to look for videos and subtitle files again.'
                        : 'An administrator connects the subtitle provider and language profiles in Settings.'}
                    </p>
                  </>
                }
                action={
                  <>
                    <Button asChild size="sm" variant="outline">
                      <a href="#movies">
                        <FilmIcon data-icon="inline-start" className="text-hue-movies" />
                        Movies
                      </a>
                    </Button>
                    <Button asChild size="sm" variant="outline">
                      <a href="#tv-shows">
                        <TvIcon data-icon="inline-start" className="text-hue-tv" />
                        TV shows
                      </a>
                    </Button>
                  </>
                }
              />
            ) : (
              <Card className="gap-0 py-0">
                <ul className="divide-y divide-border">
                  {items.map((item) => (
                    <LibraryRow
                      key={`${item.video.kind}-${item.video.id}`}
                      item={item}
                      canWrite={canWrite}
                      profileName={profileNames.get(item.profileId) ?? ''}
                      activeJob={activeJobs.get(`${item.video.kind}:${item.video.id}`)}
                      writeReasonId={writeReasonId}
                      onOpen={(mode) => setSelected({ kind: item.video.kind, id: item.video.id, mode })}
                    />
                  ))}
                </ul>
              </Card>
            )}
          </>
        )}

        {tab === 'missing' && (
          <>
            {wanted.length > 0 && (
              <p className="text-[13px] text-muted-foreground">Languages Constellarr is still looking for, and when it will try again.</p>
            )}
            {wanted.length === 0 ? (
              <EmptyState
                icon={CheckIcon}
                title="Nothing is missing"
                description="Every monitored video has the subtitle languages its profile asks for."
              />
            ) : (
              <Card className="gap-0 py-0">
                <ul className="divide-y divide-border">
                  {wanted.map((item) => (
                    <li
                      key={`${item.video.kind}-${item.video.id}-${item.wanted.language}-${item.wanted.forced}-${item.wanted.hi}`}
                      className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:gap-5"
                    >
                      <div className="flex min-w-0 gap-3.5">
                        <KindIcon kind={item.video.kind} />
                        <div className="min-w-0 space-y-1.5">
                          <p className="truncate" title={item.video.path}>
                            <span className="font-semibold">{videoTitle(item.video)}</span>
                            <span className="ml-2 text-xs text-muted-foreground">{videoMeta(item.video)}</span>
                          </p>
                          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1.5 text-xs text-muted-foreground">
                            <VariantBadges item={item.wanted} tone="warning" />
                            <span>{item.wanted.status === 'cutoff' ? 'Searching stopped at the cutoff' : 'Waiting to be found'}</span>
                            {item.wanted.attempts > 0 && <span>{plural(item.wanted.attempts, 'try', 'tries')}</span>}
                            {item.wanted.nextAttemptAt && <span>Next try {timeLabel(item.wanted.nextAttemptAt)}</span>}
                          </div>
                          {item.wanted.error && <p className="text-xs break-words text-destructive">{item.wanted.error}</p>}
                        </div>
                      </div>
                      <Button
                        size="sm"
                        variant="outline"
                        className="shrink-0 self-start sm:self-center"
                        onClick={() => setSelected({ kind: item.video.kind, id: item.video.id, mode: 'search' })}
                        disabled={!canWrite}
                        aria-describedby={canWrite ? undefined : writeReasonId}
                      >
                        <ScanSearchIcon data-icon="inline-start" />
                        Find subtitles
                      </Button>
                    </li>
                  ))}
                </ul>
              </Card>
            )}
          </>
        )}

        {tab === 'activity' && (
          <div className="grid items-start gap-6 lg:grid-cols-2">
            <Card className="gap-0 pb-0">
              <CardHeader className="border-b">
                <CardTitle>Running and recent tasks</CardTitle>
              </CardHeader>
              {jobs.length === 0 ? (
                <p className="px-5 py-8 text-center text-[13px] text-muted-foreground">
                  No subtitle tasks yet. Finding subtitles creates tasks you can follow here.
                </p>
              ) : (
                <ul className="divide-y divide-border">
                  {jobs.map((job) => (
                    <li key={job.id} className="space-y-2 px-5 py-3.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                          <Badge variant={statusTone(job.status)} className="capitalize">
                            {job.status}
                          </Badge>
                          {jobKindLabel(job.kind)}
                          {job.language && <Badge variant="outline">{languageName(job.language)}</Badge>}
                        </span>
                        {isActive(job) && (
                          <Button
                            size="xs"
                            variant="ghost"
                            onClick={() => cancelJob(job.id)}
                            disabled={!canWrite}
                            aria-describedby={canWrite ? undefined : writeReasonId}
                          >
                            Cancel
                          </Button>
                        )}
                      </div>
                      {isActive(job) && (
                        <ProgressBar
                          value={job.progress > 0 ? job.progress : null}
                          label={`${jobKindLabel(job.kind)} progress`}
                          tone="section"
                          size="sm"
                        />
                      )}
                      <p className="text-xs break-words text-muted-foreground">{job.detail || job.error || `${job.progress}%`}</p>
                      {job.error && <p className="text-xs break-words text-destructive">{job.error}</p>}
                      <p className="text-xs text-faint-foreground">{formatAge(job.createdAt)}</p>
                      {feedback?.scope === job.id && <ActionNote tone={feedback.tone}>{feedback.message}</ActionNote>}
                    </li>
                  ))}
                </ul>
              )}
            </Card>
            <Card className="gap-0 pb-0">
              <CardHeader className="border-b">
                <CardTitle>History</CardTitle>
              </CardHeader>
              {history.length === 0 ? (
                <p className="px-5 py-8 text-center text-[13px] text-muted-foreground">Nothing has happened with subtitles yet.</p>
              ) : (
                <ul className="divide-y divide-border">
                  {history.map((entry) => (
                    <li key={entry.id} className="flex items-start gap-3 px-5 py-3.5 text-[13px]">
                      <Badge variant={statusTone(entry.action)} className="mt-0.5">
                        {historyActionLabel(entry.action)}
                      </Badge>
                      <span className="min-w-0 flex-1">
                        <span className="break-words">{entry.message}</span>
                        <span className="block text-xs text-muted-foreground">
                          {entry.language && `${languageName(entry.language)} · `}
                          {timeLabel(entry.createdAt)}
                        </span>
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          </div>
        )}

        {tab === 'settings' && canSettingsRead && (
          <SubtitleSettings
            profiles={profiles}
            onChanged={() => {
              load().catch((cause) => setError(errorMessage(cause)))
            }}
          />
        )}
      </div>

      <SubtitleDetailDialog
        target={activeTarget}
        profiles={profiles}
        providerReady={settingsLoaded ? providers.some((provider) => provider.configured && provider.enabled) : undefined}
        canWrite={canWrite}
        canSettingsRead={canSettingsRead}
        onClose={closeDialog}
        onChanged={() => {
          load().catch(() => undefined)
        }}
      />
    </div>
  )
}
