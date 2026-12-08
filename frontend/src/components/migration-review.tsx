import { useEffect, useState, type ReactNode } from 'react'
import { ArrowRightIcon } from 'lucide-react'
import { StepFooter } from '@/components/migration-cutover'
import { SecretInput } from '@/components/migration-page'
import { Checkbox, CheckboxInput } from '@/components/ui/checkbox'
import { FolderPicker } from '@/components/folder-picker'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { StatusLabel } from '@/components/ui/status'
import { useAuth } from '@/lib/auth-context'
import { formatBytes } from '@/lib/format'
import { migrationAppLabels } from '@/lib/migration-api'
import { moviesApi, type MovieProfile } from '@/lib/movies-api'
import { musicApi } from '@/lib/music-api'
import {
  checkMappedPaths,
  checkPaths,
  hasMaskedProviderSecrets,
  isMaskedPlaceholder,
  pathProblem,
  pathStatus,
  setIndexerKey,
  setMapping,
  setUsenetCredential,
  unmappedFolders,
  useWizard,
} from '@/lib/migration-wizard'
import { cn } from 'cn'

const mediaLabels = { movies: 'Movies', tv: 'TV', music: 'Music' }

// Source paths and profile keys become element ids, so keep them to safe characters.
const elementId = (prefix: string, value: string) => `${prefix}-${value.replace(/[^a-zA-Z0-9_-]+/g, '-')}`

const toggle = (list: string[], key: string, on: boolean) => (on ? [...list, key] : list.filter((entry) => entry !== key))

