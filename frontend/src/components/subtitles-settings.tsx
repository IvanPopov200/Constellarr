import { useCallback, useEffect, useState } from 'react'
import { LanguagesIcon, LockIcon, PlusIcon, ServerIcon, SlidersHorizontalIcon, Trash2Icon, WandSparklesIcon, ZapIcon } from 'lucide-react'
import { useAuth } from '@/lib/auth-context'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { ActionNote, VariantBadges, languageOptions } from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { discoveryApi, type AISettingsView } from '@/lib/discovery-api'
import {
  subtitlesApi,
  type SubtitleAIConfig,
  type SubtitleConfig,
  type SubtitleLanguagePreference,
  type SubtitleProfile,
  type SubtitleProvider,
  type SubtitleProviderStatus,
  type SubtitleProviderTest,
  type SubtitleSyncConfig,
} from '@/lib/subtitles-api'

const languageListId = 'subtitle-language-codes'

function emptyProvider(): SubtitleProvider {
  return {
    // Blank id: the server generates a unique one on save, so a new row never collides with a saved provider.
    id: '',
    name: 'OpenSubtitles',
    type: 'opensubtitles',
    endpoint: 'https://api.opensubtitles.com/api/v1',
    username: '',
    password: '',
    apiKey: '',
    enabled: true,
  }
}

function blankProfile(): SubtitleProfile {
  return { id: '', name: '', languages: [{ code: 'en', forced: false, hi: false }], cutoff: 1 }
}

function numberValue(value: string, fallback: number) {
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed : fallback
}

function NumberField({
  label,
  hint,
  value,
  decimal,
  onChange,
}: {
  label: string
  hint?: string
  value: number
  decimal?: boolean
  onChange: (value: number) => void
}) {
  return (
    <Field label={label} hint={hint}>
      <Input value={String(value)} inputMode={decimal ? 'decimal' : 'numeric'} onChange={(event) => onChange(numberValue(event.target.value, value))} />
    </Field>
  )
}

type Feedback = { scope: 'config' | 'test' | 'profile'; tone: 'success' | 'error'; message: string }

