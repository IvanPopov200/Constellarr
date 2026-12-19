import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, LoadingState } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { NumberInput } from '@/components/ui/number-input'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { ToggleChip } from '@/components/ui/toggle-chip'
import { JobLine, languageName, languageOptions, plural, variantText } from '@/components/subtitles-ui'
import { CueTable, OutputList, cueSummary, pairCues, parseCues, useSubtitleText } from '@/components/subtitles-review'
import { errorMessage } from '@/lib/api'
import {
  subtitlesApi,
  type SubtitleDetail,
  type SubtitleJob,
  type SubtitleLanguagePreference,
  type SubtitleOutput,
  type SubtitleResult,
  type SubtitleStream,
} from '@/lib/subtitles-api'

export type Task = 'overview' | 'find' | 'upload' | 'timing' | 'translate' | 'extract'

// Everything a task panel needs from the sheet: the video, the running job, and a way to start one.
export type ToolContext = {
  kind: string
  id: string
  detail: SubtitleDetail
  canWrite: boolean
  job: { task: Task; job: SubtitleJob } | null
  note: Partial<Record<Task, { message: string; error?: boolean }>>
  produced: Partial<Record<Task, string>>
  run: (task: Task, label: string, create: () => Promise<SubtitleJob>, replaces?: SubtitleOutput[]) => Promise<void>
  cancel: () => void
  reload: () => void
}

// Shared tail of every task panel: the action, the job it started, an error, and the result once it lands.
// On phones the action row sticks flush to the sheet bottom (past its padding); the wrapper dissolves so the whole panel bounds it.
export function TaskFooter({ task, ctx, children }: { task: Task; ctx: ToolContext; children: ReactNode }) {
  const staged = ctx.detail.outputs.filter((output) => output.id === ctx.produced[task])
  const note = ctx.note[task]
  return (
    <div className="space-y-4 max-sm:contents sm:border-t sm:border-border sm:pt-5">
      {children && (
        <div
          className="flex flex-wrap items-center gap-x-3 gap-y-2 max-sm:sticky max-sm:bottom-[calc(-1.25rem-env(safe-area-inset-bottom))] max-sm:z-10 max-sm:-mx-5 max-sm:border-t max-sm:border-border max-sm:bg-popover max-sm:px-5 max-sm:pt-3 max-sm:pb-[calc(0.75rem+env(safe-area-inset-bottom))]"
        >
          {children}
        </div>
      )}
      {ctx.job?.task === task && <JobLine job={ctx.job.job} onCancel={ctx.cancel} />}
      {note && <p role={note.error ? 'alert' : 'status'} className={cn('text-[13px]', note.error ? 'text-destructive' : 'text-muted-foreground')}>{note.message}</p>}
      {staged.length > 0 && <OutputList title="Ready to review" outputs={staged} sidecars={ctx.detail.sidecars} canWrite={ctx.canWrite} reveal defaultOpen onSettled={ctx.reload} />}
    </div>
  )
}

function Reason({ children }: { children: ReactNode }) {
  return children ? <p className="min-w-0 text-[13px] text-muted-foreground">{children}</p> : null
}

// A new result for the same input replaces the ones still waiting, so reruns never pile up near-identical copies.
function replacing(earlier: SubtitleOutput[]) {
  return earlier.length > 0 ? `Replaces the ${earlier.length === 1 ? 'result' : `${earlier.length} results`} waiting for review.` : ''
}

// Starts the job directly while reviewing; asks first when the result would overwrite the file.
function RunButton({ review, file, label, busy, disabled, onRun }: { review: boolean; file: string; label: string; busy: boolean; disabled: boolean; onRun: () => void }) {
  const button = (
    <Button busy={busy} disabled={disabled} onClick={review ? onRun : undefined}>
      {review ? label : `${label} and save`}
    </Button>
  )
  if (review) return button
  return (
    <ConfirmDialog
      trigger={button}
      title={`Save ${file} without review?`}
      description="The result is written next to the video as soon as the job finishes, replacing any file in the same language."
      confirmLabel={`${label} and save`}
      tone="default"
      onConfirm={() => void onRun()}
    />
  )
}

function ReviewSwitch({ checked, onChange }: { checked: boolean; onChange: (value: boolean) => void }) {
  return (
    <Switch
      label="Review before saving"
      description={checked ? 'The result waits here until you save it.' : 'The result replaces the file as soon as it is ready.'}
      checked={checked}
      onChange={onChange}
    />
  )
}

