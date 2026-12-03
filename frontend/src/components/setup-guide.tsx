import { lazy, Suspense, useState, type ReactNode } from 'react'
import { ArrowLeftIcon, ArrowRightIcon, FolderOpenIcon, ImportIcon, MagnetIcon, RadioTowerIcon } from 'lucide-react'
import { BrandMark } from '@/components/brand-mark'
import { FolderPicker } from '@/components/folder-picker'
import { movieSpec, musicSpec, sourcesSpec, tvSpec, useResource } from '@/components/settings-resources'
import { IndexerList, ServerList } from '@/components/settings-sources'
import { TorrentSourceSettings } from '@/components/torrent-source-settings'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { PageHeader } from '@/components/ui/page'
import { useLoad } from '@/components/users-data'
import { errorMessage } from '@/lib/api'
import { getOnboarding, saveOnboarding } from '@/lib/onboarding'
import { freshSteps, type DownloadMethod, type FreshStep, type Onboarding, type SetupStep } from '@/lib/setup'
import { torrentsApi } from '@/lib/torrents-api'
import { cn } from 'cn'

const MigrationPage = lazy(() => import('@/components/migration-page').then(module => ({ default: module.MigrationPage })))

const titles: Record<FreshStep, string> = {
  methods: 'Choose download methods',
  torrent: 'Torrent indexers',
  indexer: 'Usenet indexers',
  server: 'Usenet servers',
  folders: 'Library folders',
  review: 'Review setup',
}

const descriptions: Record<FreshStep, string> = {
  methods: 'Select the methods you use. Constellarr downloads releases with its built-in clients.',
  torrent: 'Add a Torznab feed from your tracker, Prowlarr or Jackett. Test the connection to check that Constellarr can search it.',
  indexer: 'Add the Newznab API URL and key from your indexer account. Constellarr searches it for NZB releases.',
  server: 'Enter the NNTP host and credentials from your Usenet provider. Constellarr uses this server to download articles.',
  folders: 'Choose where completed media belongs. In Docker, use the paths mounted inside the Constellarr container.',
  review: 'Check your download sources and library folders before opening Home.',
}

function SetupFrame({ children }: { children: ReactNode }) {
  return (
    <main id="main-content" className="mx-auto flex min-h-svh w-full max-w-[54rem] flex-col px-5 pt-6 pb-12 sm:px-10 sm:pt-10">
      <div className="mb-9 flex items-center gap-2 border-b border-border pb-5 text-sm font-semibold sm:mb-14">
        <BrandMark className="size-6" />Constellarr
        <span className="ml-auto text-xs font-medium text-muted-foreground">Setup guide</span>
      </div>
      {children}
    </main>
  )
}

