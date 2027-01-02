import { useEffect, useMemo, useState, useSyncExternalStore } from 'react'
import type { ReactNode } from 'react'
import { ArrowDownIcon, ArrowUpIcon, LayoutGridIcon, ListIcon, ListFilterIcon, XIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Checkbox, CheckboxInput } from '@/components/ui/checkbox'
import { Callout, EmptyState } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { SearchInput } from '@/components/ui/search-input'
import { PosterCard, PosterGrid } from '@/components/ui/media'
import { NumberInput } from '@/components/ui/number-input'
import { Select } from '@/components/ui/select'
import { Table, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Segmented } from '@/components/ui/tabs'
import { StatusLabel } from '@/components/ui/status'
import { toast } from '@/components/ui/toast'
import {
  activeStates,
  bestFile,
  formatDate,
  movieState,
  movieStatus,
  pluralize,
  profileName,
  ratingValue,
  readStored,
  releasedTimestamp,
  runtimeText,
  splitList,
  stateLabels,
  strings,
  titleOf,
  writeStored,
  type MovieState,
} from '@/components/movies-model'
import { FilterChip, MovieDialog, Thumb } from '@/components/movies-shared'
import { noSubtitles, useSubtitleProfiles } from '@/lib/subtitles-api'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import type { BulkEditInput, Movie, MovieProfile, RootFolder } from '@/lib/movies-api'

type SortField = 'added' | 'title' | 'released' | 'rating' | 'runtime' | 'size' | 'status'

const sortFields: { value: SortField; label: string }[] = [
  { value: 'added', label: 'Date added' },
  { value: 'title', label: 'Title' },
  { value: 'released', label: 'Release date' },
  { value: 'rating', label: 'Rating' },
  { value: 'runtime', label: 'Runtime' },
  { value: 'size', label: 'Size' },
  { value: 'status', label: 'Status' },
]

const stateOrder: MovieState[] = ['failed', 'missing', 'searching', 'downloading', 'importing', 'paused', 'upgrade', 'soon', 'unmonitored', 'downloaded']

function sortValue(movie: Movie, field: SortField): string | number | null {
  switch (field) {
    case 'added':
      return Date.parse(movie.addedAt) || null
    case 'title':
      return movie.metadata.title || null
    case 'released':
      return releasedTimestamp(movie)
    case 'rating':
      return ratingValue(movie)
    case 'runtime':
      return movie.metadata.runtime > 0 ? movie.metadata.runtime : null
    case 'size':
      return bestFile(movie)?.size ?? null
    case 'status':
      return stateOrder.indexOf(movieState(movie))
  }
}

// Unknown values stay last in both directions.
function compareMovies(a: Movie, b: Movie, field: SortField, ascending: boolean) {
  const left = sortValue(a, field)
  const right = sortValue(b, field)
  if (left === null || right === null) return left === right ? 0 : left === null ? 1 : -1
  const result = typeof left === 'number' && typeof right === 'number' ? left - right : String(left).localeCompare(String(right), undefined, { sensitivity: 'base', numeric: true })
  return ascending ? result : -result
}

function searchText(movie: Movie) {
  const metadata = movie.metadata
  return [metadata.title, metadata.imdbId, metadata.year > 0 ? String(metadata.year) : '', movie.collection, ...strings(metadata.genres), ...strings(metadata.directors), ...strings(metadata.cast), ...strings(movie.tags)].join(' ').toLowerCase()
}

type Facet = { key: string; label: string; values: (movie: Movie) => string[]; typed?: boolean }

