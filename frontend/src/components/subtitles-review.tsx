/* eslint-disable react-refresh/only-export-components -- cue helpers are shared by the review and timing panels. */
import { useEffect, useMemo, useState } from 'react'
import { ChevronRightIcon } from 'lucide-react'
import { cn } from 'cn'
import { TableCell, TableHeader, TableRow } from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { BusyButton, plural, variantText } from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { subtitlesApi, type SubtitleOutput } from '@/lib/subtitles-api'

export type Cue = { start: number; end: number; text: string }
export type CueRow = { before?: Cue; after: Cue }

const srtTiming = /(\d+):(\d{2}):(\d{2})[,.](\d{3})\s*-->\s*(\d+):(\d{2}):(\d{2})[,.](\d{3})/
const assDialogue = /^Dialogue:[^,]*,(\d+):(\d{2}):(\d{2})\.(\d{2}),(\d+):(\d{2}):(\d{2})\.(\d{2}),(?:[^,]*,){6}(.*)$/

const seconds = (h: string, m: string, s: string, fraction: string) => Number(h) * 3600 + Number(m) * 60 + Number(s) + Number(fraction) / 10 ** fraction.length

// Reads SRT, WebVTT, and ASS dialogue into timed cues; anything else yields no cues.
export function parseCues(text: string): Cue[] {
  const normalized = text.replace(/\r\n?/g, '\n')
  if (normalized.includes('[Events]')) {
    return normalized.split('\n').flatMap((line) => {
      const match = assDialogue.exec(line.trim())
      if (!match) return []
      const [, h1, m1, s1, c1, h2, m2, s2, c2, body] = match
      return [{ start: seconds(h1, m1, s1, c1), end: seconds(h2, m2, s2, c2), text: body.replace(/\{[^}]*\}/g, '').replace(/\\N/gi, '\n') }]
    })
  }
  return normalized.split(/\n{2,}/).flatMap((block) => {
    const lines = block.trim().split('\n')
    const at = lines.findIndex((line) => srtTiming.test(line))
    const match = at >= 0 ? srtTiming.exec(lines[at]) : null
    if (!match) return []
    const [, h1, m1, s1, f1, h2, m2, s2, f2] = match
    return [{ start: seconds(h1, m1, s1, f1), end: seconds(h2, m2, s2, f2), text: lines.slice(at + 1).join('\n') }]
  })
}

export function clock(value: number) {
  const ms = Math.round(Math.max(0, value) * 1000)
  const h = Math.floor(ms / 3_600_000)
  const m = Math.floor(ms / 60_000) % 60
  const s = (ms % 60_000) / 1000
  return `${h}:${String(m).padStart(2, '0')}:${s.toFixed(3).padStart(6, '0')}`
}

export function signed(value: number) {
  const rounded = Math.round(value * 1000) / 1000
  return `${rounded > 0 ? '+' : rounded < 0 ? '−' : '±'}${Math.abs(rounded).toFixed(3)}`
}

export function pairCues(before: Cue[] | null, after: Cue[]): CueRow[] {
  return after.map((cue, index) => ({ before: before?.[index], after: cue }))
}

export function cueSummary(rows: CueRow[]) {
  const compared = rows.filter((row) => row.before)
  const shifts = compared.map((row) => row.after.start - (row.before as Cue).start)
  const reworded = compared.filter((row) => row.before?.text !== row.after.text).length
  const parts = [plural(rows.length, 'cue')]
  if (shifts.length > 0) {
    const low = Math.min(...shifts)
    const high = Math.max(...shifts)
    if (high - low >= 0.001) parts.push(`shifts ${signed(low)} to ${signed(high)} s`)
    else if (Math.abs(low) >= 0.0005) parts.push(`every cue ${signed(low)} s`)
    else if (reworded === 0) parts.push('timing unchanged')
  }
  if (reworded > 0) parts.push(`${plural(reworded, 'line')} reworded`)
  return parts.join(' · ')
}

// Fetches a subtitle file next to the video as text; null while loading or when it cannot be read.
export function useSubtitleText(kind: string, id: string, path: string) {
  const [state, setState] = useState<{ path: string; text: string | null }>({ path: '', text: null })
  useEffect(() => {
    if (!path) return
    const controller = new AbortController()
    fetch(subtitlesApi.fileUrl(kind, id, path), { signal: controller.signal })
      .then((response) => (response.ok ? response.text() : Promise.reject(new Error(String(response.status)))))
      .then((text) => setState({ path, text }))
      .catch(() => !controller.signal.aborted && setState({ path, text: null }))
    return () => controller.abort()
  }, [kind, id, path])
  return state.path === path ? state.text : null
}

