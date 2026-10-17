import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { ArrowRightIcon, ChevronLeftIcon, ChevronRightIcon, CircleAlertIcon, CheckIcon, PlayIcon, RotateCcwIcon } from 'lucide-react'
import { StepMarker } from '@/components/settings-shared'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Callout, ErrorNote, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Select } from '@/components/ui/select'
import { errorMessage, request } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { moviesApi, type MovieProfile } from '@/lib/movies-api'
import {
  migrationApi,
  migrationAppCredentials,
  migrationAppLabels,
  migrationApps,
  type ConnectionTestResult,
  type ItemTotals,
  type MigrationApp,
  type MigrationApplyInput,
  type MigrationConnection,
  type MigrationPlan,
  type PlanItem,
} from '@/lib/migration-api'
import { routeIcons } from '@/lib/route-icons'

type Draft = { enabled: boolean; url: string; apiKey: string; username: string; password: string }
type Options = Pick<
  MigrationApplyInput,
  'movies' | 'tv' | 'music' | 'files' | 'naming' | 'providers' | 'subtitles' | 'torrents' | 'torrentJobs' | 'createProfiles' | 'retryFailed'
>

const emptyDraft: Draft = { enabled: false, url: '', apiKey: '', username: '', password: '' }

const stepLabels = ['Connect sources', 'Review mappings', 'Apply', 'Progress']

const importOptions = [
  ['movies', 'Movie catalog'],
  ['tv', 'TV catalog'],
  ['music', 'Music catalog'],
  ['files', 'Existing local files'],
  ['naming', 'Naming settings'],
  ['providers', 'Indexer and news server settings'],
  ['subtitles', 'Subtitle settings'],
  ['torrents', 'Torrent settings and indexers'],
  ['torrentJobs', 'Transmission torrents'],
  ['createProfiles', 'Create quality profiles from sources'],
  ['retryFailed', 'Retry previously failed items'],
] as const

function draftConnections(drafts: Record<MigrationApp, Draft>): MigrationConnection[] {
  return migrationApps
    .filter(app => drafts[app].enabled && drafts[app].url.trim() !== '')
    .map(app => ({
      app,
      url: drafts[app].url.trim(),
      ...(migrationAppCredentials[app].apiKey ? { apiKey: drafts[app].apiKey } : {}),
      ...(migrationAppCredentials[app].login
        ? { username: drafts[app].username, password: drafts[app].password }
        : {}),
    }))
}

// Source paths are mapping keys; the kind prefix only exists in local UI state.
function pathMapping(paths: Record<string, string>, kind: 'movies' | 'tv' | 'music' | 'torrent') {
  return Object.fromEntries(
    Object.entries(paths)
      .filter(([key]) => key.startsWith(`${kind}|`))
      .map(([key, value]) => [key.slice(kind.length + 1), value]),
  )
}

function mediaLabel(media: 'movies' | 'tv' | 'music') {
  if (media === 'tv') return 'TV'
  if (media === 'music') return 'Music'
  return 'Movies'
}

const planStatusLabels: Record<string, string> = {
  ready: 'Ready to import',
  applying: 'Importing',
  applied: 'Import complete',
  partial: 'Finished with items needing attention',
}

function planStatusLabel(status: string) {
  return planStatusLabels[status] ?? (status || 'Unknown')
}

// Source paths and profile keys become element ids, so keep them to safe characters.
function elementID(prefix: string, value: string) {
  return `${prefix}-${value.replace(/[^a-zA-Z0-9_-]+/g, '-')}`
}

function Stepper({ current, complete }: { current: number; complete: boolean }) {
  return (
    <ol aria-label="Migration steps" className="grid grid-cols-4 gap-3">
      {stepLabels.map((label, index) => {
        const state = index < current || (complete && index === current) ? 'done' : index === current ? 'current' : 'todo'
        return (
          <li key={label} aria-current={state === 'current' ? 'step' : undefined} className="min-w-0">
            <div className="flex items-center gap-2">
              <StepMarker step={index + 1} state={state} />
              {index < stepLabels.length - 1 && <span aria-hidden="true" className={state === 'done' ? 'h-px flex-1 bg-success/40' : 'h-px flex-1 bg-border-strong'} />}
            </div>
            <p className="mt-2 text-[13px] leading-tight font-semibold">{label}</p>
            <p className="text-xs text-muted-foreground">{state === 'done' ? 'Done' : state === 'current' ? 'In progress' : 'Waiting'}</p>
          </li>
        )
      })}
    </ol>
  )
}