const facets: Facet[] = [
  { key: 'profile', label: 'Quality profile', values: (movie) => [movie.profileId] },
  { key: 'quality', label: 'File quality', values: (movie) => [bestFile(movie)?.quality ?? ''] },
  { key: 'genre', label: 'Genre', values: (movie) => strings(movie.metadata.genres) },
  { key: 'language', label: 'Language', values: (movie) => strings(movie.metadata.languages) },
  { key: 'country', label: 'Country', values: (movie) => strings(movie.metadata.countries) },
  { key: 'certification', label: 'Certification', values: (movie) => [movie.metadata.certification] },
  { key: 'tag', label: 'Tag', values: (movie) => strings(movie.tags) },
  { key: 'collection', label: 'Collection', values: (movie) => [movie.collection] },
  { key: 'director', label: 'Director', values: (movie) => strings(movie.metadata.directors), typed: true },
  { key: 'cast', label: 'Cast', values: (movie) => strings(movie.metadata.cast), typed: true },
]

type Filters = Record<string, string>

// Status filter groups importing with downloading so "In progress" means any live work.
const statusGroup = (movie: Movie): MovieState => (activeStates.has(movieState(movie)) ? 'downloading' : movieState(movie))
const statusFilterLabels: Partial<Record<MovieState, string>> = { downloading: 'In progress' }

const prefsKey = 'constellarr.movies.library'
const defaultPrefs = { view: 'grid' as 'grid' | 'table', sort: 'added' as SortField, ascending: false, status: 'all', filters: {} as Filters }

const hoverQuery = '(hover: hover) and (pointer: fine)'
const subscribeHover = (onChange: () => void) => {
  const media = window.matchMedia(hoverQuery)
  media.addEventListener('change', onChange)
  return () => media.removeEventListener('change', onChange)
}

const emptyBulk = { monitored: 'keep', autoDownload: 'keep', profileId: 'keep', subtitleProfileId: 'keep', rootId: 'keep', tags: '', clearTags: false, collection: '', clearCollection: false }

