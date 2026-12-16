import { useState, type ReactNode } from 'react'
import { ShieldCheckIcon } from 'lucide-react'
import type { CloudSettings, CloudStatus } from '@api/types'
import { SetupHeading } from '@/components/setup-layout'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { useLoad } from '@/components/users-data'
import { errorMessage } from '@/lib/api'
import { cloudApi } from '@/lib/cloud-api'
import { usePoll, useRowAction } from '@/lib/use-downloads'

const policy = 1
const disabled: CloudSettings = { enabled: false, policy: 0, diagnostics: false, analytics: false, ai: false }
const description = 'Get free movie and TV metadata from TMDB and OMDb without API keys or a Cloud account.'

function CloudTerms() {
  return (
    <Disclosure title={`Cloud terms and privacy · Version ${policy}`} icon={ShieldCheckIcon}>
      <div className="space-y-3 text-[13px] leading-relaxed text-muted-foreground">
        <p>Use Cloud through Constellarr within the service’s request limits. Availability can vary. Check AI suggestions before acting on them.</p>
        <p>To manage access and quotas, Cloud keeps a hash of this installation’s random token, the app version, your choices, and enrollment and last-use dates until you disconnect.</p>
        <p>Cloud forwards metadata queries to TMDB and OMDb as needed. Its shared cache can keep queries and results for up to 7 days, then up to 30 more days for outages.</p>
        <p>Cloud keeps optional error counts and the latest usage statistics for up to 30 days. Turning either option off deletes its data when the change syncs. Aggregate service statistics last up to 30 days.</p>
        <p>For AI, Cloud sends the selected task’s error code or top genres, media type and result count to its AI provider. Cloud can reuse advice for the same code for 7 days. Its database stores no recommendation prompts, genres, results or IP addresses. Providers have their own data policies.</p>
        <p>Change your choices in Settings › Connections. Disabling Cloud removes this installation’s records when the service receives the request. The token hash remains to prevent reuse. Shared caches and aggregate statistics expire on the schedules above.</p>
      </div>
    </Disclosure>
  )
}

function CloudChoices({ status, onSaved, onCancel }: { status: CloudStatus; onSaved: (status: CloudStatus) => void; onCancel?: () => void }) {
  const accepted = status.enabled && status.policy === policy
  const [agreed, setAgreed] = useState(accepted)
  const [ai, setAI] = useState(status.ai)
  const [diagnostics, setDiagnostics] = useState(status.diagnostics)
  const [analytics, setAnalytics] = useState(status.analytics)
  const [pending, setPending] = useState<'save' | 'skip' | null>(null)
  const [error, setError] = useState('')

  async function save(enable: boolean) {
    setPending(enable ? 'save' : 'skip')
    setError('')
    try {
      const next = await cloudApi.save(enable ? { enabled: true, policy, ai, diagnostics, analytics } : disabled)
      if (enable && !next.enabled) toast('Cloud access was denied. Check Settings › Connections.', { tone: 'error' })
      onSaved(next)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setPending(null)
    }
  }

  const fields = (
    <fieldset disabled={pending !== null} className="min-w-0 space-y-5">
      <p className="text-[13px] leading-relaxed text-muted-foreground">
        Enabling Cloud shares a random installation ID, the app version and metadata searches, including titles and IDs, with <span className="break-all text-foreground">{status.endpoint}</span>.
      </p>
      <fieldset className="min-w-0 space-y-4">
        <legend className="mb-3 text-sm font-semibold">Optional features</legend>
        <Checkbox
          label="Cloud AI" checked={ai} onChange={setAI}
          description="Viewers can opt in to genre-based picks in Explore. With error reporting on, AI also suggests fixes."
        />
        <Checkbox
          label="Automatic error reporting" checked={diagnostics} onChange={setDiagnostics}
          description="Share error codes and counts to help identify failures. Raw logs, paths and filenames stay here."
        />
        <Checkbox
          label="Usage statistics" checked={analytics} onChange={setAnalytics}
          description="Share OS, CPU architecture and completed and failed download counts to measure reliability."
        />
      </fieldset>
      <CloudTerms />
      {!accepted && <Checkbox label="I agree to the Cloud terms and data processing described above" checked={agreed} onChange={setAgreed} />}
      {error && <ErrorNote>{error}</ErrorNote>}
      <div className="flex flex-wrap gap-3">
        <Button type="button" className="max-sm:h-11 max-sm:w-full" disabled={!agreed} busy={pending === 'save'} onClick={() => void save(true)}>
          {status.enabled ? 'Save Cloud settings' : 'Enable Constellarr Cloud'}
        </Button>
        <Button type="button" className="max-sm:h-11 max-sm:w-full" variant="outline" busy={pending === 'skip'} onClick={onCancel ?? (() => void save(false))}>
          {onCancel ? 'Cancel' : 'Continue without Cloud'}
        </Button>
      </div>
    </fieldset>
  )
  if (!onCancel) return fields
  return (
    <DialogShell open onClose={() => !pending && onCancel()} title="Constellarr Cloud" description="Personal keys and custom providers take priority.">
      {fields}
    </DialogShell>
  )
}

