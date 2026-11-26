import { useEffect, useState, type ReactNode } from 'react'
import { ArrowRightIcon, ChevronLeftIcon, ChevronRightIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox, CheckboxInput } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { useAuth } from '@/lib/auth-context'
import { formatBytes } from '@/lib/format'
import { migrationAppLabels, type MigrationPlan } from '@/lib/migration-api'
import { moviesApi, type MovieProfile } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'
import { pathProblem, setMapping, setStep, unmappedFolders, useWizard, type Mapping } from '@/lib/migration-wizard'
import { cn } from 'cn'

const mediaLabels = { movies: 'Movies', tv: 'TV', music: 'Music' }

// Source paths and profile keys become element ids, so keep them to safe characters.
const elementId = (prefix: string, value: string) => `${prefix}-${value.replace(/[^a-zA-Z0-9_-]+/g, '-')}`

const toggle = (list: string[], key: string, on: boolean) => (on ? [...list, key] : list.filter((entry) => entry !== key))

export function MigrationReview() {
  const { plan, mapping } = useWizard()
  const { can } = useAuth()
  const [profiles, setProfiles] = useState<MovieProfile[]>([])
  const [musicProfiles, setMusicProfiles] = useState<{ id: string; name: string }[]>([])
  const [profilesFailed, setProfilesFailed] = useState(false)

  useEffect(() => {
    if (!can('settings.read')) return
    const controller = new AbortController()
    const failed = () => !controller.signal.aborted && setProfilesFailed(true)
    moviesApi.profiles(controller.signal).then(setProfiles, failed)
    musicApi.config(controller.signal).then((config) => setMusicProfiles(config.qualityProfiles ?? []), failed)
    return () => controller.abort()
  }, [can])

  if (!plan) return null
  const roots = [...(plan.roots ?? []), ...(plan.music?.roots ?? [])]
  const transfers = plan.torrents?.transfers ?? []
  const torrentKey = `torrent|${plan.torrents?.downloadDir ?? ''}`
  const unmapped = unmappedFolders(mapping)
  const videoProfiles = plan.profiles ?? []
  const lidarrProfiles = plan.music?.profiles ?? []
  const usenet = plan.usenetSources ?? []

  return (
    <div className="flex flex-col">
      <Summary plan={plan} />

      {(plan.warnings ?? []).length > 0 && <Callout tone="warning" className="mb-2">{plan.warnings?.join(' ')}</Callout>}

      {(roots.length > 0 || transfers.length > 0) && (
        <SettingsSection
          title="Folders"
          aside={unmapped > 0 && <span className="figures text-xs font-medium text-signal">{unmapped} to map</span>}
          description="Where each source folder is on this server. Constellarr adds these as library folders."
        >
          <div className="divide-y divide-border">
            {roots.map((root) => {
              const key = `${root.media}|${root.path}`
              return (
                <MappingRow
                  key={key}
                  id={elementId('root', key)}
                  source={<span className="font-mono text-[12.5px]" title={root.path}>{root.path}</span>}
                  detail={`${mediaLabels[root.media]} · ${migrationAppLabels[root.source]}${root.accessible ? '' : ' · unreachable from ' + migrationAppLabels[root.source]}`}
                  problem={pathProblem(mapping.roots[key])}
                  tone={mapping.roots[key]?.trim() ? 'error' : 'muted'}
                >
                  <PathInput id={elementId('root', key)} described={Boolean(pathProblem(mapping.roots[key]))} value={mapping.roots[key] ?? ''} onChange={(value) => setMapping({ roots: { ...mapping.roots, [key]: value } })} />
                </MappingRow>
              )
            })}
            {transfers.length > 0 && (
              <MappingRow
                id={elementId('root', torrentKey)}
                source={<span className="font-mono text-[12.5px]">{plan.torrents?.downloadDir}</span>}
                detail="Torrent data · Transmission"
                problem={mapping.roots[torrentKey]?.trim() ? pathProblem(mapping.roots[torrentKey]) : 'Not mapped. Torrents start over unless their data is found.'}
                tone={mapping.roots[torrentKey]?.trim() ? 'error' : 'muted'}
              >
                <PathInput id={elementId('root', torrentKey)} described value={mapping.roots[torrentKey] ?? ''} onChange={(value) => setMapping({ roots: { ...mapping.roots, [torrentKey]: value } })} />
              </MappingRow>
            )}
          </div>
        </SettingsSection>
      )}

      {videoProfiles.length + lidarrProfiles.length > 0 && (
        <SettingsSection title="Quality profiles" description="Pick an existing profile, or create one with the same qualities. Existing profiles are never changed.">
          {profilesFailed && <p className="text-[13px] text-destructive">Couldn't load Constellarr's profiles, so only new ones can be created. Reload the page to try again.</p>}
          <div className="divide-y divide-border">
            {videoProfiles.map((profile) => (
              <MappingRow
                key={profile.key}
                id={elementId('profile', profile.key)}
                source={profile.name}
                detail={`${migrationAppLabels[profile.source]} · ${(profile.qualities ?? []).join(', ') || 'no supported qualities'}`}
                problem={profile.unsupported?.length ? `Not carried over: ${profile.unsupported.join(', ')}` : ''}
              >
                <Select id={elementId('profile', profile.key)} className="w-full" value={mapping.profiles[profile.key] ?? ''} onChange={(event) => setMapping({ profiles: { ...mapping.profiles, [profile.key]: event.target.value } })}>
                  <option value="">Create “{profile.name}”</option>
                  {profiles.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
                </Select>
              </MappingRow>
            ))}
            {lidarrProfiles.map((profile) => (
              <MappingRow
                key={profile.key}
                id={elementId('music-profile', profile.key)}
                source={profile.name}
                detail={`Lidarr · ${(profile.formats ?? []).join(', ').toUpperCase() || 'no supported formats'}${profile.minBitrateKbps > 0 ? ` · ${profile.minBitrateKbps} kbps or better` : ''}`}
                problem={profile.unsupported?.length ? `Not carried over: ${profile.unsupported.join(', ')}` : ''}
              >
                <Select id={elementId('music-profile', profile.key)} className="w-full" value={mapping.musicProfiles[profile.key] ?? ''} onChange={(event) => setMapping({ musicProfiles: { ...mapping.musicProfiles, [profile.key]: event.target.value } })}>
                  <option value="">Create or reuse “{profile.name}”</option>
                  {musicProfiles.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
                </Select>
              </MappingRow>
            ))}
          </div>
        </SettingsSection>
      )}

      {(plan.indexers ?? []).length + usenet.length + (plan.torznab ?? []).length > 0 && (
        <SettingsSection title="Indexers and news servers" description="Constellarr uses one NZB indexer and one news account, with optional fallback hosts.">
          {(plan.indexers ?? []).length > 0 && (
            <Field label="NZB indexer" htmlFor="migration-indexer">
              <Select id="migration-indexer" className="w-full" value={mapping.indexer} onChange={(event) => setMapping({ indexer: event.target.value })}>
                <option value="">Keep the current indexer</option>
                {(plan.indexers ?? []).map((candidate) => <option key={candidate.key} value={candidate.key}>{candidate.name}</option>)}
              </Select>
            </Field>
          )}
          {usenet.length > 0 && <NewsServers plan={plan} mapping={mapping} />}
          {(plan.torznab ?? []).length > 0 && (
            <fieldset className="space-y-2.5">
              <legend className="mb-2 text-[13px] font-medium text-foreground/90">Torrent indexers to add</legend>
              {(plan.torznab ?? []).map((candidate) => (
                <Checkbox
                  key={candidate.key}
                  id={elementId('torznab', candidate.key)}
                  label={candidate.name}
                  checked={mapping.torznab.includes(candidate.key)}
                  onChange={(on) => setMapping({ torznab: toggle(mapping.torznab, candidate.key, on) })}
                />
              ))}
            </fieldset>
          )}
        </SettingsSection>
      )}

      {plan.torrents && (
        <SettingsSection
          title="Torrents"
          description={[
            plan.torrents.speedDownEnabled ? `${plan.torrents.speedLimitDown} KB/s down` : 'No download limit',
            plan.torrents.speedUpEnabled ? `${plan.torrents.speedLimitUp} KB/s up` : 'no upload limit',
            plan.torrents.seedRatioLimited ? `seed to ratio ${plan.torrents.seedRatioLimit}` : 'no ratio limit',
          ].join(', ') + '.'}
        >
          {transfers.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">Transmission has no torrents to bring over.</p>
          ) : (
            <fieldset>
              <legend className="mb-1 text-[13px] text-muted-foreground">Torrents are added paused and reuse their data once it verifies here. Tick one to download it again instead.</legend>
              <ul className="divide-y divide-border">
                {transfers.map((transfer) => (
                  <li key={transfer.hash} className="flex items-center gap-3 py-2.5">
                    <CheckboxInput
                      id={elementId('redownload', transfer.hash)}
                      checked={mapping.redownload.includes(transfer.hash)}
                      onChange={(event) => setMapping({ redownload: toggle(mapping.redownload, transfer.hash, event.target.checked) })}
                    />
                    <label htmlFor={elementId('redownload', transfer.hash)} className="min-w-0 flex-1 cursor-pointer">
                      <span className="block truncate text-[13.5px]" title={transfer.name}>{transfer.name}</span>
                      <span className="figures block text-xs text-muted-foreground">
                        {formatBytes(transfer.totalSize)} · {transfer.percentDone >= 1 ? 'complete' : `${Math.round(transfer.percentDone * 100)}% done`}
                        {mapping.redownload.includes(transfer.hash) && ' · download again'}
                      </span>
                    </label>
                  </li>
                ))}
              </ul>
            </fieldset>
          )}
        </SettingsSection>
      )}

      {plan.subtitles && (
        <SettingsSection title="Subtitles" description="From Bazarr. Applied to Constellarr's subtitle settings.">
          <dl className="grid grid-cols-[8rem_minmax(0,1fr)] gap-x-4 gap-y-2 text-[13px]">
            <dt className="text-muted-foreground">Languages</dt>
            <dd>{(plan.subtitles.languages ?? []).join(', ') || 'None enabled'}</dd>
            {(plan.subtitles.profiles ?? []).map((profile) => (
              <ReviewFact key={profile.key} label={profile.name}>{(profile.languages ?? []).map((language) => language.code).join(', ') || 'No supported languages'}</ReviewFact>
            ))}
            <dt className="text-muted-foreground">Providers</dt>
            <dd>
              {(plan.subtitles.providerPlans ?? []).filter((provider) => provider.type).map((provider) => provider.name).join(', ') || 'None'}
              {(plan.subtitles.providerPlans ?? []).some((provider) => !provider.type) && (
                <span className="block text-xs text-muted-foreground">
                  {(plan.subtitles.providerPlans ?? []).filter((provider) => !provider.type).map((provider) => provider.name).join(', ')} stay in Bazarr
                </span>
              )}
            </dd>
            <dt className="text-muted-foreground">Minimum score</dt>
            <dd className="figures">{plan.subtitles.minimumScore}</dd>
          </dl>
        </SettingsSection>
      )}

      {(plan.unsupported ?? []).length > 0 && (
        <Disclosure title={`${plan.unsupported?.length} things stay behind`} description="Settings Constellarr does not import. They stay in your current apps." className="mt-2">
          <ul className="space-y-1.5 text-[13px] text-muted-foreground">
            {plan.unsupported?.map((entry, index) => (
              <li key={index}><span className="text-foreground/90 capitalize">{entry.area}</span> · {entry.detail}</li>
            ))}
          </ul>
        </Disclosure>
      )}

      <div className="mt-6 flex items-center justify-between gap-2 border-t border-border pt-5">
        <Button variant="ghost" onClick={() => setStep('connect')}>
          <ChevronLeftIcon data-icon="inline-start" /> Connect
        </Button>
        <div className="flex items-center gap-3">
          {unmapped > 0 && <span className="figures hidden text-[13px] text-signal sm:inline">{unmapped} {unmapped === 1 ? 'folder is' : 'folders are'} not mapped</span>}
          <Button onClick={() => setStep('import')}>
            Continue <ChevronRightIcon data-icon="inline-end" />
          </Button>
        </div>
      </div>
    </div>
  )
}

function Summary({ plan }: { plan: MigrationPlan }) {
  const counts = [
    [plan.counts.movies, 'movies'],
    [plan.counts.series, 'series'],
    [plan.counts.artists, 'artists'],
    [plan.counts.albums, 'albums'],
    [plan.counts.files, 'existing files'],
    [plan.counts.indexers, 'indexers'],
    [plan.counts.newsServers, plan.counts.newsServers === 1 ? 'news server' : 'news servers'],
    [plan.counts.torrents, 'torrents'],
  ].filter(([count]) => Number(count) > 0)
  return (
    <section aria-label="Found in your apps" className="space-y-2 pb-6">
      <p className="figures text-[22px] leading-snug font-semibold tracking-[-0.015em]">
        {counts.map(([count, label], index) => (
          <span key={label}>
            <span className="whitespace-nowrap">{count} <span className="font-normal text-muted-foreground">{label}</span></span>
            {index < counts.length - 1 && <span aria-hidden="true" className="px-2 font-normal text-faint-foreground">·</span>}{' '}
          </span>
        ))}
      </p>
      <p className="text-[13px] text-muted-foreground">
        From {(plan.sources ?? []).map((source) => `${migrationAppLabels[source.app]}${source.version ? ` ${source.version}` : ''}`).join(', ')}
        {plan.jellyfin && `, Jellyfin ${plan.jellyfin.version}`}. This preview is valid until{' '}
        {new Date(plan.expiresAt).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}.
      </p>
    </section>
  )
}

function ReviewFact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="truncate text-muted-foreground" title={label}>{label}</dt>
      <dd>{children}</dd>
    </>
  )
}

