import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { BellRingIcon, FilmIcon, KeyRoundIcon, RefreshCwIcon } from 'lucide-react'
import { CardHeading, ChoiceSelect, ConfiguredBadge, ImportModeSelect, NamingTokens, RootFolders, SecretField, TestResult } from '@/components/settings-shared'
import { SaveBar } from '@/components/ui/save-bar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { moviesApi, type ConfigTest, type MovieConfig } from '@/lib/movies-api'

type Draft = MovieConfig & { metadataAPIKey: string; jellyfinAPIKey: string }

const availabilityOptions = [
  { value: 'announced', label: 'Announced' },
  { value: 'released', label: 'Released' },
]

const movieTokens = [
  { token: '{title}', label: 'Movie title' },
  { token: '{year}', label: 'Release year' },
  { token: '{imdbId}', label: 'IMDb ID' },
  { token: '{quality}', label: 'Release quality' },
  { token: '{original}', label: 'Original release name' },
  { token: '{part}', label: 'Part number for split files' },
]

function toDraft(config: MovieConfig): Draft {
  return { ...config, metadataAPIKey: '', jellyfinAPIKey: '' }
}

export function MovieConfiguration({ section }: { section: 'connections' | 'storage' }) {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.settingsWrite)
  const canRead = can(accessPermissions.settingsRead)
  const [saved, setSaved] = useState<MovieConfig | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<'save' | 'test' | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [tests, setTests] = useState<ConfigTest | null>(null)

  useEffect(() => {
    if (!canRead) return
    const controller = new AbortController()
    moviesApi
      .config(controller.signal)
      .then((config) => {
        setSaved(config)
        setDraft(toDraft(config))
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [canRead])

  const dirty = saved !== null && draft !== null && JSON.stringify(draft) !== JSON.stringify(toDraft(saved))
  const rootsValid = draft === null || draft.rootFolders.every((root) => root.path.trim().length > 0)

  function change(next: Draft) {
    setDraft(next)
    setError('')
    setNotice('')
    setTests(null)
  }

  async function save(event: FormEvent) {
    event.preventDefault()
    event.stopPropagation()
    if (!draft || !canWrite) return
    setBusy('save')
    setError('')
    setNotice('')
    try {
      const payload: MovieConfig = {
        ...draft,
        metadataAPIKey: draft.metadataAPIKey.trim() || undefined,
        jellyfinAPIKey: draft.jellyfinAPIKey.trim() || undefined,
      }
      const config = await moviesApi.saveConfig(payload)
      setSaved(config)
      setDraft(toDraft(config))
      setTests(null)
      setNotice('Movie settings saved.')
      window.dispatchEvent(new Event('movies-changed'))
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  async function test() {
    setBusy('test')
    setTests(null)
    setError('')
    setNotice('')
    try {
      setTests(await moviesApi.testConfig())
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  if (!canRead) return null

  if (loading) return <Skeleton aria-busy="true" className="h-72 rounded-xl" />

  if (!saved || !draft) return <ErrorNote onRetry={() => window.location.reload()}>{error || 'Could not load movie settings.'}</ErrorNote>

  const status = error
    ? <span className="text-destructive">{error}</span>
    : notice
      ? <span className="text-success">{notice}</span>
      : dirty && !rootsValid
        ? 'Enter a path for each root folder.'
        : undefined

  return (
    <form onSubmit={save} className="space-y-4">
      {section === 'connections' && (
        <div className="space-y-6">
          <Card>
            <CardHeading
              icon={KeyRoundIcon}
              title="Movie & TV metadata · OMDb"
              description="Ratings, posters, and details for your movie and TV catalogs. Without a provider you can still add titles by entering details manually."
              action={<ConfiguredBadge configured={saved.metadataConfigured} />}
            />
            <CardContent className="gap-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="API URL" htmlFor="metadata-url" hint="OMDb-compatible endpoint used over HTTPS.">
                  <Input
                    id="metadata-url"
                    type="url"
                    value={draft.metadataURL}
                    placeholder="https://www.omdbapi.com"
                    onChange={(event) => change({ ...draft, metadataURL: event.target.value })}
                  />
                </Field>
                <SecretField
                  id="metadata-key"
                  label="API key"
                  configured={saved.metadataConfigured}
                  value={draft.metadataAPIKey}
                  onChange={(metadataAPIKey) => change({ ...draft, metadataAPIKey })}
                />
              </div>
              <TestResult result={tests?.metadata} />
            </CardContent>
          </Card>

          <Card>
            <CardHeading
              icon={BellRingIcon}
              title="Jellyfin & notifications"
              description="Optional library refresh after imports, and webhook delivery for imports and failures."
              action={<ConfiguredBadge configured={saved.jellyfinConfigured} optional />}
            />
            <CardContent className="gap-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Jellyfin URL" htmlFor="jellyfin-url" hint="Constellarr asks Jellyfin to refresh the media library after an import.">
                  <Input
                    id="jellyfin-url"
                    type="url"
                    value={draft.jellyfinURL}
                    placeholder="http://jellyfin:8096"
                    onChange={(event) => change({ ...draft, jellyfinURL: event.target.value })}
                  />
                </Field>
                <SecretField
                  id="jellyfin-key"
                  label="Jellyfin API key"
                  configured={saved.jellyfinConfigured}
                  value={draft.jellyfinAPIKey}
                  onChange={(jellyfinAPIKey) => change({ ...draft, jellyfinAPIKey })}
                />
              </div>
              <TestResult result={tests?.jellyfin} />
              <Disclosure title="Webhook notifications" description="Post a message to your own endpoint after imports and failures.">
                <Field label="Webhook URL" htmlFor="webhook-url" hint="Optional. Leave blank to turn webhook notifications off.">
                  <Input
                    id="webhook-url"
                    type="url"
                    value={draft.webhookURL}
                    placeholder="https://example.com/hooks/constellarr"
                    onChange={(event) => change({ ...draft, webhookURL: event.target.value })}
                  />
                </Field>
              </Disclosure>
            </CardContent>
          </Card>
        </div>
      )}

      {section === 'storage' && (
        <Card>
          <CardHeading
            icon={FilmIcon}
            tone="movies"
            title="Movies"
            description="Where imported movies are organized on your server, how they are named, and when they are searched."
            action={<Badge variant="neutral">{draft.rootFolders.length} {draft.rootFolders.length === 1 ? 'folder' : 'folders'}</Badge>}
          />
          <CardContent className="gap-5">
            <FieldGroup title="Root folders" description="Add the folder that holds your movies. New folders are registered when you save; existing files are never moved by saving settings.">
              <RootFolders
                label="Root folder"
                folders={draft.rootFolders}
                placeholder="/media/movies"
                empty="No root folders yet. Add the folder that holds your movies."
                addLabel="Add root folder"
                onChange={(rootFolders) => change({ ...draft, rootFolders })}
              />
            </FieldGroup>

            <FieldGroup title="Naming and import" description="How imported movies are named and placed. Changes apply to future imports.">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Folder naming template" htmlFor="folder-template" hint="Example: {title} ({year}).">
                  <Input id="folder-template" value={draft.folderTemplate} className="font-mono text-xs" onChange={(event) => change({ ...draft, folderTemplate: event.target.value })} />
                </Field>
                <Field label="File naming template" htmlFor="file-template" hint="Example: {title} ({year}) {quality}.">
                  <Input id="file-template" value={draft.fileTemplate} className="font-mono text-xs" onChange={(event) => change({ ...draft, fileTemplate: event.target.value })} />
                </Field>
                <Field label="Import mode" htmlFor="import-mode" hint="Hardlink keeps seeding data usable; move relocates the file.">
                  <ImportModeSelect id="import-mode" value={draft.importMode} onChange={(importMode) => change({ ...draft, importMode })} />
                </Field>
                <Switch
                  id="write-nfo"
                  label="Write NFO sidecars"
                  description="Save movie details next to the file for other media tools."
                  className="sm:mt-6"
                  checked={draft.writeNFO}
                  onChange={(writeNFO) => change({ ...draft, writeNFO })}
                />
              </div>
              <NamingTokens tokens={movieTokens} />
            </FieldGroup>

            <FieldGroup title="Automation" description="Monitored movies without a file are searched automatically, and the best allowed release is downloaded. Turn monitoring off in a movie's details to stop this.">
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label="RSS check interval (minutes)" htmlFor="poll-minutes" hint="How often indexer feeds are checked for monitored movies.">
                  <Input id="poll-minutes" type="number" min="1" value={draft.pollMinutes} onChange={(event) => change({ ...draft, pollMinutes: Number(event.target.value) || 0 })} />
                </Field>
                <Field label="Missing search interval (hours)" htmlFor="search-hours" hint="How often monitored movies without a file are searched.">
                  <Input id="search-hours" type="number" min="1" value={draft.searchHours} onChange={(event) => change({ ...draft, searchHours: Number(event.target.value) || 0 })} />
                </Field>
                <Field label="Minimum availability" htmlFor="minimum-availability" hint="Do not search until the movie reaches this stage. Release dates come from the metadata provider.">
                  <ChoiceSelect id="minimum-availability" value={draft.minimumAvailability} options={availabilityOptions} onChange={(minimumAvailability) => change({ ...draft, minimumAvailability })} />
                </Field>
              </div>
              <Switch
                id="retry-failed"
                label="Retry failed downloads"
                description="Failed releases are blocked, and alternate releases are tried on the next search."
                checked={draft.retryFailed}
                onChange={(retryFailed) => change({ ...draft, retryFailed })}
              />
            </FieldGroup>
          </CardContent>
        </Card>
      )}

      {canWrite ? (
        <SaveBar
          dirty={dirty}
          saving={busy === 'save'}
          disabled={!rootsValid}
          status={status}
          saveLabel={section === 'storage' ? 'Save movie settings' : 'Save changes'}
          onDiscard={() => {
            setDraft(toDraft(saved))
            setError('')
            setNotice('')
            setTests(null)
          }}
          extra={
            section === 'connections' && (
              <Button type="button" variant="outline" size="sm" disabled={busy !== null || dirty} title={dirty ? 'Save or discard changes before testing.' : undefined} onClick={() => void test()}>
                {busy === 'test' ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
                Test<span className="max-sm:hidden"> connections</span>
              </Button>
            )
          }
        />
      ) : (
        <Callout tone="info">Your role can view movie settings but not change them.</Callout>
      )}
    </form>
  )
}