export function CloudSetup({ children }: { children: ReactNode }) {
  const { data, setData, error } = useLoad(cloudApi.status)
  if (error) return <><Callout tone="warning" className="mb-6">Cloud settings are unavailable. Continue setup and check Settings › Connections later.</Callout>{children}</>
  if (!data) return <SkeletonRows rows={3} label="Loading Cloud settings" />
  if (!data.available || data.decided) return children

  return (
    <div className="grid min-w-0 gap-8 lg:grid-cols-[minmax(0,1fr)_17rem] lg:gap-16">
      <div className="min-w-0 max-w-2xl space-y-6">
        <SetupHeading title="Constellarr Cloud" description={description} />
        <CloudChoices status={data} onSaved={next => {
          setData(next)
          if (next.pendingSync) toast('Cloud is paused until Constellarr can sync your choices. It will retry automatically.')
          else if (next.ai && !next.aiAvailable) toast('Cloud is enabled. Its AI provider is currently unavailable.')
          window.scrollTo({ top: 0 })
          requestAnimationFrame(() => document.getElementById('setup-heading')?.focus({ preventScroll: true }))
        }} />
      </div>
      <aside className="space-y-5 border-t border-border pt-5 text-[13px] leading-relaxed lg:border-t-0 lg:border-l lg:pt-1 lg:pl-8">
        <div>
          <h2 className="font-semibold">Your choice</h2>
          <p className="mt-1 text-muted-foreground">You can set up your own providers and keep managing downloads and files without Cloud. Personal keys and custom providers take priority.</p>
        </div>
        <div>
          <h2 className="font-semibold">Your data</h2>
          <p className="mt-1 text-muted-foreground">This server picks your top genres locally, keeping watch history, subtitles and media files out of Cloud AI requests.</p>
          <p className="mt-3 text-muted-foreground">View reports, change sharing or disconnect anytime in Settings › Connections.</p>
        </div>
      </aside>
    </div>
  )
}

function CloudReports({ status }: { status: CloudStatus }) {
  const { report, lastReportAt, diagnoses } = status
  return (
    <>
      <Disclosure title="View shared data" description={lastReportAt ? `Last report · ${new Date(lastReportAt).toLocaleString()}` : 'No reports sent yet'}>
        <div className="space-y-3 text-[13px] leading-relaxed text-muted-foreground">
          <p className="wrap-anywhere">Cloud receives the installation ID, app version, preferences and metadata queries at {status.endpoint}.</p>
          {status.ai && <p>AI requests include only error codes for diagnosis or top genres, media type and result count for recommendations.</p>}
          {status.acceptedAt && <p>Policy {status.policy} accepted {new Date(status.acceptedAt).toLocaleString()}.</p>}
          {report && (
            <dl className="figures grid grid-cols-[1fr_auto] gap-x-4 gap-y-1 wrap-anywhere [&_dd]:text-right">
              <dt>App version</dt><dd>{report.version}</dd>
              {report.platform && (
                <>
                  <dt>System</dt><dd>{report.platform.os} / {report.platform.arch}</dd>
                  <dt>Completed downloads</dt><dd>{report.platform.completed}</dd>
                  <dt>Failed downloads</dt><dd>{report.platform.failed}</dd>
                </>
              )}
              {report.errors?.map(({ code, count }) => <div key={code} className="contents"><dt>{code}</dt><dd>{count}</dd></div>)}
            </dl>
          )}
        </div>
      </Disclosure>
      {diagnoses?.map(({ code, advice }) => (
        <Callout key={code} title={`Cloud AI suggestion · ${code.replaceAll('_', ' ')}`} className="wrap-anywhere">{advice}</Callout>
      ))}
    </>
  )
}

