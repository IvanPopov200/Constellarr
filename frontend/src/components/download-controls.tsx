import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { CalendarClockIcon, GaugeIcon, PauseIcon, PlayIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { cn } from 'cn'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, ErrorNote, LoadingState, Spinner } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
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

const pollIntervalMs = 5000

const limitModes: { value: DownloadLimitMode; label: string; hint: string }[] = [
  { value: 'unlimited', label: 'No limit', hint: 'Use the full available speed.' },
  { value: 'kbps', label: 'Fixed speed', hint: 'Cap the combined speed of all downloads.' },
  { value: 'percent', label: 'Percentage', hint: 'Use a share of the connection speed you enter below.' },
]

const windowActions: { value: DownloadWindowAction; label: string }[] = [
  { value: 'full', label: 'Full speed' },
  { value: 'limited', label: 'Limited speed' },
  { value: 'paused', label: 'Paused (stays queued)' },
]

const outsideOptions: { value: 'normal' | 'paused'; label: string; hint: string }[] = [
  { value: 'normal', label: 'Download normally', hint: 'Keep downloading, still subject to the speed cap.' },
  { value: 'paused', label: 'Pause', hint: 'Downloads stay queued until the next window.' },
]

const weekdays = [
  { short: 'S', long: 'Sunday' },
  { short: 'M', long: 'Monday' },
  { short: 'T', long: 'Tuesday' },
  { short: 'W', long: 'Wednesday' },
  { short: 'T', long: 'Thursday' },
  { short: 'F', long: 'Friday' },
  { short: 'S', long: 'Saturday' },
]

const dayGroups = [
  { label: 'Weekdays', days: [1, 2, 3, 4, 5] },
  { label: 'Weekends', days: [0, 6] },
  { label: 'Every day', days: [0, 1, 2, 3, 4, 5, 6] },
]

const timezoneSuggestions = [
  'UTC',
  'Europe/London',
  'Europe/Berlin',
  'Europe/Madrid',
  'Europe/Warsaw',
  'America/New_York',
  'America/Chicago',
  'America/Denver',
  'America/Los_Angeles',
  'Asia/Tokyo',
  'Australia/Sydney',
]

const timePattern = /^([01]\d|2[0-3]):[0-5]\d$/
const unlimited: DownloadLimit = { mode: 'unlimited', value: 0 }

type LimitFields = { speedMib: string; percent: string }

type EditorFields = { mbps: string; limit: LimitFields; windows: Record<string, LimitFields> }

type WindowIssues = { days?: string; time?: string; speed?: string }

type Issues = {
  speed?: string
  share?: string
  connection?: string
  timezone?: string
  windows: Record<string, WindowIssues>
}

let windowCounter = 0

function newWindowId() {
  windowCounter += 1
  return `window-${Date.now().toString(36)}-${windowCounter}`
}

function cloneConfig(config: DownloadPolicyConfig): DownloadPolicyConfig {
  return {
    ...config,
    limit: { ...config.limit },
    windows: config.windows.map((window) => ({
      ...window,
      days: [...window.days],
      limit: { ...window.limit },
    })),
  }
}

function limitFields(limit: DownloadLimit): LimitFields {
  return {
    speedMib:
      limit.mode === 'kbps' && limit.value > 0
        ? String(Number(kibPerSecondToMib(limit.value).toFixed(3)))
        : '2',
    percent: limit.mode === 'percent' && limit.value > 0 ? String(limit.value) : '50',
  }
}

function editorFields(config: DownloadPolicyConfig): EditorFields {
  return {
    mbps: config.connectionMbps > 0 ? String(config.connectionMbps) : '',
    limit: limitFields(config.limit),
    windows: Object.fromEntries(config.windows.map((window) => [window.id, limitFields(window.limit)])),
  }
}

function limitFrom(fields: LimitFields, mode: DownloadLimitMode): DownloadLimit {
  if (mode === 'kbps') return { mode, value: mibPerSecondToKib(Number(fields.speedMib) || 0) }
  if (mode === 'percent') return { mode, value: Math.round(Number(fields.percent) || 0) }
  return { mode: 'unlimited', value: 0 }
}