// Cue index: the staged timing and text, with the shift against the current file when there is one.
export function CueTable({ rows, className }: { rows: CueRow[]; className?: string }) {
  const compare = rows.some((row) => row.before)
  return (
    <div className={cn('max-h-80 overflow-auto overscroll-contain rounded-lg border border-border bg-inset', className)}>
      <table className="w-full border-collapse text-left text-[13px]">
        <thead className="sticky top-0 z-10 bg-inset [&_th]:border-b [&_th]:border-border-strong">
          <tr>
            <TableHeader className="w-10 text-right first:pl-3">#</TableHeader>
            <TableHeader className="w-28">Start</TableHeader>
            <TableHeader className="w-28 max-sm:hidden">End</TableHeader>
            {compare && <TableHeader className="w-20 text-right">Shift</TableHeader>}
            <TableHeader className="last:pr-3">Text</TableHeader>
          </tr>
        </thead>
        <tbody>
          {rows.map(({ before, after }, index) => {
            const shift = before ? after.start - before.start : 0
            return (
              <TableRow key={index} className="hover:bg-foreground/[0.03] [&>td]:align-top">
                <TableCell className="figures text-right text-faint-foreground first:pl-3">{index + 1}</TableCell>
                <TableCell className="figures whitespace-nowrap">{clock(after.start)}</TableCell>
                <TableCell className="figures whitespace-nowrap text-muted-foreground max-sm:hidden">{clock(after.end)}</TableCell>
                {compare && (
                  <TableCell className={cn('figures text-right whitespace-nowrap', Math.abs(shift) < 0.0005 ? 'text-faint-foreground' : 'text-foreground')}>
                    {before ? signed(shift) : '—'}
                  </TableCell>
                )}
                <TableCell className="whitespace-pre-line last:pr-3">
                  {after.text}
                  {before && before.text !== after.text && <span className="mt-1 block text-muted-foreground">{before.text}</span>}
                </TableCell>
              </TableRow>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function outputLabel(detail: string) {
  if (detail.includes('sync')) return `Timing adjusted · ${detail.split(' ')[0]}`
  if (detail.includes('translat')) return 'Translated'
  if (detail.includes('extract') || detail.includes('embedded')) return 'Extracted from video'
  return detail || 'Prepared'
}

// A staged result: summary, cue preview against the current file, and Save or Discard.
export function OutputReview({
  output,
  canWrite,
  defaultOpen = false,
  onSettled,
}: {
  output: SubtitleOutput
  canWrite: boolean
  defaultOpen?: boolean
  onSettled: () => void
}) {
  const [open, setOpen] = useState(defaultOpen)
  const [busy, setBusy] = useState<'save' | 'discard' | ''>('')
  const [error, setError] = useState('')
  const current = useSubtitleText(output.videoKind, output.videoId, open ? output.originPath : '')
  const staged = useMemo(() => parseCues(output.payload ?? ''), [output.payload])
  const before = useMemo(() => (current === null ? null : parseCues(current)), [current])
  const rows = pairCues(before, staged)
  const name = variantText(output)

  const act = async (action: 'save' | 'discard') => {
    setBusy(action)
    setError('')
    try {
      if (action === 'save') await subtitlesApi.applyOutput(output.id)
      else await subtitlesApi.discardOutput(output.id)
      toast(action === 'save' ? `Saved the ${name} subtitle.` : `Discarded the staged ${name} subtitle.`, { tone: action === 'save' ? 'success' : 'default' })
      onSettled()
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy('')
    }
  }

  return (
    <li className="py-3 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="-mx-2 flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-lg px-2 text-left transition-colors duration-150 outline-none hover:bg-foreground/[0.04] focus-visible:ring-2 focus-visible:ring-ring sm:min-h-9"
        >
          <ChevronRightIcon aria-hidden="true" className={cn('size-4 shrink-0 text-muted-foreground transition-transform duration-200', open && 'rotate-90')} />
          <span className="min-w-0">
            <span className="block truncate text-[13.5px] font-medium">{name}</span>
            <span className="block text-[12.5px] text-muted-foreground">
              {outputLabel(output.detail)} · {output.format.toUpperCase()} · {plural(staged.length, 'cue')}
            </span>
          </span>
        </button>
        {canWrite && (
          <div className="flex items-center gap-2">
            <BusyButton size="sm" variant="ghost" busy={busy === 'discard'} disabled={busy !== ''} onClick={() => act('discard')} className="pointer-coarse:h-11">
              Discard
            </BusyButton>
            <BusyButton size="sm" busy={busy === 'save'} disabled={busy !== ''} onClick={() => act('save')} className="pointer-coarse:h-11">
              Save
            </BusyButton>
          </div>
        )}
      </div>
      {error && <p role="alert" className="mt-2 text-[13px] text-destructive">{error}</p>}
      {open && (
        <div className="mt-3 space-y-2">
          <p className="figures text-[12.5px] text-muted-foreground">
            {output.originPath && current === null ? 'Reading the current file…' : cueSummary(rows)}
          </p>
          {staged.length > 0 ? (
            <CueTable rows={rows} />
          ) : (
            <pre className="max-h-80 overflow-auto rounded-lg border border-border bg-inset p-3 font-mono text-xs whitespace-pre-wrap">{output.payload}</pre>
          )}
        </div>
      )}
    </li>
  )
}