function Counts({ items }: { items: [string, number][] }) {
  return (
    <dl className="grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-border bg-border sm:grid-cols-4">
      {items.map(([label, value]) => (
        <div key={label} className="bg-card px-3.5 py-3">
          <dd className="font-heading text-xl font-bold tabular-nums">{value}</dd>
          <dt className="text-xs text-muted-foreground">{label}</dt>
        </div>
      ))}
    </dl>
  )
}

// One source value mapped to a control that picks its local equivalent.
function MappingRow({ source, detail, children }: { source: ReactNode; detail?: ReactNode; children: ReactNode }) {
  return (
    <div className="grid gap-2 py-3.5 first:pt-0 last:pb-0 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-center sm:gap-4">
      <div className="min-w-0">
        <div className="truncate text-[13px] font-semibold">{source}</div>
        {detail && <div className="truncate text-xs text-muted-foreground">{detail}</div>}
      </div>
      <ArrowRightIcon aria-hidden="true" className="hidden size-4 text-faint-foreground sm:block" />
      <div className="min-w-0">{children}</div>
    </div>
  )
}

function SectionCard({ title, description, children }: { title: string; description: ReactNode; children: ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{description}</CardDescription>
      </CardHeader>
      <CardContent className="gap-4">{children}</CardContent>
    </Card>
  )
}

type MusicConfig = { qualityProfiles: { id: string; name: string; formats: string[] | null }[] }

