import { useEffect, useState, type ReactNode } from 'react'
import { ChevronLeftIcon, ChevronRightIcon, RotateCcwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Callout, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { SectionHeader } from '@/components/ui/page'
import { StatusLabel, type Status } from '@/components/ui/status'
import { migrationAppLabels, type AreaStatus, type MigrationPlan, type PlanItem } from '@/lib/migration-api'
import { finishMigration, loadStatus, pathStatus, setStep, useWizard, type Step } from '@/lib/migration-wizard'

const mediaLabels = { movies: 'Movies', tv: 'TV', music: 'Music' }
const areaLabels = { movies: ['Movies', 'movies with a file'], tv: ['TV', 'episodes with a file'], music: ['Music', 'albums with files'] }
const plural = (count: number, one: string, many = `${one}s`) => `${count} ${count === 1 ? one : many}`
const upperFirst = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)
const joinNames = (names: string[]) => (names.length > 1 ? `${names.slice(0, -1).join(', ')} and ${names.at(-1)}` : names[0])

export function MigrationPreview() {
  const { plan } = useWizard()
  if (!plan) return null
  const failed = (plan.sources ?? []).filter((source) => source.error)
  const roots = [...(plan.roots ?? []), ...(plan.music?.roots ?? [])]
  const unsupported = plan.unsupported ?? []
  return (
    <div className="flex flex-col gap-8">
      <Summary plan={plan} />
      {failed.length > 0 && (
        <Callout tone="danger" title={`${joinNames(failed.map((source) => migrationAppLabels[source.app]))} could not be read`} action={<Button size="sm" variant="outline" onClick={() => setStep('connect')}>Fix connection</Button>}>
          {failed.map((source) => <span key={source.app} className="block">{migrationAppLabels[source.app]}: {source.error}</span>)}
          Everything else is in this preview. Preview again once the connection works.
        </Callout>
      )}
      {(plan.warnings ?? []).filter((warning) => !/could not be read, so it is left out/.test(warning)).map((warning) => <Callout key={warning} tone="warning">{warning}</Callout>)}

      {roots.length > 0 && (
        <section className="space-y-3">
          <SectionHeader title="Library folders" description="Checked as Constellarr sees them. You can point each one somewhere else in the next step." />
          <List>
            {roots.map((root) => (
              <ListRow
                key={`${root.media}|${root.path}`}
                wrap
                title={<span className="font-mono text-[12.5px]">{root.path}</span>}
                subtitle={root.check?.problem ?? `${mediaLabels[root.media]} · ${migrationAppLabels[root.source]}`}
                trailing={root.check && <StatusLabel state={pathStatus(root.check)} />}
              />
            ))}
          </List>
        </section>
      )}

      <section className="space-y-3">
        <SectionHeader title="What cannot come across" description="Constellarr reports these instead of guessing. They stay in your current apps." />
        {unsupported.length === 0 ? (
          <p className="text-[13px] text-muted-foreground">Everything found can be imported.</p>
        ) : (
          <List>
            {unsupported.map((entry, index) => (
              <ListRow key={index} wrap title={upperFirst(entry.area)} subtitle={upperFirst(entry.detail)} />
            ))}
          </List>
        )}
      </section>

      <StepFooter back="connect" next="mappings" nextLabel="Mappings" />
    </div>
  )
}

