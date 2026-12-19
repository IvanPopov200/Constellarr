import { useState } from 'react'
import { PlusIcon, SearchIcon } from 'lucide-react'
import { readStored, writeStored } from '@/components/movies-model'
import { ProfileSelect, RootSelect } from '@/components/movies-shared'
import { SubtitleProfileSelect } from '@/components/subtitle-languages'
import { noSubtitles, subtitleProfileName } from '@/lib/subtitles-api'
import { libraryHref } from '@/components/requests-media'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Select } from '@/components/ui/select'
import { discoveryApi, seasonsLabel, useLive } from '@/lib/discovery-api'

export type AddKind = 'movie' | 'tv'
export type AddMode = 'add' | 'search' | 'pick'

const monitorChoices = {
  movie: [
    { value: 'monitored', label: 'Monitored', hint: 'Listed in Wanted. Add waits for you to choose a release; Add and search downloads the best one now and keeps it up to date.' },
    { value: 'off', label: 'Not monitored', hint: 'Not listed in Wanted, and nothing downloads until you choose a release.' },
  ],
  tv: [
    { value: 'all', label: 'All episodes', hint: 'Every episode is wanted and downloads automatically as releases appear.' },
    { value: 'future', label: 'Future episodes', hint: 'Only episodes that have not aired yet are wanted and download automatically.' },
    { value: 'none', label: 'No episodes', hint: 'Nothing downloads until you choose a release.' },
  ],
}

type Stored = { monitor: string; profileId: string; subtitleProfileId: string; rootId: string }

// The monitor, profiles, and folder an adder last chose for a kind of title, shared by Explore and the Requests page.
// options is what Add sends; summary shows the choices with a Change link that opens editor, which the caller renders once.
// Callers that cannot add pass enabled false, so the add options are not fetched.
export function useAddChoices(kind: AddKind, enabled = true) {
  const storageKey = `constellarr.explore.add.${kind}`
  const [stored, setStored] = useState<Stored>(() => readStored(storageKey, { monitor: monitorChoices[kind][0].value, profileId: '', subtitleProfileId: '', rootId: '' }))
  const [choosing, setChoosing] = useState(false)
  const settings = useLive(`add-options-${enabled}`, (signal) => (enabled ? discoveryApi.addOptions(signal).catch(() => null) : Promise.resolve(null)))
  const profiles = settings.data?.profiles ?? []
  const roots = (kind === 'movie' ? settings.data?.movieRoots : settings.data?.tvRoots) ?? []
  // Stale choices from another session fall back to the server defaults instead of failing the add.
  const profileId = profiles.some((profile) => profile.id === stored.profileId) ? stored.profileId : ''
  const subtitleProfiles = settings.data?.subtitleProfiles ?? []
  const subtitleProfileId = stored.subtitleProfileId === noSubtitles || subtitleProfiles.some((profile) => profile.id === stored.subtitleProfileId) ? stored.subtitleProfileId : ''
  const rootId = roots.some((root) => root.id === stored.rootId) ? stored.rootId : ''
  const choice = monitorChoices[kind].find((item) => item.value === stored.monitor) ?? monitorChoices[kind][0]
  const monitored = choice.value !== 'off' && choice.value !== 'none'
  const change = (patch: Partial<Stored>) => {
    const next = { ...stored, ...patch }
    setStored(next)
    writeStored(storageKey, next)
  }
  const id = `add-${kind}`

  const summaryAs = (scope: string) => (
    <>
      <span className="min-w-0 [overflow-wrap:anywhere]">
        {[
          scope,
          profiles.find((profile) => profile.id === profileId)?.name ?? 'Default profile',
          subtitleProfileId && subtitleProfileName(subtitleProfileId, subtitleProfiles),
          roots.find((root) => root.id === rootId)?.path ?? 'Default folder',
        ].filter(Boolean).join(' · ')}
      </span>
      <Button variant="link" size="xs" className="h-auto px-0 text-foreground" onClick={() => setChoosing(true)}>
        Change<span className="sr-only"> {kind === 'movie' ? 'movie' : 'series'} add options</span>
      </Button>
    </>
  )
  const editor = (
    <DialogShell
      open={choosing}
      onClose={() => setChoosing(false)}
      title={kind === 'movie' ? 'Movie add options' : 'Series add options'}
      description={`Used by Add, Add and search, and Interactive search, and remembered for the next title.${kind === 'tv' ? ' A season request always adds every episode of its seasons.' : ''}`}
      size="sm"
      footer={<Button onClick={() => setChoosing(false)}>Done</Button>}
    >
      <div className="flex flex-col gap-4">
        <Field label="Monitor" htmlFor={`${id}-monitor`} hint={choice.hint}>
          <Select id={`${id}-monitor`} className="w-full" value={choice.value} onChange={(event) => change({ monitor: event.target.value })}>
            {monitorChoices[kind].map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}
          </Select>
        </Field>
        {settings.data && (
          <>
            <Field label="Quality profile" htmlFor={`${id}-profile`}>
              <ProfileSelect id={`${id}-profile`} value={profileId} profiles={profiles} onChange={(value) => change({ profileId: value })} />
            </Field>
            <Field label="Subtitles" htmlFor={`${id}-subtitles`}>
              <SubtitleProfileSelect id={`${id}-subtitles`} value={subtitleProfileId} profiles={subtitleProfiles} onChange={(value) => change({ subtitleProfileId: value })} />
            </Field>
            <Field label="Root folder" htmlFor={`${id}-root`}>
              <RootSelect id={`${id}-root`} value={rootId} roots={roots} onChange={(value) => change({ rootId: value })} />
            </Field>
          </>
        )}
      </div>
    </DialogShell>
  )

  return {
    choice: choice.value,
    monitored,
    options: { monitored, monitorMode: kind === 'tv' ? choice.value : undefined, profileId, subtitleProfileId, rootId },
    summary: summaryAs(choice.label),
    summaryAs,
    editor,
  }
}

