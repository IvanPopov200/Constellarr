import { useCallback, useEffect, useRef, useState } from 'react'
import { DownloadIcon, LanguagesIcon, RefreshCwIcon, TimerIcon, Trash2Icon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogClose, DialogDescription, DialogShell, DialogTitle } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNote, Skeleton, SkeletonRows } from '@/components/ui/feedback'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { Tabs, tabPanelProps } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { HistoryRow, MissingLine, Thumb, activeJob, advancedTimingDetail, jobResult, sourceLabel, syncedText, variantText } from '@/components/subtitles-ui'
import { OutputList } from '@/components/subtitles-review'
import { ExtractPanel, FindPanel, TaskFooter, TimingPanel, TranslatePanel, UploadPanel, type Task, type ToolContext } from '@/components/subtitles-tools'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, useLive } from '@/lib/discovery-api'
import { formatBytes } from '@/lib/format'
import { itemLink } from '@/lib/navigation'
import {
  absoluteTime,
  relativeTime,
  subtitleProfileName,
  subtitlesApi,
  type SubtitleDetail,
  type SubtitleJob,
  type SubtitleOutput,
  type SubtitleProfile,
  type SubtitleStream,
} from '@/lib/subtitles-api'

type Target = { kind: string; id: string; mode: 'detail' | 'search' }

type SheetProps = {
  profiles: SubtitleProfile[]
  canWrite: boolean
  providerReady?: boolean
  translationEnabled?: boolean
  aiReady?: boolean
  onChanged: () => void
  onOpenSettings?: () => void
}

const tasks: { id: Task; label: string }[] = [
  { id: 'overview', label: 'Overview' },
  { id: 'find', label: 'Find' },
  { id: 'upload', label: 'Upload' },
  { id: 'timing', label: 'Timing' },
  { id: 'translate', label: 'Translate' },
  { id: 'extract', label: 'Extract' },
]

const sleep = (ms: number) => new Promise((resolve) => window.setTimeout(resolve, ms))

export function SubtitleDetailDialog({ target, onClose, ...props }: SheetProps & { target: Target | null; onClose: () => void }) {
  // The last target stays rendered while the sheet animates closed; a new video remounts the body with fresh state.
  const [shown, setShown] = useState(target)
  const fromToast = useRef(false)
  if (target && (target.kind !== shown?.kind || target.id !== shown.id || target.mode !== shown.mode)) setShown(target)

  // Toasts sit outside the sheet, so pressing their Undo would otherwise count as a click outside that closes it.
  useEffect(() => {
    const remember = (event: Event) => {
      fromToast.current = event.type === 'pointerdown' && event.target instanceof Element && event.target.closest('[aria-live]') !== null
    }
    document.addEventListener('pointerdown', remember, true)
    document.addEventListener('keydown', remember, true)
    return () => {
      document.removeEventListener('pointerdown', remember, true)
      document.removeEventListener('keydown', remember, true)
    }
  }, [])

  return (
    <DialogShell open={target !== null} onClose={() => !fromToast.current && onClose()} variant="sheet" size="lg" title="Subtitles" header={false} bodyClassName="flex flex-col p-0 overflow-hidden">
      {shown && <SheetBody key={`${shown.kind}:${shown.id}`} target={shown} {...props} />}
    </DialogShell>
  )
}

