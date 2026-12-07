import { useState } from 'react'
import type { FormEvent } from 'react'
import { GaugeIcon, PauseIcon, PlayIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { cn } from 'cn'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, ErrorNote, Spinner } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import {
  api,
  errorMessage,
  formatSpeedLimit,
  kibPerSecondToMib,
  likelyTimeZone,
  mbpsToKibPerSecond,
  mibPerSecondToKib,
  type DownloadLimit,
  type DownloadLimitMode,
  type DownloadPolicyConfig,
  type DownloadPolicySnapshot,
  type DownloadWindow,
  type DownloadWindowAction,
} from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { usePolicy } from '@/lib/use-downloads'

const limitModes: { value: DownloadLimitMode; label: string }[] = [
  { value: 'unlimited', label: 'No limit' },
  { value: 'kbps', label: 'Fixed speed' },
  { value: 'percent', label: 'Share of line' },
]

const windowActions: { value: DownloadWindowAction; label: string }[] = [
  { value: 'full', label: 'Full speed' },
  { value: 'limited', label: 'Limited' },
  { value: 'paused', label: 'Paused' },
]

const windowLimitModes: { value: 'kbps' | 'percent'; label: string }[] = [
  { value: 'kbps', label: 'MB/s' },
  { value: 'percent', label: '% of line' },
]

const outsideOptions: { value: 'normal' | 'paused'; label: string }[] = [
  { value: 'normal', label: 'Download normally' },
  { value: 'paused', label: 'Pause' },
]

const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

const dayGroups = [
  { label: 'Weekdays', days: [1, 2, 3, 4, 5] },
  { label: 'Weekends', days: [0, 6] },
  { label: 'Every day', days: [0, 1, 2, 3, 4, 5, 6] },
]

const timezoneSuggestions = ['UTC', 'Europe/London', 'Europe/Berlin', 'Europe/Madrid', 'Europe/Warsaw', 'America/New_York', 'America/Chicago', 'America/Denver', 'America/Los_Angeles', 'Asia/Tokyo', 'Australia/Sydney']

const everyDay = [0, 1, 2, 3, 4, 5, 6]
const unlimited: DownloadLimit = { mode: 'unlimited', value: 0 }
const timePattern = /^([01]\d|2[0-3]):[0-5]\d$/

// The editor's copy always holds lists; cloneConfig fills in any the server sent as null.
type Window = Omit<DownloadWindow, 'days'> & { days: number[] }
type Draft = Omit<DownloadPolicyConfig, 'windows'> & { windows: Window[] }

type LimitFields = { speedMib: number | null; percent: number | null }
type EditorFields = { mbps: number | null; limit: LimitFields; windows: Record<string, LimitFields> }
type WindowIssues = { days?: string; start?: string; end?: string; speed?: string }
type Issues = { speed?: string; share?: string; connection?: string; timezone?: string; windows: Record<string, WindowIssues> }

let windowCounter = 0
const newWindowId = () => `window-${Date.now().toString(36)}-${++windowCounter}`

const deviceTimezone = (() => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || ''
  } catch {
    return ''
  }
})()

const presets: { label: string; outside: 'normal' | 'paused'; window: Omit<Window, 'id'> }[] = [
  { label: 'Full speed overnight, paused by day', outside: 'paused', window: { name: 'Overnight', days: everyDay, start: '22:00', end: '07:00', action: 'full', limit: unlimited } },
  { label: 'Pause overnight', outside: 'normal', window: { name: 'Quiet hours', days: everyDay, start: '23:00', end: '07:00', action: 'paused', limit: unlimited } },
  { label: 'Limit during work hours', outside: 'normal', window: { name: 'Work hours', days: [1, 2, 3, 4, 5], start: '09:00', end: '17:00', action: 'limited', limit: { mode: 'kbps', value: mibPerSecondToKib(2) } } },
]