export function CloudConnection({ onChanged }: { onChanged: () => void }) {
  const { data, setData, error, refresh } = usePoll(cloudApi.status, state => state.pendingRemoval || state.pendingSync ? 10_000 : 60_000)
  const [editing, setEditing] = useState(false)
  const [pending, run] = useRowAction()
  const legacy = data?.legacy && !data.decided
  function saved(next: CloudStatus) {
    setData(next)
    setEditing(false)
    refresh()
    onChanged()
    if (next.pendingRemoval || next.pendingSync || (editing && !next.enabled)) return
    toast(next.enabled ? 'Cloud settings saved' : 'Cloud disabled', { tone: 'success' })
  }
  const label = data?.pendingSync ? 'Paused' : data?.enabled ? 'Enabled' : legacy ? 'Not set up' : 'Off'
  return (
    <SettingsSection title="Constellarr Cloud" description={description}
      aside={data && <StatusDot tone={data.enabled && !data.pendingSync ? 'success' : 'neutral'}>{label}</StatusDot>}>
      {error && <ErrorNote onRetry={refresh}>{error}</ErrorNote>}
      {!data && !error && <SkeletonRows rows={1} label="Loading Cloud settings" />}
      {data && (
        <>
          {!data.available && <Callout className="wrap-anywhere">To offer Cloud, set CONSTELLARR_CLOUD_URL to the service’s HTTPS address and restart Constellarr.</Callout>}
          {data.previousEndpoints?.map(endpoint => (
            <Callout key={endpoint} className="wrap-anywhere">To finish deleting records at {endpoint}, temporarily restore that Cloud URL and restart Constellarr.</Callout>
          ))}
          {legacy && <p className="text-[13px] text-muted-foreground">Your previous settings may still use the shared metadata proxy. Choose your own providers to stop those lookups.</p>}
          {data.pendingRemoval && (
            <Callout live action={
              <Button type="button" variant="outline" size="sm" busy={Boolean(pending)} onClick={() => void run('retry', async () => saved(await cloudApi.save(disabled)))}>
                Retry disconnect
              </Button>
            }>
              Cloud is off locally. Constellarr will retry removing this installation’s data automatically.
            </Callout>
          )}
          {data.pendingSync && <Callout live>Cloud requests are paused until the service receives your choices. Constellarr retries every five minutes.</Callout>}
          {data.enabled && (
            <>
              <p className="text-[13px] text-muted-foreground">
                {['Metadata', data.ai && 'Cloud AI', data.diagnostics && 'Error reporting', data.analytics && 'Usage statistics'].filter(Boolean).join(' · ')}
              </p>
              {data.ai && !data.aiAvailable && !data.pendingSync && <Callout tone="warning">The hosted AI provider is currently unavailable.</Callout>}
              <CloudReports status={data} />
            </>
          )}
          <div className="flex flex-wrap gap-2">
            {data.available && !data.pendingRemoval && (
              <Button type="button" variant="outline" onClick={() => setEditing(true)}>{data.enabled ? 'Manage Cloud' : 'Enable Constellarr Cloud'}</Button>
            )}
            {(data.enabled || legacy) && (
              <ConfirmDialog
                trigger={<Button type="button" variant="ghost">{legacy ? 'Use my own providers' : 'Disable Cloud'}</Button>}
                title={legacy ? 'Stop shared metadata lookups?' : 'Disable Constellarr Cloud?'}
                description={legacy
                  ? 'You will need your own metadata keys or proxy for movie and TV lookups. You can enable Cloud later.'
                  : 'This stops hosted metadata, AI and reporting for everyone on this server and requests deletion of the installation’s Cloud records. Your own providers stay configured.'}
                confirmLabel={legacy ? 'Stop lookups' : 'Disable Cloud'}
                onConfirm={async () => saved(await cloudApi.save(disabled))}
              />
            )}
          </div>
          {editing && <CloudChoices key={data.acceptedAt} status={data} onSaved={saved} onCancel={() => setEditing(false)} />}
        </>
      )}
    </SettingsSection>
  )
}
