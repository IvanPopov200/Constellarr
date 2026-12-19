/* eslint-disable react-refresh/only-export-components -- cue helpers are shared by the review and timing panels. */
import { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronRightIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { SectionHeader } from '@/components/ui/page'
import { TableCell, TableHeader, TableRow } from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { advancedTimingDetail, plural, signed, variantText } from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { absoluteTime, relativeTime, subtitlesApi, type SubtitleOutput, type SubtitleSidecar } from '@/lib/subtitles-api'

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

// The shift shared by every compared cue, or null when cues moved by different amounts.
export function uniformShift(rows: CueRow[]) {
  const shifts = rows.filter((row) => row.before).map((row) => row.after.start - (row.before as Cue).start)
  return shifts.length > 0 && Math.max(...shifts) - Math.min(...shifts) < 0.001 ? shifts[0] : null
}

// Fetches a subtitle file next to the video as text: undefined while loading, null when it cannot be read.
export function useSubtitleText(kind: string, id: string, path: string) {
  const [state, setState] = useState<{ path: string; text: string | null }>({ path: '', text: null })
  useEffect(() => {
    if (!path) return
    const controller = new AbortController()
    fetch(`${subtitlesApi.fileUrl(kind, id, path)}&preview=1`, { signal: controller.signal })
      .then((response) => (response.ok ? response.text() : Promise.reject(new Error(String(response.status)))))
      .then((text) => setState({ path, text }))
      .catch(() => !controller.signal.aborted && setState({ path, text: null }))
    return () => controller.abort()
  }, [kind, id, path])
  return state.path === path ? state.text : undefined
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

// What a staged result does, in words: the server only records the method in its detail.
function outputLabel(output: SubtitleOutput, sidecars: SubtitleSidecar[], shift: number | null) {
  const advanced = advancedTimingDetail(output.detail)
  if (advanced) return `Advanced timing · ${advanced}`
  const mode = /^(\w+) sync preview/.exec(output.detail)?.[1]
  const origin = sidecars.find((sidecar) => sidecar.path === output.originPath)
  if (mode === 'offset') return shift === null ? 'Offset' : `Offset ${signed(shift)} s`
  if (mode === 'fps') return 'Frame rate rescaled'
  if (mode === 'audio') return 'Matched to the audio'
  if (mode === 'reference') return 'Matched to another subtitle'
  if (output.detail.includes('translation')) return origin ? `Translated from ${variantText(origin)}` : 'Translated'
  const track = /embedded stream (\d+)/.exec(output.detail)
  return track ? `Extracted from track ${track[1]}` : 'Prepared'
}

// Staged results under one heading. Discarding hides a row at once and deletes it only after the Undo window.
export function OutputList({
  title,
  outputs,
  sidecars,
  canWrite,
  reveal = false,
  defaultOpen,
  onSettled,
}: {
  title: string
  outputs: SubtitleOutput[]
  sidecars: SubtitleSidecar[]
  canWrite: boolean
  reveal?: boolean
  defaultOpen?: boolean
  onSettled: () => void
}) {
  const [hidden, setHidden] = useState<string[]>([])
  const section = useRef<HTMLElement>(null)
  const shown = outputs.filter((output) => !hidden.includes(output.id))

  useEffect(() => {
    if (!reveal || !section.current) return
    section.current.scrollIntoView({ block: 'nearest', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })
    // A result never pulls focus out of a field being edited.
    if (!document.activeElement?.matches('input, select, textarea')) section.current.querySelector<HTMLElement>('[data-output]')?.focus({ preventScroll: true })
  }, [reveal])

  const discard = (output: SubtitleOutput) => {
    const at = shown.indexOf(output)
    const next = shown[at + 1] ?? shown[at - 1]
    const restore = () => setHidden((ids) => ids.filter((id) => id !== output.id))
    // Focus moves to the neighbouring result, or back to the active task tab when none is left.
    const target = next
      ? section.current?.querySelector<HTMLElement>(`[data-output="${next.id}"]`)
      : section.current?.closest('[role="dialog"]')?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')
    setHidden((ids) => [...ids, output.id])
    requestAnimationFrame(() => target?.focus())
    const send = (keepalive?: boolean) =>
      subtitlesApi.discardOutput(output.id, keepalive).then(onSettled, (cause) => {
        restore()
        toast(`The ${variantText(output)} result could not be discarded: ${errorMessage(cause)}`, { tone: 'error' })
      })
    // Leaving the page during the Undo window sends the discard at once instead of dropping it.
    const flush = () => {
      window.clearTimeout(timer)
      void send(true)
    }
    const timer = window.setTimeout(() => {
      window.removeEventListener('pagehide', flush)
      void send()
    }, 6000)
    window.addEventListener('pagehide', flush, { once: true })
    const undo = () => {
      window.clearTimeout(timer)
      window.removeEventListener('pagehide', flush)
      restore()
    }
    toast(`Discarded the ${variantText(output)} result.`, { action: { label: 'Undo', run: undo } })
  }

  if (shown.length === 0) return null
  return (
    <section ref={section} className="space-y-3">
      <SectionHeader title={title} />
      <ul className="divide-y divide-border">
        {shown.map((output) => (
          <OutputReview
            key={output.id}
            output={output}
            sidecars={sidecars}
            canWrite={canWrite}
            primary={shown.length === 1}
            defaultOpen={defaultOpen ?? shown.length === 1}
            onDiscard={() => discard(output)}
            onSettled={onSettled}
          />
        ))}
      </ul>
    </section>
  )
}

// A staged result: what it does, a cue preview against the current file, and Save or Discard.
function OutputReview({
  output,
  sidecars,
  canWrite,
  primary,
  defaultOpen,
  onDiscard,
  onSettled,
}: {
  output: SubtitleOutput
  sidecars: SubtitleSidecar[]
  canWrite: boolean
  primary: boolean
  defaultOpen: boolean
  onDiscard: () => void
  onSettled: () => void
}) {
  const [open, setOpen] = useState(defaultOpen)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const current = useSubtitleText(output.videoKind, output.videoId, output.originPath)
  const staged = useMemo(() => parseCues(output.payload ?? ''), [output.payload])
  const before = useMemo(() => (current ? parseCues(current) : null), [current])
  const rows = pairCues(before, staged)
  const name = variantText(output)

  const save = async () => {
    setSaving(true)
    setError('')
    try {
      await subtitlesApi.applyOutput(output.id)
      toast(`Saved the ${name} subtitle.`, { tone: 'success' })
      onSettled()
    } catch (cause) {
      setError(errorMessage(cause))
      setSaving(false)
    }
  }

  return (
    <li className="py-3 first:pt-0 last:pb-0">
      <div className="flex items-center gap-x-3">
        <button
          type="button"
          data-output={output.id}
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="-mx-2 flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-lg px-2 text-left transition-colors duration-150 outline-none hover:bg-foreground/[0.04] focus-visible:ring-2 focus-visible:ring-ring sm:min-h-9"
        >
          <ChevronRightIcon aria-hidden="true" className={cn('size-4 shrink-0 text-muted-foreground transition-transform duration-200 motion-reduce:transition-none', open && 'rotate-90')} />
          <span className="min-w-0">
            <span className="block truncate text-[13.5px] font-medium">{name}</span>
            <span className="figures block truncate text-[12.5px] text-muted-foreground">
              {outputLabel(output, sidecars, uniformShift(rows))} · <time title={absoluteTime(output.createdAt)}>{relativeTime(output.createdAt)}</time>
            </span>
          </span>
        </button>
        {canWrite && (
          <div className="flex shrink-0 items-center gap-2">
            <Button size="sm" variant="ghost" disabled={saving} onClick={onDiscard} className="pointer-coarse:h-11">
              Discard
            </Button>
            <Button size="sm" variant={primary || open ? 'default' : 'outline'} busy={saving} onClick={save} className="pointer-coarse:h-11">
              Save
            </Button>
          </div>
        )}
      </div>
      {error && <p role="alert" className="mt-2 text-[13px] text-destructive">{error}</p>}
      {open && (
        <div className="mt-3 space-y-2">
          <p className="figures text-[12.5px] text-muted-foreground">
            {!output.originPath ? cueSummary(rows) : current === undefined ? 'Reading the current file…' : current === null ? `${plural(staged.length, 'cue')} · the current file could not be read to compare` : cueSummary(rows)}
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
