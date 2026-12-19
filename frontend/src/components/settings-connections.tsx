import { CloudConnection } from '@/components/cloud'
import { AIProviderSection } from '@/components/recommendations-ai-settings'
import { TorrentSourceSettings } from '@/components/torrent-source-settings'
import { torrentsApi } from '@/lib/torrents-api'
import { usePoll } from '@/lib/use-downloads'
import { Loaded, ServiceError, ServiceStatus, SettingsForm } from '@/components/settings-document'
import { aiSpec, movieSpec, musicSpec, sourcesSpec, subtitleSpec, useResource, useSettingsDocument } from '@/components/settings-resources'
import { SecretField } from '@/components/settings-shared'
import { IndexerList, ServerList, SubtitleProviderList } from '@/components/settings-sources'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SettingsSection } from '@/components/ui/settings-section'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { isPublicCleartextHTTP } from '@/lib/jellyfin-url'
import { moviesApi } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'

const testMovies = () => moviesApi.testConfig()
const testMusic = () => musicApi.testConfig()

// Settings › Connections: every external service on one document with one save bar.
export function ConnectionsSettings({ canWrite }: { canWrite: boolean }) {
  const torrentSources = usePoll(torrentsApi.listSources, () => 60_000)
  return (
    <>
      <TorrentSourceSettings sources={torrentSources.data} sourcesError={torrentSources.error} canWrite={canWrite} onSourcesChanged={torrentSources.refresh} />
      <ConnectionsForm canWrite={canWrite} />
    </>
  )
}