function MappingRow({ id, source, detail, problem, tone = 'muted', children }: { id: string; source: ReactNode; detail: string; problem?: string; tone?: 'error' | 'muted'; children: ReactNode }) {
  return (
    <div className="grid gap-x-4 gap-y-2 py-4 first:pt-0 last:pb-0 sm:grid-cols-[minmax(0,1fr)_1rem_minmax(0,1fr)] sm:items-start">
      <label htmlFor={id} className="min-w-0 sm:pt-1.5">
        <span className="block truncate text-[13.5px] font-medium">{source}</span>
        <span className="block truncate text-xs text-muted-foreground">{detail}</span>
      </label>
      <ArrowRightIcon aria-hidden="true" className="mt-2.5 hidden size-4 text-faint-foreground sm:block" />
      <div className="min-w-0 space-y-1.5">
        {children}
        {problem && <p id={`${id}-problem`} className={cn('text-xs', tone === 'error' ? 'text-destructive' : 'text-muted-foreground')}>{problem}</p>}
      </div>
    </div>
  )
}

function PathInput({ id, value, described, onChange }: { id: string; value: string; described: boolean; onChange: (value: string) => void }) {
  return (
    <Input
      id={id}
      value={value}
      placeholder="/path/on/this/server"
      autoComplete="off"
      spellCheck={false}
      aria-describedby={described ? `${id}-problem` : undefined}
      className="font-mono text-[12.5px]"
      onChange={(event) => onChange(event.target.value)}
    />
  )
}

