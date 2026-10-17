/* eslint-disable react-refresh/only-export-components -- shared subtitle labels and helpers live beside the shared subtitle components. */
import type { ReactNode } from 'react'
import { CheckIcon, CircleDashedIcon, FilmIcon, TvIcon } from 'lucide-react'
import { cn } from 'cn'
import { Badge } from '@/components/ui/badge'
import type { SubtitleSidecar, SubtitleVideo, SubtitleWanted } from '@/lib/subtitles-api'

type Variant = Pick<SubtitleSidecar | SubtitleWanted, 'language' | 'forced' | 'hi'>

export function videoTitle(video: Pick<SubtitleVideo, 'title' | 'seriesTitle'>) {
  return video.seriesTitle ? `${video.seriesTitle} — ${video.title}` : video.title
}

export function videoMeta(video: Pick<SubtitleVideo, 'year' | 'kind' | 'season' | 'episode'>) {
  const position = video.kind === 'episode' ? `S${video.season ?? 0}E${video.episode ?? 0}` : 'Movie'
  return [video.year > 0 ? String(video.year) : '', position].filter(Boolean).join(' · ')
}

export function variantText(item: Variant) {
  return languageName(item.language) + (item.forced ? ' (forced)' : '') + (item.hi ? ' (hearing impaired)' : '')
}

const sourceLabels: Record<string, string> = {
  sync: 'Timing adjusted',
  embedded: 'Extracted from video',
  review: 'Saved after review',
  scan: 'Found on disk',
}

export function sourceLabel(source: string) {
  if (source.startsWith('provider:')) return 'Downloaded'
  return sourceLabels[source] ?? source
}

const jobKindLabels: Record<string, string> = {
  download: 'Downloading',
  sync: 'Adjusting timing',
  translate: 'Translating',
  extract: 'Extracting from video',
}

export function jobKindLabel(kind: string) {
  return jobKindLabels[kind] ?? kind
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
}

export function historyActionLabel(action: string) {
  return historyActionLabels[action] ?? action
}

const statusTones = {
  done: 'success',
  satisfied: 'success',
  downloaded: 'success',
  synced: 'success',
  translated: 'success',
  extracted: 'success',
  applied: 'success',
  failed: 'destructive',
  'download-failed': 'destructive',
  wanted: 'warning',
  queued: 'info',
  running: 'info',
} as const

// Badge tone for a job status or history action.
export function statusTone(status: string) {
  return statusTones[status as keyof typeof statusTones] ?? 'neutral'
}

export const commonLanguages = [
  'en', 'de', 'fr', 'es', 'it', 'pt-BR', 'nl', 'pl', 'ru', 'uk', 'sv', 'no', 'da', 'fi', 'cs', 'tr', 'ar', 'he', 'ja', 'ko', 'zh', 'hi',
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
  return codes
    .map((code) => ({ code, name: languageName(code) }))
    .sort((left, right) => left.name.localeCompare(right.name))
}

const noteTones = {
  muted: 'text-muted-foreground',
  success: 'text-success',
  warning: 'text-warning',
  error: 'text-destructive',
}

// Short feedback that sits next to the control it belongs to.
export function ActionNote({ tone = 'muted', id, children }: { tone?: keyof typeof noteTones; id?: string; children: ReactNode }) {
  return (
    <p id={id} role={tone === 'error' ? 'alert' : tone === 'success' ? 'status' : undefined} className={cn('flex items-start gap-1.5 text-xs leading-relaxed break-words', noteTones[tone])}>
      {tone === 'success' && <CheckIcon aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />}
      <span className="min-w-0">{children}</span>
    </p>
  )
}

// Movie and episode marker in the hue of its library.
export function KindIcon({ kind, className }: { kind: string; className?: string }) {
  const episode = kind === 'episode'
  const Icon = episode ? TvIcon : FilmIcon
  return (
    <span
      className={cn(
        'grid size-10 shrink-0 place-items-center rounded-lg ring-1 ring-inset',
        episode ? 'bg-hue-tv/10 text-hue-tv ring-hue-tv/25' : 'bg-hue-movies/10 text-hue-movies ring-hue-movies/25',
        className,
      )}
    >
      <Icon aria-hidden="true" className="size-[18px]" />
    </span>
  )
}

// One language chip: green when the file exists, amber when it is still missing.
export function VariantBadges({ item, tone = 'neutral' }: { item: Variant; tone?: 'success' | 'warning' | 'neutral' }) {
  return (
    <Badge variant={tone} title={`${item.language || 'No language code'}${tone === 'warning' ? ' (missing)' : ''}`}>
      {tone === 'success' && <CheckIcon data-icon="inline-start" />}
      {tone === 'warning' && <CircleDashedIcon data-icon="inline-start" />}
      {languageName(item.language)}
      {item.forced && (
        <span title="Forced subtitles translate foreign dialogue only" className="font-medium opacity-70">
          forced
        </span>
      )}
      {item.hi && (
        <span title="Hearing-impaired subtitles describe sounds and speakers" className="font-medium opacity-70">
          HI
        </span>
      )}
    </Badge>
  )
}