export function MigrationReview() {
  const { plan, mapping, providerSecrets, checks } = useWizard()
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

  // Check the mapped folders once on arrival; each edit is checked again when the field loses focus.
  useEffect(() => {
    void checkMappedPaths()
  }, [])

  if (!plan) return null
  const roots = [...(plan.roots ?? []), ...(plan.music?.roots ?? [])]
  const transfers = plan.torrents?.transfers ?? []
  const folders = [
    ...roots.map((root) => ({ key: `${root.media}|${root.path}`, path: root.path, detail: `${mediaLabels[root.media]} · ${migrationAppLabels[root.source]}${root.accessible ? '' : ' · unreachable from ' + migrationAppLabels[root.source]}`, unmapped: pathProblem('') })),
    ...(transfers.length > 0 ? [{ key: `torrent|${plan.torrents?.downloadDir ?? ''}`, path: plan.torrents?.downloadDir ?? '', detail: 'Torrent data · Transmission', unmapped: 'Not mapped. Torrents start over unless their data is found.' }] : []),
  ]
  const unmapped = unmappedFolders(mapping)
  const videoProfiles = plan.profiles ?? []
  const lidarrProfiles = plan.music?.profiles ?? []
  const indexers = plan.indexers ?? []
  const usenet = plan.usenetSources ?? []
  const plainIndexers = indexers.filter((item) => !item.apiKeyMasked)
  const maskedIndexers = indexers.filter((item) => item.apiKeyMasked)
  const plainUsenet = usenet.filter((server) => !server.passwordMasked && !server.usernameMasked)
  const maskedUsenet = usenet.filter((server) => server.passwordMasked || server.usernameMasked)
  const invalidSecrets = hasMaskedProviderSecrets(providerSecrets)

  return (
    <div className="flex flex-col">

      {folders.length > 0 && (
        <SettingsSection
          title="Folders"
          aside={unmapped > 0 && <span className="figures text-xs font-medium text-signal">{unmapped} to map</span>}
          description="Where each source folder is on this server. Files inside are registered where they are; nothing is renamed or moved."
        >
          <div className="divide-y divide-border">
            {folders.map(({ key, path, detail, unmapped }) => {
              const local = mapping.roots[key]?.trim() ?? ''
              const check = pathProblem(local) ? undefined : checks[local]
              const problem = local ? pathProblem(local) || check?.problem : unmapped
              return (
                <MappingRow
                  key={key}
                  id={elementId('root', key)}
                  source={<span className="font-mono text-[12.5px]" title={path}>{path}</span>}
                  detail={detail}
                  problem={problem}
                  tone={local && (pathProblem(local) || !check?.visible || !check.readable) ? 'error' : 'muted'}
                  status={check && !check.problem && <StatusLabel state={pathStatus(check)} className="text-xs" />}
                >
                  <FolderPicker id={elementId('root', key)} label={`Local folder for ${path}`} aria-describedby={problem ? `${elementId('root', key)}-problem` : undefined}
                    value={mapping.roots[key] ?? ''} onChange={(value) => setMapping({ roots: { ...mapping.roots, [key]: value } })} onCommit={(value) => void checkPaths([value])} />
                </MappingRow>
              )
            })}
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

      {indexers.length + usenet.length + (plan.torznab ?? []).length > 0 && (
        <SettingsSection title="Indexers and news servers" description="Every enabled indexer and news server is added after yours, in its priority order. Importing again only refreshes keys and passwords.">
          {plainIndexers.length > 0 && (
            <List aria-label="NZB indexers to add">
              {plainIndexers.map((item) => <ListRow key={item.key} title={item.name} subtitle={`${migrationAppLabels[item.source]} · ${item.url.replace(/^https?:\/\//, '')}`} />)}
            </List>
          )}
          {maskedIndexers.length > 0 && (
            <div className="divide-y divide-border">
              {maskedIndexers.map((item) => {
                const value = providerSecrets.indexerKeys[item.key] ?? ''
                const maskedInput = isMaskedPlaceholder(value)
                const id = elementId('indexer-key', item.key)
                const problem = maskedInput
                  ? 'Enter the real API key, not the masked placeholder.'
                  : !value.trim()
                    ? `Hidden by ${migrationAppLabels[item.source]}. Enter it here to enable on import, or leave blank to add disabled.`
                    : ''
                return (
                  <MappingRow
                    key={item.key}
                    id={id}
                    source={item.name}
                    detail={`${migrationAppLabels[item.source]} · ${item.url.replace(/^https?:\/\//, '')}`}
                    problem={problem}
                    tone={maskedInput ? 'error' : 'muted'}
                  >
                    <SecretInput
                      id={id}
                      aria-label={`API key for ${item.name}`}
                      aria-invalid={maskedInput || undefined}
                      aria-describedby={problem ? `${id}-problem` : undefined}
                      placeholder="API key"
                      value={value}
                      onChange={(next) => setIndexerKey(item.key, next)}
                    />
                  </MappingRow>
                )
              })}
            </div>
          )}
          {plainUsenet.length > 0 && (
            <List aria-label="News servers to add">
              {plainUsenet.map((server) => (
                <ListRow
                  key={server.key}
                  wrap
                  title={server.name}
                  subtitle={[server.backup ? 'Backup' : 'Primary', `${server.host}:${server.port}`, server.tls ? 'TLS' : 'Unencrypted', `${server.connections} connections`, ...(server.notes ?? [])].join(' · ')}
                />
              ))}
            </List>
          )}
          {maskedUsenet.length > 0 && (
            <div className="divide-y divide-border">
              {maskedUsenet.map((server) => {
                const cred = providerSecrets.usenetCredentials[server.key] ?? { username: '', password: '' }
                const userBad = isMaskedPlaceholder(cred.username)
                const passBad = isMaskedPlaceholder(cred.password)
                const maskedInput = userBad || passBad
                const missing = (server.usernameMasked && !cred.username.trim()) || (server.passwordMasked && !cred.password)
                const id = elementId(server.usernameMasked ? 'usenet-user' : 'usenet-password', server.key)
                const problem = maskedInput
                  ? 'Enter the real credentials, not the masked placeholder.'
                  : missing
                    ? `Hidden by ${migrationAppLabels[server.source]}. Enter ${server.usernameMasked ? 'them' : 'it'} here to enable on import, or leave blank to add disabled.`
                    : ''
                return (
                  <MappingRow
                    key={server.key}
                    id={id}
                    source={server.name}
                    detail={[server.backup ? 'Backup' : 'Primary', `${server.host}:${server.port}`, server.tls ? 'TLS' : 'Unencrypted', `${server.connections} connections`].join(' · ')}
                    problem={problem}
                    tone={maskedInput ? 'error' : 'muted'}
                  >
                    <div className={cn(server.usernameMasked && server.passwordMasked && 'grid gap-2 sm:grid-cols-2')}>
                      {server.usernameMasked && (
                        <Input
                          id={elementId('usenet-user', server.key)}
                          aria-label={`Username for ${server.name}`}
                          aria-invalid={userBad || undefined}
                          aria-describedby={problem ? `${id}-problem` : undefined}
                          autoComplete="off"
                          spellCheck={false}
                          placeholder="Username"
                          value={cred.username}
                          onChange={(event) => setUsenetCredential(server.key, { username: event.target.value })}
                        />
                      )}
                      {server.passwordMasked && (
                        <SecretInput
                          id={elementId('usenet-password', server.key)}
                          aria-label={`Password for ${server.name}`}
                          aria-invalid={passBad || undefined}
                          aria-describedby={problem ? `${id}-problem` : undefined}
                          placeholder="Password"
                          value={cred.password}
                          onChange={(password) => setUsenetCredential(server.key, { password })}
                        />
                      )}
                    </div>
                  </MappingRow>
                )
              })}
            </div>
          )}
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

      <div className="mt-6">
        <StepFooter back="preview" next="apply" nextLabel="Apply" nextDisabled={invalidSecrets}>
          {invalidSecrets ? (
            <span className="hidden text-[13px] text-destructive sm:inline">Replace masked placeholder credentials before applying</span>
          ) : unmapped > 0 ? (
            <span className="figures hidden text-[13px] text-signal sm:inline">{unmapped} {unmapped === 1 ? 'folder is' : 'folders are'} not mapped</span>
          ) : null}
        </StepFooter>
      </div>
    </div>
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

function MappingRow({ id, source, detail, problem, tone = 'muted', status, children }: { id: string; source: ReactNode; detail: string; problem?: string; tone?: 'error' | 'muted'; status?: ReactNode; children: ReactNode }) {
  return (
    <div className="grid gap-x-4 gap-y-2 py-4 first:pt-0 last:pb-0 sm:grid-cols-[minmax(0,1fr)_1rem_minmax(0,1fr)] sm:items-start">
      <label htmlFor={id} className="min-w-0 sm:pt-1.5">
        <span className="block truncate text-[13.5px] font-medium">{source}</span>
        <span className="block truncate text-xs text-muted-foreground">{detail}</span>
      </label>
      <ArrowRightIcon aria-hidden="true" className="mt-2.5 hidden size-4 text-faint-foreground sm:block" />
      <div className="min-w-0 space-y-1.5">
        {children}
        {status}
        {problem && <p id={`${id}-problem`} className={cn('text-xs', tone === 'error' ? 'text-destructive' : 'text-muted-foreground')}>{problem}</p>}
      </div>
    </div>
  )
}
