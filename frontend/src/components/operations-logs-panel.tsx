import { useCallback, useEffect, useState } from 'react'
import { DownloadIcon, LoaderCircleIcon, RefreshCwIcon, SlidersHorizontalIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { NumberInput } from '@/components/ui/number-input'
import { SearchInput } from '@/components/ui/search-input'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { formatBytes } from '@/lib/format'
import { operationsApi, type LogConfig, type LogEntry, type LogLevel, type LogsView } from '@/lib/operations-api'
import { cn } from 'cn'

const levels: LogLevel[] = ['debug', 'info', 'warn', 'error']

const levelStyles: Record<string, string> = {
  error: 'text-destructive font-semibold',
  warn: 'text-signal font-medium',
  info: 'text-foreground/80',
  debug: 'text-faint-foreground',
}

function formatLogTime(iso: string) {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const base = date.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' })
  const ms = String(date.getMilliseconds()).padStart(3, '0')
  return `${base}.${ms}`
}

function retentionSummary(config: LogConfig) {
  const days = config.retentionDays > 0 ? `keep ${config.retentionDays}d` : 'no age limit'
  return `Level: ${config.level} · ${config.maxFileSizeMb} MB × ${config.retentionFiles} rotated files · ${days}`
}

type Draft = {
  level: LogLevel
  maxFileSizeMb: number | null
  retentionFiles: number | null
  retentionDays: number | null
}

function toDraft(config: LogConfig): Draft {
  return {
    level: config.level,
    maxFileSizeMb: config.maxFileSizeMb,
    retentionFiles: config.retentionFiles,
    retentionDays: config.retentionDays,
  }
}

function isDirty(draft: Draft, saved: LogConfig) {
  return (
    draft.level !== saved.level ||
    draft.maxFileSizeMb !== saved.maxFileSizeMb ||
    draft.retentionFiles !== saved.retentionFiles ||
    draft.retentionDays !== saved.retentionDays
  )
}

function isValidDraft(draft: Draft) {
  return (
    draft.maxFileSizeMb !== null &&
    Number.isInteger(draft.maxFileSizeMb) &&
    draft.maxFileSizeMb >= 1 &&
    draft.maxFileSizeMb <= 250 &&
    draft.retentionFiles !== null &&
    Number.isInteger(draft.retentionFiles) &&
    draft.retentionFiles >= 1 &&
    draft.retentionFiles <= 50 &&
    draft.retentionDays !== null &&
    Number.isInteger(draft.retentionDays) &&
    draft.retentionDays >= 0 &&
    draft.retentionDays <= 365
  )
}

function LogRow({ entry }: { entry: LogEntry }) {
  const attrs = entry.attrs ? Object.entries(entry.attrs).sort(([a], [b]) => a.localeCompare(b)) : []
  return (
    <li className="py-2 font-mono text-[12px] leading-relaxed">
      <div className="flex flex-wrap items-baseline gap-x-2.5 gap-y-0.5">
        <time dateTime={entry.time} title={new Date(entry.time).toLocaleString()} className="figures shrink-0 text-faint-foreground">
          {formatLogTime(entry.time)}
        </time>
        <span className={cn('w-11 shrink-0 uppercase', levelStyles[entry.level] ?? 'text-muted-foreground')}>{entry.level}</span>
        {entry.component && <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">{entry.component}</span>}
        <span className="min-w-0 break-words text-foreground">{entry.message}</span>
      </div>
      {attrs.length > 0 && (
        <div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 pl-[7.75rem] text-[11.5px] max-sm:pl-0">
          {attrs.map(([key, value]) => (
            <span key={key} className="min-w-0 break-all">
              <span className="text-faint-foreground">{key}=</span>
              <span className={cn(key === 'error' ? 'text-destructive' : 'text-muted-foreground')}>{value}</span>
            </span>
          ))}
        </div>
      )}
    </li>
  )
}

export function LogsPanel() {
  const { can } = useAuth()
  const canWrite = can('settings.write')
  const [data, setData] = useState<LogsView | null>(null)
  const [error, setError] = useState('')
  const [refreshing, setRefreshing] = useState(false)
  const [levelFilter, setLevelFilter] = useState('')
  const [componentFilter, setComponentFilter] = useState('')
  const [query, setQuery] = useState('')
  const [draft, setDraft] = useState<Draft | null>(null)
  const [saving, setSaving] = useState(false)

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const next = await operationsApi.logs({ level: levelFilter, component: componentFilter, q: query, limit: 250 }, signal)
        if (signal?.aborted) return
        setData(next)
        setDraft((current) => current ?? toDraft(next.config))
        setError('')
      } catch (cause) {
        if (!signal?.aborted) setError(errorMessage(cause))
      }
    },
    [levelFilter, componentFilter, query],
  )

  useEffect(() => {
    const controller = new AbortController()
    const delay = query ? 200 : 0
    const initial = window.setTimeout(() => void load(controller.signal), delay)
    const poll = window.setInterval(() => void load(controller.signal), 5000)
    return () => {
      window.clearTimeout(initial)
      window.clearInterval(poll)
      controller.abort()
    }
  }, [load, query])

  async function refresh() {
    setRefreshing(true)
    await load()
    setRefreshing(false)
  }

  async function saveConfig() {
    if (!draft || !isValidDraft(draft)) return
    setSaving(true)
    try {
      const saved = await operationsApi.saveLogConfig({
        level: draft.level,
        maxFileSizeMb: draft.maxFileSizeMb!,
        retentionFiles: draft.retentionFiles!,
        retentionDays: draft.retentionDays!,
      })
      setDraft(toDraft(saved))
      setData((current) => (current ? { ...current, config: saved } : current))
      toast('Logging settings saved', { tone: 'success' })
      await load()
    } catch (cause) {
      toast(`Couldn't save logging settings. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setSaving(false)
    }
  }

  if (!data) return error ? <ErrorNote onRetry={() => void load()}>{error}</ErrorNote> : <SkeletonRows rows={6} />

  const entries = data.entries ?? []
  const components = data.components ?? []
  const dirty = draft ? isDirty(draft, data.config) : false
  const valid = draft ? isValidDraft(draft) : false

  return (
    <div className="flex flex-col gap-6">
      {error && <ErrorNote onRetry={() => void refresh()}>{`Couldn't refresh logs. ${error}`}</ErrorNote>}

      <div className="flex flex-wrap items-center justify-between gap-3 text-[13px] text-muted-foreground">
        <p className="figures min-w-0 break-all">
          {data.file
            ? `${data.file} · ${data.fileCount} ${data.fileCount === 1 ? 'file' : 'files'} · ${formatBytes(data.diskBytes)}`
            : 'Logging to stderr only'}
        </p>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="outline" disabled={refreshing} onClick={() => void refresh()}>
            {refreshing ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <RefreshCwIcon data-icon="inline-start" />}
            Refresh
          </Button>
          <Button asChild size="sm" variant="outline">
            <a href={operationsApi.logsDownloadUrl} download="constellarr.log">
              <DownloadIcon data-icon="inline-start" />
              Download log
            </a>
          </Button>
        </div>
      </div>

      {canWrite && draft && (
        <Disclosure title="Logging level & retention" description={retentionSummary(data.config)} icon={SlidersHorizontalIcon} className="border-b border-border">
          <div className="flex flex-col gap-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
              <Field label="Server log level" htmlFor="log-level" hint={draft.level === 'debug' ? 'Verbose; switch back to Info when done.' : 'Minimum level recorded to disk.'}>
                <Select
                  id="log-level"
                  className="w-full"
                  value={draft.level}
                  onChange={(event) => setDraft({ ...draft, level: event.target.value as LogLevel })}
                >
                  {levels.map((level) => (
                    <option key={level} value={level}>
                      {level.charAt(0).toUpperCase() + level.slice(1)}
                    </option>
                  ))}
                </Select>
              </Field>
              <Field label="Max file size" htmlFor="log-max-size" hint="Rotates when the active file reaches this size.">
                <NumberInput
                  id="log-max-size"
                  min={1}
                  max={250}
                  suffix="MB"
                  value={draft.maxFileSizeMb}
                  onChange={(maxFileSizeMb) => setDraft({ ...draft, maxFileSizeMb })}
                />
              </Field>
              <Field label="Rotated files" htmlFor="log-retention-files" hint="Older rotated files to keep alongside the active log.">
                <NumberInput
                  id="log-retention-files"
                  min={1}
                  max={50}
                  suffix="files"
                  value={draft.retentionFiles}
                  onChange={(retentionFiles) => setDraft({ ...draft, retentionFiles })}
                />
              </Field>
              <Field label="Retention age" htmlFor="log-retention-days" hint="Delete rotated files older than this (0 disables).">
                <NumberInput
                  id="log-retention-days"
                  min={0}
                  max={365}
                  suffix="days"
                  value={draft.retentionDays}
                  onChange={(retentionDays) => setDraft({ ...draft, retentionDays })}
                />
              </Field>
            </div>
            <div className="flex items-center gap-2">
              <Button size="sm" disabled={!dirty || !valid || saving} busy={saving} onClick={() => void saveConfig()}>
                Save settings
              </Button>
              {dirty && (
                <Button size="sm" variant="ghost" disabled={saving} onClick={() => setDraft(toDraft(data.config))}>
                  Reset
                </Button>
              )}
            </div>
          </div>
        </Disclosure>
      )}

      <div className="flex flex-wrap items-center gap-2.5">
        <SearchInput
          value={query}
          onValueChange={setQuery}
          placeholder="Filter messages, job IDs, errors…"
          aria-label="Filter logs"
          className="min-w-52 flex-1"
        />
        <Select aria-label="Minimum log level" value={levelFilter} onChange={(event) => setLevelFilter(event.target.value)} className="w-36">
          <option value="">All levels</option>
          <option value="debug">Debug+</option>
          <option value="info">Info+</option>
          <option value="warn">Warn+</option>
          <option value="error">Error only</option>
        </Select>
        <Select aria-label="Component filter" value={componentFilter} onChange={(event) => setComponentFilter(event.target.value)} className="w-44">
          <option value="">All components</option>
          {components.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </Select>
      </div>

      {entries.length === 0 ? (
        <EmptyState
          compact
          title="No matching log entries"
          description={query || levelFilter || componentFilter ? 'Try clearing a filter or lowering the server log level.' : 'Application logs appear here as Constellarr works.'}
        />
      ) : (
        <ul aria-label="Application logs" className="divide-y divide-border border-y border-border">
          {entries.map((entry, index) => (
            <LogRow key={`${entry.time}-${index}`} entry={entry} />
          ))}
        </ul>
      )}
    </div>
  )
}