export function SubtitleSettings({ profiles, onChanged }: { profiles: SubtitleProfile[]; onChanged: () => void }) {
  const { can } = useAuth()
  const canRead = can('settings.read')
  const canWrite = can('settings.write')
  const [config, setConfig] = useState<SubtitleConfig | null>(null)
  const [baseline, setBaseline] = useState<SubtitleConfig | null>(null)
  const [statuses, setStatuses] = useState<SubtitleProviderStatus[]>([])
  const [tests, setTests] = useState<SubtitleProviderTest[]>([])
  const [sharedAI, setSharedAI] = useState<AISettingsView | null>(null)
  const [sharedAIError, setSharedAIError] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [error, setError] = useState('')
  const [feedback, setFeedback] = useState<Feedback | null>(null)
  const [confirmDelete, setConfirmDelete] = useState('')
  const [savedProviderIds, setSavedProviderIds] = useState<string[]>([])
  const [profileDraft, setProfileDraft] = useState<SubtitleProfile>(blankProfile)
  const [profileBase, setProfileBase] = useState<SubtitleProfile>(blankProfile)

  const load = useCallback(async (signal?: AbortSignal) => {
    if (!canRead) {
      setLoading(false)
      return
    }
    try {
      setLoading(true)
      const [loaded, providerStatuses] = await Promise.all([subtitlesApi.config(signal), subtitlesApi.providers(signal)])
      if (signal?.aborted) return
      setConfig(loaded)
      setBaseline(loaded)
      setStatuses(providerStatuses)
      setSavedProviderIds((loaded.providers ?? []).map((provider) => provider.id))
      setError('')
      // The translation provider is shared with recommendations; the subtitle UI only reads its status.
      discoveryApi
        .aiSettings(signal)
        .then((settings) => {
          if (!signal?.aborted) {
            setSharedAI(settings)
            setSharedAIError('')
          }
        })
        .catch((cause) => {
          if (!signal?.aborted) setSharedAIError(errorMessage(cause))
        })
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [canRead])

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const patch = (update: Partial<SubtitleConfig>) => {
    setConfig((current) => (current ? { ...current, ...update } : current))
  }
  const patchSync = (update: Partial<SubtitleSyncConfig>) => config && patch({ sync: { ...config.sync, ...update } })
  const patchAI = (update: Partial<SubtitleAIConfig>) => config && patch({ ai: { ...config.ai, ...update } })

  const save = async () => {
    if (!config) return
    setSaving(true)
    setError('')
    setFeedback(null)
    try {
      const saved = await subtitlesApi.saveConfig(config)
      setConfig(saved)
      setBaseline(saved)
      setFeedback({ scope: 'config', tone: 'success', message: 'Subtitle settings saved.' })
      await load()
      onChanged()
    } catch (cause) {
      setFeedback({ scope: 'config', tone: 'error', message: errorMessage(cause) })
    } finally {
      setSaving(false)
    }
  }

  const testProviders = async () => {
    setTesting(true)
    setError('')
    setFeedback(null)
    try {
      const results = await subtitlesApi.testProviders()
      setTests(results)
      const ready = results.filter((item) => item.ok).length
      setFeedback({
        scope: 'test',
        tone: ready > 0 ? 'success' : 'error',
        message:
          results.length === 0
            ? 'No enabled provider was available to test.'
            : `${ready} of ${results.length} enabled ${results.length === 1 ? 'provider is' : 'providers are'} reachable.`,
      })
      // Only statuses refresh here so unsaved edits survive a test.
      setStatuses(await subtitlesApi.providers())
    } catch (cause) {
      setFeedback({ scope: 'test', tone: 'error', message: errorMessage(cause) })
    } finally {
      setTesting(false)
    }
  }

  const updateProvider = (index: number, update: Partial<SubtitleProvider>) => {
    if (!config) return
    const providers = [...(config.providers ?? [])]
    providers[index] = { ...providers[index], ...update }
    patch({ providers })
  }

  const editProfile = (profile: SubtitleProfile) => {
    const next = { ...profile, languages: profile.languages ?? [] }
    setProfileDraft(next)
    setProfileBase(next)
  }

  const resetProfile = () => {
    setProfileDraft(blankProfile())
    setProfileBase(blankProfile())
  }

  const saveProfile = async () => {
    setError('')
    setFeedback(null)
    try {
      const languages = (profileDraft.languages ?? []).filter((item) => item.code.trim() !== '')
      const saved = await subtitlesApi.saveProfile({ ...profileDraft, languages })
      setFeedback({ scope: 'profile', tone: 'success', message: `Saved profile ${saved.name}.` })
      resetProfile()
      onChanged()
    } catch (cause) {
      setFeedback({ scope: 'profile', tone: 'error', message: errorMessage(cause) })
    }
  }

  const deleteProfile = async (id: string) => {
    setError('')
    setFeedback(null)
    try {
      await subtitlesApi.deleteProfile(id)
      setFeedback({ scope: 'profile', tone: 'success', message: 'Profile deleted.' })
      if (profileBase.id === id) resetProfile()
      onChanged()
    } catch (cause) {
      setFeedback({ scope: 'profile', tone: 'error', message: errorMessage(cause) })
    }
  }

  const setLanguage = (index: number, update: Partial<SubtitleLanguagePreference>) => {
    const languages = [...(profileDraft.languages ?? [])]
    languages[index] = { ...languages[index], ...update }
    setProfileDraft({ ...profileDraft, languages })
  }

  const noteFor = (scope: Feedback['scope']) =>
    feedback?.scope === scope ? <Callout tone={feedback.tone === 'error' ? 'danger' : 'success'}>{feedback.message}</Callout> : null

  if (!canRead) {
    return <EmptyState icon={LockIcon} title="Subtitle settings are restricted" description="Subtitle settings require the settings read permission." />
  }
  if (loading && !config) {
    return (
      <div role="status" aria-label="Loading subtitle settings" className="space-y-6">
        <Skeleton className="h-72 rounded-xl" />
        <Skeleton className="h-48 rounded-xl" />
      </div>
    )
  }
  if (!config) {
    return <ErrorNote onRetry={() => load().catch((cause) => setError(errorMessage(cause)))}>{error || 'Subtitle settings are unavailable.'}</ErrorNote>
  }

  const providers = config.providers ?? []
  const draftLanguages = profileDraft.languages ?? []
  const dirty = JSON.stringify(config) !== JSON.stringify(baseline)
  const profileDirty = JSON.stringify(profileDraft) !== JSON.stringify(profileBase)
  const providerReady = statuses.some((status) => status.configured && status.enabled)

  return (
    <div className="space-y-6">
      {error && <ErrorNote>{error}</ErrorNote>}
      {!canWrite && <Callout>Your role can view subtitle settings but not change them.</Callout>}

      <fieldset disabled={!canWrite} className="m-0 grid min-w-0 gap-6 border-0 p-0">
        <Card>
          <CardHeader>
            <CardTitle>
              <LanguagesIcon />
              Language profiles
            </CardTitle>
            <CardDescription>
              A profile lists the subtitle languages you want, for example English first and German as a second choice.
            </CardDescription>
            <CardAction>
              <Badge variant="neutral">{`${profiles.length} ${profiles.length === 1 ? 'profile' : 'profiles'}`}</Badge>
            </CardAction>
          </CardHeader>
          <CardContent className="gap-5">
            {profiles.length === 0 ? (
              <EmptyState compact title="No language profile yet" description="Create one below so Constellarr knows which languages to look for." />
            ) : (
              <ul className="divide-y divide-border border-y border-border">
                {profiles.map((profile) => (
                  <li key={profile.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3">
                    <div className="min-w-0 space-y-1.5">
                      <p className="flex items-center gap-2 text-sm font-semibold">
                        {profile.name}
                        {profileBase.id === profile.id && <Badge variant="info">Editing</Badge>}
                      </p>
                      <div className="flex flex-wrap items-center gap-1.5">
                        {(profile.languages ?? []).map((language, index) => (
                          <VariantBadges key={index} item={{ language: language.code, forced: language.forced, hi: language.hi }} />
                        ))}
                        <span className="text-xs text-muted-foreground">
                          {(profile.languages ?? []).length === 0 ? 'No languages yet · ' : ''}
                          Stops after {profile.cutoff}
                        </span>
                      </div>
                    </div>
                    {confirmDelete === profile.id ? (
                      <div className="flex flex-wrap items-center justify-end gap-2">
                        <span className="max-w-sm text-xs text-muted-foreground">
                          Delete {profile.name || 'this profile'}? This cannot be undone, and a profile still assigned to a video cannot be deleted.
                        </span>
                        <Button
                          size="xs"
                          variant="destructive"
                          onClick={() => {
                            setConfirmDelete('')
                            void deleteProfile(profile.id)
                          }}
                        >
                          Yes, delete
                        </Button>
                        <Button size="xs" variant="outline" onClick={() => setConfirmDelete('')}>
                          Keep profile
                        </Button>
                      </div>
                    ) : (
                      <div className="flex gap-1">
                        <Button size="sm" variant="ghost" onClick={() => editProfile(profile)}>
                          Edit
                        </Button>
                        <Button size="icon-sm" variant="ghost" onClick={() => setConfirmDelete(profile.id)} aria-label={`Delete ${profile.name}`}>
                          <Trash2Icon />
                        </Button>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            )}
            {noteFor('profile')}
            <div className="well space-y-4 p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="font-heading text-sm font-semibold">{profileBase.id ? `Edit ${profileBase.name || 'profile'}` : 'New profile'}</h3>
                {profileBase.id && (
                  <Button size="xs" variant="ghost" onClick={resetProfile}>
                    <PlusIcon data-icon="inline-start" />
                    Start a new profile
                  </Button>
                )}
              </div>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Profile name">
                  <Input value={profileDraft.name} onChange={(event) => setProfileDraft({ ...profileDraft, name: event.target.value })} />
                </Field>
                <Field label="Stop after this many languages" hint="Constellarr keeps looking until this many are found.">
                  <Input
                    value={String(profileDraft.cutoff)}
                    inputMode="numeric"
                    onChange={(event) => setProfileDraft({ ...profileDraft, cutoff: numberValue(event.target.value, 1) })}
                  />
                </Field>
              </div>
              <div className="space-y-1">
                <p className="text-[13px] font-semibold text-foreground/90">Languages</p>
                <div className="divide-y divide-border">
                  {draftLanguages.map((language, index) => (
                    <div key={index} className="flex flex-wrap items-center gap-x-5 gap-y-2.5 py-3">
                      <Input
                        className="min-w-52 flex-1"
                        value={language.code}
                        list={languageListId}
                        placeholder="Choose or type a language"
                        onChange={(event) => setLanguage(index, { code: event.target.value })}
                        aria-label={`Language ${index + 1}`}
                      />
                      <Switch label="Forced" checked={language.forced} onChange={(value) => setLanguage(index, { forced: value })} />
                      <Switch label="Hearing impaired" checked={language.hi} onChange={(value) => setLanguage(index, { hi: value })} />
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setProfileDraft({ ...profileDraft, languages: draftLanguages.filter((_, at) => at !== index) })}
                      >
                        <Trash2Icon data-icon="inline-start" />
                        Remove
                      </Button>
                    </div>
                  ))}
                </div>
                <datalist id={languageListId}>
                  {languageOptions(draftLanguages.map((language) => language.code)).map((option) => (
                    <option key={option.code} value={option.code}>
                      {option.name}
                    </option>
                  ))}
                </datalist>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => setProfileDraft({ ...profileDraft, languages: [...draftLanguages, { code: '', forced: false, hi: false }] })}
                >
                  <PlusIcon data-icon="inline-start" />
                  Add language
                </Button>
              </div>
              <Disclosure title="Advanced options" description="Profile id">
                <Field label="Profile id" hint="Leave blank to generate one. Only needed when another tool refers to this profile by id.">
                  <Input value={profileDraft.id} onChange={(event) => setProfileDraft({ ...profileDraft, id: event.target.value })} />
                </Field>
              </Disclosure>
              <SaveBar
                className="static"
                dirty={profileDirty}
                status={profileDirty ? undefined : profileBase.id ? 'No changes to save.' : 'Name the profile and choose its languages to save it.'}
                saveLabel="Save profile"
                onSave={saveProfile}
                onDiscard={() => setProfileDraft(profileBase)}
              />
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>
              <WandSparklesIcon />
              Automatic subtitles
            </CardTitle>
            <CardDescription>Let Constellarr scan the library and fetch the languages your profiles ask for.</CardDescription>
            <CardAction>
              <Badge variant={config.enabled ? 'success' : 'neutral'}>{config.enabled ? 'On' : 'Off'}</Badge>
            </CardAction>
          </CardHeader>
          <CardContent className="gap-0 divide-y divide-border">
            <Switch
              className="py-3.5 first:pt-0"
              label="Find subtitles automatically"
              description="Constellarr scans the library and searches for the languages your profiles ask for."
              checked={config.enabled}
              onChange={(value) => patch({ enabled: value })}
            />
            <Switch
              className="py-3.5"
              label="Keep searching in the background"
              description="Recurring search without an open browser."
              checked={config.autoSearch}
              onChange={(value) => patch({ autoSearch: value })}
            />
            <Switch
              className="py-3.5"
              label="Download the best result automatically"
              description="Results at or above the score cutoff are downloaded without asking."
              checked={config.autoDownload}
              onChange={(value) => patch({ autoDownload: value })}
            />
            <Field className="pt-4 sm:max-w-sm" label="Default language profile" hint="Used for videos without their own profile.">
              <Select className="w-full" value={config.defaultProfileId} onChange={(event) => patch({ defaultProfileId: event.target.value })}>
                <option value="">First profile</option>
                {profiles.map((profile) => (
                  <option key={profile.id} value={profile.id}>
                    {profile.name}
                  </option>
                ))}
              </Select>
            </Field>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>
              <ServerIcon />
              Subtitle providers
            </CardTitle>
            <CardDescription>Where Constellarr searches for and downloads subtitle files.</CardDescription>
            <CardAction>
              <Badge variant={providerReady ? 'success' : 'warning'}>{providerReady ? 'Connected' : 'Setup needed'}</Badge>
            </CardAction>
          </CardHeader>
          <CardContent className="gap-5">
            {providers.length === 0 ? (
              <EmptyState compact title="No provider yet" description="Add an OpenSubtitles.com API key so Constellarr can search for and download subtitles." />
            ) : (
              <ul className="divide-y divide-border">
                {providers.map((provider, index) => {
                  const status = statuses.find((item) => item.providerId === provider.id)
                  const test = tests.find((item) => item.providerId === provider.id)
                  return (
                    <li key={`${provider.id}-${index}`} className="space-y-4 py-5 first:pt-0 last:pb-0">
                      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
                        <span className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                          {provider.name || provider.id}
                          {status && <Badge variant={status.configured ? 'success' : 'warning'}>{status.configured ? 'Ready' : 'Needs an API key'}</Badge>}
                          {test && <Badge variant={test.ok ? 'success' : 'destructive'}>{test.ok ? 'Reachable' : 'Not reachable'}</Badge>}
                        </span>
                        <div className="flex items-center gap-4">
                          <Switch label="Use this provider" checked={provider.enabled} onChange={(value) => updateProvider(index, { enabled: value })} />
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => patch({ providers: providers.filter((_, at) => at !== index) })}
                            aria-label={`Remove ${provider.name}`}
                          >
                            <Trash2Icon data-icon="inline-start" />
                            Remove
                          </Button>
                        </div>
                      </div>
                      <div className="grid gap-4 sm:grid-cols-2">
                        <Field
                          className="sm:col-span-2"
                          label="API key"
                          hint={provider.apiKeySet ? 'A key is stored; leave blank to keep it.' : 'Required for OpenSubtitles.com.'}
                        >
                          <Input
                            type="password"
                            value={provider.apiKey ?? ''}
                            onChange={(event) => updateProvider(index, { apiKey: event.target.value })}
                            autoComplete="off"
                          />
                        </Field>
                        <Field label="Username" hint="Optional; signing in raises the daily download limit.">
                          <Input value={provider.username} onChange={(event) => updateProvider(index, { username: event.target.value })} />
                        </Field>
                        <Field label="Password" hint={provider.passwordSet ? 'A password is stored; leave blank to keep it.' : ''}>
                          <Input
                            type="password"
                            value={provider.password ?? ''}
                            onChange={(event) => updateProvider(index, { password: event.target.value })}
                            autoComplete="off"
                          />
                        </Field>
                      </div>
                      {status?.lastError && <ActionNote tone="error">{status.lastError}</ActionNote>}
                      {status?.quotaRemaining !== undefined && (
                        <ActionNote>
                          {status.quotaRemaining} downloads remain{status.quotaReset ? ` until ${status.quotaReset}` : ''}
                        </ActionNote>
                      )}
                      {test && !test.ok && <ActionNote tone="error">{test.error}</ActionNote>}
                      {test?.ok && test.message && <ActionNote>{test.message}</ActionNote>}
                      <Disclosure title="Advanced options" description={provider.endpoint}>
                        <div className="grid gap-4 sm:grid-cols-2">
                          <Field
                            label="Provider id"
                            hint={
                              savedProviderIds.includes(provider.id)
                                ? 'Saved providers keep their id so the stored API key stays attached. Add a new provider instead of renaming this one.'
                                : 'Optional until you save: a blank id is generated for you. It identifies this provider in jobs and history.'
                            }
                          >
                            <Input
                              value={provider.id}
                              placeholder="Generated on save"
                              readOnly={savedProviderIds.includes(provider.id)}
                              onChange={(event) => updateProvider(index, { id: event.target.value })}
                            />
                          </Field>
                          <Field label="API endpoint">
                            <Input value={provider.endpoint} onChange={(event) => updateProvider(index, { endpoint: event.target.value })} />
                          </Field>
                        </div>
                      </Disclosure>
                    </li>
                  )
                })}
              </ul>
            )}
            {noteFor('test')}
            <div className="flex flex-wrap items-center gap-2">
              <Button size="sm" variant="outline" onClick={() => patch({ providers: [...providers, emptyProvider()] })} disabled={providers.length >= 8}>
                <PlusIcon data-icon="inline-start" />
                Add provider
              </Button>
              <Button size="sm" variant="outline" onClick={testProviders} disabled={testing}>
                {testing ? <Spinner className="text-current" /> : <ZapIcon data-icon="inline-start" />}
                Test providers
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>
              <SlidersHorizontalIcon />
              Advanced helpers
            </CardTitle>
            <CardDescription>Scheduling, the bundled synchronization tools, and AI translation limits.</CardDescription>
          </CardHeader>
          <CardContent className="gap-3">
            <Disclosure title="Search schedule and scoring" description={`Scans the library every ${config.scanMinutes} min`}>
              <div className="grid gap-4 sm:grid-cols-2">
                <NumberField label="Scan the library every (minutes)" value={config.scanMinutes} onChange={(scanMinutes) => patch({ scanMinutes })} />
                <NumberField label="Search again every (hours)" value={config.searchIntervalHours} onChange={(searchIntervalHours) => patch({ searchIntervalHours })} />
                <NumberField label="Wait before retrying (minutes)" value={config.retryMinutes} onChange={(retryMinutes) => patch({ retryMinutes })} />
                <NumberField
                  label="Auto-download score cutoff"
                  hint="Scores combine language, variant, format, popularity, and rating."
                  value={config.cutoffScore}
                  onChange={(cutoffScore) => patch({ cutoffScore })}
                />
                <NumberField
                  label="Give up on a provider after (seconds)"
                  value={config.providerTimeoutSeconds}
                  onChange={(providerTimeoutSeconds) => patch({ providerTimeoutSeconds })}
                />
              </div>
            </Disclosure>

            <Disclosure title="Synchronization helper" description="Bundled ffmpeg and ffsubsync">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="ffsubsync path" hint="Leave blank to use ffsubsync from PATH.">
                  <Input value={config.sync.helperPath} onChange={(event) => patchSync({ helperPath: event.target.value })} />
                </Field>
                <Field label="ffmpeg directory" hint="Optional; used for embedded track extraction and audio references.">
                  <Input value={config.sync.ffmpegPath} onChange={(event) => patchSync({ ffmpegPath: event.target.value })} />
                </Field>
                <NumberField label="Stop the helper after (seconds)" value={config.sync.timeoutSeconds} onChange={(timeoutSeconds) => patchSync({ timeoutSeconds })} />
                <NumberField label="Largest offset to try (seconds)" decimal value={config.sync.maxOffsetSeconds} onChange={(maxOffsetSeconds) => patchSync({ maxOffsetSeconds })} />
                <NumberField
                  label="Minimum alignment score"
                  hint="Passed with --skip-sync-on-low-quality."
                  decimal
                  value={config.sync.minScore}
                  onChange={(minScore) => patchSync({ minScore })}
                />
                <NumberField
                  label="Quality check offset (seconds)"
                  decimal
                  value={config.sync.qualityMaxOffsetSeconds}
                  onChange={(qualityMaxOffsetSeconds) => patchSync({ qualityMaxOffsetSeconds })}
                />
                <NumberField
                  label="Allowed frame rate difference"
                  decimal
                  value={config.sync.maxFramerateDeviation}
                  onChange={(maxFramerateDeviation) => patchSync({ maxFramerateDeviation })}
                />
                <Field label="Voice detection method">
                  <Select className="w-full" value={config.sync.vad} onChange={(event) => patchSync({ vad: event.target.value })}>
                    <option value="">Default (webrtc)</option>
                    <option value="webrtc">webrtc</option>
                    <option value="auditok">auditok</option>
                    <option value="silero">silero</option>
                    <option value="fused">fused</option>
                  </Select>
                </Field>
                <NumberField
                  label="Audio sample length (seconds)"
                  hint="Bounds ffmpeg extraction when a specific audio track is chosen."
                  value={config.sync.audioReferenceSeconds}
                  onChange={(audioReferenceSeconds) => patchSync({ audioReferenceSeconds })}
                />
                <NumberField
                  label="Highest embedded track number"
                  value={config.sync.maxEmbeddedStreamIndex}
                  onChange={(maxEmbeddedStreamIndex) => patchSync({ maxEmbeddedStreamIndex })}
                />
              </div>
            </Disclosure>

            <Disclosure title="AI translation" description={sharedAI?.model || 'Not configured'}>
              <div className="space-y-5">
                <div className="well space-y-1.5 p-3.5">
                  <div className="flex flex-wrap items-center gap-2 text-sm">
                    <span className="font-semibold">Translation provider</span>
                    <Badge variant={sharedAI?.model ? 'success' : 'warning'}>{sharedAI?.model ? 'Ready' : 'Not configured'}</Badge>
                    {sharedAI?.model && <span className="text-xs text-muted-foreground">{sharedAI.model}</span>}
                    {sharedAI?.apiKeyConfigured && <Badge variant="outline">API key stored</Badge>}
                  </div>
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    Subtitle translation uses the same OpenAI-compatible service as recommendations. Configure the base URL, key, and
                    model once in{' '}
                    <a className="text-foreground underline underline-offset-2" href="#connections">
                      Connections
                    </a>
                    .
                  </p>
                  {sharedAI?.baseURL && <p className="font-mono text-xs break-all text-faint-foreground">{sharedAI.baseURL}</p>}
                  {sharedAIError && <ActionNote tone="warning">{sharedAIError}</ActionNote>}
                </div>
                <Switch
                  label="Allow subtitle translation"
                  description="Cue timing, language, and formatting are checked before anything is saved."
                  checked={config.ai.enabled}
                  onChange={(enabled) => patchAI({ enabled })}
                />
                <div className="grid gap-4 sm:grid-cols-2">
                  <NumberField label="Request timeout (seconds)" value={config.ai.timeoutSeconds} onChange={(timeoutSeconds) => patchAI({ timeoutSeconds })} />
                  <NumberField label="Max tokens per request" value={config.ai.maxTokens} onChange={(maxTokens) => patchAI({ maxTokens })} />
                  <NumberField label="Max requests per translation" value={config.ai.maxRequests} onChange={(maxRequests) => patchAI({ maxRequests })} />
                  <NumberField
                    label="Max total tokens"
                    hint="A translation stops when the budget is used up."
                    value={config.ai.maxTotalTokens}
                    onChange={(maxTotalTokens) => patchAI({ maxTotalTokens })}
                  />
                  <NumberField label="Characters per chunk" value={config.ai.maxCharacters} onChange={(maxCharacters) => patchAI({ maxCharacters })} />
                  <NumberField label="Temperature" decimal value={config.ai.temperature} onChange={(temperature) => patchAI({ temperature })} />
                </div>
              </div>
            </Disclosure>
          </CardContent>
        </Card>
      </fieldset>

      {canWrite && (
        <>
          {feedback?.scope === 'config' && feedback.tone === 'error' && <Callout tone="danger">{feedback.message}</Callout>}
          <SaveBar
            dirty={dirty}
            saving={saving}
            saveLabel="Save settings"
            status={!dirty && feedback?.scope === 'config' && feedback.tone === 'success' ? feedback.message : undefined}
            onSave={save}
            onDiscard={() => load().catch((cause) => setError(errorMessage(cause)))}
          />
        </>
      )}
    </div>
  )
}
