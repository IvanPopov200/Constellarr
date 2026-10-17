import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { DatabaseBackupIcon, DownloadIcon, HardDriveDownloadIcon, RefreshCwIcon, RotateCcwIcon, Trash2Icon, UploadIcon } from 'lucide-react'
import { CardHeading, IconTile } from '@/components/settings-shared'
import { SaveBar } from '@/components/ui/save-bar'
import { Badge, StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, EmptyState, ErrorNote, LoadingState, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { maxUploadBytes, operationsApi, type Backup, type BackupConfig, type RestorePlan, type RestoreResult } from '@/lib/operations-api'

const originLabels: Record<Backup['origin'], string> = {
  manual: 'Manual',
  scheduled: 'Scheduled',
  rollback: 'Rollback copy',
  imported: 'Imported',
}

type DialogState =
  | { kind: 'create' }
  | { kind: 'delete'; backup: Backup }
  | { kind: 'restore'; backup: Backup }
  | null

function BulletList({ title, items }: { title: string; items: string[] }) {
  return (
    <div>
      <p className="text-[13px] font-semibold">{title}</p>
      <ul className="mt-1.5 list-disc space-y-1 pl-4 text-xs text-muted-foreground">
        {items.map((entry) => (
          <li key={entry}>{entry}</li>
        ))}
      </ul>
    </div>
  )
}

function PlanRow({ ok, label, warn }: { ok: boolean; label: string; warn?: boolean }) {
  return (
    <li>
      <StatusDot tone={ok ? (warn ? 'warning' : 'success') : 'destructive'} className={ok ? 'text-[13px] font-normal' : 'text-[13px] font-normal text-destructive'}>
        {label}
      </StatusDot>
    </li>
  )
}

export function BackupPanel() {
  const [backups, setBackups] = useState<Backup[] | null>(null)
  const [config, setConfig] = useState<BackupConfig | null>(null)
  const [draft, setDraft] = useState<BackupConfig | null>(null)
  const [dialog, setDialog] = useState<DialogState>(null)
  const [plan, setPlan] = useState<RestorePlan | null>(null)
  const [result, setResult] = useState<RestoreResult | null>(null)
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState<'create' | 'import' | 'config' | 'delete' | 'restore' | 'plan' | null>(null)
  const [reconnecting, setReconnecting] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const fileInput = useRef<HTMLInputElement>(null)
  const { can, refresh: refreshAuth } = useAuth()
  const canManageBackups = can('backups.manage')
  // Restoring replaces accounts, sessions and stored credentials, so it needs full administration.
  const canRestore = canManageBackups && can('users.manage')

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [list, settings] = await Promise.all([operationsApi.backups(signal), operationsApi.backupConfig(signal)])
    if (signal?.aborted) return
    setBackups(list)
    setConfig(settings)
    setDraft(settings)
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([operationsApi.backups(controller.signal), operationsApi.backupConfig(controller.signal)])
      .then(([list, settings]) => {
        if (controller.signal.aborted) return
        setBackups(list)
        setConfig(settings)
        setDraft(settings)
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [])

  async function run(action: 'create' | 'import' | 'config' | 'delete', task: () => Promise<void>) {
    setBusy(action)
    setError('')
    setNotice('')
    try {
      await task()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  async function createBackup() {
    await run('create', async () => {
      const backup = await operationsApi.createBackup()
      setDialog(null)
      setNotice(`Backup ${backup.id} created with ${formatBytes(backup.bytes)}.`)
      await refresh()
    })
  }

  async function deleteBackup(backup: Backup) {
    await run('delete', async () => {
      await operationsApi.deleteBackup(backup.id)
      setDialog(null)
      setNotice(`Backup ${backup.id} deleted.`)
      await refresh()
    })
  }

  async function importBackupFile(file: File) {
    await run('import', async () => {
      const backup = await operationsApi.importBackup(file)
      setNotice(`Backup ${backup.id} imported and validated.`)
      await refresh()
    })
    if (fileInput.current) fileInput.current.value = ''
  }

  async function saveConfig(event: FormEvent) {
    event.preventDefault()
    if (!draft) return
    await run('config', async () => {
      const saved = await operationsApi.saveBackupConfig(draft)
      setConfig(saved)
      setDraft(saved)
      setNotice('Backup schedule saved.')
    })
  }

  async function openRestore(backup: Backup) {
    setDialog({ kind: 'restore', backup })
    setPlan(null)
    setResult(null)
    setConfirm('')
    setBusy('plan')
    setError('')
    try {
      setPlan(await operationsApi.previewRestore(backup.id))
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  // waitForReconnect polls until the restarted server answers, then reloads the session and data.
  async function waitForReconnect() {
    setReconnecting(true)
    const deadline = Date.now() + 120_000
    while (Date.now() < deadline) {
      await new Promise((resolve) => window.setTimeout(resolve, 2000))
      try {
        await operationsApi.status()
        await refreshAuth()
        await refresh()
        setReconnecting(false)
        setNotice('The server is back online and the interface reconnected.')
        return
      } catch {
        // The server is still restarting; keep waiting until the deadline.
      }
    }
    setReconnecting(false)
    setError('The server did not come back yet. Reload this page once it is available.')
  }

  async function restoreBackup(backup: Backup) {
    if (!canRestore) {
      setError('Restoring needs full administration: backups.manage and users.manage.')
      return
    }
    setBusy('restore')
    setError('')
    setNotice('')
    try {
      const restored = await operationsApi.restore(backup.id)
      setResult(restored)
      if (restored.autoRestart) {
        setNotice(`Database restored from ${restored.backupId}. The server is restarting and reconnecting.`)
        await waitForReconnect()
        return
      }
      setNotice(`Database restored from ${restored.backupId}. Restart the server to reconnect every service.`)
      await refresh()
    } catch (cause) {
      setError(errorMessage(cause))
      // A failure after submission may be the automatic restart; wait only when the server is really gone.
      if (plan?.autoRestart) {
        try {
          await operationsApi.status()
        } catch {
          await waitForReconnect()
        }
      }
    } finally {
      setBusy(null)
    }
  }

  if (loading && !backups) {
    return <LoadingState>Loading backups…</LoadingState>
  }
  if (!backups || !config || !draft) {
    return <ErrorNote>{error || 'Backups could not be loaded.'}</ErrorNote>
  }
  const dirty = JSON.stringify(draft) !== JSON.stringify(config)
  const closeDialog = () => setDialog(null)
  const restoreReady = plan !== null && plan.checksumVerified && plan.schemaCompatible && plan.liveRestoreEnabled && plan.quiesceConfigured

  return (
    <div className="space-y-6">
      {error && <ErrorNote onRetry={() => void refresh()}>{error}</ErrorNote>}
      {notice && <Callout tone="success">{notice}</Callout>}
      {!canRestore && (
        <Callout tone="info">
          Restoring a backup replaces accounts, sessions, and stored credentials, so this server requires full administration (
          {canManageBackups ? 'users.manage is missing' : 'backups.manage is missing'}) and a signed-in browser session. The restore buttons stay disabled until then.
        </Callout>
      )}
      {reconnecting && (
        <Callout tone="warning" icon={RotateCcwIcon}>
          The server is restarting after the restore. Waiting for it to reconnect…
        </Callout>
      )}

      <form onSubmit={saveConfig} className="space-y-4">
        <Card>
          <CardHeading
            icon={DatabaseBackupIcon}
            title="Backup schedule"
            description="Backups contain the PostgreSQL database, including settings and stored credentials, plus configuration files. Media, downloads, and posters are excluded."
            action={<Badge variant={draft.scheduleEnabled ? 'success' : 'neutral'}>{draft.scheduleEnabled ? 'Automatic' : 'Manual only'}</Badge>}
          />
          <CardContent className="gap-4">
            <Switch
              id="backup-schedule"
              label="Create backups automatically"
              description="One backup per interval; older automatic and manual backups are removed by retention."
              checked={draft.scheduleEnabled}
              onChange={(scheduleEnabled) => setDraft({ ...draft, scheduleEnabled })}
            />
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Interval (hours)" htmlFor="backup-interval">
                <Input
                  id="backup-interval"
                  type="number"
                  min="1"
                  max="8760"
                  value={draft.intervalHours}
                  onChange={(event) => setDraft({ ...draft, intervalHours: Number(event.target.value) || 0 })}
                />
              </Field>
              <Field label="Keep backups" htmlFor="backup-retention" hint="Rollback copies are never removed automatically.">
                <Input
                  id="backup-retention"
                  type="number"
                  min="1"
                  max="200"
                  value={draft.retentionCount}
                  onChange={(event) => setDraft({ ...draft, retentionCount: Number(event.target.value) || 0 })}
                />
              </Field>
            </div>
          </CardContent>
        </Card>
        <SaveBar dirty={dirty} saving={busy === 'config'} disabled={busy !== null && busy !== 'config'} saveLabel="Save schedule" onDiscard={() => setDraft(config)} />
      </form>

      <Card className="gap-0 py-0">
        <div className="space-y-4 py-5">
          <CardHeading
            icon={HardDriveDownloadIcon}
            title="Backups"
            description="Each backup stores a consistent PostgreSQL dump with a checksummed manifest. Restoring validates the archive, keeps a rollback copy, and recovers the database and saved application settings."
            action={<Badge variant="neutral">{backups.length}</Badge>}
          />
          <div className="flex flex-wrap items-center gap-2 px-5">
            <Button size="sm" disabled={busy !== null} onClick={() => setDialog({ kind: 'create' })}>
              {busy === 'create' ? <Spinner className="text-current" /> : <DatabaseBackupIcon data-icon="inline-start" />}
              Create backup now
            </Button>
            <Button type="button" size="sm" variant="outline" disabled={busy !== null} onClick={() => fileInput.current?.click()}>
              {busy === 'import' ? <Spinner className="text-current" /> : <UploadIcon data-icon="inline-start" />}
              Import archive
            </Button>
            <input
              ref={fileInput}
              type="file"
              accept=".tar,.zip,.gz,application/x-tar,application/zip,application/gzip"
              className="hidden"
              aria-label="Import a backup archive"
              onChange={(event) => {
                const file = event.target.files?.[0]
                if (file) void importBackupFile(file)
              }}
            />
            <Button type="button" size="sm" variant="ghost" disabled={busy !== null} onClick={() => void refresh()}>
              <RefreshCwIcon data-icon="inline-start" />
              Refresh
            </Button>
          </div>
          <p className="px-5 text-xs leading-relaxed text-muted-foreground">
            Uploads up to {formatBytes(maxUploadBytes)} are validated as tar, zip, or gzip archives: entries, checksums, manifest version, and dump format are all checked before anything is stored.
          </p>
        </div>

        {backups.length === 0 ? (
          <CardContent className="border-t border-border pt-5 pb-5">
            <EmptyState compact icon={DatabaseBackupIcon} title="No backups yet" description="Create one before changing settings or restoring." />
          </CardContent>
        ) : (
          <ul className="divide-y divide-border border-t border-border">
            {backups.map((backup) => (
              <li key={backup.id} className="flex flex-wrap items-center gap-x-4 gap-y-3 px-5 py-4">
                <IconTile icon={DatabaseBackupIcon} className="hidden sm:grid" />
                <div className="min-w-0 flex-1 basis-64">
                  <div className="flex flex-wrap items-center gap-2">
                    <code className="max-w-full truncate text-[13px] font-semibold" title={backup.id}>{backup.id}</code>
                    <Badge variant="outline">{originLabels[backup.origin]}</Badge>
                    {backup.problem ? (
                      <Badge variant="destructive">Damaged</Badge>
                    ) : (
                      <Badge variant="success">{backup.verified ? 'Verified' : 'Stored'}</Badge>
                    )}
                    {backup.rollbackFor && <Badge variant="outline">for {backup.rollbackFor}</Badge>}
                  </div>
                  <p className="mt-1 text-xs text-muted-foreground">
                    {new Date(backup.createdAt).toLocaleString()} · <span className="tabular-nums">{formatBytes(backup.bytes)}</span> · database schema {backup.schemaVersion}
                    {backup.serverVersion ? ` · PostgreSQL ${backup.serverVersion}` : ''}
                  </p>
                  {backup.problem && <p className="mt-1 text-xs text-destructive">{backup.problem}</p>}
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Button asChild size="sm" variant="outline">
                    <a href={operationsApi.downloadUrl(backup.id)} download={`${backup.id}.tar`}>
                      <DownloadIcon data-icon="inline-start" />
                      Download
                    </a>
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy !== null || !canRestore}
                    title={canRestore ? undefined : 'Restoring needs full administration: backups.manage and users.manage'}
                    onClick={() => void openRestore(backup)}
                  >
                    <RotateCcwIcon data-icon="inline-start" />
                    Restore
                  </Button>
                  <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" disabled={busy !== null} onClick={() => setDialog({ kind: 'delete', backup })}>
                    <Trash2Icon data-icon="inline-start" />
                    Delete
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </Card>

      <DialogShell
        open={dialog?.kind === 'create'}
        onClose={closeDialog}
        title="Create a backup now"
        description="The backup is stored in the managed backup directory on the server."
        size="sm"
        footer={
          <>
            <Button type="button" variant="outline" onClick={closeDialog}>
              Cancel
            </Button>
            <Button type="button" disabled={busy !== null} onClick={() => void createBackup()}>
              {busy === 'create' ? <Spinner className="text-current" /> : <DatabaseBackupIcon data-icon="inline-start" />}
              Create backup
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <BulletList
            title="The archive contains"
            items={['PostgreSQL database: catalogs, configuration, permissions, task history, and stored credentials', 'Configuration files from the data directory']}
          />
          <BulletList title="It never contains" items={['Media files and library roots', 'Downloads, posters, and probe caches']} />
        </div>
      </DialogShell>

      <DialogShell
        open={dialog?.kind === 'delete'}
        onClose={closeDialog}
        title="Delete this backup?"
        description={dialog?.kind === 'delete' ? `Backup ${dialog.backup.id} is removed from the server.` : undefined}
        size="sm"
        footer={
          <>
            <Button type="button" variant="outline" onClick={closeDialog}>
              Keep backup
            </Button>
            <Button type="button" variant="destructive" disabled={busy !== null} onClick={() => dialog?.kind === 'delete' && void deleteBackup(dialog.backup)}>
              {busy === 'delete' ? <Spinner className="text-current" /> : <Trash2Icon data-icon="inline-start" />}
              Delete backup
            </Button>
          </>
        }
      >
        {dialog?.kind === 'delete' && (
          <Callout tone="warning">
            <code>{dialog.backup.id}</code> was created {new Date(dialog.backup.createdAt).toLocaleString()} and holds {formatBytes(dialog.backup.bytes)}. Deleting it cannot be undone.
          </Callout>
        )}
      </DialogShell>

      <DialogShell
        open={dialog?.kind === 'restore'}
        onClose={closeDialog}
        title="Restore the database"
        description={dialog?.kind === 'restore' ? `Replaces the live database with backup ${dialog.backup.id}.` : undefined}
        size="md"
        footer={
          dialog?.kind === 'restore' && plan && !result && canRestore ? (
            <>
              <Button type="button" variant="outline" onClick={closeDialog}>
                Cancel
              </Button>
              <Button type="button" variant="destructive" disabled={busy !== null || confirm !== dialog.backup.id || !restoreReady} onClick={() => void restoreBackup(dialog.backup)}>
                {busy === 'restore' ? <Spinner className="text-current" /> : <RotateCcwIcon data-icon="inline-start" />}
                Restore database
              </Button>
            </>
          ) : (
            <Button type="button" variant="outline" onClick={closeDialog}>
              Close
            </Button>
          )
        }
      >
        {dialog?.kind === 'restore' && (
          <div className="space-y-4 text-[13px]">
            {busy === 'plan' && <LoadingState>Validating the backup…</LoadingState>}
            {plan && (
              <>
                <ul className="well space-y-2 p-4">
                  <PlanRow ok={plan.checksumVerified} label="Archive checksums verified" />
                  <PlanRow ok={plan.schemaCompatible} label={`Schema version ${plan.backup.schemaVersion} fits this server (${plan.currentSchemaVersion})`} />
                  <PlanRow ok={plan.willCreateRollbackBackup} label="A rollback copy of the current database is created first" />
                  <PlanRow ok={plan.liveRestoreEnabled} label="Live restores are enabled on this server" />
                  <PlanRow ok={plan.quiesceConfigured} label="Automation can be paused during the restore" />
                  <PlanRow
                    ok={plan.requiresRestart}
                    label={plan.autoRestart ? 'The server restarts and reconnects automatically afterwards' : 'A server restart is required afterwards'}
                    warn={!plan.autoRestart}
                  />
                </ul>
                {plan.warnings && plan.warnings.length > 0 && (
                  <Callout tone="warning">
                    {plan.warnings.map((warning) => (
                      <p key={warning}>{warning}</p>
                    ))}
                  </Callout>
                )}
                <div className="grid gap-4 sm:grid-cols-2">
                  <BulletList title="Included in this archive" items={plan.backup.included} />
                  <BulletList title="Not included" items={plan.backup.excluded} />
                </div>
                {result ? (
                  <Callout tone="success" title={`Restore finished in ${result.durationSeconds.toFixed(1)}s`}>
                    {result.rollbackBackupId && <p>Rollback copy: <code>{result.rollbackBackupId}</code></p>}
                    {(result.notes ?? []).map((note) => (
                      <p key={note}>{note}</p>
                    ))}
                    {result.autoRestart && reconnecting && (
                      <p className="flex items-center gap-2">
                        <Spinner className="text-current" />
                        Waiting for the restarted server to reconnect…
                      </p>
                    )}
                  </Callout>
                ) : !canRestore ? (
                  <Callout tone="warning">
                    Restoring needs full administration (backups.manage and users.manage) in a signed-in browser session, because it replaces accounts, sessions, and stored credentials.
                  </Callout>
                ) : (
                  <>
                    <Callout tone="danger" title="This replaces the live database">
                      {plan.autoRestart
                        ? 'The server restarts and reconnects automatically; sessions that were created after this backup are signed out.'
                        : 'Every service must be restarted afterwards.'}
                    </Callout>
                    <Callout tone="warning">
                      Restore only backups from a server you trust. This replaces accounts, sessions, API tokens, and provider credentials, and executes the database commands in the archive. Application settings are restored from the database; extra configuration files in the archive are available for manual recovery and are not written over files on this server.
                    </Callout>
                    <Field label={<>Type <code>{dialog.backup.id}</code> to confirm</>} htmlFor="restore-confirm">
                      <Input id="restore-confirm" value={confirm} autoComplete="off" className="font-mono text-xs" onChange={(event) => setConfirm(event.target.value)} />
                    </Field>
                  </>
                )}
              </>
            )}
          </div>
        )}
      </DialogShell>
    </div>
  )
}
