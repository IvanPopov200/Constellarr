import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { ArrowDownIcon, ArrowUpIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { useAuth } from '@/lib/auth-context'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { CheckboxInput, Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { languageName, languageOptions, plural } from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { discoveryApi, type AISettingsView } from '@/lib/discovery-api'
import {
  subtitlesApi,
  type SubtitleConfig,
  type SubtitleProfile,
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

function blankProfile(): SubtitleProfile {
  return { id: '', name: '', languages: [{ code: 'en', forced: false, hi: false }], cutoff: 1 }
}

function ProfileDialog({ profile, open, onClose, onSaved }: { profile: SubtitleProfile; open: boolean; onClose: () => void; onSaved: () => void }) {
  const [draft, setDraft] = useState(profile)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const languages = draft.languages
  const setLanguage = (index: number, update: Partial<SubtitleProfile['languages'][number]>) =>
    setDraft({ ...draft, languages: languages.map((item, at) => (at === index ? { ...item, ...update } : item)) })
  const remove = (index: number) => {
    const next = languages.filter((_, at) => at !== index)
    setDraft({ ...draft, languages: next, cutoff: Math.min(draft.cutoff, next.length) })
  }
  const move = (index: number, by: -1 | 1) => {
    const next = [...languages]
    ;[next[index], next[index + by]] = [next[index + by], next[index]]
    setDraft({ ...draft, languages: next })
    // Focus follows the moved language so repeated presses keep moving the same one.
    const name = languageName(languages[index].code)
    const [ahead, back] = by < 0 ? ['up', 'down'] : ['down', 'up']
    requestAnimationFrame(() => (document.querySelector<HTMLElement>(`[aria-label="Move ${name} ${ahead}"]:not(:disabled)`) ?? document.querySelector<HTMLElement>(`[aria-label="Move ${name} ${back}"]`))?.focus())
  }

  const save = async (event: FormEvent) => {
    event.preventDefault()
    setSaving(true)
    setError('')
    try {
      const saved = await subtitlesApi.saveProfile({ ...draft, name: draft.name.trim(), cutoff: Math.min(draft.cutoff, languages.length) })
      toast(`Saved ${saved.name}.`, { tone: 'success' })
      onSaved()
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  const deleteProfile = async () => {
    await subtitlesApi.deleteProfile(profile.id)
    toast(`Deleted ${profile.name}.`)
    onSaved()
    onClose()
  }

  return (
    <DialogShell
      open={open}
      onClose={onClose}
      size="sm"
      title={profile.id ? 'Edit profile' : 'New profile'}
      footer={
        <>
          {profile.id && (
            <ConfirmDialog
              trigger={
                <Button variant="ghost" className="mr-auto text-destructive hover:text-destructive">
                  Delete
                </Button>
              }
              title={`Delete ${profile.name}?`}
              description="Videos that use this profile must be moved to another one first."
              confirmLabel="Delete profile"
              onConfirm={deleteProfile}
            />
          )}
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form="subtitle-profile-form" busy={saving} disabled={!draft.name.trim() || languages.length === 0 || !draft.cutoff}>
            Save profile
          </Button>
        </>
      }
    >
      <form id="subtitle-profile-form" onSubmit={save} className="space-y-5">
        <Field label="Name">
          <Input value={draft.name} autoFocus placeholder="English and German" onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
        </Field>
        <fieldset className="space-y-2">
          <legend className="mb-1.5 text-[13px] font-medium text-foreground/90">Languages, in order of preference</legend>
          <ul className="divide-y divide-border border-y border-border">
            {languages.map((language, index) => (
              <li key={index} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-2">
                <span className="figures w-4 text-[13px] text-faint-foreground">{index + 1}</span>
                <Select aria-label={`Language ${index + 1}`} value={language.code} onChange={(event) => setLanguage(index, { code: event.target.value })} className="min-w-0 flex-1 basis-40">
                  {languageOptions([language.code]).map((option) => (
                    <option key={option.code} value={option.code}>
                      {option.name}
                    </option>
                  ))}
                </Select>
                <div className="flex items-center gap-4 max-sm:w-full max-sm:pl-8">
                  <label className="flex cursor-pointer items-center gap-2 text-[13px]" title="Also look for forced subtitles that only translate foreign dialogue">
                    <CheckboxInput checked={language.forced} onChange={(event) => setLanguage(index, { forced: event.target.checked })} />
                    Forced
                  </label>
                  <label className="flex cursor-pointer items-center gap-2 text-[13px]" title="Also look for hearing-impaired subtitles">
                    <CheckboxInput checked={language.hi} onChange={(event) => setLanguage(index, { hi: event.target.checked })} />
                    HI
                  </label>
                  <div className="ml-auto flex items-center">
                    <Button type="button" variant="ghost" size="icon-sm" className="pointer-coarse:size-11" aria-label={`Move ${languageName(language.code)} up`} disabled={index === 0} onClick={() => move(index, -1)}>
                      <ArrowUpIcon />
                    </Button>
                    <Button type="button" variant="ghost" size="icon-sm" className="pointer-coarse:size-11" aria-label={`Move ${languageName(language.code)} down`} disabled={index === languages.length - 1} onClick={() => move(index, 1)}>
                      <ArrowDownIcon />
                    </Button>
                    <Button type="button" variant="ghost" size="icon-sm" className="pointer-coarse:size-11" aria-label={`Remove ${languageName(language.code)}`} disabled={languages.length === 1} onClick={() => remove(index)}>
                      <Trash2Icon />
                    </Button>
                  </div>
                </div>
              </li>
            ))}
          </ul>
          <Button
            type="button"
            size="sm"
            variant="ghost"
            onClick={() => setDraft({ ...draft, languages: [...languages, { code: languageOptions().find((option) => !languages.some((item) => item.code === option.code))?.code ?? 'en', forced: false, hi: false }] })}
          >
            <PlusIcon data-icon="inline-start" />
            Add language
          </Button>
        </fieldset>
        <Field label="Stop after" hint="Searching ends once this many languages are found." error={draft.cutoff ? undefined : 'Enter how many languages are enough.'}>
          <NumberInput
            className="w-40"
            value={draft.cutoff || null}
            onChange={(cutoff) => setDraft({ ...draft, cutoff: cutoff ?? 0 })}
            min={1}
            max={Math.max(1, languages.length)}
            suffix={languages.length === 1 ? 'language' : 'languages'}
          />
        </Field>
        {error && <p role="alert" className="text-[13px] text-destructive">{error}</p>}
      </form>
    </DialogShell>
  )
}

export function SubtitleSettings({ profiles, onChanged }: { profiles: SubtitleProfile[]; onChanged: () => void }) {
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
  const [dialog, setDialog] = useState<{ profile: SubtitleProfile; open: boolean; key: number } | null>(null)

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
      {!canWrite && <p className="pb-4 text-[13px] text-muted-foreground">You can view these settings but not change them.</p>}
      <fieldset disabled={!canWrite} className="m-0 min-w-0 border-0 p-0">
        <SettingsSection title="Languages" description="Profiles decide which subtitle languages each video gets.">
          {profiles.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">No profiles yet.</p>
          ) : (
            <List>
              {profiles.map((profile) => (
                <ListRow
                  key={profile.id}
                  title={profile.name}
                  subtitle={`${profile.languages.map((item) => [languageName(item.code), item.forced && 'forced', item.hi && 'HI'].filter(Boolean).join(' + ')).join(', ')} · stops after ${profile.cutoff}`}
                  trailing={profile.id === (draft.defaultProfileId || profiles[0]?.id) ? <span className="text-faint-foreground">Used by default</span> : undefined}
                  chevron={canWrite}
                  onClick={canWrite ? () => setDialog({ profile, open: true, key: Date.now() }) : undefined}
                />
              ))}
            </List>
          )}
          <Button variant="ghost" size="sm" onClick={() => setDialog({ profile: blankProfile(), open: true, key: Date.now() })}>
            <PlusIcon data-icon="inline-start" />
            New profile
          </Button>
          <Field label="Default profile" hint="For videos without their own." className="sm:max-w-xs">
            <Select className="w-full" value={draft.defaultProfileId} onChange={(event) => patch({ defaultProfileId: event.target.value })}>
              <option value="">First profile</option>
              {profiles.map((profile) => (
                <option key={profile.id} value={profile.id}>
                  {profile.name}
                </option>
              ))}
            </Select>
          </Field>
        </SettingsSection>

        <SettingsSection title="Automation">
          <Switch label="Find subtitles automatically" description="Scan the library and look for the languages profiles ask for." checked={draft.enabled} onChange={(enabled) => patch({ enabled })} />
          <Switch label="Keep searching in the background" description="Retry on a schedule, without an open browser." checked={draft.autoSearch} onChange={(autoSearch) => patch({ autoSearch })} />
          <Switch label="Download the best match" description="Results at or above the score cutoff are saved without asking." checked={draft.autoDownload} onChange={(autoDownload) => patch({ autoDownload })} />
          <Switch label="Count subtitles inside the video file" description="An embedded track in a wanted language counts like a subtitle file." checked={draft.embeddedSubtitles} onChange={(embeddedSubtitles) => patch({ embeddedSubtitles })} />
        </SettingsSection>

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
            <Disclosure title="Schedule and scoring" description={`Library scan every ${draft.scanMinutes ?? '–'} min`}>
              <div className="grid gap-4 sm:grid-cols-2">
                {numberField('Scan the library every', draft.scanMinutes, (scanMinutes) => patch({ scanMinutes }), { suffix: 'min' })}
                {numberField('Search again every', draft.searchIntervalHours, (searchIntervalHours) => patch({ searchIntervalHours }), { suffix: 'h' })}
                {numberField('Retry a failed search after', draft.retryMinutes, (retryMinutes) => patch({ retryMinutes }), { suffix: 'min' })}
                {numberField('Provider timeout', draft.providerTimeoutSeconds, (providerTimeoutSeconds) => patch({ providerTimeoutSeconds }), { suffix: 's' })}
                {numberField('Auto-download score', draft.cutoffScore, (cutoffScore) => patch({ cutoffScore }), { hint: 'Combines language, variant, format, popularity, and rating.' })}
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

      {dialog && (
        <ProfileDialog
          key={dialog.key}
          profile={dialog.profile}
          open={dialog.open}
          onClose={() => setDialog({ ...dialog, open: false })}
          onSaved={onChanged}
        />
      )}
    </div>
  )
}
