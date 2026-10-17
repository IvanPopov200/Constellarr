import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { BellRingIcon, CircleCheckIcon, HistoryIcon, SettingsIcon, TriangleAlertIcon } from 'lucide-react'
import { CardHeading } from '@/components/settings-shared'
import { SaveBar } from '@/components/ui/save-bar'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, LoadingState } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import {
  operationsApi,
  type AlertHistoryEntry,
  type AlertRule,
  type AlertRuleConfig,
  type AlertSeverity,
  type AlertsConfig,
  type WebhookUpdate,
} from '@/lib/operations-api'

const severities: AlertSeverity[] = ['info', 'warning', 'critical']

const severityCallouts = { info: 'info', warning: 'warning', critical: 'danger' } as const
const severityBadges = { info: 'info', warning: 'warning', critical: 'destructive' } as const

const ruleCopy: Record<string, { title: string; description: string }> = {
  filesystem_low_space: {
    title: 'Low disk space',
    description: 'Fires when the data volume runs low on free space.',
  },
  provider_failures: {
    title: 'Provider failures',
    description: 'Fires when indexer, metadata, subtitle, or request providers fail repeatedly.',
  },
  download_import_failures: {
    title: 'Download and import failures',
    description: 'Fires when downloads fail or files cannot be imported.',
  },
  job_stuck: {
    title: 'Stuck jobs',
    description: 'Fires when an active download stops making progress.',
  },
  db_health: {
    title: 'Database health',
    description: 'Fires when PostgreSQL is unreachable.',
  },
}

function ruleTitle(name: string) {
  return ruleCopy[name]?.title ?? name.replace(/_/g, ' ')
}

const emptyWebhook: WebhookUpdate = {
  enabled: false,
  url: '',
  headerName: 'X-Constellarr-Secret',
  secret: '',
  timeoutSeconds: 5,
  minimumIntervalSeconds: 300,
  notifyRecovery: true,
}

// The saved view never carries the secret; the draft keeps the field empty until it is replaced.
function webhookDraft(view: AlertsConfig['webhook']): WebhookUpdate {
  return {
    enabled: view.enabled,
    url: view.url,
    headerName: view.headerName,
    secret: '',
    timeoutSeconds: view.timeoutSeconds,
    minimumIntervalSeconds: view.minimumIntervalSeconds,
    notifyRecovery: view.notifyRecovery,
  }
}