function ConnectionsForm({ canWrite }: { canWrite: boolean }) {
  const { can } = useAuth()
  const canEditJellyfin = canWrite && can(accessPermissions.usersManage)
  const sources = useResource(sourcesSpec)
  const movie = useResource(movieSpec)
  const music = useResource(musicSpec)
  const ai = useResource(aiSpec)
  const subtitles = useResource(subtitleSpec)
  const doc = useSettingsDocument([sources, movie, music, ai, subtitles])
  const aiReady = Boolean(ai.saved?.model)

  return (
    <SettingsForm doc={doc} canWrite={canWrite}>
      <SettingsSection title="Usenet indexers" description="Searched together. When two list the same release, the higher one is used.">
        <Loaded resource={sources} rows={1}>
          {draft => <IndexerList items={draft.indexers} canWrite={canWrite} onChange={indexers => sources.set({ indexers })} />}
        </Loaded>
      </SettingsSection>

      <SettingsSection title="Usenet servers" description="Primary servers share downloads. A missing article is tried on every server, top to bottom.">
        <Loaded resource={sources} rows={1}>
          {draft => <ServerList items={draft.servers} canWrite={canWrite} onChange={servers => sources.set({ servers })} />}
        </Loaded>
      </SettingsSection>

      <SettingsSection title="Subtitle providers" description="Searched top to bottom for the subtitle languages each title wants.">
        <Loaded resource={subtitles} rows={1}>
          {(draft, saved) => <SubtitleProviderList items={draft.providers} types={saved.types} canWrite={canWrite} onChange={providers => subtitles.set({ providers })} />}
        </Loaded>
      </SettingsSection>

      {canWrite && <CloudConnection onChanged={movie.reload} />}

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
                <SecretField
                  id="metadata-key"
                  label="OMDb API key"
                  configured={saved.metadataKeyConfigured}
                  hint={saved.metadataKeyConfigured ? undefined : saved.metadataConfigured ? 'Leave blank to use a configured proxy or Cloud.' : undefined}
                  value={draft.metadataAPIKey}
                  onChange={metadataAPIKey => movie.set({ metadataAPIKey })}
                />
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
        title="TMDB"
        description="Explore and calendar release dates use TMDB. Add a personal key to connect directly, or use Constellarr Cloud or your own metadata proxy."
        aside={<ServiceStatus doc={doc} service="tmdb" resource={movie} fields={['tmdbAPIKey', 'clearTMDBKey']} configured={saved => saved.tmdbConfigured} run={testMovies} />}
      >
        <Loaded resource={movie}>
          {(draft, saved) => {
            const keySaved = saved.tmdbKeyConfigured && !draft.clearTMDBKey
            return (
              <>
                <div className="grid gap-4 sm:grid-cols-2">
                  <SecretField
                    id="tmdb-key"
                    label="Personal TMDB key (optional)"
                    configured={keySaved}
                    value={draft.tmdbAPIKey}
                    hint={keySaved ? undefined : draft.clearTMDBKey ? 'The saved key is removed when you save.' : 'Leave blank to use a configured proxy or Cloud.'}
                    onChange={tmdbAPIKey => movie.set({ tmdbAPIKey, clearTMDBKey: false })}
                  />
                  <Field
                    label="Release region"
                    htmlFor="movie-release-region"
                    hint="ISO 3166-1 country code (such as US, GB, or DE) for calendar release dates; falls back worldwide per type. Existing movies update on their next refresh."
                    error={doc.fieldError('movie-release-region')}
                  >
                    <Input
                      id="movie-release-region"
                      maxLength={2}
                      spellCheck={false}
                      autoCapitalize="characters"
                      placeholder="US"
                      className="max-w-28 font-mono uppercase"
                      value={draft.releaseRegion}
                      onChange={event => movie.set({ releaseRegion: event.target.value.toUpperCase() })}
                    />
                  </Field>
                </div>
                {keySaved && canWrite && (
                  <Button type="button" variant="link" size="sm" className="self-start" onClick={() => movie.set({ tmdbAPIKey: '', clearTMDBKey: true })}>
                    Remove the personal TMDB key
                  </Button>
                )}
                {!saved.tmdbConfigured && !draft.tmdbAPIKey && <Callout tone="warning">To use Explore, enable Cloud or configure a personal TMDB key or metadata proxy.</Callout>}
                <ServiceError doc={doc} service="tmdb" />
              </>
            )
          }}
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
        description={canWrite && !canEditJellyfin ? 'Only administrators with account management access can change the Jellyfin connection.' : undefined}
        aside={<ServiceStatus doc={doc} service="jellyfin" resource={movie} fields={['jellyfinURL', 'jellyfinAPIKey']} configured={saved => saved.jellyfinConfigured} optional run={testMovies} />}
      >
        <Loaded resource={movie}>
          {(draft, saved) => (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Server URL" htmlFor="jellyfin-url" hint="Jellyfin refreshes its library after each import and imports Jellyfin users automatically when saved.">
                  <Input id="jellyfin-url" type="url" spellCheck={false} disabled={!canEditJellyfin} value={draft.jellyfinURL} placeholder="http://jellyfin:8096" onChange={event => movie.set({ jellyfinURL: event.target.value })} />
                </Field>
                <SecretField id="jellyfin-key" label="Jellyfin API key" configured={saved.jellyfinConfigured} disabled={!canEditJellyfin} value={draft.jellyfinAPIKey} onChange={jellyfinAPIKey => movie.set({ jellyfinAPIKey })} />
                <Field label="Public URL" htmlFor="jellyfin-public-url" hint="Where people open Jellyfin in a browser. It enables Open in Jellyfin and Play in Jellyfin links, and the phone app needs it to play from Jellyfin; without it, Home’s Jellyfin cards for library titles still open their Constellarr page." className="sm:col-span-2">
                  <Input id="jellyfin-public-url" type="url" spellCheck={false} disabled={!canEditJellyfin} value={draft.jellyfinPublicURL} placeholder="https://jellyfin.example.com" onChange={event => movie.set({ jellyfinPublicURL: event.target.value })} />
                </Field>
              </div>
              {isPublicCleartextHTTP(draft.jellyfinURL) && (
                <Callout tone="warning" live>
                  The Jellyfin server URL uses unencrypted HTTP on a public address. Constellarr refuses to send passwords, tokens, or API keys over public plain HTTP — use HTTPS or a private network address.
                </Callout>
              )}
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

      <AIProviderSection doc={doc} ai={ai}>
        <Loaded resource={subtitles} rows={1}>
          {draft => (
            <div className="space-y-4">
              <Switch
                label="Allow subtitle translation"
                description={aiReady ? 'Translations you start wait for review before they are saved.' : 'Set up and save an AI provider first.'}
                checked={draft.translation}
                disabled={!aiReady && !draft.translation}
                onChange={translation => subtitles.set({ translation, autoTranslate: translation && draft.autoTranslate })}
              />
              <Switch
                label="Translate when nothing is found"
                description={
                  aiReady && draft.translation
                    ? 'After three unsuccessful searches, translate an existing subtitle and save it without review. Keep searching for a provider subtitle to replace it.'
                    : 'Needs an AI provider and Allow subtitle translation.'
                }
                checked={draft.autoTranslate}
                disabled={(!aiReady || !draft.translation) && !draft.autoTranslate}
                onChange={autoTranslate => subtitles.set({ autoTranslate })}
              />
              {draft.autoTranslate && (
                <Field label="Automatic translations per day" htmlFor="subtitle-auto-daily" hint="The limit resets at midnight UTC." error={doc.fieldError('subtitle-auto-daily')} className="sm:max-w-[calc(50%-0.5rem)]">
                  <NumberInput id="subtitle-auto-daily" min={1} max={1000} value={draft.autoDailyLimit} onChange={autoDailyLimit => subtitles.set({ autoDailyLimit })} />
                </Field>
              )}
            </div>
          )}
        </Loaded>
      </AIProviderSection>

      <p className="border-t border-border pt-5 pb-2 text-xs text-muted-foreground">Keys and passwords stay on your server and are never sent back to the browser.</p>
    </SettingsForm>
  )
}
