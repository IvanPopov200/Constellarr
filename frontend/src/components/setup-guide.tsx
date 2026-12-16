import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from 'react'
import { ArrowLeftIcon, ArrowRightIcon, FolderOpenIcon, ImportIcon, MagnetIcon, RadioTowerIcon } from 'lucide-react'
import { CloudSetup } from '@/components/cloud'
import { FolderPicker } from '@/components/folder-picker'
import { SetupContext, SetupFrame, SetupHeading, SetupRail, SetupWorkspace, type SetupStop } from '@/components/setup-layout'
import { movieSpec, musicSpec, sourcesSpec, tvSpec, useResource } from '@/components/settings-resources'
import { IndexerList, ServerList } from '@/components/settings-sources'
import { TorrentSourceSettings } from '@/components/torrent-source-settings'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { toast } from '@/components/ui/toast'
import { useLoad } from '@/components/users-data'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { getOnboarding, saveOnboarding } from '@/lib/onboarding'
import { freshSteps, type DownloadMethod, type FreshStep, type Onboarding, type SetupStep } from '@/lib/setup'
import { torrentsApi } from '@/lib/torrents-api'
import { cn } from 'cn'

const MigrationPage = lazy(() => import('@/components/migration-page').then(module => ({ default: module.MigrationPage })))

const titles: Record<FreshStep, string> = {
  methods: 'Download methods',
  torrent: 'Torrent indexers',
  indexer: 'Usenet indexers',
  server: 'Usenet servers',
  folders: 'Library folders',
  review: 'Review setup',
}

const descriptions: Record<FreshStep, string> = {
  methods: 'Choose how Constellarr gets releases. Select one or both; you can change this later in Settings.',
  torrent: 'Add a public indexer, sign in to a private tracker, or connect a custom Torznab feed.',
  indexer: 'Add the Newznab address and API key from your indexer account so Constellarr can find NZBs.',
  server: 'Add the NNTP server from your Usenet provider. Constellarr downloads articles from it directly.',
  folders: 'Choose where completed movies, TV and music belong. Constellarr organizes accepted downloads into these folders.',
  review: 'Check your sources and folders. Everything stays editable in Settings once the guide is done.',
}

const needs: Partial<Record<FreshStep, ReactNode>> = {
  torrent: 'Public indexers need no account. Private trackers ask for the credentials you sign in with. Custom Torznab feeds take a feed URL and API key.',
  indexer: 'From your indexer account: the Newznab API URL and API key. Add the row; testing it before continuing is recommended, not required.',
  server: 'From your Usenet provider: host, port, username, password and your plan’s connection limit. TLS uses port 563.',
  folders: 'Use paths as the Constellarr server or container sees them, such as /data/movies in Docker. Keep downloads and libraries on one mount so imports hard-link instead of copying.',
}

const gaps: Record<FreshStep, string> = {
  methods: 'Choose at least one download method to continue.',
  torrent: 'Add or enable a torrent indexer to continue.',
  indexer: 'Add an indexer with its API key to continue.',
  server: 'Add a news server with its host and password to continue.',
  folders: 'Set each library folder to an absolute path to continue.',
  review: '',
}

const reviewGaps: Partial<Record<FreshStep, string>> = {
  torrent: 'Add or enable a torrent indexer. Use Edit above, then continue.',
  indexer: 'Add an indexer with its API key. Use Edit above, then continue.',
  server: 'Add a news server with its host and password. Use Edit above, then continue.',
  folders: 'Set each library folder to an absolute path. Use Edit above, then continue.',
}

export function SetupRoute({ route, children }: { route: 'setup' | 'overview' | 'migration'; children: ReactNode }) {
  const { can } = useAuth()
  const { data, setData, error, retry } = useLoad(getOnboarding)
  if (error) return <SetupFrame><ErrorNote onRetry={retry}>{error}</ErrorNote></SetupFrame>
  if (!data) return <SetupFrame><SkeletonRows rows={3} label="Loading setup" /></SetupFrame>
  if (route === 'migration' && data.step !== 'migration') return children
  if (route === 'overview' && data.step === 'complete') return children
  if (data.step === 'migration') return <SetupFrame><Suspense fallback={<SkeletonRows rows={3} />}><MigrationPage onboarding /></Suspense></SetupFrame>
  const guide = <SetupGuide state={data} onSaved={setData} />
  return <SetupFrame>{data.step === '' && can('settings.write') ? <CloudSetup>{guide}</CloudSetup> : guide}</SetupFrame>
}

