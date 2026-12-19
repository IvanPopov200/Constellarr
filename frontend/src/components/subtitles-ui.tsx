/* eslint-disable react-refresh/only-export-components -- shared subtitle labels and helpers live beside the shared subtitle components. */
import type { ReactNode } from 'react'
import { ChevronRightIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Poster } from '@/components/ui/poster'
import { ProgressBar } from '@/components/ui/progress'
import {
  absoluteTime,
  posterUrl,
  relativeTime,
  type SubtitleDetail,
  type SubtitleHistoryEntry,
  type SubtitleJob,
  type SubtitleJobResult,
  type SubtitleSidecar,
  type SubtitleStream,
  type SubtitleVideo,
  type SubtitleWanted,
} from '@/lib/subtitles-api'

type Variant = Pick<SubtitleSidecar | SubtitleWanted, 'language' | 'forced' | 'hi'>

export const activeJob = (job: SubtitleJob) => job.status === 'queued' || job.status === 'running'

export function plural(count: number, one: string, many = `${one}s`) {
  return `${count.toLocaleString()} ${count === 1 ? one : many}`
}

// Episode titles already carry their position, e.g. "S01E01 · Pilot".
export function videoTitle(video: Pick<SubtitleVideo, 'title' | 'seriesTitle'>) {
  return video.seriesTitle ? `${video.seriesTitle} · ${video.title}` : video.title
}

export function variantText(item: Variant) {
  return languageName(item.language) + (item.forced ? ' forced' : '') + (item.hi ? ' HI' : '')
}

const sourceLabels: Record<string, string> = {
  sync: 'Timing adjusted',
  embedded: 'Extracted from video',
  review: 'Saved after review',
  scan: 'Found on disk',
  upload: 'Uploaded',
  translated: 'Machine translated',
}

export function sourceLabel(source: string) {
  if (source.startsWith('provider:')) return 'Downloaded'
  return sourceLabels[source] ?? source
}

const jobKindLabels: Record<string, string> = {
  download: 'Downloading',
  sync: 'Adjusting timing',
  translate: 'Translating',
  extract: 'Extracting',
}

export function jobKindLabel(kind: string) {
  return jobKindLabels[kind] ?? kind
}

const jobDoneLabels: Record<string, string> = {
  download: 'Downloaded',
  sync: 'Timing adjusted',
  translate: 'Translated',
  extract: 'Extracted',
}

const jobFailedLabels: Record<string, string> = {
  download: 'Download failed',
  sync: 'Timing adjustment failed',
  translate: 'Translation failed',
  extract: 'Extraction failed',
}

export function signed(value: number, digits = 3) {
  const rounded = Number(value.toFixed(digits))
  return `${rounded > 0 ? '+' : rounded < 0 ? '−' : '±'}${Math.abs(rounded).toFixed(digits)}`
}

// Automatic timing applied to a download, e.g. "Synced −1.2 s".
export function syncedText({ syncOffsetSeconds, framerateCorrected }: SubtitleSidecar) {
  if (syncOffsetSeconds === undefined) return ''
  return `Synced ${signed(syncOffsetSeconds, 1)} s${framerateCorrected ? ', frame rate corrected' : ''}`
}

export function advancedTimingDetail(detail: string) {
  return /^Advanced timing · (.+?)(?:; review output \S+| sync preview)?$/.exec(detail)?.[1]
}

function timingResult({ sync, offsetSeconds = 0, scale = 1 }: SubtitleJobResult) {
  if (!sync || sync === 'advanced') return undefined
  if (sync === 'offset') return `offset ${signed(offsetSeconds)} s`
  if (sync === 'fps') return `rescaled ×${scale.toFixed(4)}`
  return [`matched to ${sync === 'reference' ? 'another subtitle' : 'the audio'}`, `offset ${signed(offsetSeconds)} s`, scale !== 1 && 'frame rate corrected'].filter(Boolean).join(' · ')
}

export function jobResult(job: SubtitleJob, waiting: boolean) {
  const result = job.result ?? {}
  return [
    job.language && languageName(job.language),
    advancedTimingDetail(job.detail),
    timingResult(result),
    result.syncSkipped && `sync skipped: ${result.syncSkipped}`,
    result.cues && plural(result.cues, 'cue'),
    result.track !== undefined && `track ${result.track}`,
    waiting && 'ready to review',
  ]
    .filter(Boolean)
    .join(' · ')
}