// A new window fills the time after the last one, so adding it never starts as an exact overlap.
function nextWindow(last?: Window): Window {
  const timing = last ? { days: [...last.days], start: last.end, end: last.start } : { days: [1, 2, 3, 4, 5], start: '09:00', end: '17:00' }
  return { id: newWindowId(), name: '', ...timing, action: 'paused', limit: unlimited }
}

function cloneConfig(config: DownloadPolicyConfig): Draft {
  return { ...config, limit: { ...config.limit }, windows: (config.windows ?? []).map((window) => ({ ...window, days: [...(window.days ?? [])], limit: { ...window.limit } })) }
}

function limitFields(limit: DownloadLimit): LimitFields {
  return {
    speedMib: limit.mode === 'kbps' && limit.value > 0 ? Number(kibPerSecondToMib(limit.value).toFixed(2)) : 2,
    percent: limit.mode === 'percent' && limit.value > 0 ? limit.value : 50,
  }
}

function editorFields(config: DownloadPolicyConfig): EditorFields {
  return {
    mbps: config.connectionMbps > 0 ? config.connectionMbps : null,
    limit: limitFields(config.limit),
    windows: Object.fromEntries((config.windows ?? []).map((window) => [window.id, limitFields(window.limit)])),
  }
}

function limitFrom(fields: LimitFields, mode: string): DownloadLimit {
  if (mode === 'kbps') return { mode, value: mibPerSecondToKib(fields.speedMib ?? 0) }
  if (mode === 'percent') return { mode, value: Math.round(fields.percent ?? 0) }
  return unlimited
}

function configFrom(draft: Draft, fields: EditorFields): Draft {
  return {
    ...draft,
    timezone: draft.timezone.trim(),
    connectionMbps: fields.mbps ?? 0,
    limit: limitFrom(fields.limit, draft.limit.mode),
    windows: draft.windows.map((window) => ({
      ...window,
      name: window.name.trim(),
      days: [...window.days].sort((a, b) => a - b),
      limit: limitFrom(fields.windows[window.id] ?? limitFields(window.limit), window.action === 'limited' ? (window.limit.mode === 'percent' ? 'percent' : 'kbps') : 'unlimited'),
    })),
  }
}

const shareRange = (value: number) => value >= 1 && value <= 100

function usesPercentage(config: Draft) {
  return config.limit.mode === 'percent' || (config.scheduleEnabled && config.windows.some((window) => window.action === 'limited' && window.limit.mode === 'percent'))
}

function policyIssues(config: Draft): Issues {
  const issues: Issues = { windows: {} }
  if (usesPercentage(config) && !(config.connectionMbps > 0)) issues.connection = 'Enter your connection speed.'
  if (config.limit.mode === 'percent' && !shareRange(config.limit.value)) issues.share = 'Enter 1 to 100.'
  if (config.limit.mode === 'kbps' && !(config.limit.value > 0)) issues.speed = 'Enter a speed above zero.'
  if (!config.scheduleEnabled) return issues
  if (!likelyTimeZone(config.timezone)) issues.timezone = 'Enter a timezone such as Europe/Berlin.'
  for (const window of config.windows) {
    const found: WindowIssues = {}
    if (window.days.length === 0) found.days = 'Pick at least one day.'
    if (!timePattern.test(window.start)) found.start = 'Enter a start time.'
    if (!timePattern.test(window.end)) found.end = 'Enter an end time.'
    if (window.action === 'limited' && (window.limit.mode === 'percent' ? !shareRange(window.limit.value) : !(window.limit.value > 0))) {
      found.speed = window.limit.mode === 'percent' ? 'Enter 1 to 100.' : 'Enter a speed above zero.'
    }
    if (Object.keys(found).length > 0) issues.windows[window.id] = found
  }
  return issues
}

const hasIssues = (issues: Issues) => Boolean(issues.speed || issues.share || issues.connection || issues.timezone || Object.keys(issues.windows).length > 0)

