import { useCallback, useEffect, useState } from 'react'
import { PlusIcon, Trash2Icon } from 'lucide-react'
import { useAuth } from '@/lib/auth-context'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { plural } from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { discoveryApi, type AISettingsView } from '@/lib/discovery-api'
import {
  subtitlesApi,
  type SubtitleConfig,
  type SubtitleProvider,
  type SubtitleProviderStatus,
  type SubtitleProviderTest,
} from '@/lib/subtitles-api'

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
  const [statuses, setStatuses] = useState<SubtitleProviderStatus[]>([])
  const [tests, setTests] = useState<SubtitleProviderTest[]>([])
  const [sharedAI, setSharedAI] = useState<AISettingsView | null>(null)
  const [loadError, setLoadError] = useState('')
  const [saveError, setSaveError] = useState('')
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [invalid, setInvalid] = useState<string[]>([])

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!canRead) return
      try {
        const [loaded, providerStatuses] = await Promise.all([subtitlesApi.config(signal), subtitlesApi.providers(signal)])
        setConfig(loaded)
        setBaseline(loaded)
        setStatuses(providerStatuses)
        setInvalid([])
        setLoadError('')
      } catch (cause) {
        if (!signal?.aborted) setLoadError(errorMessage(cause))
      }
      // Translation shares the AI provider configured under Connections; this page only reads it.
      discoveryApi.aiSettings(signal).then(setSharedAI, () => undefined)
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
  const providers = draft.providers
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline)
  const updateProvider = (index: number, update: Partial<SubtitleProvider>) => patch({ providers: providers.map((item, at) => (at === index ? { ...item, ...update } : item)) })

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
      const saved = await subtitlesApi.saveConfig({ ...draft, providers })
      setConfig(saved)
      setBaseline(saved)
      setStatuses(await subtitlesApi.providers())
      toast('Subtitle settings saved.', { tone: 'success' })
      onChanged()
      return true
    } catch (cause) {
      setSaveError(errorMessage(cause))
      return false
    } finally {
      setSaving(false)
    }
  }

  // The server tests saved credentials, so unsaved edits are saved first.
  const test = async () => {
    if (dirty && !(await save())) return
    setTesting(true)
    try {
      const results = await subtitlesApi.testProviders()
      setTests(results)
      setStatuses(await subtitlesApi.providers())
      const ready = results.filter((item) => item.ok).length
      toast(results.length === 0 ? 'No enabled provider to test.' : `${ready} of ${plural(results.length, 'provider')} reachable.`, { tone: ready > 0 ? 'success' : 'error' })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setTesting(false)
    }
  }

  const removeProvider = (index: number) => {
    const removed = providers[index]
    patch({ providers: providers.filter((_, at) => at !== index) })
    toast(`Removed ${removed.name}. Save to apply.`, {
      action: { label: 'Undo', run: () => setConfig((current) => current && { ...current, providers: [...current.providers.slice(0, index), removed, ...current.providers.slice(index)] }) },
    })
  }

  const providerState = (provider: SubtitleProvider) => {
    const result = tests.find((item) => item.providerId === provider.id)
    const status = statuses.find((item) => item.providerId === provider.id)
    if (!provider.enabled) return { tone: 'neutral' as const, text: 'Off' }
    if (result) return result.ok ? { tone: 'success' as const, text: result.message || 'Connected' } : { tone: 'destructive' as const, text: result.error || 'Not reachable' }
    if (status?.lastError) return { tone: 'destructive' as const, text: status.lastError }
    if (!status) return { tone: 'neutral' as const, text: 'Not saved yet' }
    return status.configured ? { tone: 'success' as const, text: 'Ready' } : { tone: 'warning' as const, text: 'Needs an API key' }
  }

  return (
    <div>
      <p className="pb-4 text-[13px] text-muted-foreground">Subtitle languages and automatic downloads are set under Profiles in Movies and TV.</p>
      {!canWrite && <p className="pb-4 text-[13px] text-muted-foreground">You can view these settings but not change them.</p>}
      <fieldset disabled={!canWrite} className="m-0 min-w-0 border-0 p-0">
        <SettingsSection title="Providers" description="OpenSubtitles.com needs a free API key; signing in raises the daily download limit.">
          {providers.length === 0 && <p className="text-[13px] text-muted-foreground">No provider yet.</p>}
          {providers.map((provider, index) => {
            const state = providerState(provider)
            const status = statuses.find((item) => item.providerId === provider.id)
            return (
              <div key={provider.id || `new-${index}`} className="space-y-4 border-b border-border pb-5">
                <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
                  <div className="min-w-0">
                    <p className="text-[13.5px] font-medium">{provider.name}</p>
                    <StatusDot tone={state.tone} className="mt-0.5 font-normal text-muted-foreground">
                      {state.text}
                      {status?.quotaRemaining !== undefined && ` · ${plural(status.quotaRemaining, 'download')} left`}
                    </StatusDot>
                  </div>
                  <div className="flex items-center gap-3">
                    <Switch label="Enabled" checked={provider.enabled} onChange={(enabled) => updateProvider(index, { enabled })} />
                    <Button variant="ghost" size="icon-sm" className="pointer-coarse:size-11" aria-label={`Remove ${provider.name}`} onClick={() => removeProvider(index)}>
                      <Trash2Icon />
                    </Button>
                  </div>
                </div>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field className="sm:col-span-2" label="API key" hint={provider.apiKeySet ? 'Stored. Leave blank to keep it.' : undefined}>
                    <Input type="password" autoComplete="off" value={provider.apiKey ?? ''} placeholder={provider.apiKeySet ? '••••••••' : undefined} onChange={(event) => updateProvider(index, { apiKey: event.target.value })} />
                  </Field>
                  <Field label="Username">
                    <Input autoComplete="off" value={provider.username} onChange={(event) => updateProvider(index, { username: event.target.value })} />
                  </Field>
                  <Field label="Password" hint={provider.passwordSet ? 'Stored. Leave blank to keep it.' : undefined}>
                    <Input type="password" autoComplete="off" value={provider.password ?? ''} onChange={(event) => updateProvider(index, { password: event.target.value })} />
                  </Field>
                </div>
                <Disclosure title="Endpoint" description={provider.endpoint}>
                  <Input aria-label="API endpoint" value={provider.endpoint} onChange={(event) => updateProvider(index, { endpoint: event.target.value })} />
                </Disclosure>
              </div>
            )
          })}
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={providers.length >= 8}
              onClick={() => patch({ providers: [...providers, { id: '', name: 'OpenSubtitles', type: 'opensubtitles', endpoint: 'https://api.opensubtitles.com/api/v1', username: '', password: '', apiKey: '', enabled: true }] })}
            >
              <PlusIcon data-icon="inline-start" />
              Add provider
            </Button>
            <Button variant="outline" size="sm" busy={testing} disabled={providers.length === 0 || saving || invalid.length > 0} onClick={test}>
              {dirty ? 'Save and test' : 'Test connection'}
            </Button>
          </div>
        </SettingsSection>

        <SettingsSection title="Translation" description="Uses the AI provider set up under Connections.">
          <p className="text-[13px] text-muted-foreground">
            {sharedAI?.model ? (
              <>
                Model: <span className="text-foreground">{sharedAI.model}</span>
              </>
            ) : (
              <>
                No AI provider yet.{' '}
                <a href="#connections" className="text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground">
                  Set one up in Connections
                </a>
              </>
            )}
          </p>
          <Switch
            label="Allow subtitle translation"
            description={sharedAI?.model ? 'Translations always wait for review before they are saved.' : 'Set up an AI provider in Connections first.'}
            checked={draft.ai.enabled}
            disabled={!sharedAI?.model && !draft.ai.enabled}
            onChange={(enabled) => ai({ enabled })}
          />
          <Disclosure title="Limits">
            <div className="grid gap-4 sm:grid-cols-2">
              {numberField('Request timeout', draft.ai.timeoutSeconds, (timeoutSeconds) => ai({ timeoutSeconds }), { suffix: 's' })}
              {numberField('Tokens per request', draft.ai.maxTokens, (maxTokens) => ai({ maxTokens }))}
              {numberField('Requests per translation', draft.ai.maxRequests, (maxRequests) => ai({ maxRequests }))}
              {numberField('Token budget', draft.ai.maxTotalTokens, (maxTotalTokens) => ai({ maxTotalTokens }), { hint: 'A translation stops when it is used up.' })}
              {numberField('Characters per chunk', draft.ai.maxCharacters, (maxCharacters) => ai({ maxCharacters }))}
              {numberField('Temperature', draft.ai.temperature, (temperature) => ai({ temperature }), { step: 0.1, max: 2 })}
            </div>
          </Disclosure>
        </SettingsSection>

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
