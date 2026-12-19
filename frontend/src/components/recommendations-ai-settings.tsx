import type { ReactNode } from 'react'
import { Loaded, ServiceError, ServiceStatus } from '@/components/settings-document'
import type { AIDraft, Resource, SettingsDocument } from '@/components/settings-resources'
import { SecretField } from '@/components/settings-shared'
import { Disclosure } from '@/components/ui/disclosure'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SettingsSection } from '@/components/ui/settings-section'
import { discoveryApi, type AISettingsView } from '@/lib/discovery-api'

const aiFields: (keyof AIDraft)[] = ['baseURL', 'model', 'apiKey', 'maxTokens', 'temperature']
const testAI = async () => ({ ai: await discoveryApi.testAI() })

// The AI provider block of Settings › Connections. A test also lists the provider's models as suggestions.
export function AIProviderSection({ doc, ai, children }: { doc: SettingsDocument; ai: Resource<AISettingsView, AIDraft>; children?: ReactNode }) {
  const models = doc.results.ai?.models ?? []
  const testable = Boolean(ai.saved && ai.saved.baseURL && ai.saved.model) || ai.dirty
  return (
    <SettingsSection
      title="AI provider"
      description="A custom provider takes priority over Cloud for Explore and enables Watch Tonight, music picks and subtitle translation."
      aside={<ServiceStatus doc={doc} service="ai" resource={ai} fields={aiFields} configured={saved => Boolean(saved.baseURL && saved.model)} optional run={testAI} />}
    >
      <Loaded resource={ai}>
        {(draft, saved) => (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Base URL" htmlFor="ai-url" hint="Any OpenAI-compatible API. Powers recommendations and subtitle translation.">
                <Input id="ai-url" type="url" value={draft.baseURL} placeholder="https://api.openai.com/v1" spellCheck={false} onChange={event => ai.set({ baseURL: event.target.value })} />
              </Field>
              <Field label="Model" htmlFor="ai-model" hint={models.length ? `${models.length} ${models.length === 1 ? 'model' : 'models'} available from the provider.` : testable ? 'Test the connection to list the provider’s models.' : undefined}>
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
            {children}
            <Disclosure title="Response limits">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Max tokens" htmlFor="ai-max-tokens" hint="Per request, up to 4096." error={doc.fieldError('ai-max-tokens')}>
                  <NumberInput id="ai-max-tokens" min={1} max={4096} value={draft.maxTokens} onChange={maxTokens => ai.set({ maxTokens })} />
                </Field>
                <Field label="Temperature" htmlFor="ai-temperature" hint="0 is predictable, 2 is adventurous." error={doc.fieldError('ai-temperature')}>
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