export function MigrationPage() {
  const { can } = useAuth()
  const canReadSettings = can('settings.read')
  const [step, setStep] = useState<'connections' | 'review' | 'import'>('connections')
  const [drafts, setDrafts] = useState<Record<MigrationApp, Draft>>(
    () => Object.fromEntries(migrationApps.map(app => [app, { ...emptyDraft }])) as Record<MigrationApp, Draft>,
  )
  const [tests, setTests] = useState<Record<string, ConnectionTestResult>>({})
  const [plan, setPlan] = useState<MigrationPlan | null>(null)
  const [profiles, setProfiles] = useState<MovieProfile[]>([])
  const [musicProfiles, setMusicProfiles] = useState<MusicConfig['qualityProfiles']>([])
  const [rootPaths, setRootPaths] = useState<Record<string, string>>({})
  const [profileMap, setProfileMap] = useState<Record<string, string>>({})
  const [musicProfileMap, setMusicProfileMap] = useState<Record<string, string>>({})
  const [indexer, setIndexer] = useState('')
  const [usenet, setUsenet] = useState('')
  const [fallbacks, setFallbacks] = useState<string[]>([])
  const [torznab, setTorznab] = useState<string[]>([])
  const [redownload, setRedownload] = useState<string[]>([])
  const [options, setOptions] = useState<Options>({
    movies: true,
    tv: true,
    music: true,
    files: true,
    naming: true,
    providers: true,
    subtitles: true,
    torrents: true,
    torrentJobs: true,
    createProfiles: true,
    retryFailed: false,
  })
  const [totals, setTotals] = useState<ItemTotals | null>(null)
  const [applied, setApplied] = useState<PlanItem[]>([])
  const [failures, setFailures] = useState<PlanItem[]>([])
  const [busy, setBusy] = useState<'test' | 'preview' | 'apply' | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const connections = useMemo(() => draftConnections(drafts), [drafts])

  useEffect(() => {
    if (!canReadSettings) return
    const controller = new AbortController()
    moviesApi.profiles(controller.signal).then(setProfiles).catch(() => setProfiles([]))
    request<MusicConfig>('/music/config', { signal: controller.signal })
      .then(config => setMusicProfiles(config.qualityProfiles ?? []))
      .catch(() => setMusicProfiles([]))
    return () => controller.abort()
  }, [canReadSettings])

  function change(app: MigrationApp, patch: Partial<Draft>) {
    setDrafts(current => ({ ...current, [app]: { ...current[app], ...patch } }))
    setTests({})
    setNotice('')
  }

  async function testConnections() {
    setBusy('test')
    setError('')
    setTests({})
    try {
      const result = await migrationApi.testConnections(connections)
      setTests(Object.fromEntries(result.results.map(entry => [entry.app, entry])))
      const failed = result.results.filter(entry => !entry.ok)
      setNotice(failed.length === 0 ? 'All selected applications answered.' : `${failed.length} ${failed.length === 1 ? 'application needs' : 'applications need'} attention.`)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  async function preview() {
    setBusy('preview')
    setError('')
    setNotice('')
    try {
      const created = await migrationApi.preview(connections)
      setPlan(created)
      const roots: Record<string, string> = {}
      for (const root of created.roots ?? []) roots[`${root.media}|${root.path}`] = root.suggestedLocalPath ?? ''
      for (const root of created.music?.roots ?? []) roots[`${root.media}|${root.path}`] = root.suggestedLocalPath ?? ''
      for (const transfer of created.torrents?.transfers ?? []) {
        if (transfer.downloadDir) roots[`torrent|${transfer.downloadDir}`] = roots[`torrent|${transfer.downloadDir}`] ?? ''
      }
      setRootPaths(roots)
      setProfileMap(Object.fromEntries((created.profiles ?? []).map(profile => [profile.key, profile.suggestedProfileId ?? ''])))
      setMusicProfileMap(Object.fromEntries((created.music?.profiles ?? []).map(profile => [profile.key, profile.suggestedProfileId ?? ''])))
      setIndexer((created.indexers ?? []).length === 1 ? created.indexers![0].key : '')
      setUsenet((created.usenetSources ?? []).length === 1 ? created.usenetSources![0].key : '')
      setFallbacks([])
      setTorznab((created.torznab ?? []).map(candidate => candidate.key))
      setRedownload([])
      setTotals(created.totals)
      setApplied([])
      setFailures(created.failures ?? [])
      setStep('review')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  async function apply() {
    if (!plan) return
    setBusy('apply')
    setError('')
    setNotice('')
    const collectedApplied: PlanItem[] = []
    const collectedFailures: PlanItem[] = []
    try {
      for (let round = 0; round < 40; round += 1) {
        const result = await migrationApi.apply(plan.id, {
          ...options,
          retryFailed: options.retryFailed && round === 0,
          moviesRoots: pathMapping(rootPaths, 'movies'),
          tvRoots: pathMapping(rootPaths, 'tv'),
          musicRoots: pathMapping(rootPaths, 'music'),
          torrentRoots: pathMapping(rootPaths, 'torrent'),
          profiles: profileMap,
          musicProfiles: musicProfileMap,
          indexer,
          usenet,
          usenetFallbacks: fallbacks,
          torznab,
          redownload,
          connections,
        })
        collectedApplied.push(...(result.applied ?? []))
        collectedFailures.push(...(result.failures ?? []))
        setTotals(result.totals)
        setApplied([...collectedApplied])
        setFailures([...collectedFailures])
        if (result.remaining === 0) {
          setNotice(result.message ?? '')
          break
        }
        setNotice(`Imported ${result.totals.done} of ${result.totals.total} items…`)
      }
      const refreshed = await migrationApi.getPlan(plan.id)
      setPlan(refreshed)
      setFailures(refreshed.failures ?? collectedFailures)
      setOptions(current => ({ ...current, retryFailed: false }))
    } catch (cause) {
      const message = errorMessage(cause)
      setError(message.includes('expired') ? `${message} Start a new preview to continue.` : message)
    } finally {
      setBusy(null)
    }
  }

  function startOver() {
    setPlan(null)
    setStep('connections')
    setTotals(null)
    setApplied([])
    setFailures([])
    setNotice('')
    setError('')
  }

  const started = totals !== null && totals.done + totals.skipped + totals.failed > 0
  const complete = totals !== null && totals.pending === 0 && plan?.status === 'applied'
  const stepIndex = step === 'connections' ? 0 : step === 'review' ? 1 : started || busy === 'apply' ? 3 : 2
  const usenetOptions = plan?.usenetSources ?? []
  const transfers = plan?.torrents?.transfers ?? []
  const incompleteWithProgress = transfers.filter(transfer => transfer.bytesDone > 0 && transfer.percentDone < 1)
  const handled = totals ? totals.done + totals.skipped + totals.failed : 0
  const percent = totals && totals.total > 0 ? Math.round((handled / totals.total) * 100) : 0
  const torrentRootKey = `torrent|${plan?.torrents?.downloadDir ?? ''}`

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Maintenance"
        icon={routeIcons.migration}
        title="Migration"
        description="Bring an existing Radarr, Sonarr, Lidarr, Prowlarr, Bazarr, SABnzbd, NZBGet, Transmission, or Jellyfin setup into Constellarr. Sources keep running unchanged."
      />

      <Stepper current={stepIndex} complete={complete} />

      {error && <ErrorNote>{error}</ErrorNote>}
      {!error && notice && <Callout tone="success">{notice}</Callout>}

      {step === 'connections' && (
        <Card className="gap-0 pb-0">
          <CardHeader className="pb-5">
            <CardTitle>Source applications</CardTitle>
            <CardDescription>
              Credentials are used for this migration only, kept on the server in memory, and never returned to the browser or written to the plan. Discovery is read-only.
            </CardDescription>
          </CardHeader>
          <fieldset className="min-w-0">
            <legend className="sr-only">Choose the applications to migrate from</legend>
            <ul className="divide-y divide-border border-t border-border">
              {migrationApps.map(app => {
                const draft = drafts[app] ?? emptyDraft
                const credentials = migrationAppCredentials[app]
                const result = tests[app]
                return (
                  <li key={app} className="space-y-3 px-5 py-4">
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                      <Checkbox
                        id={`migration-${app}-enabled`}
                        className="w-36"
                        label={migrationAppLabels[app]}
                        checked={draft.enabled}
                        onChange={enabled => change(app, { enabled })}
                      />
                      <div className="min-w-56 flex-1">
                        <label htmlFor={`migration-${app}-url`} className="sr-only">{migrationAppLabels[app]} URL</label>
                        <Input
                          id={`migration-${app}-url`}
                          value={draft.url}
                          inputMode="url"
                          placeholder="http://server:port"
                          disabled={!draft.enabled}
                          onChange={event => change(app, { url: event.target.value })}
                        />
                      </div>
                      {result && (
                        <span role={result.ok ? 'status' : 'alert'}>
                          {result.ok ? (
                            <Badge variant="success"><CheckIcon data-icon="inline-start" />{result.version ? `v${result.version}` : 'Reachable'}</Badge>
                          ) : (
                            <span className="inline-flex items-center gap-1 text-xs text-destructive">
                              <CircleAlertIcon aria-hidden="true" className="size-3.5" /> {result.error || 'Not reachable'}
                            </span>
                          )}
                        </span>
                      )}
                    </div>
                    {draft.enabled && (credentials.apiKey || credentials.login) && (
                      <div className="grid gap-3 sm:grid-cols-3">
                        {credentials.apiKey && (
                          <Field label="API key" htmlFor={`migration-${app}-key`}>
                            <Input id={`migration-${app}-key`} type="password" autoComplete="off" value={draft.apiKey} onChange={event => change(app, { apiKey: event.target.value })} />
                          </Field>
                        )}
                        {credentials.login && (
                          <>
                            <Field label="Username" htmlFor={`migration-${app}-user`}>
                              <Input id={`migration-${app}-user`} autoComplete="off" value={draft.username} onChange={event => change(app, { username: event.target.value })} />
                            </Field>
                            <Field label="Password" htmlFor={`migration-${app}-password`}>
                              <Input id={`migration-${app}-password`} type="password" autoComplete="off" value={draft.password} onChange={event => change(app, { password: event.target.value })} />
                            </Field>
                          </>
                        )}
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
          </fieldset>
          <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border px-5 py-4">
            <p className="text-[13px] text-muted-foreground">
              {connections.length === 0 ? 'Tick an application and enter its address to continue.' : `${connections.length} ${connections.length === 1 ? 'source' : 'sources'} selected.`}
            </p>
            <div className="flex flex-wrap gap-2">
              <Button variant="outline" onClick={testConnections} disabled={busy !== null || connections.length === 0}>
                {busy === 'test' && <Spinner className="text-current" />}
                Test connections
              </Button>
              <Button onClick={preview} disabled={busy !== null || connections.length === 0}>
                {busy === 'preview' ? <Spinner className="text-current" /> : <ChevronRightIcon data-icon="inline-end" />}
                Preview migration
              </Button>
            </div>
          </div>
        </Card>
      )}

      {step === 'review' && plan && (
        <div className="flex flex-col gap-6">
          <SectionCard
            title="What will be imported"
            description={`Counted from the connected applications when the preview ran. The plan is pinned to that data and expires ${new Date(plan.expiresAt).toLocaleString()}.`}
          >
            <Counts
              items={[
                ['Movies', plan.counts.movies],
                ['Series', plan.counts.series],
                ['Artists', plan.counts.artists],
                ['Albums', plan.counts.albums],
                ['Existing files', plan.counts.files],
                ['Profiles', plan.counts.profiles],
                ['Source roots', plan.counts.roots],
                ['Indexers', plan.counts.indexers],
                ['News servers', plan.counts.newsServers],
                ['Torrents', plan.counts.torrents],
                ['Subtitle languages', plan.counts.languages],
                ['Work items', plan.totals.total],
              ]}
            />
          </SectionCard>

          {(plan.roots ?? []).length + (plan.music?.roots ?? []).length + (transfers.length > 0 ? 1 : 0) > 0 && (
            <SectionCard
              title="Path mapping"
              description="Map each source folder to where the same files live on this server. Files that are not present locally are never reported as available, and torrent data is only reused after it verifies."
            >
              <div className="divide-y divide-border">
                {[...(plan.roots ?? []), ...(plan.music?.roots ?? [])].map(root => {
                  const key = `${root.media}|${root.path}`
                  return (
                    <MappingRow
                      key={key}
                      source={<><Badge variant="neutral" className="mr-2 align-middle">{mediaLabel(root.media)}</Badge><span title={root.path} className="font-mono text-xs">{root.path}</span></>}
                      detail={`${root.source}${root.accessible ? '' : ' · reported inaccessible by the source'}`}
                    >
                      <label htmlFor={elementID('root', key)} className="sr-only">Local folder for {root.path}</label>
                      <Input
                        id={elementID('root', key)}
                        value={rootPaths[key] ?? ''}
                        placeholder="/data/media"
                        className="font-mono text-xs"
                        onChange={event => setRootPaths(current => ({ ...current, [key]: event.target.value }))}
                      />
                    </MappingRow>
                  )
                })}
                {transfers.length > 0 && (
                  <MappingRow
                    source={<><Badge variant="neutral" className="mr-2 align-middle">Transmission</Badge><span title={plan.torrents?.downloadDir} className="font-mono text-xs">{plan.torrents?.downloadDir}</span></>}
                    detail="Where the downloaded torrent data lives on this server"
                  >
                    <label htmlFor={elementID('root', torrentRootKey)} className="sr-only">Local folder for Transmission downloads</label>
                    <Input
                      id={elementID('root', torrentRootKey)}
                      value={rootPaths[torrentRootKey] ?? ''}
                      placeholder="/data/downloads"
                      className="font-mono text-xs"
                      onChange={event => setRootPaths(current => ({ ...current, [torrentRootKey]: event.target.value }))}
                    />
                  </MappingRow>
                )}
              </div>
            </SectionCard>
          )}

          {(plan.profiles ?? []).length + (plan.music?.profiles ?? []).length > 0 && (
            <SectionCard
              title="Quality profiles"
              description="Map each source profile, or let Constellarr create one from the source qualities. Existing profiles are never overwritten."
            >
              <div className="divide-y divide-border">
                {(plan.profiles ?? []).map(profile => (
                  <MappingRow
                    key={profile.key}
                    source={`${profile.source} · ${profile.name}`}
                    detail={`${(profile.qualities ?? []).join(', ') || 'No supported qualities'}${profile.unsupported?.length ? ` · unsupported: ${profile.unsupported.join(', ')}` : ''}`}
                  >
                    <label htmlFor={elementID('profile', profile.key)} className="sr-only">Constellarr profile for {profile.name}</label>
                    <Select
                      id={elementID('profile', profile.key)}
                      className="w-full"
                      value={profileMap[profile.key] ?? ''}
                      onChange={event => setProfileMap(current => ({ ...current, [profile.key]: event.target.value }))}
                    >
                      <option value="">Create from source settings</option>
                      {profiles.map(option => (
                        <option key={option.id} value={option.id}>{option.name}</option>
                      ))}
                    </Select>
                    {!profile.suggestedProfileId && (
                      <p className="mt-1 text-xs text-muted-foreground">No exact equivalent was found, so the source qualities are kept as they are.</p>
                    )}
                  </MappingRow>
                ))}
                {(plan.music?.profiles ?? []).map(profile => (
                  <MappingRow
                    key={profile.key}
                    source={`Music · ${profile.name}`}
                    detail={`${(profile.formats ?? []).join(', ') || 'No supported formats'}${profile.minBitrateKbps > 0 ? ` · min ${profile.minBitrateKbps} kbps` : ''}${profile.unsupported?.length ? ` · unsupported: ${profile.unsupported.join(', ')}` : ''}`}
                  >
                    <label htmlFor={elementID('music-profile', profile.key)} className="sr-only">Music profile for {profile.name}</label>
                    <Select
                      id={elementID('music-profile', profile.key)}
                      className="w-full"
                      value={musicProfileMap[profile.key] ?? ''}
                      onChange={event => setMusicProfileMap(current => ({ ...current, [profile.key]: event.target.value }))}
                    >
                      <option value="">Create or reuse by name</option>
                      {musicProfiles.map(option => (
                        <option key={option.id} value={option.id}>{option.name}</option>
                      ))}
                    </Select>
                    {!profile.suggestedProfileId && (
                      <p className="mt-1 text-xs text-muted-foreground">No exact equivalent was found, so the source formats are kept as they are.</p>
                    )}
                  </MappingRow>
                ))}
              </div>
            </SectionCard>
          )}

          {(plan.indexers ?? []).length + usenetOptions.length + (plan.torznab ?? []).length > 0 && (
            <SectionCard
              title="Indexers and news servers"
              description="Constellarr serves one NZB indexer and one news account today; torrent indexers are added to the built-in torrent module and can be selected freely."
            >
              <div className="grid gap-4 sm:grid-cols-2">
                {(plan.indexers ?? []).length > 0 && (
                  <Field label="NZB indexer" htmlFor="migration-indexer">
                    <Select id="migration-indexer" className="w-full" value={indexer} onChange={event => setIndexer(event.target.value)}>
                      <option value="">Do not import an indexer</option>
                      {(plan.indexers ?? []).map(candidate => (
                        <option key={candidate.key} value={candidate.key}>{candidate.name} · {candidate.url}</option>
                      ))}
                    </Select>
                  </Field>
                )}
                {usenetOptions.length > 0 && (
                  <Field label="Primary news server" htmlFor="migration-usenet">
                    <Select
                      id="migration-usenet"
                      className="w-full"
                      value={usenet}
                      onChange={event => {
                        setUsenet(event.target.value)
                        setFallbacks(current => current.filter(key => key !== event.target.value))
                      }}
                    >
                      <option value="">Do not import a news server</option>
                      {usenetOptions.map(candidate => (
                        <option key={candidate.key} value={candidate.key}>
                          {candidate.source} · {candidate.host}:{candidate.port} · {candidate.connections} connections
                          {candidate.notes?.length ? ` (${candidate.notes.join('; ')})` : ''}
                        </option>
                      ))}
                    </Select>
                  </Field>
                )}
              </div>
              {usenet && usenetOptions.length > 1 && (
                <fieldset className="space-y-2.5">
                  <legend className="mb-2 text-[13px] font-semibold text-foreground/90">Fallback hosts</legend>
                  <p className="text-xs text-muted-foreground">Only sources sharing the primary account credentials can be used.</p>
                  {usenetOptions
                    .filter(candidate => candidate.key !== usenet)
                    .map(candidate => (
                      <Checkbox
                        key={candidate.key}
                        id={elementID('fallback', candidate.key)}
                        label={candidate.host}
                        checked={fallbacks.includes(candidate.key)}
                        onChange={checked => setFallbacks(current => (checked ? [...current, candidate.key] : current.filter(key => key !== candidate.key)))}
                      />
                    ))}
                </fieldset>
              )}
              {(plan.torznab ?? []).length > 0 && (
                <fieldset className="space-y-2.5">
                  <legend className="mb-2 text-[13px] font-semibold text-foreground/90">Torrent indexers for the torrent module</legend>
                  {(plan.torznab ?? []).map(candidate => (
                    <Checkbox
                      key={candidate.key}
                      id={elementID('torznab', candidate.key)}
                      label={candidate.name}
                      checked={torznab.includes(candidate.key)}
                      onChange={checked => setTorznab(current => (checked ? [...current, candidate.key] : current.filter(key => key !== candidate.key)))}
                    />
                  ))}
                </fieldset>
              )}
            </SectionCard>
          )}

          {plan.subtitles && (
            <SectionCard title="Subtitles" description="Bazarr languages, providers, scoring, and alignment limits are applied to the subtitle service.">
              <ul className="space-y-1.5 text-[13px] text-muted-foreground">
                <li>Languages: {(plan.subtitles.languages ?? []).join(', ') || 'none enabled in Bazarr'}</li>
                {(plan.subtitles.profiles ?? []).map(profile => (
                  <li key={profile.key}>
                    Profile {profile.name}: {(profile.languages ?? []).map(language => language.code).join(', ') || 'no supported languages'}
                  </li>
                ))}
                {(plan.subtitles.providerPlans ?? []).map(provider => (
                  <li key={provider.key}>
                    {provider.name}
                    {provider.type ? ` → ${provider.type}` : ' (no Constellarr adapter, stays in Bazarr)'}
                    {provider.usernameSet ? ' · account imported' : ''}
                  </li>
                ))}
                <li>Score cutoff {plan.subtitles.minimumScore} · sync offset limit {plan.subtitles.sync.maxOffsetSeconds}s</li>
              </ul>
            </SectionCard>
          )}

          {plan.torrents && (
            <SectionCard
              title="Torrents"
              description="Speed and seeding settings are copied. Torrents are added paused; existing data is reused only after it verifies locally."
            >
              <p className="text-[13px] text-muted-foreground">
                {plan.torrents.speedDownEnabled ? `Download limit ${plan.torrents.speedLimitDown} KB/s` : 'No download limit'}
                {' · '}
                {plan.torrents.speedUpEnabled ? `Upload limit ${plan.torrents.speedLimitUp} KB/s` : 'No upload limit'}
                {' · '}
                {plan.torrents.seedRatioLimited ? `Seed ratio ${plan.torrents.seedRatioLimit}` : 'Seed ratio kept'}
              </p>
              {transfers.length > 0 && (
                <ul className="well divide-y divide-border">
                  {transfers.map(transfer => (
                    <li key={transfer.hash} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3">
                      <Checkbox
                        id={elementID('redownload', transfer.hash)}
                        className="min-w-0 flex-1 basis-56"
                        label={<span className="block truncate" title={transfer.name}>{transfer.name}</span>}
                        checked={redownload.includes(transfer.hash)}
                        onChange={checked => setRedownload(current => (checked ? [...current, transfer.hash] : current.filter(hash => hash !== transfer.hash)))}
                      />
                      <span className="text-xs text-muted-foreground tabular-nums">
                        {Math.round(transfer.percentDone * 100)}% · {redownload.includes(transfer.hash) ? 'download again' : 'reuse local data when it verifies'}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
              {incompleteWithProgress.length > 0 && (
                <Callout tone="warning">
                  {incompleteWithProgress.length} {incompleteWithProgress.length === 1 ? 'torrent has' : 'torrents have'} partial progress. Without a verified local mapping they are left out unless you tick download again.
                </Callout>
              )}
            </SectionCard>
          )}

          {(plan.warnings ?? []).length > 0 && <Callout tone="warning">{(plan.warnings ?? []).join(' ')}</Callout>}

          {(plan.unsupported ?? []).length > 0 && (
            <SectionCard title="Reported as unsupported" description="These settings are not silently discarded; they stay in the source application and are listed here.">
              <ul className="list-disc space-y-1 pl-5 text-[13px] text-muted-foreground">
                {(plan.unsupported ?? []).map((entry, index) => (
                  <li key={`${entry.area}-${index}`}><span className="text-foreground">{entry.area}:</span> {entry.detail}</li>
                ))}
              </ul>
            </SectionCard>
          )}

          <div className="flex flex-wrap justify-between gap-2">
            <Button variant="outline" onClick={() => setStep('connections')} disabled={busy !== null}>
              <ChevronLeftIcon data-icon="inline-start" /> Back
            </Button>
            <Button onClick={() => setStep('import')} disabled={busy !== null}>
              Continue to import <ChevronRightIcon data-icon="inline-end" />
            </Button>
          </div>
        </div>
      )}

      {step === 'import' && plan && (
        <div className="flex flex-col gap-6">
          <SectionCard
            title="Apply the import"
            description="Catalog identifiers, monitoring, tags, profiles, root paths, naming, providers, subtitles, and locally available files are imported. Sources stay unchanged; nothing is deleted."
          >
            <fieldset className="grid gap-x-6 gap-y-3 sm:grid-cols-2">
              <legend className="sr-only">Import options</legend>
              {importOptions.map(([key, label]) => (
                <Checkbox
                  key={key}
                  id={`migration-option-${key}`}
                  label={label}
                  checked={options[key]}
                  disabled={busy === 'apply'}
                  onChange={checked => setOptions(current => ({ ...current, [key]: checked }))}
                />
              ))}
            </fieldset>
            <div className="flex flex-wrap items-center gap-2 border-t border-border pt-4">
              <Button onClick={apply} disabled={busy !== null || complete}>
                {busy === 'apply' ? <Spinner className="text-current" /> : complete ? <CheckIcon data-icon="inline-start" /> : <PlayIcon data-icon="inline-start" />}
                {complete ? 'Import complete' : started ? 'Continue import' : 'Start import'}
              </Button>
              <Button variant="ghost" onClick={() => setStep('review')} disabled={busy !== null}>
                <ChevronLeftIcon data-icon="inline-start" /> Back to review
              </Button>
              <Button variant="outline" className="sm:ml-auto" onClick={startOver} disabled={busy !== null}>
                <RotateCcwIcon data-icon="inline-start" /> Start a new migration
              </Button>
            </div>
          </SectionCard>

          {totals && (
            <SectionCard title="Progress" description={`Plan status: ${planStatusLabel(plan.status)}${plan.status === 'partial' ? '. Fix the listed items, then retry failed items.' : ''}`}>
              <div aria-live="polite" className="space-y-3">
                <div className="flex items-baseline justify-between gap-3">
                  <p className="font-heading text-2xl font-bold tabular-nums">{percent}%</p>
                  <p className="text-[13px] text-muted-foreground tabular-nums">{handled} of {totals.total} items{busy === 'apply' ? ' · working…' : ''}</p>
                </div>
                <ProgressBar value={percent} label="Import progress" tone={totals.failed > 0 ? 'warning' : complete ? 'success' : 'primary'} />
                <p className="text-[13px] text-muted-foreground tabular-nums">
                  {totals.done} imported · {totals.failed} failed · {totals.skipped} skipped · {totals.pending} remaining
                </p>
              </div>
            </SectionCard>
          )}

          {busy === null && totals && totals.pending === 0 && (
            <Callout tone={totals.failed > 0 ? 'warning' : 'success'}>
              {totals.failed > 0
                ? `Migration finished with ${totals.failed} ${totals.failed === 1 ? 'item' : 'items'} needing attention.`
                : 'Migration finished. Your source applications are unchanged and can keep running.'}
            </Callout>
          )}

          {failures.length > 0 && (
            <SectionCard title="Items that need attention" description="Nothing was deleted; fix the cause and retry these items.">
              <ul className="well divide-y divide-border">
                {failures.slice(0, 200).map(item => (
                  <li key={`${item.position}-${item.target}`} className="px-4 py-3 text-[13px]">
                    <p className="font-semibold">{item.label}</p>
                    <p className="text-destructive">{item.message}</p>
                  </li>
                ))}
              </ul>
              {failures.length > 200 && <p className="text-xs text-muted-foreground">Showing the first 200 of {failures.length} items.</p>}
            </SectionCard>
          )}

          {applied.length > 0 && (
            <SectionCard title="Imported items" description={`${applied.length} ${applied.length === 1 ? 'item was' : 'items were'} applied in this run.`}>
              <ul className="well max-h-80 divide-y divide-border overflow-y-auto">
                {applied.slice(0, 100).map(item => (
                  <li key={`${item.position}-${item.target}`} className="px-4 py-2.5 text-[13px] text-muted-foreground">
                    <span className="font-semibold text-foreground">{item.label}</span>: {item.message}
                  </li>
                ))}
              </ul>
              {applied.length > 100 && <p className="text-xs text-muted-foreground">Showing the first 100 of {applied.length} applied items.</p>}
            </SectionCard>
          )}
        </div>
      )}
    </div>
  )
}
