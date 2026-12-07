import { useCallback, useEffect, useRef, useState } from 'react'
import { DatabaseBackupIcon, DownloadIcon, ExternalLinkIcon, LoaderCircleIcon, RefreshCwIcon } from 'lucide-react'
import { CopyButton } from '@/components/download-row'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, ErrorNote, SkeletonRows, Spinner } from '@/components/ui/feedback'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { useEvents } from '@/lib/events'
import { formatAge, formatBytes } from '@/lib/format'
import {
  operationsApi,
  updatesChanged,
  type Release,
  type UpdateChannel,
  type UpdateInstallStage,
  type UpdateInstallStatus,
  type Updates,
} from '@/lib/operations-api'

const channels: { value: UpdateChannel; label: string }[] = [
  { value: 'stable', label: 'Stable' },
  { value: 'nightly', label: 'Nightly' },
]

const activeStages = new Set<UpdateInstallStage>(['downloading', 'verifying', 'unpacking', 'backing_up', 'switching', 'restarting'])

const stageTitles: Record<UpdateInstallStage, string> = {
  idle: 'Idle',
  downloading: 'Downloading release',
  verifying: 'Verifying checksum',
  unpacking: 'Unpacking release',
  backing_up: 'Creating pre-update backup',
  switching: 'Switching to new release',
  restarting: 'Restarting Constellarr',
  completed: 'Update installed',
  failed: 'Update failed',
}

function isActiveStage(stage?: UpdateInstallStage) {
  return Boolean(stage && activeStages.has(stage))
}

function isUpdateStage(value?: string): value is UpdateInstallStage {
  return Boolean(value && value in stageTitles)
}

// Native installs can also be updated manually by running the new release's install script.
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

function InstallStatusCallout({ status, reconnectError }: { status?: UpdateInstallStatus; reconnectError?: string }) {
  if (!status || status.stage === 'idle') return null
  if (reconnectError) {
    return <Callout tone="warning" title="Waiting for Constellarr" live>{reconnectError}</Callout>
  }
  if (isActiveStage(status.stage)) {
    return (
      <div role="status" className="flex items-start gap-3 rounded-lg border border-border border-l-2 border-l-info/60 bg-card py-2.5 pr-3 pl-3.5 text-[13px] leading-relaxed">
        <Spinner className="mt-0.5 shrink-0 text-info" />
        <div className="min-w-0 flex-1 space-y-0.5">
          <p className="font-semibold text-info">
            {stageTitles[status.stage]}
            {status.targetVersion ? ` (${status.targetVersion})` : ''}
          </p>
          <p className="text-foreground/75">{status.message || 'Please keep this page open while Constellarr updates.'}</p>
        </div>
      </div>
    )
  }
  if (status.stage === 'completed') {
    return (
      <Callout tone="success" title={stageTitles.completed} live>
        {status.message || `Constellarr ${status.targetVersion ?? ''} is now running.`}
        {status.backupId && <span className="block text-muted-foreground">Pre-update rollback backup: {status.backupId}.</span>}
      </Callout>
    )
  }
  if (status.stage === 'failed') {
    return (
      <Callout tone="danger" title={stageTitles.failed}>
        {status.message || 'The update did not complete; the previous version remains active.'}
      </Callout>
    )
  }
  return null
}