// Every time on screen goes through the locale's own clock so it matches the native time inputs.
const timeFormat = new Intl.DateTimeFormat([], { hour: 'numeric', minute: '2-digit' })

function wallClock(value: string) {
  const [hours, minutes] = value.split(':').map(Number)
  return timeFormat.format(new Date(2000, 0, 1, hours, minutes))
}

function timingHint(window: DownloadWindow) {
  if (window.start === window.end) return 'Runs all day on the selected days.'
  if (window.end < window.start && timePattern.test(window.end)) return `Runs overnight, until ${wallClock(window.end)} the next day.`
  return null
}

// "7:00 AM" today or tomorrow morning, "Mon 7:00 AM" further out.
function clock(value: string) {
  const at = new Date(value)
  if (Number.isNaN(at.getTime())) return value
  const time = timeFormat.format(at)
  return at.getTime() - Date.now() < 20 * 3600_000 ? time : `${at.toLocaleDateString([], { weekday: 'short' })} ${time}`
}

function describeState({ config, effective }: DownloadPolicySnapshot) {
  const next = effective.nextChange && clock(effective.nextChange)
  const window = /^window "(.+?)"/.exec(effective.reason)?.[1]
  if (config.paused) return { tone: 'warning' as const, label: 'Paused', detail: 'Downloads wait until you resume.' }
  if (effective.held) return { tone: 'warning' as const, label: 'Paused', detail: [effective.reason, 'resumes when space frees up'] }
  if (effective.paused) return { tone: 'warning' as const, label: 'Paused by schedule', detail: [window ?? 'Outside download hours', next && `resumes ${next}`] }
  if (effective.limitBytesPerSecond > 0) {
    return { tone: 'info' as const, label: `Limited to ${formatSpeedLimit(effective.limitBytesPerSecond / 1024)}`, detail: [window, next && `changes ${next}`] }
  }
  return null
}

function DayToggles({ days, invalid, onChange }: { days: number[]; invalid: boolean; onChange: (days: number[]) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <div className="flex w-full gap-0.5 rounded-lg bg-foreground/[0.06] p-0.5 sm:w-auto">
        {weekdays.map((day, index) => {
          const selected = days.includes(index)
          return (
            <button
              key={day}
              type="button"
              aria-pressed={selected}
              aria-label={day}
              aria-invalid={invalid || undefined}
              title={day}
              onClick={() => onChange(selected ? days.filter((value) => value !== index) : [...days, index].sort((a, b) => a - b))}
              className={cn(
                'grid h-7 flex-1 place-items-center rounded-md text-[13px] font-medium transition-[background-color,color] duration-150 outline-none select-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:h-10 sm:w-8 sm:flex-none',
                selected ? 'bg-foreground/[0.14] text-foreground shadow-[0_1px_2px_rgb(0_0_0/40%)]' : 'text-faint-foreground hover:text-foreground',
                invalid && 'ring-1 ring-destructive/60',
              )}
            >
              {day[0]}
            </button>
          )
        })}
      </div>
      <div className="flex flex-wrap gap-1">
        {dayGroups.map((group) => (
          <Button key={group.label} type="button" size="xs" variant="ghost" onClick={() => onChange(group.days)}>
            {group.label}
          </Button>
        ))}
      </div>
    </div>
  )
}

type WindowRowProps = {
  window: Window
  index: number
  entry: LimitFields
  mbps: number | null
  issues: WindowIssues | undefined
  onChange: (patch: Partial<Window>) => void
  onFields: (patch: Partial<LimitFields>) => void
  onRemove: () => void
}

