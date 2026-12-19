import { useState, type ComponentProps, type FormEvent } from 'react'
import { ArrowDownIcon, ArrowUpIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { cn } from 'cn'
import { useAuth } from '@/lib/auth-context'
import { Button } from '@/components/ui/button'
import { CheckboxInput, Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { NumberInput } from '@/components/ui/number-input'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { languageName, languageOptions } from '@/components/subtitles-ui'
import { errorMessage } from '@/lib/api'
import { useLive } from '@/lib/discovery-api'
import { noSubtitles, subtitlesApi, type SubtitleConfig, type SubtitleHearing, type SubtitleProfile } from '@/lib/subtitles-api'

const hearingOptions: Record<SubtitleHearing, string> = { any: 'Any HI', prefer: 'Prefer HI', avoid: 'Avoid HI', require: 'Require HI' }
const hearingSummary: Record<SubtitleHearing, string | false> = { any: false, prefer: 'prefers HI', avoid: 'avoids HI', require: 'HI only' }

export function SubtitleProfileSelect({ value, profiles, onChange, className, ...props }: { value: string; profiles: Pick<SubtitleProfile, 'id' | 'name'>[]; onChange: (value: string) => void } & Pick<ComponentProps<'select'>, 'id' | 'aria-label' | 'className' | 'disabled'>) {
  const known = !value || value === noSubtitles || profiles.some((profile) => profile.id === value)
  return (
    <Select {...props} className={cn('w-full', className)} value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="">Default languages</option>
      {!known && <option value={value}>Current profile</option>}
      {profiles.map((profile) => (
        <option key={profile.id} value={profile.id}>{profile.name}</option>
      ))}
      <option value={noSubtitles}>No subtitles</option>
    </Select>
  )
}

function blankProfile(): SubtitleProfile {
  return { id: '', name: '', languages: [{ code: 'en', forced: false, hearingImpaired: 'any' }], cutoff: 1, skipAudioLanguages: true }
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
      title={profile.id ? 'Edit subtitle languages' : 'New subtitle languages'}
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
              description="Movies and series that use these languages must be moved to others first."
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
                    <option key={option.code} value={option.code} disabled={languages.some((item, at) => at !== index && item.code === option.code)}>
                      {option.name}
                    </option>
                  ))}
                </Select>
                <div className="flex w-full flex-wrap items-center gap-3 pl-8">
                  <label className="flex cursor-pointer items-center gap-2 text-[13px]" title="Also look for forced subtitles that only translate foreign dialogue">
                    <CheckboxInput checked={language.forced} onChange={(event) => setLanguage(index, { forced: event.target.checked })} />
                    Forced
                  </label>
                  <Select
                    aria-label={`Hearing-impaired subtitles for ${languageName(language.code)}`}
                    title="HI means hearing-impaired subtitles. Prefer ranks them higher. Avoid and Require filter the results."
                    value={language.hearingImpaired}
                    onChange={(event) => setLanguage(index, { hearingImpaired: event.target.value as SubtitleHearing })}
                    className="h-8 w-32 text-[13px] pointer-coarse:h-11"
                  >
                    {Object.entries(hearingOptions).map(([value, label]) => (
                      <option key={value} value={value}>
                        {label}
                      </option>
                    ))}
                  </Select>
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
            onClick={() => setDraft({ ...draft, languages: [...languages, { code: languageOptions().find((option) => !languages.some((item) => item.code === option.code))?.code ?? 'en', forced: false, hearingImpaired: 'any' }] })}
          >
            <PlusIcon data-icon="inline-start" />
            Add language
          </Button>
        </fieldset>
        <Switch
          label="Skip a language the audio is already in"
          description="Skip full subtitles when an audio track matches the language. Keep searching for requested forced subtitles."
          checked={draft.skipAudioLanguages}
          onChange={(skipAudioLanguages) => setDraft({ ...draft, skipAudioLanguages })}
        />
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