export function MigrationVerify() {
  const { plan, status, statusError } = useWizard()
  const [refreshing, setRefreshing] = useState(false)

  async function refresh() {
    setRefreshing(true)
    await loadStatus()
    setRefreshing(false)
  }

  useEffect(() => {
    void loadStatus()
  }, [])

  const problems: PlanItem[] = [...(plan?.failures ?? []), ...(plan?.skipped ?? [])]
  const waiting = Boolean(status?.importing) || (plan?.totals.pending ?? 0) > 0
  return (
    <div className="flex flex-col gap-8">
      {statusError && <ErrorNote onRetry={() => void refresh()}>{statusError}</ErrorNote>}
      {!status && !statusError ? <SkeletonRows rows={3} /> : status && (
        <section className="space-y-3">
          <SectionHeader
            title="In Constellarr now"
            description={`${plural(status.held, 'migrated item')} ${status.held === 1 ? 'is' : 'are'} held from automatic search until you finish.`}
            action={<Button size="sm" variant="ghost" busy={refreshing} onClick={() => void refresh()}><RotateCcwIcon data-icon="inline-start" />Check again</Button>}
          />
          <List>
            {status.areas.filter((area) => area.held > 0).map((area) => {
              const [label, files] = areaLabels[area.area]
              return (
                <ListRow
                  key={area.area}
                  wrap
                  title={label}
                  subtitle={
                    <span className="figures">
                      {plural(area.held, 'held item')} · {area.withFiles} {files}
                      {area.missing > 0 && ` · ${plural(area.missing, 'registered file')} missing on disk`}
                      {area.unregistered > 0 && <span className="text-signal"> · {area.unregistered} not registered</span>}
                    </span>
                  }
                  trailing={<StatusLabel state={duplicateStatus(area)} />}
                />
              )
            })}
            {status.held === 0 && <ListRow title="Nothing is held" subtitle="Either the migration is finished or nothing has been imported yet." />}
          </List>
          {status.unregistered.length > 0 && (
            <Callout tone="warning" title={`${plural(status.unregistered.length, 'title')} the old apps had files for ${status.unregistered.length === 1 ? 'is' : 'are'} not registered`}>
              {status.unregistered.map((entry) => <span key={entry} className="block">{entry}</span>)}
              Finishing leaves these unmonitored so Constellarr never downloads a second copy. To register them, check the import report for why they were skipped or failed, fix that (often a folder mapping), and apply again.
            </Callout>
          )}
          {status.duplicates.length > 0 && (
            <Callout tone="warning" title="Folders to review">
              {status.duplicates.map((entry) => <span key={entry} className="block font-mono text-[12px]">{entry}</span>)}
              Each holds a video Constellarr did not register next to one it did, so Jellyfin may show the title twice. Keep it if it is a version or extra you want.
            </Callout>
          )}
        </section>
      )}

      {plan && (
        <section className="space-y-3">
          <SectionHeader
            title="Import report"
            description={`${plan.totals.done} imported · ${plan.totals.skipped} skipped · ${plan.totals.failed} failed${plan.totals.pending > 0 ? ` · ${plan.totals.pending} not applied yet` : ''}`}
          />
          {problems.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">Every item was imported.</p>
          ) : (
            <List>
              {problems.slice(0, 200).map((item) => (
                <ListRow
                  key={`${item.position}-${item.target}`}
                  wrap
                  title={item.label}
                  subtitle={<span className={item.status === 'failed' ? 'text-destructive' : undefined}>{upperFirst(item.message)}</span>}
                  trailing={<StatusLabel state={item.status === 'failed' ? { label: 'Failed', tone: 'destructive' } : { label: 'Skipped', tone: 'faint' }} />}
                />
              ))}
            </List>
          )}
        </section>
      )}

      <StepFooter back={plan ? 'apply' : undefined} next="finish" nextLabel="Finish" nextDisabled={waiting}>
        {waiting && <span className="text-[13px] text-signal">Apply the remaining items first</span>}
      </StepFooter>
    </div>
  )
}

function duplicateStatus(area: AreaStatus): Status {
  if (!area.duplicatesChecked) return { label: 'Duplicates not checked', tone: 'faint' }
  return area.duplicates > 0 ? { label: plural(area.duplicates, 'folder') + ' to review', tone: 'signal' } : { label: 'No duplicates', tone: 'success' }
}

const checklist: [string, ReactNode][] = [
  ['arr', 'Radarr, Sonarr and Lidarr: set RSS sync to 0 and turn off automatic search on every indexer, or unmonitor everything.'],
  ['prowlarr', 'Prowlarr: remove or disable the Radarr, Sonarr and Lidarr apps so it stops syncing indexers to them.'],
  ['downloads', 'SABnzbd or NZBGet: let the queue finish and import, then pause it.'],
  ['transmission', 'Transmission: pause every torrent. They are already in Constellarr, paused.'],
  ['bazarr', 'Bazarr: stop it. Constellarr starts searching for subtitles when you finish, and two tools must never write subtitles for the same file.'],
  ['jellyfin', 'Jellyfin: keep it running. It watches the same folders, and finishing asks it for one library scan.'],
  [
    'torznab',
    <>
      Review the imported torrent indexers in{' '}
      <a href="#torrents?view=settings" className="text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground">
        Torrent settings
      </a>
      , or switch them to Constellarr’s built-in indexers before stopping Prowlarr. Automatic searches use every enabled one after you finish, so turning off the Usenet indexer alone does not stop torrent grabs.
    </>,
  ],
]

