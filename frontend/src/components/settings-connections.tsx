import { AIProviderSection } from '@/components/recommendations-ai-settings'
import { Loaded, ServiceError, ServiceStatus, SettingsForm } from '@/components/settings-document'
import { aiSpec, movieSpec, musicSpec, sourcesSpec, useResource, useSettingsDocument } from '@/components/settings-resources'
import { SecretField } from '@/components/settings-shared'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SettingsSection } from '@/components/ui/settings-section'
import { api } from '@/lib/api'
import { moviesApi } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'

const testSources = () => api.testSources()
const testMovies = () => moviesApi.testConfig()
const testMusic = () => musicApi.testConfig()

// Settings › Connections: every external service on one document with one save bar.
export function ConnectionsSettings({ canWrite }: { canWrite: boolean }) {
  const sources = useResource(sourcesSpec)
  const movie = useResource(movieSpec)
  const music = useResource(musicSpec)
  const ai = useResource(aiSpec)
  const doc = useSettingsDocument([sources, movie, music, ai])

  return (
    <SettingsForm doc={doc} canWrite={canWrite}>
      <SettingsSection
        title="Usenet indexer"
        aside={<ServiceStatus doc={doc} service="indexer" resource={sources} fields={['indexer']} configured={saved => saved.indexer.apiKeyConfigured} run={testSources} />}
      >
        <Loaded resource={sources}>
          {(draft, saved) => (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Indexer URL" htmlFor="indexer-url" hint="The Newznab API endpoint, not the website.">
                  <Input id="indexer-url" type="url" required spellCheck={false} placeholder="https://api.nzbgeek.info" value={draft.indexer.url} onChange={event => sources.set({ indexer: { ...draft.indexer, url: event.target.value } })} />
                </Field>
                <SecretField id="indexer-key" label="Indexer API key" configured={saved.indexer.apiKeyConfigured} value={draft.indexer.apiKey} onChange={apiKey => sources.set({ indexer: { ...draft.indexer, apiKey } })} />
              </div>
              <ServiceError doc={doc} service="indexer" />
            </>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection
        title="Usenet provider"
        aside={<ServiceStatus doc={doc} service="usenet" resource={sources} fields={['usenet', 'fallbacks']} configured={saved => Boolean(saved.usenet.username && saved.usenet.passwordConfigured)} run={testSources} />}
      >
        <Loaded resource={sources} rows={4}>
          {(draft, saved) => {
            const usenet = (patch: Partial<typeof draft.usenet>) => sources.set({ usenet: { ...draft.usenet, ...patch } })
            return (
              <>
                <div className="grid grid-cols-[minmax(0,1fr)_6.5rem] gap-4 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_7rem]">
                  <Field label="Server" htmlFor="usenet-host" hint="Connected over TLS." className="sm:col-span-2">
                    <Input id="usenet-host" required spellCheck={false} placeholder="news.frugalusenet.com" value={draft.usenet.host} onChange={event => usenet({ host: event.target.value })} />
                  </Field>
                  <Field label="Port" htmlFor="usenet-port" error={doc.fieldError('usenet-port')}>
                    <NumberInput id="usenet-port" min={1} max={65535} value={draft.usenet.port} onChange={port => usenet({ port })} />
                  </Field>
                </div>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="Username" htmlFor="usenet-username">
                    <Input id="usenet-username" autoComplete="off" spellCheck={false} value={draft.usenet.username} onChange={event => usenet({ username: event.target.value })} />
                  </Field>
                  <SecretField id="usenet-password" label="Password" configured={saved.usenet.passwordConfigured} value={draft.usenet.password} onChange={password => usenet({ password })} />
                </div>
                <ServiceError doc={doc} service="usenet" />
                <Disclosure title="Connections and fallback servers">
                  <div className="grid gap-4 sm:grid-cols-[8rem_minmax(0,1fr)]">
                    <Field label="Connections" htmlFor="usenet-connections" hint="Your plan’s limit." error={doc.fieldError('usenet-connections')}>
                      <NumberInput id="usenet-connections" min={1} max={32} value={draft.usenet.connections} onChange={connections => usenet({ connections })} />
                    </Field>
                    <Field label="Fallback servers" htmlFor="usenet-fallbacks" hint="Comma separated. Same credentials and port.">
                      <Input id="usenet-fallbacks" spellCheck={false} value={draft.fallbacks} placeholder="eu.frugalusenet.com" onChange={event => sources.set({ fallbacks: event.target.value })} />
                    </Field>
                  </div>
                </Disclosure>
              </>
            )
          }}
        </Loaded>
      </SettingsSection>

      <SettingsSection
        title="Movie and TV metadata"
        description="OMDb supplies titles, ratings, and posters. Once OMDb is set up, TV episode lists come from TVmaze, which needs no key."
        aside={<ServiceStatus doc={doc} service="metadata" resource={movie} fields={['metadataURL', 'metadataAPIKey']} configured={saved => saved.metadataConfigured} run={testMovies} />}
      >
        <Loaded resource={movie}>
          {(draft, saved) => (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="OMDb URL" htmlFor="metadata-url">
                  <Input id="metadata-url" type="url" spellCheck={false} value={draft.metadataURL} placeholder="https://www.omdbapi.com" onChange={event => movie.set({ metadataURL: event.target.value })} />
                </Field>
                <SecretField id="metadata-key" label="OMDb API key" configured={saved.metadataConfigured} value={draft.metadataAPIKey} onChange={metadataAPIKey => movie.set({ metadataAPIKey })} />
              </div>
              {saved.metadataPausedUntil && (
                <Callout tone="warning">
                  OMDb’s daily request limit is used up. Lookups resume {new Date(saved.metadataPausedUntil).toLocaleString([], { weekday: 'short', hour: 'numeric', minute: '2-digit' })}; TV episode lists keep updating from TVmaze.
                </Callout>
              )}
              <ServiceError doc={doc} service="metadata" />
            </>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection
        title="Music metadata"
        aside={<ServiceStatus doc={doc} service="musicBrainz" resource={music} fields={['musicBrainzURL', 'coverArtURL', 'musicBrainzRateMs']} configured={saved => saved.musicBrainzReady} run={testMusic} />}
      >
        <Loaded resource={music}>
          {draft => (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="MusicBrainz URL" htmlFor="musicbrainz-url">
                  <Input id="musicbrainz-url" type="url" spellCheck={false} value={draft.musicBrainzURL} placeholder="https://musicbrainz.org" onChange={event => music.set({ musicBrainzURL: event.target.value })} />
                </Field>
                <Field label="Cover Art Archive URL" htmlFor="coverart-url" hint="Leave empty to skip cover art.">
                  <Input id="coverart-url" type="url" spellCheck={false} value={draft.coverArtURL} placeholder="https://coverartarchive.org" onChange={event => music.set({ coverArtURL: event.target.value })} />
                </Field>
              </div>
              <ServiceError doc={doc} service="musicBrainz" />
              <Disclosure title="Request pacing">
                <Field label="Delay between requests" htmlFor="musicbrainz-rate" hint="MusicBrainz asks for about one request per second." error={doc.fieldError('musicbrainz-rate')} className="max-w-56">
                  <NumberInput id="musicbrainz-rate" min={0} max={10000} suffix="ms" value={draft.musicBrainzRateMs} onChange={musicBrainzRateMs => music.set({ musicBrainzRateMs })} />
                </Field>
              </Disclosure>
            </>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection
        title="Jellyfin"
        aside={<ServiceStatus doc={doc} service="jellyfin" resource={movie} fields={['jellyfinURL', 'jellyfinAPIKey']} configured={saved => saved.jellyfinConfigured} optional run={testMovies} />}
      >
        <Loaded resource={movie}>
          {(draft, saved) => (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Server URL" htmlFor="jellyfin-url" hint="Jellyfin refreshes its library after each import.">
                  <Input id="jellyfin-url" type="url" spellCheck={false} value={draft.jellyfinURL} placeholder="http://jellyfin:8096" onChange={event => movie.set({ jellyfinURL: event.target.value })} />
                </Field>
                <SecretField id="jellyfin-key" label="Jellyfin API key" configured={saved.jellyfinConfigured} value={draft.jellyfinAPIKey} onChange={jellyfinAPIKey => movie.set({ jellyfinAPIKey })} />
              </div>
              <ServiceError doc={doc} service="jellyfin" />
            </>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection title="Notifications">
        <Loaded resource={movie} rows={1}>
          {draft => (
            <Field label="Webhook URL" htmlFor="webhook-url" hint="Posts after each import or failure. Leave empty to turn off." className="sm:max-w-[calc(50%-0.5rem)]">
              <Input id="webhook-url" type="url" spellCheck={false} value={draft.webhookURL} placeholder="https://example.com/hooks/constellarr" onChange={event => movie.set({ webhookURL: event.target.value })} />
            </Field>
          )}
        </Loaded>
      </SettingsSection>

      <AIProviderSection doc={doc} ai={ai} />

      <p className="border-t border-border pt-5 pb-2 text-xs text-muted-foreground">Keys and passwords stay on your server and are never sent back to the browser.</p>
    </SettingsForm>
  )
}
