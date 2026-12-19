import { useId, useState } from 'react'
import type { ReactNode } from 'react'
import { ArrowDownIcon, ArrowUpIcon, PlusIcon, XIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { pluralize, strings } from '@/components/movies-model'
import { SubtitleLanguages } from '@/components/subtitle-languages'
import { errorMessage } from '@/lib/api'
import { moviesApi, type MovieProfile, type QualityRule } from '@/lib/movies-api'

// The server's quality catalog, best first; offered as suggestions so typos do not silently never match.
const knownQualities = ['Remux-2160p', 'Bluray-2160p', 'WEB-2160p', 'HDTV-2160p', 'Remux-1080p', 'Bluray-1080p', 'WEB-1080p', 'HDTV-1080p', 'Remux-720p', 'Bluray-720p', 'WEB-720p', 'HDTV-720p', 'Bluray-480p', 'WEB-480p', 'HDTV-480p', 'DVD', 'SD']

type Rule = Omit<QualityRule, 'score'> & { score: number | null }
type Draft = Omit<MovieProfile, 'qualities' | 'rules' | 'minMB' | 'maxMB' | 'minScore' | 'cutoffScore'> & {
  qualities: string[]
  rules: Rule[]
  minMB: number | null
  maxMB: number | null
  minScore: number | null
  cutoffScore: number | null
}

const toDraft = (profile?: MovieProfile): Draft =>
  profile
    ? { ...profile, qualities: strings(profile.qualities), rules: (profile.rules ?? []).map((rule) => ({ ...rule })) }
    : { id: '', name: '', qualities: [], cutoff: '', upgrade: true, minMB: 0, maxMB: 0, language: '', minScore: 0, cutoffScore: 0, rules: [] }

const fromDraft = (draft: Draft): MovieProfile => ({
  ...draft,
  name: draft.name.trim(),
  cutoff: draft.cutoff.trim(),
  language: draft.language.trim(),
  minMB: draft.minMB ?? 0,
  maxMB: draft.maxMB ?? 0,
  minScore: draft.minScore ?? 0,
  cutoffScore: draft.cutoffScore ?? 0,
  rules: draft.rules.map((rule) => ({ ...rule, name: rule.name.trim(), score: rule.score ?? 0 })),
})

type RuleMode = 'score' | 'require' | 'reject'
const modeOf = (rule: Rule): RuleMode => (rule.negate ? 'reject' : rule.required ? 'require' : 'score')

export function QualityProfilesTab({ profiles, canWrite, onChanged }: { profiles: MovieProfile[]; canWrite: boolean; onChanged: () => void }) {
  const fieldId = useId()
  // undefined until the first profile arrives, so a list that loads after mount still selects one.
  const [selectedId, setSelectedId] = useState<string | null | undefined>(undefined)
  const [baseline, setBaseline] = useState<Draft>(() => toDraft())
  const [draft, setDraft] = useState<Draft>(baseline)
  const [newQuality, setNewQuality] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline)

  const open = (profile?: MovieProfile) => {
    setSelectedId(profile?.id ?? null)
    setBaseline(toDraft(profile))
    setDraft(toDraft(profile))
    setNewQuality('')
    setError('')
  }
  if (selectedId === undefined && profiles[0]) open(profiles[0])

  const change = (patch: Partial<Draft>) => setDraft({ ...draft, ...patch })
  const updateRule = (index: number, patch: Partial<Rule>) => change({ rules: draft.rules.map((rule, i) => (i === index ? { ...rule, ...patch } : rule)) })

  const moveQuality = (index: number, offset: number) => {
    const next = [...draft.qualities]
    const [item] = next.splice(index, 1)
    next.splice(index + offset, 0, item)
    change({ qualities: next })
  }

  const addQualities = () => {
    const added = newQuality.split(',').map((item) => item.trim()).filter((item) => item && !draft.qualities.includes(item))
    if (added.length > 0) change({ qualities: [...draft.qualities, ...added] })
    setNewQuality('')
  }

  const save = async () => {
    if (!draft.name.trim()) {
      setError('Give the profile a name.')
      return
    }
    setSaving(true)
    setError('')
    try {
      const saved = await moviesApi.saveProfile(fromDraft(draft))
      open(saved)
      toast(`Saved ${saved.name}`, { tone: 'success' })
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  // Leaving a profile with unsaved edits asks first.
  const guarded = (key: string, render: (onClick?: () => void) => ReactNode, action: () => void) =>
    dirty ? (
      <ConfirmDialog key={key} title="Discard unsaved changes?" description={`Your edits to ${draft.name.trim() || 'the new profile'} will be lost.`} confirmLabel="Discard" onConfirm={action} trigger={render()} />
    ) : (
      render(action)
    )

  return (
    <div className="grid items-start gap-x-10 gap-y-6 lg:grid-cols-[15rem_minmax(0,1fr)]">
      <nav aria-label="Quality profiles" className="space-y-2 lg:sticky lg:top-4">
        <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
          {profiles.map((profile) => (
            <li key={profile.id}>
              {guarded(
                profile.id,
                (onClick) => (
                  <button
                    type="button"
                    onClick={onClick}
                    aria-current={selectedId === profile.id ? 'true' : undefined}
                    className={cn('block w-full px-4 py-2.5 text-left transition-colors outline-none hover:bg-foreground/[0.035] focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset', selectedId === profile.id && 'bg-foreground/[0.07] hover:bg-foreground/[0.07]')}
                  >
                    <span className="block truncate text-[13.5px] font-medium">{profile.name || 'Untitled profile'}</span>
                    <span className="block truncate text-[12.5px] text-muted-foreground">
                      {pluralize(strings(profile.qualities).length, 'quality', 'qualities')}
                      {profile.cutoff && ` · up to ${profile.cutoff}`}
                    </span>
                  </button>
                ),
                () => open(profiles.find((item) => item.id === profile.id)),
              )}
            </li>
          ))}
          {selectedId === null && (
            <li className="bg-foreground/[0.07] px-4 py-2.5 text-[13.5px] font-medium">{draft.name.trim() || 'New profile'}</li>
          )}
        </ul>
        {canWrite && selectedId !== null &&
          guarded(
            'new',
            (onClick) => (
              <Button variant="ghost" size="sm" onClick={onClick}>
                <PlusIcon data-icon="inline-start" />
                New profile
              </Button>
            ),
            () => open(),
          )}
      </nav>

      <form
        className="min-w-0 space-y-6"
        onSubmit={(event) => {
          event.preventDefault()
          if (dirty && !saving) void save()
        }}
      >
        <div className="flex min-h-9 items-center justify-between gap-3">
          <h2 className="text-[17px] font-semibold tracking-[-0.015em]">{baseline.id ? baseline.name || 'Untitled profile' : 'New profile'}</h2>
          {canWrite && baseline.id && (
            <ConfirmDialog
              title={`Delete ${baseline.name || 'this profile'}?`}
              description="Movies using it fall back to the default profile. Files are not touched."
              confirmLabel="Delete profile"
              onConfirm={async () => {
                await moviesApi.deleteProfile(baseline.id)
                toast(`Deleted ${baseline.name || 'profile'}`)
                open(profiles.find((profile) => profile.id !== baseline.id))
                onChanged()
              }}
              trigger={<Button type="button" variant="ghost" size="sm" className="text-destructive hover:text-destructive">Delete</Button>}
            />
          )}
        </div>

        <fieldset disabled={!canWrite} className="min-w-0 space-y-7">
          <FieldGroup>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Name" htmlFor={`${fieldId}-name`} error={error}>
                <Input id={`${fieldId}-name`} value={draft.name} placeholder="HD Bluray" onChange={(event) => change({ name: event.target.value })} />
              </Field>
              <Field label="Language" htmlFor={`${fieldId}-language`}>
                <Input id={`${fieldId}-language`} value={draft.language} placeholder="Any language" onChange={(event) => change({ language: event.target.value })} />
              </Field>
            </div>
            <Switch id={`${fieldId}-upgrade`} label="Upgrade files" description="Replace a file when a better release appears, up to the cutoff." checked={draft.upgrade} onChange={(upgrade) => change({ upgrade })} />
          </FieldGroup>

          <FieldGroup title="Qualities" description="Best first. A release is graded by the first quality it matches.">
            {draft.qualities.length > 0 && (
              <ol className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
                {draft.qualities.map((quality, index) => (
                  <li key={quality} className="flex items-center gap-3 py-1 pr-1 pl-4">
                    <span className="figures w-4 text-xs text-faint-foreground">{index + 1}</span>
                    <span className="min-w-0 flex-1 truncate text-[13.5px]">{quality}</span>
                    {quality === draft.cutoff && <span className="text-xs text-muted-foreground">Cutoff</span>}
                    <Button type="button" variant="ghost" size="icon-sm" aria-label={`Move ${quality} up`} disabled={index === 0} onClick={() => moveQuality(index, -1)}>
                      <ArrowUpIcon />
                    </Button>
                    <Button type="button" variant="ghost" size="icon-sm" aria-label={`Move ${quality} down`} disabled={index === draft.qualities.length - 1} onClick={() => moveQuality(index, 1)}>
                      <ArrowDownIcon />
                    </Button>
                    <Button type="button" variant="ghost" size="icon-sm" aria-label={`Remove ${quality}`} onClick={() => change({ qualities: draft.qualities.filter((item) => item !== quality), cutoff: draft.cutoff === quality ? '' : draft.cutoff })}>
                      <XIcon />
                    </Button>
                  </li>
                ))}
              </ol>
            )}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Add a quality" htmlFor={`${fieldId}-quality`}>
                <div className="flex gap-2">
                  <Input
                    id={`${fieldId}-quality`}
                    list={`${fieldId}-qualities`}
                    value={newQuality}
                    placeholder="Bluray-1080p"
                    onChange={(event) => setNewQuality(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key !== 'Enter') return
                      event.preventDefault()
                      addQualities()
                    }}
                  />
                  <datalist id={`${fieldId}-qualities`}>
                    {knownQualities.filter((quality) => !draft.qualities.includes(quality)).map((quality) => <option key={quality} value={quality} />)}
                  </datalist>
                  <Button type="button" variant="outline" disabled={!newQuality.trim()} onClick={addQualities}>
                    Add
                  </Button>
                </div>
              </Field>
              <Field label="Upgrade until" htmlFor={`${fieldId}-cutoff`}>
                <Select id={`${fieldId}-cutoff`} className="w-full" value={draft.cutoff} onChange={(event) => change({ cutoff: event.target.value })}>
                  <option value="">Best allowed quality</option>
                  {[...new Set([...draft.qualities, draft.cutoff].filter(Boolean))].map((quality) => <option key={quality} value={quality}>{quality}</option>)}
                </Select>
              </Field>
            </div>
          </FieldGroup>

          <FieldGroup title="Limits" description="Zero means no limit.">
            <div className="grid grid-cols-2 gap-4 xl:grid-cols-4">
              <Field label="Minimum size" htmlFor={`${fieldId}-min-mb`}>
                <NumberInput id={`${fieldId}-min-mb`} min={0} suffix="MB" value={draft.minMB} onChange={(minMB) => change({ minMB })} />
              </Field>
              <Field label="Maximum size" htmlFor={`${fieldId}-max-mb`}>
                <NumberInput id={`${fieldId}-max-mb`} min={0} suffix="MB" value={draft.maxMB} onChange={(maxMB) => change({ maxMB })} />
              </Field>
              <Field label="Minimum score" htmlFor={`${fieldId}-min-score`}>
                <NumberInput id={`${fieldId}-min-score`} value={draft.minScore} onChange={(minScore) => change({ minScore })} />
              </Field>
              <Field label="Cutoff score" htmlFor={`${fieldId}-cutoff-score`}>
                <NumberInput id={`${fieldId}-cutoff-score`} value={draft.cutoffScore} onChange={(cutoffScore) => change({ cutoffScore })} />
              </Field>
            </div>
          </FieldGroup>

          <FieldGroup title="Release rules" description="Match release names with a pattern to add to their score, require them, or reject them.">
            {draft.rules.map((rule, index) => (
              <div key={index} className="grid gap-3 rounded-xl border border-border bg-card p-4 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
                <Field label="Name" htmlFor={`${fieldId}-rule-${index}-name`}>
                  <Input id={`${fieldId}-rule-${index}-name`} value={rule.name} placeholder="Remux" onChange={(event) => updateRule(index, { name: event.target.value })} />
                </Field>
                <Field label="Pattern" htmlFor={`${fieldId}-rule-${index}-pattern`}>
                  <Input id={`${fieldId}-rule-${index}-pattern`} value={rule.pattern} placeholder="\bremux\b" spellCheck={false} className="font-mono text-xs" onChange={(event) => updateRule(index, { pattern: event.target.value })} />
                </Field>
                <div className="flex flex-wrap items-end gap-3 sm:col-span-2">
                  <Segmented
                    label={`Rule ${index + 1} effect`}
                    value={modeOf(rule)}
                    onChange={(mode) => updateRule(index, { required: mode === 'require', negate: mode === 'reject' })}
                    options={[{ value: 'score', label: 'Score' }, { value: 'require', label: 'Require' }, { value: 'reject', label: 'Reject' }]}
                  />
                  {modeOf(rule) !== 'reject' && (
                    <label className="flex items-center gap-2 text-[13px] text-muted-foreground">
                      Score
                      <NumberInput className="w-20" value={rule.score} onChange={(score) => updateRule(index, { score })} />
                    </label>
                  )}
                  <Button type="button" variant="ghost" size="sm" className="ml-auto text-muted-foreground" onClick={() => change({ rules: draft.rules.filter((_, i) => i !== index) })}>
                    Remove rule
                  </Button>
                </div>
              </div>
            ))}
            {canWrite && (
              <div>
                <Button type="button" variant="outline" size="sm" onClick={() => change({ rules: [...draft.rules, { name: '', pattern: '', score: 0, required: false, negate: false }] })}>
                  <PlusIcon data-icon="inline-start" />
                  Add rule
                </Button>
              </div>
            )}
          </FieldGroup>
        </fieldset>

        {canWrite ? (
          <SaveBar dirty={dirty} saving={saving} saveLabel={baseline.id ? 'Save profile' : 'Create profile'} status={!baseline.id && !dirty ? 'Name the profile and choose its qualities.' : undefined} onDiscard={() => setDraft(baseline)} onSave={() => void save()} />
        ) : (
          <p className="text-[13px] text-muted-foreground">Your role can view profiles but not change them.</p>
        )}
      </form>

      <SubtitleLanguages className="mt-4 lg:col-span-2" />
    </div>
  )
}
