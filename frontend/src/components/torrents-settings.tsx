import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { FlaskConicalIcon, KeyRoundIcon, MagnetIcon, PencilIcon, PlusIcon, RssIcon, Trash2Icon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, LoadingState } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { SaveBar } from '@/components/ui/save-bar'
import { RowConfirm } from '@/components/download-row'
import { errorMessage, kibPerSecondToMib, mibPerSecondToKib } from '@/lib/api'
import {
  torrentsApi,
  type TorrentSettings,
  type TorrentSource,
  type TorrentSourceInput,
} from '@/lib/torrents-api'
import { parseCategories } from '@/components/torrents-shared'

type Props = {
  sources: TorrentSource[] | null
  canWrite: boolean
  onSourcesChanged: () => void
}

type Editor = { saved: TorrentSettings; form: TorrentSettings; uploadMib: string }

const emptySource: TorrentSourceInput = { name: '', url: '', apiKey: '', categories: [], enabled: true }

const uploadText = (kib: number) => (kib > 0 ? String(Number(kibPerSecondToMib(kib).toFixed(3))) : '')

const engineValues = (settings: TorrentSettings) => ({
  listenPort: settings.listenPort,
  dhtEnabled: settings.dhtEnabled,
  pexEnabled: settings.pexEnabled,
  maxActiveJobs: settings.maxActiveJobs,
  downloadLimitKBps: settings.downloadLimitKBps,
  seedRatioLimit: settings.seedRatioLimit,
  seedTimeLimitMinutes: settings.seedTimeLimitMinutes,
})

const sameEngine = (a: TorrentSettings, b: TorrentSettings) => JSON.stringify(engineValues(a)) === JSON.stringify(engineValues(b))

const loadedEditor = (settings: TorrentSettings): Editor => ({ saved: settings, form: settings, uploadMib: uploadText(settings.uploadLimitKBps) })

