import { useCallback, useEffect, useState } from 'react'
import { useAuth } from '@/lib/auth-context'
import { Disclosure } from '@/components/ui/disclosure'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { subtitlesApi, type SubtitleConfig } from '@/lib/subtitles-api'

const vadOptions = [
  { value: '', label: 'Default' },
  { value: 'webrtc', label: 'Fast (WebRTC)' },
  { value: 'auditok', label: 'Energy based (auditok)' },
  { value: 'silero', label: 'Accurate (Silero)' },
  { value: 'fused', label: 'Combined' },
]

export function SubtitleSettings({ onChanged }: { onChanged: () => void }) {
  const { can } = useAuth()
  const canRead = can('settings.read')
  const canWrite = can('settings.write')
  const [config, setConfig] = useState<SubtitleConfig | null>(null)
  const [baseline, setBaseline] = useState<SubtitleConfig | null>(null)
  const [loadError, setLoadError] = useState('')
  const [saveError, setSaveError] = useState('')
  const [saving, setSaving] = useState(false)
  const [invalid, setInvalid] = useState<string[]>([])

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!canRead) return
      try {
        const loaded = await subtitlesApi.config(signal)
        setConfig(loaded)
        setBaseline(loaded)
        setInvalid([])
        setLoadError('')
      } catch (cause) {
        if (!signal?.aborted) setLoadError(errorMessage(cause))
      }
    },
    [canRead],
  )

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  if (!canRead) return <EmptyState compact title="Subtitle settings need the settings read permission." />
  if (!config) {
    return loadError ? (
      <ErrorNote onRetry={() => void load()}>{loadError}</ErrorNote>
    ) : (
      <div role="status" aria-label="Loading subtitle settings" className="space-y-8 pt-2">
        <Skeleton className="h-40 rounded-xl" />
        <Skeleton className="h-28 rounded-xl" />
      </div>
    )
  }

  const draft = config
  const patch = (update: Partial<SubtitleConfig>) => setConfig((current) => (current ? { ...current, ...update } : current))
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline)

  // NumberInput reports null while a field is blank or half typed; saving waits until every number is complete.
  const numberField = (label: string, value: number, apply: (value: number) => void, options: { hint?: string; suffix?: string; step?: number; max?: number } = {}) => (
    <Field key={label} label={label} hint={options.hint} error={invalid.includes(label) ? 'Enter a number.' : undefined}>
      <NumberInput
        value={value}
        min={0}
        max={options.max}
        step={options.step}
        suffix={options.suffix}
        onChange={(next) => {
          setInvalid((list) => (next === null ? [...new Set([...list, label])] : list.filter((item) => item !== label)))
          apply(next as number)
        }}
      />
    </Field>
  )
  const sync = (update: Partial<SubtitleConfig['sync']>) => patch({ sync: { ...draft.sync, ...update } })
  const ai = (update: Partial<SubtitleConfig['ai']>) => patch({ ai: { ...draft.ai, ...update } })

  const save = async () => {
    setSaving(true)
    setSaveError('')
    try {
      // Providers and the translation switch are edited under Connections, so only this page's fields are applied.
      const { scanMinutes, searchIntervalHours, retryMinutes, providerTimeoutSeconds } = draft
      const saved = await subtitlesApi.updateConfig((fresh) => ({ ...fresh, scanMinutes, searchIntervalHours, retryMinutes, providerTimeoutSeconds, sync: draft.sync, ai: { ...draft.ai, enabled: fresh.ai.enabled } }))
      setConfig(saved)
      setBaseline(saved)
      toast('Subtitle settings saved.', { tone: 'success' })
      onChanged()
    } catch (cause) {
      setSaveError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  return (
    <div>
      <p className="pb-4 text-[13px] text-muted-foreground">
        Subtitle languages and automatic downloads are set under Profiles in Movies and TV. Providers and translation are set up in{' '}
        <a href="#connections" className="text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground">
          Settings › Connections
        </a>
        .
      </p>
      {!canWrite && <p className="pb-4 text-[13px] text-muted-foreground">You can view these settings but not change them.</p>}
      <fieldset disabled={!canWrite} className="m-0 min-w-0 border-0 p-0">
        <SettingsSection title="Advanced">
          <div className="[&>details:first-child]:border-t-0">
            <Disclosure title="Schedule" description={`Library scan every ${draft.scanMinutes ?? '–'} min`}>
              <div className="grid gap-4 sm:grid-cols-2">
                {numberField('Scan the library every', draft.scanMinutes, (scanMinutes) => patch({ scanMinutes }), { suffix: 'min' })}
                {numberField('Search again every', draft.searchIntervalHours, (searchIntervalHours) => patch({ searchIntervalHours }), { suffix: 'h' })}
                {numberField('Retry a failed search after', draft.retryMinutes, (retryMinutes) => patch({ retryMinutes }), { suffix: 'min' })}
                {numberField('Provider timeout', draft.providerTimeoutSeconds, (providerTimeoutSeconds) => patch({ providerTimeoutSeconds }), { suffix: 's' })}
              </div>
            </Disclosure>
            <Disclosure title="Translation limits" description="Budgets for each AI translation">
              <div className="grid gap-4 sm:grid-cols-2">
                {numberField('Request timeout', draft.ai.timeoutSeconds, (timeoutSeconds) => ai({ timeoutSeconds }), { suffix: 's' })}
                {numberField('Tokens per request', draft.ai.maxTokens, (maxTokens) => ai({ maxTokens }))}
                {numberField('Requests per translation', draft.ai.maxRequests, (maxRequests) => ai({ maxRequests }))}
                {numberField('Token budget', draft.ai.maxTotalTokens, (maxTotalTokens) => ai({ maxTotalTokens }), { hint: 'A translation stops when it is used up.' })}
                {numberField('Characters per chunk', draft.ai.maxCharacters, (maxCharacters) => ai({ maxCharacters }))}
                {numberField('Temperature', draft.ai.temperature, (temperature) => ai({ temperature }), { step: 0.1, max: 2 })}
              </div>
            </Disclosure>
            <Disclosure title="Timing sync" description="Bundled ffsubsync and ffmpeg">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Speech detection">
                  <Select className="w-full" value={draft.sync.vad} onChange={(event) => sync({ vad: event.target.value })}>
                    {vadOptions.map((option) => (
                      <option key={option.value} value={option.value}>
                        {option.label}
                      </option>
                    ))}
                  </Select>
                </Field>
                {numberField('Largest offset to try', draft.sync.maxOffsetSeconds, (maxOffsetSeconds) => sync({ maxOffsetSeconds }), { suffix: 's', step: 0.1 })}
                {numberField('Minimum alignment score', draft.sync.minScore, (minScore) => sync({ minScore }), { step: 0.1, hint: 'Weaker matches are skipped.' })}
                {numberField('Quality check offset', draft.sync.qualityMaxOffsetSeconds, (qualityMaxOffsetSeconds) => sync({ qualityMaxOffsetSeconds }), { suffix: 's', step: 0.1 })}
                {numberField('Frame rate tolerance', draft.sync.maxFramerateDeviation, (maxFramerateDeviation) => sync({ maxFramerateDeviation }), { step: 0.01 })}
                {numberField('Helper time limit', draft.sync.timeoutSeconds, (timeoutSeconds) => sync({ timeoutSeconds }), { suffix: 's' })}
                {numberField('Audio sample length', draft.sync.audioReferenceSeconds, (audioReferenceSeconds) => sync({ audioReferenceSeconds }), { suffix: 's' })}
                {numberField('Highest embedded track', draft.sync.maxEmbeddedStreamIndex, (maxEmbeddedStreamIndex) => sync({ maxEmbeddedStreamIndex }))}
                <Field label="ffsubsync path" hint="Blank uses the bundled helper.">
                  <Input value={draft.sync.helperPath} onChange={(event) => sync({ helperPath: event.target.value })} />
                </Field>
                <Field label="ffmpeg folder" hint="Blank uses ffmpeg from PATH.">
                  <Input value={draft.sync.ffmpegPath} onChange={(event) => sync({ ffmpegPath: event.target.value })} />
                </Field>
              </div>
            </Disclosure>
          </div>
        </SettingsSection>
      </fieldset>

      {canWrite && (
        <SaveBar
          dirty={dirty}
          saving={saving}
          disabled={invalid.length > 0}
          status={saveError ? <span className="text-destructive">{saveError}</span> : invalid.length > 0 ? 'Fill in every number to save.' : undefined}
          onDiscard={() => {
            setConfig(baseline)
            setInvalid([])
            setSaveError('')
          }}
          onSave={() => void save()}
        />
      )}
    </div>
  )
}
