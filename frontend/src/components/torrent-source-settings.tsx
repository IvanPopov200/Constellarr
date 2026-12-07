import { useState } from 'react'
import type { FormEvent } from 'react'
import { KeyRoundIcon, ListFilterIcon, LockKeyholeIcon, PencilIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { PrivateIndexerPicker, PrivateTrackerDialog } from '@/components/private-indexer-picker'
import { PublicIndexerPicker } from '@/components/public-indexer-picker'
import { isProwlarrFeed } from '@/lib/prowlarr-feed'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, SkeletonRows, Spinner } from '@/components/ui/feedback'
import { Disclosure } from '@/components/ui/disclosure'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { torrentsApi, type PublicIndexer, type TorrentSource, type TorrentSourceInput } from '@/lib/torrents-api'
import { holdFocus, useRowAction } from '@/lib/use-downloads'
import { RowAction } from '@/components/download-row'
import { formatAge, formatUntil } from '@/lib/format'
import { formatRatio, formatSeedTime, parseCategories, sentence } from '@/components/torrents-shared'
import { SeedTimeInput } from '@/components/torrents-seed-time'

export type TorrentSourceSettingsProps = {
  sources: TorrentSource[] | null
  sourcesError: string | null
  canWrite: boolean
  onSourcesChanged: () => void
}

// The form always holds every field the server reads, with a minimum seeder count.
type Draft = TorrentSourceInput & Required<Pick<TorrentSourceInput, 'name' | 'url' | 'enabled' | 'seedRatioLimit' | 'seedTimeLimitMinutes'>> & { minSeeders: number }

function SourceDialog({ source, bridge, open, onClose, onSaved }: { source: TorrentSource | null; bridge?: PublicIndexer; open: boolean; onClose: () => void; onSaved: () => void }) {
  const builtIn = Boolean(source?.definitionId)
  const [draft, setDraft] = useState<Draft>({
    definitionId: source?.definitionId,
    name: source?.name ?? bridge?.name ?? '',
    url: source?.url ?? '',
    apiKey: '',
    categories: [],
    enabled: source?.enabled ?? true,
    seedRatioLimit: source?.seedRatioLimit ?? null,
    seedTimeLimitMinutes: source?.seedTimeLimitMinutes ?? null,
    minSeeders: source?.minSeeders ?? 1,
  })
  const [categories, setCategories] = useState(source?.categories?.join(', ') ?? '')
  const [errors, setErrors] = useState<{ name?: string; url?: string; apiKey?: string; categories?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    const parsed = parseCategories(categories)
    const found = {
      name: draft.name.trim() ? undefined : 'Enter a name.',
      url: bridge && !isProwlarrFeed(draft.url) ? 'Paste the per-indexer Torznab URL from Prowlarr, ending in /<indexer ID>/api.' :
        !builtIn && !/^https?:\/\/\S+$/.test(draft.url.trim()) ? 'Enter the Torznab URL, starting with http:// or https://.' : undefined,
      apiKey: bridge && !draft.apiKey?.trim() ? 'Enter the API key from your Prowlarr instance.' : undefined,
      categories: parsed ? undefined : 'Use category numbers separated by commas.',
    }
    setErrors(found)
    if (found.name || found.url || found.apiKey || !parsed) return
    setBusy(true)
    try {
      const input = { ...draft, name: draft.name.trim(), url: draft.url.trim(), apiKey: builtIn ? undefined : draft.apiKey?.trim(), categories: builtIn ? [] : parsed }
      if (source) await torrentsApi.updateSource(source.id, input)
      else await torrentsApi.createSource(input)
      onSaved()
      toast(source ? 'Source saved' : `Added ${input.name}`, { tone: 'success' })
      onClose()
    } catch (cause) {
      setErrors({ form: errorMessage(cause) })
    } finally {
      setBusy(false)
    }
  }

  return (
    <DialogShell
      open={open}
      onClose={() => !busy && onClose()}
      size="sm"
      title={source ? `Edit ${source.name}` : bridge ? `Connect ${bridge.name}` : 'Add Torznab source'}
      description={bridge ? `In your Prowlarr instance, enable ${bridge.name} and copy its Torznab feed address.` : undefined}
      footer={
        <>
          <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form="torznab-source" busy={busy}>
            {source ? 'Save' : 'Add source'}
          </Button>
        </>
      }
    >
      <form id="torznab-source" className="grid gap-4" onSubmit={submit} noValidate>
        {errors.form && <ErrorNote>{errors.form}</ErrorNote>}
        <Field label="Name" htmlFor="torznab-name" error={errors.name}>
          <Input id="torznab-name" autoFocus value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder="Prowlarr" />
        </Field>
        {source?.managed ? null : builtIn ? (
          <Field label="Built-in source">
            <Input readOnly value={source?.url ?? ''} />
          </Field>
        ) : (
          <>
            <Field label="Torznab URL" htmlFor="torznab-url" error={errors.url} hint={bridge ? 'Use the feed address for this indexer, such as http://prowlarr:9696/1/api.' : undefined}>
              <Input id="torznab-url" type="url" value={draft.url} onChange={(event) => setDraft({ ...draft, url: event.target.value })} placeholder="http://host:9696/1/api" spellCheck={false} />
            </Field>
            <Field label={bridge ? 'Prowlarr API key' : 'API key'} htmlFor="torznab-key" error={errors.apiKey} hint={source?.apiKeyConfigured ? 'Leave empty to keep the saved key.' : undefined}>
              <Input id="torznab-key" type="password" autoComplete="off" value={draft.apiKey ?? ''} onChange={(event) => setDraft({ ...draft, apiKey: event.target.value })} />
            </Field>
          </>
        )}
        <Disclosure title="Search and seeding rules">
          {!builtIn && <Field label="Categories" hint="Leave empty to search all." error={errors.categories}>
            <Input inputMode="numeric" value={categories} onChange={(event) => setCategories(event.target.value)} placeholder="2000, 5000" />
          </Field>}
          <Field label="Minimum seeders" hint="Automatic grabs skip releases with fewer. Manual searches show everything.">
            <NumberInput value={draft.minSeeders} onChange={(minSeeders) => setDraft({ ...draft, minSeeders: minSeeders ?? 0 })} min={0} step={1} />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Seed ratio" hint="Empty uses the defaults.">
              <NumberInput value={draft.seedRatioLimit} onChange={(seedRatioLimit) => setDraft({ ...draft, seedRatioLimit })} min={0} step={0.1} placeholder="Default" />
            </Field>
            <Field label="Seed time" hint="Private torrents need both.">
              <SeedTimeInput minutes={draft.seedTimeLimitMinutes} onChange={(seedTimeLimitMinutes) => setDraft({ ...draft, seedTimeLimitMinutes })} preferDays placeholder="Default" />
            </Field>
          </div>
        </Disclosure>
        <Switch label="Search this source" description="Also polled for new releases with the indexer RSS." checked={draft.enabled} onChange={(enabled) => setDraft({ ...draft, enabled })} />
      </form>
    </DialogShell>
  )
}