function SheetBody({ target, profiles, canWrite, providerReady, translationEnabled, aiReady, onChanged, onOpenSettings }: SheetProps & { target: Target }) {
  const { kind, id } = target
  const [detail, setDetail] = useState<SubtitleDetail | null>(null)
  const [loadError, setLoadError] = useState('')
  const [task, setTask] = useState<Task>(canWrite && target.mode === 'search' ? 'find' : 'overview')
  const [streams, setStreams] = useState<{ list: SubtitleStream[]; loading: boolean; error: string }>({ list: [], loading: true, error: '' })
  const [job, setJob] = useState<ToolContext['job']>(null)
  const [note, setNote] = useState<ToolContext['note']>({})
  const [produced, setProduced] = useState<ToolContext['produced']>({})
  const [timingPath, setTimingPath] = useState('')
  const [translatePath, setTranslatePath] = useState('')
  const alive = useRef(true)
  const closeButton = useRef<HTMLButtonElement>(null)
  const loaded = detail !== null

  const reload = useCallback(async () => {
    try {
      const next = await subtitlesApi.detail(kind, id)
      if (!alive.current) return null
      setDetail(next)
      setLoadError('')
      const keepFile = (path: string) => next.sidecars.some((file) => file.path === path) ? path : next.sidecars[0]?.path ?? ''
      setTimingPath(keepFile)
      setTranslatePath(keepFile)
      return next
    } catch (cause) {
      if (alive.current) setLoadError(errorMessage(cause))
      return null
    }
  }, [kind, id])

  useEffect(() => {
    alive.current = true
    void reload()
    subtitlesApi
      .streams(kind, id)
      .then((list) => alive.current && setStreams({ list, loading: false, error: '' }))
      .catch((cause) => alive.current && setStreams({ list: [], loading: false, error: errorMessage(cause) }))
    return () => {
      alive.current = false
    }
  }, [kind, id, reload])

  // The sheet opens with focus on Close; once the tasks render, the active one is the better place to start.
  useEffect(() => {
    if (loaded && document.activeElement === closeButton.current) document.getElementById(`subtitle-task-tab-${task}`)?.focus()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only when the detail first arrives
  }, [loaded])

  // Follows one job until it settles, then refreshes the video and the page behind the sheet.
  const run = async (scope: Task, label: string, create: () => Promise<SubtitleJob>, replaces: SubtitleOutput[] = []) => {
    setNote((current) => ({ ...current, [scope]: undefined }))
    let current: SubtitleJob
    try {
      current = await create()
    } catch (cause) {
      setNote((notes) => ({ ...notes, [scope]: { message: errorMessage(cause), error: true } }))
      return
    }
    setJob({ task: scope, job: current })
    onChanged()
    if (scope === 'overview') await reload() // Try another already recycled the previous file.
    for (let polls = 0; alive.current && activeJob(current) && polls < 500; polls++) {
      await sleep(1200)
      try {
        current = await subtitlesApi.job(current.id)
      } catch (cause) {
        current = { ...current, status: 'failed', error: errorMessage(cause) }
      }
      if (alive.current) setJob({ task: scope, job: current })
    }
    if (!alive.current) return
    onChanged()
    if (activeJob(current)) {
      toast(`${label} is still running. Follow it under Activity.`)
      return
    }
    setJob(null)
    const next = await reload()
    const outputId = current.result?.outputId
    if (current.status === 'failed') {
      const message = `${label} failed: ${current.error || current.detail || 'no reason given'}`
      setNote((notes) => ({ ...notes, [scope]: { message, error: true } }))
    } else if (current.status === 'cancelled') toast(`${label} cancelled.`)
    else if (!next) toast(`${label} finished. Reopen this video to check the result.`)
    else if (outputId && next.outputs.some((output) => output.id === outputId)) {
      setProduced((done) => ({ ...done, [scope]: outputId }))
      const message = jobResult(current, true)
      setNote((notes) => ({ ...notes, [scope]: { message } }))
      toast(`${label} is ready to review.`, { tone: 'success' })
      if (replaces.length > 0) {
        await Promise.allSettled(replaces.map((output) => subtitlesApi.discardOutput(output.id)))
        await reload()
      }
    } else if (advancedTimingDetail(current.detail)) {
      setProduced((done) => ({ ...done, [scope]: undefined }))
      const message = replaces.length ? `${current.detail} Your earlier result is still in Overview.` : current.detail
      setNote((notes) => ({ ...notes, [scope]: { message } }))
    } else {
      const message = jobResult(current, false)
      if (message) setNote((notes) => ({ ...notes, [scope]: { message } }))
      toast(`${label} finished and was saved.`, { tone: 'success' })
    }
  }

  const cancel = async () => {
    if (!job) return
    try {
      await subtitlesApi.cancelJob(job.job.id)
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    }
  }

  const video = detail?.video
  const header = (
    <header className="flex shrink-0 items-start gap-4 border-b border-border px-5 pt-5 pb-4">
      {video ? <Thumb video={video} className="h-[72px] w-12 rounded-md" /> : !loadError && <Skeleton className="h-[72px] w-12 rounded-md" />}
      <div className="min-w-0 flex-1 space-y-1 pt-0.5">
        <DialogTitle className="text-[17px] leading-snug font-semibold tracking-[-0.015em] break-words">
          {video ? (video.seriesTitle ?? video.title) : loadError ? 'Video unavailable' : 'Loading…'}
        </DialogTitle>
        <DialogDescription className="text-[13px] text-muted-foreground">
          {video ? [video.seriesTitle && video.title, video.year > 0 && video.year].filter(Boolean).join(' · ') || 'Movie' : ' '}
        </DialogDescription>
        {detail && !canWrite && <p className="text-[13px] text-muted-foreground">View only</p>}
      </div>
      <DialogClose asChild>
        <Button ref={closeButton} variant="ghost" size="icon-sm" aria-label="Close" className="-mt-1 -mr-2 pointer-coarse:size-11">
          <XIcon />
        </Button>
      </DialogClose>
    </header>
  )

  if (!detail) {
    return (
      <>
        {header}
        <div className="flex-1 overflow-y-auto px-5 py-5">
          {loadError ? <ErrorNote onRetry={() => void reload()}>{loadError}</ErrorNote> : <SkeletonRows rows={3} label="Loading subtitles" />}
        </div>
      </>
    )
  }

  const ctx: ToolContext = { kind, id, detail, canWrite, job, note, produced, run, cancel: () => void cancel(), reload: () => void reload().then(onChanged) }
  const open = (next: Task, path?: string) => {
    if (path && next === 'timing') setTimingPath(path)
    if (path && next === 'translate') setTranslatePath(path)
    setTask(next)
  }

  return (
    <>
      {header}
      {canWrite && (
        <Tabs
          label="Subtitle tasks"
          idBase="subtitle-task"
          value={task}
          onChange={setTask}
          className="shrink-0 px-5"
          items={tasks.map((item) => ({ ...item, count: item.id === 'overview' ? detail.outputs.length : undefined, tone: 'warning' }))}
        />
      )}
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pt-5 pb-[calc(1.25rem+env(safe-area-inset-bottom))]">
        <div {...tabPanelProps('subtitle-task', 'overview', task === 'overview')}>
          <Overview ctx={ctx} profiles={profiles} open={open} />
        </div>
        {canWrite && (
          <>
            <div {...tabPanelProps('subtitle-task', 'find', task === 'find')}>
              <FindPanel key={detail.history.find((entry) => entry.action === 'deleted')?.id} ctx={ctx} active={task === 'find'} providerReady={providerReady} onOpenSettings={onOpenSettings} />
            </div>
            <div {...tabPanelProps('subtitle-task', 'upload', task === 'upload')}>
              <UploadPanel ctx={ctx} onDone={() => setTask('overview')} />
            </div>
            <div {...tabPanelProps('subtitle-task', 'timing', task === 'timing')}>
              {detail.sidecars.length > 0 ? <TimingPanel ctx={ctx} path={timingPath} onPath={setTimingPath} streams={streams.list} /> : <NoFiles open={open} />}
            </div>
            <div {...tabPanelProps('subtitle-task', 'translate', task === 'translate')}>
              {detail.sidecars.length > 0 ? (
                <TranslatePanel ctx={ctx} path={translatePath} onPath={setTranslatePath} enabled={translationEnabled} aiReady={aiReady} onOpenSettings={onOpenSettings} />
              ) : (
                <NoFiles open={open} />
              )}
            </div>
            <div {...tabPanelProps('subtitle-task', 'extract', task === 'extract')}>
              <ExtractPanel ctx={ctx} streams={streams.list} loading={streams.loading} error={streams.error} onFind={() => setTask('find')} />
            </div>
          </>
        )}
      </div>
    </>
  )
}

