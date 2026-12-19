import { useState, type FormEvent, type ReactNode } from 'react'
import { ArrowDownIcon, ArrowUpIcon, EllipsisIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { SecretField, TestResult } from '@/components/settings-shared'
import { parseCategories } from '@/components/torrents-shared'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { Menu, MenuItem } from '@/components/ui/menu'
import { NumberInput } from '@/components/ui/number-input'
import { Select } from '@/components/ui/select'
import { indexerInput, serverInput, subtitleProviderInput, type IndexerDraft, type ServerDraft, type SubtitleProviderDraft } from '@/components/settings-resources'
import { StatusLabel } from '@/components/ui/status'
import { api, errorMessage, formatUntil, type IndexerStatus, type SourceTestResult } from '@/lib/api'
import { subtitlesApi, type SubtitleProviderStatus, type SubtitleProviderType } from '@/lib/subtitles-api'

const newKey = () => `new-${Math.random().toString(36).slice(2, 10)}`
const testIndexer = async (draft: IndexerDraft) => (await api.testIndexer(indexerInput(draft))).indexer
const testServer = async (draft: ServerDraft) => (await api.testServer(serverInput(draft))).usenet
const testSubtitleProvider = (draft: SubtitleProviderDraft) => subtitlesApi.testProvider(subtitleProviderInput(draft))

function indexerHealth(status?: IndexerStatus): ReactNode[] {
  if (status?.state === 'rate-limited') return [<StatusLabel state={{ label: status.until ? `Rate limited until ${formatUntil(status.until)}` : 'Rate limited', tone: 'signal' }} />]
  if (status?.state === 'failing') return [<StatusLabel state={{ label: 'Failing', tone: 'destructive' }} />, status.until && `retrying ${formatUntil(status.until)}`, status.error]
  return []
}

function subtitleHealth(status?: SubtitleProviderStatus): ReactNode[] {
  if (status?.pausedUntil) return [<span className="figures text-signal">Paused until {formatUntil(status.pausedUntil)}</span>, status.pauseReason]
  if (status?.rateLimited) return [<StatusLabel state={{ label: 'Rate limited', tone: 'signal' }} />]
  if (status?.lastError) return [<StatusLabel state={{ label: 'Failing', tone: 'destructive' }} />, status.lastError]
  return [status?.quotaRemaining !== undefined && `${status.quotaRemaining} ${status.quotaRemaining === 1 ? 'download' : 'downloads'} left`]
}

const coverage = (type?: SubtitleProviderType) => (type ? (type.movies && type.tv ? 'Movies and TV' : type.movies ? 'Movies' : 'TV') : 'Unknown provider type')
const missingField = (item: SubtitleProviderDraft, type?: SubtitleProviderType) =>
  type?.fields.find(field => field.required && !item.settings[field.key]?.trim() && !item.secretsSet?.includes(field.key))

type Source = { key: string; name: string; enabled: boolean }

// One priority-ordered list: tap a row to edit it; test, reorder, and remove sit beside it. Changes wait for the save bar.
function SourceList<T extends Source>({ items, noun, empty, canWrite, describe, test, onEdit, onChange }: {
  items: T[]
  noun: string
  empty: string
  canWrite: boolean
  describe: (item: T) => ReactNode[]
  test: (item: T) => Promise<SourceTestResult | undefined>
  onEdit: (item: T | null) => void
  onChange: (items: T[]) => void
}) {
  const [results, setResults] = useState<Record<string, { tested: string; result: SourceTestResult }>>({})
  const [testing, setTesting] = useState('')
  const move = (from: number, to: number) => {
    const next = [...items]
    next.splice(to, 0, ...next.splice(from, 1))
    onChange(next)
  }
  const run = async (item: T) => {
    setTesting(item.key)
    const result = await test(item).catch((cause: unknown) => ({ ok: false, error: errorMessage(cause) }))
    setResults(current => ({ ...current, [item.key]: { tested: JSON.stringify(item), result: result ?? { ok: false } } }))
    setTesting('')
  }

  return (
    <div className="space-y-3">
      {items.length === 0 ? (
        <p className="text-[13px] text-muted-foreground">{empty}</p>
      ) : (
        <List>
          {items.map((item, index) => {
            // A result describes the values that were tested, so editing the row hides it.
            const tested = results[item.key]?.tested === JSON.stringify(item) ? results[item.key].result : undefined
            const detail = [!item.enabled && 'Off', ...describe(item)].filter(Boolean)
            return (
              <ListRow
                key={item.key}
                wrap
                title={item.name}
                onClick={canWrite ? () => onEdit(item) : undefined}
                subtitle={
                  tested ? (
                    <span role="status" className={tested.ok ? 'text-success' : 'text-destructive'}>{tested.ok ? 'Connected' : tested.error || 'Connection failed'}</span>
                  ) : (
                    detail.map((part, partIndex) => <span key={partIndex}>{partIndex > 0 && ' · '}{part}</span>)
                  )
                }
                trailing={
                  canWrite && (
                    <>
                      <Button type="button" variant="ghost" size="sm" busy={testing === item.key} disabled={testing !== ''} onClick={() => void run(item)}>
                        Test
                      </Button>
                      <Menu trigger={<Button type="button" variant="ghost" size="icon-sm" aria-label={`More actions for ${item.name}`} className="pointer-coarse:size-11"><EllipsisIcon /></Button>}>
                        <MenuItem disabled={index === 0} onSelect={() => move(index, index - 1)}><ArrowUpIcon />Move up</MenuItem>
                        <MenuItem disabled={index === items.length - 1} onSelect={() => move(index, index + 1)}><ArrowDownIcon />Move down</MenuItem>
                        <MenuItem destructive onSelect={() => onChange(items.filter(other => other.key !== item.key))}><Trash2Icon />Remove</MenuItem>
                      </Menu>
                    </>
                  )
                }
              />
            )
          })}
        </List>
      )}
      {canWrite && (
        <Button type="button" variant="outline" size="sm" onClick={() => onEdit(null)}>
          <PlusIcon data-icon="inline-start" aria-hidden="true" />
          Add {noun}
        </Button>
      )}
    </div>
  )
}

// Opens an editor dialog for a row, or for a new one with a null item; the dialog stays mounted while it animates out.
function useEditor<T>() {
  const [editing, setEditing] = useState<{ item: T | null; open: boolean; key: number } | null>(null)
  return {
    editing,
    open: (item: T | null) => setEditing(current => ({ item, open: true, key: (current?.key ?? 0) + 1 })),
    close: () => setEditing(current => current && { ...current, open: false }),
  }
}

// Saves to the draft, not the server; Test checks the values in the form, falling back to a saved secret left blank.
function SourceDialog<T>({ title, open, onClose, validate, test, onDone, children, done }: {
  title: string
  open: boolean
  onClose: () => void
  validate: () => T | null
  test: (item: T) => Promise<SourceTestResult | undefined>
  onDone: (item: T) => void
  done: string
  children: ReactNode
}) {
  const [result, setResult] = useState<SourceTestResult>()
  const [testing, setTesting] = useState(false)
  const submit = (event: FormEvent) => {
    // The dialog renders in a portal, but React still bubbles its submit to the settings form behind it.
    event.preventDefault()
    event.stopPropagation()
    const item = validate()
    if (item) {
      onDone(item)
      onClose()
    }
  }
  const check = async () => {
    const item = validate()
    if (!item) return
    setTesting(true)
    setResult(undefined)
    setResult((await test(item).catch((cause: unknown) => ({ ok: false, error: errorMessage(cause) }))) ?? { ok: false })
    setTesting(false)
  }
  return (
    <DialogShell
      open={open}
      onClose={onClose}
      size="sm"
      title={title}
      footer={
        <>
          <Button type="button" variant="outline" className="mr-auto" busy={testing} onClick={() => void check()}>Test</Button>
          <Button type="button" variant="ghost" onClick={onClose}>Cancel</Button>
          <Button type="submit" form="source-dialog">{done}</Button>
        </>
      }
    >
      <form id="source-dialog" className="grid gap-4" noValidate onSubmit={submit} onChange={() => setResult(undefined)}>
        {children}
        <TestResult result={result} />
      </form>
    </DialogShell>
  )
}

function IndexerDialog({ item, open, onClose, onDone }: { item: IndexerDraft | null; open: boolean; onClose: () => void; onDone: (item: IndexerDraft) => void }) {
  const [draft, setDraft] = useState<IndexerDraft>(item ?? { key: newKey(), id: '', name: '', url: '', apiKey: '', enabled: true, categories: [], apiKeyConfigured: false })
  const [categories, setCategories] = useState(draft.categories.join(', '))
  const [errors, setErrors] = useState<{ url?: string; apiKey?: string; categories?: string }>({})
  const patch = (changes: Partial<IndexerDraft>) => setDraft(current => ({ ...current, ...changes }))
  const validate = () => {
    const parsed = parseCategories(categories)
    const url = draft.url.trim()
    const found = {
      url: /^https?:\/\/[^\s?#]+$/.test(url) ? undefined : 'Enter the Newznab API URL, starting with http:// or https://.',
      apiKey: draft.apiKey.trim() || draft.apiKeyConfigured ? undefined : 'Enter the API key from your indexer account.',
      categories: parsed && parsed.every(category => category >= 1000 && category <= 99999) ? undefined : 'Use Newznab category numbers such as 2000 or 5040, separated by commas.',
    }
    setErrors(found)
    if (found.url || found.apiKey || found.categories || !parsed) return null
    return { ...draft, url, name: draft.name.trim() || new URL(url).hostname.replace(/^api\./, ''), categories: parsed }
  }
  return (
    <SourceDialog title={item ? `Edit ${item.name}` : 'Add indexer'} done={item ? 'Done' : 'Add indexer'} open={open} onClose={onClose} validate={validate} test={testIndexer} onDone={onDone}>
      <Field label="Name" htmlFor="indexer-name">
        <Input id="indexer-name" autoFocus value={draft.name} placeholder="NZBGeek" onChange={event => patch({ name: event.target.value })} />
      </Field>
      <Field label="API URL" htmlFor="indexer-url" hint="The Newznab endpoint, not the website." error={errors.url}>
        <Input id="indexer-url" type="url" spellCheck={false} value={draft.url} placeholder="https://api.nzbgeek.info/api" onChange={event => patch({ url: event.target.value })} />
      </Field>
      <SecretField id="indexer-key" label="API key" configured={draft.apiKeyConfigured} value={draft.apiKey} onChange={apiKey => patch({ apiKey })} />
      {errors.apiKey && <p role="alert" className="-mt-2 text-xs font-medium text-destructive">{errors.apiKey}</p>}
      <Field label="Categories" htmlFor="indexer-categories" hint="Leave empty for all movies (2000) and TV (5000)." error={errors.categories}>
        <Input id="indexer-categories" inputMode="numeric" value={categories} placeholder="2040, 5040" onChange={event => setCategories(event.target.value)} />
      </Field>
      <Switch label="Search this indexer" checked={draft.enabled} onChange={enabled => patch({ enabled })} />
    </SourceDialog>
  )
}

function ServerDialog({ item, open, onClose, onDone }: { item: ServerDraft | null; open: boolean; onClose: () => void; onDone: (item: ServerDraft) => void }) {
  const initial = item ?? { key: newKey(), id: '', name: '', host: '', port: 563, tls: true, username: '', password: '', connections: 8, backup: false, enabled: true, passwordConfigured: false }
  const [draft, setDraft] = useState<Omit<ServerDraft, 'port' | 'connections'> & { port: number | null; connections: number | null }>(initial)
  const [errors, setErrors] = useState<{ host?: string; port?: string; connections?: string; password?: string }>({})
  const patch = (changes: Partial<typeof draft>) => setDraft(current => ({ ...current, ...changes }))
  const validate = () => {
    const host = draft.host.trim()
    const { port, connections } = draft
    const found = {
      host: host && !/[\s/@]/.test(host) ? undefined : 'Enter the server’s host name, without a port or protocol.',
      port: port && port >= 1 && port <= 65535 ? undefined : 'Enter a port from 1 to 65535.',
      connections: connections && connections >= 1 && connections <= 100 ? undefined : 'Enter 1 to 100 connections.',
      password: !draft.username.trim() || draft.password || draft.passwordConfigured ? undefined : 'Enter the password for this username.',
    }
    setErrors(found)
    if (found.host || found.port || found.connections || found.password || !port || !connections) return null
    return { ...draft, host, port, connections, name: draft.name.trim() || host, username: draft.username.trim() }
  }
  return (
    <SourceDialog title={item ? `Edit ${item.name}` : 'Add news server'} done={item ? 'Done' : 'Add server'} open={open} onClose={onClose} validate={validate} test={testServer} onDone={onDone}>
      <Field label="Name" htmlFor="server-name">
        <Input id="server-name" autoFocus value={draft.name} placeholder="Frugal Usenet" onChange={event => patch({ name: event.target.value })} />
      </Field>
      <div className="grid grid-cols-[minmax(0,1fr)_6.5rem] gap-4">
        <Field label="Host" htmlFor="server-host" error={errors.host}>
          <Input id="server-host" spellCheck={false} value={draft.host} placeholder="news.frugalusenet.com" onChange={event => patch({ host: event.target.value })} />
        </Field>
        <Field label="Port" htmlFor="server-port" error={errors.port}>
          <NumberInput id="server-port" min={1} max={65535} value={draft.port} onChange={port => patch({ port })} />
        </Field>
      </div>
      <Switch label="TLS" description="Encrypt the connection and verify the server’s certificate." checked={draft.tls} onChange={tls => patch({ tls, port: draft.port === (tls ? 119 : 563) ? (tls ? 563 : 119) : draft.port })} />
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Username" htmlFor="server-username">
          <Input id="server-username" autoComplete="off" spellCheck={false} value={draft.username} onChange={event => patch({ username: event.target.value })} />
        </Field>
        <SecretField id="server-password" label="Password" configured={draft.passwordConfigured} value={draft.password} onChange={password => patch({ password })} />
      </div>
      {errors.password && <p role="alert" className="-mt-2 text-xs font-medium text-destructive">{errors.password}</p>}
      <Field label="Connections" htmlFor="server-connections" hint="Your plan’s limit." error={errors.connections} className="max-w-40">
        <NumberInput id="server-connections" min={1} max={100} value={draft.connections} onChange={connections => patch({ connections })} />
      </Field>
      <Switch label="Backup account" description="Only fetches articles the other servers are missing, such as a block account." checked={draft.backup} onChange={backup => patch({ backup })} />
      <Switch label="Use this server" checked={draft.enabled} onChange={enabled => patch({ enabled })} />
    </SourceDialog>
  )
}

function SubtitleProviderDialog({ item, types, open, onClose, onDone }: { item: SubtitleProviderDraft | null; types: SubtitleProviderType[]; open: boolean; onClose: () => void; onDone: (item: SubtitleProviderDraft) => void }) {
  const blank = (type?: SubtitleProviderType): SubtitleProviderDraft => ({ key: newKey(), id: '', name: '', type: type?.id ?? '', enabled: true, settings: {} })
  const [draft, setDraft] = useState(item ?? blank(types[0]))
  const [missing, setMissing] = useState('')
  const type = types.find(candidate => candidate.id === draft.type)
  const setting = (key: string, value: string) => setDraft(current => ({ ...current, settings: { ...current.settings, [key]: value } }))
  const validate = () => {
    const field = missingField(draft, type)
    setMissing(field ? `Enter the ${field.label}.` : type ? '' : 'Choose a provider type.')
    if (field || !type) return null
    return { ...draft, name: draft.name.trim() || type.name }
  }
  return (
    <SourceDialog title={item ? `Edit ${item.name}` : 'Add subtitle provider'} done={item ? 'Done' : 'Add provider'} open={open} onClose={onClose} validate={validate} test={testSubtitleProvider} onDone={onDone}>
      {item ? (
        <p className="text-[13px] text-muted-foreground">{type?.description}</p>
      ) : (
        <Field label="Provider" htmlFor="subtitle-provider-type" hint={type?.description}>
          <Select id="subtitle-provider-type" className="w-full" value={draft.type} onChange={event => setDraft({ ...blank(types.find(candidate => candidate.id === event.target.value)), key: draft.key })}>
            {types.map(candidate => <option key={candidate.id} value={candidate.id}>{candidate.name} · {coverage(candidate)}</option>)}
          </Select>
        </Field>
      )}
      <Field label="Name" htmlFor="subtitle-provider-name">
        <Input id="subtitle-provider-name" autoFocus={Boolean(item)} value={draft.name} placeholder={type?.name} onChange={event => setDraft({ ...draft, name: event.target.value })} />
      </Field>
      {type?.fields.map(field => {
        const id = `subtitle-provider-${field.key}`
        const value = draft.settings[field.key] ?? ''
        return field.secret ? (
          <SecretField key={field.key} id={id} label={field.label} configured={Boolean(draft.secretsSet?.includes(field.key))} value={value} onChange={next => setting(field.key, next)} />
        ) : (
          <Field key={field.key} label={field.label} htmlFor={id}>
            <Input id={id} autoComplete="off" spellCheck={false} value={value} placeholder={field.default} onChange={event => setting(field.key, event.target.value)} />
          </Field>
        )
      })}
      {missing && <p role="alert" className="-mt-2 text-xs font-medium text-destructive">{missing}</p>}
      <Switch label="Search this provider" checked={draft.enabled} onChange={enabled => setDraft({ ...draft, enabled })} />
    </SourceDialog>
  )
}

export function SubtitleProviderList({ items, types, canWrite, onChange }: { items: SubtitleProviderDraft[]; types: SubtitleProviderType[]; canWrite: boolean; onChange: (items: SubtitleProviderDraft[]) => void }) {
  const editor = useEditor<SubtitleProviderDraft>()
  const describe = (item: SubtitleProviderDraft) => {
    const type = types.find(candidate => candidate.id === item.type)
    const field = missingField(item, type)
    return [coverage(type), field && <StatusLabel state={{ label: `Needs ${field.label}`, tone: 'signal' }} />, ...subtitleHealth(item.status)]
  }
  return (
    <>
      <SourceList
        items={items}
        noun="provider"
        empty="No subtitle providers yet. Add one to search and download subtitles."
        canWrite={canWrite}
        describe={describe}
        test={testSubtitleProvider}
        onEdit={editor.open}
        onChange={onChange}
      />
      {editor.editing && (
        <SubtitleProviderDialog
          key={editor.editing.key}
          item={editor.editing.item}
          types={types}
          open={editor.editing.open}
          onClose={editor.close}
          onDone={item => onChange(items.some(other => other.key === item.key) ? items.map(other => (other.key === item.key ? item : other)) : [...items, item])}
        />
      )}
    </>
  )
}

export function IndexerList({ items, canWrite, onChange }: { items: IndexerDraft[]; canWrite: boolean; onChange: (items: IndexerDraft[]) => void }) {
  const editor = useEditor<IndexerDraft>()
  const categories = (item: IndexerDraft) => (item.categories.length ? `Categories ${item.categories.join(', ')}` : '')
  return (
    <>
      <SourceList
        items={items}
        noun="indexer"
        empty="No indexers yet. Add a Newznab indexer to search Usenet."
        canWrite={canWrite}
        describe={item => [item.url.replace(/^https?:\/\//, ''), categories(item), ...indexerHealth(item.status)]}
        test={testIndexer}
        onEdit={editor.open}
        onChange={onChange}
      />
      {editor.editing && (
        <IndexerDialog
          key={editor.editing.key}
          item={editor.editing.item}
          open={editor.editing.open}
          onClose={editor.close}
          onDone={item => onChange(items.some(other => other.key === item.key) ? items.map(other => (other.key === item.key ? item : other)) : [...items, item])}
        />
      )}
    </>
  )
}

export function ServerList({ items, canWrite, onChange }: { items: ServerDraft[]; canWrite: boolean; onChange: (items: ServerDraft[]) => void }) {
  const editor = useEditor<ServerDraft>()
  return (
    <>
      <SourceList
        items={items}
        noun="server"
        empty="No news servers yet. Add your Usenet provider’s server."
        canWrite={canWrite}
        describe={item => [`${item.host}:${item.port}`, item.tls ? 'TLS' : 'Unencrypted', `${item.connections} connections`, item.backup && 'Backup']}
        test={testServer}
        onEdit={editor.open}
        onChange={onChange}
      />
      {editor.editing && (
        <ServerDialog
          key={editor.editing.key}
          item={editor.editing.item}
          open={editor.editing.open}
          onClose={editor.close}
          onDone={item => onChange(items.some(other => other.key === item.key) ? items.map(other => (other.key === item.key ? item : other)) : [...items, item])}
        />
      )}
    </>
  )
}