function WindowRow({ window, index, entry, mbps, issues, onChange, onFields, onRemove }: WindowRowProps) {
  const label = window.name.trim() || `Window ${index + 1}`
  const percent = window.limit.mode === 'percent'
  const preview = percent && mbps && entry.percent ? `About ${formatSpeedLimit((mbpsToKibPerSecond(mbps) * entry.percent) / 100)}` : undefined
  return (
    <li className="space-y-4 py-5 first:pt-1">
      <div className="flex items-center gap-2">
        <Input aria-label="Window name" value={window.name} placeholder={`Window ${index + 1}`} onChange={(event) => onChange({ name: event.target.value })} className="h-9 flex-1 font-medium" />
        <Button type="button" variant="ghost" size="icon" aria-label={`Remove ${label}`} title={`Remove ${label}`} onClick={onRemove} className="hover:bg-destructive/10 hover:text-destructive">
          <Trash2Icon aria-hidden="true" />
        </Button>
      </div>

      <fieldset className="space-y-1.5">
        <legend className="mb-1.5 text-[13px] font-medium text-foreground/90">Days</legend>
        <DayToggles days={window.days} invalid={Boolean(issues?.days)} onChange={(days) => onChange({ days })} />
        {issues?.days && (
          <p role="alert" className="text-xs font-medium text-destructive">
            {issues.days}
          </p>
        )}
      </fieldset>

      <div className="grid grid-cols-2 gap-4">
        <Field label="From" error={issues?.start}>
          <Input type="time" value={window.start} onChange={(event) => onChange({ start: event.target.value })} />
        </Field>
        <Field label="Until" error={issues?.end} hint={timingHint(window)}>
          <Input type="time" value={window.end} onChange={(event) => onChange({ end: event.target.value })} />
        </Field>
      </div>

      <div className="flex flex-wrap items-start gap-x-4 gap-y-3">
        <Segmented
          label={`${label}: downloads`}
          options={windowActions}
          value={window.action}
          onChange={(action) => onChange({ action, limit: action === 'limited' && window.limit.mode === 'unlimited' ? { mode: 'kbps', value: mibPerSecondToKib(2) } : window.limit })}
        />
        {window.action === 'limited' && (
          <div className="flex min-w-0 flex-1 basis-56 items-start gap-2">
            <Field label={percent ? 'Share' : 'Speed'} error={issues?.speed} hint={preview} className="min-w-0 flex-1 [&>span:first-child]:sr-only">
              <NumberInput
                value={percent ? entry.percent : entry.speedMib}
                onChange={(value) => onFields(percent ? { percent: value } : { speedMib: value })}
                min={0}
                max={percent ? 100 : undefined}
                step={percent ? 1 : 0.1}
                className="h-8"
              />
            </Field>
            <Segmented size="sm" label={`${label}: limit unit`} options={windowLimitModes} value={percent ? 'percent' : 'kbps'} onChange={(mode) => onChange({ limit: { ...window.limit, mode } })} className="mt-px" />
          </div>
        )}
      </div>
    </li>
  )
}

// Start on the first decision rather than the close button; runs after Radix has placed its own focus.
const focusSpeedCap = (form: HTMLFormElement | null) => {
  if (form) requestAnimationFrame(() => form.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]')?.focus())
}