export function SetupRoute({ route, children }: { route: 'setup' | 'overview' | 'migration'; children: ReactNode }) {
  const { data, setData, error, retry } = useLoad(getOnboarding)
  if (error) return <SetupFrame><ErrorNote onRetry={retry}>{error}</ErrorNote></SetupFrame>
  if (!data) return <SetupFrame><SkeletonRows rows={3} label="Loading setup" /></SetupFrame>
  if (route === 'migration' && data.step !== 'migration') return children
  if (route === 'overview' && data.step === 'complete') return children
  if (data.step === 'migration') return <SetupFrame><Suspense fallback={<SkeletonRows rows={3} />}><MigrationPage onboarding /></Suspense></SetupFrame>
  return <SetupFrame><SetupGuide state={data} onSaved={setData} /></SetupFrame>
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

  return (
    <div className="max-w-2xl space-y-7">
      <PageHeader title="Set up Constellarr" description="Start a new library or bring your existing media apps across." />
      <div className="grid gap-3 sm:grid-cols-2">
        {[
          { id: 'methods' as const, label: 'Start fresh', text: 'Connect your download sources and choose folders for movies, TV and music.', icon: FolderOpenIcon },
          { id: 'migration' as const, label: 'Import from existing apps', text: 'Bring in libraries, download sources and settings from your current stack.', icon: ImportIcon },
        ].map(({ id, label, text, icon: Icon }) => (
          <button key={id} type="button" disabled={busy} aria-label={label} onClick={() => void save(id, state.methods)} className="group flex flex-col items-start rounded-xl border border-border bg-card p-5 text-left transition-colors hover:border-foreground/35 focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-60">
            <Icon aria-hidden="true" className="mb-4 size-5 text-muted-foreground" />
            <span className="flex w-full items-center justify-between gap-2 font-semibold">{label}<ArrowRightIcon aria-hidden="true" className="size-4 text-muted-foreground group-hover:text-foreground" /></span>
            <span className="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">{text}</span>
          </button>
        ))}
      </div>
      {error && <ErrorNote>{error}</ErrorNote>}
      {state.step === 'complete' ? <Button asChild size="sm" variant="ghost"><a href="#overview"><ArrowLeftIcon data-icon="inline-start" />Back to Home</a></Button> :
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => void save('complete')}>Set up later</Button>}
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
  const position = steps.indexOf(step)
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
    ...methods.includes('torrent') ? [{ step: 'torrent' as const, label: titles.torrent, detail: torrentSources.map(item => item.name).join(', ') }] : [],
    ...methods.includes('usenet') ? [
      { step: 'indexer' as const, label: titles.indexer, detail: indexers.map(item => item.name).join(', ') },
      { step: 'server' as const, label: titles.server, detail: servers.map(item => item.name).join(', ') },
    ] : [],
    ...folders.map(({ label, resource }) => ({ step: 'folders' as const, label, detail: resource.draft?.rootFolders[0]?.path ?? '' })),
  ]

  return (
    <div className="space-y-7">
      <div aria-label={`Step ${position + 1} of ${steps.length}`} className="space-y-2.5">
        <p className="figures text-xs text-muted-foreground">Step {position + 1} of {steps.length}</p>
        <div aria-hidden="true" className="flex gap-1">{steps.map((item, index) => <span key={item} className={cn('h-1 grow rounded-full', index <= position ? 'bg-primary' : 'bg-muted')} />)}</div>
      </div>
      <PageHeader title={titles[step]} description={descriptions[step]} />
      <fieldset disabled={pending} className="min-w-0 space-y-4">
        {step === 'methods' && (
          <div className="grid gap-3 sm:grid-cols-2">
            {([
              { method: 'torrent', label: 'Torrents', icon: MagnetIcon, detail: 'Find releases through a Torznab indexer and download them from peers.' },
              { method: 'usenet', label: 'Usenet (NZBs)', icon: RadioTowerIcon, detail: 'Find NZBs through a Newznab indexer and download articles from a news server.' },
            ] as const).map(({ method, label, icon: Icon, detail }) => (
              <label key={method} className={cn('flex cursor-pointer flex-col gap-2 rounded-xl border bg-card p-4', methods.includes(method) ? 'border-foreground/55' : 'border-border')}>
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
              <Button size="sm" variant="ghost" aria-label={`Edit ${label}`} onClick={() => void move(target, false)}>Edit</Button>
            </div>
          ))}</dl>
        )}
      </fieldset>
      {(saveError || error) && <ErrorNote>{saveError || error}</ErrorNote>}
      <footer className="flex items-center justify-between border-t border-border pt-5">
        <Button size="sm" variant="ghost" disabled={pending} onClick={() => void move(steps[position - 1] ?? '', false)}><ArrowLeftIcon data-icon="inline-start" />Back</Button>
        <Button size="sm" disabled={pending || !ready} busy={saving} onClick={() => void move(steps[position + 1] ?? 'complete', true)}>
          {step === 'review' ? 'Finish setup' : 'Continue'}<ArrowRightIcon data-icon="inline-end" />
        </Button>
      </footer>
    </div>
  )
}
