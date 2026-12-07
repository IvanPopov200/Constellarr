import { useEffect, useState } from 'react'
import { DatabaseBackupIcon, ExternalLinkIcon, LoaderCircleIcon, RefreshCwIcon } from 'lucide-react'
import { CopyButton } from '@/components/download-row'
import { Button } from '@/components/ui/button'
import { Callout, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { operationsApi, updatesChanged, type Release, type UpdateChannel, type Updates } from '@/lib/operations-api'

const channels: { value: UpdateChannel; label: string }[] = [
  { value: 'stable', label: 'Stable' },
  { value: 'nightly', label: 'Nightly' },
]

// Native installs run the new release's install script, which keeps settings and data and the previous release for rollback.
function nativeCommands(latest: Release, arch: string) {
  const name = `constellarr-${latest.version}-linux-${arch}`
  const base = latest.url.replace('/releases/tag/', '/releases/download/')
  return `cd "$(mktemp -d)" && \\\ncurl -fL -O ${base}/SHA256SUMS -O ${base}/${name}.tar.gz && \\\nawk -v f="${name}.tar.gz" '$2 == f' SHA256SUMS | sha256sum -c - && \\\ntar xzf ${name}.tar.gz && \\\nsudo ./${name}/install.sh`
}

const linkClass = 'inline-flex items-center gap-1 font-medium underline-offset-4 hover:underline'

function CopyBlock({ value, label }: { value: string; label: string }) {
  return (
    <div className="flex items-start gap-2 rounded-xl border border-border bg-card p-3">
      <pre className="figures min-w-0 flex-1 overflow-x-auto text-xs text-foreground">{value}</pre>
      <CopyButton value={value} label={label} />
    </div>
  )
}

function ReleaseLink({ release, children }: { release: Release; children: React.ReactNode }) {
  return (
    <a href={release.url} target="_blank" rel="noreferrer" className={linkClass}>
      {children}
      <ExternalLinkIcon aria-hidden="true" className="size-3.5" />
    </a>
  )
}

// Installs never update themselves yet; Docker and native installs show the commands to run on the server.
function UpdateSteps({ updates, latest }: { updates: Updates; latest: Release }) {
  const { can } = useAuth()
  const [backingUp, setBackingUp] = useState(false)

  async function backUp() {
    setBackingUp(true)
    try {
      const backup = await operationsApi.createBackup()
      toast(`Backup created · ${formatBytes(backup.bytes)}`, { tone: 'success' })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setBackingUp(false)
    }
  }

  const docker = updates.install === 'docker'
  return (
    <section className="space-y-3">
      <SectionHeader
        title="How to update"
        description={docker ? 'Docker installations update by pulling the published image on the server.' : 'Native installations update by running the new release’s install script on the server.'}
      />
      {updates.manualSteps?.map((release) => (
        <Callout key={release.version} tone="warning" title={`${release.version} needs a manual step`}>
          Follow the steps in <ReleaseLink release={release}>its release notes</ReleaseLink> before updating.
        </Callout>
      ))}
      <ol className="list-decimal space-y-4 pl-5 text-[13px] marker:text-muted-foreground">
        <li className="space-y-2">
          <p>
            Read the <ReleaseLink release={latest}>{latest.version} release notes</ReleaseLink>.
          </p>
        </li>
        <li className="space-y-2">
          <p>Create a backup so you can roll back.</p>
          {can('backups.manage') ? (
            <Button size="sm" variant="outline" disabled={backingUp} onClick={() => void backUp()}>
              {backingUp ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <DatabaseBackupIcon data-icon="inline-start" />}
              Create backup
            </Button>
          ) : (
            <p className="text-muted-foreground">Ask someone who manages backups to create one.</p>
          )}
        </li>
        <li className="space-y-2">
          {docker ? (
            <>
              <p>
                In the <code>.env</code> next to your <code>compose.yaml</code>, set this line (add it if it isn’t there):
              </p>
              <CopyBlock value={`CONSTELLARR_VERSION=${latest.version}`} label="Copy line" />
              <p className="text-muted-foreground">
                A <code>CONSTELLARR_VERSION</code> exported in your shell overrides <code>.env</code>, so unset it first.
              </p>
            </>
          ) : (
            <>
              <p>On the server, run:</p>
              <CopyBlock value={nativeCommands(latest, updates.arch)} label="Copy commands" />
            </>
          )}
        </li>
        {docker && (
          <li className="space-y-2">
            <p>In the same folder, run:</p>
            <CopyBlock value="docker compose pull && docker compose up -d --wait" label="Copy command" />
          </li>
        )}
      </ol>
    </section>
  )
}

export function UpdatesPanel() {
  const { can } = useAuth()
  const [updates, setUpdates] = useState<Updates | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    operationsApi
      .updates(controller.signal)
      .then((next) => {
        setUpdates(next)
        setError('')
      })
      .catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
    return () => controller.abort()
  }, [attempt])

  async function act(run: () => Promise<Updates>) {
    setBusy(true)
    try {
      const next = await run()
      setUpdates(next)
      window.dispatchEvent(new CustomEvent(updatesChanged, { detail: next.updateAvailable }))
    } catch (cause) {
      toast(`Couldn't update the release check. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }

  if (!updates) return error ? <ErrorNote onRetry={() => setAttempt((value) => value + 1)}>{error}</ErrorNote> : <SkeletonRows rows={3} />
  const { latest } = updates
  return (
    <div className="flex flex-col gap-8">
      <section className="space-y-3">
        <SectionHeader
          title="Release channel"
          description="Stable follows full releases only; nightly also follows pre-releases."
          action={
            can('settings.write') ? (
              <Segmented label="Release channel" options={channels} value={updates.channel} onChange={(channel) => void act(() => operationsApi.saveUpdateChannel(channel))} />
            ) : (
              <span className="text-[13px] text-muted-foreground">{updates.channel === 'stable' ? 'Stable' : 'Nightly'}</span>
            )
          }
        />
        <dl className="divide-y divide-border border-y border-border">
          <MetaRow label="Running">{updates.currentVersion}</MetaRow>
          <MetaRow label="Latest">
            {latest ? (
              <>
                {latest.version}
                <span className="text-muted-foreground"> · released {new Date(latest.publishedAt).toLocaleDateString()}</span>
              </>
            ) : (
              <span className="text-muted-foreground">{updates.checkedAt ? 'No release on this channel yet' : 'Not checked yet'}</span>
            )}
          </MetaRow>
          <MetaRow label="Checked">
            <span className="flex flex-wrap items-center justify-between gap-2">
              {updates.checkedAt ? formatAge(updates.checkedAt) : 'Never'}
              {can('settings.write') && (
                <Button size="xs" variant="ghost" disabled={busy} onClick={() => void act(operationsApi.checkUpdates)}>
                  {busy ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <RefreshCwIcon data-icon="inline-start" />}
                  Check now
                </Button>
              )}
            </span>
          </MetaRow>
        </dl>
        {updates.message && <Callout tone="warning" live>{updates.message}</Callout>}
        {latest && !updates.message && updates.install !== 'source' && (
          <Callout tone={updates.updateAvailable ? 'info' : 'success'} live>
            {updates.updateAvailable ? `Constellarr ${latest.version} is available.` : 'You are running the latest release on this channel.'}
          </Callout>
        )}
      </section>
      {updates.install === 'source' && (
        <section className="space-y-3">
          <SectionHeader title="How to update" />
          <p className="text-[13px] text-muted-foreground">
            This copy was built from source, so Constellarr can’t compare it with releases. Update it the way it was built, for example with{' '}
            <code>git pull</code> and <code>make up</code>.
          </p>
        </section>
      )}
      {latest && updates.updateAvailable && updates.install !== 'source' && <UpdateSteps updates={updates} latest={latest} />}
      {latest && (
        <section className="space-y-3">
          <SectionHeader
            title={latest.name || latest.version}
            description={`${latest.prerelease ? 'Pre-release' : 'Release'} published ${new Date(latest.publishedAt).toLocaleString()}`}
            action={
              <a href={latest.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-[13px] font-medium text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">
                View release
                <ExternalLinkIcon aria-hidden="true" className="size-3.5" />
              </a>
            }
          />
          <div className="max-h-[28rem] overflow-y-auto rounded-xl border border-border bg-card p-4 text-[13px] leading-relaxed break-words whitespace-pre-wrap text-foreground/90">
            {latest.notes || 'This release has no notes.'}
          </div>
        </section>
      )}
    </div>
  )
}
