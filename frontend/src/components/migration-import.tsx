import { useEffect, useState } from 'react'
import { ChevronLeftIcon, LoaderCircleIcon, RotateCcwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNote, Spinner } from '@/components/ui/feedback'
import { FieldGroup } from '@/components/ui/field'
import { List, ListRow } from '@/components/ui/list'
import { ProgressBar } from '@/components/ui/progress'
import { useAuth } from '@/lib/auth-context'
import type { MigrationApp } from '@/lib/migration-api'
import { moviesApi } from '@/lib/movies-api'
import { tvApi } from '@/lib/tv-api'
import { runImport, setOptions, setStep, startOver, unmappedFolders, useWizard, type Options } from '@/lib/migration-wizard'
import { cn } from 'cn'

// Existing files go through the normal library import, so what happens on disk follows the library's import mode.
const fileEffects: Record<string, { text: string; warn?: boolean }> = {
  hardlink: { text: 'Each file gets a second, renamed hard link in the same library folder, named by your naming settings. The original name stays for your current apps, and no extra space is used.' },
  copy: { text: 'Each file is copied to a renamed file in the same library folder. The original stays for your current apps, so these files take twice the space.', warn: true },
  move: { text: 'Each file is renamed in place to match your naming settings. Your current apps will no longer find it under its old name.', warn: true },
}

const list = (items: string[]) => (items.length > 1 ? `${items.slice(0, -1).join(', ')} and ${items.at(-1)}` : items[0])

type Option = { key: keyof Options; label: string; description?: string; warn?: boolean; when: boolean }

export function MigrationImport() {
  const { plan, options, running, runError, applied, failures, mapping } = useWizard()
  const { can } = useAuth()
  const [modes, setModes] = useState<{ movies?: string; tv?: string }>({})

  useEffect(() => {
    if (!can('settings.read')) return
    const controller = new AbortController()
    Promise.all([moviesApi.config(controller.signal), tvApi.config(controller.signal)])
      .then(([movies, tv]) => setModes({ movies: movies.importMode, tv: tv.importMode }))
      .catch(() => undefined)
    return () => controller.abort()
  }, [can])

  if (!plan) return null
  const has = (...apps: MigrationApp[]) => (plan.sources ?? []).some((source) => apps.includes(source.app))
  const { totals, counts } = plan
  const handled = totals.done + totals.skipped + totals.failed
  const percent = totals.total > 0 ? Math.round((handled / totals.total) * 100) : 0
  const started = running || handled > 0
  const complete = totals.pending === 0 && handled > 0
  const unmapped = unmappedFolders(mapping)

  const modeList = [...new Set([has('radarr') && modes.movies, has('sonarr') && modes.tv].filter(Boolean) as string[])]
  const fileEffect = modeList.length === 1 ? fileEffects[modeList[0]] : undefined
  const fileDescription = fileEffect?.text ??
    (modeList.length > 1
      ? `Movies: ${fileEffects[modes.movies ?? '']?.text ?? modes.movies} TV: ${fileEffects[modes.tv ?? '']?.text ?? modes.tv}`
      : 'Files are added with your library import mode (a hard link by default), so a second, renamed entry appears in the same library folder.')

  const changesFiles = options.files && counts.files > 0 && modeList.some((mode) => mode !== 'hardlink')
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
      { key: 'tv', label: `${counts.series} series`, description: 'Monitored seasons, tags, profiles and folders', when: has('sonarr') },
      { key: 'music', label: `${counts.artists} artists, ${counts.albums} albums`, when: has('lidarr') },
      { key: 'files', label: `${counts.files} existing files`, description: fileDescription, warn: fileEffect?.warn || modeList.includes('move'), when: counts.files > 0 },
    ]],
    ['Settings', [
      { key: 'createProfiles', label: 'Create missing quality profiles', when: (plan.profiles ?? []).length + (plan.music?.profiles ?? []).length > 0 },
      { key: 'naming', label: 'Naming patterns', when: (plan.naming ?? []).length + (plan.music?.naming ?? []).length > 0 },
      { key: 'providers', label: 'Indexer and news server', when: Boolean(mapping.indexer || mapping.usenet) },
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
          <button type="button" className="rounded-sm text-foreground underline decoration-foreground/30 underline-offset-4 transition-colors outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring" onClick={() => setStep('review')}>Map folders</button>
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
              {running ? 'Importing. You can leave this page while this tab stays open.' : complete ? (totals.failed > 0 ? 'Finished. Some items need attention.' : 'Finished. Your current apps are unchanged.') : 'Paused.'}
            </p>
          </div>
          <ProgressBar value={running && handled === 0 ? null : percent} label="Import progress" tone={complete ? (totals.failed > 0 ? 'primary' : 'success') : 'primary'} />
          <p className="figures text-[13px] text-muted-foreground">
            {totals.done} imported · {totals.skipped} skipped · <span className={cn(totals.failed > 0 && 'text-destructive')}>{totals.failed} failed</span> · {totals.pending} left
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
            <Button asChild variant={totals.failed > 0 ? 'outline' : 'default'}>
              <a href="#movies">Open library</a>
            </Button>
          </>
        ) : started ? (
          <Button className="min-w-36" disabled={running} onClick={() => void runImport()}>
            {running && <Spinner className="text-current" />}
            Continue import
          </Button>
        ) : (
          <ConfirmDialog
            title="Start the import?"
            description={
              <>
                {adds.length > 0 ? `Constellarr adds ${list(adds)}` : 'Constellarr imports the settings you picked'}, and your current apps stay as they are.
                {options.files && counts.files > 0 && <span className="mt-2 block text-foreground">{fileDescription}</span>}
                {unmapped > 0 && <span className="mt-2 block">{unmappedText}</span>}
              </>
            }
            confirmLabel="Start import"
            tone={changesFiles ? 'destructive' : 'default'}
            // The import reports its own progress and errors on the page, so the dialog closes straight away.
            onConfirm={() => void runImport()}
            trigger={<Button className="min-w-36">Start import</Button>}
          />
        )}
        {!running && !started && (
          <Button variant="ghost" onClick={() => setStep('review')}>
            <ChevronLeftIcon data-icon="inline-start" /> Review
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
              <ListRow key={`${item.position}-${item.target}`} className="[&_.truncate]:whitespace-normal" title={item.label} subtitle={<span className="text-destructive">{item.message.charAt(0).toUpperCase() + item.message.slice(1)}</span>} />
            ))}
          </List>
          {failures.length > 200 && <p className="text-xs text-muted-foreground">Showing the first 200 of {failures.length}.</p>}
        </section>
      )}

      {applied.length > 0 && (
        <Disclosure title={<span className="figures">Imported in this run · {applied.length}</span>}>
          <ul className="max-h-96 divide-y divide-border overflow-y-auto overscroll-contain text-[13px]">
            {applied.map((item) => (
              <li key={`${item.position}-${item.target}`} className="py-2">
                <span className="font-medium">{item.label}</span> <span className="text-muted-foreground">· {item.message}</span>
              </li>
            ))}
          </ul>
        </Disclosure>
      )}
      {started && <Disclosure title="Import choices">{choices}</Disclosure>}
    </div>
  )
}