function configFrom(draft: DownloadPolicyConfig, fields: EditorFields): DownloadPolicyConfig {
  return {
    ...draft,
    timezone: draft.timezone.trim(),
    connectionMbps: Number(fields.mbps) || 0,
    limit: limitFrom(fields.limit, draft.limit.mode),
    windows: draft.windows.map((window) => ({
      ...window,
      name: window.name.trim(),
      days: [...window.days].sort((a, b) => a - b),
      limit: limitFrom(
        fields.windows[window.id] ?? limitFields(window.limit),
        window.action === 'limited'
          ? window.limit.mode === 'percent'
            ? 'percent'
            : 'kbps'
          : 'unlimited',
      ),
    })),
  }
}

function percentageCap(percent: number, mbps: number) {
  return (mbpsToKibPerSecond(mbps) * percent) / 100
}

const shareRange = (value: number) => value >= 1 && value <= 100

function usesPercentage(config: DownloadPolicyConfig) {
  return (
    config.limit.mode === 'percent' ||
    (config.scheduleEnabled && config.windows.some((window) => window.action === 'limited' && window.limit.mode === 'percent'))
  )
}

function policyIssues(config: DownloadPolicyConfig): Issues {
  const issues: Issues = { windows: {} }
  if (usesPercentage(config) && !(config.connectionMbps > 0)) {
    issues.connection = 'Enter your connection speed so the percentage can be calculated.'
  }
  if (config.limit.mode === 'percent' && !shareRange(config.limit.value)) {
    issues.share = 'Enter a share between 1 and 100 percent.'
  }
  if (config.limit.mode === 'kbps' && !(config.limit.value > 0)) {
    issues.speed = 'Enter a speed above zero, or choose no limit.'
  }
  if (!config.scheduleEnabled) return issues
  if (!likelyTimeZone(config.timezone)) issues.timezone = 'Enter a timezone such as Europe/Berlin.'
  for (const window of config.windows) {
    const found: WindowIssues = {}
    if (window.days.length === 0) found.days = 'Pick at least one day.'
    if (!timePattern.test(window.start) || !timePattern.test(window.end)) found.time = 'Enter a start and end time.'
    if (window.action === 'limited') {
      if (window.limit.mode === 'percent' ? !shareRange(window.limit.value) : !(window.limit.value > 0)) {
        found.speed = window.limit.mode === 'percent' ? 'Enter a share between 1 and 100 percent.' : 'Enter a speed above zero.'
      }
    }
    if (Object.keys(found).length > 0) issues.windows[window.id] = found
  }
  return issues
}

function hasIssues(issues: Issues) {
  return Boolean(issues.speed || issues.share || issues.connection || issues.timezone || Object.keys(issues.windows).length > 0)
}

function newWindow(): DownloadWindow {
  return {
    id: newWindowId(),
    name: 'New window',
    days: [1, 2, 3, 4, 5],
    start: '09:00',
    end: '17:00',
    action: 'limited',
    limit: { mode: 'kbps', value: mibPerSecondToKib(1) },
  }
}

function timingHint(window: DownloadWindow) {
  if (window.start === window.end) return 'Runs all 24 hours on the selected days.'
  if (window.end < window.start) return `Runs overnight, from ${window.start} until ${window.end} the next day.`
  return null
}

function nextChangeLabel(value: string) {
  const at = new Date(value)
  if (Number.isNaN(at.getTime())) return value
  const clock = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  const minutes = Math.round((at.getTime() - Date.now()) / 60_000)
  if (minutes <= 0) return `at ${clock}`
  if (minutes < 60) return `in ${minutes} min (${clock})`
  const hours = Math.round(minutes / 60)
  return hours < 24 ? `in ${hours} h (${clock})` : `in ${Math.round(hours / 24)} d (${clock})`
}

function dateTimeTitle(value: string) {
  const at = new Date(value)
  return Number.isNaN(at.getTime()) ? value : at.toLocaleString()
}

const sentence = (text: string) => (text ? text.charAt(0).toUpperCase() + text.slice(1) : text)

function describeState({ config, effective }: DownloadPolicySnapshot) {
  const scheduled = /^(window|outside schedule)/.test(effective.reason)
  if (effective.paused) {
    return {
      tone: 'warning' as const,
      label: 'Paused',
      detail: effective.reason === 'paused manually' ? 'Paused manually. Queued downloads wait until you resume.' : sentence(effective.reason) || 'Downloads are paused.',
    }
  }
  if (effective.limitBytesPerSecond <= 0) {
    return { tone: 'success' as const, label: 'Full speed', detail: scheduled ? sentence(effective.reason) : 'No speed cap' }
  }
  const share =
    config.limit.mode === 'percent' && config.connectionMbps > 0 && !effective.reason.startsWith('window ')
      ? `${config.limit.value}% of ${config.connectionMbps} Mbps`
      : ''
  return {
    tone: 'info' as const,
    label: `Capped at ${formatSpeedLimit(effective.limitBytesPerSecond / 1024)}`,
    detail: scheduled ? sentence(effective.reason) : share,
  }
}