// Subtitle language profiles and how they are fetched, shared by the Movies and TV Profiles tabs; every change saves at once.
export function SubtitleLanguages({ className }: { className?: string }) {
  const { can } = useAuth()
  const canWrite = can('settings.write')
  const profiles = useLive('subtitle-language-profiles', subtitlesApi.profiles)
  const config = useLive('subtitle-language-config', subtitlesApi.config)
  const [saving, setSaving] = useState(false)
  const [score, setScore] = useState<number | null | undefined>(undefined)
  const [upgradeDays, setUpgradeDays] = useState<number | null | undefined>(undefined)
  const [dialog, setDialog] = useState<{ profile: SubtitleProfile; open: boolean; key: number } | null>(null)

  const persist = async (update: Partial<SubtitleConfig>, message: string) => {
    if (!config.data) return
    setSaving(true)
    try {
      const saved = await subtitlesApi.updateConfig((fresh) => ({ ...fresh, ...update }))
      config.update(() => saved)
      toast(message, { tone: 'success' })
    } catch (cause) {
      toast(`Could not save. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setSaving(false)
    }
  }

  const list = profiles.data ?? []
  const settings = config.data
  const defaultId = list.find((profile) => profile.id === settings?.defaultProfileId)?.id ?? list[0]?.id ?? ''
  const automatic = Boolean(settings?.enabled && settings.autoSearch && settings.autoDownload)
  const scoreValue = score === undefined ? (settings?.cutoffScore ?? null) : score
  const upgradeValue = upgradeDays === undefined ? (settings?.upgradeDays ?? null) : upgradeDays

  return (
    <section aria-labelledby="subtitle-languages-title" className={cn('grid min-w-0 items-start gap-x-10 gap-y-6 border-t border-border pt-8 lg:grid-cols-[15rem_minmax(0,1fr)]', className)}>
      <div>
        <h2 id="subtitle-languages-title" className="text-[17px] font-semibold tracking-[-0.015em]">Subtitle languages</h2>
        <p className="mt-1 text-[13px] leading-relaxed text-muted-foreground">Each movie and series picks one in its settings. Episodes follow their series.</p>
      </div>
      {profiles.error || config.error ? (
        <ErrorNote
          onRetry={() => {
            profiles.reload()
            config.reload()
          }}
        >{profiles.error || config.error}</ErrorNote>
      ) : !profiles.data || !settings ? (
        <div role="status" aria-label="Loading subtitle languages" className="space-y-4">
          <Skeleton className="h-28 rounded-xl" />
          <Skeleton className="h-20 rounded-xl" />
        </div>
      ) : (
        <fieldset disabled={!canWrite || saving} className="m-0 min-w-0 space-y-5 border-0 p-0">
          {list.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">No subtitle languages yet.</p>
          ) : (
            <List>
              {list.map((profile) => (
                <ListRow
                  key={profile.id}
                  title={profile.name}
                  subtitle={`${profile.languages.map((item) => [languageName(item.code), item.forced && 'forced', hearingSummary[item.hearingImpaired]].filter(Boolean).join(' + ')).join(', ')}${profile.skipAudioLanguages ? ' · skips audio language' : ''} · stops after ${profile.cutoff}`}
                  trailing={profile.id === defaultId ? <span className="text-faint-foreground">Default</span> : undefined}
                  chevron={canWrite}
                  onClick={canWrite ? () => setDialog({ profile, open: true, key: Date.now() }) : undefined}
                />
              ))}
            </List>
          )}
          {canWrite && (
            <Button variant="ghost" size="sm" onClick={() => setDialog({ profile: blankProfile(), open: true, key: Date.now() })}>
              <PlusIcon data-icon="inline-start" />
              New subtitle languages
            </Button>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Default profile" htmlFor="subtitle-default-profile" hint="For titles set to Default languages.">
              <Select id="subtitle-default-profile" className="w-full" value={defaultId} onChange={(event) => void persist({ defaultProfileId: event.target.value }, 'Default subtitle languages updated')}>
                {list.map((profile) => (
                  <option key={profile.id} value={profile.id}>
                    {profile.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label="Minimum match score" htmlFor="subtitle-cutoff-score" hint="Out of 100. Automatic downloads also need a file hash match, or an IMDb match that agrees with the video's release." error={scoreValue === null ? 'Enter a number.' : undefined}>
              <NumberInput
                id="subtitle-cutoff-score"
                value={scoreValue}
                min={1}
                max={100}
                onChange={setScore}
                onBlur={() => {
                  if (score === undefined || score === null || score < 1 || score > 100 || score === settings.cutoffScore) return
                  void persist({ cutoffScore: score }, 'Minimum match score updated').then(() => setScore(undefined))
                }}
                onKeyDown={(event) => event.key === 'Enter' && event.currentTarget.blur()}
              />
            </Field>
            <Field label="Look for better subtitles for" htmlFor="subtitle-upgrade-days" hint="Days to check for a closer match after a provider download, including one picked in Find. Set to 0 to turn off upgrades." error={upgradeValue === null ? 'Enter a number of days.' : undefined}>
              <NumberInput
                id="subtitle-upgrade-days"
                value={upgradeValue}
                min={0}
                max={30}
                onChange={setUpgradeDays}
                onBlur={() => {
                  if (upgradeDays === undefined || upgradeDays === null || upgradeDays < 0 || upgradeDays > 30 || upgradeDays === settings.upgradeDays) return
                  void persist({ upgradeDays }, upgradeDays ? `Looking for better subtitles for ${upgradeDays} days` : 'No longer looking for better subtitles').then(() => setUpgradeDays(undefined))
                }}
                onKeyDown={(event) => event.key === 'Enter' && event.currentTarget.blur()}
              />
            </Field>
          </div>
          <Switch
            label="Download subtitles automatically"
            description="Search in the background and save the best match for each wanted language."
            checked={automatic}
            onChange={(on) => void persist(on ? { enabled: true, autoSearch: true, autoDownload: true } : { autoSearch: false }, on ? 'Subtitles download automatically' : 'Automatic subtitle downloads off')}
          />
          <Switch
            label="Sync timing automatically"
            description="Align downloads that did not match the file's hash to its audio. Forced subtitles keep their timing."
            checked={settings.autoSync}
            onChange={(autoSync) => void persist({ autoSync }, autoSync ? 'Subtitle timing syncs automatically' : 'Automatic subtitle timing off')}
          />
          <Switch
            label="Count subtitles inside the video file"
            description="An embedded track in a wanted language counts like a subtitle file."
            checked={settings.embeddedSubtitles}
            onChange={(embeddedSubtitles) => void persist({ embeddedSubtitles }, embeddedSubtitles ? 'Embedded subtitles count' : 'Embedded subtitles no longer count')}
          />
        </fieldset>
      )}
      {dialog && (
        <ProfileDialog
          key={dialog.key}
          profile={dialog.profile}
          open={dialog.open}
          onClose={() => setDialog({ ...dialog, open: false })}
          onSaved={profiles.reload}
        />
      )}
    </section>
  )
}