export function MigrationFinish({ onboarding }: { onboarding?: boolean }) {
  const { status, finishing, finished } = useWizard()
  const [done, setDone] = useState<Record<string, boolean>>({})
  const ticked = checklist.filter(([key]) => done[key]).length
  const held = status?.held ?? 0
  const unregistered = status?.unregistered.length ?? 0

  useEffect(() => {
    void loadStatus()
  }, [])

  return (
    <div className="flex flex-col gap-8">
      <section className="space-y-3">
        <SectionHeader title="Before you finish" description="Stop the old apps' automation and check what Constellarr will search with. Keep the old apps installed until Constellarr has run cleanly for a while." />
        <div className="space-y-3">
          {checklist.map(([key, text]) => (
            <Checkbox key={key} id={`migration-check-${key}`} label={text} checked={Boolean(done[key])} onChange={(checked) => setDone({ ...done, [key]: checked })} />
          ))}
        </div>
        <p className="figures text-[13px] text-muted-foreground">{ticked} of {checklist.length} done</p>
      </section>

      {finished ? (
        <Callout tone="success" live title={`${plural(finished.released, 'item')} released to automatic search`}>
          {finished.unmonitored.length > 0 && (
            <span className="mb-2 block">
              Left unmonitored because their files were not registered: {finished.unmonitored.join('; ')}.
            </span>
          )}
          {finished.jellyfinRefreshed ? 'Jellyfin was asked to scan its libraries once.' : finished.jellyfinError ? `Jellyfin could not be asked to scan: ${finished.jellyfinError}` : 'Jellyfin is not connected, so no scan was requested.'}
          {' '}Files keep their current names. To use Constellarr's naming, open a movie or series and use Rename, which previews every change before applying it.
        </Callout>
      ) : (
        <>
          {status?.importing && (
            <Callout tone="warning" action={<Button size="sm" variant="outline" onClick={() => setStep('apply')}>Continue import</Button>}>
              An import still has items left. Finishing now would release titles before their files are registered.
            </Callout>
          )}
          <div className="flex flex-wrap items-center gap-3 border-t border-border pt-5">
            <ConfirmDialog
              title="Finish the migration?"
              tone="default"
              description={
                <>
                  {plural(held, 'held item')} start{held === 1 ? 's' : ''} getting automatic searches, upgrades, RSS grabs and subtitle searches on Constellarr's next cycle. Pause the old apps first so two tools never grab the same title.
                  {unregistered > 0 && <span className="mt-2 block">{plural(unregistered, 'title')} without a registered file {unregistered === 1 ? 'is' : 'are'} set to unmonitored instead.</span>}
                </>
              }
              confirmLabel="Finish migration"
              onConfirm={async () => {
                if (await finishMigration() && onboarding) window.location.hash = 'overview'
              }}
              trigger={<Button busy={finishing} disabled={!status || status.importing}>Finish migration</Button>}
            />
            {ticked < checklist.length && <span className="figures text-[13px] text-signal">{checklist.length - ticked} {checklist.length - ticked === 1 ? 'step is' : 'steps are'} not ticked</span>}
          </div>
        </>
      )}
    </div>
  )
}

export function Summary({ plan }: { plan: MigrationPlan }) {
  const plural = (count: number, singular: string, pluralWord = `${singular}s`) => (count === 1 ? singular : pluralWord)
  const counts = [
    [plan.counts.movies, plural(plan.counts.movies, 'movie')],
    [plan.counts.series, 'series'],
    [plan.counts.artists, plural(plan.counts.artists, 'artist')],
    [plan.counts.albums, plural(plan.counts.albums, 'album')],
    [plan.counts.files, plural(plan.counts.files, 'existing file')],
    [plan.counts.indexers, plural(plan.counts.indexers, 'indexer')],
    [plan.counts.newsServers, plural(plan.counts.newsServers, 'news server')],
    [plan.counts.torrents, plural(plan.counts.torrents, 'torrent')],
  ].filter(([count]) => Number(count) > 0)
  const read = [
    ...(plan.sources ?? []).filter((source) => !source.error && migrationAppLabels[source.app]).map((source) => `${migrationAppLabels[source.app]}${source.version ? ` ${source.version}` : ''}`),
    ...(plan.jellyfin ? [`Jellyfin ${plan.jellyfin.version}`] : []),
  ]
  return (
    <section aria-label="Found in your apps" className="space-y-2">
      <p className="figures text-[22px] leading-snug font-semibold tracking-[-0.015em]">
        {counts.length === 0 && 'Nothing to import'}
        {counts.map(([count, label], index) => (
          <span key={label}>
            <span className="whitespace-nowrap">{count} <span className="font-normal text-muted-foreground">{label}</span></span>
            {index < counts.length - 1 && <span aria-hidden="true" className="px-2 font-normal text-faint-foreground">·</span>}{' '}
          </span>
        ))}
      </p>
      <p className="text-[13px] text-muted-foreground">
        {read.length > 0 && `From ${read.join(', ')}. `}
        Existing files are registered where they are, and imported items wait for you to finish before Constellarr searches for anything.
      </p>
    </section>
  )
}

export function StepFooter({ back, next, nextLabel, nextDisabled, children }: { back?: Step; next?: Step; nextLabel?: string; nextDisabled?: boolean; children?: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-2 border-t border-border pt-5">
      {back ? (
        <Button variant="ghost" onClick={() => setStep(back)}>
          <ChevronLeftIcon data-icon="inline-start" /> Back
        </Button>
      ) : <span />}
      <div className="flex items-center gap-3">
        {children}
        {next && (
          <Button disabled={nextDisabled} onClick={() => setStep(next)}>
            {nextLabel} <ChevronRightIcon data-icon="inline-end" />
          </Button>
        )}
      </div>
    </div>
  )
}
