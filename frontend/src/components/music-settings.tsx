import { useState } from 'react'
import { ChevronDownIcon, ChevronUpIcon, PlusIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { musicApi, type Album, type Artist, type MusicConfig, type QualityProfile } from '@/lib/music-api'
import { plural, useReturnFocus } from '@/components/music-shared'
import { BusyButton, MusicConfirm } from '@/components/music-ui'

const knownFormats = ['flac', 'alac', 'wav', 'aiff', 'ape', 'dsd', 'wavpack', 'opus', 'vorbis', 'aac', 'mp3', 'wma']
const limits = { pollMinutes: [1, 1440], searchHours: [1, 8760] } as const

type Automation = { pollMinutes: number | null; searchHours: number | null; retryFailed: boolean }
const automationOf = (config: MusicConfig): Automation => ({ pollMinutes: config.pollMinutes, searchHours: config.searchHours, retryFailed: config.retryFailed })

const cutoffLabel = (cutoff: string) => (cutoff === 'lossless' ? 'any lossless format' : cutoff.toUpperCase())

function summary(profile: QualityProfile) {
  return [
    profile.formats.length ? profile.formats.map((format) => format.toUpperCase()).join(', ') : 'Any format',
    profile.losslessOnly && 'lossless only',
    profile.minBitrateKbps > 0 && `${profile.minBitrateKbps} kbps or better`,
    profile.upgrade && profile.cutoff && profile.cutoff !== 'any' && `upgrades to ${cutoffLabel(profile.cutoff)}`,
  ]
    .filter(Boolean)
    .join(' · ')
}

// Music's own behaviour: how often automation runs and which releases each quality profile accepts.
export function MusicSettingsPanel({ config, albums, artists, canWrite, onSaved }: { config: MusicConfig; albums: Album[]; artists: Artist[]; canWrite: boolean; onSaved: (config: MusicConfig) => void }) {
  const [draft, setDraft] = useState(() => automationOf(config))
  const [base, setBase] = useState(config)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState<QualityProfile | 'new' | null>(null)
  const dirty = JSON.stringify(draft) !== JSON.stringify(automationOf(config))
  // Adopt refreshed settings unless the form holds unsaved edits.
  if (base !== config) {
    setBase(config)
    if (!dirty) setDraft(automationOf(config))
  }
  const invalid = (Object.keys(limits) as (keyof typeof limits)[]).filter((key) => {
    const value = draft[key]
    return value === null || !Number.isInteger(value) || value < limits[key][0] || value > limits[key][1]
  })

  const save = async () => {
    setSaving(true)
    setError('')
    try {
      const next = await musicApi.updateConfig(() => draft as Partial<MusicConfig>)
      setDraft(automationOf(next))
      onSaved(next)
      toast('Automation settings saved', { tone: 'success' })
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  const usage = (id: string) =>
    [plural(artists.filter((artist) => artist.profileId === id).length, 'artist'), plural(albums.filter((album) => album.profileId === id).length, 'album')].filter((part) => !part.startsWith('0 ')).join(' and ')

  return (
    <div>
      <form
        onSubmit={(event) => {
          event.preventDefault()
          if (dirty && !invalid.length) void save()
        }}
      >
        <SettingsSection title="Automation" description="Monitored albums are found and downloaded on this schedule.">
          <div className="grid gap-5 sm:grid-cols-2">
            <Field label="Check indexer feeds every" error={invalid.includes('pollMinutes') ? 'Enter 1 to 1,440 minutes.' : undefined}>
              <NumberInput value={draft.pollMinutes} min={1} max={1440} suffix="min" disabled={!canWrite} onChange={(pollMinutes) => setDraft({ ...draft, pollMinutes })} />
            </Field>
            <Field label="Search wanted albums every" error={invalid.includes('searchHours') ? 'Enter 1 to 8,760 hours.' : undefined}>
              <NumberInput value={draft.searchHours} min={1} max={8760} suffix="hours" disabled={!canWrite} onChange={(searchHours) => setDraft({ ...draft, searchHours })} />
            </Field>
          </div>
          <Switch label="Retry failed downloads" description="Try the next best release when a download or import fails." checked={draft.retryFailed} disabled={!canWrite} onChange={(retryFailed) => setDraft({ ...draft, retryFailed })} />
          {canWrite && (
            <SaveBar
              dirty={dirty}
              saving={saving}
              disabled={invalid.length > 0}
              status={error ? <span className="text-destructive">{error}</span> : undefined}
              onDiscard={() => {
                setDraft(automationOf(config))
                setError('')
              }}
            />
          )}
        </SettingsSection>
      </form>

      <SettingsSection
        title="Quality profiles"
        description="Which formats to download, in order of preference, and when to stop upgrading."
      >
        <List>
          {config.qualityProfiles.map((profile) => (
            <ListRow
              key={profile.id}
              title={profile.name}
              subtitle={summary(profile)}
              trailing={profile.id === config.defaultProfileId ? <span className="text-xs">Default</span> : undefined}
              onClick={canWrite ? () => setEditing(profile) : undefined}
              chevron={canWrite}
            />
          ))}
        </List>
        {canWrite && (
          <Button size="sm" variant="outline" onClick={() => setEditing('new')}>
            <PlusIcon data-icon="inline-start" />
            Add profile
          </Button>
        )}
      </SettingsSection>

      {editing && (
        <ProfileDialog
          key={editing === 'new' ? 'new' : editing.id}
          profile={editing === 'new' ? null : editing}
          config={config}
          usage={editing === 'new' ? '' : usage(editing.id)}
          onClose={() => setEditing(null)}
          onSaved={onSaved}
        />
      )}
    </div>
  )
}

function newProfileId(name: string, taken: QualityProfile[]) {
  const slug = name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 40) || 'profile'
  let id = slug
  for (let n = 2; taken.some((profile) => profile.id === id); n++) id = `${slug}-${n}`
  return id
}

function ProfileDialog({ profile, config, usage, onClose, onSaved }: { profile: QualityProfile | null; config: MusicConfig; usage: string; onClose: () => void; onSaved: (config: MusicConfig) => void }) {
  const [draft, setDraft] = useState<QualityProfile>(
    profile ?? { id: '', name: '', formats: ['flac', 'alac', 'mp3'], losslessOnly: false, minBitrateKbps: 0, minMB: 0, maxMB: 0, cutoff: 'flac', upgrade: true },
  )
  const wasDefault = profile !== null && profile.id === config.defaultProfileId
  const [isDefault, setIsDefault] = useState(wasDefault)
  const [bitrate, setBitrate] = useState<number | null>(draft.minBitrateKbps || null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [deleting, setDeleting] = useState(false)
  useReturnFocus()
  const set = (patch: Partial<QualityProfile>) => setDraft((current) => ({ ...current, ...patch }))
  const name = draft.name.trim()
  const nameTaken = config.qualityProfiles.some((other) => other.id !== draft.id && other.name.trim().toLowerCase() === name.toLowerCase())
  const move = (index: number, by: number) => {
    const formats = [...draft.formats]
    ;[formats[index], formats[index + by]] = [formats[index + by], formats[index]]
    set({ formats })
  }
  const cutoffs = [...draft.formats, ...(draft.formats.some((format) => ['flac', 'alac', 'wav', 'aiff', 'ape', 'dsd', 'wavpack'].includes(format)) ? ['lossless'] : [])]

  const save = async () => {
    setSaving(true)
    setError('')
    try {
      const next = await musicApi.updateConfig((current) => {
        const saved = { ...draft, name, minBitrateKbps: bitrate ?? 0, id: draft.id || newProfileId(name, current.qualityProfiles) }
        return {
          qualityProfiles: profile ? current.qualityProfiles.map((item) => (item.id === saved.id ? saved : item)) : [...current.qualityProfiles, saved],
          defaultProfileId: isDefault ? saved.id : current.defaultProfileId,
        }
      })
      onSaved(next)
      toast(profile ? `Saved ${name}` : `Added ${name}`, { tone: 'success' })
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
      setSaving(false)
    }
  }

  const deleteBlocker = wasDefault ? 'Default profile' : usage && `Used by ${usage}`

  return (
    <DialogShell
      open
      onClose={() => !saving && onClose()}
      title={profile ? profile.name : 'New quality profile'}
      footer={
        <>
          {profile &&
            (deleteBlocker ? (
              <span className="mr-auto text-xs text-faint-foreground">{deleteBlocker}</span>
            ) : (
              <Button variant="ghost" className="mr-auto text-destructive hover:text-destructive" disabled={saving} onClick={() => setDeleting(true)}>
                Remove
              </Button>
            ))}
          <Button variant="ghost" disabled={saving} onClick={onClose}>
            Cancel
          </Button>
          <BusyButton type="submit" form="music-profile" busy={saving} disabled={!name || nameTaken}>
            {profile ? 'Save' : 'Add profile'}
          </BusyButton>
        </>
      }
    >
      <form
        id="music-profile"
        className="flex flex-col gap-6"
        onSubmit={(event) => {
          event.preventDefault()
          if (name && !nameTaken) void save()
        }}
      >
        <Field label="Name" error={nameTaken ? 'Another profile already has this name.' : undefined}>
          <Input autoFocus={!profile} value={draft.name} placeholder="Lossless" onChange={(event) => set({ name: event.target.value })} />
        </Field>

        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1.5 text-[13px] font-medium text-foreground/90">Formats, best first</legend>
          {draft.formats.length > 0 && (
            <ol className="divide-y divide-border overflow-hidden rounded-lg border border-border">
              {draft.formats.map((format, index) => (
                <li key={format} className="flex h-11 items-center gap-1 pr-1.5 pl-3.5">
                  <span className="figures w-5 text-xs text-faint-foreground">{index + 1}</span>
                  <span className="flex-1 text-[13.5px] font-medium">{format.toUpperCase()}</span>
                  <Button type="button" variant="ghost" size="icon-sm" aria-label={`Move ${format.toUpperCase()} up`} disabled={index === 0} onClick={() => move(index, -1)}>
                    <ChevronUpIcon />
                  </Button>
                  <Button type="button" variant="ghost" size="icon-sm" aria-label={`Move ${format.toUpperCase()} down`} disabled={index === draft.formats.length - 1} onClick={() => move(index, 1)}>
                    <ChevronDownIcon />
                  </Button>
                  <Button type="button" variant="ghost" size="icon-sm" aria-label={`Remove ${format.toUpperCase()}`} onClick={() => set({ formats: draft.formats.filter((item) => item !== format), cutoff: draft.cutoff === format ? '' : draft.cutoff })}>
                    <XIcon />
                  </Button>
                </li>
              ))}
            </ol>
          )}
          <Select aria-label="Add a format" className="w-full sm:w-56" value="" onChange={(event) => set({ formats: [...draft.formats, event.target.value] })}>
            <option value="">{draft.formats.length ? 'Add a format…' : 'Any format · add one to limit'}</option>
            {knownFormats
              .filter((format) => !draft.formats.includes(format))
              .map((format) => (
                <option key={format} value={format}>{format.toUpperCase()}</option>
              ))}
          </Select>
        </fieldset>

        <div className="grid gap-5 sm:grid-cols-3">
          <Field label="Minimum bitrate">
            <NumberInput value={bitrate} min={0} max={1536} suffix="kbps" placeholder="Any" onChange={setBitrate} />
          </Field>
          <Field label="Smallest album">
            <NumberInput value={draft.minMB || null} min={0} suffix="MB" placeholder="No limit" onChange={(value) => set({ minMB: value ?? 0 })} />
          </Field>
          <Field label="Largest album">
            <NumberInput value={draft.maxMB || null} min={0} suffix="MB" placeholder="No limit" onChange={(value) => set({ maxMB: value ?? 0 })} />
          </Field>
        </div>

        <div className="flex flex-col gap-4 border-t border-border pt-5">
          <Switch label="Lossless only" description="Reject lossy releases even if their format is listed." checked={draft.losslessOnly} onChange={(losslessOnly) => set({ losslessOnly })} />
          <Switch
            label="Upgrade existing albums"
            description="Replace downloaded albums when a better release appears."
            checked={draft.upgrade}
            onChange={(upgrade) => set({ upgrade, cutoff: upgrade && !cutoffs.includes(draft.cutoff) ? (cutoffs[0] ?? '') : draft.cutoff })}
          />
          {draft.upgrade && cutoffs.length > 0 && (
            <Field label="Stop upgrading at" className="sm:max-w-56">
              <Select value={cutoffs.includes(draft.cutoff) ? draft.cutoff : ''} onChange={(event) => set({ cutoff: event.target.value })}>
                {!cutoffs.includes(draft.cutoff) && <option value="">Choose a format</option>}
                {cutoffs.map((cutoff) => (
                  <option key={cutoff} value={cutoff}>{cutoff === 'lossless' ? 'Any lossless format' : cutoff.toUpperCase()}</option>
                ))}
              </Select>
            </Field>
          )}
          {wasDefault ? (
            <p className="text-[13px] text-muted-foreground">The default profile for new artists and albums. Make another profile the default to change this.</p>
          ) : (
            <Switch label="Default profile" description="Used for new artists and albums." checked={isDefault} onChange={setIsDefault} />
          )}
        </div>
        {error && <p role="alert" className="text-[13px] text-destructive">{error}</p>}
      </form>

      {deleting && profile && (
        <MusicConfirm
          title={`Remove ${profile.name}?`}
          description="Albums can no longer be assigned this profile."
          confirmLabel="Remove profile"
          onClose={() => setDeleting(false)}
          onConfirm={async () => {
            const next = await musicApi.updateConfig((current) => ({ qualityProfiles: current.qualityProfiles.filter((item) => item.id !== profile.id) }))
            onSaved(next)
            toast(`Removed ${profile.name}`)
            onClose()
          }}
        />
      )}
    </DialogShell>
  )
}

// Connections and Storage now own the shared music fields; this export stays so existing callers keep compiling.
export const MusicSettings: (props: { section?: 'all' | 'connections' | 'storage' }) => null = () => null
