import { useEffect, useRef, useState } from 'react'
import { ChevronLeftIcon, ChevronRightIcon, PencilLineIcon, PlusIcon, SearchIcon, Settings2Icon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Rating } from '@/components/ui/media'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { ListCard } from '@/components/tv-ui'
import { errorMessage } from '@/lib/api'
import { monitorModeHint, monitorModes, splitList, strings } from '@/components/tv-shared'
import { tvApi, type AddSeriesInput, type MovieProfile, type RootFolder, type Series, type SeriesTitle } from '@/lib/tv-api'

type ManualFields = {
  title: string
  year: string
  imdbId: string
  totalSeasons: string
  poster: string
}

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

export function AddSeriesDialog({
  active,
  profiles,
  roots,
  knownSeriesIds,
  canReadSettings,
  onClose,
  onAdded,
  onOpenSeries,
  onSearchReleases,
}: {
  active: boolean
  profiles: MovieProfile[]
  roots: RootFolder[]
  knownSeriesIds: string[]
  canReadSettings: boolean
  onClose: () => void
  onAdded: (input: AddSeriesInput) => Promise<Series>
  onOpenSeries: (id: string) => void
  onSearchReleases: (series: Series) => void
}) {
  const [query, setQuery] = useState('')
  const [results, setResults] = useState<SeriesTitle[] | null>(null)
  const [page, setPage] = useState(1)
  const [busy, setBusy] = useState<'search' | 'add' | null>(null)
  const [adding, setAdding] = useState('')
  const [error, setError] = useState('')
  const [added, setAdded] = useState<Series | null>(null)
  const [alreadyAdded, setAlreadyAdded] = useState(false)
  const [imdbId, setImdbId] = useState('')
  const [options, setOptions] = useState({
    monitored: false,
    monitorMode: 'all',
    profileId: '',
    rootId: '',
    tags: '',
  })
  const [fields, setFields] = useState<ManualFields>({
    title: '',
    year: '',
    imdbId: '',
    totalSeasons: '',
    poster: '',
  })
  const controller = useRef<AbortController | null>(null)
  const confirmation = useRef<HTMLHeadingElement>(null)
  // Catalog contents when the dialog opened, so an existing series is reported instead of a fresh add.
  const [knownIds] = useState(() => new Set(knownSeriesIds))

  useEffect(() => () => controller.current?.abort(), [])

  useEffect(() => {
    if (added) confirmation.current?.focus()
  }, [added])

  const base = {
    monitored: options.monitored,
    monitorMode: options.monitorMode,
    profileId: options.profileId || profiles[0]?.id || '',
    rootId: options.rootId || roots[0]?.id || '',
    tags: splitList(options.tags),
  }

  const search = async (nextPage: number) => {
    const term = query.trim()
    if (!term) return
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setBusy('search')
    setError('')
    try {
      const found = await tvApi.discover(term, nextPage, request.signal)
      if (request.signal.aborted) return
      setResults(found)
      setPage(nextPage)
    } catch (cause) {
      if (!request.signal.aborted) setError(errorMessage(cause))
    } finally {
      if (!request.signal.aborted) setBusy(null)
    }
  }

  const add = async (input: AddSeriesInput, key = '') => {
    if (busy !== null || added) return
    setBusy('add')
    setAdding(key)
    setError('')
    try {
      const series = await onAdded(input)
      setAlreadyAdded(knownIds.has(series.id))
      setAdded(series)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
      setAdding('')
    }
  }

  const addResult = (candidate: SeriesTitle, key: string) =>
    add(candidate.imdbId ? { imdbId: candidate.imdbId, ...base } : { metadata: candidate, ...base }, key)

  const addByImdb = () => {
    const id = imdbId.trim()
    if (!id) {
      setError('Enter an IMDb ID such as tt0944947.')
      return
    }
    return add({ imdbId: id, ...base })
  }

  const addManual = () => {
    if (!fields.title.trim()) {
      setError('Enter at least a title for an offline series.')
      return
    }
    return add({ metadata: manualSeries(fields), ...base })
  }

  const manualField = (key: keyof ManualFields, label: string, props: { type?: string } = {}) => (
    <Field label={label} htmlFor={`tv-manual-${key}`}>
      <Input
        id={`tv-manual-${key}`}
        type={props.type}
        value={fields[key]}
        onChange={(event) => setFields({ ...fields, [key]: event.target.value })}
      />
    </Field>
  )

  if (added) {
    const title = added.metadata.title || 'The series'
    const offline = !added.metadata.imdbId
    return (
      <DialogShell
        open={active}
        size="md"
        title={alreadyAdded ? 'Already in your library' : 'Series added'}
        description={`${added.metadata.year > 0 ? added.metadata.year : 'Year unknown'} · ${
          alreadyAdded ? 'no new entry was created' : 'added to your TV library'
        }`}
        onClose={onClose}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              Done
            </Button>
            {(alreadyAdded || offline) && (
              <Button variant="outline" onClick={() => onOpenSeries(added.id)}>
                Open series
              </Button>
            )}
            <Button variant={alreadyAdded || offline ? 'outline' : 'default'} onClick={() => onSearchReleases(added)}>
              <SearchIcon data-icon="inline-start" />
              Search releases
            </Button>
          </>
        }
      >
        <div className="flex gap-4">
          <Poster title={added.metadata.title} src={added.metadata.poster} kind="tv" className="aspect-[2/3] w-20 shrink-0 rounded-lg" />
          <div className="min-w-0 space-y-2">
            <h3
              id="tv-add-confirmation-title"
              ref={confirmation}
              tabIndex={-1}
              className="font-heading text-[15px] font-semibold focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {alreadyAdded ? `${title} is already in your library.` : `Added ${title}.`}
            </h3>
            <p role="status" className="text-[13px] leading-relaxed text-muted-foreground">
              {alreadyAdded
                ? 'Nothing changed. Opening it shows its seasons and episodes, where you can pick a release yourself.'
                : added.monitored
                  ? 'Automatic downloads are on: missing aired episodes appear in Wanted and Constellarr searches indexers for them. Nothing downloads until a release matches.'
                  : 'Automatic downloads are off: nothing is searched or downloaded. The series waits in Wanted until you choose a release, and you can turn automatic downloads on later in its settings.'}
            </p>
            {!alreadyAdded && offline && (
              <p className="text-[13px] leading-relaxed text-muted-foreground">
                This is an offline series, so no episodes came from a metadata provider. Open it to add seasons and
                episodes by hand, then search for releases.
              </p>
            )}
            <p className="text-xs text-muted-foreground">Searching releases only lists candidates; nothing downloads until you confirm one.</p>
          </div>
        </div>
      </DialogShell>
    )
  }

  return (
    <DialogShell
      open={active}
      size="lg"
      title="Add series"
      description="Find a series, choose which episodes to download, then add it to your library."
      onClose={onClose}
    >
      <div className="space-y-6">
        <form
          className="flex gap-2"
          onSubmit={(event) => {
            event.preventDefault()
            void search(1)
          }}
        >
          <div className="relative min-w-0 flex-1">
            <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              autoFocus
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Search by series title"
              aria-label="Search series metadata"
              className="pl-9"
            />
          </div>
          <Button type="submit" disabled={!query.trim() || busy === 'search'}>
            {busy === 'search' ? <Spinner className="text-current" /> : <SearchIcon data-icon="inline-start" />}
            {busy === 'search' ? 'Searching…' : 'Search'}
          </Button>
        </form>

        <div className="well space-y-4 p-4">
          <Switch
            id="tv-add-monitored"
            label="Download automatically"
            description={
              options.monitored
                ? 'Constellarr searches indexers and downloads matching releases without asking again.'
                : 'Off: nothing is searched or downloaded until you choose a release or turn this on later.'
            }
            checked={options.monitored}
            onChange={(monitored) => setOptions({ ...options, monitored })}
          />
          {options.monitored && (
            <Field label="Episodes to download" htmlFor="tv-add-mode" hint={monitorModeHint(options.monitorMode)} className="sm:max-w-sm">
              <Select
                id="tv-add-mode"
                className="w-full"
                value={options.monitorMode}
                onChange={(event) => setOptions({ ...options, monitorMode: event.target.value })}
              >
                {monitorModes.map((mode) => (
                  <option key={mode.value} value={mode.value}>
                    {mode.label}
                  </option>
                ))}
              </Select>
            </Field>
          )}
        </div>

        {error && <ErrorNote>{error}</ErrorNote>}

        {busy === 'search' && results === null ? (
          <div aria-busy="true" className="space-y-3">
            <Skeleton className="h-20 w-full rounded-xl" />
            <Skeleton className="h-20 w-full rounded-xl" />
          </div>
        ) : results === null ? (
          <EmptyState
            icon={SearchIcon}
            title="Search for a series"
            description="Results come from the metadata catalog and show a poster, year, and season count."
          />
        ) : results.length === 0 ? (
          <EmptyState
            icon={SearchIcon}
            title="No series on this page"
            description="Try another title, or go to the next page."
          />
        ) : (
          <div className="space-y-3">
            <ListCard>
              {results.map((candidate) => {
                const genres = strings(candidate.genres)
                const key = `${candidate.imdbId}-${candidate.title}-${candidate.year}`
                return (
                  <li key={key} className="flex gap-3 px-4 py-3">
                    <Poster title={candidate.title} src={candidate.poster} kind="tv" className="aspect-[2/3] w-14 shrink-0 rounded-md" />
                    <div className="min-w-0 flex-1 space-y-1">
                      <p className="text-sm font-semibold">
                        {candidate.title || 'Untitled'}{' '}
                        <span className="font-normal text-muted-foreground tabular-nums">{candidate.year > 0 ? candidate.year : 'Year unknown'}</span>
                      </p>
                      <p className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                        <Rating value={candidate.rating} />
                        {(candidate.totalSeasons ?? 0) > 0 && (
                          <span>
                            {candidate.totalSeasons} season{candidate.totalSeasons === 1 ? '' : 's'}
                          </span>
                        )}
                        {genres.length > 0 && <span>{genres.slice(0, 2).join(', ')}</span>}
                        <span className="font-mono text-[11px] text-faint-foreground">{candidate.imdbId || 'No IMDb ID'}</span>
                      </p>
                      {candidate.plot && <p className="line-clamp-2 text-xs leading-relaxed text-muted-foreground">{candidate.plot}</p>}
                    </div>
                    <Button
                      size="sm"
                      className="self-center"
                      disabled={busy !== null}
                      aria-label={`Add ${candidate.title || 'series'}`}
                      onClick={() => void addResult(candidate, key)}
                    >
                      {adding === key ? <Spinner className="text-current" /> : <PlusIcon data-icon="inline-start" />}
                      Add
                    </Button>
                  </li>
                )
              })}
            </ListCard>
            <div className="flex items-center justify-between gap-2">
              <Button size="sm" variant="outline" disabled={page <= 1 || busy !== null} onClick={() => void search(page - 1)}>
                <ChevronLeftIcon data-icon="inline-start" />
                Previous
              </Button>
              <span className="text-xs text-muted-foreground tabular-nums">Page {page}</span>
              <Button size="sm" variant="outline" disabled={busy !== null} onClick={() => void search(page + 1)}>
                Next
                <ChevronRightIcon data-icon="inline-end" />
              </Button>
            </div>
          </div>
        )}

        {canReadSettings && roots.length === 0 && (
          <Callout tone="warning">
            No TV root folder is configured. Add one in{' '}
            <a href="#storage" className="underline underline-offset-4">
              Storage & Paths
            </a>{' '}
            so imports have a destination.
          </Callout>
        )}

        <div className="space-y-3">
          <Disclosure
            icon={Settings2Icon}
            title="Quality profile, root folder, and tags"
            description={
              canReadSettings
                ? "New series use the server's default profile and root folder unless you change them."
                : "Series use the server's default TV root folder and quality profile."
            }
          >
            <div className="grid gap-4 sm:grid-cols-2">
              {canReadSettings && (
                <Field label="Quality profile" htmlFor="tv-add-profile">
                  <Select
                    id="tv-add-profile"
                    className="w-full"
                    value={options.profileId}
                    onChange={(event) => setOptions({ ...options, profileId: event.target.value })}
                  >
                    <option value="">Default</option>
                    {profiles.map((profile) => (
                      <option key={profile.id} value={profile.id}>
                        {profile.name}
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
              {canReadSettings && (
                <Field label="Root folder" htmlFor="tv-add-root">
                  <Select
                    id="tv-add-root"
                    className="w-full"
                    value={options.rootId}
                    onChange={(event) => setOptions({ ...options, rootId: event.target.value })}
                  >
                    <option value="">Default</option>
                    {roots.map((root) => (
                      <option key={root.id || root.path} value={root.id}>
                        {root.path}
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
              <Field label="Tags" htmlFor="tv-add-tags" hint="Comma separated." className="sm:col-span-2">
                <Input
                  id="tv-add-tags"
                  value={options.tags}
                  placeholder="kids, anime"
                  onChange={(event) => setOptions({ ...options, tags: event.target.value })}
                />
              </Field>
            </div>
          </Disclosure>

          <Disclosure
            icon={PencilLineIcon}
            title="Add manually"
            description="By IMDb ID, or as an offline series that no metadata provider lists."
          >
            <div className="space-y-6">
              <div className="space-y-3">
                <h4 className="font-heading text-sm font-semibold">Add by IMDb ID</h4>
                <div className="flex flex-col gap-2 sm:flex-row">
                  <Input
                    value={imdbId}
                    onChange={(event) => setImdbId(event.target.value)}
                    placeholder="tt0944947"
                    aria-label="IMDb ID"
                    className="font-mono sm:max-w-xs"
                  />
                  <Button variant="outline" disabled={busy !== null || !imdbId.trim()} onClick={() => void addByImdb()}>
                    <PlusIcon data-icon="inline-start" />
                    Add by IMDb ID
                  </Button>
                </div>
              </div>

              <div className="space-y-3 border-t border-border pt-5">
                <div className="space-y-0.5">
                  <h4 className="font-heading text-sm font-semibold">Offline series</h4>
                  <p className="text-xs text-muted-foreground">
                    Episodes are matched manually after adding. A title is required; every other field is optional.
                  </p>
                </div>
                <div className="grid gap-4 sm:grid-cols-2">
                  {manualField('title', 'Title')}
                  {manualField('year', 'Year', { type: 'number' })}
                  {manualField('imdbId', 'IMDb ID (optional)')}
                  {manualField('totalSeasons', 'Seasons (optional)', { type: 'number' })}
                  <div className="sm:col-span-2">{manualField('poster', 'Poster URL (optional)', { type: 'url' })}</div>
                </div>
                <div className="flex justify-end">
                  <Button variant="outline" disabled={busy !== null || !fields.title.trim()} onClick={() => void addManual()}>
                    <PlusIcon data-icon="inline-start" />
                    Add offline series
                  </Button>
                </div>
              </div>
            </div>
          </Disclosure>
        </div>
      </div>
    </DialogShell>
  )
}