function NoFiles({ open }: { open: (task: Task) => void }) {
  return (
    <p className="text-[13px] text-muted-foreground">
      There is no subtitle file to work with yet.{' '}
      <button type="button" onClick={() => open('find')} className="font-medium text-foreground underline decoration-foreground/30 underline-offset-4 outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring">
        Find one
      </button>{' '}
      or{' '}
      <button type="button" onClick={() => open('extract')} className="font-medium text-foreground underline decoration-foreground/30 underline-offset-4 outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring">
        extract it from the video
      </button>
      .
    </p>
  )
}

function Overview({ ctx, profiles, open }: { ctx: ToolContext; profiles: SubtitleProfile[]; open: (task: Task, path?: string) => void }) {
  const { detail, canWrite } = ctx
  const owner = detail.video.kind === 'episode' ? itemLink('tv-shows', detail.video.seriesId ?? '') : itemLink('movies', detail.video.id)
  const missing = detail.wanted.filter((row) => row.status === 'wanted')
  const notNeeded = detail.wanted.filter((row) => row.status === 'cutoff')
  // Icon actions keep their labels on phones, where there is no hover tooltip.
  const fileAction = 'pointer-coarse:h-11 sm:w-8 sm:px-0'

  return (
    <div className="space-y-8">
      <OutputList title="Waiting for review" outputs={detail.outputs} sidecars={detail.sidecars} canWrite={canWrite} onSettled={ctx.reload} />

      <section className="space-y-3">
        <SectionHeader
          title="Files"
          action={
            canWrite && (
              <Button size="sm" variant="outline" className="pointer-coarse:h-11" onClick={() => open('find')}>
                Find subtitles
              </Button>
            )
          }
        />
        {detail.sidecars.length === 0 && missing.length === 0 ? (
          <p className="text-[13px] text-muted-foreground">No subtitle files, and the profile asks for no languages.</p>
        ) : (
          <ul className="divide-y divide-border border-y border-border">
            {detail.sidecars.map((sidecar) => (
              <li key={sidecar.path} className="flex min-h-14 flex-wrap items-center gap-x-3 gap-y-1 py-2">
                <div className="min-w-0 flex-1 basis-52">
                  <p className="truncate text-[13.5px] font-medium" title={sidecar.path}>
                    {variantText(sidecar)}
                  </p>
                  <p className="figures mt-0.5 text-[12.5px] text-muted-foreground">
                    {sidecar.format.toUpperCase()} · {formatBytes(sidecar.size)} · {sourceLabel(sidecar.source)} ·{' '}
                    {syncedText(sidecar) && `${syncedText(sidecar)} · `}
                    <time title={absoluteTime(sidecar.updatedAt)}>{relativeTime(sidecar.updatedAt)}</time>
                  </p>
                </div>
                <div className="flex flex-wrap items-center gap-1 max-sm:-ml-3">
                  <Button asChild variant="ghost" size="sm" className={fileAction}>
                    <a href={subtitlesApi.fileUrl(sidecar.kind, sidecar.videoId, sidecar.path)} download aria-label={`Download the ${variantText(sidecar)} file`} title="Download file">
                      <DownloadIcon />
                      <span className="sm:sr-only">Download</span>
                    </a>
                  </Button>
                  {canWrite && (
                    <>
                      <Button variant="ghost" size="sm" className={fileAction} aria-label={`Adjust timing of ${variantText(sidecar)}`} title="Adjust timing" onClick={() => open('timing', sidecar.path)}>
                        <TimerIcon />
                        <span className="sm:sr-only">Timing</span>
                      </Button>
                      <Button variant="ghost" size="sm" className={fileAction} aria-label={`Translate ${variantText(sidecar)}`} title="Translate" onClick={() => open('translate', sidecar.path)}>
                        <LanguagesIcon />
                        <span className="sm:sr-only">Translate</span>
                      </Button>
                      {sidecar.fileId && (
                        <ConfirmDialog
                          trigger={
                            <Button variant="ghost" size="sm" className={fileAction} disabled={ctx.job !== null} aria-label={`Try another ${variantText(sidecar)} subtitle`} title="Try another">
                              <RefreshCwIcon />
                              <span className="sm:sr-only">Try another</span>
                            </Button>
                          }
                          title={`Try another ${variantText(sidecar)} subtitle?`}
                          description="This file moves to the library's .recycle folder and later searches skip it. The next match at or above the minimum score takes its place. If none qualifies, the language stays missing."
                          confirmLabel="Try another"
                          tone="default"
                          onConfirm={async () => {
                            const { job, message } = await subtitlesApi.tryAnother(sidecar.kind, sidecar.videoId, sidecar.path)
                            toast(job ? `Downloading another ${variantText(sidecar)} subtitle.` : message)
                            if (job) void ctx.run('overview', 'Download', async () => job)
                            else ctx.reload()
                          }}
                        />
                      )}
                      <ConfirmDialog
                        trigger={
                          <Button variant="ghost" size="sm" className={fileAction} aria-label={`Delete ${variantText(sidecar)}`} title="Delete file">
                            <Trash2Icon />
                            <span className="sm:sr-only">Delete</span>
                          </Button>
                        }
                        title={`Delete the ${variantText(sidecar)} subtitles?`}
                        description={`The file moves to the library's .recycle folder, where you can restore it by hand.${sidecar.fileId ? ' Later searches skip this download. You can allow it again in Find.' : ''}`}
                        confirmLabel="Delete"
                        onConfirm={async () => {
                          await subtitlesApi.deleteFile(sidecar.kind, sidecar.videoId, sidecar.path)
                          toast(`Deleted ${variantText(sidecar)} subtitles.`)
                          ctx.reload()
                        }}
                      />
                    </>
                  )}
                </div>
              </li>
            ))}
            {missing.map((row) => (
              <li key={`${row.language}-${row.forced}-${row.hi}`} className="flex min-h-14 flex-col justify-center py-2">
                <p className="truncate text-[13.5px] font-medium text-muted-foreground">{variantText(row)}</p>
                <p className="figures mt-0.5 text-[12.5px] text-faint-foreground">
                  <MissingLine row={row} />
                </p>
              </li>
            ))}
          </ul>
        )}
        {(ctx.job?.task === 'overview' || ctx.note.overview) && <TaskFooter task="overview" ctx={ctx}>{null}</TaskFooter>}
        {notNeeded.length > 0 && (
          <p className="text-[12.5px] text-faint-foreground">Not needed once the profile has enough languages: {notNeeded.map(variantText).join(', ')}</p>
        )}
      </section>

      <section className="space-y-1">
        <SectionHeader title="Subtitle languages" />
        <p className="text-[13px] text-muted-foreground">
          {subtitleProfileName(detail.profileId, profiles)}, chosen in the{' '}
          {detail.video.kind === 'episode' ? (detail.video.seriesId ? <a href={owner} className="text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground">series settings</a> : 'series settings') : <a href={owner} className="text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground">movie settings</a>}
          .
        </p>
      </section>

      {detail.history.length > 0 && (
        <section className="space-y-1">
          <SectionHeader title="Activity" />
          <ul className="divide-y divide-border">
            {detail.history.slice(0, 8).map((entry) => (
              <HistoryRow key={entry.id} entry={entry} />
            ))}
          </ul>
        </section>
      )}

      <Disclosure title="File details">
        <dl className="divide-y divide-border">
          <MetaRow label="Video file">
            <span className="font-mono text-xs break-all">{detail.video.path}</span>
          </MetaRow>
          {detail.video.imdbId && <MetaRow label="IMDb">{detail.video.imdbId}</MetaRow>}
        </dl>
      </Disclosure>
    </div>
  )
}