export function AlertsPanel() {
  const { can } = useAuth()
  const canReadSettings = can('settings.read')
  const canWriteSettings = can('settings.write')
  const [alerts, setAlerts] = useState<AlertRule[] | null>(null)
  const [config, setConfig] = useState<AlertsConfig | null>(null)
  const [history, setHistory] = useState<AlertHistoryEntry[]>([])
  const [draft, setDraft] = useState<AlertRuleConfig[] | null>(null)
  const [webhook, setWebhook] = useState<WebhookUpdate>(emptyWebhook)
  const [secretConfigured, setSecretConfigured] = useState(false)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    // Monitoring readers may see live alerts without the settings permission that guards the thresholds.
    const settings = canReadSettings ? operationsApi.alertsConfig(controller.signal) : Promise.resolve(null)
    Promise.all([operationsApi.alerts(controller.signal), settings, operationsApi.alertHistory(controller.signal)])
      .then(([live, settings, entries]) => {
        if (controller.signal.aborted) return
        setAlerts(live.alerts)
        setHistory(entries)
        if (settings === null) return
        setConfig(settings)
        setDraft(settings.rules)
        setSecretConfigured(settings.webhook.secretConfigured)
        setWebhook(webhookDraft(settings.webhook))
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    const timer = window.setInterval(() => {
      operationsApi
        .alerts()
        .then((live) => setAlerts(live.alerts))
        .catch(() => undefined)
    }, 15000)
    return () => {
      window.clearInterval(timer)
      controller.abort()
    }
  }, [canReadSettings])

  const dirty =
    config !== null &&
    draft !== null &&
    (JSON.stringify(draft) !== JSON.stringify(config.rules) ||
      webhook.enabled !== config.webhook.enabled ||
      webhook.url !== config.webhook.url ||
      webhook.headerName !== config.webhook.headerName ||
      webhook.timeoutSeconds !== config.webhook.timeoutSeconds ||
      webhook.minimumIntervalSeconds !== config.webhook.minimumIntervalSeconds ||
      webhook.notifyRecovery !== config.webhook.notifyRecovery ||
      webhook.secret !== '')

  function updateRule(
    name: string,
    change: Omit<Partial<AlertRuleConfig>, 'thresholds'> & { thresholds?: Partial<AlertRuleConfig['thresholds']> },
  ) {
    if (!draft) return
    setNotice('')
    setError('')
    setDraft(
      draft.map((rule) =>
        rule.name === name ? { ...rule, ...change, thresholds: { ...rule.thresholds, ...(change.thresholds ?? {}) } } : rule,
      ),
    )
  }

  async function save(event: FormEvent) {
    event.preventDefault()
    if (!draft || !canWriteSettings) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const saved = await operationsApi.saveAlertsConfig({ rules: draft, webhook })
      setConfig(saved)
      setDraft(saved.rules)
      setSecretConfigured(saved.webhook.secretConfigured)
      setWebhook(webhookDraft(saved.webhook))
      setNotice('Alert settings saved. Changes take effect on the next check.')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  if (loading && !alerts) {
    return <LoadingState>Loading alerts…</LoadingState>
  }
  if (!alerts) {
    return <ErrorNote>{error || 'Alerts could not be loaded.'}</ErrorNote>
  }

  const firing = alerts.filter((alert) => alert.firing && alert.enabled)
  const editable = config !== null && draft !== null
  const readOnly = !canWriteSettings
  const status = error ? <span className="text-destructive">{error}</span> : notice ? <span className="text-success">{notice}</span> : undefined

  return (
    <form onSubmit={save} className="space-y-6">
      {error && !editable && <ErrorNote>{error}</ErrorNote>}
      {!canReadSettings && (
        <Callout tone="info">Alert rules and notifications need the settings permission. Active alerts and history stay visible here.</Callout>
      )}
      {canReadSettings && !canWriteSettings && (
        <Callout tone="info">Alert settings are shown read-only. Changing them needs the settings write permission.</Callout>
      )}

      <Card>
        <CardHeading
          icon={BellRingIcon}
          title="Active alerts"
          description="Rules that currently need attention, refreshed automatically."
          action={<Badge variant={firing.length > 0 ? 'destructive' : 'success'}>{firing.length > 0 ? `${firing.length} firing` : 'All clear'}</Badge>}
        />
        <CardContent className="gap-3">
          {firing.length === 0 && (
            <p className="flex items-center gap-2.5 text-[13px] text-muted-foreground">
              <CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />
              No alerts are firing. Rules below stay active in the background.
            </p>
          )}
          {firing.map((alert) => (
            <Callout
              key={alert.name}
              tone={severityCallouts[alert.severity]}
              title={ruleTitle(alert.name)}
              action={<Badge variant={severityBadges[alert.severity]}>{alert.severity}</Badge>}
            >
              {alert.message}
              {alert.since && <span className="block text-xs opacity-80">Firing {formatAge(alert.since)}</span>}
            </Callout>
          ))}
        </CardContent>
      </Card>

      {editable && (
        <Disclosure
          title="Alert rules & notifications"
          description={dirty ? <span className="text-warning">Unsaved changes</span> : 'Thresholds, severity, and webhook delivery.'}
          icon={SettingsIcon}
        >
          <fieldset disabled={readOnly} className="min-w-0 space-y-6">
            <FieldGroup title="Alert rules" description="Thresholds and severity for each built-in rule.">
              <ul className="divide-y divide-border">
                {draft.map((rule) => (
                  <li key={rule.name} className="space-y-3 py-4 first:pt-0 last:pb-0">
                    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
                      <div className="min-w-0 flex-1 basis-56">
                        <p className="text-sm font-semibold">{ruleTitle(rule.name)}</p>
                        <p className="text-xs text-muted-foreground">{ruleCopy[rule.name]?.description}</p>
                      </div>
                      <div className="flex items-center gap-4">
                        <Select
                          aria-label={`${ruleTitle(rule.name)} severity`}
                          className="w-32"
                          value={rule.severity}
                          disabled={!rule.enabled}
                          onChange={(event) => updateRule(rule.name, { severity: event.target.value as AlertSeverity })}
                        >
                          {severities.map((severity) => (
                            <option key={severity} value={severity}>
                              {severity}
                            </option>
                          ))}
                        </Select>
                        <Switch
                          id={`rule-${rule.name}`}
                          label="Enabled"
                          checked={rule.enabled}
                          onChange={(enabled) => updateRule(rule.name, { enabled })}
                          className="items-center"
                        />
                      </div>
                    </div>
                    <div className="grid gap-4 sm:grid-cols-2">
                      {rule.name === 'filesystem_low_space' && (
                        <>
                          <NumberField
                            id={`${rule.name}-bytes`}
                            label="Minimum free space (GiB)"
                            value={rule.thresholds.minimumFreeBytes / 1024 ** 3}
                            step="0.5"
                            disabled={!rule.enabled}
                            onChange={(value) => updateRule(rule.name, { thresholds: { minimumFreeBytes: Math.round(value * 1024 ** 3) } })}
                          />
                          <NumberField
                            id={`${rule.name}-percent`}
                            label="Minimum free space (%)"
                            value={rule.thresholds.minimumFreePercent}
                            step="1"
                            disabled={!rule.enabled}
                            onChange={(value) => updateRule(rule.name, { thresholds: { minimumFreePercent: value } })}
                          />
                        </>
                      )}
                      {(rule.name === 'provider_failures' || rule.name === 'download_import_failures') && (
                        <>
                          <NumberField
                            id={`${rule.name}-window`}
                            label="Window (minutes)"
                            value={rule.thresholds.windowMinutes}
                            step="5"
                            disabled={!rule.enabled}
                            onChange={(value) => updateRule(rule.name, { thresholds: { windowMinutes: value } })}
                          />
                          <NumberField
                            id={`${rule.name}-threshold`}
                            label="Failures above"
                            value={rule.thresholds.threshold}
                            step="1"
                            disabled={!rule.enabled}
                            onChange={(value) => updateRule(rule.name, { thresholds: { threshold: value } })}
                          />
                        </>
                      )}
                      {rule.name === 'job_stuck' && (
                        <NumberField
                          id={`${rule.name}-stuck`}
                          label="No progress for (minutes)"
                          value={rule.thresholds.stuckMinutes}
                          step="5"
                          disabled={!rule.enabled}
                          onChange={(value) => updateRule(rule.name, { thresholds: { stuckMinutes: value } })}
                        />
                      )}
                      {rule.name === 'db_health' && (
                        <NumberField
                          id={`${rule.name}-failures`}
                          label="Failed checks in a row"
                          value={rule.thresholds.failures}
                          step="1"
                          disabled={!rule.enabled}
                          onChange={(value) => updateRule(rule.name, { thresholds: { failures: value } })}
                        />
                      )}
                    </div>
                  </li>
                ))}
              </ul>
            </FieldGroup>

            <FieldGroup title="Webhook notifications" description="Sends one JSON message per alert transition. Failures are logged without the URL or the secret.">
              <Switch
                id="webhook-enabled"
                label="Send alert notifications"
                description="Recovery messages follow the switch below."
                checked={webhook.enabled}
                onChange={(enabled) => setWebhook({ ...webhook, enabled })}
              />
              <Field label="Webhook URL" htmlFor="webhook-url">
                <Input
                  id="webhook-url"
                  value={webhook.url}
                  placeholder="https://example.com/constellarr"
                  onChange={(event) => setWebhook({ ...webhook, url: event.target.value })}
                />
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Secret header" htmlFor="webhook-header">
                  <Input id="webhook-header" value={webhook.headerName} onChange={(event) => setWebhook({ ...webhook, headerName: event.target.value })} />
                </Field>
                <Field label="Secret value" htmlFor="webhook-secret">
                  <Input
                    id="webhook-secret"
                    type="password"
                    autoComplete="new-password"
                    value={webhook.secret ?? ''}
                    placeholder={secretConfigured ? 'Saved secret (leave blank to keep)' : 'Optional shared secret'}
                    onChange={(event) => setWebhook({ ...webhook, secret: event.target.value })}
                  />
                </Field>
                <NumberField
                  id="webhook-timeout"
                  label="Timeout (seconds)"
                  value={webhook.timeoutSeconds}
                  step="1"
                  onChange={(value) => setWebhook({ ...webhook, timeoutSeconds: value })}
                />
                <NumberField
                  id="webhook-interval"
                  label="Minimum seconds between repeats"
                  value={webhook.minimumIntervalSeconds}
                  step="30"
                  onChange={(value) => setWebhook({ ...webhook, minimumIntervalSeconds: value })}
                />
              </div>
              <Switch
                id="webhook-recovery"
                label="Send recovery notifications"
                description="A resolved message is delivered when an alert clears."
                checked={webhook.notifyRecovery}
                onChange={(notifyRecovery) => setWebhook({ ...webhook, notifyRecovery })}
              />
            </FieldGroup>
          </fieldset>
          {canWriteSettings && (
            <SaveBar
              className="mt-6 -mb-2"
              dirty={dirty}
              saving={busy}
              status={status}
              saveLabel="Save alert settings"
              onDiscard={() => {
                setDraft(config.rules)
                setWebhook(webhookDraft(config.webhook))
                setError('')
                setNotice('')
              }}
            />
          )}
        </Disclosure>
      )}

      <Card className="gap-0 py-0">
        <div className="py-5">
          <CardHeading icon={HistoryIcon} title="Alert history" description="The most recent rule transitions." />
        </div>
        {history.length === 0 ? (
          <CardContent className="pb-5">
            <EmptyState compact icon={CircleCheckIcon} title="No alerts have fired yet" description="Rule transitions are recorded here when an alert fires or clears." />
          </CardContent>
        ) : (
          <ul className="divide-y divide-border border-t border-border">
            {history.slice(0, 20).map((entry) => (
              <li key={entry.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-5 py-3 text-[13px]">
                {entry.firing ? (
                  <TriangleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-warning" />
                ) : (
                  <CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />
                )}
                <span className="font-semibold">{ruleTitle(entry.name)}</span>
                <Badge variant={entry.firing ? severityBadges[entry.severity] : 'success'}>{entry.firing ? 'Firing' : 'Resolved'}</Badge>
                {entry.message && <span className="min-w-0 flex-1 basis-48 break-words text-muted-foreground">{entry.message}</span>}
                <time dateTime={entry.at} title={entry.at} className="ml-auto text-xs text-muted-foreground">{formatAge(entry.at)}</time>
              </li>
            ))}
          </ul>
        )}
      </Card>
    </form>
  )
}

function NumberField({
  id,
  label,
  value,
  step,
  disabled,
  onChange,
}: {
  id: string
  label: string
  value: number
  step: string
  disabled?: boolean
  onChange: (value: number) => void
}) {
  return (
    <Field label={label} htmlFor={id}>
      <Input
        id={id}
        type="number"
        min="0"
        step={step}
        disabled={disabled}
        value={Number.isFinite(value) ? value : 0}
        onChange={(event) => onChange(Number(event.target.value) || 0)}
      />
    </Field>
  )
}
