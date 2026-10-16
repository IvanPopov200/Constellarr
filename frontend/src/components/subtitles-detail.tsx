import { useCallback, useEffect, useRef, useState } from 'react'
import {
  CaptionsIcon,
  DownloadIcon,
  FileDownIcon,
  LanguagesIcon,
  PlayIcon,
  RefreshCwIcon,
  ScanSearchIcon,
  TimerIcon,
} from 'lucide-react'
import { cn } from 'cn'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Switch } from '@/components/ui/checkbox'
import { Callout, EmptyState, ErrorNote, LoadingState, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { Segmented, Tabs, tabPanelProps } from '@/components/ui/tabs'
import {
  ActionNote,
  KindIcon,
  VariantBadges,
  historyActionLabel,
  languageName,
  languageOptions,
  sourceLabel,
  statusTone,
  variantText,
  videoMeta,
  videoTitle,
} from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import {
  subtitlesApi,
  timeLabel,
  type SubtitleDetail,
  type SubtitleJob,
  type SubtitleOutput,
  type SubtitleProfile,
  type SubtitleResult,
  type SubtitleSidecar,
  type SubtitleStream,
} from '@/lib/subtitles-api'

type Target = { kind: string; id: string; mode: 'detail' | 'search' } | null
type Task = 'subtitles' | 'find' | 'timing' | 'translate' | 'extract'
type Feedback = { scope: string; tone: 'success' | 'error' | 'warning'; message: string }
type SyncMode = 'offset' | 'fps' | 'audio' | 'reference'

const tasks: { id: Task; label: string; icon: typeof CaptionsIcon }[] = [
  { id: 'subtitles', label: 'Subtitles', icon: CaptionsIcon },
  { id: 'find', label: 'Find', icon: ScanSearchIcon },
  { id: 'timing', label: 'Timing', icon: TimerIcon },
  { id: 'translate', label: 'Translate', icon: LanguagesIcon },
  { id: 'extract', label: 'Extract', icon: FileDownIcon },
]

const activeJobStatuses = new Set(['queued', 'running'])

const maxJobPolls = 200 // fallback bound; longer jobs stay visible and are followed on the Activity tab.

const previewCues = 8

const syncModes: { value: SyncMode; label: string; hint: string }[] = [
  { value: 'offset', label: 'Offset', hint: 'Shift every line by a fixed number of seconds. Instant.' },
  { value: 'fps', label: 'Frame rate', hint: 'Convert between frame rates, for example 25 to 23.976. Instant.' },
  { value: 'audio', label: 'Audio', hint: 'Match the lines to the speech in the video with the bundled ffsubsync helper.' },
  { value: 'reference', label: 'Reference', hint: 'Match the lines to another subtitle that already fits, using the bundled ffsubsync helper.' },
]

const writeReasonId = 'subtitle-dialog-write-reason'

function sidecarLabel(sidecar: SubtitleSidecar) {
  return `${variantText(sidecar)} · ${sidecar.format.toUpperCase()}`
}

function subtitleStreamLabel(stream: SubtitleStream) {
  return `${variantText(stream)} · track ${stream.index}`
}

function audioStreamLabel(stream: SubtitleStream) {
  return `${languageName(stream.language)}${stream.channels ? ` · ${stream.channels} channels` : ''} · track ${stream.index}`
}

function cueBlocks(text: string) {
  return text.replace(/\r\n?/g, '\n').trim().split(/\n{2,}/)
}

function JobProgress({ job, canWrite, onCancel }: { job: SubtitleJob; canWrite: boolean; onCancel: () => void }) {
  const active = activeJobStatuses.has(job.status)
  return (
    <div role="status" className="well space-y-2.5 p-3 text-[13px]">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant={statusTone(job.status)} className="capitalize">
          {job.status}
        </Badge>
        <span className="min-w-0 flex-1 break-words text-muted-foreground">{job.detail || job.error || `${job.progress}%`}</span>
        {active && canWrite && (
          <Button size="xs" variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        )}
      </div>
      {active && <ProgressBar value={job.progress > 0 ? job.progress : null} label="Job progress" tone="section" size="sm" />}
    </div>
  )
}

function Cue({ label, text, className }: { label?: string; text: string; className?: string }) {
  return (
    <div className={cn('min-w-0', className)}>
      {label && <p className="eyebrow mb-1 font-sans sm:hidden">{label}</p>}
      <pre className="font-mono text-xs leading-relaxed break-words whitespace-pre-wrap">{text}</pre>
    </div>
  )
}

// Staged cues sit beside the current file so a reviewer sees exactly what saving changes.
function OutputPreview({ output }: { output: SubtitleOutput }) {
  const [current, setCurrent] = useState<string[] | null>(null)
  const { originPath, videoKind, videoId } = output
  useEffect(() => {
    if (!originPath) return
    const controller = new AbortController()
    fetch(subtitlesApi.fileUrl(videoKind, videoId, originPath), { signal: controller.signal })
      .then((response) => (response.ok ? response.text() : Promise.reject(new Error(String(response.status)))))
      .then((text) => !controller.signal.aborted && setCurrent(cueBlocks(text)))
      .catch(() => undefined)
    return () => controller.abort()
  }, [originPath, videoKind, videoId])
  const staged = cueBlocks(output.payload ?? '')
  return (
    <div className="overflow-hidden rounded-lg border border-border bg-inset">
      {current && (
        <div className="hidden grid-cols-2 gap-4 border-b border-border px-3 py-2 sm:grid">
          <span className="eyebrow">Current file</span>
          <span className="eyebrow">After saving</span>
        </div>
      )}
      <div className="max-h-96 divide-y divide-border overflow-auto">
        {staged.slice(0, previewCues).map((block, index) => {
          const before = current?.[index]
          return (
            <div key={index} className={cn('grid gap-3 px-3 py-2.5', before !== undefined && 'sm:grid-cols-2 sm:gap-4')}>
              {before !== undefined && <Cue label="Current file" text={before} className="text-muted-foreground" />}
              <Cue
                label={before !== undefined ? 'After saving' : undefined}
                text={block}
                className={cn(before !== undefined && before !== block && '-m-1 rounded-md bg-success/[0.07] p-1')}
              />
            </div>
          )
        })}
      </div>
      {staged.length > previewCues && (
        <p className="border-t border-border px-3 py-2 text-xs text-muted-foreground">{`…and ${staged.length - previewCues} more ${staged.length - previewCues === 1 ? 'cue' : 'cues'}`}</p>
      )}
    </div>
  )
}

export function SubtitleDetailDialog({
  target,
  profiles,
  canWrite,
  canSettingsRead,
  providerReady,
  onClose,
  onChanged,
}: {
  target: Target
  profiles: SubtitleProfile[]
  canWrite: boolean
  canSettingsRead: boolean
  providerReady?: boolean
  onClose: () => void
  onChanged: () => void
}) {
  const [task, setTask] = useState<Task>('subtitles')
  const [detail, setDetail] = useState<SubtitleDetail | null>(null)
  const [streams, setStreams] = useState<SubtitleStream[]>([])
  const [streamsError, setStreamsError] = useState('')
  const [streamsLoading, setStreamsLoading] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [feedback, setFeedback] = useState<Feedback | null>(null)
  const [job, setJob] = useState<{ job: SubtitleJob; task: Task } | null>(null)
  const [results, setResults] = useState<SubtitleResult[]>([])
  const [warnings, setWarnings] = useState<string[]>([])
  const [searching, setSearching] = useState(false)
  const [previewID, setPreviewID] = useState('')
  const [busyOutput, setBusyOutput] = useState('')
  const [profileID, setProfileID] = useState('')
  const [monitored, setMonitored] = useState(true)

  const [syncPath, setSyncPath] = useState('')
  const [syncMode, setSyncMode] = useState<SyncMode>('offset')
  const [offset, setOffset] = useState('0')
  const [fpsFrom, setFpsFrom] = useState('25')
  const [fpsTo, setFpsTo] = useState('23.976')
  const [referencePath, setReferencePath] = useState('')
  const [audioStream, setAudioStream] = useState('-1')
  const [maxOffset, setMaxOffset] = useState('')
  const [minScore, setMinScore] = useState('')
  const [noFixFramerate, setNoFixFramerate] = useState(false)
  const [goldenSection, setGoldenSection] = useState(false)
  const [syncPreview, setSyncPreview] = useState(true)

  const [translatePath, setTranslatePath] = useState('')
  const [translateLanguage, setTranslateLanguage] = useState('')
  const [extractStream, setExtractStream] = useState('-1')
  const [extractLanguage, setExtractLanguage] = useState('')
  const [extractPreview, setExtractPreview] = useState(true)

  const cancelled = useRef(false)
  const activeTarget = useRef('')
  const outputsRef = useRef(0)
  useEffect(() => {
    cancelled.current = false
    return () => {
      cancelled.current = true
    }
  }, [])

  const reload = useCallback(async () => {
    if (!target) return undefined
    const next = await subtitlesApi.detail(target.kind, target.id)
    setDetail(next)
    outputsRef.current = next.outputs.length
    return next
  }, [target])

  const load = useCallback(
    async (active: { kind: string; id: string; mode: 'detail' | 'search' }, signal?: AbortSignal) => {
      setTask(active.mode === 'search' ? 'find' : 'subtitles')
      try {
        setLoading(true)
        setFeedback(null)
        setJob(null)
        setResults([])
        setWarnings([])
        setPreviewID('')
        setSyncPreview(true)
        setExtractPreview(true)
        const loaded = await subtitlesApi.detail(active.kind, active.id, signal)
        if (signal?.aborted) return
        setDetail(loaded)
        outputsRef.current = loaded.outputs.length
        setProfileID(loaded.profileId)
        setMonitored(loaded.monitored)
        const first = loaded.sidecars[0]
        setSyncPath(first?.path ?? '')
        setTranslatePath(first?.path ?? '')
        setReferencePath(loaded.sidecars.find((item) => item.path !== first?.path)?.path ?? '')
        setTranslateLanguage(
          (loaded.wanted ?? []).map((row) => row.language).find((code) => code && code !== first?.language) ?? '',
        )
        setError('')
      } catch (cause) {
        if (!signal?.aborted) setError(errorMessage(cause))
      } finally {
        if (!signal?.aborted) setLoading(false)
      }
      try {
        setStreamsLoading(true)
        const list = await subtitlesApi.streams(active.kind, active.id, signal)
        if (!signal?.aborted) {
          setStreams(list)
          setStreamsError('')
        }
      } catch (cause) {
        if (!signal?.aborted) setStreamsError(errorMessage(cause))
      } finally {
        if (!signal?.aborted) setStreamsLoading(false)
      }
    },
    [],
  )

  useEffect(() => {
    // A closed dialog or another video stops the previous job poll from reporting into this one.
    activeTarget.current = target ? `${target.kind}:${target.id}` : ''
    if (!target) return
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(target, controller.signal)
    return () => controller.abort()
  }, [target, load])

  const noteFor = (scope: string) =>
    feedback?.scope === scope ? <Callout tone={feedback.tone === 'error' ? 'danger' : feedback.tone}>{feedback.message}</Callout> : null

  const video = detail?.video
  const sidecars = detail?.sidecars ?? []
  const wantedRows = detail?.wanted ?? []
  const missingRows = wantedRows.filter((row) => row.status === 'wanted')
  const outputs = detail?.outputs ?? []
  const subtitleStreams = streams.filter((stream) => stream.type === 'subtitle')
  const audioStreams = streams.filter((stream) => stream.type === 'audio')

  // waitJob follows a queued job until it finishes, the dialog closes, or another video is opened.
  const waitJob = useCallback(
    async (created: SubtitleJob, label: string, scope: Task) => {
      const startedFor = activeTarget.current
      setJob({ job: created, task: scope })
      let failure = ''
      let outcome = 'done'
      let finished = false
      for (let attempt = 0; attempt < maxJobPolls && !cancelled.current; attempt++) {
        await new Promise((resolve) => window.setTimeout(resolve, 1200))
        if (startedFor !== activeTarget.current) return
        try {
          const current = await subtitlesApi.job(created.id)
          if (startedFor !== activeTarget.current) return
          setJob({ job: current, task: scope })
          if (current.status === 'queued' || current.status === 'running') continue
          finished = true
          if (current.status === 'cancelled') outcome = 'cancelled'
          else if (current.status !== 'done') {
            outcome = 'failed'
            failure = current.error || current.detail || current.status
          }
          break
        } catch (cause) {
          if (startedFor !== activeTarget.current) return
          finished = true
          outcome = 'failed'
          failure = errorMessage(cause)
          break
        }
      }
      if (cancelled.current || startedFor !== activeTarget.current) return
      const before = outputsRef.current
      const next = await reload().catch(() => undefined)
      if (cancelled.current || startedFor !== activeTarget.current) return
      if (!finished) {
        // Keep the last job state visible and point at the page that keeps following it.
        setFeedback({ scope, tone: 'warning', message: `${label} is still running. Follow it under Subtitles → Activity.` })
        onChanged()
        return
      }
      setJob(null)
      if (outcome === 'failed') {
        setFeedback({ scope, tone: 'error', message: `${label} failed: ${failure}` })
      } else if (outcome === 'cancelled') {
        setFeedback({ scope, tone: 'success', message: `${label} cancelled.` })
      } else if (next && next.outputs.length > before) {
        setFeedback({
          scope,
          tone: 'success',
          message: `${label} finished. The result is waiting for review under Subtitles — preview it and save it when it looks right.`,
        })
      } else {
        setFeedback({ scope, tone: 'success', message: `${label} finished. Nothing is waiting for review.` })
      }
      onChanged()
    },
    [onChanged, reload],
  )

  const runSearch = async () => {
    if (!target || !detail) return
    setSearching(true)
    setFeedback(null)
    setWarnings([])
    try {
      const languages = missingRows
        .map((row) => ({ code: row.language, forced: row.forced, hi: row.hi }))
      const outcome = await subtitlesApi.search(target.kind, target.id, languages)
      setResults(outcome.results)
      setWarnings(outcome.warnings)
    } catch (cause) {
      setFeedback({ scope: 'find', tone: 'error', message: errorMessage(cause) })
    } finally {
      setSearching(false)
    }
  }

  const download = async (result: SubtitleResult) => {
    if (!target) return
    setFeedback(null)
    try {
      const created = await subtitlesApi.download(target.kind, target.id, {
        providerId: result.providerId,
        fileId: result.fileId,
        language: result.language,
        forced: result.forced,
        hi: result.hi,
        fileName: result.fileName,
      })
      await waitJob(created, 'Download', 'find')
    } catch (cause) {
      setFeedback({ scope: 'find', tone: 'error', message: errorMessage(cause) })
    }
  }

  const runSync = async () => {
    if (!target) return
    setFeedback(null)
    try {
      const created = await subtitlesApi.sync(target.kind, target.id, {
        path: syncPath,
        mode: syncMode,
        offsetSeconds: Number(offset) || 0,
        fpsFrom: Number(fpsFrom) || 0,
        fpsTo: Number(fpsTo) || 0,
        referencePath,
        audioStream: Number(audioStream),
        maxOffsetSeconds: maxOffset ? Number(maxOffset) : undefined,
        minScore: minScore ? Number(minScore) : undefined,
        noFixFramerate,
        goldenSectionSearch: goldenSection,
        preview: syncPreview,
      })
      await waitJob(created, 'Timing adjustment', 'timing')
    } catch (cause) {
      setFeedback({ scope: 'timing', tone: 'error', message: errorMessage(cause) })
    }
  }

  const runTranslate = async () => {
    if (!target) return
    setFeedback(null)
    try {
      const created = await subtitlesApi.translate(target.kind, target.id, {
        path: translatePath,
        language: translateLanguage,
      })
      await waitJob(created, 'Translation', 'translate')
    } catch (cause) {
      setFeedback({ scope: 'translate', tone: 'error', message: errorMessage(cause) })
    }
  }

  const runExtract = async () => {
    if (!target) return
    setFeedback(null)
    try {
      const created = await subtitlesApi.extract(target.kind, target.id, {
        streamIndex: Number(extractStream),
        language: extractLanguage,
        preview: extractPreview,
      })
      await waitJob(created, 'Extraction', 'extract')
    } catch (cause) {
      setFeedback({ scope: 'extract', tone: 'error', message: errorMessage(cause) })
    }
  }

  const cancelJob = async (id: string) => {
    try {
      await subtitlesApi.cancelJob(id)
    } catch (cause) {
      setFeedback({ scope: job?.task ?? 'subtitles', tone: 'error', message: errorMessage(cause) })
    }
  }

  const applyOutput = async (output: SubtitleOutput) => {
    const scope = `output:${output.id}`
    setFeedback(null)
    setBusyOutput(output.id)
    try {
      const sidecar = await subtitlesApi.applyOutput(output.id)
      setFeedback({ scope, tone: 'success', message: `Saved as ${sidecar.path.split('/').pop()}.` })
      await reload()
      onChanged()
    } catch (cause) {
      setFeedback({ scope, tone: 'error', message: errorMessage(cause) })
    } finally {
      setBusyOutput('')
    }
  }

  const discardOutput = async (output: SubtitleOutput) => {
    const scope = `output:${output.id}`
    setFeedback(null)
    setBusyOutput(output.id)
    try {
      await subtitlesApi.discardOutput(output.id)
      setFeedback({ scope, tone: 'success', message: 'Discarded the staged subtitle.' })
      await reload()
      onChanged()
    } catch (cause) {
      setFeedback({ scope, tone: 'error', message: errorMessage(cause) })
    } finally {
      setBusyOutput('')
    }
  }

  const saveAssignment = async () => {
    if (!target) return
    setFeedback(null)
    try {
      await subtitlesApi.setAssignment(target.kind, target.id, profileID, monitored)
      setFeedback({
        scope: 'profile',
        tone: 'success',
        message: `Saved. Looking for ${profileName || 'the selected profile'} languages.`,
      })
      await reload()
      onChanged()
    } catch (cause) {
      setFeedback({ scope: 'profile', tone: 'error', message: errorMessage(cause) })
    }
  }

  const profileName = profiles.find((item) => item.id === profileID)?.name ?? ''
  const assignmentDirty = Boolean(detail) && (profileID !== detail?.profileId || monitored !== detail?.monitored)

  const searchReason = !canWrite
    ? 'Your role can review subtitles but not search for them.'
    : missingRows.length === 0
      ? 'This video has no missing languages to look for. Choose a language profile with at least one language first.'
      : ''
  const syncReason = !canWrite
    ? 'Your role can review subtitles but not change them.'
    : sidecars.length === 0
      ? 'No subtitle file to adjust yet. Find or extract one first.'
      : !syncPath
        ? 'Choose a subtitle file first.'
        : syncMode === 'reference' && !referencePath
          ? 'Choose the subtitle file that already matches the video.'
          : ''
  const translateReason = !canWrite
    ? 'Your role can review subtitles but not change them.'
    : sidecars.length === 0
      ? 'No subtitle file to translate yet. Find or extract one first.'
      : !translatePath
        ? 'Choose a subtitle file first.'
        : !translateLanguage
          ? 'Choose the language to translate into.'
          : ''
  const extractReason = !canWrite
    ? 'Your role can review subtitles but not change them.'
    : subtitleStreams.length === 0
      ? 'This video has no embedded subtitle tracks to extract.'
      : Number(extractStream) < 0
        ? 'Choose an embedded track first.'
        : ''

  const sidecarOptions = (placeholder: string) => (
    <>
      <option value="">{placeholder}</option>
      {sidecars.map((sidecar) => (
        <option key={sidecar.path} value={sidecar.path}>
          {sidecarLabel(sidecar)}
        </option>
      ))}
    </>
  )
  const panel = tabPanelProps('subtitle-task', task, true)

  return (
    <DialogShell
      open={target !== null}
      variant="sheet"
      size="lg"
      title={
        <span className="flex items-center gap-3">
          {video && <KindIcon kind={video.kind} className="size-9" />}
          {video ? videoTitle(video) : 'Subtitles'}
        </span>
      }
      description={
        video
          ? [
              videoMeta(video),
              sidecars.length === 0 ? 'no subtitle files yet' : `${sidecars.length} subtitle ${sidecars.length === 1 ? 'file' : 'files'}`,
              outputs.length > 0 ? `${outputs.length} waiting for review` : '',
            ]
              .filter(Boolean)
              .join(' · ')
          : error
            ? 'This video could not be loaded.'
            : 'Loading video…'
      }
      onClose={onClose}
    >
      {loading && !detail ? (
        <LoadingState>Loading subtitles…</LoadingState>
      ) : (
        <div className="space-y-6">
          {error && <ErrorNote onRetry={() => reload().catch((cause) => setError(errorMessage(cause)))}>{error}</ErrorNote>}
          {!canWrite && (
            <div id={writeReasonId}>
              <Callout>
                You can review subtitles here. Searching, downloading, adjusting timing, translating, and extracting need the
                subtitles write permission.
              </Callout>
            </div>
          )}
          {task !== 'subtitles' && outputs.length > 0 && (
            <Callout
              title={`${outputs.length} waiting for review`}
              action={
                <Button size="sm" variant="outline" onClick={() => setTask('subtitles')}>
                  Review now
                </Button>
              }
            >
              Staged results are not saved until you approve them.
            </Callout>
          )}

          <Tabs
            label="Subtitle tasks"
            idBase="subtitle-task"
            value={task}
            onChange={setTask}
            items={tasks.map((item) => ({
              ...item,
              count: item.id === 'subtitles' ? sidecars.length : item.id === 'find' ? results.length : undefined,
            }))}
          />

          {task === 'subtitles' && (
            <div {...panel} className="space-y-8">
              {outputs.length > 0 && (
                <section className="space-y-3 rounded-xl border border-section/30 bg-section/[0.05] p-4">
                  <SectionHeader
                    title="Review before saving"
                    description="These results are staged, not saved. Preview what would change, then save or discard each one."
                  />
                  <ul className="divide-y divide-border">
                    {outputs.map((output) => (
                      <li key={output.id} className="space-y-3 py-4 first:pt-1 last:pb-0">
                        <div className="flex flex-wrap items-center gap-2 text-sm">
                          <VariantBadges item={output} />
                          <Badge variant="outline">{output.format.toUpperCase()}</Badge>
                          <span className="text-xs text-muted-foreground">{output.detail || 'prepared, not saved yet'}</span>
                          <Button
                            size="xs"
                            variant="outline"
                            className="ml-auto"
                            aria-expanded={previewID === output.id}
                            onClick={() => setPreviewID(previewID === output.id ? '' : output.id)}
                          >
                            {previewID === output.id ? 'Hide preview' : 'Preview'}
                          </Button>
                        </div>
                        {previewID === output.id && <OutputPreview output={output} />}
                        {noteFor(`output:${output.id}`)}
                        <SaveBar
                          dirty
                          className="static"
                          saving={busyOutput === output.id}
                          saveLabel="Save subtitle"
                          disabled={!canWrite}
                          status={canWrite ? 'Staged copy. Nothing is written until you save.' : 'Your role can review but not save this subtitle.'}
                          onSave={() => applyOutput(output)}
                          onDiscard={canWrite ? () => discardOutput(output) : undefined}
                        />
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              <section className="space-y-3">
                <SectionHeader title="Subtitle files" description="Files stored next to the video. Adjust or translate any of them." />
                {sidecars.length === 0 ? (
                  <EmptyState
                    compact
                    icon={CaptionsIcon}
                    title="No subtitle files yet"
                    description="Search your providers, or extract a track that is stored inside the video."
                    action={
                      <>
                        <Button size="sm" variant="outline" onClick={() => setTask('find')}>
                          <ScanSearchIcon data-icon="inline-start" />
                          Find subtitles
                        </Button>
                        <Button size="sm" variant="ghost" onClick={() => setTask('extract')}>
                          <FileDownIcon data-icon="inline-start" />
                          Extract from video
                        </Button>
                      </>
                    }
                  />
                ) : (
                  <ul className="divide-y divide-border rounded-xl border border-border">
                    {sidecars.map((sidecar) => (
                      <li key={sidecar.path} className="flex flex-col gap-3 p-3.5 sm:flex-row sm:items-center sm:justify-between">
                        <div className="min-w-0 space-y-1.5">
                          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                            <VariantBadges item={sidecar} tone="success" />
                            <span className="text-xs text-muted-foreground">
                              {sidecar.format.toUpperCase()} · {formatBytes(sidecar.size)} · {sourceLabel(sidecar.source)} · {timeLabel(sidecar.updatedAt)}
                            </span>
                          </div>
                          <p className="font-mono text-[11px] break-all text-faint-foreground">{sidecar.path}</p>
                        </div>
                        <div className="flex shrink-0 flex-wrap gap-1">
                          <Button asChild size="sm" variant="ghost">
                            <a href={subtitlesApi.fileUrl(sidecar.kind, sidecar.videoId, sidecar.path)} download>
                              <FileDownIcon data-icon="inline-start" />
                              Download
                            </a>
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => {
                              setSyncPath(sidecar.path)
                              setTask('timing')
                            }}
                          >
                            <TimerIcon data-icon="inline-start" />
                            Adjust timing
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => {
                              setTranslatePath(sidecar.path)
                              setTask('translate')
                            }}
                          >
                            <LanguagesIcon data-icon="inline-start" />
                            Translate
                          </Button>
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              <section className="space-y-3">
                <SectionHeader title="Still looking for" description="Languages the profile asks for that this video does not have yet." />
                {missingRows.length === 0 ? (
                  <p className="text-[13px] text-muted-foreground">Nothing is missing. Every language in the profile for this video is covered.</p>
                ) : (
                  <ul className="divide-y divide-border rounded-xl border border-border">
                    {missingRows.map((row) => (
                      <li key={`${row.language}-${row.forced}-${row.hi}`} className="space-y-1.5 p-3.5">
                        <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                          <VariantBadges item={row} tone="warning" />
                          <span className="text-xs text-muted-foreground">
                            {row.nextAttemptAt ? `Next try ${timeLabel(row.nextAttemptAt)}` : 'Waiting for the next search'}
                            {row.attempts > 0 ? ` · ${row.attempts} ${row.attempts === 1 ? 'try' : 'tries'}` : ''}
                          </span>
                        </div>
                        {row.error && <ActionNote tone="error">{row.error}</ActionNote>}
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              <section className="space-y-4">
                <SectionHeader title="Language profile" description="Which languages Constellarr looks for on this video." />
                <div className="grid gap-4 sm:grid-cols-2 sm:items-start">
                  <Field label="Which languages to look for">
                    <Select
                      className="w-full"
                      value={profileID}
                      onChange={(event) => setProfileID(event.target.value)}
                      disabled={!canWrite || profiles.length === 0}
                      aria-describedby={canWrite ? undefined : writeReasonId}
                    >
                      {profiles.length === 0 && <option value="">No profiles yet</option>}
                      {profiles.map((profile) => (
                        <option key={profile.id} value={profile.id}>
                          {profile.name}
                        </option>
                      ))}
                    </Select>
                  </Field>
                  <Switch
                    className="sm:pt-6"
                    label="Search for this video automatically"
                    description="Turn this off to leave this video alone."
                    checked={monitored}
                    onChange={setMonitored}
                    disabled={!canWrite}
                  />
                </div>
                {profiles.length === 0 && canSettingsRead && (
                  <ActionNote>No language profiles exist yet. Create one under Settings → Languages.</ActionNote>
                )}
                {canWrite && (
                  <SaveBar
                    className="static"
                    dirty={assignmentDirty}
                    disabled={!profileID}
                    saveLabel="Save profile"
                    onSave={saveAssignment}
                    onDiscard={() => {
                      setProfileID(detail?.profileId ?? '')
                      setMonitored(detail?.monitored ?? true)
                    }}
                  />
                )}
                {noteFor('profile')}
              </section>

              <section className="space-y-3">
                <SectionHeader
                  title="Recent activity"
                  action={
                    <Button size="xs" variant="ghost" onClick={() => reload().catch((cause) => setError(errorMessage(cause)))}>
                      <RefreshCwIcon data-icon="inline-start" />
                      Refresh
                    </Button>
                  }
                />
                {(detail?.history ?? []).length === 0 ? (
                  <p className="text-[13px] text-muted-foreground">Nothing has happened with subtitles for this video yet.</p>
                ) : (
                  <ul className="divide-y divide-border rounded-xl border border-border">
                    {(detail?.history ?? []).map((entry) => (
                      <li key={entry.id} className="flex items-start gap-3 p-3.5 text-[13px]">
                        <Badge variant={statusTone(entry.action)} className="mt-0.5">
                          {historyActionLabel(entry.action)}
                        </Badge>
                        <span className="min-w-0 flex-1">
                          <span className="break-words">{entry.message}</span>
                          <span className="block text-xs text-muted-foreground">{timeLabel(entry.createdAt)}</span>
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              {video && (
                <Disclosure title="File details" description="Video path and identifiers">
                  <dl className="divide-y divide-border">
                    <MetaRow label="Video file">
                      <span className="font-mono text-xs">{video.path}</span>
                    </MetaRow>
                    <MetaRow label="Monitored">{detail?.monitored ? 'Yes' : 'No'}</MetaRow>
                    {detail?.profileId && <MetaRow label="Profile id">{detail.profileId}</MetaRow>}
                    {video.imdbId && <MetaRow label="IMDb">{video.imdbId}</MetaRow>}
                    {video.seriesImdbId && <MetaRow label="Series IMDb">{video.seriesImdbId}</MetaRow>}
                  </dl>
                </Disclosure>
              )}
            </div>
          )}

          {task === 'find' && (
            <div {...panel} className="space-y-6">
              <p className="text-[13px] text-muted-foreground">
                Search your providers for the languages this video still needs. Nothing is downloaded until you choose a result.
              </p>
              <div className="well flex flex-wrap items-center gap-x-3 gap-y-3 p-3.5">
                <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5 text-[13px]">
                  <span className="mr-1 text-muted-foreground">Looking for</span>
                  {missingRows.length === 0 ? (
                    <span className="text-muted-foreground">no missing languages</span>
                  ) : (
                    missingRows.map((row) => <VariantBadges key={`${row.language}-${row.forced}-${row.hi}`} item={row} tone="warning" />)
                  )}
                </div>
                <Button
                  onClick={runSearch}
                  disabled={!canWrite || missingRows.length === 0 || searching}
                  aria-describedby={searchReason ? 'subtitle-search-reason' : undefined}
                >
                  {searching ? <Spinner className="text-current" /> : <ScanSearchIcon data-icon="inline-start" />}
                  {searching ? 'Searching…' : 'Find subtitles'}
                </Button>
              </div>
              {searchReason && (
                <div className="flex flex-wrap items-center gap-3">
                  <ActionNote id="subtitle-search-reason">{searchReason}</ActionNote>
                  {missingRows.length === 0 && canSettingsRead && (
                    <Button size="sm" variant="outline" onClick={() => setTask('subtitles')}>
                      Choose a language profile
                    </Button>
                  )}
                </div>
              )}
              {noteFor('find')}
              {job?.task === 'find' && <JobProgress job={job.job} canWrite={canWrite} onCancel={() => cancelJob(job.job.id)} />}
              {providerReady === false && (
                <Callout tone="warning">
                  No subtitle provider is connected yet, so a search returns nothing. Add an OpenSubtitles API key under Settings first.
                </Callout>
              )}
              {warnings.map((warning) => (
                <Callout key={warning} tone="warning">
                  {warning}
                </Callout>
              ))}
              <section className="space-y-3">
                <SectionHeader title={`Results (${results.length})`} />
                {results.length === 0 ? (
                  <EmptyState
                    compact
                    icon={ScanSearchIcon}
                    description={
                      searching
                        ? 'Searching your providers…'
                        : warnings.length > 0
                          ? 'No results came back. Check the messages above and try again.'
                          : 'No results yet. Use Find subtitles to search your providers.'
                    }
                  />
                ) : (
                  <ul className="divide-y divide-border rounded-xl border border-border">
                    {results.map((result) => (
                      <li key={`${result.providerId}-${result.fileId}`} className="flex flex-col gap-3 p-3.5 sm:flex-row sm:items-start sm:justify-between">
                        <div className="min-w-0 space-y-1.5">
                          <p className="text-sm font-semibold break-words">
                            {result.release || result.fileName || `Subtitle from ${result.providerName}`}
                          </p>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <VariantBadges item={result} />
                            <Badge variant="outline">{(result.format || 'srt').toUpperCase()}</Badge>
                            <Badge variant="info">Score {result.score}</Badge>
                          </div>
                          <p className="text-xs text-muted-foreground">
                            {[
                              result.providerName,
                              `${result.downloads.toLocaleString()} ${result.downloads === 1 ? 'download' : 'downloads'}`,
                              result.fps > 0 && `${result.fps} fps`,
                              result.rating > 0 && `rating ${result.rating}`,
                              result.matchedBy && `matched by ${result.matchedBy}`,
                            ]
                              .filter(Boolean)
                              .join(' · ')}
                          </p>
                          <p className="font-mono text-[11px] break-all text-faint-foreground">
                            {result.fileName || 'no file name'} · file {result.fileId}
                          </p>
                        </div>
                        <Button
                          size="sm"
                          variant="outline"
                          className="shrink-0"
                          onClick={() => download(result)}
                          disabled={!canWrite}
                          aria-describedby={canWrite ? undefined : writeReasonId}
                        >
                          <DownloadIcon data-icon="inline-start" />
                          Download
                        </Button>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            </div>
          )}

          {task === 'timing' && (
            <div {...panel} className="space-y-6">
              <p className="text-[13px] text-muted-foreground">Line a subtitle file up with this video so the text matches what you hear.</p>
              <div className="space-y-4">
                <Field label="Subtitle file">
                  <Select className="w-full" value={syncPath} onChange={(event) => setSyncPath(event.target.value)} disabled={sidecars.length === 0}>
                    {sidecarOptions(sidecars.length === 0 ? 'No subtitle files yet' : 'Choose a subtitle file…')}
                  </Select>
                </Field>
                <div className="space-y-1.5">
                  <p className="text-[13px] font-semibold text-foreground/90">What to adjust</p>
                  <Segmented
                    label="What to adjust"
                    value={syncMode}
                    onChange={setSyncMode}
                    options={syncModes.map(({ value, label }) => ({ value, label }))}
                  />
                  <p className="text-xs leading-relaxed text-muted-foreground">{syncModes.find((mode) => mode.value === syncMode)?.hint}</p>
                </div>
                {syncMode === 'offset' && (
                  <Field label="Offset in seconds" hint="Positive starts the subtitles later, negative earlier.">
                    <Input className="sm:max-w-xs" value={offset} onChange={(event) => setOffset(event.target.value)} inputMode="decimal" />
                  </Field>
                )}
                {syncMode === 'fps' && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field label="Subtitle frame rate">
                      <Input value={fpsFrom} onChange={(event) => setFpsFrom(event.target.value)} inputMode="decimal" />
                    </Field>
                    <Field label="Video frame rate">
                      <Input value={fpsTo} onChange={(event) => setFpsTo(event.target.value)} inputMode="decimal" />
                    </Field>
                  </div>
                )}
                {syncMode === 'reference' && (
                  <Field label="Reference subtitle" hint="The file that already matches the video.">
                    <Select className="w-full" value={referencePath} onChange={(event) => setReferencePath(event.target.value)} disabled={sidecars.length < 2}>
                      {sidecarOptions(sidecars.length < 2 ? 'Need two subtitle files' : 'Choose a reference…')}
                    </Select>
                  </Field>
                )}
                {syncMode === 'audio' && (
                  <Field label="Audio track" hint={streamsError || 'Automatic uses the first audio track.'}>
                    <Select className="w-full" value={audioStream} onChange={(event) => setAudioStream(event.target.value)}>
                      <option value="-1">Automatic</option>
                      {audioStreams.map((stream) => (
                        <option key={stream.index} value={stream.index}>
                          {audioStreamLabel(stream)}
                        </option>
                      ))}
                    </Select>
                  </Field>
                )}
              </div>
              <div className="well p-3.5">
                <Switch
                  label="Review before saving"
                  description="On: the adjusted copy waits for your approval. Off: it replaces the subtitle as soon as the job finishes."
                  checked={syncPreview}
                  onChange={setSyncPreview}
                />
              </div>
              <div className="space-y-3">
                <div className="flex flex-wrap items-center gap-3">
                  <Button onClick={runSync} disabled={Boolean(syncReason)} aria-describedby={syncReason ? 'subtitle-sync-reason' : undefined}>
                    <PlayIcon data-icon="inline-start" />
                    Adjust timing
                  </Button>
                  {syncReason && <ActionNote id="subtitle-sync-reason">{syncReason}</ActionNote>}
                </div>
                {noteFor('timing')}
                {job?.task === 'timing' && <JobProgress job={job.job} canWrite={canWrite} onCancel={() => cancelJob(job.job.id)} />}
              </div>
              <Disclosure title="Advanced options" description="Limits for the alignment search">
                <div className="space-y-4">
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field label="Maximum offset in seconds" hint="Leave blank to use the configured limit.">
                      <Input value={maxOffset} onChange={(event) => setMaxOffset(event.target.value)} inputMode="decimal" />
                    </Field>
                    <Field label="Minimum alignment score" hint="0 rejects only clearly wrong alignments.">
                      <Input value={minScore} onChange={(event) => setMinScore(event.target.value)} inputMode="decimal" />
                    </Field>
                  </div>
                  {syncMode !== 'offset' && syncMode !== 'fps' && (
                    <div className="grid gap-4 sm:grid-cols-2">
                      <Switch
                        label="Search frame rates step by step"
                        description="Slower, but handles unusual frame rate ratios."
                        checked={goldenSection}
                        onChange={setGoldenSection}
                      />
                      <Switch
                        label="Keep the subtitle frame rate"
                        description="Only looks for an offset, never changes the frame rate."
                        checked={noFixFramerate}
                        onChange={setNoFixFramerate}
                      />
                    </div>
                  )}
                </div>
              </Disclosure>
            </div>
          )}

          {task === 'translate' && (
            <div {...panel} className="space-y-6">
              <p className="text-[13px] text-muted-foreground">
                Create a subtitle file in another language. Every line is checked and the result waits for review before it is saved.
              </p>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Subtitle file to translate">
                  <Select className="w-full" value={translatePath} onChange={(event) => setTranslatePath(event.target.value)} disabled={sidecars.length === 0}>
                    {sidecarOptions(sidecars.length === 0 ? 'No subtitle files yet' : 'Choose a subtitle file…')}
                  </Select>
                </Field>
                <Field
                  label="Translate into"
                  hint={translateLanguage ? `Language code ${translateLanguage}` : 'Pick the language you want to read.'}
                >
                  <Select className="w-full" value={translateLanguage} onChange={(event) => setTranslateLanguage(event.target.value)}>
                    <option value="">Choose a language…</option>
                    {languageOptions([
                      ...wantedRows.map((row) => row.language),
                      ...sidecars.map((sidecar) => sidecar.language),
                      translateLanguage,
                    ]).map((option) => (
                      <option key={option.code} value={option.code}>
                        {option.name}
                      </option>
                    ))}
                  </Select>
                </Field>
              </div>
              <Callout>
                Translation uses the OpenAI-compatible service configured once under Connections. Results are staged for review, so
                nothing is overwritten automatically.
              </Callout>
              <div className="space-y-3">
                <div className="flex flex-wrap items-center gap-3">
                  <Button onClick={runTranslate} disabled={Boolean(translateReason)} aria-describedby={translateReason ? 'subtitle-translate-reason' : undefined}>
                    <LanguagesIcon data-icon="inline-start" />
                    Translate
                  </Button>
                  {translateReason && <ActionNote id="subtitle-translate-reason">{translateReason}</ActionNote>}
                </div>
                {noteFor('translate')}
                {job?.task === 'translate' && <JobProgress job={job.job} canWrite={canWrite} onCancel={() => cancelJob(job.job.id)} />}
              </div>
            </div>
          )}

          {task === 'extract' && (
            <div {...panel} className="space-y-6">
              <p className="text-[13px] text-muted-foreground">Pull out a subtitle track that is stored inside the video file itself.</p>
              {streamsLoading ? (
                <LoadingState>Reading embedded tracks…</LoadingState>
              ) : subtitleStreams.length === 0 ? (
                <EmptyState
                  compact
                  icon={FileDownIcon}
                  description={
                    streamsError
                      ? `Embedded tracks could not be read: ${streamsError}`
                      : 'This video has no embedded subtitle tracks, so there is nothing to extract.'
                  }
                />
              ) : (
                <>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field label="Embedded subtitle track">
                      <Select className="w-full" value={extractStream} onChange={(event) => setExtractStream(event.target.value)}>
                        <option value="-1">Choose a track…</option>
                        {subtitleStreams.map((stream) => (
                          <option key={stream.index} value={stream.index}>
                            {subtitleStreamLabel(stream)}
                          </option>
                        ))}
                      </Select>
                    </Field>
                    <Field label="Language override" hint="Only needed when the track has no language tag.">
                      <Input value={extractLanguage} onChange={(event) => setExtractLanguage(event.target.value)} placeholder="en" />
                    </Field>
                  </div>
                  <div className="well p-3.5">
                    <Switch
                      label="Review before saving"
                      description="On: the extracted subtitles wait for your approval. Off: they are written next to the video as soon as extraction finishes."
                      checked={extractPreview}
                      onChange={setExtractPreview}
                    />
                  </div>
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center gap-3">
                      <Button onClick={runExtract} disabled={Boolean(extractReason)} aria-describedby={extractReason ? 'subtitle-extract-reason' : undefined}>
                        <DownloadIcon data-icon="inline-start" />
                        Extract subtitle track
                      </Button>
                      {extractReason && <ActionNote id="subtitle-extract-reason">{extractReason}</ActionNote>}
                    </div>
                    {noteFor('extract')}
                    {job?.task === 'extract' && <JobProgress job={job.job} canWrite={canWrite} onCancel={() => cancelJob(job.job.id)} />}
                  </div>
                  <Disclosure title="Track details" description={`${streams.length} tracks in the file`}>
                    <ul className="space-y-1 text-xs text-muted-foreground">
                      {[...subtitleStreams, ...audioStreams].map((stream) => (
                        <li key={`${stream.type}-${stream.index}`}>
                          #{stream.index} · {stream.type} · {stream.codec}
                          {stream.language ? ` · ${languageName(stream.language)}` : ' · no language tag'}
                          {stream.title ? ` · ${stream.title}` : ''}
                          {stream.default ? ' · default' : ''}
                        </li>
                      ))}
                    </ul>
                  </Disclosure>
                </>
              )}
            </div>
          )}
        </div>
      )}
    </DialogShell>
  )
}