export function LibraryView({
  movies,
  profiles,
  roots,
  canWrite,
  canReadSettings,
  onOpenMovie,
  onBulkEdit,
  actions,
}: {
  movies: Movie[]
  profiles: MovieProfile[]
  roots: RootFolder[]
  canWrite: boolean
  canReadSettings: boolean
  onOpenMovie: (id: string) => void
  onBulkEdit: (input: BulkEditInput) => Promise<void>
  actions?: ReactNode
}) {
  const [prefs, setPrefs] = useState(() => readStored(prefsKey, defaultPrefs))
  const [query, setQuery] = useState('')
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  const [selecting, setSelecting] = useState(false)
  const [bulkBusy, setBulkBusy] = useState<'monitor' | 'unmonitor' | null>(null)
  const [editOpen, setEditOpen] = useState(false)
  const hoverSelect = useSyncExternalStore(subscribeHover, () => window.matchMedia(hoverQuery).matches, () => true)
  const { view, sort, ascending, status, filters } = prefs

  const update = (patch: Partial<typeof defaultPrefs>) => {
    const next = { ...prefs, ...patch }
    setPrefs(next)
    writeStored(prefsKey, next)
  }
  const setFilter = (key: string, value: string) => update({ filters: { ...filters, [key]: value } })

  const statusCounts = useMemo(() => {
    const counts = new Map<MovieState, number>()
    for (const movie of movies) counts.set(statusGroup(movie), (counts.get(statusGroup(movie)) ?? 0) + 1)
    return counts
  }, [movies])

  const facetOptions = useMemo(
    () => new Map(facets.map((facet) => [facet.key, [...new Set(movies.flatMap(facet.values).filter(Boolean))].sort((a, b) => a.localeCompare(b))])),
    [movies],
  )

  const activeFilters = Object.entries(filters).filter(([, value]) => value)

  const visible = useMemo(() => {
    const term = query.trim().toLowerCase()
    const from = filters.releasedFrom ? Date.parse(`${filters.releasedFrom}T00:00`) : null
    const to = filters.releasedTo ? Date.parse(`${filters.releasedTo}T00:00`) : null
    const minRating = filters.ratingMin ? Number(filters.ratingMin) : null
    return movies
      .filter((movie) => {
        const released = releasedTimestamp(movie)
        const rating = ratingValue(movie)
        return (
          (status === 'all' || statusGroup(movie) === status) &&
          facets.every((facet) => {
            const wanted = filters[facet.key]?.toLowerCase()
            return !wanted || facet.values(movie).some((value) => (facet.typed ? value.toLowerCase().includes(wanted) : value.toLowerCase() === wanted))
          }) &&
          (from === null || (released !== null && released >= from)) &&
          (to === null || (released !== null && released <= to)) &&
          (minRating === null || (rating !== null && rating >= minRating)) &&
          (!term || searchText(movie).includes(term))
        )
      })
      .sort((a, b) => compareMovies(a, b, sort, ascending))
  }, [movies, query, status, filters, sort, ascending])

  // Selection survives polling; ids that left the catalog drop out.
  const selected = useMemo(() => new Set(movies.filter((movie) => selectedIds.has(movie.id)).map((movie) => movie.id)), [selectedIds, movies])
  const allSelected = visible.length > 0 && visible.every((movie) => selected.has(movie.id))

  const toggle = (id: string) =>
    setSelectedIds((previous) => {
      const next = new Set(previous)
      if (!next.delete(id)) next.add(id)
      return next
    })

  const clearSelection = () => {
    setSelectedIds(new Set())
    setSelecting(false)
  }

  useEffect(() => {
    if (selected.size === 0) return
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented && !document.querySelector('[role="dialog"],[role="alertdialog"]')) clearSelection()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [selected.size])

  const runBulk = async (changes: Omit<BulkEditInput, 'ids'>) => {
    await onBulkEdit({ ids: [...selected], ...changes })
    toast(`Updated ${pluralize(selected.size, 'movie')}`, { tone: 'success' })
    clearSelection()
  }

  const quickMonitor = async (monitored: boolean) => {
    setBulkBusy(monitored ? 'monitor' : 'unmonitor')
    try {
      await runBulk({ monitored })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setBulkBusy(null)
    }
  }

  const resetAll = () => {
    setQuery('')
    update({ status: 'all', filters: {} })
  }

  if (movies.length === 0) return null
  // A remembered status stays listed even when no movie has it, so the control never misstates the filter.
  const statusOptions = stateOrder.filter((state) => statusCounts.has(state) || state === status)

  const sortHeader = (field: SortField, label: string, className?: string) => (
    <TableHeader className={className} aria-sort={sort === field ? (ascending ? 'ascending' : 'descending') : undefined}>
      <button
        type="button"
        onClick={() => update(sort === field ? { ascending: !ascending } : { sort: field, ascending: field === 'title' })}
        className={cn('inline-flex items-center gap-1 rounded-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring', sort === field && 'text-foreground')}
      >
        {label}
        {sort === field && (ascending ? <ArrowUpIcon aria-hidden="true" className="size-3" /> : <ArrowDownIcon aria-hidden="true" className="size-3" />)}
      </button>
    </TableHeader>
  )

  const sortControls = (
    <>
      <Select aria-label="Sort by" className="min-w-0 flex-1 sm:w-36 sm:flex-none" value={sort} onChange={(event) => update({ sort: event.target.value as SortField })}>
        {sortFields.map((field) => (
          <option key={field.value} value={field.value}>{field.label}</option>
        ))}
      </Select>
      <Button variant="ghost" size="icon" aria-label={ascending ? 'Ascending, switch to descending' : 'Descending, switch to ascending'} title={ascending ? 'Ascending' : 'Descending'} onClick={() => update({ ascending: !ascending })}>
        {ascending ? <ArrowUpIcon /> : <ArrowDownIcon />}
      </Button>
    </>
  )

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={query} onValueChange={setQuery} placeholder={`Search ${pluralize(movies.length, 'movie')}`} aria-label="Search movies by title, cast, genre, or tag" className="min-w-0 flex-1 basis-44 sm:w-64 sm:flex-none sm:basis-auto" />
        <Select aria-label="Status" className="w-36 sm:w-44" value={status} onChange={(event) => update({ status: event.target.value })}>
          <option value="all">All movies</option>
          {statusOptions.map((state) => (
            <option key={state} value={state}>{`${statusFilterLabels[state] ?? stateLabels[state]} (${statusCounts.get(state) ?? 0})`}</option>
          ))}
        </Select>
        <Button variant="ghost" aria-label={activeFilters.length ? `Filters, ${activeFilters.length} active` : 'Filters'} onClick={() => setFiltersOpen(true)} className="px-2.5 sm:px-3">
          <ListFilterIcon data-icon="inline-start" />
          <span className="max-sm:hidden">Filters</span>
          {activeFilters.length > 0 && <span className="figures text-xs text-signal">{activeFilters.length}</span>}
        </Button>
        <div className="flex items-center gap-1 max-sm:hidden sm:ml-auto">{sortControls}</div>
        <Segmented
          label="View"
          value={view}
          onChange={(next) => update({ view: next })}
          options={[
            { value: 'grid', label: 'Posters', icon: LayoutGridIcon, iconOnly: true },
            { value: 'table', label: 'List', icon: ListIcon, iconOnly: true },
          ]}
        />
        {canWrite && view === 'grid' && (
          <Button variant="ghost" aria-pressed={selecting} onClick={() => (selecting ? clearSelection() : setSelecting(true))}>
            {selecting ? 'Done' : 'Select'}
          </Button>
        )}
        {actions}
      </div>

      {(activeFilters.length > 0 || visible.length !== movies.length) && (
        <div className="flex flex-wrap items-center gap-1.5 text-[13px]">
          <span role="status" className="figures mr-1 text-muted-foreground">{visible.length} of {pluralize(movies.length, 'movie')}</span>
          {activeFilters.map(([key, value]) => {
            const facet = facets.find((item) => item.key === key)
            const label = facet ? `${facet.label}: ${key === 'profile' ? profileName(profiles, value) : value}` : key === 'ratingMin' ? `Rating ≥ ${value}` : `${key === 'releasedFrom' ? 'Released after' : 'Released before'} ${formatDate(Date.parse(`${value}T00:00`))}`
            return <FilterChip key={key} label={label} onRemove={() => setFilter(key, '')} />
          })}
          <Button variant="link" size="sm" className="ml-1 text-muted-foreground" onClick={resetAll}>
            Clear all
          </Button>
        </div>
      )}

      {visible.length === 0 ? (
        <EmptyState compact title="No movies match" description="Try a different search or remove a filter." action={<Button variant="outline" size="sm" onClick={resetAll}>Clear search and filters</Button>} />
      ) : view === 'grid' ? (
        <PosterGrid>
          {visible.map((movie) => {
            const state = movieState(movie)
            const title = titleOf(movie)
            const selectable = canWrite && (hoverSelect || selecting || selected.size > 0)
            return (
              <PosterCard
                key={movie.id}
                title={title}
                poster={movie.metadata.poster}
                kind="movie"
                meta={movie.metadata.year > 0 && <span className="figures">{movie.metadata.year}</span>}
                status={movieStatus(movie)}
                owned={bestFile(movie) !== null}
                progress={activeStates.has(state) ? { value: movie.progress ?? movie.stepPercent ?? null, label: `${stateLabels[state]} ${title}` } : undefined}
                onOpen={() => (selecting || (selectable && !hoverSelect) ? toggle(movie.id) : onOpenMovie(movie.id))}
                selectable={selectable}
                selected={selected.has(movie.id)}
                selectionActive={selected.size > 0}
                onSelectedChange={() => toggle(movie.id)}
              />
            )
          })}
        </PosterGrid>
      ) : (
        <Table className="table-fixed">
          <TableHead>
            <tr>
              {canWrite && (
                <TableHeader className="w-8">
                  <CheckboxInput checked={allSelected} onChange={() => setSelectedIds(allSelected ? new Set() : new Set(visible.map((movie) => movie.id)))} aria-label="Select all shown movies" />
                </TableHeader>
              )}
              {sortHeader('title', 'Title')}
              {sortHeader('status', 'Status', 'w-36 max-sm:hidden')}
              <TableHeader className="w-32 max-md:hidden">Quality</TableHeader>
              {sortHeader('size', 'Size', 'w-24 text-right max-md:hidden')}
              {sortHeader('added', 'Added', 'w-32 text-right max-lg:hidden')}
            </tr>
          </TableHead>
          <tbody>
            {visible.map((movie) => {
              const title = titleOf(movie)
              const file = bestFile(movie)
              return (
                <TableRow key={movie.id} onClick={() => onOpenMovie(movie.id)} className={cn('cursor-pointer', selected.has(movie.id) && 'bg-foreground/[0.04]')}>
                  {canWrite && (
                    <TableCell onClick={(event) => event.stopPropagation()}>
                      <CheckboxInput checked={selected.has(movie.id)} onChange={() => toggle(movie.id)} aria-label={`Select ${title}`} />
                    </TableCell>
                  )}
                  <TableCell className="py-2">
                    <div className="flex min-w-0 items-center gap-3">
                      <Thumb movie={movie} className="w-8" />
                      <div className="min-w-0">
                        <button type="button" className="block max-w-full truncate rounded-sm text-left font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={(event) => (event.stopPropagation(), onOpenMovie(movie.id))}>
                          {title}
                        </button>
                        <p className="figures truncate text-[12.5px] text-muted-foreground">
                          {[movie.metadata.year > 0 ? movie.metadata.year : null, runtimeText(movie)].filter(Boolean).join(' · ')}
                          <span className="sm:hidden"> · <StatusLabel state={movieStatus(movie)} /></span>
                        </p>
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className="text-[13px] max-sm:hidden">
                    <StatusLabel state={movieStatus(movie)} />
                  </TableCell>
                  <TableCell className="truncate text-[13px] text-muted-foreground max-md:hidden">{file?.quality || '—'}</TableCell>
                  <TableCell className="figures text-right text-[13px] whitespace-nowrap text-muted-foreground max-md:hidden">{file ? formatBytes(file.size) : '—'}</TableCell>
                  <TableCell className="figures text-right text-[13px] whitespace-nowrap text-muted-foreground max-lg:hidden">{formatDate(Date.parse(movie.addedAt) || null)}</TableCell>
                </TableRow>
              )
            })}
          </tbody>
        </Table>
      )}

      {canWrite && selected.size > 0 && (
        <div
          role="region"
          aria-label="Selected movies"
          className="sticky bottom-[calc(76px+env(safe-area-inset-bottom))] z-30 mx-auto flex w-full max-w-2xl items-center gap-1 rounded-xl border border-border-strong bg-popover py-1.5 pr-1.5 pl-1.5 shadow-overlay animate-in fade-in-0 slide-in-from-bottom-2 motion-reduce:animate-none lg:bottom-5"
        >
          <Button variant="ghost" size="icon-sm" aria-label="Clear selection" onClick={clearSelection}>
            <XIcon />
          </Button>
          <p className="figures mr-auto pl-1 text-[13.5px] font-medium">{selected.size} selected</p>
          {!allSelected && (
            <Button variant="ghost" size="sm" onClick={() => setSelectedIds(new Set(visible.map((movie) => movie.id)))}>
              Select all<span className="max-sm:hidden"> {visible.length}</span>
            </Button>
          )}
          <Button variant="ghost" size="sm" className="max-sm:hidden" disabled={bulkBusy !== null} onClick={() => void quickMonitor(true)} busy={bulkBusy === 'monitor'}>
            Monitor
          </Button>
          <Button variant="ghost" size="sm" className="max-sm:hidden" disabled={bulkBusy !== null} onClick={() => void quickMonitor(false)} busy={bulkBusy === 'unmonitor'}>
            Unmonitor
          </Button>
          <Button size="sm" onClick={() => setEditOpen(true)}>
            Edit…
          </Button>
        </div>
      )}

      {filtersOpen && (
        <MovieDialog
          title="Filters"
          size="sm"
          onClose={() => setFiltersOpen(false)}
          footer={
            <>
              <Button variant="ghost" className="mr-auto" disabled={activeFilters.length === 0} onClick={() => update({ filters: {} })}>
                Clear all
              </Button>
              <Button onClick={() => setFiltersOpen(false)}>Show {pluralize(visible.length, 'movie')}</Button>
            </>
          }
        >
          <div className="grid gap-4">
            <Field label="Sort by" className="sm:hidden">
              <div className="flex items-center gap-1">{sortControls}</div>
            </Field>
            {facets.map((facet) => {
              const options = facetOptions.get(facet.key) ?? []
              if (options.length === 0 || (facet.key === 'profile' && !canReadSettings)) return null
              const id = `movie-filter-${facet.key}`
              return (
                <Field key={facet.key} label={facet.label} htmlFor={id}>
                  {facet.typed ? (
                    <Input id={id} list={`${id}-options`} value={filters[facet.key] ?? ''} placeholder="Any" onChange={(event) => setFilter(facet.key, event.target.value)} />
                  ) : (
                    <Select id={id} className="w-full" value={filters[facet.key] ?? ''} onChange={(event) => setFilter(facet.key, event.target.value)}>
                      <option value="">Any</option>
                      {options.map((value) => (
                        <option key={value} value={value}>{facet.key === 'profile' ? profileName(profiles, value) : value}</option>
                      ))}
                    </Select>
                  )}
                  {facet.typed && (
                    <datalist id={`${id}-options`}>
                      {options.map((value) => <option key={value} value={value} />)}
                    </datalist>
                  )}
                </Field>
              )
            })}
            <div className="grid grid-cols-2 gap-3">
              <Field label="Released after" htmlFor="movie-filter-from">
                <Input id="movie-filter-from" type="date" value={filters.releasedFrom ?? ''} onChange={(event) => setFilter('releasedFrom', event.target.value)} />
              </Field>
              <Field label="Released before" htmlFor="movie-filter-to">
                <Input id="movie-filter-to" type="date" value={filters.releasedTo ?? ''} onChange={(event) => setFilter('releasedTo', event.target.value)} />
              </Field>
            </div>
            <Field label="Minimum rating" htmlFor="movie-filter-rating" hint="Unrated movies are hidden while this is set.">
              <NumberInput id="movie-filter-rating" min={0} max={10} step={0.1} placeholder="Any" value={filters.ratingMin ? Number(filters.ratingMin) : null} onChange={(value) => setFilter('ratingMin', value === null ? '' : String(value))} />
            </Field>
          </div>
        </MovieDialog>
      )}

      {editOpen && (
        <BulkEditDialog
          count={selected.size}
          profiles={profiles}
          roots={roots}
          canReadSettings={canReadSettings}
          onClose={() => setEditOpen(false)}
          onApply={async (changes) => {
            await runBulk(changes)
            setEditOpen(false)
          }}
        />
      )}
    </div>
  )
}

