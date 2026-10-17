import { useEffect, useState, type FormEvent } from 'react'
import { DownloadIcon, HardDriveIcon, RadioIcon, RefreshCwIcon, SearchIcon, ShieldAlertIcon, ShieldCheckIcon } from 'lucide-react'
import { MovieConfiguration } from '@/components/movie-configuration'
import { CardHeading, ConfiguredBadge, SecretField, TestResult } from '@/components/settings-shared'
import { SaveBar } from '@/components/ui/save-bar'
import { TVConfiguration } from '@/components/tv-configuration'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page'
import { api, errorMessage, type Settings, type SettingsUpdate, type SourceTestResult } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { routeIcons } from '@/lib/route-icons'

type Draft = SettingsUpdate & { fallbacks: string }

function toDraft(settings: Settings): Draft {
  return {
    indexer: { url: settings.indexer.url, apiKey: '' },
    usenet: { ...settings.usenet, password: '' },
    fallbacks: settings.usenet.fallbackHosts.join(', '),
  }
}

const copy = {
  connections: { title: 'Connections', description: 'Indexer, Usenet provider, metadata, and notification services that Constellarr talks to.' },
  storage: { title: 'Storage & Paths', description: 'Where downloads are kept, and where each library is organized, named, and searched.' },
}

export function SettingsPage({ section }: { section: 'connections' | 'storage' }) {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.settingsWrite)
  const canRead = can(accessPermissions.settingsRead)
  const [saved, setSaved] = useState<Settings | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState<'save' | 'test' | null>(null)
  const [tests, setTests] = useState<{ indexer: SourceTestResult; usenet: SourceTestResult } | null>(null)
  const [loading, setLoading] = useState(true)
  const dirty = saved !== null && draft !== null && JSON.stringify(draft) !== JSON.stringify(toDraft(saved))

  useEffect(() => {
    if (!canRead) return
    const controller = new AbortController()
    api.getSettings(controller.signal).then(settings => { setSaved(settings); setDraft(toDraft(settings)) })
      .catch(cause => { if (!controller.signal.aborted) setError(errorMessage(cause)) })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [canRead])

  useEffect(() => {
    if (!dirty) return
    function preventLoss(event: BeforeUnloadEvent) { event.preventDefault(); event.returnValue = '' }
    window.addEventListener('beforeunload', preventLoss)
    return () => window.removeEventListener('beforeunload', preventLoss)
  }, [dirty])

  function change(next: Draft) { setDraft(next); setNotice(''); setTests(null); setError('') }

  async function save(event: FormEvent) {
    event.preventDefault()
    if (!draft || !canWrite) return
    setBusy('save'); setError(''); setNotice('')
    try {
      const { fallbacks, indexer, usenet } = draft
      const settings = await api.saveSettings({
        indexer,
        usenet: { host: usenet.host, port: usenet.port, username: usenet.username, password: usenet.password, connections: usenet.connections,
          fallbackHosts: fallbacks.split(',').map(host => host.trim()).filter(Boolean) },
      })
      setSaved(settings); setDraft(toDraft(settings)); setTests(null)
      setNotice('Settings saved. New searches and downloads use this configuration.')
      window.dispatchEvent(new Event('settings-saved'))
    } catch (cause) { setError(errorMessage(cause)) }
    finally { setBusy(null) }
  }

  async function test() {
    if (!canWrite) return
    setBusy('test'); setTests(null); setError(''); setNotice('')
    try { setTests(await api.testSources()) }
    catch (cause) { setError(errorMessage(cause)) }
    finally { setBusy(null) }
  }

  const header = <PageHeader eyebrow="Server" icon={routeIcons[section]} title={copy[section].title} description={copy[section].description} />

  // Without settings.read nothing on this page can be shown or fetched.
  if (!canRead) {
    return (
      <div className="space-y-6">
        {header}
        <Callout tone="warning" icon={ShieldAlertIcon}>Server and connection settings require the settings read permission. Ask an administrator for access.</Callout>
      </div>
    )
  }

  const status = error ? <span className="text-destructive">{error}</span> : notice ? <span className="text-success">{notice}</span> : undefined

  return (
    <div className="space-y-8">
      {header}
      {error && !saved && <ErrorNote onRetry={() => window.location.reload()}>{error}</ErrorNote>}
      {loading && <div aria-busy="true" className="space-y-6"><Skeleton className="h-60 rounded-xl" /><Skeleton className="h-72 rounded-xl" /></div>}

      {saved && draft && section === 'connections' && (
        <form onSubmit={save} className="space-y-4">
          <fieldset disabled={!canWrite} className="min-w-0 space-y-6">
            <Card>
              <CardHeading
                icon={SearchIcon}
                title="Usenet indexer"
                description="Works with any Newznab-compatible service. NZBGeek is the reference integration."
                action={<ConfiguredBadge configured={saved.indexer.apiKeyConfigured} />}
              />
              <CardContent className="gap-4">
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="API URL" htmlFor="indexer-url" hint="The Newznab API endpoint, not the website address.">
                    <Input id="indexer-url" type="url" required placeholder="https://api.nzbgeek.info" value={draft.indexer.url} onChange={event => change({ ...draft, indexer: { ...draft.indexer, url: event.target.value } })} />
                  </Field>
                  <SecretField id="api-key" label="API key" configured={saved.indexer.apiKeyConfigured} value={draft.indexer.apiKey || ''} onChange={apiKey => change({ ...draft, indexer: { ...draft.indexer, apiKey } })} />
                </div>
                <TestResult result={tests?.indexer} />
              </CardContent>
            </Card>

            <Card>
              <CardHeading
                icon={RadioIcon}
                title="Usenet provider"
                description="Connect to Frugal Usenet or another provider over TLS."
                action={<ConfiguredBadge configured={Boolean(saved.usenet.username && saved.usenet.passwordConfigured)} />}
              />
              <CardContent className="gap-4">
                <div className="grid gap-4 sm:grid-cols-6">
                  <Field label="Server hostname" htmlFor="usenet-host" className="sm:col-span-4">
                    <Input id="usenet-host" required value={draft.usenet.host} onChange={event => change({ ...draft, usenet: { ...draft.usenet, host: event.target.value } })} />
                  </Field>
                  <Field label="TLS port" htmlFor="usenet-port" className="sm:col-span-2">
                    <Input id="usenet-port" type="number" min="1" max="65535" required value={draft.usenet.port} onChange={event => change({ ...draft, usenet: { ...draft.usenet, port: Number(event.target.value) } })} />
                  </Field>
                  <Field label="Username" htmlFor="usenet-username" className="sm:col-span-3">
                    <Input id="usenet-username" autoComplete="off" value={draft.usenet.username} onChange={event => change({ ...draft, usenet: { ...draft.usenet, username: event.target.value } })} />
                  </Field>
                  <div className="sm:col-span-3">
                    <SecretField id="usenet-password" label="Password" configured={saved.usenet.passwordConfigured} value={draft.usenet.password || ''} onChange={password => change({ ...draft, usenet: { ...draft.usenet, password } })} />
                  </div>
                </div>
                <TestResult result={tests?.usenet} />
                <Disclosure title="Advanced connection options" description="Connection limit and fallback servers.">
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field label="Connections" htmlFor="usenet-connections" hint="Use the connection limit included with your provider plan.">
                      <Input id="usenet-connections" type="number" min="1" max="32" required value={draft.usenet.connections} onChange={event => change({ ...draft, usenet: { ...draft.usenet, connections: Number(event.target.value) } })} />
                    </Field>
                    <Field label="Fallback servers" htmlFor="usenet-fallbacks" hint="Optional, comma separated. Uses the same credentials and TLS port.">
                      <Input id="usenet-fallbacks" value={draft.fallbacks} placeholder="news.frugalusenet.com" onChange={event => change({ ...draft, fallbacks: event.target.value })} />
                    </Field>
                  </div>
                </Disclosure>
              </CardContent>
            </Card>
          </fieldset>

          <p className="flex items-center gap-2 px-1 text-xs text-muted-foreground"><ShieldCheckIcon aria-hidden="true" className="size-4" />Credentials stay on your server and are never sent back to this page.</p>
          {canWrite ? (
            <SaveBar
              dirty={dirty}
              saving={busy === 'save'}
              status={status}
              onDiscard={() => { setDraft(toDraft(saved)); setError(''); setNotice(''); setTests(null) }}
              extra={
                <Button type="button" variant="outline" size="sm" onClick={test} disabled={busy !== null || dirty} title={dirty ? 'Save or discard changes before testing.' : undefined}>
                  {busy === 'test' ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
                  Test<span className="max-sm:hidden"> connections</span>
                </Button>
              }
            />
          ) : (
            <Callout tone="info">Your role can view these settings but not change them.</Callout>
          )}
        </form>
      )}

      {saved && section === 'storage' && (
        <Card>
          <CardHeading icon={DownloadIcon} tone="downloads" title="Downloads" description="Where Constellarr assembles, verifies, and extracts your downloads." action={<Badge variant="neutral">Read-only</Badge>} />
          <CardContent className="gap-4">
            <Field label="Data directory" htmlFor="storage-directory" hint="Set by your server configuration. In Docker, mount your chosen folder at /data; existing downloads remain in that folder.">
              <Input id="storage-directory" readOnly value={saved.storage.directory} title={saved.storage.directory} className="truncate font-mono text-xs" />
            </Field>
            <Callout icon={HardDriveIcon} title="Resume without starting over">
              Article cache and completed files stay in your data directory. Keep this volume when updating or restarting Constellarr.
            </Callout>
          </CardContent>
        </Card>
      )}

      <MovieConfiguration section={section} />
      {section === 'storage' && <TVConfiguration />}
    </div>
  )
}