type SaveStep = (step: SetupStep, methods?: DownloadMethod[]) => Promise<void>

function SetupGuide({ state, onSaved }: { state: Onboarding; onSaved: (state: Onboarding) => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const save: SaveStep = async (step, methods = state.methods) => {
    setBusy(true)
    setError('')
    const selectingMethods = step === 'methods' && state.step === 'methods'
    if (selectingMethods) onSaved({ step, methods })
    try {
      const updated = await saveOnboarding(step, methods)
      onSaved(updated)
      // Only the fresh Review finish saves sources and folders; "Set up later" reaches complete without them.
      if (step === 'complete' && state.step === 'review') toast('Setup complete. Your sources and folders are saved.', { tone: 'success' })
      const hash = step === 'complete' ? '#overview' : step === 'migration' ? '#migration' : '#setup'
      if (window.location.hash !== hash) window.location.assign(hash)
    } catch (cause) {
      if (selectingMethods) onSaved(state)
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  if (state.step !== '' && state.step !== 'complete' && state.step !== 'migration') {
    return <FreshSetup step={state.step} methods={state.methods} save={save} busy={busy} error={error} />
  }

  return <Welcome complete={state.step === 'complete'} methods={state.methods} busy={busy} error={error} save={save} />
}

function Welcome({ complete, methods, busy, error, save }: { complete: boolean; methods: DownloadMethod[]; busy: boolean; error: string; save: SaveStep }) {
  const choices = [
    {
      id: 'methods' as SetupStep,
      label: 'Start fresh',
      icon: FolderOpenIcon,
      text: 'Choose torrent, Usenet or both, connect a source, and set the folders for movies, TV and music.',
      affected: 'fresh-detail',
    },
    {
      id: 'migration' as SetupStep,
      label: 'Import from existing apps',
      icon: ImportIcon,
      text: 'Bring libraries and settings across from Radarr, Sonarr, Lidarr, Prowlarr, Bazarr, SABnzbd, NZBGet or Transmission.',
      affected: 'import-detail',
    },
  ] as const
  return (
    <div className="grid min-w-0 gap-10 lg:grid-cols-[minmax(0,1fr)_15rem] lg:gap-16">
      <div className="min-w-0">
        <SetupHeading
          title={complete ? 'Setup guide' : 'Welcome to Constellarr'}
          description={complete
            ? 'Run the guide again or bring in another app. Your library, files and saved settings stay unchanged.'
            : 'Constellarr finds, downloads and organizes your media. Pick how to begin; downloads run inside Constellarr, with no separate client to install.'}
        />
        <div className="mt-7 grid gap-3 sm:grid-cols-2">
          {choices.map(({ id, label, icon: Icon, text, affected }) => (
            <button
              key={id}
              type="button"
              disabled={busy}
              aria-describedby={affected}
              onClick={() => void save(id, methods)}
              className="group flex flex-col items-start rounded-xl border border-border bg-card p-5 text-left transition-colors duration-150 outline-none hover:border-foreground/35 focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50"
            >
              <Icon aria-hidden="true" className="mb-4 size-5 text-muted-foreground" />
              <span className="flex w-full items-center justify-between gap-2 font-semibold">{label}<ArrowRightIcon aria-hidden="true" className="size-4 text-muted-foreground transition-colors group-hover:text-foreground" /></span>
              <span id={affected} className="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">{text}</span>
            </button>
          ))}
        </div>
        {error && <ErrorNote className="mt-5">{error}</ErrorNote>}
        <footer className="mt-8 flex flex-wrap items-center gap-x-4 gap-y-3 border-t border-border pt-5">
          {complete ? (
            <Button asChild size="sm" variant="ghost" className="h-11 sm:h-8"><a href="#overview"><ArrowLeftIcon data-icon="inline-start" />Back to Home</a></Button>
          ) : (
            <>
              <Button size="sm" variant="ghost" className="h-11 sm:h-8" disabled={busy} onClick={() => void save('complete')}>Set up later</Button>
              <p className="text-xs leading-relaxed text-faint-foreground">You can reopen this guide from Home at any time.</p>
            </>
          )}
        </footer>
      </div>
      <aside className="min-w-0 space-y-6 border-t border-border pt-6 lg:border-t-0 lg:border-l lg:pt-1 lg:pl-8" aria-label="What setup covers">
        <div>
          <h2 className="text-[13px] font-semibold">What setup covers</h2>
          <ol className="mt-3 space-y-2.5">
            {[
              ['Download sources', 'Torrent, Usenet, or both'],
              ['Library folders', 'Where finished media is organized'],
              ['Review', 'Check sources and folders'],
            ].map(([label, detail], index) => (
              <li key={label} className="flex gap-2.5 text-[13px] leading-relaxed">
                <span className="figures mt-px w-3 shrink-0 text-faint-foreground">{index + 1}</span>
                <span className="min-w-0"><span className="block font-medium">{label}</span><span className="block text-muted-foreground">{detail}</span></span>
              </li>
            ))}
          </ol>
        </div>
        <div>
          <h2 className="text-[13px] font-semibold">Before you begin</h2>
          <p className="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">An import only reads your current apps and leaves existing files exactly where they are. Keep the old apps installed until Constellarr has run cleanly for a while.</p>
        </div>
      </aside>
    </div>
  )
}

function FreshSetup({ step, methods, save, busy, error }: { step: FreshStep; methods: DownloadMethod[]; save: SaveStep; busy: boolean; error: string }) {
  const usenet = useResource(sourcesSpec)
  const torrents = useLoad(torrentsApi.listSources)
  const movie = useResource(movieSpec)
  const tv = useResource(tvSpec)
  const music = useResource(musicSpec)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')
  const pending = busy || saving
  const steps = freshSteps(methods)
  const position = Math.max(0, steps.indexOf(step))
  const headingRef = useRef<HTMLHeadingElement>(null)
  const torrentSources = (torrents.data ?? []).filter(source => source.enabled)
  const indexers = (usenet.draft?.indexers ?? []).filter(source => source.enabled && (source.apiKeyConfigured || source.apiKey.trim()))
  const servers = (usenet.draft?.servers ?? []).filter(source => source.enabled && source.host.trim() && (!source.username || source.passwordConfigured || source.password))
  const folders = [
    { id: 'setup-movies-folder', label: 'Movies folder', resource: movie },
    { id: 'setup-tv-folder', label: 'TV folder', resource: tv },
    { id: 'setup-music-folder', label: 'Music folder', resource: music },
  ]
  const validFolders = folders.every(({ resource }) => resource.draft?.rootFolders[0]?.path.trim().startsWith('/'))
  const configured: Record<FreshStep, boolean> = {
    methods: methods.length > 0,
    torrent: torrentSources.length > 0,
    indexer: indexers.length > 0,
    server: servers.length > 0,
    folders: validFolders,
    review: true,
  }
  const missing = steps.find(item => !configured[item])
  const ready = step === 'review' ? !missing : configured[step]
  const loading = step === 'torrent' ? torrents.data === null && !torrents.error
    : step === 'indexer' || step === 'server' ? !usenet.draft && !usenet.error
      : step === 'folders' ? folders.some(({ resource }) => !resource.draft && !resource.error)
        : false
  const move = async (target: SetupStep, commit: boolean) => {
    setSaving(true)
    setSaveError('')
    try {
      if (commit && step === 'indexer') await usenet.commit(['indexers'])
      if (commit && step === 'server') await usenet.commit(['servers'])
      if (commit && step === 'folders') {
        for (const { resource } of folders) await resource.commit(['rootFolders'])
      }
      await save(target)
    } catch (cause) {
      setSaveError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }
  const summary: { step: FreshStep; label: string; detail: string }[] = [
    { step: 'methods', label: 'Download methods', detail: methods.map(method => method === 'torrent' ? 'Torrents' : 'Usenet').join(' and ') },
    ...methods.includes('torrent') ? [{ step: 'torrent' as const, label: 'Torrent indexers', detail: torrentSources.map(item => item.name).join(', ') }] : [],
    ...methods.includes('usenet') ? [
      { step: 'indexer' as const, label: 'Usenet indexers', detail: indexers.map(item => item.name).join(', ') },
      { step: 'server' as const, label: 'Usenet servers', detail: servers.map(item => item.name).join(', ') },
    ] : [],
    ...folders.map(({ label, resource }) => ({ step: 'folders' as const, label, detail: resource.draft?.rootFolders[0]?.path ?? '' })),
  ]
  const stops: SetupStop[] = steps.map((item, index) => ({
    key: item,
    label: titles[item],
    state: index < position ? 'done' : index === position ? 'current' : 'upcoming',
    onSelect: index < position && !pending ? () => void move(item, false) : undefined,
  }))

  // Each step and a fresh arrival start at its heading, so keyboard and screen reader users are told where they are.
  useEffect(() => {
    headingRef.current?.focus({ preventScroll: true })
    window.scrollTo({ top: 0 })
  }, [step])

  return (
    <SetupWorkspace rail={<SetupRail stops={stops} heading="Setup guide" note="Your progress is saved after each step. You can leave and come back." />}>
      <div className="space-y-7">
        <SetupHeading title={titles[step]} description={descriptions[step]} headingRef={headingRef} />
        {needs[step] && <SetupContext title="What you need">{needs[step]}</SetupContext>}
        <fieldset disabled={pending} className="min-w-0 space-y-4">
          {step === 'methods' && (
            <div className="grid gap-3 sm:grid-cols-2">
              {([
                { method: 'torrent', label: 'Torrents', icon: MagnetIcon, detail: 'Search torrent indexers and download from peers. No separate torrent client.' },
                { method: 'usenet', label: 'Usenet (NZBs)', icon: RadioTowerIcon, detail: 'Find NZBs through an indexer and download articles from your provider. No separate downloader.' },
              ] as const).map(({ method, label, icon: Icon, detail }) => (
                <label key={method} className={cn('flex cursor-pointer flex-col gap-2 rounded-xl border bg-card p-4 transition-colors duration-150', methods.includes(method) ? 'border-foreground/55' : 'border-border hover:border-foreground/25')}>
                  <span className="flex items-center gap-2 font-medium"><Icon aria-hidden="true" className="size-4" />{label}
                    <CheckboxInput aria-label={label} className="ml-auto" checked={methods.includes(method)} onChange={event => void save('methods', event.target.checked ? [...methods, method] : methods.filter(item => item !== method))} />
                  </span>
                  <span className="text-[13px] leading-relaxed text-muted-foreground">{detail}</span>
                </label>
              ))}
            </div>
          )}
          {step === 'torrent' && <TorrentSourceSettings guided canWrite sources={torrents.data} sourcesError={torrents.error} onSourcesChanged={torrents.retry} />}
          {(step === 'indexer' || step === 'server') && (usenet.error ? <ErrorNote onRetry={usenet.reload}>{usenet.error}</ErrorNote> : !usenet.draft ? <SkeletonRows rows={2} /> : step === 'indexer' ? (
            <IndexerList canWrite items={usenet.draft.indexers} onChange={indexers => usenet.set({ indexers })} />
          ) : (
            <ServerList canWrite items={usenet.draft.servers} onChange={servers => usenet.set({ servers })} />
          ))}
          {step === 'folders' && folders.map(({ id, label, resource }) => (
            <div key={label}>
              {resource.error ? <ErrorNote onRetry={resource.reload}>{resource.error}</ErrorNote> : !resource.draft ? <SkeletonRows rows={1} /> :
                <Field label={label} htmlFor={id}><FolderPicker id={id} label={label} value={resource.draft.rootFolders[0]?.path ?? ''} disabled={pending} onChange={path => {
                  const roots = resource.draft?.rootFolders ?? []
                  resource.set({ rootFolders: [{ id: roots[0]?.id ?? '', path }, ...roots.slice(1)] })
                }} /></Field>}
            </div>
          ))}
          {step === 'review' && (
            <dl className="divide-y divide-border border-y border-border">{summary.map(({ step: target, label, detail }) => (
              <div key={label} className="flex items-center justify-between gap-4 py-3">
                <div className="min-w-0"><dt className="text-sm font-medium">{label}</dt><dd className="mt-1 break-all text-[13px] text-muted-foreground">{detail || 'Nothing configured'}</dd></div>
                <Button size="sm" variant="ghost" aria-label={`Edit ${label}`} disabled={pending} onClick={() => void move(target, false)}>Edit</Button>
              </div>
            ))}</dl>
          )}
        </fieldset>
        {(saveError || error) && <ErrorNote>{saveError || error}</ErrorNote>}
        <footer className="border-t border-border pt-5">
          {!ready && !loading && <p className="mb-3 text-[13px] leading-relaxed text-signal">{step === 'review' && missing ? reviewGaps[missing] ?? gaps[missing] : gaps[step]}</p>}
          <div className="flex items-center justify-between gap-2">
            <Button size="sm" variant="ghost" className="h-11 sm:h-8" disabled={pending} onClick={() => void move(steps[position - 1] ?? '', false)}><ArrowLeftIcon data-icon="inline-start" />Back</Button>
            <Button size="sm" className="h-11 sm:h-8" disabled={pending || !ready} busy={saving} onClick={() => void move(steps[position + 1] ?? 'complete', true)}>
              {step === 'review' ? 'Finish setup' : 'Continue'}<ArrowRightIcon data-icon="inline-end" />
            </Button>
          </div>
        </footer>
      </div>
    </SetupWorkspace>
  )
}
