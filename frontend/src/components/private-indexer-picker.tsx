import { useCallback, useId, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { SearchInput } from '@/components/ui/search-input'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { useLoad } from '@/components/users-data'
import { errorMessage } from '@/lib/api'
import { torrentsApi, type PrivateIndexer, type TorrentSource, type TrackerField } from '@/lib/torrents-api'

type Tracker = Pick<PrivateIndexer, 'id' | 'name'>

function TrackerSetting({ field }: { field: TrackerField }) {
  const id = useId()
  const name = field.name
  const label = field.label || name
  const hint = field.helpText
  if (field.type === 'checkbox') {
    return (
      <label className="flex items-start gap-2.5">
        <CheckboxInput className="mt-0.5" name={name} defaultChecked={field.value} />
        <span className="text-sm">{label}{hint && <span className="mt-1 block text-xs text-muted-foreground">{hint}</span>}</span>
      </label>
    )
  }
  if (field.type === 'select') {
    return (
      <Field label={label} htmlFor={id} hint={hint}>
        <Select id={id} name={name} defaultValue={field.value}>
          {field.options?.map(option => <option key={option.value} value={option.value}>{option.name}</option>)}
        </Select>
      </Field>
    )
  }
  return (
    <Field label={label} htmlFor={id} hint={hint}>
      <Input id={id} name={name} type={field.type === 'textbox' ? 'text' : field.type}
        defaultValue={field.type === 'password' ? '' : field.value} spellCheck={false} autoCapitalize="none" autoComplete="off" />
    </Field>
  )
}

function fieldValue(field: TrackerField, form: FormData) {
  const raw = String(form.get(field.name) ?? '')
  switch (field.type) {
    case 'checkbox': return form.has(field.name)
    case 'select': return field.options?.find(option => String(option.value) === raw)?.value
    case 'number': return raw === '' ? undefined : Number(raw)
    default: return raw
  }
}

export function PrivateTrackerDialog({ tracker, reconnect, onSaved, onClose }: {
  tracker: Tracker
  reconnect: boolean
  onSaved: () => void
  onClose: () => void
}) {
  const load = useCallback((signal: AbortSignal) => torrentsApi.privateIndexer(tracker.id, signal), [tracker.id])
  const { data, error, retry } = useLoad(load)
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!data || busy) return
    const form = new FormData(event.currentTarget)
    const fields = Object.fromEntries(data.fields.flatMap(field => {
      const value = fieldValue(field, form)
      return value === undefined ? [] : [[field.name, value] as const]
    }))
    setFailure('')
    setBusy(true)
    try {
      await torrentsApi.connectPrivateIndexer(tracker.id, fields)
      toast(reconnect ? 'Tracker credentials updated' : `Connected ${tracker.name}`, { tone: 'success' })
      onSaved()
    } catch (cause) {
      setFailure(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  return (
    <DialogShell open size="sm" title={`${reconnect ? 'Reconnect' : 'Connect'} ${tracker.name}`}
      description="Use your account with this tracker. Constellarr tests the connection before saving."
      onClose={() => !busy && onClose()}
      footer={<><Button variant="ghost" disabled={busy} onClick={onClose}>Cancel</Button>
        <Button type="submit" form="private-tracker-form" busy={busy} disabled={!data || Boolean(error)}>Test and save</Button></>}>
      {error ? <ErrorNote onRetry={retry}>{error}</ErrorNote> : !data ? <SkeletonRows rows={3} label="Loading tracker settings" /> : (
        <form id="private-tracker-form" onSubmit={save} autoComplete="off">
          <fieldset disabled={busy} className="grid gap-4">
            {data.fields.map(field => <TrackerSetting key={field.name} field={field} />)}
            {failure && <ErrorNote>{failure}</ErrorNote>}
          </fieldset>
        </form>
      )}
    </DialogShell>
  )
}

export function PrivateIndexerPicker({ sources, onSaved, onClose }: {
  sources: TorrentSource[]
  onSaved: () => void
  onClose: () => void
}) {
  const { data, error, retry } = useLoad(torrentsApi.privateIndexers)
  const [query, setQuery] = useState('')
  const [tracker, setTracker] = useState<Tracker | null>(null)
  const term = query.trim().toLowerCase()
  const entries = (data?.entries ?? []).filter(item =>
    [item.name, item.id, item.description, item.language].some(value => value?.toLowerCase().includes(term)))
  const configured = new Set(sources.filter(source => source.managed).map(source => source.definitionId))
  if (tracker) return <PrivateTrackerDialog tracker={tracker} reconnect={configured.has(tracker.id)} onClose={() => setTracker(null)} onSaved={onSaved} />

  return (
    <DialogShell open size="lg" title="Private trackers" description="Choose a tracker you already have an account with."
      onClose={onClose} bodyClassName="flex min-h-0 flex-col gap-3"
      footer={<Button size="sm" onClick={onClose}>Done</Button>}>
      <SearchInput autoFocus aria-label="Search private trackers" placeholder="Search private trackers" value={query} onValueChange={setQuery} />
      {error ? <ErrorNote onRetry={retry}>{error}</ErrorNote> : !data ? <SkeletonRows rows={4} label="Loading private trackers" />
        : entries.length === 0 ? <EmptyState compact title={term ? 'No matching trackers' : 'No private trackers available'} description={term ? 'Try another tracker name or language.' : undefined} /> : (
          <ul className="min-h-0 divide-y divide-border overflow-y-auto overscroll-contain border-y border-border">{entries.map(item => (
            <li key={item.id} className="flex items-center gap-3 py-3">
              <div className="min-w-0 flex-1">
                <p className="text-sm font-medium [overflow-wrap:anywhere]">{item.name}</p>
                {item.description && <p className="mt-0.5 line-clamp-2 text-[13px] text-muted-foreground">{item.description}</p>}
                <p className="mt-1 text-xs text-faint-foreground">{[item.privacy.toLowerCase().includes('semi') ? 'Semi-private' : 'Private', item.language].filter(Boolean).join(' · ')}</p>
              </div>
              <Button size="sm" variant="outline" aria-label={`${configured.has(item.id) ? 'Reconnect' : 'Connect'} ${item.name}`} onClick={() => setTracker(item)}>
                {configured.has(item.id) ? 'Reconnect' : 'Connect'}
              </Button>
            </li>
          ))}</ul>
        )}
    </DialogShell>
  )
}
