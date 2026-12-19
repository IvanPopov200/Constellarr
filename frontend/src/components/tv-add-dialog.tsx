import { useEffect, useRef, useState } from 'react'
import { ChevronLeftIcon, ChevronRightIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { SearchInput } from '@/components/ui/search-input'
import { Rating } from '@/components/ui/media'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { folderLabel, monitorLabel, monitorModes, splitList, strings } from '@/components/tv-shared'
import { SubtitleProfileSelect } from '@/components/subtitle-languages'
import { subtitleProfileName, useSubtitleProfiles } from '@/lib/subtitles-api'
import { cn } from 'cn'
import { tvApi, type AddSeriesInput, type MovieProfile, type RootFolder, type Series, type SeriesTitle } from '@/lib/tv-api'

// The metadata catalog pages by ten; a shorter page is the last one.
const pageSize = 10
const monitorKey = 'tv-add-monitor'

type ManualFields = { title: string; year: string; imdbId: string; totalSeasons: string; poster: string }

function manualSeries(fields: ManualFields): SeriesTitle {
  return {
    imdbId: fields.imdbId.trim(),
    title: fields.title.trim(),
    year: Number(fields.year) || 0,
    type: 'series',
    totalSeasons: Number(fields.totalSeasons) || 0,
    released: '',
    rating: null,
    votes: 0,
    runtime: 0,
    directors: [],
    cast: [],
    genres: [],
    languages: [],
    countries: [],
    certification: '',
    poster: fields.poster.trim(),
    plot: '',
  }
}

function storedMonitor() {
  try {
    return localStorage.getItem(monitorKey) || 'off'
  } catch {
    return 'off'
  }
}

export function AddSeriesDialog({
  open,
  active,
  profiles,
  roots,
  library,
  canReadSettings,
  onClose,
  onAdded,
  onOpenSeries,
}: {
  open: boolean
  active: boolean
  profiles: MovieProfile[]
  roots: RootFolder[]
  library: Series[]
  canReadSettings: boolean
  onClose: () => void
  onAdded: (input: AddSeriesInput) => Promise<Series>
  onOpenSeries: (id: string) => void
}) {
  const [query, setQuery] = useState('')
  const [results, setResults] = useState<SeriesTitle[] | null>(null)
  const [page, setPage] = useState(1)
  const [searching, setSearching] = useState(false)
  const [adding, setAdding] = useState('')
  const [error, setError] = useState('')
  const [rowError, setRowError] = useState<{ key: string; message: string } | null>(null)
  const [imdbId, setImdbId] = useState('')
  const [monitor, setMonitor] = useState(storedMonitor)
  const [options, setOptions] = useState({ profileId: '', subtitleProfileId: '', rootId: '', tags: '' })
  const subtitleProfiles = useSubtitleProfiles(canReadSettings)
  const [fields, setFields] = useState<ManualFields>({ title: '', year: '', imdbId: '', totalSeasons: '', poster: '' })
  const controller = useRef<AbortController | null>(null)
  const inLibrary = new Map(library.filter((item) => item.metadata.imdbId).map((item) => [item.metadata.imdbId, item.id]))

  useEffect(() => () => controller.current?.abort(), [])

  const chooseMonitor = (value: string) => {
    setMonitor(value)
    try {
      localStorage.setItem(monitorKey, value)
    } catch {
      // Remembering the choice is a convenience only.
    }
  }

  // Empty profile and root ids let the server pick its defaults.
  const base = {
    monitored: monitor !== 'off',
    monitorMode: monitor === 'off' ? 'none' : monitor,
    profileId: options.profileId,
    subtitleProfileId: options.subtitleProfileId,
    rootId: options.rootId,
    tags: splitList(options.tags),
  }

  const search = async (nextPage: number) => {
    const term = query.trim()
    if (!term) return
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setSearching(true)
    setError('')
    try {
      const found = await tvApi.discover(term, nextPage, request.signal)
      if (request.signal.aborted) return
      setResults(found)
      setPage(nextPage)
    } catch (cause) {
      if (!request.signal.aborted) setError(errorMessage(cause))
    } finally {
      if (!request.signal.aborted) setSearching(false)
    }
  }

  const add = async (input: AddSeriesInput, key: string) => {
    setAdding(key)
    setRowError(null)
    try {
      const created = await onAdded(input)
      const title = created.metadata.title || 'The series'
      const known = library.some((item) => item.id === created.id)
      toast(known ? `${title} is already in your library` : `Added ${title}`, { tone: 'success', action: { label: 'Open', run: () => onOpenSeries(created.id) } })
      return true
    } catch (cause) {
      setRowError({ key, message: errorMessage(cause) })
      return false
    } finally {
      setAdding('')
    }
  }

  const summary = [
    monitorLabel(monitor),
    profiles.find((profile) => profile.id === options.profileId)?.name ?? 'Default profile',
    options.subtitleProfileId && subtitleProfileName(options.subtitleProfileId, subtitleProfiles),
    folderLabel(roots.find((root) => root.id === options.rootId)?.path ?? 'Default folder'),
  ]
    .filter(Boolean)
    .join(' · ')
  const notConfigured = /not configured/i.test(error)

  return (
    <DialogShell open={active && open} size="lg" title="Add series" onClose={onClose} bodyClassName="space-y-5">
      <form
        className="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault()
          void search(1)
        }}
      >
        <SearchInput autoFocus enterKeyHint="search" value={query} onValueChange={setQuery} placeholder="Series title" aria-label="Search series" className="min-w-0 flex-1" />
        <Button type="submit" disabled={!query.trim() || searching} className="min-w-26" busy={searching}>
          Search
        </Button>
      </form>

      <Disclosure title="Add with" description={summary} className="border-t-0 [&>summary]:py-0">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Monitor" htmlFor="tv-add-monitor" hint={monitor === 'off' ? 'Nothing downloads until you pick a release.' : 'Matching releases download automatically.'}>
            <Select id="tv-add-monitor" className="w-full" value={monitor} onChange={(event) => chooseMonitor(event.target.value)}>
              <option value="off">Unmonitored</option>
              {monitorModes.filter((mode) => mode.value !== 'none').map((mode) => (
                <option key={mode.value} value={mode.value}>
                  {mode.label}
                </option>
              ))}
            </Select>
          </Field>
          {canReadSettings && (
            <Field label="Quality profile" htmlFor="tv-add-profile">
              <Select id="tv-add-profile" className="w-full" value={options.profileId} onChange={(event) => setOptions({ ...options, profileId: event.target.value })}>
                <option value="">Default profile</option>
                {profiles.map((profile) => (
                  <option key={profile.id} value={profile.id}>
                    {profile.name}
                  </option>
                ))}
              </Select>
            </Field>
          )}
          {canReadSettings && (
            <Field label="Subtitles" htmlFor="tv-add-subtitles">
              <SubtitleProfileSelect id="tv-add-subtitles" value={options.subtitleProfileId} profiles={subtitleProfiles} onChange={(subtitleProfileId) => setOptions({ ...options, subtitleProfileId })} />
            </Field>
          )}
          {canReadSettings && (
            <Field label="Root folder" htmlFor="tv-add-root">
              <Select id="tv-add-root" className="w-full" value={options.rootId} onChange={(event) => setOptions({ ...options, rootId: event.target.value })}>
                <option value="">Default folder</option>
                {roots.map((root) => (
                  <option key={root.id || root.path} value={root.id}>
                    {folderLabel(root.path)}
                  </option>
                ))}
              </Select>
            </Field>
          )}
          <Field label="Tags" htmlFor="tv-add-tags">
            <Input id="tv-add-tags" value={options.tags} placeholder="kids, anime" onChange={(event) => setOptions({ ...options, tags: event.target.value })} />
          </Field>
        </div>
      </Disclosure>

      {canReadSettings && roots.length === 0 && (
        <Callout tone="warning" action={<Button asChild size="sm" variant="outline"><a href="#storage">Storage & paths</a></Button>}>
          Add a TV root folder so imports have a destination.
        </Callout>
      )}

      {error ? (
        notConfigured ? (
          <Callout tone="warning" action={<Button asChild size="sm" variant="outline"><a href="#connections">Connections</a></Button>}>
            Series search needs a metadata provider. Set one up in Connections.
          </Callout>
        ) : (
          <ErrorNote onRetry={() => void search(page)}>{error}</ErrorNote>
        )
      ) : searching && results === null ? (
        <SkeletonRows rows={4} label="Searching" />
      ) : results !== null && results.length === 0 ? (
        <EmptyState compact title="No series found" description="Check the spelling, or add it by IMDb ID below." />
      ) : (
        results !== null && (
          <div className="space-y-3">
            <ul aria-busy={searching} className={cn('divide-y divide-border border-t border-border transition-opacity duration-200', searching && 'opacity-50')}>
              {results.map((candidate) => {
                const key = `${candidate.imdbId}-${candidate.title}-${candidate.year}`
                const existing = inLibrary.get(candidate.imdbId)
                const seasons = candidate.totalSeasons ?? 0
                return (
                  <li key={key} className="flex items-center gap-3 py-3">
                    <Poster title={candidate.title} src={candidate.poster} kind="tv" width={44} className="aspect-[2/3] w-11 shrink-0 rounded-md" />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[13.5px] font-medium">{candidate.title || 'Untitled'}</p>
                      <p className="figures mt-0.5 flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                        {existing && <span className="text-foreground/80">In library</span>}
                        {candidate.year > 0 && <span>{candidate.year}</span>}
                        {seasons > 0 && <span>{seasons} season{seasons === 1 ? '' : 's'}</span>}
                        <Rating value={candidate.rating} />
                        <span className="max-sm:hidden">{strings(candidate.genres).slice(0, 2).join(', ')}</span>
                      </p>
                      {rowError?.key === key && <p role="alert" className="mt-1 text-xs text-destructive">{rowError.message}</p>}
                    </div>
                    {existing ? (
                      <Button size="sm" variant="ghost" className="min-w-20" aria-label={`Open ${candidate.title}, already in library`} onClick={() => onOpenSeries(existing)}>
                        Open
                      </Button>
                    ) : (
                      <Button
                        size="sm"
                        variant="outline"
                        className="min-w-20"
                        disabled={adding !== ''}
                        busy={adding === key}
                        aria-label={`Add ${candidate.title || 'series'}`}
                        onClick={() => void add(candidate.imdbId ? { imdbId: candidate.imdbId, ...base } : { metadata: candidate, ...base }, key)}
                      >
                        Add
                      </Button>
                    )}
                  </li>
                )
              })}
            </ul>
            {(page > 1 || results.length >= pageSize) && (
              <div className="flex items-center justify-between gap-2">
                <Button size="sm" variant="ghost" disabled={page <= 1 || searching} onClick={() => void search(page - 1)}>
                  <ChevronLeftIcon data-icon="inline-start" />
                  Previous
                </Button>
                <span className="figures text-xs text-muted-foreground">Page {page}</span>
                <Button size="sm" variant="ghost" disabled={results.length < pageSize || searching} onClick={() => void search(page + 1)}>
                  Next
                  <ChevronRightIcon data-icon="inline-end" />
                </Button>
              </div>
            )}
          </div>
        )
      )}

      <Disclosure title="Add manually" description="By IMDb ID, or as an offline series no provider lists.">
        <div className="space-y-6">
          <form
            className="flex flex-col gap-2 sm:flex-row"
            onSubmit={(event) => {
              event.preventDefault()
              if (imdbId.trim()) void add({ imdbId: imdbId.trim(), ...base }, 'imdb').then((ok) => ok && setImdbId(''))
            }}
          >
            <Input value={imdbId} onChange={(event) => setImdbId(event.target.value)} placeholder="tt0944947" aria-label="IMDb ID" className="font-mono sm:max-w-xs" />
            <Button type="submit" variant="outline" disabled={adding !== '' || !imdbId.trim()} busy={adding === 'imdb'}>
              Add by IMDb ID
            </Button>
          </form>
          {rowError?.key === 'imdb' && <p role="alert" className="-mt-4 text-xs text-destructive">{rowError.message}</p>}

          <form
            className="grid gap-4 border-t border-border pt-5 sm:grid-cols-2"
            onSubmit={(event) => {
              event.preventDefault()
              if (fields.title.trim()) void add({ metadata: manualSeries(fields), ...base }, 'offline').then((ok) => ok && setFields({ title: '', year: '', imdbId: '', totalSeasons: '', poster: '' }))
            }}
          >
            {(
              [
                ['title', 'Title', 'text'],
                ['year', 'Year', 'number'],
                ['imdbId', 'IMDb ID (optional)', 'text'],
                ['totalSeasons', 'Seasons (optional)', 'number'],
                ['poster', 'Poster URL (optional)', 'url'],
              ] as const
            ).map(([key, label, type]) => (
              <Field key={key} label={label} htmlFor={`tv-add-offline-${key}`} className={key === 'poster' ? 'sm:col-span-2' : undefined}>
                <Input id={`tv-add-offline-${key}`} type={type} value={fields[key]} onChange={(event) => setFields({ ...fields, [key]: event.target.value })} />
              </Field>
            ))}
            {rowError?.key === 'offline' && <p role="alert" className="text-xs text-destructive sm:col-span-2">{rowError.message}</p>}
            <div className="flex justify-end sm:col-span-2">
              <Button type="submit" variant="outline" disabled={adding !== '' || !fields.title.trim()} busy={adding === 'offline'}>
                Add offline series
              </Button>
            </div>
          </form>
        </div>
      </Disclosure>
    </DialogShell>
  )
}
