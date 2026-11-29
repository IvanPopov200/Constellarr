import { useState } from 'react'
import type { FormEvent } from 'react'
import { PencilIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, EmptyState, ErrorNote, SkeletonRows, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { errorMessage, kibPerSecondToMib, mibPerSecondToKib } from '@/lib/api'
import { torrentsApi, type TorrentSettings, type TorrentSource, type TorrentSourceInput } from '@/lib/torrents-api'
import { holdFocus, usePoll, useRowAction } from '@/lib/use-downloads'
import { RowAction } from '@/components/download-row'
import { formatAge, formatUntil } from '@/lib/format'
import { formatRatio, formatSeedTime, parseCategories, sentence, zeroLimitHint } from '@/components/torrents-shared'
import { SeedTimeInput } from '@/components/torrents-seed-time'

type Props = {
  sources: TorrentSource[] | null
  sourcesError: string | null
  canWrite: boolean
  onSourcesChanged: () => void
}

type Draft = {
  listenPort: number | null
  maxActiveJobs: number | null
  dhtEnabled: boolean
  pexEnabled: boolean
  uploadMib: number | null
  seedRatioLimit: number | null
  seedTimeLimitMinutes: number | null
  privateSeedRatioLimit: number | null
  privateSeedTimeLimitMinutes: number | null
}

const draftOf = (settings: TorrentSettings): Draft => ({
  listenPort: settings.listenPort,
  maxActiveJobs: settings.maxActiveJobs,
  dhtEnabled: settings.dhtEnabled,
  pexEnabled: settings.pexEnabled,
  uploadMib: settings.uploadLimitKBps > 0 ? Number(kibPerSecondToMib(settings.uploadLimitKBps).toFixed(2)) : null,
  seedRatioLimit: settings.seedRatioLimit,
  seedTimeLimitMinutes: settings.seedTimeLimitMinutes,
  privateSeedRatioLimit: settings.privateSeedRatioLimit,
  privateSeedTimeLimitMinutes: settings.privateSeedTimeLimitMinutes,
})

const same = (a: Draft, b: Draft) => JSON.stringify(a) === JSON.stringify(b)

function SourceDialog({ source, open, onClose, onSaved }: { source: TorrentSource | null; open: boolean; onClose: () => void; onSaved: () => void }) {
  const [draft, setDraft] = useState<TorrentSourceInput>({
    name: source?.name ?? '',
    url: source?.url ?? '',
    apiKey: '',
    categories: [],
    enabled: source?.enabled ?? true,
    seedRatioLimit: source?.seedRatioLimit ?? null,
    seedTimeLimitMinutes: source?.seedTimeLimitMinutes ?? null,
    minSeeders: source?.minSeeders ?? 1,
  })
  const [categories, setCategories] = useState(source?.categories.join(', ') ?? '')
  const [errors, setErrors] = useState<{ name?: string; url?: string; categories?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    const parsed = parseCategories(categories)
    const found = {
      name: draft.name.trim() ? undefined : 'Enter a name.',
      url: /^https?:\/\/\S+$/.test(draft.url.trim()) ? undefined : 'Enter the Torznab URL, starting with http:// or https://.',
      categories: parsed ? undefined : 'Use category numbers separated by commas.',
    }
    setErrors(found)
    if (found.name || found.url || !parsed) return
    setBusy(true)
    try {
      const input = { ...draft, name: draft.name.trim(), url: draft.url.trim(), categories: parsed }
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
      title={source ? `Edit ${source.name}` : 'Add Torznab source'}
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
        <Field label="Name" error={errors.name}>
          <Input autoFocus value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder="Prowlarr" />
        </Field>
        <Field label="Torznab URL" error={errors.url}>
          <Input type="url" value={draft.url} onChange={(event) => setDraft({ ...draft, url: event.target.value })} placeholder="http://host:9696/1/api" spellCheck={false} />
        </Field>
        <Field label="API key" hint={source?.apiKeyConfigured ? 'Leave empty to keep the saved key.' : undefined}>
          <Input type="password" autoComplete="off" value={draft.apiKey ?? ''} onChange={(event) => setDraft({ ...draft, apiKey: event.target.value })} />
        </Field>
        <Field label="Categories" hint="Leave empty to search all." error={errors.categories}>
          <Input inputMode="numeric" value={categories} onChange={(event) => setCategories(event.target.value)} placeholder="2000, 5000" />
        </Field>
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
        <Switch label="Search this source" description="Also polled for new releases with the indexer RSS." checked={draft.enabled} onChange={(enabled) => setDraft({ ...draft, enabled })} />
      </form>
    </DialogShell>
  )
}

function SourceRow({ source, canWrite, onEdit, onChanged }: { source: TorrentSource; canWrite: boolean; onEdit: () => void; onChanged: () => void }) {
  const [pending, run] = useRowAction()
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null)
  const caps = source.caps ?? []
  const overrides = [source.seedRatioLimit !== null && `ratio ${formatRatio(source.seedRatioLimit)}`, source.seedTimeLimitMinutes !== null && formatSeedTime(source.seedTimeLimitMinutes)].filter(Boolean)
  const rssFailing = Boolean(source.rssError && source.rssRetryAt)
  const test = () =>
    void run('test', async () => {
      setResult(null)
      const outcome = await torrentsApi.testSource(source.id)
      setResult(outcome.ok ? { ok: true, text: outcome.caps.length ? `Responding · ${outcome.caps.join(', ')}` : 'Responding' } : { ok: false, text: sentence(outcome.error || 'No response to the capabilities request.') })
      if (outcome.ok) onChanged()
    })

  return (
    <li data-row={source.id} className="flex items-start gap-3 py-3">
      <div className="min-w-0 flex-1">
        <p className="text-[14px] font-medium">
          {source.name}
          {!source.enabled && <span className="ml-2 text-[12.5px] font-normal text-faint-foreground">Off</span>}
        </p>
        <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{source.url}</p>
        <p className="mt-1 text-[12.5px] text-muted-foreground">
          {[
            source.categories.length > 0 ? `Categories ${source.categories.join(', ')}` : 'All categories',
            `${source.minSeeders === 1 ? '1 seeder' : `${source.minSeeders} seeders`} minimum`,
            overrides.length > 0 && `Seeds to ${overrides.join(' and ')}`,
            source.apiKeyConfigured && 'API key saved',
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
          <RowAction label={`Edit ${source.name}`} icon={PencilIcon} onClick={onEdit} />
          <ConfirmDialog
            trigger={<RowAction label={`Remove ${source.name}`} icon={Trash2Icon} tone="destructive" />}
            title={`Remove ${source.name}?`}
            description="Its saved API key is deleted with it."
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

export function TorrentSettingsCard({ sources, sourcesError, canWrite, onSourcesChanged }: Props) {
  const settings = usePoll(torrentsApi.settings, () => 30_000)
  const [base, setBase] = useState<TorrentSettings | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [attempted, setAttempted] = useState(false)
  const [saving, setSaving] = useState(false)
  const [editing, setEditing] = useState<{ source: TorrentSource | null; open: boolean; key: number } | null>(null)
  // The dialog stays mounted while closing so it animates out.
  const edit = (source: TorrentSource | null) => setEditing((current) => ({ source, open: true, key: (current?.key ?? 0) + 1 }))

  const dirty = Boolean(base && draft && !same(draft, draftOf(base)))
  // Adopt fresh server values unless the form holds unsaved edits.
  if (settings.data && settings.data !== base) {
    setBase(settings.data)
    if (!dirty) setDraft(draftOf(settings.data))
  }

  const issues = draft && {
    listenPort: draft.listenPort === null || draft.listenPort < 1 || draft.listenPort > 65535 ? 'Enter a port from 1 to 65535.' : undefined,
    maxActiveJobs: draft.maxActiveJobs === null || draft.maxActiveJobs < 1 ? 'Enter at least 1.' : undefined,
    privateSeedRatioLimit: draft.privateSeedRatioLimit === null ? 'Enter a ratio, 0 or more.' : undefined,
    privateSeedTimeLimitMinutes: draft.privateSeedTimeLimitMinutes === null ? 'Enter a time, 0 or more.' : undefined,
  }
  const shown = attempted ? issues : null

  const patch = (changes: Partial<Draft>) => setDraft((current) => current && { ...current, ...changes })

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!draft || !base) return
    setAttempted(true)
    if (issues && Object.values(issues).some(Boolean)) return
    setSaving(true)
    try {
      const saved = await torrentsApi.saveSettings({
        listenPort: draft.listenPort ?? base.listenPort,
        maxActiveJobs: draft.maxActiveJobs ?? base.maxActiveJobs,
        dhtEnabled: draft.dhtEnabled,
        pexEnabled: draft.pexEnabled,
        downloadLimitKBps: base.downloadLimitKBps,
        uploadLimitKBps: draft.uploadMib ? mibPerSecondToKib(draft.uploadMib) : 0,
        seedRatioLimit: draft.seedRatioLimit ?? 0,
        seedTimeLimitMinutes: draft.seedTimeLimitMinutes ?? 0,
        privateSeedRatioLimit: draft.privateSeedRatioLimit ?? base.privateSeedRatioLimit,
        privateSeedTimeLimitMinutes: draft.privateSeedTimeLimitMinutes ?? base.privateSeedTimeLimitMinutes,
      })
      // The poll keeps the pre-save values until its next run; replacing them stops the form reverting.
      settings.setData(saved)
      setBase(saved)
      setDraft(draftOf(saved))
      setAttempted(false)
      toast(saved.restartRequired ? 'Saved. Restart the server to apply the port or peer discovery change.' : 'Torrent settings saved', { tone: 'success' })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setSaving(false)
    }
  }

  return (
    <div>
      <form onSubmit={save}>
        {base?.restartRequired && (
          <Callout tone="warning" className="mb-4">
            Restart the server to apply the new port or peer discovery setting.
          </Callout>
        )}
        {!draft ? (
          settings.error ? <ErrorNote onRetry={settings.refresh}>Could not load torrent settings. {settings.error}</ErrorNote> : <SkeletonRows rows={3} />
        ) : (
          <fieldset disabled={!canWrite} className="min-w-0">
            <SettingsSection title="Connections" description="The upload limit covers every torrent. Download caps and schedules are shared with Usenet under Speed & schedule.">
              {base?.directory && (
                <p className="text-[13px] text-muted-foreground">
                  Saves to <span className="font-mono text-xs break-all text-foreground/90">{base.directory}</span>
                </p>
              )}
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label="Listening port" hint="Applies after a restart." error={shown?.listenPort}>
                  <NumberInput value={draft.listenPort} onChange={(listenPort) => patch({ listenPort })} min={1} max={65535} step={1} />
                </Field>
                <Field label="Downloads at once" hint="Seeding torrents do not count." error={shown?.maxActiveJobs}>
                  <NumberInput value={draft.maxActiveJobs} onChange={(maxActiveJobs) => patch({ maxActiveJobs })} min={1} max={20} step={1} />
                </Field>
                <Field label="Upload limit" hint="Empty means no limit.">
                  <NumberInput value={draft.uploadMib} onChange={(uploadMib) => patch({ uploadMib })} min={0} step={0.1} suffix="MB/s" />
                </Field>
              </div>
              <Switch label="DHT" description="Find peers without a tracker." checked={draft.dhtEnabled} onChange={(dhtEnabled) => patch({ dhtEnabled })} />
              <Switch label="Peer exchange" description="Learn about peers from connected peers." checked={draft.pexEnabled} onChange={(pexEnabled) => patch({ pexEnabled })} />
            </SettingsSection>
            <SettingsSection title="Public torrents" description="Public torrents stop seeding at whichever limit they reach first. With both at 0, seeding stops when the download finishes.">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Stop at ratio" hint={zeroLimitHint.either}>
                  <NumberInput value={draft.seedRatioLimit} onChange={(seedRatioLimit) => patch({ seedRatioLimit })} min={0} step={0.1} />
                </Field>
                <Field label="Or after" hint={zeroLimitHint.either}>
                  <SeedTimeInput minutes={draft.seedTimeLimitMinutes} onChange={(seedTimeLimitMinutes) => patch({ seedTimeLimitMinutes })} />
                </Field>
              </div>
            </SettingsSection>
            <SettingsSection title="Private trackers" description="Private torrents seed until both are reached, so a quick ratio never ends seeding early. Sources and single torrents can override this.">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Seed until ratio" hint={zeroLimitHint.both} error={shown?.privateSeedRatioLimit}>
                  <NumberInput value={draft.privateSeedRatioLimit} onChange={(privateSeedRatioLimit) => patch({ privateSeedRatioLimit })} min={0} step={0.1} />
                </Field>
                <Field label="And at least" hint="Trackers often ask for 3 to 14 days." error={shown?.privateSeedTimeLimitMinutes}>
                  <SeedTimeInput minutes={draft.privateSeedTimeLimitMinutes} onChange={(privateSeedTimeLimitMinutes) => patch({ privateSeedTimeLimitMinutes })} preferDays />
                </Field>
              </div>
              {draft.privateSeedRatioLimit === 0 && draft.privateSeedTimeLimitMinutes === 0 && (
                <Callout tone="warning">Private torrents will stop seeding as soon as they finish, which most trackers count as a hit-and-run.</Callout>
              )}
            </SettingsSection>
          </fieldset>
        )}
        {canWrite && dirty && <SaveBar dirty saving={saving} onDiscard={() => base && setDraft(draftOf(base))} saveLabel="Save settings" className="mb-2" />}
      </form>

      <SettingsSection title="Torznab sources" description="Indexers searched from the Search tab and polled for automatic grabs. API keys stay on the server.">
        {sources === null ? (
          sourcesError ? <ErrorNote onRetry={onSourcesChanged}>Could not load sources. {sourcesError}</ErrorNote> : <SkeletonRows rows={2} />
        ) : sources.length === 0 ? (
          <EmptyState compact title="No sources yet" description="Add Prowlarr, Jackett or any Torznab indexer to search for torrents." className="py-0" />
        ) : (
          <ul className="divide-y divide-border border-y border-border">
            {sources.map((source) => (
              <SourceRow key={source.id} source={source} canWrite={canWrite} onEdit={() => edit(source)} onChanged={onSourcesChanged} />
            ))}
          </ul>
        )}
        {canWrite && (
          <Button size="sm" variant="outline" onClick={() => edit(null)}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            Add source
          </Button>
        )}
      </SettingsSection>

      {editing && <SourceDialog key={editing.key} source={editing.source} open={editing.open} onClose={() => setEditing({ ...editing, open: false })} onSaved={onSourcesChanged} />}
    </div>
  )
}