function BulkEditDialog({
  count,
  profiles,
  roots,
  canReadSettings,
  onClose,
  onApply,
}: {
  count: number
  profiles: MovieProfile[]
  roots: RootFolder[]
  canReadSettings: boolean
  onClose: () => void
  onApply: (changes: Omit<BulkEditInput, 'ids'>) => Promise<void>
}) {
  const [bulk, setBulk] = useState(emptyBulk)
  const subtitleProfiles = useSubtitleProfiles(canReadSettings)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const changes: Omit<BulkEditInput, 'ids'> = {}
  if (bulk.monitored !== 'keep') changes.monitored = bulk.monitored === 'monitored'
  if (bulk.autoDownload !== 'keep') changes.autoDownload = bulk.autoDownload === 'on'
  if (bulk.profileId !== 'keep') changes.profileId = bulk.profileId
  if (bulk.subtitleProfileId !== 'keep') changes.subtitleProfileId = bulk.subtitleProfileId
  if (bulk.rootId !== 'keep') changes.rootId = bulk.rootId
  if (bulk.clearTags) changes.tags = []
  else if (bulk.tags.trim()) changes.tags = splitList(bulk.tags)
  if (bulk.clearCollection) changes.collection = ''
  else if (bulk.collection.trim()) changes.collection = bulk.collection.trim()
  const empty = Object.keys(changes).length === 0

  const apply = async () => {
    setBusy(true)
    setError('')
    try {
      await onApply(changes)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <MovieDialog
      title={`Edit ${pluralize(count, 'movie')}`}
      description="Only the fields you change are applied."
      size="sm"
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button disabled={empty || busy} onClick={() => void apply()} busy={busy}>
            Apply
          </Button>
        </>
      }
    >
      <form
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault()
          if (!empty && !busy) void apply()
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Monitoring" htmlFor="bulk-monitored">
            <Select id="bulk-monitored" className="w-full" value={bulk.monitored} onChange={(event) => setBulk({ ...bulk, monitored: event.target.value })}>
              <option value="keep">Keep as is</option>
              <option value="monitored">Monitored</option>
              <option value="unmonitored">Unmonitored</option>
            </Select>
          </Field>
          <Field label="Download automatically" htmlFor="bulk-auto">
            <Select id="bulk-auto" className="w-full" value={bulk.autoDownload} onChange={(event) => setBulk({ ...bulk, autoDownload: event.target.value })}>
              <option value="keep">Keep as is</option>
              <option value="on">On</option>
              <option value="off">Off</option>
            </Select>
          </Field>
        </div>
        {canReadSettings && (
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Quality profile" htmlFor="bulk-profile">
              <Select id="bulk-profile" className="w-full" value={bulk.profileId} onChange={(event) => setBulk({ ...bulk, profileId: event.target.value })}>
                <option value="keep">Keep as is</option>
                {profiles.map((profile) => <option key={profile.id} value={profile.id}>{profile.name}</option>)}
              </Select>
            </Field>
            <Field label="Subtitles" htmlFor="bulk-subtitles">
              <Select id="bulk-subtitles" className="w-full" value={bulk.subtitleProfileId} onChange={(event) => setBulk({ ...bulk, subtitleProfileId: event.target.value })}>
                <option value="keep">Keep as is</option>
                <option value="">Default languages</option>
                {subtitleProfiles.map((profile) => <option key={profile.id} value={profile.id}>{profile.name}</option>)}
                <option value={noSubtitles}>No subtitles</option>
              </Select>
            </Field>
            <Field label="Root folder" htmlFor="bulk-root">
              <Select id="bulk-root" className="w-full" value={bulk.rootId} onChange={(event) => setBulk({ ...bulk, rootId: event.target.value })}>
                <option value="keep">Keep as is</option>
                {roots.map((root) => <option key={root.id || root.path} value={root.id}>{root.path}</option>)}
              </Select>
            </Field>
          </div>
        )}
        <div className="grid gap-2">
          <Field label="Tags" htmlFor="bulk-tags" hint="Comma separated. Replaces existing tags.">
            <Input id="bulk-tags" value={bulk.tags} disabled={bulk.clearTags} placeholder="4k, kids" onChange={(event) => setBulk({ ...bulk, tags: event.target.value })} />
          </Field>
          <Checkbox label="Remove all tags" checked={bulk.clearTags} onChange={(clearTags) => setBulk({ ...bulk, clearTags, tags: '' })} />
        </div>
        <div className="grid gap-2">
          <Field label="Collection" htmlFor="bulk-collection">
            <Input id="bulk-collection" value={bulk.collection} disabled={bulk.clearCollection} placeholder="The Matrix Collection" onChange={(event) => setBulk({ ...bulk, collection: event.target.value })} />
          </Field>
          <Checkbox label="Remove from collection" checked={bulk.clearCollection} onChange={(clearCollection) => setBulk({ ...bulk, clearCollection, collection: '' })} />
        </div>
        {error && <Callout tone="danger">{error}</Callout>}
        <button type="submit" hidden />
      </form>
    </MovieDialog>
  )
}