function sidecarOptions(detail: SubtitleDetail) {
  return detail.sidecars.map((sidecar) => (
    <option key={sidecar.path} value={sidecar.path}>
      {`${variantText(sidecar)} · ${sidecar.format.toUpperCase()}`}
    </option>
  ))
}

const matchReasons: Record<string, string> = { hash: 'Hash', release: 'Release', title: 'Title' }

type Variant = { code: string; forced: boolean; hi: boolean }

const variantKey = (item: Variant) => `${item.code}|${item.forced}|${item.hi}`

export function FindPanel({ ctx, active, providerReady, onOpenSettings }: { ctx: ToolContext; active: boolean; providerReady?: boolean; onOpenSettings?: () => void }) {
  const { detail } = ctx
  const candidates = useMemo(() => {
    const all = [...detail.wanted, ...detail.sidecars].map((item) => ({ code: item.language, forced: item.forced, hi: item.hi }))
    return [...new Map(all.filter((item) => item.code).map((item) => [variantKey(item), item])).values()]
  }, [detail])
  const missing = detail.wanted.filter((row) => row.status === 'wanted').map((row) => variantKey({ code: row.language, forced: row.forced, hi: row.hi }))
  const [extra, setExtra] = useState<Variant[]>([])
  const [chosen, setChosen] = useState<string[]>(() => (missing.length > 0 ? missing : candidates.map(variantKey)))
  const [results, setResults] = useState<SubtitleResult[] | null>(null)
  const [removed, setRemoved] = useState<SubtitleResult[]>([])
  const [warnings, setWarnings] = useState<string[]>([])
  const [searching, setSearching] = useState(false)
  const [error, setError] = useState('')
  const [downloading, setDownloading] = useState('')
  const [allowing, setAllowing] = useState('')
  const options = [...candidates, ...extra]
  const busy = ctx.job !== null
  const languages = options.filter((item) => chosen.includes(variantKey(item))).map(({ hi, ...item }): SubtitleLanguagePreference => {
    const preference = detail.languages?.find((pref) => pref.code === item.code && pref.forced === item.forced)
    return { ...item, hearingImpaired: hi ? 'require' : preference?.hearingImpaired ?? 'any' }
  })

  const search = async () => {
    setSearching(true)
    setError('')
    try {
      const outcome = await subtitlesApi.search(ctx.kind, ctx.id, languages)
      setResults(outcome.results)
      setRemoved(outcome.removed)
      setWarnings(outcome.warnings)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSearching(false)
    }
  }

  // Opening Find is the request to search, so the first search runs on its own.
  const autoSearch = active && results === null && !searching && !error && languages.length > 0 && providerReady !== false
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- the search sets state after the request settles
    if (autoSearch) void search()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- runs once per activation
  }, [autoSearch])

  const toggle = (key: string) => setChosen(chosen.includes(key) ? chosen.filter((item) => item !== key) : [...chosen, key])
  const addLanguage = (code: string) => {
    const item = { code, forced: false, hi: false }
    if (!options.some((option) => variantKey(option) === variantKey(item))) setExtra([...extra, item])
    if (!chosen.includes(variantKey(item))) setChosen([...chosen, variantKey(item)])
  }

  return (
    <div className="space-y-5">
      {providerReady === false && (
        <Callout
          tone="warning"
          action={
            onOpenSettings && (
              <Button size="sm" variant="outline" onClick={onOpenSettings}>
                Open Connections
              </Button>
            )
          }
        >
          Connect a subtitle provider to search.
        </Callout>
      )}
      <div className="space-y-2">
        <p id="subtitle-find-languages" className="text-[13px] font-medium text-foreground/90">Languages</p>
        <div role="group" aria-labelledby="subtitle-find-languages" className="flex flex-wrap items-center gap-2">
          {options.map((item) => (
            <ToggleChip key={variantKey(item)} pressed={chosen.includes(variantKey(item))} onPressedChange={() => toggle(variantKey(item))}>
              {variantText({ language: item.code, forced: item.forced, hi: item.hi })}
            </ToggleChip>
          ))}
          <Select
            aria-label="Add a language"
            value=""
            onChange={(event) => addLanguage(event.target.value)}
            className="h-8 w-36 text-[13px] pointer-coarse:h-11"
          >
            <option value="">Add…</option>
            {languageOptions().map((option) => (
              <option key={option.code} value={option.code}>
                {option.name}
              </option>
            ))}
          </Select>
          <Button size="sm" className="ml-auto pointer-coarse:h-11" busy={searching} disabled={languages.length === 0 || providerReady === false} onClick={search}>
            {results === null ? 'Search' : 'Search again'}
          </Button>
        </div>
      </div>
      {error && <p role="alert" className="text-[13px] text-destructive">{error}</p>}
      {warnings.map((warning) => (
        <Callout key={warning} tone="warning">
          {warning}
        </Callout>
      ))}
      <section aria-labelledby="subtitle-results" className="space-y-1">
        <h3 id="subtitle-results" role="status" className="figures text-[13px] text-muted-foreground">
          {searching ? 'Searching providers…' : results === null ? (languages.length === 0 && providerReady !== false ? 'Choose at least one language.' : '') : results.length + removed.length === 0 ? 'No subtitles found for these languages.' : [plural(results.length, 'result'), removed.length > 0 && `${removed.length} removed earlier`].filter(Boolean).join(' · ')}
        </h3>
        {results && results.length + removed.length > 0 && (
          <ul className={cn('divide-y divide-border transition-opacity duration-200', searching && 'opacity-50')}>
            {[...results, ...removed].map((result) => {
              const key = `${result.providerId}-${result.fileId}`
              const name = result.release || result.fileName || `Subtitle from ${result.providerName}`
              const isRemoved = removed.includes(result)
              return (
                <li key={key} className="flex items-center gap-3 py-2.5">
                  <div className={cn('min-w-0 flex-1', isRemoved && 'opacity-60')}>
                    <p className="line-clamp-2 text-[13.5px] font-medium [overflow-wrap:anywhere]" title={name}>
                      {name}
                    </p>
                    <p className="figures mt-0.5 text-[12.5px] text-muted-foreground">
                      {[
                        isRemoved && 'Removed earlier',
                        variantText(result),
                        (result.format || 'srt').toUpperCase(),
                        result.fps > 0 && `${result.fps} fps`,
                        `${result.downloads.toLocaleString()} downloads`,
                        result.providerName,
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </p>
                  </div>
                  <span title="How the result matched the video file, and its score out of 100" className={cn('figures shrink-0 text-right text-[13px] text-muted-foreground', isRemoved && 'opacity-60')}>
                    {matchReasons[result.matchedBy] ?? 'Title'} · {result.score}
                  </span>
                  {isRemoved ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      className="pointer-coarse:h-11"
                      busy={allowing === key}
                      disabled={allowing !== ''}
                      aria-label={`Allow ${name} again`}
                      onClick={async () => {
                        setAllowing(key)
                        try {
                          await subtitlesApi.allowAgain(ctx.kind, ctx.id, result.providerId, result.fileId)
                          setRemoved((current) => current.filter((item) => item !== result))
                          setResults((current) => [...(current ?? []), result].sort((a, b) => b.score - a.score))
                          toast(`${name} is back in searches.`)
                        } catch (cause) {
                          toast(errorMessage(cause), { tone: 'error' })
                        } finally {
                          setAllowing('')
                        }
                      }}
                    >
                      Allow again
                    </Button>
                  ) : (
                    <Button
                      size="sm"
                      variant="outline"
                      className="pointer-coarse:h-11"
                      busy={ctx.job?.task === 'find' && downloading === key}
                      disabled={busy}
                      aria-label={`Download ${name}`}
                      onClick={() => {
                        setDownloading(key)
                        void ctx.run('find', 'Download', () =>
                          subtitlesApi.download(ctx.kind, ctx.id, {
                            providerId: result.providerId,
                            fileId: result.fileId,
                            language: result.language,
                            forced: result.forced,
                            hi: result.hi,
                            fileName: result.fileName,
                            score: result.score,
                            matchedBy: result.matchedBy,
                          }),
                        )
                      }}
                    >
                      Download
                    </Button>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </section>
      {(ctx.job?.task === 'find' || ctx.note.find) && <TaskFooter task="find" ctx={ctx}>{null}</TaskFooter>}
    </div>
  )
}

type SyncMode = 'offset' | 'fps' | 'audio' | 'reference'

const syncModes: { value: SyncMode; label: string; hint: string }[] = [
  { value: 'offset', label: 'Offset', hint: 'Move every cue by the same amount. Positive shows subtitles later.' },
  { value: 'fps', label: 'Frame rate', hint: 'Rescale timing made for a different frame rate.' },
  { value: 'audio', label: 'Audio', hint: 'Match cues to speech in the video.' },
  { value: 'reference', label: 'Reference', hint: 'Choose a subtitle in any language that already matches this video.' },
]

const nudges = [-1, -0.1, 0.1, 1]

export function TimingPanel({ ctx, path, onPath, streams }: { ctx: ToolContext; path: string; onPath: (path: string) => void; streams: SubtitleStream[] }) {
  const { detail } = ctx
  const [mode, setMode] = useState<SyncMode>('offset')
  const [offset, setOffset] = useState<number | null>(0)
  const [fpsFrom, setFpsFrom] = useState<number | null>(25)
  const [fpsTo, setFpsTo] = useState<number | null>(23.976)
  const [reference, setReference] = useState(detail.sidecars.find((item) => item.path !== path)?.path ?? '')
  const [advancedTiming, setAdvancedTiming] = useState(false)
  const [audio, setAudio] = useState('-1')
  const [maxOffset, setMaxOffset] = useState<number | null>(null)
  const [minScore, setMinScore] = useState<number | null>(null)
  const [golden, setGolden] = useState(false)
  const [keepRate, setKeepRate] = useState(false)
  const [review, setReview] = useState(true)
  const advanced = mode === 'reference' && advancedTiming
  const preview = advanced || review
  const source = useSubtitleText(ctx.kind, ctx.id, mode === 'offset' || mode === 'fps' ? path : '')
  const cues = useMemo(() => (typeof source === 'string' ? parseCues(source) : null), [source])
  // The reference can never be the file being adjusted; another file stands in when the two collide.
  const ref = reference && reference !== path ? reference : (detail.sidecars.find((item) => item.path !== path)?.path ?? '')
  const earlier = preview ? detail.outputs.filter((output) => output.originPath === path && output.detail.endsWith('sync preview')) : []
  const sidecar = detail.sidecars.find((item) => item.path === path)

  // Offset and frame-rate changes are exact, so the result can be previewed before any job runs.
  const scale = fpsFrom && fpsTo ? fpsFrom / fpsTo : 1
  const shifted = cues?.map((cue) =>
    mode === 'offset' ? { ...cue, start: cue.start + (offset ?? 0), end: cue.end + (offset ?? 0) } : { ...cue, start: cue.start * scale, end: cue.end * scale },
  )
  const rows = cues && shifted ? pairCues(cues, shifted) : []

  const reason = !path
    ? 'Choose a subtitle file.'
    : mode === 'offset' && !offset
      ? 'Enter an offset other than zero.'
      : mode === 'fps' && (!fpsFrom || !fpsTo || fpsFrom === fpsTo)
        ? 'Enter two different frame rates.'
        : mode === 'reference' && !ref
          ? detail.sidecars.length < 2
            ? 'Reference sync needs a second subtitle file.'
            : 'Choose the reference file.'
          : ''

  const runSync = () =>
    ctx.run('timing', 'Timing adjustment', () =>
      subtitlesApi.sync(ctx.kind, ctx.id, {
        path,
        mode: advanced ? 'advanced' : mode,
        offsetSeconds: offset ?? 0,
        fpsFrom: fpsFrom ?? 0,
        fpsTo: fpsTo ?? 0,
        referencePath: mode === 'reference' ? ref : undefined,
        audioStream: Number(audio),
        maxOffsetSeconds: maxOffset ?? undefined,
        minScore: minScore ?? undefined,
        noFixFramerate: keepRate,
        goldenSectionSearch: !advanced && golden,
        preview,
      }),
      earlier,
    )

  return (
    <div className="space-y-5">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Subtitle file">
          <Select className="w-full" value={path} onChange={(event) => onPath(event.target.value)}>
            <option value="">Choose a file…</option>
            {sidecarOptions(detail)}
          </Select>
        </Field>
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="text-[13px] font-medium text-foreground/90">Method</p>
          <Segmented label="Method" value={mode} onChange={setMode} options={syncModes} className="self-start" />
        </div>
      </div>
      <p className="text-[13px] text-muted-foreground">{syncModes.find((item) => item.value === mode)?.hint}</p>

      {mode === 'offset' && (
        <div className="flex flex-wrap items-end gap-2">
          <Field label="Offset" className="w-36">
            <NumberInput value={offset} onChange={setOffset} min={-600} max={600} step={0.001} suffix="s" />
          </Field>
          <div role="group" aria-label="Nudge offset" className="flex gap-1">
            {nudges.map((step) => (
              <Button
                key={step}
                variant="outline"
                size="sm"
                className="figures h-9 px-2.5 pointer-coarse:h-11"
                aria-label={`${step > 0 ? 'Add' : 'Subtract'} ${Math.abs(step)} seconds`}
                onClick={() => setOffset(Math.round(((offset ?? 0) + step) * 1000) / 1000)}
              >
                {step > 0 ? `+${step}` : `−${Math.abs(step)}`}
              </Button>
            ))}
          </div>
        </div>
      )}
      {mode === 'fps' && (
        <div className="grid grid-cols-2 gap-4 sm:max-w-sm">
          <Field label="Subtitle made for">
            <NumberInput value={fpsFrom} onChange={setFpsFrom} min={1} max={240} step={0.001} suffix="fps" />
          </Field>
          <Field label="Video runs at">
            <NumberInput value={fpsTo} onChange={setFpsTo} min={1} max={240} step={0.001} suffix="fps" />
          </Field>
        </div>
      )}
      {mode === 'reference' && (
        <>
          <Field label="Reference file">
            <Select className="w-full sm:max-w-sm" value={ref} onChange={(event) => setReference(event.target.value)}>
              <option value="">Choose a file that already fits…</option>
              {sidecarOptions(detail).filter((option) => option.key !== path)}
            </Select>
          </Field>
          <Switch
            label="Advanced timing"
            description="Compare timing across scenes and adjust each section without changing the text. Review changes before saving."
            checked={advancedTiming}
            onChange={setAdvancedTiming}
          />
        </>
      )}
      {mode === 'audio' && (
        <Field label="Audio track">
          <Select className="w-full sm:max-w-sm" value={audio} onChange={(event) => setAudio(event.target.value)}>
            <option value="-1">First audio track</option>
            {streams
              .filter((stream) => stream.type === 'audio')
              .map((stream) => (
                <option key={stream.index} value={stream.index}>
                  {`Track ${stream.index} · ${languageName(stream.language)}${stream.channels ? ` · ${stream.channels} ch` : ''}`}
                </option>
              ))}
          </Select>
        </Field>
      )}

      {(mode === 'offset' || mode === 'fps') && path && (
        <div className="space-y-2">
          <p className="figures text-[12.5px] text-muted-foreground">
            {source === undefined ? 'Reading the file…' : source === null ? 'The file could not be read, so there is no preview.' : `Preview · ${cueSummary(rows)}`}
          </p>
          {rows.length > 0 && <CueTable rows={rows} className="max-h-64" />}
        </div>
      )}

      {(mode === 'audio' || mode === 'reference') && (
        <Disclosure title="Sync options">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Largest offset to try" hint="Blank uses the configured limit.">
              <NumberInput value={maxOffset} onChange={setMaxOffset} min={0} max={600} step={0.1} suffix="s" />
            </Field>
            <Field label="Minimum alignment score" hint="Lower accepts weaker matches.">
              <NumberInput value={minScore} onChange={setMinScore} min={0} step={0.1} />
            </Field>
            {!advanced && <Switch label="Try frame rates step by step" description="Use a slower search for unusual frame rates." checked={golden} onChange={setGolden} />}
            <Switch label="Keep the frame rate" description="Look for timing shifts only." checked={keepRate} onChange={setKeepRate} />
          </div>
        </Disclosure>
      )}

      {!advanced && <ReviewSwitch checked={review} onChange={setReview} />}
      <TaskFooter task="timing" ctx={ctx}>
        <RunButton
          review={preview}
          file={sidecar ? `the ${variantText(sidecar)} subtitle` : 'the subtitle'}
          label={earlier.length > 0 ? 'Replace result' : advanced ? 'Preview timing' : 'Adjust timing'}
          busy={ctx.job?.task === 'timing'}
          disabled={Boolean(reason) || ctx.job !== null}
          onRun={runSync}
        />
        <Reason>{reason || replacing(earlier)}</Reason>
      </TaskFooter>
    </div>
  )
}

export function TranslatePanel({
  ctx,
  path,
  onPath,
  enabled,
  aiReady,
  onOpenSettings,
}: {
  ctx: ToolContext
  path: string
  onPath: (path: string) => void
  enabled?: boolean
  aiReady?: boolean
  onOpenSettings?: () => void
}) {
  const { detail } = ctx
  const source = detail.sidecars.find((item) => item.path === path)
  const wantedCode = detail.wanted.map((row) => row.language).find((code) => code && code !== source?.language) ?? ''
  const [language, setLanguage] = useState(wantedCode)
  const target = language && language !== source?.language ? language : ''
  const reason = !path ? 'Choose a subtitle file.' : !target ? 'Choose a language other than the source.' : ''
  const earlier = detail.outputs.filter((output) => output.originPath === path && output.language === target && output.detail.includes('translation'))

  if (aiReady === false) {
    return (
      <Callout
        tone="info"
        action={
          <Button asChild size="sm" variant="outline">
            <a href="#connections">Open Connections</a>
          </Button>
        }
      >
        Translation needs an AI provider. Set one up in Settings › Connections, then allow subtitle translation there.
      </Callout>
    )
  }
  if (enabled === false) {
    return (
      <Callout
        tone="info"
        action={
          onOpenSettings && (
            <Button size="sm" variant="outline" onClick={onOpenSettings}>
              Open Connections
            </Button>
          )
        }
      >
        Translation is turned off. Allow it in Settings › Connections.
      </Callout>
    )
  }

  return (
    <div className="space-y-5">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Translate from">
          <Select className="w-full" value={path} onChange={(event) => onPath(event.target.value)}>
            <option value="">Choose a file…</option>
            {sidecarOptions(detail)}
          </Select>
        </Field>
        <Field label="Into">
          <Select className="w-full" value={target} onChange={(event) => setLanguage(event.target.value)}>
            <option value="">Choose a language…</option>
            {languageOptions([...detail.wanted.map((row) => row.language), language])
              .filter((option) => option.code !== source?.language)
              .map((option) => (
                <option key={option.code} value={option.code}>
                  {option.name}
                </option>
              ))}
          </Select>
        </Field>
      </div>
      <p className="text-[13px] text-muted-foreground">Timing is kept; every translated line waits for your review.</p>
      <TaskFooter task="translate" ctx={ctx}>
        <Button
          busy={ctx.job?.task === 'translate'}
          disabled={Boolean(reason) || ctx.job !== null}
          onClick={() => ctx.run('translate', 'Translation', () => subtitlesApi.translate(ctx.kind, ctx.id, { path, language: target, sourceLanguage: source?.language }), earlier)}
        >
          {earlier.length > 0 ? 'Replace result' : 'Translate'}
        </Button>
        <Reason>{reason || replacing(earlier)}</Reason>
      </TaskFooter>
    </div>
  )
}

export function ExtractPanel({ ctx, streams, loading, error, onFind }: { ctx: ToolContext; streams: SubtitleStream[]; loading: boolean; error: string; onFind: () => void }) {
  const tracks = streams.filter((stream) => stream.type === 'subtitle')
  const [index, setIndex] = useState<number | null>(null)
  const [language, setLanguage] = useState('')
  const [review, setReview] = useState(true)
  const chosen = tracks.find((track) => track.index === (index ?? tracks[0]?.index))
  const earlier = review && chosen ? ctx.detail.outputs.filter((output) => output.detail.startsWith(`embedded stream ${chosen.index} `)) : []

  if (loading) return <LoadingState>Reading tracks in the video…</LoadingState>
  if (error) return <p role="alert" className="text-[13px] text-destructive">Tracks in the video could not be read: {error}</p>
  if (tracks.length === 0) {
    return (
      <p className="text-[13px] text-muted-foreground">
        This video has no embedded subtitle tracks.{' '}
        <Button variant="link" onClick={onFind} className="text-[13px]">
          Find subtitles instead
        </Button>
      </p>
    )
  }

  return (
    <div className="space-y-5">
      <fieldset className="space-y-2">
        <legend className="mb-2 text-[13px] font-medium text-foreground/90">Embedded track</legend>
        <div className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
          {tracks.map((track) => (
            <label key={track.index} className="flex min-h-12 cursor-pointer items-center gap-3 px-4 py-2 transition-colors duration-150 hover:bg-foreground/[0.035] has-focus-visible:bg-foreground/[0.05]">
              <input
                type="radio"
                name="subtitle-extract-track"
                checked={chosen?.index === track.index}
                onChange={() => setIndex(track.index)}
                className="size-4 accent-foreground"
              />
              <span className="min-w-0 flex-1">
                <span className="block text-[13.5px] font-medium">{track.language ? variantText(track) : 'No language tag'}</span>
                <span className="block truncate text-[12.5px] text-muted-foreground">
                  {[`Track ${track.index}`, track.codec, track.title, track.default && 'default'].filter(Boolean).join(' · ')}
                </span>
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      {chosen && !chosen.language && (
        <Field label="Language">
          <Select className="w-full sm:max-w-xs" value={language} onChange={(event) => setLanguage(event.target.value)}>
            <option value="">Choose a language…</option>
            {languageOptions().map((option) => (
              <option key={option.code} value={option.code}>
                {option.name}
              </option>
            ))}
          </Select>
        </Field>
      )}
      <ReviewSwitch checked={review} onChange={setReview} />
      <TaskFooter task="extract" ctx={ctx}>
        <RunButton
          review={review}
          file={chosen?.language ? `the ${languageName(chosen.language)} subtitle` : 'the subtitle'}
          label={earlier.length > 0 ? 'Replace result' : 'Extract'}
          busy={ctx.job?.task === 'extract'}
          disabled={!chosen || (!chosen.language && !language) || ctx.job !== null}
          onRun={() =>
            void ctx.run('extract', 'Extraction', () =>
              subtitlesApi.extract(ctx.kind, ctx.id, { streamIndex: chosen?.index ?? -1, language: chosen?.language ? undefined : language, preview: review }),
              earlier,
            )
          }
        />
        <Reason>{replacing(earlier)}</Reason>
      </TaskFooter>
    </div>
  )
}

// Reads a chosen file as base64 so the server validates the exact bytes, encoding included.
async function base64(file: File) {
  const bytes = new Uint8Array(await file.arrayBuffer())
  let binary = ''
  for (let start = 0; start < bytes.length; start += 0x8000) binary += String.fromCharCode(...bytes.subarray(start, start + 0x8000))
  return btoa(binary)
}

export function UploadPanel({ ctx, onDone }: { ctx: ToolContext; onDone: () => void }) {
  const missing = ctx.detail.wanted.find((row) => row.status === 'wanted')
  const [file, setFile] = useState<File | null>(null)
  const [language, setLanguage] = useState(missing?.language ?? '')
  const [forced, setForced] = useState(false)
  const [hi, setHI] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const upload = async () => {
    if (!file) return
    setBusy(true)
    setError('')
    try {
      const saved = await subtitlesApi.upload(ctx.kind, ctx.id, { fileName: file.name, data: await base64(file), language, forced, hi })
      toast(`Saved ${variantText(saved)} subtitles.`, { tone: 'success' })
      ctx.reload()
      onDone()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-5">
      <Field label="Subtitle file" htmlFor="subtitle-upload-file" hint="SRT, WebVTT, ASS or SSA, saved next to the video and named after it.">
        <input
          id="subtitle-upload-file"
          type="file"
          accept=".srt,.vtt,.ass,.ssa"
          onChange={(event) => setFile(event.target.files?.[0] ?? null)}
          className="block w-full text-[13px] file:mr-3 file:rounded-md file:border file:border-border file:bg-card file:px-3 file:py-1.5 file:text-[13px] file:font-medium file:text-foreground"
        />
      </Field>
      <Field label="Language" htmlFor="subtitle-upload-language">
        <Select id="subtitle-upload-language" className="w-full sm:max-w-xs" value={language} onChange={(event) => setLanguage(event.target.value)}>
          <option value="">Choose a language…</option>
          {languageOptions(ctx.detail.wanted.map((row) => row.language)).map((option) => (
            <option key={option.code} value={option.code}>
              {option.name}
            </option>
          ))}
        </Select>
      </Field>
      <Switch label="Forced" description="Only the foreign-language parts." checked={forced} onChange={setForced} />
      <Switch label="Hearing impaired" description="Includes sound descriptions." checked={hi} onChange={setHI} />
      <TaskFooter task="upload" ctx={ctx}>
        <Button busy={busy} disabled={!file || !language} onClick={() => void upload()}>
          Upload
        </Button>
        {error && <p role="alert" className="min-w-0 text-[13px] text-destructive">{error}</p>}
      </TaskFooter>
    </div>
  )
}