export type AddChoices = ReturnType<typeof useAddChoices>

// A season request is added as every episode of its seasons, so only the profile and folder choices apply to it.
export function seasonChoices(choices: AddChoices, seasons: number[]): AddChoices {
  return { ...choices, choice: 'all', monitored: true, options: { ...choices.options, monitored: true, monitorMode: undefined }, summary: choices.summaryAs(`${seasonsLabel(seasons)}, every episode`) }
}

// Add and search, Add, and Interactive search, in that order; busy names the mode that is running.
export function addButtons(busy: string, monitored: boolean, onRun: (mode: AddMode) => void, size?: 'sm') {
  return (
    <>
      <Button size={size} busy={busy === 'search'} disabled={busy !== '' || !monitored} onClick={() => onRun('search')}>
        <PlusIcon data-icon="inline-start" />
        Add and search
      </Button>
      <Button size={size} variant="outline" busy={busy === 'add'} disabled={busy !== ''} onClick={() => onRun('add')}>
        Add
      </Button>
      <Button size={size} variant="outline" busy={busy === 'pick'} disabled={busy !== ''} onClick={() => onRun('pick')}>
        <SearchIcon data-icon="inline-start" />
        Interactive search
      </Button>
    </>
  )
}

// Where a finished add leads, opening the release list for Interactive search, for the requested seasons when given, and what to tell the adder.
export function addOutcome(kind: AddKind, libraryId: string, mode: AddMode, choice: string, title: string, seasons?: number[]) {
  const base = libraryHref(kind, libraryId) || (kind === 'movie' ? '#movies' : '#tv-shows')
  // Future episodes have nothing to search for yet; automation picks them up as they air.
  const searching = choice === 'future' ? `Added ${title}; Constellarr will search as new episodes air.` : `Added ${title}; Constellarr is searching for a release.`
  return {
    href: mode === 'pick' && libraryId ? `${base}&releases=1${seasons?.length ? `&seasons=${seasons.join(',')}` : ''}` : base,
    message: mode === 'search' ? searching : mode === 'pick' ? `Added ${title}. Choose a release.` : `Added ${title}.`,
  }
}