function NewsServers({ plan, mapping }: { plan: MigrationPlan; mapping: Mapping }) {
  const servers = plan.usenetSources ?? []
  return (
    <fieldset className="space-y-2">
      <legend className="mb-2 text-[13px] font-medium text-foreground/90">News server</legend>
      <div role="radiogroup" className="divide-y divide-border overflow-hidden rounded-lg border border-border">
        {[...servers, null].map((server) => {
          const key = server?.key ?? ''
          const checked = mapping.usenet === key
          return (
            <label key={key || 'none'} className={cn('flex cursor-pointer items-start gap-3 px-3.5 py-3 transition-colors hover:bg-foreground/[0.03]', checked && 'bg-foreground/[0.04]')}>
              <input
                type="radio"
                name="migration-usenet"
                checked={checked}
                onChange={() => setMapping({ usenet: key, fallbacks: mapping.fallbacks.filter((entry) => entry !== key) })}
                className="mt-[3px] size-4 shrink-0 cursor-pointer accent-foreground"
              />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[13.5px] font-medium">{server ? server.host : 'Keep the current news server'}</span>
                {server && (
                  <span className="figures block text-xs text-muted-foreground">
                    {migrationAppLabels[server.source]} · port {server.port}{server.tls ? ' with TLS' : ''} · {server.connections} connections
                    {server.notes?.length ? ` · ${server.notes.join('; ')}` : ''}
                  </span>
                )}
              </span>
            </label>
          )
        })}
      </div>
      {mapping.usenet && servers.length > 1 && (
        <div className="space-y-2 pt-2">
          <p className="text-[13px] font-medium text-foreground/90">Fallback hosts <span className="font-normal text-muted-foreground">· same account only</span></p>
          {servers.filter((server) => server.key !== mapping.usenet).map((server) => (
            <Checkbox
              key={server.key}
              id={elementId('fallback', server.key)}
              label={server.host}
              checked={mapping.fallbacks.includes(server.key)}
              onChange={(on) => setMapping({ fallbacks: toggle(mapping.fallbacks, server.key, on) })}
            />
          ))}
        </div>
      )}
    </fieldset>
  )
}