function SourceRow({ source, canWrite, onEdit, onReconnect, onChanged }: { source: TorrentSource; canWrite: boolean; onEdit: () => void; onReconnect: () => void; onChanged: () => void }) {
  const [pending, run] = useRowAction()
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null)
  const caps = source.caps ?? []
  const overrides = [source.seedRatioLimit !== null && `ratio ${formatRatio(source.seedRatioLimit)}`, source.seedTimeLimitMinutes !== null && formatSeedTime(source.seedTimeLimitMinutes)].filter(Boolean)
  const rssFailing = Boolean(source.rssError && source.rssRetryAt)
  const test = () =>
    void run('test', async () => {
      setResult(null)
      const outcome = await torrentsApi.testSource(source.id)
      setResult(outcome.ok ? { ok: true, text: outcome.caps?.length ? `Responding · ${outcome.caps.join(', ')}` : 'Responding' } : { ok: false, text: sentence(outcome.error || 'The source did not return a response.') })
      if (outcome.ok) onChanged()
    })

  return (
    <li data-row={source.id} className="flex items-start gap-3 py-3">
      <div className="min-w-0 flex-1">
        <p className="text-[14px] font-medium">
          {source.name}
          {!source.enabled && <span className="ml-2 text-[12.5px] font-normal text-faint-foreground">Off</span>}
        </p>
        {!source.managed && <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{source.url}</p>}
        <p className="mt-1 text-[12.5px] text-muted-foreground">
          {[
            source.managed ? 'Private tracker' : source.definitionId ? 'Built in' : source.categories?.length ? `Categories ${source.categories.join(', ')}` : 'All categories',
            `${source.minSeeders === 1 ? '1 seeder' : `${source.minSeeders} seeders`} minimum`,
            overrides.length > 0 && `Seeds to ${overrides.join(' and ')}`,
            !source.managed && source.apiKeyConfigured && 'API key saved',
            !result && caps.length > 0 && caps.join(', '),
          ]
            .filter(Boolean)
            .join(' · ')}
        </p>
        {source.enabled && rssFailing ? (
          <p className="mt-1 text-[12.5px] text-destructive">
            RSS failed: {sentence(source.rssError ?? '')} · retrying {formatUntil(source.rssRetryAt ?? '')}
          </p>
        ) : (
          source.enabled && source.rssCheckedAt && <p className="mt-1 text-[12.5px] text-muted-foreground">RSS checked {formatAge(source.rssCheckedAt)}</p>
        )}
        {result && (
          <p role="status" className={result.ok ? 'mt-1 text-[12.5px] text-success' : 'mt-1 text-[12.5px] text-destructive'}>
            {result.text}
          </p>
        )}
      </div>
      {canWrite && (
        <div className="-my-1 -mr-1.5 flex shrink-0 items-center">
          <Button variant="ghost" size="sm" className="w-[62px]" disabled={pending !== null} onClick={test}>
            {pending === 'test' ? <Spinner className="text-current" /> : 'Test'}
          </Button>
          {source.managed && <RowAction label={`Reconnect ${source.name}`} icon={KeyRoundIcon} onClick={onReconnect} />}
          <RowAction label={`Edit ${source.name}`} icon={PencilIcon} onClick={onEdit} />
          <ConfirmDialog
            trigger={<RowAction label={`Remove ${source.name}`} icon={Trash2Icon} tone="destructive" />}
            title={`Remove ${source.name}?`}
            description={source.managed ? "Its saved tracker credentials will be removed." : "Its saved API key is deleted with it."}
            confirmLabel="Remove source"
            onConfirm={async () => {
              const restore = holdFocus(source.id, 'button')
              await torrentsApi.deleteSource(source.id)
              onChanged()
              toast('Source removed')
              restore()
            }}
          />
        </div>
      )}
    </li>
  )
}