function PolicyEditor({ snapshot, canEdit, open, onClose }: { snapshot: DownloadPolicySnapshot; canEdit: boolean; open: boolean; onClose: () => void }) {
  const { apply } = usePolicy(false)
  const [draft, setDraft] = useState(() => cloneConfig(snapshot.config))
  const [fields, setFields] = useState(() => editorFields(snapshot.config))
  const [dirty, setDirty] = useState(false)
  const [attempted, setAttempted] = useState(false)
  const [confirmDiscard, setConfirmDiscard] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)

  const issues = policyIssues(configFrom(draft, fields))
  const shown: Issues = attempted ? issues : { windows: {} }
  const invalid = hasIssues(issues)

  const change = (next: Draft) => {
    setDraft(next)
    setDirty(true)
    setConfirmDiscard(false)
  }
  const editFields = (update: (current: EditorFields) => EditorFields) => {
    setFields(update)
    setDirty(true)
  }
  // Esc on the discard prompt means keep editing, so every press does something.
  const requestClose = () => (confirmDiscard ? setConfirmDiscard(false) : dirty ? setConfirmDiscard(true) : onClose())
  // A schedule left at the server's UTC default most likely means the owner never chose one.
  const timezone = !draft.timezone || (draft.timezone === 'UTC' && !snapshot.config.scheduleEnabled) ? deviceTimezone || draft.timezone : draft.timezone

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (invalid) {
      setAttempted(true)
      requestAnimationFrame(() => document.querySelector<HTMLElement>('#download-policy-editor [aria-invalid="true"]')?.focus())
      return
    }
    setSaving(true)
    setSaveError(null)
    try {
      apply(await api.saveDownloadPolicy({ ...configFrom(draft, fields), paused: snapshot.config.paused }))
      toast('Speed and schedule saved', { tone: 'success' })
      onClose()
    } catch (cause) {
      setSaveError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  const updateWindow = (id: string, patch: Partial<Window>) => change({ ...draft, windows: draft.windows.map((window) => (window.id === id ? { ...window, ...patch } : window)) })
  const addWindows = (windows: Window[], outsideSchedule = draft.outsideSchedule) => {
    editFields((current) => ({ ...current, windows: { ...current.windows, ...Object.fromEntries(windows.map((window) => [window.id, limitFields(window.limit)])) } }))
    change({ ...draft, timezone, outsideSchedule, windows: [...draft.windows, ...windows] })
  }

  const footer = confirmDiscard ? (
    <>
      <p role="alert" className="mr-auto text-[13px] font-medium">
        Discard your changes?
      </p>
      <Button type="button" variant="ghost" autoFocus onClick={() => setConfirmDiscard(false)}>
        Keep editing
      </Button>
      <Button type="button" variant="destructive" onClick={onClose}>
        Discard
      </Button>
    </>
  ) : (
    <>
      <p role={saveError ? 'alert' : 'status'} className={cn('mr-auto min-w-0 text-[13px]', saveError || (attempted && invalid) ? 'text-destructive' : 'text-muted-foreground')}>
        {saveError ?? (attempted && invalid ? 'Fix the highlighted fields.' : dirty ? 'Unsaved changes' : '')}
      </p>
      <Button type="button" variant="ghost" onClick={requestClose}>
        {canEdit ? 'Cancel' : 'Close'}
      </Button>
      {canEdit && (
        <Button type="submit" form="download-policy-editor" disabled={saving || !dirty} busy={saving}>
          Save
        </Button>
      )}
    </>
  )

  return (
    <DialogShell open={open} onClose={requestClose} size="md" title="Speed & schedule" description="Applies to Usenet and torrents together." footer={footer}>
      <form id="download-policy-editor" ref={focusSpeedCap} onSubmit={save} noValidate>
        {!canEdit && <Callout className="mb-5">Your role can view these settings but not change them.</Callout>}
        <fieldset disabled={!canEdit} className="flex min-w-0 flex-col gap-6">
          <FieldGroup title="Speed cap">
            <Segmented label="Speed cap" options={limitModes} value={draft.limit.mode} onChange={(mode) => change({ ...draft, limit: { ...draft.limit, mode } })} className="justify-self-start" />
            {(draft.limit.mode !== 'unlimited' || usesPercentage(draft)) && (
              <div className="grid gap-4 sm:grid-cols-2">
                {draft.limit.mode === 'kbps' && (
                  <Field label="Combined speed" error={shown.speed}>
                    <NumberInput value={fields.limit.speedMib} onChange={(speedMib) => editFields((current) => ({ ...current, limit: { ...current.limit, speedMib } }))} min={0} step={0.1} suffix="MB/s" />
                  </Field>
                )}
                {draft.limit.mode === 'percent' && (
                  <Field
                    label="Share of your line"
                    error={shown.share}
                    hint={fields.mbps && fields.limit.percent ? `About ${formatSpeedLimit((mbpsToKibPerSecond(fields.mbps) * fields.limit.percent) / 100)}` : undefined}
                  >
                    <NumberInput value={fields.limit.percent} onChange={(percent) => editFields((current) => ({ ...current, limit: { ...current.limit, percent } }))} min={0} max={100} step={1} suffix="%" />
                  </Field>
                )}
                {usesPercentage(draft) && (
                  <Field label="Your line speed" error={shown.connection} hint="As sold by your provider.">
                    <NumberInput value={fields.mbps} onChange={(mbps) => editFields((current) => ({ ...current, mbps }))} min={0} step={1} suffix="Mbps" />
                  </Field>
                )}
              </div>
            )}
          </FieldGroup>

          <FieldGroup>
            <Switch
              label="Weekly schedule"
              description="Pause or limit downloads at set times."
              checked={draft.scheduleEnabled}
              onChange={(scheduleEnabled) => change({ ...draft, scheduleEnabled, timezone: scheduleEnabled ? timezone : draft.timezone })}
            />

            {draft.scheduleEnabled && (
              <>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field
                    label="Timezone"
                    htmlFor="download-policy-timezone"
                    error={shown.timezone}
                    aside={
                      deviceTimezone &&
                      draft.timezone !== deviceTimezone && (
                        <button type="button" onClick={() => change({ ...draft, timezone: deviceTimezone })} className="rounded-sm text-xs text-muted-foreground underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring">
                          Use {deviceTimezone}
                        </button>
                      )
                    }
                  >
                    <Input id="download-policy-timezone" list="download-policy-timezones" value={draft.timezone} placeholder="Europe/Berlin" spellCheck={false} onChange={(event) => change({ ...draft, timezone: event.target.value })} />
                  </Field>
                  <datalist id="download-policy-timezones">
                    {timezoneSuggestions.map((zone) => (
                      <option key={zone} value={zone} />
                    ))}
                  </datalist>
                  <div className="flex flex-col gap-1.5">
                    <span className="text-[13px] font-medium text-foreground/90">Outside these windows</span>
                    <Segmented label="Outside these windows" options={outsideOptions} value={draft.outsideSchedule} onChange={(outsideSchedule) => change({ ...draft, outsideSchedule })} className="self-start" />
                  </div>
                </div>

                {draft.windows.length === 0 ? (
                  <div className="space-y-2">
                    <p className="text-[13px] text-muted-foreground">Start from a common schedule, or add your own window.</p>
                    <div className="flex flex-wrap gap-2">
                      {presets.map((preset) => (
                        <Button key={preset.label} type="button" size="sm" variant="outline" onClick={() => addWindows([{ ...preset.window, id: newWindowId(), days: [...preset.window.days] }], preset.outside)}>
                          {preset.label}
                        </Button>
                      ))}
                    </div>
                  </div>
                ) : (
                  <ul className="divide-y divide-border border-y border-border">
                    {draft.windows.map((window, index) => (
                      <WindowRow
                        key={window.id}
                        window={window}
                        index={index}
                        entry={fields.windows[window.id] ?? limitFields(window.limit)}
                        mbps={fields.mbps}
                        issues={shown.windows[window.id]}
                        onChange={(patch) => updateWindow(window.id, patch)}
                        onFields={(patch) => editFields((current) => ({ ...current, windows: { ...current.windows, [window.id]: { ...(current.windows[window.id] ?? limitFields(window.limit)), ...patch } } }))}
                        onRemove={() => change({ ...draft, windows: draft.windows.filter((item) => item.id !== window.id) })}
                      />
                    ))}
                  </ul>
                )}

                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  className="-ml-3 justify-self-start"
                  onClick={() => addWindows([nextWindow(draft.windows.at(-1))])}
                >
                  <PlusIcon data-icon="inline-start" aria-hidden="true" />
                  Add window
                </Button>
              </>
            )}
          </FieldGroup>
        </fieldset>
      </form>
    </DialogShell>
  )
}