const historyActionLabels: Record<string, string> = {
  downloaded: 'Downloaded',
  'download-failed': 'Download failed',
  queued: 'Queued',
  synced: 'Timing adjusted',
  translated: 'Translated',
  extracted: 'Extracted',
  applied: 'Saved',
  discarded: 'Discarded',
  uploaded: 'Uploaded',
  deleted: 'Deleted',
  upgraded: 'Replaced with a better match',
  allowed: 'Allowed again',
  'try-another': 'Nothing else to try',
}

export const commonLanguages = [
  'en', 'de', 'fr', 'es', 'it', 'pt-BR', 'nl', 'pl', 'ru', 'uk', 'sv', 'no', 'da', 'fi', 'cs', 'tr', 'ar', 'he', 'ja', 'ko', 'zh', 'hi', 'bg',
]

let displayNames: Intl.DisplayNames | null | undefined

// Language names come from the browser so codes such as pt-BR stay readable.
export function languageName(code: string | null | undefined) {
  const value = (code ?? '').trim()
  if (!value) return 'Unknown language'
  if (displayNames === undefined) {
    try {
      displayNames = new Intl.DisplayNames(['en'], { type: 'language' })
    } catch {
      displayNames = null
    }
  }
  try {
    return displayNames?.of(value) || value
  } catch {
    return value
  }
}

// Extra codes stay selectable so existing profiles keep working.
export function languageOptions(extra: string[] = []) {
  const codes = [...new Set([...extra.map((code) => code.trim()).filter(Boolean), ...commonLanguages])]
  return codes.map((code) => ({ code, name: languageName(code) })).sort((left, right) => left.name.localeCompare(right.name))
}

// Swaps the label for a centred spinner while busy, so the button keeps its width and its accessible name.
export function Thumb({ video, className }: { video: SubtitleVideo; className?: string }) {
  return (
    <Poster
      src={posterUrl(video)}
      title={video.seriesTitle ?? video.title}
      kind={video.kind === 'episode' ? 'tv' : 'movie'}
      width={32}
      className={cn('h-12 w-8 shrink-0 rounded-[5px] ring-1 ring-foreground/[0.06]', className)}
    />
  )
}

// One whole-row button in a grouped list: leading art, two lines of text, an optional languages column, and a status.
export function VideoRow({
  leading,
  title,
  meta,
  languages,
  status,
  expanded,
  onClick,
  className,
}: {
  leading: ReactNode
  title: ReactNode
  meta?: ReactNode
  languages?: ReactNode
  status?: ReactNode
  expanded?: boolean
  onClick: () => void
  className?: string
}) {
  return (
    <li>
      <button
        type="button"
        onClick={onClick}
        aria-expanded={expanded}
        className={cn(
          'flex min-h-16 w-full items-center gap-3 px-4 py-2 text-left transition-colors duration-150 outline-none hover:bg-foreground/[0.035] focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset active:bg-foreground/[0.06]',
          className,
        )}
      >
        {leading}
        <span className="min-w-0 flex-1">
          <span className="block truncate text-[13.5px] font-medium">{title}</span>
          {meta && <span className="mt-0.5 block truncate text-[12.5px] text-muted-foreground">{meta}</span>}
        </span>
        {languages !== undefined && <span className="hidden w-56 truncate text-[13px] text-muted-foreground md:block">{languages}</span>}
        <span className="shrink-0 text-right text-[13px] max-sm:max-w-28 max-sm:empty:hidden sm:w-28">{status}</span>
        <ChevronRightIcon
          aria-hidden="true"
          className={cn('size-4 shrink-0 text-faint-foreground transition-transform duration-200', expanded && 'rotate-90')}
        />
      </button>
    </li>
  )
}