export function TorrentSettingsCard({ sources, canWrite, onSourcesChanged }: Props) {
  const [editor, setEditor] = useState<Editor | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)

  const [sourceDraft, setSourceDraft] = useState<TorrentSourceInput>(emptySource)
  const [sourceCategories, setSourceCategories] = useState('')
  const [editingId, setEditingId] = useState<string | null>(null)
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null)
  const [sourceBusy, setSourceBusy] = useState(false)
  const [sourceError, setSourceError] = useState<string | null>(null)
  const [sourceCaps, setSourceCaps] = useState<Record<string, string[]>>({})
  const sourceName = useRef<HTMLInputElement>(null)

  useEffect(() => {
    let stopped = false
    const load = async () => {
      try {
        const loaded = await torrentsApi.settings()
        if (stopped) return
        // Polling must not overwrite edits that have not been saved yet.
        setEditor((current) => {
          if (current === null) return loadedEditor(loaded)
          const untouched = sameEngine(current.form, current.saved) && current.uploadMib === uploadText(current.saved.uploadLimitKBps)
          return untouched ? loadedEditor(loaded) : { ...current, saved: loaded }
        })
        setError(null)
      } catch (cause) {
        if (!stopped) setError(errorMessage(cause))
      }
    }
    void load()
    const timer = window.setInterval(() => void load(), 10_000)
    return () => {
      stopped = true
      window.clearInterval(timer)
    }
  }, [])

  const dirty = editor !== null && (!sameEngine(editor.form, editor.saved) || editor.uploadMib !== uploadText(editor.saved.uploadLimitKBps))

  const patch = (changes: Partial<TorrentSettings>) => {
    setNotice(null)
    setEditor((current) => current && { ...current, form: { ...current.form, ...changes } })
  }

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!editor) return
    const { form, saved, uploadMib } = editor
    setSaving(true)
    setError(null)
    setNotice(null)
    try {
      const result = await torrentsApi.saveSettings({
        ...engineValues(form),
        uploadLimitKBps: uploadMib === uploadText(saved.uploadLimitKBps) ? saved.uploadLimitKBps : mibPerSecondToKib(Number(uploadMib) || 0),
      })
      setEditor(loadedEditor(result))
      setNotice(result.restartRequired ? 'Saved. Restart the server to apply the port or peer discovery change.' : 'Saved.')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  const resetSource = () => {
    setEditingId(null)
    setSourceDraft(emptySource)
    setSourceCategories('')
    setSourceError(null)
  }

  const submitSource = async (event: FormEvent) => {
    event.preventDefault()
    const categories = parseCategories(sourceCategories)
    if (!sourceDraft.name.trim() || !sourceDraft.url.trim()) {
      setSourceError('A name and a Torznab URL are required.')
      return
    }
    if (categories === null) {
      setSourceError('Categories must be whole numbers separated by commas.')
      return
    }
    setSourceBusy(true)
    setSourceError(null)
    try {
      const input = { ...sourceDraft, name: sourceDraft.name.trim(), url: sourceDraft.url.trim(), categories }
      if (editingId) {
        await torrentsApi.updateSource(editingId, input)
      } else {
        await torrentsApi.createSource(input)
      }
      resetSource()
      onSourcesChanged()
    } catch (cause) {
      setSourceError(errorMessage(cause))
    } finally {
      setSourceBusy(false)
    }
  }

  const editSource = (source: TorrentSource) => {
    setEditingId(source.id)
    setSourceDraft({ name: source.name, url: source.url, apiKey: '', categories: source.categories, enabled: source.enabled })
    setSourceCategories(source.categories.join(', '))
    setSourceError(null)
    sourceName.current?.focus()
  }

  const removeSource = async (source: TorrentSource) => {
    setConfirmDeleteId(null)
    try {
      await torrentsApi.deleteSource(source.id)
      if (editingId === source.id) resetSource()
      onSourcesChanged()
    } catch (cause) {
      setSourceError(errorMessage(cause))
    }
  }

  const testSource = async (source: TorrentSource) => {
    setSourceError(null)
    try {
      const result = await torrentsApi.testSource(source.id)
      if (!result.ok) {
        setSourceError(result.error || 'The source did not respond to a capabilities request.')
        return
      }
      setSourceCaps((current) => ({ ...current, [source.id]: result.caps }))
      onSourcesChanged()
    } catch (cause) {
      setSourceError(errorMessage(cause))
    }
  }

  const form = editor?.form
  const restartRequired = editor?.saved.restartRequired

  return (
    <div className="flex flex-col gap-6">
      <form className="flex flex-col gap-4" onSubmit={save}>
        <Card>
          <CardHeader>
            <CardTitle>
              <MagnetIcon aria-hidden="true" />
              Engine settings
            </CardTitle>
            <CardDescription>
              Built-in BitTorrent engine. Downloads are saved to <span className="font-mono text-xs break-all">{editor?.saved.directory || '—'}</span>
            </CardDescription>
            {restartRequired && (
              <CardAction>
                <Badge variant="warning">Restart required</Badge>
              </CardAction>
            )}
          </CardHeader>
          <CardContent className="gap-5">
            {!form && !error && <LoadingState>Loading settings…</LoadingState>}
            {restartRequired && <Callout tone="warning">The listening port or peer discovery change applies after a restart.</Callout>}
            {form && editor && (
              <fieldset disabled={!canWrite} className="grid gap-5">
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="Listening port" hint="Port for incoming peer connections. A change applies after a restart.">
                    <Input type="number" min={1} max={65535} value={form.listenPort} onChange={(event) => patch({ listenPort: Number(event.target.value) })} />
                  </Field>
                  <Field label="Maximum active torrents" hint="Torrents beyond this number wait in the queue.">
                    <Input type="number" min={1} max={20} value={form.maxActiveJobs} onChange={(event) => patch({ maxActiveJobs: Number(event.target.value) })} />
                  </Field>
                </div>

                <div className="grid gap-4 border-t border-border pt-5">
                  <Switch label="Enable DHT" description="Find peers through the distributed network as well as trackers." checked={form.dhtEnabled} onChange={(dhtEnabled) => patch({ dhtEnabled })} />
                  <Switch label="Enable peer exchange" description="Learn about more peers from the peers you are already connected to." checked={form.pexEnabled} onChange={(pexEnabled) => patch({ pexEnabled })} />
                </div>

                <Disclosure title="Advanced limits" description="Upload cap and default seeding rules for new torrents">
                  <div className="grid gap-4 sm:grid-cols-3">
                    <Field label="Upload limit (MiB/s)" hint={`Leave empty for unlimited. Stored as ${mibPerSecondToKib(Number(editor.uploadMib) || 0)} KiB/s.`}>
                      <Input
                        inputMode="decimal"
                        value={editor.uploadMib}
                        onChange={(event) => {
                          setNotice(null)
                          setEditor((current) => current && { ...current, uploadMib: event.target.value })
                        }}
                      />
                    </Field>
                    <Field label="Default seed ratio" hint="0 stops seeding once the download completes.">
                      <Input type="number" min={0} step="0.1" value={form.seedRatioLimit} onChange={(event) => patch({ seedRatioLimit: Number(event.target.value) })} />
                    </Field>
                    <Field label="Default seed time (minutes)" hint="0 means no time limit.">
                      <Input type="number" min={0} value={form.seedTimeLimitMinutes} onChange={(event) => patch({ seedTimeLimitMinutes: Number(event.target.value) })} />
                    </Field>
                  </div>
                </Disclosure>

                <p className="text-xs text-muted-foreground">Download speed caps and schedules are shared with Usenet; change them with Speed &amp; schedule above.</p>
              </fieldset>
            )}
            {!canWrite && <p className="text-xs text-muted-foreground">Your role can view these settings but not change them.</p>}
            {error && <ErrorNote>{error}</ErrorNote>}
          </CardContent>
        </Card>

        {canWrite && form && (dirty || notice) && (
          <SaveBar
            dirty={dirty}
            saving={saving}
            status={!dirty && notice ? notice : undefined}
            onDiscard={() => setEditor((current) => current && loadedEditor(current.saved))}
            saveLabel="Save settings"
          />
        )}
      </form>

      <Card className="gap-0 py-0">
        <CardHeader className="border-b py-4">
          <CardTitle>
            <RssIcon aria-hidden="true" />
            Torznab sources
          </CardTitle>
          <CardDescription>Indexer URLs and API keys stay on the server; API keys are never returned after saving.</CardDescription>
        </CardHeader>

        {sources === null ? (
          <LoadingState className="px-5 py-4">Loading sources…</LoadingState>
        ) : sources.length === 0 ? (
          <div className="p-4">
            <EmptyState compact icon={RssIcon} title="No sources yet" description="Add a Torznab indexer, such as Prowlarr or Jackett, to search for torrents." />
          </div>
        ) : (
          <ul className="divide-y divide-border">
            {sources.map((source) => (
              <li key={source.id} className="space-y-3 px-5 py-3.5">
                <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
                  <div className="min-w-0 flex-1 basis-64 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="text-sm font-medium">{source.name}</p>
                      <Badge variant={source.enabled ? 'success' : 'neutral'}>{source.enabled ? 'Enabled' : 'Disabled'}</Badge>
                      {source.apiKeyConfigured && (
                        <Badge variant="outline">
                          <KeyRoundIcon aria-hidden="true" />
                          API key saved
                        </Badge>
                      )}
                    </div>
                    <p className="font-mono text-xs break-all text-muted-foreground">{source.url}</p>
                    <p className="text-xs text-muted-foreground">
                      Categories: {source.categories.length > 0 ? source.categories.join(', ') : 'all'}
                      {sourceCaps[source.id]?.length ? ` · Capabilities: ${sourceCaps[source.id].join(', ')}` : ''}
                    </p>
                  </div>
                  {canWrite && (
                    <div className="flex items-center gap-1">
                      <Button size="sm" variant="outline" onClick={() => void testSource(source)}>
                        <FlaskConicalIcon data-icon="inline-start" aria-hidden="true" />
                        Test
                      </Button>
                      <Button size="icon-sm" variant="ghost" aria-label={`Edit ${source.name}`} title="Edit" onClick={() => editSource(source)}>
                        <PencilIcon aria-hidden="true" />
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        aria-label={`Remove ${source.name}`}
                        title="Remove"
                        aria-expanded={confirmDeleteId === source.id}
                        className="hover:bg-destructive/12 hover:text-destructive"
                        onClick={() => setConfirmDeleteId(source.id)}
                      >
                        <Trash2Icon aria-hidden="true" />
                      </Button>
                    </div>
                  )}
                </div>
                {canWrite && confirmDeleteId === source.id && (
                  <RowConfirm
                    label={`Confirm removing ${source.name}`}
                    actions={
                      <>
                        <Button size="sm" variant="destructive" onClick={() => void removeSource(source)}>
                          Remove indexer
                        </Button>
                        <Button size="sm" variant="ghost" autoFocus onClick={() => setConfirmDeleteId(null)}>
                          Keep indexer
                        </Button>
                      </>
                    }
                  >
                    Remove the indexer “{source.name}”? Its saved API key is deleted with it.
                  </RowConfirm>
                )}
              </li>
            ))}
          </ul>
        )}

        {sourceError && (
          <div className="border-t border-border px-5 py-3">
            <ErrorNote>{sourceError}</ErrorNote>
          </div>
        )}

        {canWrite ? (
          <form className="space-y-4 border-t border-border px-5 py-5" onSubmit={submitSource}>
            <div className="space-y-0.5">
              <h3 className="font-heading text-sm font-semibold">{editingId ? 'Edit source' : 'Add a source'}</h3>
              <p className="text-xs text-muted-foreground">Any Torznab-compatible indexer works, including the ones Prowlarr and Jackett expose.</p>
            </div>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Name">
                <Input ref={sourceName} value={sourceDraft.name} onChange={(event) => setSourceDraft({ ...sourceDraft, name: event.target.value })} placeholder="Prowlarr" />
              </Field>
              <Field label="Torznab URL">
                <Input value={sourceDraft.url} onChange={(event) => setSourceDraft({ ...sourceDraft, url: event.target.value })} placeholder="http://host:9696/1/api" />
              </Field>
              <Field label="API key" hint={editingId ? 'Leave blank to keep the saved key.' : undefined}>
                <Input
                  type="password"
                  autoComplete="off"
                  value={sourceDraft.apiKey ?? ''}
                  onChange={(event) => setSourceDraft({ ...sourceDraft, apiKey: event.target.value })}
                  placeholder={editingId ? 'Leave blank to keep the saved key' : 'Indexer API key'}
                />
              </Field>
              <Field label="Categories" hint="Category numbers separated by commas. Leave empty to search all.">
                <Input value={sourceCategories} onChange={(event) => setSourceCategories(event.target.value)} placeholder="2000, 5000" />
              </Field>
            </div>
            <Switch label="Enabled" description="Disabled sources are skipped when searching." checked={sourceDraft.enabled} onChange={(enabled) => setSourceDraft({ ...sourceDraft, enabled })} />
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" size="sm" variant="outline" disabled={sourceBusy}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                {editingId ? 'Save source' : 'Add source'}
              </Button>
              {editingId && (
                <Button type="button" size="sm" variant="ghost" onClick={resetSource}>
                  Cancel
                </Button>
              )}
            </div>
          </form>
        ) : (
          <p className="border-t border-border px-5 py-4 text-xs text-muted-foreground">Your role can view indexers but not add or change them.</p>
        )}
      </Card>
    </div>
  )
}