// A status line above the queues, shown only while downloads are paused or limited.
export function DownloadControls() {
  const { can } = useAuth()
  const canRead = can(accessPermissions.downloadsRead)
  const { snapshot, error, reload } = usePolicy(canRead)

  if (!canRead) return null
  if (!snapshot) return error ? <ErrorNote onRetry={() => void reload()}>Could not load the download state. {error}</ErrorNote> : null
  const state = describeState(snapshot)
  if (!state) return null
  const detail = Array.isArray(state.detail) ? state.detail.filter(Boolean).join(' · ') : state.detail

  return (
    <p role="status" className="-mb-2 flex min-w-0 flex-col gap-x-2 text-[13.5px] sm:flex-row sm:items-baseline">
      <StatusDot tone={state.tone} className="shrink-0 text-[13.5px] font-medium text-foreground">
        {state.label}
      </StatusDot>
      {detail && <span className="min-w-0 truncate pl-3.5 text-[12.5px] text-muted-foreground sm:pl-0 sm:text-[13.5px]">{detail}</span>}
      {error && <span className="shrink-0 text-xs text-destructive">· not refreshing</span>}
    </p>
  )
}

// Pause or resume everything and open the speed and schedule editor; sits beside the Active heading of each queue.
export function DownloadActions() {
  const { can } = useAuth()
  const canControl = can(accessPermissions.downloadsWrite)
  const canEdit = can(accessPermissions.settingsWrite)
  const canViewPolicy = can(accessPermissions.settingsRead) || canEdit
  const { snapshot, apply } = usePolicy(can(accessPermissions.downloadsRead))
  const [editing, setEditing] = useState(false)
  const [editorKey, setEditorKey] = useState(0)
  const [toggling, setToggling] = useState(false)

  if (!snapshot) return null
  const manual = snapshot.config.paused
  const scheduled = !manual && snapshot.effective.paused
  const toggle = async () => {
    setToggling(true)
    try {
      const next = manual ? await api.resumeAllDownloads() : await api.pauseAllDownloads()
      apply(next)
      toast(manual ? (next.effective.paused ? 'Resumed, but the schedule keeps downloads paused for now' : 'Downloads resumed') : scheduled ? 'Downloads stay paused until you resume them' : 'All downloads paused')
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setToggling(false)
    }
  }
  // A 44px tap area on touch screens without making the heading row taller.
  const hit = "pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:-inset-y-1.5 pointer-coarse:before:content-['']"

  return (
    <div className="-mr-2 flex shrink-0 items-center">
      {canControl && (
        <Button size="sm" variant="ghost" className={cn(hit, manual && 'text-signal hover:text-signal')} disabled={toggling} onClick={() => void toggle()}>
          {toggling ? <Spinner className="size-[15px] text-current" /> : manual ? <PlayIcon data-icon="inline-start" aria-hidden="true" /> : <PauseIcon data-icon="inline-start" aria-hidden="true" />}
          {manual ? 'Resume all' : scheduled ? 'Keep paused' : 'Pause all'}
        </Button>
      )}
      {canViewPolicy && (
        <Button
          size="sm"
          variant="ghost"
          aria-haspopup="dialog"
          aria-label="Speed & schedule"
          title="Speed & schedule"
          className={cn(hit, 'max-sm:w-8 max-sm:px-0')}
          onClick={() => {
            setEditorKey((current) => current + 1)
            setEditing(true)
          }}
        >
          <GaugeIcon aria-hidden="true" className="sm:hidden" />
          <span className="max-sm:hidden">Speed &amp; schedule</span>
        </Button>
      )}
      {canViewPolicy && <PolicyEditor key={editorKey} snapshot={snapshot} canEdit={canEdit} open={editing} onClose={() => setEditing(false)} />}
    </div>
  )
}