function scheduleSummary(config: DownloadPolicyConfig) {
  if (!config.scheduleEnabled) return 'No schedule'
  const count = config.windows.length
  return `Schedule on · ${count} ${count === 1 ? 'window' : 'windows'}${config.timezone ? ` · ${config.timezone}` : ''}`
}

const deviceTimezone = (() => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || ''
  } catch {
    return ''
  }
})()

function DayChips({ days, onChange }: { days: number[]; onChange: (days: number[]) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
      <div className="flex w-full gap-1 sm:w-auto">
        {weekdays.map((day, index) => {
          const selected = days.includes(index)
          return (
            <button
              key={day.long}
              type="button"
              aria-pressed={selected}
              aria-label={day.long}
              title={day.long}
              onClick={() => onChange(selected ? days.filter((value) => value !== index) : [...days, index].sort((a, b) => a - b))}
              className={cn(
                'grid h-11 flex-1 place-items-center rounded-lg border text-[13px] font-semibold transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:opacity-50 sm:size-8 sm:flex-none',
                selected ? 'border-primary/40 bg-primary/15 text-primary' : 'border-border bg-inset text-muted-foreground hover:text-foreground',
              )}
            >
              {day.short}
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
  window: DownloadWindow
  index: number
  entry: LimitFields
  preview: string | null
  issues: WindowIssues | undefined
  canEdit: boolean
  onChange: (patch: Partial<DownloadWindow>) => void
  onFields: (patch: Partial<LimitFields>) => void
  onRemove: () => void
}

function WindowRow({ window, index, entry, preview, issues, canEdit, onChange, onFields, onRemove }: WindowRowProps) {
  const label = window.name.trim() || `Window ${index + 1}`
  const hours = timingHint(window)
  const percent = window.limit.mode === 'percent'

  return (
    <li className="space-y-4 py-4">
      <div className="flex items-end gap-2">
        <Field label="Name" className="flex-1">
          <Input value={window.name} placeholder={`Window ${index + 1}`} onChange={(event) => onChange({ name: event.target.value })} />
        </Field>
        <Button type="button" variant="ghost" size="icon" disabled={!canEdit} aria-label={`Remove ${label}`} title={`Remove ${label}`} onClick={onRemove}>
          <Trash2Icon aria-hidden="true" />
        </Button>
      </div>

      <fieldset className="space-y-1.5">
        <legend className="text-[13px] font-semibold text-foreground/90">Days</legend>
        <DayChips days={window.days} onChange={(days) => onChange({ days })} />
        {issues?.days && (
          <p role="alert" className="text-xs font-medium text-destructive">
            {issues.days}
          </p>
        )}
      </fieldset>

      <div className="grid gap-4 sm:grid-cols-3">
        <Field label="From" error={issues?.time}>
          <Input type="time" value={window.start} onChange={(event) => onChange({ start: event.target.value })} />
        </Field>
        <Field label="To">
          <Input type="time" value={window.end} onChange={(event) => onChange({ end: event.target.value })} />
        </Field>
        <Field label="During this window">
          <Select
            className="w-full"
            value={window.action}
            onChange={(event) =>
              onChange({
                action: event.target.value as DownloadWindowAction,
                limit:
                  event.target.value === 'limited' && window.limit.mode === 'unlimited'
                    ? { mode: 'kbps', value: mibPerSecondToKib(1) }
                    : window.limit,
              })
            }
          >
            {windowActions.map((action) => (
              <option key={action.value} value={action.value}>
                {action.label}
              </option>
            ))}
          </Select>
        </Field>
      </div>

      {window.action === 'limited' && (
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="Limit type">
            <Select
              className="w-full"
              value={percent ? 'percent' : 'kbps'}
              onChange={(event) => onChange({ limit: { ...window.limit, mode: event.target.value as DownloadLimitMode } })}
            >
              <option value="kbps">Fixed speed</option>
              <option value="percent">Percentage of connection</option>
            </Select>
          </Field>
          <Field label={percent ? 'Share (%)' : 'Speed (MiB/s)'} error={issues?.speed} hint={issues?.speed ? undefined : preview}>
            <Input
              inputMode={percent ? 'numeric' : 'decimal'}
              value={percent ? entry.percent : entry.speedMib}
              onChange={(event) => onFields(percent ? { percent: event.target.value } : { speedMib: event.target.value })}
            />
          </Field>
        </div>
      )}

      {hours && <p className="text-xs text-muted-foreground">{hours}</p>}
    </li>
  )
}

export function DownloadControls() {
  const { can } = useAuth()
  const canRead = can(accessPermissions.downloadsRead)
  const canControl = can(accessPermissions.downloadsWrite)
  const canEdit = can(accessPermissions.settingsWrite)
  const canViewPolicy = can(accessPermissions.settingsRead) || canEdit

  const [snapshot, setSnapshot] = useState<DownloadPolicySnapshot | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [reloadKey, setReloadKey] = useState(0)
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState<DownloadPolicyConfig | null>(null)
  const [fields, setFields] = useState<EditorFields>(() => ({
    mbps: '',
    limit: { speedMib: '2', percent: '50' },
    windows: {},
  }))
  const [dirty, setDirty] = useState(false)
  const [confirmDiscard, setConfirmDiscard] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [controlling, setControlling] = useState(false)
  const [controlError, setControlError] = useState<string | null>(null)
  const dirtyRef = useRef(false)
  const openRef = useRef(false)

  const applySnapshot = useCallback((next: DownloadPolicySnapshot) => {
    setSnapshot(next)
    if (dirtyRef.current) {
      setDraft((current) => current && { ...current, paused: next.config.paused })
      return
    }
    setDraft((current) => (current === null ? null : cloneConfig(next.config)))
    if (openRef.current) setFields(editorFields(next.config))
  }, [])

  useEffect(() => {
    if (!canRead) return
    const controller = new AbortController()
    let stopped = false
    const tick = async () => {
      try {
        const next = await api.getDownloadPolicy(controller.signal)
        if (stopped) return
        applySnapshot(next)
        setLoadError(null)
      } catch (cause) {
        if (stopped || controller.signal.aborted) return
        setLoadError(errorMessage(cause))
      }
    }
    void tick()
    const timer = window.setInterval(() => void tick(), pollIntervalMs)
    return () => {
      stopped = true
      controller.abort()
      window.clearInterval(timer)
    }
  }, [canRead, applySnapshot, reloadKey])

  const markDirty = () => {
    dirtyRef.current = true
    setDirty(true)
    setNotice(null)
  }

  const change = (next: DownloadPolicyConfig) => {
    setDraft(next)
    markDirty()
  }

  const editFields = (update: (current: EditorFields) => EditorFields) => {
    setFields(update)
    markDirty()
  }

  const openEditor = () => {
    if (!snapshot) return
    setDraft(cloneConfig(snapshot.config))
    setFields(editorFields(snapshot.config))
    dirtyRef.current = false
    openRef.current = true
    setDirty(false)
    setConfirmDiscard(false)
    setSaveError(null)
    setNotice(null)
    setOpen(true)
  }

  const closeEditor = () => {
    setOpen(false)
    dirtyRef.current = false
    openRef.current = false
    setDirty(false)
    setConfirmDiscard(false)
    setSaveError(null)
  }

  const requestClose = () => {
    if (dirty) {
      setConfirmDiscard(true)
      return
    }
    closeEditor()
  }

  const togglePaused = async () => {
    if (!snapshot) return
    setControlling(true)
    setControlError(null)
    try {
      const next = snapshot.config.paused ? await api.resumeAllDownloads() : await api.pauseAllDownloads()
      applySnapshot(next)
    } catch (cause) {
      setControlError(errorMessage(cause))
    } finally {
      setControlling(false)
    }
  }

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!draft) return
    const candidate = configFrom(draft, fields)
    if (hasIssues(policyIssues(candidate))) {
      setSaveError('Fix the highlighted fields before saving.')
      return
    }
    setSaving(true)
    setSaveError(null)
    setNotice(null)
    try {
      const saved = await api.saveDownloadPolicy(candidate)
      setSnapshot(saved)
      setDraft(cloneConfig(saved.config))
      setFields(editorFields(saved.config))
      dirtyRef.current = false
      setDirty(false)
      setNotice('Saved. The new speed cap and schedule apply within a few seconds.')
    } catch (cause) {
      setSaveError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  const updateWindow = (id: string, patch: Partial<DownloadWindow>) => {
    if (!draft) return
    change({ ...draft, windows: draft.windows.map((window) => (window.id === id ? { ...window, ...patch } : window)) })
  }

  const updateWindowFields = (id: string, patch: Partial<LimitFields>) => {
    editFields((current) => ({
      ...current,
      windows: {
        ...current.windows,
        [id]: { ...(current.windows[id] ?? { speedMib: '1', percent: '50' }), ...patch },
      },
    }))
  }

  const addWindow = () => {
    if (!draft) return
    const next = newWindow()
    editFields((current) => ({ ...current, windows: { ...current.windows, [next.id]: limitFields(next.limit) } }))
    change({ ...draft, windows: [...draft.windows, next] })
  }

  const applyPreset = (windows: DownloadWindow[], outsideSchedule: 'normal' | 'paused') => {
    if (!draft) return
    editFields((current) => ({
      ...current,
      windows: Object.fromEntries(windows.map((window) => [window.id, limitFields(window.limit)])),
    }))
    change({ ...draft, scheduleEnabled: true, timezone: draft.timezone || deviceTimezone, outsideSchedule, windows })
  }

  if (!canRead) return null

  const config = snapshot?.config
  const state = snapshot ? describeState(snapshot) : null
  const nextChange = snapshot?.effective.nextChange
  const issues = draft ? policyIssues(configFrom(draft, fields)) : null
  const invalid = issues ? hasIssues(issues) : false

  const basicCapPreview = () => {
    if (!draft) return null
    if (draft.limit.mode === 'kbps') {
      const kib = mibPerSecondToKib(Number(fields.limit.speedMib) || 0)
      return kib > 0 ? `Cap of about ${formatSpeedLimit(kib)}.` : null
    }
    if (draft.limit.mode === 'percent') {
      const mbps = Number(fields.mbps) || 0
      const percent = Number(fields.limit.percent) || 0
      return mbps > 0 && percent > 0 ? `Cap of about ${formatSpeedLimit(percentageCap(percent, mbps))} while this limit applies.` : null
    }
    return null
  }

  const windowCapPreview = (window: DownloadWindow) => {
    if (window.action !== 'limited') return null
    const entry = fields.windows[window.id] ?? limitFields(window.limit)
    if (window.limit.mode === 'percent') {
      const mbps = Number(fields.mbps) || 0
      const percent = Number(entry.percent) || 0
      return mbps > 0 && percent > 0 ? `Cap of about ${formatSpeedLimit(percentageCap(percent, mbps))}.` : null
    }
    const kib = mibPerSecondToKib(Number(entry.speedMib) || 0)
    return kib > 0 ? `Cap of about ${formatSpeedLimit(kib)}.` : null
  }

  const footerStatus = saveError ? (
    <p role="alert" className="mr-auto text-[13px] font-medium text-destructive">
      {saveError}
    </p>
  ) : dirty && invalid ? (
    <p role="status" className="mr-auto text-[13px] text-warning">
      Fix the highlighted fields to save.
    </p>
  ) : dirty ? (
    <p role="status" className="mr-auto flex items-center gap-2 text-[13px] text-muted-foreground">
      <span aria-hidden="true" className="size-1.5 rounded-full bg-primary" />
      You have unsaved changes.
    </p>
  ) : notice ? (
    <p role="status" className="mr-auto text-[13px] text-success">
      {notice}
    </p>
  ) : (
    <span className="mr-auto" />
  )

  const footer = confirmDiscard ? (
    <>
      <p role="alert" className="mr-auto text-[13px] font-medium text-warning">
        Discard your unsaved changes?
      </p>
      <Button type="button" variant="ghost" autoFocus onClick={() => setConfirmDiscard(false)}>
        Keep editing
      </Button>
      <Button type="button" variant="destructive" onClick={closeEditor}>
        Discard changes
      </Button>
    </>
  ) : (
    <>
      {footerStatus}
      <Button type="button" variant="ghost" onClick={requestClose}>
        {dirty ? 'Cancel' : 'Close'}
      </Button>
      {canEdit && (
        <Button type="submit" form="download-policy-editor" disabled={saving || !dirty || invalid}>
          {saving && <Spinner className="text-current" />}
          {saving ? 'Saving…' : 'Save changes'}
        </Button>
      )}
    </>
  )

  return (
    <div className="flex flex-col gap-3">
      <section
        aria-label="Download controls"
        className="flex flex-wrap items-center gap-x-6 gap-y-3 rounded-xl border border-border bg-card px-4 py-3 shadow-raised"
      >
        {state ? (
          <>
            <div className="flex min-w-0 flex-1 basis-64 flex-wrap items-center gap-x-3 gap-y-0.5">
              <StatusDot tone={state.tone} className="text-sm font-semibold text-foreground">
                {state.label}
              </StatusDot>
              {state.detail && <span className="text-[13px] text-muted-foreground">{state.detail}</span>}
            </div>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-0.5 text-xs text-muted-foreground">
              <span className="flex items-center gap-1.5">
                <CalendarClockIcon aria-hidden="true" className="size-3.5" />
                {config && scheduleSummary(config)}
              </span>
              {nextChange && (
                <span>
                  Next change{' '}
                  <time dateTime={nextChange} title={dateTimeTitle(nextChange)}>
                    {nextChangeLabel(nextChange)}
                  </time>
                </span>
              )}
            </div>
          </>
        ) : (
          <LoadingState className="flex-1">Loading the current download state…</LoadingState>
        )}

        <div className="flex flex-wrap items-center gap-2 max-sm:w-full">
          {canControl && (
            <Button
              size="sm"
              variant={config?.paused ? 'default' : 'outline'}
              disabled={!snapshot || controlling}
              onClick={() => void togglePaused()}
              className="max-sm:flex-1"
            >
              {controlling ? <Spinner className="text-current" /> : config?.paused ? <PlayIcon data-icon="inline-start" aria-hidden="true" /> : <PauseIcon data-icon="inline-start" aria-hidden="true" />}
              {config?.paused ? 'Resume all' : 'Pause all'}
            </Button>
          )}
          {canViewPolicy && (
            <Button size="sm" variant="outline" aria-haspopup="dialog" disabled={!snapshot} onClick={openEditor} className="max-sm:flex-1">
              <GaugeIcon data-icon="inline-start" aria-hidden="true" />
              Speed &amp; schedule
            </Button>
          )}
        </div>
      </section>

      {loadError && (
        <ErrorNote onRetry={() => setReloadKey((current) => current + 1)}>Could not load the download state. {loadError}</ErrorNote>
      )}
      {controlError && <ErrorNote>{controlError}</ErrorNote>}

      <DialogShell
        open={open && draft !== null}
        onClose={requestClose}
        size="lg"
        title="Speed & schedule"
        description="Limits and schedules apply to Usenet and torrents together."
        footer={footer}
      >
        {draft && issues && (
          <form id="download-policy-editor" className="flex flex-col gap-6" onSubmit={save}>
            {!canEdit && <Callout>Your role can view these settings but not change them.</Callout>}
            <fieldset disabled={!canEdit} className="flex flex-col gap-6">
              <FieldGroup title="Speed cap" description="Applies whenever the schedule below is not limiting downloads.">
                <div className="space-y-2">
                  <Segmented
                    label="Speed cap mode"
                    options={limitModes}
                    value={draft.limit.mode}
                    onChange={(mode) => change({ ...draft, limit: { ...draft.limit, mode } })}
                  />
                  <p className="text-xs text-muted-foreground">{limitModes.find((mode) => mode.value === draft.limit.mode)?.hint}</p>
                </div>

                {(draft.limit.mode !== 'unlimited' || usesPercentage(draft)) && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    {draft.limit.mode === 'kbps' && (
                      <Field label="Speed cap (MiB/s)" error={issues.speed} hint={issues.speed ? undefined : basicCapPreview()}>
                        <Input
                          inputMode="decimal"
                          value={fields.limit.speedMib}
                          onChange={(event) => editFields((current) => ({ ...current, limit: { ...current.limit, speedMib: event.target.value } }))}
                        />
                      </Field>
                    )}
                    {draft.limit.mode === 'percent' && (
                      <Field label="Share of connection (%)" error={issues.share} hint={issues.share ? undefined : basicCapPreview()}>
                        <Input
                          inputMode="numeric"
                          value={fields.limit.percent}
                          onChange={(event) => editFields((current) => ({ ...current, limit: { ...current.limit, percent: event.target.value } }))}
                        />
                      </Field>
                    )}
                    {usesPercentage(draft) && (
                      <Field
                        label="Your connection speed (Mbps)"
                        error={issues.connection}
                        hint="Enter the speed you expect from your line; Constellarr does not measure it."
                      >
                        <Input
                          inputMode="decimal"
                          value={fields.mbps}
                          onChange={(event) => editFields((current) => ({ ...current, mbps: event.target.value }))}
                        />
                      </Field>
                    )}
                  </div>
                )}
              </FieldGroup>

              <FieldGroup title="Weekly schedule" description="Choose when downloads may run, are limited, or pause.">
                <Switch
                  label="Limit downloads on a weekly schedule"
                  checked={draft.scheduleEnabled}
                  onChange={(checked) =>
                    change({
                      ...draft,
                      scheduleEnabled: checked,
                      timezone: checked && !draft.timezone ? deviceTimezone : draft.timezone,
                      windows: checked && draft.windows.length === 0 ? [newWindow()] : draft.windows,
                    })
                  }
                />

                {draft.scheduleEnabled && (
                  <>
                    <div className="grid gap-4 sm:grid-cols-2">
                      <div className="space-y-1.5">
                        <Field label="Timezone" htmlFor="download-policy-timezone" error={issues.timezone}>
                          <Input
                            id="download-policy-timezone"
                            list="download-policy-timezones"
                            value={draft.timezone}
                            placeholder="Europe/Berlin"
                            spellCheck={false}
                            onChange={(event) => change({ ...draft, timezone: event.target.value })}
                          />
                        </Field>
                        {deviceTimezone && draft.timezone !== deviceTimezone && (
                          <Button type="button" size="xs" variant="ghost" onClick={() => change({ ...draft, timezone: deviceTimezone })}>
                            Use this device’s timezone ({deviceTimezone})
                          </Button>
                        )}
                      </div>
                      <datalist id="download-policy-timezones">
                        {timezoneSuggestions.map((zone) => (
                          <option key={zone} value={zone} />
                        ))}
                      </datalist>

                      <div className="space-y-2">
                        <span className="block text-[13px] font-semibold text-foreground/90">Outside these windows</span>
                        <Segmented
                          label="Outside these windows"
                          options={outsideOptions}
                          value={draft.outsideSchedule}
                          onChange={(outsideSchedule) => change({ ...draft, outsideSchedule })}
                        />
                        <p className="text-xs text-muted-foreground">{outsideOptions.find((option) => option.value === draft.outsideSchedule)?.hint}</p>
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-xs text-muted-foreground">Quick presets</span>
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          applyPreset(
                            [{ id: newWindowId(), name: 'Overnight full speed', days: [0, 1, 2, 3, 4, 5, 6], start: '22:00', end: '07:00', action: 'full', limit: { ...unlimited } }],
                            'paused',
                          )
                        }
                      >
                        Full speed 22:00–07:00, paused by day
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          applyPreset(
                            [{ id: newWindowId(), name: 'Quiet hours', days: [0, 1, 2, 3, 4, 5, 6], start: '23:00', end: '07:00', action: 'paused', limit: { ...unlimited } }],
                            'normal',
                          )
                        }
                      >
                        Pause 23:00–07:00
                      </Button>
                    </div>

                    {draft.windows.length === 0 ? (
                      <p className="text-[13px] text-muted-foreground">Add a window to say when downloads may run.</p>
                    ) : (
                      <ul className="divide-y divide-border border-y border-border sm:well sm:border-0 sm:px-4">
                        {draft.windows.map((window, index) => (
                          <WindowRow
                            key={window.id}
                            window={window}
                            index={index}
                            entry={fields.windows[window.id] ?? limitFields(window.limit)}
                            preview={windowCapPreview(window)}
                            issues={issues.windows[window.id]}
                            canEdit={canEdit}
                            onChange={(patch) => updateWindow(window.id, patch)}
                            onFields={(patch) => updateWindowFields(window.id, patch)}
                            onRemove={() => change({ ...draft, windows: draft.windows.filter((item) => item.id !== window.id) })}
                          />
                        ))}
                      </ul>
                    )}

                    <div>
                      <Button type="button" size="sm" variant="outline" disabled={!canEdit} onClick={addWindow}>
                        <PlusIcon data-icon="inline-start" aria-hidden="true" />
                        Add window
                      </Button>
                    </div>
                  </>
                )}
              </FieldGroup>
            </fieldset>
          </form>
        )}
      </DialogShell>
    </div>
  )
}