export function TorrentSourceSettings({ sources, sourcesError, canWrite, onSourcesChanged, guided = false }: TorrentSourceSettingsProps & { guided?: boolean }) {
  const [browsing, setBrowsing] = useState<'public' | 'private' | null>(null)
  const [reconnecting, setReconnecting] = useState<{ id: string; name: string } | null>(null)
  const [editing, setEditing] = useState<{ source: TorrentSource | null; bridge?: PublicIndexer; open: boolean; key: number } | null>(null)
  // The dialog stays mounted while closing so it animates out.
  const edit = (source: TorrentSource | null, bridge?: PublicIndexer) => setEditing((current) => ({ source, bridge, open: true, key: (current?.key ?? 0) + 1 }))

  const list = (
    <>
      {sources === null ? (
        sourcesError ? <ErrorNote onRetry={onSourcesChanged}>Could not load sources. {sourcesError}</ErrorNote> : <SkeletonRows rows={2} />
      ) : sources.length === 0 ? (
        !guided && <EmptyState compact title="No torrent indexers yet" className="py-0" />
      ) : (
        <ul className="divide-y divide-border border-y border-border">
          {sources.map((source) => (
            <SourceRow key={source.id} source={source} canWrite={canWrite} onEdit={() => edit(source)}
              onReconnect={() => { if (source.definitionId) setReconnecting({ id: source.definitionId, name: source.name }) }} onChanged={onSourcesChanged} />
          ))}
        </ul>
      )}
      {canWrite && (
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setBrowsing('public')}>
            <ListFilterIcon data-icon="inline-start" aria-hidden="true" />Browse public indexers
          </Button>
          <Button size="sm" variant="outline" onClick={() => setBrowsing('private')}>
            <LockKeyholeIcon data-icon="inline-start" aria-hidden="true" />Browse private trackers
          </Button>
          <Button size="sm" variant="ghost" onClick={() => edit(null)}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />Add custom Torznab feed
          </Button>
        </div>
      )}
    </>
  )
  return (
    <>
      {guided ? <div className="space-y-4">{list}</div> : <SettingsSection title="Torrent indexers" description="Choose a public indexer, sign in to a private tracker, or connect a Torznab feed.">{list}</SettingsSection>}
      {browsing === 'public' && <PublicIndexerPicker sources={sources ?? []} onSaved={onSourcesChanged} onConnect={item => edit(null, item)} onClose={() => setBrowsing(null)} />}
      {browsing === 'private' && <PrivateIndexerPicker sources={sources ?? []} onSaved={() => { onSourcesChanged(); setBrowsing(null) }} onClose={() => setBrowsing(null)} />}
      {reconnecting && <PrivateTrackerDialog tracker={reconnecting} reconnect onSaved={() => { onSourcesChanged(); setReconnecting(null) }} onClose={() => setReconnecting(null)} />}
      {editing && <SourceDialog key={editing.key} source={editing.source} bridge={editing.bridge} open={editing.open} onClose={() => setEditing({ ...editing, open: false })} onSaved={() => { onSourcesChanged(); if (editing.bridge) setBrowsing(null) }} />}
    </>
  )
}
