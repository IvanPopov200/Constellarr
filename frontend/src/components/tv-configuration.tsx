import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { TvIcon } from 'lucide-react'
import { CardHeading, ImportModeSelect, NamingTokens, RootFolders } from '@/components/settings-shared'
import { SaveBar } from '@/components/ui/save-bar'
import { templateTokens } from '@/components/tv-shared'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { Callout, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { tvApi, type TvConfig } from '@/lib/tv-api'

export function TVConfiguration() {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.settingsWrite)
  const canRead = can(accessPermissions.settingsRead)
  const [saved, setSaved] = useState<TvConfig | null>(null)
  const [draft, setDraft] = useState<TvConfig | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [reloadKey, setReloadKey] = useState(0)

  useEffect(() => {
    if (!canRead) return
    const controller = new AbortController()
    tvApi
      .config(controller.signal)
      .then((config) => {
        if (controller.signal.aborted) return
        setSaved(config)
        setDraft(config)
        setError('')
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [canRead, reloadKey])

  const dirty = saved !== null && draft !== null && JSON.stringify(draft) !== JSON.stringify(saved)
  const rootsValid = draft === null || draft.rootFolders.every((root) => root.path.trim().length > 0)
  // A cleared interval stays empty (null) while typing instead of snapping to 0, and blocks saving.
  const intervalsValid = draft === null || (draft.pollMinutes >= 1 && draft.searchHours >= 1)

  function change(next: TvConfig) {
    setDraft(next)
    setError('')
    setNotice('')
  }

  async function save(event: FormEvent) {
    event.preventDefault()
    event.stopPropagation()
    if (!draft || !canWrite) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const config = await tvApi.saveConfig(draft)
      setSaved(config)
      setDraft(config)
      setNotice('TV settings saved. New imports and automation use this configuration.')
      window.dispatchEvent(new Event('tv-changed'))
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  if (!canRead) return null

  if (loading && !draft) return <Skeleton aria-busy="true" className="h-72 rounded-xl" />

  if (!saved || !draft) {
    return (
      <ErrorNote
        onRetry={() => {
          setLoading(true)
          setReloadKey((current) => current + 1)
        }}
      >
        {error || 'Could not load TV settings.'}
      </ErrorNote>
    )
  }

  const status = error
    ? <span className="text-destructive">{error}</span>
    : notice
      ? <span className="text-success">{notice}</span>
      : dirty && !rootsValid
        ? 'Enter a path for each root folder.'
        : dirty && !intervalsValid
          ? 'Enter both automation intervals.'
          : undefined

  return (
    <form onSubmit={save} className="space-y-4">
      <Card>
        <CardHeading
          icon={TvIcon}
          tone="tv"
          title="TV"
          description="Where imported series and episodes are organized on your server, how they are named, and when they are searched."
          action={<Badge variant="neutral">{draft.rootFolders.length} {draft.rootFolders.length === 1 ? 'folder' : 'folders'}</Badge>}
        />
        <CardContent className="gap-5">
          <FieldGroup title="Root folders" description="Removing a folder only unregisters it here. New folders are registered when you save; files on disk are never moved or deleted by saving settings.">
            <RootFolders
              label="TV root folder"
              folders={draft.rootFolders}
              placeholder="/media/tv"
              empty="No TV root folders yet. Add the folder that holds your shows."
              addLabel="Add TV root folder"
              onChange={(rootFolders) => change({ ...draft, rootFolders })}
            />
          </FieldGroup>

          <FieldGroup title="Naming and import" description="Imports keep the source extension. Changes apply to future imports.">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Series folder template" htmlFor="tv-folder-template" hint="Relative path. Include at least one token.">
                <Input id="tv-folder-template" value={draft.folderTemplate} placeholder="{title} ({year})" className="font-mono text-xs" onChange={(event) => change({ ...draft, folderTemplate: event.target.value })} />
              </Field>
              <Field label="Episode file template" htmlFor="tv-file-template" hint="Include {episodeCode}, {episode}, or {original} so episodes never collide inside the season folder.">
                <Input id="tv-file-template" value={draft.fileTemplate} placeholder="{title} - S{season}E{episode} - {episodeCode}" className="font-mono text-xs" onChange={(event) => change({ ...draft, fileTemplate: event.target.value })} />
              </Field>
              <Field label="Import mode" htmlFor="tv-import-mode" hint="Hardlink keeps seeding data usable; move relocates the file.">
                <ImportModeSelect id="tv-import-mode" value={draft.importMode} onChange={(importMode) => change({ ...draft, importMode })} />
              </Field>
              <Switch
                id="tv-write-nfo"
                label="Write NFO sidecars"
                description="Save series and episode details next to the files for other media tools."
                className="sm:mt-6"
                checked={draft.writeNFO}
                onChange={(writeNFO) => change({ ...draft, writeNFO })}
              />
            </div>
            <NamingTokens tokens={templateTokens} />
          </FieldGroup>

          <FieldGroup title="Automation" description="Automatic downloads are set per series. Series added with them off are never searched here; choose a release from the series details or turn them on there.">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Check indexer feeds every (minutes)" htmlFor="tv-poll-minutes" hint="How often indexer feeds are checked for wanted episodes.">
                <NumberInput id="tv-poll-minutes" min={1} value={draft.pollMinutes} onChange={(pollMinutes) => change({ ...draft, pollMinutes: pollMinutes as number })} />
              </Field>
              <Field label="Search missing episodes every (hours)" htmlFor="tv-search-hours" hint="How often missing monitored episodes are searched automatically.">
                <NumberInput id="tv-search-hours" min={1} value={draft.searchHours} onChange={(searchHours) => change({ ...draft, searchHours: searchHours as number })} />
              </Field>
            </div>
            <Switch
              id="tv-retry-failed"
              label="Retry failed downloads"
              description="Failed releases are blocked, and alternate releases are tried on the next search."
              checked={draft.retryFailed}
              onChange={(retryFailed) => change({ ...draft, retryFailed })}
            />
          </FieldGroup>
        </CardContent>
      </Card>

      <p className="px-1 text-xs leading-relaxed text-muted-foreground">
        Metadata, indexer, Usenet, and Jellyfin connections are shared with movies and are configured under Connections. Quality profiles are shared and edited under TV or Movies → Profiles.
      </p>

      {canWrite ? (
        <SaveBar
          dirty={dirty}
          saving={busy}
          disabled={!rootsValid || !intervalsValid}
          status={status}
          saveLabel="Save TV settings"
          onDiscard={() => {
            setDraft(saved)
            setError('')
            setNotice('')
          }}
        />
      ) : (
        <Callout tone="info">Your role can view TV settings but not change them.</Callout>
      )}
    </form>
  )
}