function UpdateSteps({
  updates,
  latest,
  installing,
  onInstall,
}: {
  updates: Updates
  latest: Release
  installing: boolean
  onInstall: (version: string) => Promise<void>
}) {
  const { user, can } = useAuth()
  const [backingUp, setBackingUp] = useState(false)
  const isAdmin = Boolean(user?.roles.includes('admin'))
  const hasManualStep = latest.manualStep || Boolean(updates.manualSteps?.length)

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
  const nativeAuto = updates.install === 'native' && !hasManualStep

  if (nativeAuto) {
    return (
      <section className="space-y-3">
        <SectionHeader
          title="Install update"
          description="Constellarr verifies the release checksum, creates a rollback backup, switches to the new release, and restarts automatically."
        />
        <div className="flex flex-wrap items-center gap-3">
          {isAdmin ? (
            <ConfirmDialog
              tone="default"
              title={`Install Constellarr ${latest.version}?`}
              description={`Constellarr will download and verify ${latest.version}, create a rollback backup, switch to the new release, and restart automatically. If the new release fails to start, Constellarr rolls back to ${updates.currentVersion}.`}
              confirmLabel={`Install ${latest.version}`}
              onConfirm={() => onInstall(latest.version)}
              trigger={
                <Button disabled={installing}>
                  {installing ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <DownloadIcon data-icon="inline-start" />}
                  {installing ? 'Updating…' : `Install ${latest.version}`}
                </Button>
              }
            />
          ) : (
            <p className="text-[13px] text-muted-foreground">Ask an administrator to install this update.</p>
          )}
          <span className="text-[13px] text-muted-foreground">
            Read the <ReleaseLink release={latest}>{latest.version} release notes</ReleaseLink> first.
          </span>
        </div>
        <Disclosure title="Manual server commands" className="text-[13px]">
          <p className="mb-2 text-muted-foreground">You can also update from the server command line:</p>
          <CopyBlock value={nativeCommands(latest, updates.arch)} label="Copy commands" />
        </Disclosure>
      </section>
    )
  }

  return (
    <section className="space-y-3">
      <SectionHeader
        title="How to update"
        description={docker ? 'Docker installations update by pulling the published image on the server.' : 'Native installations update by running the new release’s install script on the server.'}
      />
      {updates.manualSteps?.map((release) => (
        <Callout key={release.version} tone="warning" title={`${release.version} needs a manual step`}>
          {updates.install === 'native' && 'Automatic install is skipped because a manual step is required. '}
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
  const { can, refresh: refreshAuth } = useAuth()
  const [updates, setUpdates] = useState<Updates | null>(null)
  const [error, setError] = useState('')
  const [reconnectError, setReconnectError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [busy, setBusy] = useState(false)
  const reconnecting = useRef(false)
  const unmounted = useRef(false)

  useEffect(() => {
    unmounted.current = false
    return () => {
      unmounted.current = true
    }
  }, [])

  const refreshUpdates = useCallback(async (signal?: AbortSignal) => {
    const next = await operationsApi.updates(signal)
    if (unmounted.current) return next
    setUpdates(next)
    setError('')
    setReconnectError('')
    window.dispatchEvent(new CustomEvent(updatesChanged, { detail: next.updateAvailable }))
    return next
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    refreshUpdates(controller.signal).catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
    return () => controller.abort()
  }, [attempt, refreshUpdates])

  // Polls until the restarted server answers with either the new version or a rollback result.
  const waitForRestart = useCallback(
    async (previousVersion: string, targetVersion?: string) => {
      if (reconnecting.current) return
      reconnecting.current = true
      setReconnectError('')
      try {
        const deadline = Date.now() + 120_000
        while (!unmounted.current && Date.now() < deadline) {
          await new Promise((resolve) => window.setTimeout(resolve, 1500))
          if (unmounted.current) return
          try {
            const next = await operationsApi.updates()
            if (unmounted.current) return
            const stage = next.installStatus?.stage
            const switched = next.currentVersion !== previousVersion || (Boolean(targetVersion) && next.currentVersion === targetVersion)
            if (switched || stage === 'completed' || stage === 'failed' || !isActiveStage(stage)) {
              setUpdates(next)
              setReconnectError('')
              window.dispatchEvent(new CustomEvent(updatesChanged, { detail: next.updateAvailable }))
              void refreshAuth().catch(() => undefined)
              if (stage === 'failed') {
                toast('Update failed; rolled back to previous release', { tone: 'error' })
              } else if (switched || stage === 'completed') {
                toast(`Updated to ${next.currentVersion}`, { tone: 'success' })
              }
              return
            }
          } catch {
            // Server is still restarting.
          }
        }
        if (!unmounted.current) {
          setReconnectError('Constellarr has not come back yet. Reload this page once the service is running.')
        }
      } finally {
        reconnecting.current = false
      }
    },
    [refreshAuth],
  )

  const live = useEvents(
    (topic, data) => {
      if (topic === 'resync') {
        void refreshUpdates().catch(() => undefined)
        return
      }
      if (topic !== 'updates' || !isUpdateStage(data.stage)) return
      const nextStatus: UpdateInstallStatus = {
        stage: data.stage,
        targetVersion: data.targetVersion,
        fromVersion: data.fromVersion,
        backupId: data.backupId,
        message: data.message,
      }
      setUpdates((current) => (current ? { ...current, installStatus: nextStatus } : current))
      if (data.stage === 'restarting') {
        void waitForRestart(data.fromVersion || updates?.currentVersion || '', data.targetVersion)
      } else if (data.stage === 'completed' || data.stage === 'failed') {
        void refreshUpdates().catch(() => undefined)
      }
    },
    updates !== null,
  )

  // Refresh updates status on every SSE stream open or reconnect and clear stale reconnect warnings once fetched.
  useEffect(() => {
    if (!live) return
    void refreshUpdates().catch(() => undefined)
  }, [live, refreshUpdates])

  // Resume restart polling if the page loaded mid-restart or the event stream dropped during an active update.
  useEffect(() => {
    if (!updates) return
    const status = updates.installStatus
    if (status?.stage === 'restarting' || (!live && isActiveStage(status?.stage))) {
      void waitForRestart(status?.fromVersion || updates.currentVersion, status?.targetVersion)
    }
  }, [live, updates, waitForRestart])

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

  async function install(version: string) {
    setReconnectError('')
    const next = await operationsApi.installUpdate(version)
    setUpdates(next)
    if (next.installStatus?.stage === 'restarting') {
      void waitForRestart(next.currentVersion, version)
    }
  }

  if (!updates) return error ? <ErrorNote onRetry={() => setAttempt((value) => value + 1)}>{error}</ErrorNote> : <SkeletonRows rows={3} />
  const { latest, installStatus } = updates
  const installing = isActiveStage(installStatus?.stage)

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
                <Button size="xs" variant="ghost" disabled={busy || installing} onClick={() => void act(operationsApi.checkUpdates)}>
                  {busy ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <RefreshCwIcon data-icon="inline-start" />}
                  Check now
                </Button>
              )}
            </span>
          </MetaRow>
        </dl>
        {updates.message && <Callout tone="warning" live>{updates.message}</Callout>}
        <InstallStatusCallout status={installStatus} reconnectError={reconnectError} />
        {latest && !updates.message && updates.install !== 'source' && !installing && (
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
      {latest && updates.updateAvailable && updates.install !== 'source' && (
        <UpdateSteps updates={updates} latest={latest} installing={installing} onInstall={install} />
      )}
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