type SheetSettings = Pick<SheetProps, 'profiles' | 'providerReady' | 'translationEnabled' | 'aiReady'>

// Title pages and Wanted lists open the sheet in place with the subtitle settings it needs.
export function TitleSubtitleDialog({ target, onClose, onChanged }: { target: Target | null; onClose: () => void; onChanged: () => void }) {
  const { can } = useAuth()
  const canSettingsRead = can('settings.read')
  const settings = useLive<SheetSettings | null>(`subtitle-sheet-${canSettingsRead && target !== null}`, async (signal) => {
    if (!canSettingsRead || !target) return null
    const [profiles, providers, config, ai] = await Promise.all([
      subtitlesApi.profiles(signal),
      subtitlesApi.providers(signal),
      subtitlesApi.config(signal),
      discoveryApi.aiSettings(signal).catch(() => null),
    ])
    return {
      profiles,
      providerReady: providers.some((provider) => provider.configured && provider.enabled),
      translationEnabled: config.ai.enabled,
      aiReady: ai ? Boolean(ai.model) : undefined,
    }
  }).data
  return (
    <SubtitleDetailDialog
      target={target}
      profiles={settings?.profiles ?? []}
      providerReady={settings?.providerReady}
      translationEnabled={settings?.translationEnabled}
      aiReady={settings?.aiReady}
      canWrite={can('subtitles.write')}
      onClose={onClose}
      onChanged={onChanged}
      onOpenSettings={
        canSettingsRead
          ? () => {
              onClose()
              window.location.hash = 'connections'
            }
          : undefined
      }
    />
  )
}