// Running or finished work, with live progress and a cancel action while it runs.
export function JobLine({ job, title, waiting = false, onCancel }: { job: SubtitleJob; title?: ReactNode; waiting?: boolean; onCancel?: () => void }) {
  const running = activeJob(job)
  const failed = job.status === 'failed'
  const advanced = advancedTimingDetail(job.detail)
  const completed = advanced ? 'Advanced timing' : (jobDoneLabels[job.kind] ?? 'Done')
  // A running download reports its stage, Downloading then Syncing.
  const state = running
    ? (job.kind === 'download' && job.status === 'running' && job.detail) || jobKindLabel(job.kind)
    : failed
      ? (jobFailedLabels[job.kind] ?? 'Failed')
      : job.status === 'cancelled'
        ? 'Cancelled'
        : completed
  const detail = running ? advanced : job.status === 'cancelled' ? '' : failed ? (job.error || job.detail).replace(/^subtitles:\s*/, '') : jobResult(job, waiting)
  const line = title ? [state, detail].filter(Boolean).join(failed ? ': ' : ' · ') : detail
  return (
    <div className="space-y-2">
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <p className="truncate text-[13.5px] font-medium">{title ?? state}</p>
          {line && <p className={cn('figures mt-0.5 text-[12.5px] break-words', failed ? 'text-destructive' : 'text-muted-foreground')}>{line}</p>}
        </div>
        {running ? (
          <span className="figures shrink-0 pt-0.5 text-[13px] text-signal">{job.progress > 0 ? `${job.progress}%` : 'Queued'}</span>
        ) : (
          <time title={absoluteTime(job.updatedAt)} className="figures shrink-0 pt-0.5 text-xs text-faint-foreground">
            {relativeTime(job.updatedAt)}
          </time>
        )}
        {running && onCancel && (
          <Button size="sm" variant="ghost" className="-my-1 pointer-coarse:h-11" onClick={onCancel} aria-label={`Cancel ${jobKindLabel(job.kind).toLowerCase()}`}>
            Cancel
          </Button>
        )}
      </div>
      {running && <ProgressBar value={job.progress > 0 ? job.progress : null} label={`${jobKindLabel(job.kind)} progress`} size="sm" />}
    </div>
  )
}

export function HistoryRow({ entry, title }: { entry: SubtitleHistoryEntry; title?: string }) {
  const action = historyActionLabels[entry.action] ?? entry.action
  const failed = entry.action.includes('failed')
  return (
    <li className="flex items-start gap-3 py-2.5">
      <div className="min-w-0 flex-1">
        <p className="truncate text-[13.5px] font-medium">{title ?? action}</p>
        <p className={cn('mt-0.5 text-[12.5px] break-words', failed ? 'text-destructive' : 'text-muted-foreground')}>
          {[title && action, entry.language && languageName(entry.language)].filter(Boolean).join(' · ')}
          {(failed || ['downloaded', 'upgraded', 'try-another'].includes(entry.action)) && entry.message && `: ${entry.message}`}
        </p>
      </div>
      <time title={absoluteTime(entry.createdAt)} className="figures shrink-0 pt-0.5 text-xs text-faint-foreground">
        {relativeTime(entry.createdAt)}
      </time>
    </li>
  )
}

// Missing wanted variants with their next try and, when the last one failed, its reason.
export function MissingLine({ row }: { row: SubtitleWanted }) {
  return (
    <>
      <span className="text-signal">Missing</span>
      {row.nextAttemptAt && ` · next try ${relativeTime(row.nextAttemptAt)}`}
      {row.attempts > 0 && ` · ${row.attempts} ${row.attempts === 1 ? 'try' : 'tries'}`}
      {row.error && <span className="block break-words text-destructive">Failed: {row.error}</span>}
    </>
  )
}

// Every subtitle of one title: embedded tracks, files beside the video, missing languages and running work.
export function SubtitleTracks({ detail, streams }: { detail: SubtitleDetail; streams: SubtitleStream[] }) {
  const rows = [
    ...streams.filter((stream) => stream.type === 'subtitle').map((stream) => ({ key: `track-${stream.index}`, variant: stream, origin: ['In the video file', stream.codec, stream.title].filter(Boolean).join(' · ') })),
    ...detail.sidecars.map((sidecar) => ({ key: sidecar.path, variant: sidecar, origin: [sourceLabel(sidecar.source), sidecar.format.toUpperCase(), syncedText(sidecar)].filter(Boolean).join(' · ') })),
  ]
  const missing = detail.wanted.filter((row) => row.status === 'wanted')
  if (rows.length + missing.length + detail.jobs.length === 0) return <p className="text-[13px] text-muted-foreground">No subtitles yet.</p>
  return (
    <ul className="divide-y divide-border border-y border-border">
      {rows.map(({ key, variant, origin }) => (
        <li key={key} className="py-2">
          <p className="text-[13.5px] font-medium">{variantText(variant)}</p>
          <p className="mt-0.5 text-[12.5px] text-muted-foreground">{origin}</p>
        </li>
      ))}
      {missing.map((row) => (
        <li key={`${row.language}-${row.forced}-${row.hi}`} className="py-2">
          <p className="text-[13.5px] font-medium text-muted-foreground">{variantText(row)}</p>
          <p className="figures mt-0.5 text-[12.5px] text-muted-foreground">
            <MissingLine row={row} />
          </p>
        </li>
      ))}
      {detail.jobs.map((job) => (
        <li key={job.id} className="py-2">
          <JobLine job={job} />
        </li>
      ))}
    </ul>
  )
}
