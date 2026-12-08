import { ChevronLeftIcon, ChevronRightIcon, LoaderCircleIcon, RotateCcwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNote } from '@/components/ui/feedback'
import { FieldGroup } from '@/components/ui/field'
import { List, ListRow } from '@/components/ui/list'
import { ProgressBar } from '@/components/ui/progress'
import type { MigrationApp, PlanItem } from '@/lib/migration-api'
import { runImport, setOptions, setStep, startOver, unmappedFolders, useWizard, type Options } from '@/lib/migration-wizard'
import { cn } from 'cn'

const fileDescription = 'Registered where they are. Nothing is renamed, linked, copied or moved, and NFO files and subtitles are left alone.'
const holdText = 'Imported items are held from automatic search until you finish the migration.'

const list = (items: string[]) => (items.length > 1 ? `${items.slice(0, -1).join(', ')} and ${items.at(-1)}` : items[0])

type Option = { key: keyof Options; label: string; description?: string; warn?: boolean; when: boolean }

export function MigrationImport() {
  const { plan, options, running, runError, applied, failures, mapping } = useWizard()

  if (!plan) return null
  const has = (...apps: MigrationApp[]) => (plan.sources ?? []).some((source) => apps.includes(source.app))
  const { totals, counts } = plan
  const handled = totals.done + totals.skipped + totals.failed
  const percent = totals.total > 0 ? Math.round((handled / totals.total) * 100) : 0
  const started = running || handled > 0
  const complete = totals.pending === 0 && handled > 0
  const unmapped = unmappedFolders(mapping)

  const unmappedText = `${unmapped} ${unmapped === 1 ? 'folder is' : 'folders are'} not mapped, so ${unmapped === 1 ? 'its' : 'their'} items are skipped.`
  const adds = [
    options.movies && has('radarr') && `${counts.movies} movies`,
    options.tv && has('sonarr') && `${counts.series} series`,
    options.music && has('lidarr') && `${counts.artists} artists`,
    options.torrentJobs && (plan.torrents?.transfers ?? []).length > 0 && `${plan.torrents?.transfers?.length} paused torrents`,
  ].filter((entry): entry is string => Boolean(entry))

  const groups: [string, Option[]][] = [
    ['Library', [
      { key: 'movies', label: `${counts.movies} movies`, description: 'Monitoring, tags, profiles and folders', when: has('radarr') },
      { key: 'tv', label: `${counts.series} series`, description: 'Episode monitoring, tags, profiles and folders', when: has('sonarr') },
      { key: 'music', label: `${counts.artists} artists, ${counts.albums} albums`, when: has('lidarr') },
      { key: 'files', label: `${counts.files} existing files`, description: fileDescription, when: counts.files > 0 },
    ]],
    ['Settings', [
      { key: 'createProfiles', label: 'Create missing quality profiles', when: (plan.profiles ?? []).length + (plan.music?.profiles ?? []).length > 0 },
      { key: 'naming', label: 'Naming patterns', description: 'Used for new downloads and when you choose Rename later; existing files keep their names.', when: (plan.naming ?? []).length + (plan.music?.naming ?? []).length > 0 },
      { key: 'providers', label: 'Indexers and news servers', when: (plan.indexers ?? []).length + (plan.usenetSources ?? []).length > 0 },
      { key: 'subtitles', label: 'Subtitle languages and providers', when: Boolean(plan.subtitles) },
      { key: 'torrents', label: 'Torrent limits and indexers', when: Boolean(plan.torrents) || mapping.torznab.length > 0 },
      { key: 'torrentJobs', label: `${plan.torrents?.transfers?.length ?? 0} Transmission torrents, added paused`, when: (plan.torrents?.transfers ?? []).length > 0 },
    ]],
  ]

  const choices = (
    <section aria-labelledby="migration-import-title" className="space-y-5">
      <h2 id="migration-import-title" className="sr-only">What to import</h2>
      <fieldset disabled={running || complete} className="grid min-w-0 gap-6 lg:grid-cols-2 lg:gap-10">
        {groups.map(([title, entries]) => entries.some((entry) => entry.when) && (
          <FieldGroup key={title} title={title} className="border-t-0 pt-0 lg:pt-0">
            {entries.filter((entry) => entry.when).map((entry) => (
              <Checkbox
                key={entry.key}
                id={`migration-option-${entry.key}`}
                label={<span className="figures">{entry.label}</span>}
                description={entry.description && <span className={cn(entry.warn && options[entry.key] && 'text-signal')}>{entry.description}</span>}
                checked={options[entry.key]}
                disabled={running || complete}
                onChange={(checked) => setOptions({ [entry.key]: checked })}
              />
            ))}
          </FieldGroup>
        ))}
      </fieldset>
      {unmapped > 0 && !started && (
        <p className="text-[13px] text-muted-foreground">
          {unmappedText}{' '}
          <button type="button" className="rounded-sm text-foreground underline decoration-foreground/30 underline-offset-4 transition-colors outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring" onClick={() => setStep('mappings')}>Map folders</button>
        </p>
      )}
    </section>
  )

  return (
    <div className="flex flex-col gap-8">
      {!started && choices}
      {started && (
        <section aria-label="Progress" aria-live="polite" className="space-y-3">
          <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
            <p className="figures text-[22px] font-semibold tracking-[-0.015em]">
              {handled} <span className="font-normal text-muted-foreground">of {totals.total}</span>
            </p>
            <p className="text-[13px] text-muted-foreground">
              {running
                ? 'Importing. You can use other pages while this tab stays open.'
                : complete
                  ? totals.failed > 0 ? 'Applied. Some items need attention.' : totals.skipped > 0 ? 'Applied. Some items were skipped; see why below.' : 'Applied. Your current apps and files are unchanged.'
                  : 'Paused. Continue to pick up where the import stopped.'}
            </p>
          </div>
          <ProgressBar value={running && handled === 0 ? null : percent} label="Import progress" tone={complete && totals.failed + totals.skipped === 0 ? 'success' : 'primary'} />
          <p className="figures text-[13px] text-muted-foreground">
            {totals.done} imported · {totals.skipped} skipped · <span className={cn(totals.failed > 0 && 'text-destructive')}>{totals.failed} failed</span> · {totals.pending} left · {holdText}
          </p>
        </section>
      )}

      {runError && <ErrorNote>{runError}</ErrorNote>}

      <div className="flex flex-wrap items-center gap-2">
        {complete ? (
          <>
            {totals.failed > 0 && (
              <Button disabled={running} onClick={() => { setOptions({ retryFailed: true }); void runImport() }}>
                {running ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <RotateCcwIcon data-icon="inline-start" />}
                Retry {totals.failed} failed
              </Button>
            )}
            <Button variant={totals.failed > 0 ? 'outline' : 'default'} disabled={running} onClick={() => setStep('verify')}>
              Verify <ChevronRightIcon data-icon="inline-end" />
            </Button>
          </>
        ) : started ? (
          <Button className="min-w-36" onClick={() => void runImport()} busy={running}>
            Continue import
          </Button>
        ) : (
          <ConfirmDialog
            title="Start the import?"
            description={
              <>
                {adds.length > 0 ? `Constellarr adds ${list(adds)}` : 'Constellarr imports the settings you picked'}, and your current apps stay as they are.
                {options.files && counts.files > 0 && <span className="mt-2 block text-foreground">Existing files are {fileDescription.charAt(0).toLowerCase() + fileDescription.slice(1)}</span>}
                <span className="mt-2 block">{holdText}</span>
                {unmapped > 0 && <span className="mt-2 block">{unmappedText}</span>}
              </>
            }
            confirmLabel="Start import"
            tone="default"
            // The import reports its own progress and errors on the page, so the dialog closes straight away.
            onConfirm={() => void runImport()}
            trigger={<Button className="min-w-36">Start import</Button>}
          />
        )}
        {!running && !started && (
          <Button variant="ghost" onClick={() => setStep('mappings')}>
            <ChevronLeftIcon data-icon="inline-start" /> Mappings
          </Button>
        )}
        {!running && complete && (
          <Button variant="ghost" className="ml-auto" onClick={startOver}>Start a new migration</Button>
        )}
      </div>

      {failures.length > 0 && (
        <section aria-labelledby="migration-failures" className="space-y-3">
          <h2 id="migration-failures" className="text-[14px] font-semibold">
            Needs attention <span className="figures ml-1 font-normal text-muted-foreground">{failures.length}</span>
          </h2>
          <List>
            {failures.slice(0, 200).map((item) => (
              <ListRow key={`${item.position}-${item.target}`} wrap title={item.label} subtitle={<span className="text-destructive">{item.message.charAt(0).toUpperCase() + item.message.slice(1)}</span>} />
            ))}
          </List>
          {failures.length > 200 && <p className="text-xs text-muted-foreground">Showing the first 200 of {failures.length}.</p>}
        </section>
      )}

      <ItemDisclosure title="Imported in this run" items={applied} />
      {complete && <ItemDisclosure title="Skipped" items={plan.skipped ?? []} />}
      {started && <Disclosure title="Import choices">{choices}</Disclosure>}
    </div>
  )
}

function ItemDisclosure({ title, items }: { title: string; items: PlanItem[] }) {
  if (items.length === 0) return null
  return (
    <Disclosure title={<span className="figures">{title} · {items.length}</span>}>
      <ul className="max-h-96 divide-y divide-border overflow-y-auto overscroll-contain text-[13px]">
        {items.map((item) => (
          <li key={`${item.position}-${item.target}`} className="py-2">
            <span className="font-medium">{item.label}</span> <span className="text-muted-foreground">· {item.message}</span>
          </li>
        ))}
      </ul>
    </Disclosure>
  )
}
