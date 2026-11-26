import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { EyeIcon, EyeOffIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { operationsApi, ruleCopy, ruleTitle, type AlertRuleConfig, type AlertSeverity, type AlertsConfig, type AlertThresholds, type WebhookUpdate } from '@/lib/operations-api'

const severityLabels: Record<AlertSeverity, string> = { info: 'Info', warning: 'Warning', critical: 'Critical' }

// The saved view never carries the secret; the draft keeps the field empty until it is replaced.
function webhookDraft(view: AlertsConfig['webhook']): WebhookUpdate {
  const { enabled, url, headerName, timeoutSeconds, minimumIntervalSeconds, notifyRecovery } = view
  return { enabled, url, headerName, timeoutSeconds, minimumIntervalSeconds, notifyRecovery, secret: '' }
}

const finite = (value: number) => Number.isFinite(value)

const Saving = () => <span className="inline-flex items-center gap-2"><Spinner className="size-3.5" />Saving…</span>


export function AlertsPanel() {
  const { can } = useAuth()
  const readOnly = !can('settings.write')
  const [config, setConfig] = useState<AlertsConfig | null>(null)
  const [rules, setRules] = useState<AlertRuleConfig[]>([])
  const [webhook, setWebhook] = useState<WebhookUpdate | null>(null)
  const [showSecret, setShowSecret] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [loadError, setLoadError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    operationsApi
      .alertsConfig(controller.signal)
      .then((saved) => {
        setConfig(saved)
        setRules(saved.rules)
        setWebhook(webhookDraft(saved.webhook))
        setLoadError('')
      })
      .catch((cause) => !controller.signal.aborted && setLoadError(errorMessage(cause)))
    return () => controller.abort()
  }, [attempt])

  if (!config || !webhook) {
    if (loadError) return <ErrorNote onRetry={() => setAttempt((value) => value + 1)}>{loadError}</ErrorNote>
    return (
      <div role="status" aria-busy="true" className="space-y-6 pt-2">
        <span className="sr-only">Loading alert rules</span>
        {[0, 1, 2].map((row) => <Skeleton key={row} className="h-20 rounded-lg" />)}
      </div>
    )
  }

  const savedWebhook = webhookDraft(config.webhook)
  const dirty = JSON.stringify(rules) !== JSON.stringify(config.rules) || JSON.stringify(webhook) !== JSON.stringify(savedWebhook)
  const invalid = rules.some((rule) => Object.values(rule.thresholds).some((value) => !finite(value))) ||
    !finite(webhook.timeoutSeconds) || !finite(webhook.minimumIntervalSeconds)

  function updateRule(name: string, change: Partial<AlertRuleConfig>) {
    setError('')
    setRules((current) => current.map((rule) => (rule.name === name ? { ...rule, ...change } : rule)))
  }

  // A disabled rule's fields can't be edited, so turning it off puts back any threshold left blank.
  function restoreBlanks(rule: AlertRuleConfig) {
    const saved = config?.rules.find((entry) => entry.name === rule.name)?.thresholds ?? rule.thresholds
    return Object.fromEntries(Object.entries(rule.thresholds).map(([key, value]) => [key, finite(value) ? value : saved[key as keyof AlertThresholds]])) as AlertThresholds
  }

  function updateWebhook(change: Partial<WebhookUpdate>) {
    setError('')
    setWebhook((current) => current && { ...current, ...change })
  }

  async function save(event: FormEvent) {
    event.preventDefault()
    if (readOnly || !dirty || invalid || !webhook) return
    setSaving(true)
    setError('')
    try {
      const saved = await operationsApi.saveAlertsConfig({ rules, webhook })
      setConfig(saved)
      setRules(saved.rules)
      setWebhook(webhookDraft(saved.webhook))
      toast('Alert rules saved', { tone: 'success' })
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  return (
    // Focused fields scroll clear of the sticky SaveBar and the phone tab bar.
    <form onSubmit={save} className="[&_input]:scroll-mb-44 [&_select]:scroll-mb-44">
      <fieldset disabled={readOnly} className="min-w-0">
        <SettingsSection title="Rules" description={readOnly ? 'Changing rules needs the settings write permission.' : 'Checked every 15 seconds.'}>
          <ul className="divide-y divide-border">
            {rules.map((rule) => {
              const copy = ruleCopy[rule.name]
              return (
                <li key={rule.name} className="space-y-3 py-5 first:pt-0 last:pb-0">
                  <Switch
                    id={`rule-${rule.name}`}
                    label={ruleTitle(rule.name)}
                    description={copy?.description}
                    checked={rule.enabled}
                    onChange={(enabled) => updateRule(rule.name, { enabled, thresholds: enabled ? rule.thresholds : restoreBlanks(rule) })}
                  />
                  <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
                    {copy?.thresholds.map((field) => {
                      const id = `${rule.name}-${field.key}`
                      const raw = rule.thresholds[field.key]
                      const value = finite(raw) ? raw / (field.scale ?? 1) : null
                      return (
                        <Field key={field.key} label={field.label} htmlFor={id} error={value === null ? 'Enter a number' : undefined}>
                          <NumberInput
                            id={id}
                            value={value}
                            min={field.min}
                            max={field.max}
                            step={field.step}
                            suffix={field.suffix}
                            disabled={!rule.enabled}
                            onChange={(next) =>
                              updateRule(rule.name, { thresholds: { ...rule.thresholds, [field.key]: next === null ? NaN : Math.round(next * (field.scale ?? 1)) } })
                            }
                          />
                        </Field>
                      )
                    })}
                    <Field label="Severity" htmlFor={`${rule.name}-severity`}>
                      <Select
                        id={`${rule.name}-severity`}
                        className="w-full"
                        value={rule.severity}
                        disabled={!rule.enabled}
                        onChange={(event) => updateRule(rule.name, { severity: event.target.value as AlertSeverity })}
                      >
                        {Object.entries(severityLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                      </Select>
                    </Field>
                  </div>
                </li>
              )
            })}
          </ul>
        </SettingsSection>

        <SettingsSection title="Webhook" description="One JSON message per alert change.">
          <Switch
            id="webhook-enabled"
            label="Send alerts to a webhook"
            checked={webhook.enabled}
            onChange={(enabled) => updateWebhook({ enabled })}
          />
          <fieldset disabled={!webhook.enabled} className="grid min-w-0 gap-4">
            <Field label="URL" htmlFor="webhook-url">
              <Input id="webhook-url" type="url" inputMode="url" value={webhook.url} placeholder="https://example.com/hooks/constellarr" onChange={(event) => updateWebhook({ url: event.target.value })} />
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Secret header" htmlFor="webhook-header">
                <Input id="webhook-header" value={webhook.headerName} onChange={(event) => updateWebhook({ headerName: event.target.value })} />
              </Field>
              <Field label="Secret" htmlFor="webhook-secret" hint={config.webhook.secretConfigured ? 'Leave blank to keep the saved secret.' : undefined}>
                <div className="relative">
                  <Input
                    id="webhook-secret"
                    type={showSecret ? 'text' : 'password'}
                    autoComplete="new-password"
                    value={webhook.secret ?? ''}
                    placeholder={config.webhook.secretConfigured ? '••••••••' : 'Optional'}
                    className="pr-11"
                    onChange={(event) => updateWebhook({ secret: event.target.value })}
                  />
                  <Button type="button" variant="ghost" size="icon-sm" className="absolute top-0.5 right-0.5" aria-label={showSecret ? 'Hide secret' : 'Show secret'} aria-pressed={showSecret} onClick={() => setShowSecret(!showSecret)}>
                    {showSecret ? <EyeOffIcon /> : <EyeIcon />}
                  </Button>
                </div>
              </Field>
              <Field label="Timeout" htmlFor="webhook-timeout" error={finite(webhook.timeoutSeconds) ? undefined : 'Enter a number'}>
                <NumberInput id="webhook-timeout" suffix="sec" min={1} max={30} value={finite(webhook.timeoutSeconds) ? webhook.timeoutSeconds : null} onChange={(value) => updateWebhook({ timeoutSeconds: value ?? NaN })} />
              </Field>
              <Field label="Repeat at most every" htmlFor="webhook-interval" error={finite(webhook.minimumIntervalSeconds) ? undefined : 'Enter a number'}>
                <NumberInput id="webhook-interval" suffix="sec" min={0} max={86400} value={finite(webhook.minimumIntervalSeconds) ? webhook.minimumIntervalSeconds : null} onChange={(value) => updateWebhook({ minimumIntervalSeconds: value ?? NaN })} />
              </Field>
            </div>
            <Switch id="webhook-recovery" label="Also send when an alert clears" checked={webhook.notifyRecovery} onChange={(notifyRecovery) => updateWebhook({ notifyRecovery })} />
          </fieldset>
        </SettingsSection>
      </fieldset>

      {!readOnly && (
        <SaveBar
          dirty={dirty}
          disabled={invalid || saving}
          // SaveBar's own spinner widens the Save button, so the busy state goes in the status line.
          status={saving ? <Saving /> : error ? <span role="alert" className="text-destructive">{error}</span> : invalid ? 'Fill in every threshold to save.' : dirty ? 'Unsaved changes' : undefined}
          saveLabel="Save rules"
          onDiscard={() => {
            setRules(config.rules)
            setWebhook(savedWebhook)
            setError('')
          }}
        />
      )}
    </form>
  )
}
