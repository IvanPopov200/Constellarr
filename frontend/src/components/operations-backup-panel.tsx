import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { CheckIcon, CircleCheckIcon, DatabaseBackupIcon, DownloadIcon, LoaderCircleIcon, Trash2Icon, UploadIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, Skeleton, SkeletonRows, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { cn } from 'cn'
import { operationsApi, type Backup, type BackupConfig, type RestorePlan, type RestoreResult } from '@/lib/operations-api'

const originLabels: Record<Backup['origin'], string> = {
  manual: 'Manual',
  scheduled: 'Scheduled',
  rollback: 'Rollback copy',
  imported: 'Imported',
}

function formatDate(iso: string) {
  const date = new Date(iso)
  const year = date.getFullYear() === new Date().getFullYear() ? undefined : 'numeric'
  return date.toLocaleString([], { year, month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
}

type Draft = { scheduleEnabled: boolean; intervalHours: number | null; retentionCount: number | null }

const Saving = () => <span className="inline-flex items-center gap-2"><Spinner className="size-3.5" />Saving…</span>

export function BackupPanel() {
  const { can } = useAuth()
  // Restoring replaces accounts, sessions and stored credentials, so it needs full administration.
  const canRestore = can('backups.manage') && can('users.manage')
  const [backups, setBackups] = useState<Backup[] | null>(null)
  const [config, setConfig] = useState<BackupConfig | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [loadError, setLoadError] = useState('')
  const [configError, setConfigError] = useState('')
  const [attempt, setAttempt] = useState({ list: 0, config: 0 })
  const [busy, setBusy] = useState<'create' | 'import' | null>(null)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')
  const [restoring, setRestoring] = useState<Backup | null>(null)
  const fileInput = useRef<HTMLInputElement>(null)

  useEffect(() => {
    const controller = new AbortController()
    operationsApi
      .backups(controller.signal)
      .then((list) => {
        setBackups(list)
        setLoadError('')
      })
      .catch((cause) => !controller.signal.aborted && setLoadError(errorMessage(cause)))
    return () => controller.abort()
  }, [attempt.list])

  useEffect(() => {
    const controller = new AbortController()
    operationsApi
      .backupConfig(controller.signal)
      .then((saved) => {
        setConfig(saved)
        setDraft(saved)
        setConfigError('')
      })
      .catch((cause) => !controller.signal.aborted && setConfigError(errorMessage(cause)))
    return () => controller.abort()
  }, [attempt.config])

  const refreshList = () =>
    operationsApi.backups().then(setBackups, (cause) => toast(`Couldn't refresh the backup list. ${errorMessage(cause)}`, { tone: 'error' }))

  async function run(action: 'create' | 'import', task: () => Promise<Backup>, done: string) {
    setBusy(action)
    try {
      const backup = await task()
      setBackups((current) => [backup, ...(current ?? []).filter((entry) => entry.id !== backup.id)])
      toast(`${done} · ${formatBytes(backup.bytes)}`, { tone: 'success' })
      // Retention may have removed older backups on the server.
      void refreshList()
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setBusy(null)
    }
  }

  async function saveSchedule(event: FormEvent) {
    event.preventDefault()
    if (!draft || draft.intervalHours === null || draft.retentionCount === null || saving) return
    setSaving(true)
    setSaveError('')
    try {
      const saved = await operationsApi.saveBackupConfig({ ...draft, intervalHours: draft.intervalHours, retentionCount: draft.retentionCount })
      setConfig(saved)
      setDraft(saved)
      toast('Backup schedule saved', { tone: 'success' })
    } catch (cause) {
      setSaveError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  if (!backups) {
    return loadError ? <ErrorNote onRetry={() => setAttempt({ ...attempt, list: attempt.list + 1 })}>{loadError}</ErrorNote> : <SkeletonRows rows={3} label="Loading backups" />
  }

  const incomplete = draft !== null && (draft.intervalHours === null || draft.retentionCount === null)
  const dirty = draft !== null && JSON.stringify(draft) !== JSON.stringify(config)

  return (
    <div className="flex flex-col gap-10">
      <section aria-label="Backups" className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy !== null} onClick={() => void run('create', operationsApi.createBackup, 'Backup created')}>
            {busy === 'create' ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <DatabaseBackupIcon data-icon="inline-start" />}
            Back up now
          </Button>
          <Button variant="outline" disabled={busy !== null} onClick={() => fileInput.current?.click()}>
            {busy === 'import' ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <UploadIcon data-icon="inline-start" />}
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
              event.target.value = ''
              if (file) void run('import', () => operationsApi.importBackup(file), `Imported ${file.name}`)
            }}
          />
          {backups.length > 0 && (
            <span className="figures ml-auto text-xs text-muted-foreground max-sm:hidden">
              {backups.length} {backups.length === 1 ? 'backup' : 'backups'} · {formatBytes(backups.reduce((total, backup) => total + backup.bytes, 0))}
            </span>
          )}
        </div>

        {backups.length === 0 && busy !== 'create' ? (
          <EmptyState compact title="No backups yet" description="Back up before you change settings, restore, or migrate from another app." />
        ) : (
          <List>
            {busy === 'create' && (
              <ListRow
                className="animate-in fade-in-0 duration-200 motion-reduce:animate-none"
                title="Backing up…"
                subtitle="Writing the database dump and checksums"
                trailing={<Spinner />}
              />
            )}
            {backups.map((backup) => (
              <BackupRow
                key={backup.id}
                backup={backup}
                canRestore={canRestore}
                disabled={busy !== null}
                onRestore={() => setRestoring(backup)}
                onDeleted={() => setBackups((current) => current?.filter((entry) => entry.id !== backup.id) ?? null)}
              />
            ))}
          </List>
        )}
        <p className="text-xs leading-relaxed text-faint-foreground">
          A backup holds the database and configuration files, including accounts and stored credentials. Media, downloads and artwork are not included.
          {!canRestore && ' Restoring needs full administration.'}
        </p>
      </section>

      {draft && config ? (
        // Focused fields scroll clear of the sticky SaveBar and the phone tab bar.
        <form onSubmit={saveSchedule} className="[&_input]:scroll-mb-44">
          <SettingsSection title="Schedule" description={config.scheduleEnabled ? `Every ${config.intervalHours} hours.` : 'Off. Back up manually.'}>
            <Switch
              id="backup-schedule"
              label="Back up automatically"
              checked={draft.scheduleEnabled}
              onChange={(scheduleEnabled) => setDraft({ ...draft, scheduleEnabled })}
            />
            <fieldset disabled={!draft.scheduleEnabled} className="grid min-w-0 grid-cols-2 gap-4">
              <Field label="Every" htmlFor="backup-interval" error={draft.intervalHours === null ? 'Enter a number' : undefined}>
                <NumberInput id="backup-interval" suffix="hours" min={1} max={8760} value={draft.intervalHours} onChange={(intervalHours) => setDraft({ ...draft, intervalHours })} />
              </Field>
              <Field label="Keep" htmlFor="backup-retention" error={draft.retentionCount === null ? 'Enter a number' : undefined}>
                <NumberInput id="backup-retention" suffix="backups" min={1} max={200} value={draft.retentionCount} onChange={(retentionCount) => setDraft({ ...draft, retentionCount })} />
              </Field>
            </fieldset>
            <p className="text-xs text-muted-foreground">Older manual and scheduled backups are removed beyond this count. Rollback copies are kept.</p>
          </SettingsSection>
          <SaveBar
            dirty={dirty}
            disabled={incomplete || saving}
            // SaveBar's own spinner widens the Save button, so the busy state goes in the status line.
            status={saving ? <Saving /> : saveError ? <span role="alert" className="text-destructive">{saveError}</span> : dirty ? 'Unsaved changes' : undefined}
            saveLabel="Save schedule"
            onDiscard={() => {
              setDraft(config)
              setSaveError('')
            }}
          />
        </form>
      ) : (
        <SettingsSection title="Schedule">
          {configError ? (
            <ErrorNote onRetry={() => setAttempt({ ...attempt, config: attempt.config + 1 })}>Couldn't load the backup schedule. {configError}</ErrorNote>
          ) : (
            <div role="status" aria-busy="true" className="space-y-4">
              <span className="sr-only">Loading the backup schedule</span>
              <Skeleton className="h-5 w-48" />
              <Skeleton className="h-9 w-full" />
            </div>
          )}
        </SettingsSection>
      )}

      {restoring && <RestoreDialog backup={restoring} onClose={() => setRestoring(null)} onRestored={() => void refreshList()} />}
    </div>
  )
}

function BackupRow({ backup, canRestore, disabled, onRestore, onDeleted }: { backup: Backup; canRestore: boolean; disabled: boolean; onRestore: () => void; onDeleted: () => void }) {
  const details = [originLabels[backup.origin], formatBytes(backup.bytes), backup.verified && 'verified'].filter(Boolean).join(' · ')
  return (
    <ListRow
      className={cn(backup.problem && '[&_.truncate]:whitespace-normal')}
      title={<span className="figures">{formatDate(backup.createdAt)}</span>}
      subtitle={
        backup.problem ? (
          <span className="text-destructive">Damaged: {backup.problem}</span>
        ) : (
          <span className="figures" title={backup.id}>{details}</span>
        )
      }
      trailing={
        <>
          <Button size="sm" variant="outline" className="pointer-coarse:h-11" disabled={disabled || !canRestore || Boolean(backup.problem)} title={canRestore ? undefined : 'Restoring needs full administration'} onClick={onRestore}>
            Restore
          </Button>
          <Button asChild size="icon-sm" variant="ghost" className="pointer-coarse:size-11">
            <a href={operationsApi.downloadUrl(backup.id)} download={`${backup.id}.tar`} aria-label={`Download backup from ${formatDate(backup.createdAt)}`} title="Download">
              <DownloadIcon />
            </a>
          </Button>
          <ConfirmDialog
            title="Delete this backup?"
            description={`The ${formatDate(backup.createdAt)} backup (${formatBytes(backup.bytes)}) is removed from the server. This can't be undone.`}
            confirmLabel="Delete backup"
            onConfirm={async () => {
              await operationsApi.deleteBackup(backup.id)
              onDeleted()
              toast('Backup deleted')
            }}
            trigger={
              <Button size="icon-sm" variant="ghost" className="hover:text-destructive pointer-coarse:size-11" disabled={disabled} aria-label={`Delete backup from ${formatDate(backup.createdAt)}`} title="Delete">
                <Trash2Icon />
              </Button>
            }
          />
        </>
      }
    />
  )
}

function RestoreDialog({ backup, onClose, onRestored }: { backup: Backup; onClose: () => void; onRestored: () => void }) {
  const { refresh: refreshAuth } = useAuth()
  const [plan, setPlan] = useState<RestorePlan | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [phrase, setPhrase] = useState('')
  const [phase, setPhase] = useState<'confirm' | 'restoring' | 'reconnecting' | 'done'>('confirm')
  const [result, setResult] = useState<RestoreResult | null>(null)

  useEffect(() => {
    let current = true
    operationsApi
      .previewRestore(backup.id)
      .then((preview) => current && setPlan(preview))
      .catch((cause) => current && setError(errorMessage(cause)))
    return () => {
      current = false
    }
  }, [backup.id, attempt])

  // Polls until the restarted server answers, then reloads the session and the list.
  async function reconnect() {
    setPhase('reconnecting')
    const deadline = Date.now() + 120_000
    while (Date.now() < deadline) {
      await new Promise((resolve) => window.setTimeout(resolve, 2000))
      try {
        await operationsApi.status()
        await refreshAuth()
        onRestored()
        setError('')
        setPhase('done')
        return
      } catch {
        // Still restarting.
      }
    }
    setError('The server has not come back yet. Reload this page once it is available.')
    setPhase('done')
  }

  async function restore(event: FormEvent) {
    event.preventDefault()
    if (!plan || blocked || phrase.trim().toLowerCase() !== 'restore') return
    setPhase('restoring')
    setError('')
    const startedAt = () => operationsApi.status().then((status) => status.startedAt, () => null)
    const before = await startedAt()
    try {
      const restored = await operationsApi.restore(backup.id)
      setResult(restored)
      if (restored.autoRestart) return await reconnect()
      onRestored()
      setPhase('done')
    } catch (cause) {
      // The automatic restart can swallow the response; a server that is gone or started again means the restore went through.
      const after = await startedAt()
      if (plan.autoRestart && (after === null || after !== before)) return await reconnect()
      setError(errorMessage(cause))
      setPhase('confirm')
    }
  }

  const checks: [boolean, string][] = plan
    ? [
        [plan.checksumVerified, plan.checksumVerified ? 'Archive checksums match' : 'Archive checksums do not match'],
        [plan.schemaCompatible, plan.schemaCompatible ? `Schema ${plan.backup.schemaVersion} fits this server` : `Schema ${plan.backup.schemaVersion} does not fit this server (${plan.currentSchemaVersion})`],
        [plan.liveRestoreEnabled, plan.liveRestoreEnabled ? 'Live restores are enabled' : 'Live restores are turned off on this server'],
        [plan.quiesceConfigured, plan.quiesceConfigured ? 'Automation pauses during the restore' : 'Automation cannot be paused for the restore'],
      ]
    : []
  const blocked = checks.find(([ok]) => !ok)?.[1]
  const busy = phase === 'restoring' || phase === 'reconnecting'

  return (
    <DialogShell
      open
      onClose={busy ? () => undefined : onClose}
      size="sm"
      title={phase !== 'done' ? 'Restore this backup?' : error ? 'Server is not back yet' : result ? 'Database restored' : 'Server restarted'}
      description={`${formatDate(backup.createdAt)} · ${originLabels[backup.origin]} · ${formatBytes(backup.bytes)}`}
      footer={
        phase === 'done' ? (
          <Button onClick={onClose}>Done</Button>
        ) : (
          <>
            <p role={error ? 'alert' : 'status'} className={cn('mr-auto min-h-5 min-w-0 basis-full text-[13px] sm:basis-auto sm:flex-1', blocked || error ? 'text-destructive' : 'text-muted-foreground')}>
              {blocked
                ? `Can't restore: ${blocked.charAt(0).toLowerCase() + blocked.slice(1)}.`
                : phase === 'restoring'
                  ? 'Restoring…'
                  : phase === 'reconnecting'
                    ? 'Waiting for the server to restart…'
                    : plan && error}
            </p>
            <Button variant="ghost" disabled={busy} onClick={onClose}>Cancel</Button>
            <Button type="submit" form="restore-form" variant="destructive" disabled={!plan || Boolean(blocked) || busy || phrase.trim().toLowerCase() !== 'restore'}>
              <span className={cn(busy && 'invisible')}>Restore database</span>
              {busy && <Spinner className="absolute text-current" />}
            </Button>
          </>
        )
      }
    >
      {phase === 'done' ? (
        <div className="space-y-3 text-[13.5px]" role="status">
          {result && (
            <p className="flex items-start gap-2.5">
              <CircleCheckIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-success" />
              <span>
                Restored in <span className="figures">{result.durationSeconds.toFixed(1)}s</span>.
                {result.rollbackBackupId && ' The previous database was saved as a rollback copy in the list.'}
                {!result.autoRestart && ' Restart the server so every service picks up the restored data.'}
              </span>
            </p>
          )}
          {!result && !error && <p>The server restarted before it answered, so the restore most likely finished. Check your library, and restore the rollback copy from the list if something is wrong.</p>}
          {(result?.notes ?? []).map((note) => <p key={note} className="text-muted-foreground">{note}</p>)}
          {error && <ErrorNote>{error}</ErrorNote>}
        </div>
      ) : !plan ? (
        error ? (
          <ErrorNote onRetry={() => { setError(''); setAttempt((value) => value + 1) }}>{error}</ErrorNote>
        ) : (
          <div role="status" aria-busy="true" className="space-y-3">
            <span className="sr-only">Checking the backup</span>
            {[0, 1, 2, 3].map((row) => <Skeleton key={row} className="h-4 w-3/4" />)}
            <Skeleton className="mt-5 h-16 w-full" />
          </div>
        )
      ) : (
        <form id="restore-form" onSubmit={restore} className="space-y-5 text-[13.5px]">
          <ul className="space-y-1.5" aria-label="Checks">
            {checks.map(([ok, label]) => (
              <li key={label} className={cn('flex items-center gap-2', ok ? 'text-muted-foreground' : 'text-destructive')}>
                {ok ? <CheckIcon aria-hidden="true" className="size-4 text-success" /> : <XIcon aria-hidden="true" className="size-4" />}
                {label}
              </li>
            ))}
          </ul>
          <ul className="list-disc space-y-1.5 pl-4 leading-relaxed marker:text-faint-foreground">
            <li>Accounts, sessions, API tokens and stored credentials are replaced with the ones in this backup.</li>
            {plan.willCreateRollbackBackup && <li>The current database is saved as a rollback copy first.</li>}
            <li>{plan.autoRestart ? 'The server restarts and this page reconnects on its own.' : 'Restart the server afterwards so every service picks up the restored data.'}</li>
            <li>Only restore backups from a server you trust; the archive's database commands run as they are.</li>
          </ul>
          {(plan.warnings ?? []).length > 0 && <Callout tone="warning">{plan.warnings?.map((warning) => <p key={warning}>{warning}</p>)}</Callout>}
          <Disclosure title="What this backup contains" className="text-[13px]">
            <p className="text-muted-foreground">{plan.backup.included.join(', ')}.</p>
            {plan.backup.excluded.length > 0 && <p className="mt-1.5 text-faint-foreground">Not included: {plan.backup.excluded.join(', ')}.</p>}
          </Disclosure>
          {!blocked && (
            <Field label={<>Type <span className="font-mono text-foreground">restore</span> to confirm</>} htmlFor="restore-confirm">
              <Input id="restore-confirm" autoFocus value={phrase} autoComplete="off" autoCapitalize="off" spellCheck={false} disabled={busy} onChange={(event) => setPhrase(event.target.value)} />
            </Field>
          )}
        </form>
      )}
    </DialogShell>
  )
}
