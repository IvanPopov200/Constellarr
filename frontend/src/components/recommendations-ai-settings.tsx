import { Loaded, ServiceError, ServiceStatus } from '@/components/settings-document'
import type { AIDraft, Resource, SettingsDocument } from '@/components/settings-resources'
import { SecretField } from '@/components/settings-shared'
import { Disclosure } from '@/components/ui/disclosure'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SettingsSection } from '@/components/ui/settings-section'
import { discoveryApi, type AISettingsView } from '@/lib/discovery-api'

// The AI provider block of Settings › Connections. A test also lists the provider's models as suggestions.
export function AIProviderSection({ doc, ai }: { doc: SettingsDocument; ai: Resource<AISettingsView, AIDraft> }) {
  const models = doc.results.ai?.models ?? []
  const test = () => doc.test('ai', async () => ({ ai: await discoveryApi.testAI() }), ai.dirty)
  return (
    <SettingsSection
      title="AI provider"
      aside={ai.saved && <ServiceStatus doc={doc} service="ai" dirty={ai.dirty} configured={Boolean(ai.saved.baseURL && ai.saved.model)} optional onTest={test} />}
    >
      <Loaded resource={ai}>
        {(draft, saved) => (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Base URL" htmlFor="ai-url" hint="Any OpenAI-compatible API. Powers recommendations and subtitle translation.">
                <Input id="ai-url" type="url" value={draft.baseURL} placeholder="https://api.openai.com/v1" spellCheck={false} onChange={event => ai.set({ baseURL: event.target.value })} />
              </Field>
              <Field label="Model" htmlFor="ai-model" hint={models.length ? `${models.length} models available from the provider.` : 'Test the connection to list the provider’s models.'}>
                <Input id="ai-model" list="ai-models" value={draft.model} placeholder="gpt-4o-mini" spellCheck={false} autoComplete="off" onChange={event => ai.set({ model: event.target.value })} />
              </Field>
              <datalist id="ai-models">
                {models.map(model => <option key={model} value={model} />)}
              </datalist>
              <SecretField
                id="ai-key"
                label="API key"
                configured={saved.apiKeyConfigured}
                value={draft.apiKey}
                hint={saved.apiKeyConfigured ? undefined : 'Optional for local endpoints.'}
                onChange={apiKey => ai.set({ apiKey })}
              />
            </div>
            <ServiceError doc={doc} service="ai" />
            <Disclosure title="Response limits">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Max tokens" htmlFor="ai-max-tokens" hint="Per request, up to 4096.">
                  <NumberInput id="ai-max-tokens" min={1} max={4096} value={draft.maxTokens} onChange={maxTokens => ai.set({ maxTokens })} />
                </Field>
                <Field label="Temperature" htmlFor="ai-temperature" hint="0 is predictable, 2 is adventurous.">
                  <NumberInput id="ai-temperature" min={0} max={2} step={0.1} value={draft.temperature} onChange={temperature => ai.set({ temperature })} />
                </Field>
              </div>
            </Disclosure>
          </>
        )}
      </Loaded>
    </SettingsSection>
  )
}

// Settings › Connections renders the AI provider itself; App.tsx still mounts this export until the shell stops.
export function AISettings() {
  return null
}
