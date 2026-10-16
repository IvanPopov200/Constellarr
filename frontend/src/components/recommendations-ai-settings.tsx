import { useEffect, useState, type FormEvent } from 'react'
import { Eye, EyeOff, ListRestart, PlugZap, Sparkles } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, ErrorNote, LoadingState, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, type AISettingsView, type AITestResult } from '@/lib/discovery-api'

type Draft = AISettingsView & { apiKey: string }

function toDraft(settings: AISettingsView): Draft {
  return { ...settings, apiKey: '' }
}

export function AISettings() {
  const { can } = useAuth()
  const canRead = can(accessPermissions.settingsRead)
  const canWrite = can(accessPermissions.settingsWrite)
  const [saved, setSaved] = useState<AISettingsView | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [models, setModels] = useState<string[]>([])
  const [test, setTest] = useState<AITestResult | null>(null)
  const [busy, setBusy] = useState<'save' | 'test' | 'models' | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [loading, setLoading] = useState(true)
  const [showKey, setShowKey] = useState(false)
  const dirty = saved !== null && draft !== null && JSON.stringify(draft) !== JSON.stringify(toDraft(saved))

  useEffect(() => {
    if (!canRead) return undefined
    const controller = new AbortController()
    discoveryApi
      .aiSettings(controller.signal)
      .then((settings) => {
        setSaved(settings)
        setDraft(toDraft(settings))
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [canRead])

  function change(next: Draft) {
    if (!canWrite) return
    setDraft(next)
    setTest(null)
    setNotice('')
    setError('')
  }

  async function save(event: FormEvent) {
    event.preventDefault()
    if (!draft || !canWrite) return
    setBusy('save')
    setError('')
    setNotice('')
    try {
      const settings = await discoveryApi.saveAISettings(draft)
      setSaved(settings)
      setDraft(toDraft(settings))
      setNotice('AI settings saved. Recommendations and subtitle translation now use this provider.')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  async function runTest() {
    if (!canWrite) return
    setBusy('test')
    setTest(null)
    setError('')
    setNotice('')
    try {
      setTest(await discoveryApi.testAI())
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  async function fetchModels() {
    if (!canWrite) return
    setBusy('models')
    setError('')
    setNotice('')
    try {
      const list = await discoveryApi.aiModels()
      setModels(list)
      if (list.length === 0) setError('The provider exposed no models. Many compatible servers do not implement /models.')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  if (!canRead) return null

  const ready = Boolean(saved?.baseURL && saved.model)
  const saveHint = (action: string) => (dirty ? `Save changes before ${action}.` : undefined)
  return (
    <Card>
      <CardHeader className="border-b border-border">
        <CardTitle>
          <Sparkles aria-hidden="true" />
          AI provider
        </CardTitle>
        <CardDescription>
          One OpenAI-compatible endpoint for recommendations and subtitle translation. Credentials stay on the server
          and are never returned to the browser.
        </CardDescription>
        {saved && (
          <CardAction>
            <Badge variant="neutral" className="max-sm:hidden">{saved.apiKeyConfigured ? 'API key saved' : 'No API key'}</Badge>
            <Badge variant={ready ? 'success' : 'warning'}>{ready ? 'Configured' : 'Setup needed'}</Badge>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="gap-5">
        {loading && <LoadingState>Loading AI settings…</LoadingState>}
        {error && <ErrorNote onRetry={() => window.location.reload()}>{error}</ErrorNote>}
        {notice && <Callout tone="success">{notice}</Callout>}
        {saved && draft && (
          <form className="space-y-5" onSubmit={save}>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Base URL" hint="For example https://api.openai.com/v1 or a local compatible server.">
                <Input
                  type="url"
                  required
                  value={draft.baseURL}
                  placeholder="https://api.openai.com/v1"
                  disabled={!canWrite}
                  onChange={(event) => change({ ...draft, baseURL: event.target.value })}
                />
              </Field>
              <Field label="Model" hint="The model name the endpoint expects.">
                <Input required value={draft.model} placeholder="gpt-4o-mini" disabled={!canWrite} onChange={(event) => change({ ...draft, model: event.target.value })} />
              </Field>
              <Field
                label="API key"
                htmlFor="ai-key"
                className="sm:col-span-2"
                hint={
                  saved.apiKeyConfigured
                    ? 'A key is saved. Enter a new value only to replace it.'
                    : 'Leave blank for a local endpoint that accepts unauthenticated requests; the key is never returned to the browser.'
                }
              >
                <div className="relative">
                  <Input
                    id="ai-key"
                    type={showKey ? 'text' : 'password'}
                    autoComplete="new-password"
                    value={draft.apiKey}
                    placeholder={saved.apiKeyConfigured ? 'Saved key (leave blank to keep)' : 'Optional for a local endpoint'}
                    className="pr-11"
                    disabled={!canWrite}
                    onChange={(event) => change({ ...draft, apiKey: event.target.value })}
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    className="absolute top-0.5 right-1"
                    aria-label={showKey ? 'Hide API key' : 'Show API key'}
                    aria-pressed={showKey}
                    disabled={!canWrite}
                    onClick={() => setShowKey(!showKey)}
                  >
                    {showKey ? <EyeOff /> : <Eye />}
                  </Button>
                </div>
              </Field>
              {models.length > 0 && (
                <Field label="Available models" hint="Fetched from the provider." className="sm:col-span-2">
                  <Select value={draft.model} disabled={!canWrite} onChange={(event) => change({ ...draft, model: event.target.value })} className="pointer-coarse:h-11">
                    {models.map((model) => (
                      <option key={model} value={model}>
                        {model}
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
            </div>

            <Disclosure title="Response limits" description="Token budget and temperature for each request.">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Max tokens" hint="Response budget per request.">
                  <Input
                    type="number"
                    min={1}
                    max={4096}
                    value={draft.maxTokens}
                    disabled={!canWrite}
                    onChange={(event) => change({ ...draft, maxTokens: Number(event.target.value) || 1 })}
                  />
                </Field>
                <Field label="Temperature" hint="0 is deterministic, 2 is adventurous.">
                  <Input
                    type="number"
                    min={0}
                    max={2}
                    step={0.1}
                    value={draft.temperature}
                    disabled={!canWrite}
                    onChange={(event) => change({ ...draft, temperature: Number(event.target.value) })}
                  />
                </Field>
              </div>
            </Disclosure>

            {test && (
              <Callout tone={test.ok ? 'success' : 'danger'}>
                {test.ok
                  ? `Connection verified${test.models?.length ? ` · ${test.models.length} models` : ''}`
                  : test.error || 'Connection failed. Check the endpoint, model, and credentials.'}
              </Callout>
            )}

            {canWrite ? (
              <SaveBar
                dirty={dirty}
                saving={busy === 'save'}
                disabled={busy !== null}
                saveLabel="Save"
                onDiscard={() => {
                  setDraft(toDraft(saved))
                  setTest(null)
                }}
                extra={
                  <>
                    <Button type="button" variant="outline" size="sm" disabled={busy !== null || dirty} title={saveHint('testing')} onClick={() => void runTest()}>
                      {busy === 'test' ? <Spinner className="text-current" /> : <PlugZap data-icon="inline-start" />}
                      Test connection
                    </Button>
                    <Button type="button" variant="outline" size="sm" disabled={busy !== null || dirty} title={saveHint('fetching models')} onClick={() => void fetchModels()}>
                      {busy === 'models' ? <Spinner className="text-current" /> : <ListRestart data-icon="inline-start" />}
                      Fetch models
                    </Button>
                  </>
                }
              />
            ) : (
              <p className="border-t border-border pt-4 text-xs text-muted-foreground">
                Your role can view the AI provider settings but not change them.
              </p>
            )}
          </form>
        )}
      </CardContent>
    </Card>
  )
}
